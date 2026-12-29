// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metricstore

import (
	"context"
	"database/sql"

	"github.com/octelium/octelium/apis/main/visibilityv1/vmetricsv1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func queryHistogramPoints(ctx context.Context, conn *sql.Conn, table, columns string, query *querySpec,
	temporality vmetricsv1.MetricDescriptor_Temporality) (*sql.Rows, error) {
	from := metricTimeToDB(query.from)
	to := metricTimeToDB(query.to)
	snapshot := metricTimeToDB(query.snapshot)

	if temporality != vmetricsv1.MetricDescriptor_CUMULATIVE {
		return conn.QueryContext(ctx, `
SELECT p.series_id, m.output_id, COUNT(*) OVER (), `+columns+`
FROM `+table+` p
JOIN selected_metric_series m ON m.series_id = p.series_id
WHERE p.timestamp >= ? AND p.timestamp < ? AND p.ingested_at <= ?
ORDER BY p.series_id, p.timestamp
`, from, to, snapshot)
	}

	baselineFrom := metricTimeToDB(query.baselineFrom())
	return conn.QueryContext(ctx, `
WITH candidate_points AS (
	SELECT
		p.rowid AS point_rowid,
		m.rowid AS series_rowid,
		p.timestamp,
		p.start_timestamp,
		p.count,
		CASE WHEN p.timestamp < ? THEN -1 ELSE (p.timestamp - ?) // ? END AS bucket_idx
	FROM `+table+` p
	JOIN selected_metric_series m ON m.series_id = p.series_id
	WHERE p.timestamp >= ? AND p.timestamp < ? AND p.ingested_at <= ?
), neighbors AS (
	SELECT
		*,
		LAG(point_rowid) OVER series_points AS previous_rowid,
		LAG(count) OVER series_points AS previous_count,
		LEAD(point_rowid) OVER series_points AS next_rowid,
		LEAD(bucket_idx) OVER series_points AS next_bucket_idx,
		LEAD(start_timestamp) OVER series_points AS next_start_timestamp,
		LEAD(count) OVER series_points AS next_count
	FROM candidate_points
	WINDOW series_points AS (
		PARTITION BY series_rowid
		ORDER BY timestamp, start_timestamp NULLS FIRST
	)
), kept_points AS MATERIALIZED (
	SELECT point_rowid
	FROM neighbors
	WHERE next_rowid IS NULL
	  OR next_bucket_idx != bucket_idx
	  OR next_start_timestamp IS DISTINCT FROM start_timestamp
	  OR next_count < count
	  OR previous_count > count
	  OR (previous_rowid IS NULL AND bucket_idx >= 0)
)
SELECT p.series_id, m.output_id, (SELECT COUNT(*) FROM kept_points), `+columns+`
FROM `+table+` p
JOIN kept_points k ON k.point_rowid = p.rowid
JOIN selected_metric_series m ON m.series_id = p.series_id
WHERE p.timestamp >= ? AND p.timestamp < ?
ORDER BY p.series_id, p.timestamp, p.start_timestamp NULLS FIRST
LIMIT ?
`, from, from, query.step.Nanoseconds(), baselineFrom, to, snapshot, baselineFrom, to,
		maximumRawHistogramRowsPerQuery+1)
}

func checkHistogramPointLimit(points int64, sourceSeries int) error {
	if points <= maximumRawHistogramRowsPerQuery {
		return nil
	}

	return status.Errorf(codes.ResourceExhausted,
		"The query needs %d histogram points of %d series and the maximum is %d. "+
			"Use a shorter time range, a longer step or a filter",
		points, sourceSeries, maximumRawHistogramRowsPerQuery)
}
