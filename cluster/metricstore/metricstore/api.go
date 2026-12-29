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
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/octelium/octelium/apis/main/visibilityv1/vmetricsv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	maxDescriptorResults      = 5000
	maxDescriptorCandidates   = 8
	attributeEstimateLookback = rawMetricRetention
)

func (s *srvMetric) ListMetricDescriptors(ctx context.Context,
	req *vmetricsv1.ListMetricDescriptorsRequest) (*vmetricsv1.ListMetricDescriptorsResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "nil request")
	}

	req.NamePrefix = strings.TrimSpace(req.NamePrefix)
	if len(req.NamePrefix) > maxMetricNameLength {
		return nil, status.Error(codes.InvalidArgument, "descriptor name prefix is too long")
	}
	if err := normalizeComponentSelector(req.Component); err != nil {
		return nil, err
	}

	snapshot := normalizeMetricTime(time.Now().UTC())
	where := []string{"d.created_at <= ?"}
	args := []any{metricTimeToDB(snapshot)}

	if req.NamePrefix != "" {
		where = append(where, "starts_with(d.name, ?)")
		args = append(args, req.NamePrefix)
	}
	if len(req.Kinds) > 0 {
		placeholders := make([]string, 0, len(req.Kinds))
		seenKinds := make(map[vmetricsv1.MetricDescriptor_Kind]struct{}, len(req.Kinds))
		for _, kind := range req.Kinds {
			if kind == vmetricsv1.MetricDescriptor_KIND_UNSET {
				return nil, status.Error(
					codes.InvalidArgument,
					"descriptor kind filter cannot contain KIND_UNSET",
				)
			}
			if _, ok := seenKinds[kind]; ok {
				return nil, status.Errorf(
					codes.InvalidArgument,
					"duplicate descriptor kind filter: %s",
					kind.String(),
				)
			}
			seenKinds[kind] = struct{}{}
			placeholders = append(placeholders, "?")
			args = append(args, kindToString(kind))
		}
		where = append(
			where,
			"d.kind IN ("+strings.Join(placeholders, ",")+")",
		)
	}

	componentWhere, componentArgs := descriptorComponentSQL(
		req.Component,
		snapshot,
	)
	where = append(where, componentWhere...)
	args = append(args, componentArgs...)

	query := `
SELECT
	d.id,
	d.name,
	d.kind,
	d.number_value_type,
	d.unit,
	d.description,
	d.temporality,
	d.scope_name,
	d.scope_version,
	d.scope_schema_url,
	CAST(d.explicit_bounds AS VARCHAR),
	d.exp_min_scale,
	d.exp_max_scale,
	d.exp_zero_threshold_min,
	d.exp_zero_threshold_max
FROM metric_descriptors d
WHERE ` + strings.Join(where, " AND ") + `
ORDER BY d.name ASC, d.id ASC
LIMIT ?
`
	args = append(args, maxDescriptorResults+1)

	rows, err := s.s.database().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]*vmetricsv1.MetricDescriptor, 0)
	for rows.Next() {
		descriptor, err := scanMetricDescriptor(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, descriptor)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(items) > maxDescriptorResults {
		return nil, status.Error(
			codes.ResourceExhausted,
			"too many metric descriptors; narrow the request",
		)
	}

	if err := s.populateDescriptorAttributes(
		ctx,
		items,
		req.Component,
	); err != nil {
		return nil, err
	}

	return &vmetricsv1.ListMetricDescriptorsResponse{
		Items: items,
	}, nil
}

func descriptorComponentSQL(component *vmetricsv1.ComponentSelector, snapshot time.Time) ([]string, []any) {
	if component == nil || (component.Type == "" && component.Namespace == "" && component.Name == "") {
		return nil, nil
	}

	where := []string{"EXISTS (SELECT 1 FROM metric_series s WHERE s.descriptor_id = d.id AND s.created_at <= ?"}
	args := []any{metricTimeToDB(snapshot)}
	if component.Type != "" {
		where[0] += " AND s.component_type = ?"
		args = append(args, component.Type)
	}
	if component.Namespace != "" {
		where[0] += " AND s.component_namespace = ?"
		args = append(args, component.Namespace)
	}
	if component.Name != "" {
		where[0] += " AND s.component_name = ?"
		args = append(args, component.Name)
	}
	where[0] += ")"
	return where, args
}

func scanMetricDescriptor(scanner interface{ Scan(...any) error }) (*vmetricsv1.MetricDescriptor, error) {
	var id, name, kind, numberValueType, unit, description, temporality string
	var scopeName, scopeVersion, scopeSchemaURL string
	var boundsJSON sql.NullString
	var expMinScale, expMaxScale sql.NullInt64
	var expZeroMin, expZeroMax sql.NullFloat64

	if err := scanner.Scan(&id, &name, &kind, &numberValueType, &unit, &description, &temporality,
		&scopeName, &scopeVersion, &scopeSchemaURL, &boundsJSON, &expMinScale, &expMaxScale,
		&expZeroMin, &expZeroMax); err != nil {
		return nil, err
	}

	ret := &vmetricsv1.MetricDescriptor{
		Id:              id,
		Name:            name,
		Kind:            kindFromString(kind),
		NumberValueType: numberValueTypeFromString(numberValueType),
		Unit:            unit,
		Description:     description,
		Temporality:     temporalityFromString(temporality),
		InstrumentationScope: &vmetricsv1.InstrumentationScope{
			Name:      scopeName,
			Version:   scopeVersion,
			SchemaURL: scopeSchemaURL,
		},
	}

	switch ret.Kind {
	case vmetricsv1.MetricDescriptor_HISTOGRAM:
		var bounds []float64
		if boundsJSON.Valid && boundsJSON.String != "" {
			if err := json.Unmarshal([]byte(boundsJSON.String), &bounds); err != nil {
				return nil, err
			}
		}
		ret.Histogram = &vmetricsv1.MetricDescriptor_ExplicitHistogram{
			ExplicitHistogram: &vmetricsv1.ExplicitHistogramDescriptor{
				Bounds:         bounds,
				MergeSupported: true,
			},
		}

	case vmetricsv1.MetricDescriptor_EXPONENTIAL_HISTOGRAM:
		mergeSupported := expMinScale.Valid && expMaxScale.Valid && expMinScale.Int64 == expMaxScale.Int64 &&
			expZeroMin.Valid && expZeroMax.Valid && expZeroMin.Float64 == expZeroMax.Float64
		reason := ""
		if !mergeSupported {
			reason = "exponential histogram series use incompatible scales or zero thresholds"
		}
		explicit := &vmetricsv1.ExponentialHistogramDescriptor{
			MergeSupported:         mergeSupported,
			MergeUnsupportedReason: reason,
		}
		if expMinScale.Valid {
			explicit.MinimumObservedScale = int32(expMinScale.Int64)
		}
		if expMaxScale.Valid {
			explicit.MaximumObservedScale = int32(expMaxScale.Int64)
		}
		ret.Histogram = &vmetricsv1.MetricDescriptor_ExponentialHistogram{
			ExponentialHistogram: explicit,
		}
	}

	return ret, nil
}

func (s *srvMetric) populateDescriptorAttributes(ctx context.Context,
	descriptors []*vmetricsv1.MetricDescriptor, component *vmetricsv1.ComponentSelector) error {
	if len(descriptors) == 0 {
		return nil
	}

	byID := make(map[string]*vmetricsv1.MetricDescriptor, len(descriptors))
	placeholders := make([]string, 0, len(descriptors))
	args := []any{}
	for _, descriptor := range descriptors {
		byID[descriptor.Id] = descriptor
		placeholders = append(placeholders, "?")
		args = append(args, descriptor.Id)
	}

	where := []string{
		"a.descriptor_id IN (" + strings.Join(placeholders, ",") + ")",
	}
	if component != nil {
		if component.Type != "" {
			where = append(where, "s.component_type = ?")
			args = append(args, component.Type)
		}
		if component.Namespace != "" {
			where = append(where, "s.component_namespace = ?")
			args = append(args, component.Namespace)
		}
		if component.Name != "" {
			where = append(where, "s.component_name = ?")
			args = append(args, component.Name)
		}
	}

	query := `
SELECT
	a.descriptor_id,
	a.key,
	any_value(a.value_kind) AS value_kind,
	bit_or(a.source_mask) AS source_mask,
	approx_count_distinct(a.value_key) AS distinct_values
FROM metric_series_attributes a
JOIN metric_series s ON s.id = a.series_id
WHERE ` + strings.Join(where, " AND ") + `
GROUP BY a.descriptor_id, a.key
ORDER BY a.descriptor_id, a.key
`

	rows, err := s.s.database().QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	now := time.Now().UTC()
	for rows.Next() {
		var descriptorID, key, valueKind string
		var sourceMask int
		var distinct uint64
		if err := rows.Scan(&descriptorID, &key, &valueKind, &sourceMask, &distinct); err != nil {
			return err
		}

		descriptor := byID[descriptorID]
		if descriptor == nil {
			continue
		}

		filterable, filterReason := metricAttributeFilterCapability(key)
		groupable, groupReason := metricAttributeGroupCapability(key, distinct)
		distinctCopy := distinct
		descriptor.Attributes = append(descriptor.Attributes, &vmetricsv1.MetricAttributeDescriptor{
			Key:                     key,
			ValueKind:               attributeKindToProto(valueKind),
			Sources:                 attributeSources(sourceMask),
			Filterable:              filterable,
			FilterUnsupportedReason: filterReason,
			Groupable:               groupable,
			GroupUnsupportedReason:  groupReason,
			EstimatedDistinctValues: &distinctCopy,
			EstimateAsOf:            pbutils.Timestamp(now),
			EstimateLookback:        durationPB(attributeEstimateLookback),
		})
	}
	return rows.Err()
}

func attributeSources(mask int) []vmetricsv1.MetricAttributeDescriptor_Source {
	var ret []vmetricsv1.MetricAttributeDescriptor_Source
	if mask&attributeSourceResource != 0 {
		ret = append(ret, vmetricsv1.MetricAttributeDescriptor_RESOURCE)
	}
	if mask&attributeSourceScope != 0 {
		ret = append(ret, vmetricsv1.MetricAttributeDescriptor_SCOPE)
	}
	if mask&attributeSourceDataPoint != 0 {
		ret = append(ret, vmetricsv1.MetricAttributeDescriptor_DATA_POINT)
	}
	return ret
}

func metricAttributeFilterCapability(_ string) (bool, string) {
	return true, ""
}

func metricAttributeGroupCapability(_ string, _ uint64) (bool, string) {
	return true, ""
}

func (s *srvMetric) resolveDescriptor(ctx context.Context, q *querySpec) (*vmetricsv1.MetricDescriptor, error) {
	descriptors, err := s.loadDescriptorCandidates(ctx, q, false)
	if err != nil {
		return nil, err
	}
	if len(descriptors) == 0 {
		return nil, s.checkDescriptorGuards(ctx, q)
	}

	if len(descriptors) > 1 {
		active, err := s.loadDescriptorCandidates(ctx, q, true)
		if err != nil {
			return nil, err
		}

		switch {
		case len(active) == 1:
			descriptors = active
		case !q.req.Metric.Latest:
			return nil, status.Error(codes.FailedPrecondition,
				"metric name resolves to multiple incompatible descriptors; query by descriptorID")
		case len(active) > 1:
			descriptor, err := s.latestDescriptor(ctx, q, active)
			if err != nil {
				return nil, err
			}
			descriptors = []*vmetricsv1.MetricDescriptor{descriptor}
		default:
			descriptors = descriptors[:1]
		}
	}

	if err := s.populateDescriptorAttributes(ctx, descriptors, q.req.Component); err != nil {
		return nil, err
	}
	return descriptors[0], nil
}

func (s *srvMetric) checkDescriptorGuards(ctx context.Context, q *querySpec) error {
	notFoundErr := status.Error(codes.NotFound, "metric descriptor not found")
	metric := q.req.Metric
	if metric.Kind == vmetricsv1.MetricDescriptor_KIND_UNSET && metric.Unit == "" {
		return notFoundErr
	}

	unguarded := *q
	unguarded.req = &vmetricsv1.QueryMetricsRequest{
		Metric:    &vmetricsv1.MetricSelector{Selector: metric.Selector},
		Component: q.req.Component,
	}
	descriptors, err := s.loadDescriptorCandidates(ctx, &unguarded, false)
	if err != nil {
		return err
	}
	if len(descriptors) == 0 {
		return notFoundErr
	}

	return status.Error(codes.InvalidArgument, "metric kind or unit does not match descriptor")
}

func (s *srvMetric) latestDescriptor(ctx context.Context, q *querySpec,
	descriptors []*vmetricsv1.MetricDescriptor) (*vmetricsv1.MetricDescriptor, error) {
	var ret *vmetricsv1.MetricDescriptor
	var latest int64

	for _, descriptor := range descriptors {
		componentSQL, componentArgs := componentSeriesSQL(q.req.Component)
		args := append([]any{descriptor.Id}, componentArgs...)
		args = append(args, metricTimeToDB(q.from), metricTimeToDB(q.to), metricTimeToDB(q.snapshot))

		var timestamp sql.NullInt64
		if err := s.s.database().QueryRowContext(ctx, `
SELECT MAX(p.timestamp)
FROM `+pointTableForKind(descriptor.Kind)+` p
JOIN metric_series s ON s.id = p.series_id
WHERE s.descriptor_id = ?`+componentSQL+`
  AND p.timestamp >= ? AND p.timestamp < ? AND p.ingested_at <= ?
`, args...).Scan(&timestamp); err != nil {
			return nil, err
		}

		if ret == nil || (timestamp.Valid && timestamp.Int64 > latest) {
			ret = descriptor
			latest = timestamp.Int64
		}
	}

	return ret, nil
}

func (s *srvMetric) loadDescriptorCandidates(ctx context.Context, q *querySpec,
	activeOnly bool) ([]*vmetricsv1.MetricDescriptor, error) {
	where := []string{"1 = 1"}
	args := []any{}

	if descriptorID := strings.TrimSpace(q.req.Metric.GetDescriptorID()); descriptorID != "" {
		where = append(where, "d.id = ?")
		args = append(args, descriptorID)
	} else {
		where = append(where, "d.name = ?")
		args = append(args, strings.TrimSpace(q.req.Metric.GetName()))
	}
	if q.req.Metric.Kind != vmetricsv1.MetricDescriptor_KIND_UNSET {
		where = append(where, "d.kind = ?")
		args = append(args, kindToString(q.req.Metric.Kind))
	}
	if q.req.Metric.Unit != "" {
		where = append(where, "d.unit = ?")
		args = append(args, q.req.Metric.Unit)
	}

	if activeOnly {
		activeSQL, activeArgs := descriptorActiveSeriesSQL("d", q.req.Component, q.from, q.to, q.snapshot)
		where = append(where, activeSQL)
		args = append(args, activeArgs...)
	} else {
		componentWhere, componentArgs := descriptorComponentSQL(q.req.Component, q.snapshot)
		where = append(where, componentWhere...)
		args = append(args, componentArgs...)
	}

	query := `
SELECT
	d.id, d.name, d.kind, d.number_value_type, d.unit, d.description, d.temporality,
	d.scope_name, d.scope_version, d.scope_schema_url, CAST(d.explicit_bounds AS VARCHAR),
	d.exp_min_scale, d.exp_max_scale, d.exp_zero_threshold_min, d.exp_zero_threshold_max
FROM metric_descriptors d
WHERE ` + strings.Join(where, " AND ") + `
ORDER BY d.id
LIMIT ?
`
	args = append(args, maxDescriptorCandidates)

	rows, err := s.s.database().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ret []*vmetricsv1.MetricDescriptor
	for rows.Next() {
		descriptor, err := scanMetricDescriptor(rows)
		if err != nil {
			return nil, err
		}
		ret = append(ret, descriptor)
	}
	return ret, rows.Err()
}

func componentSeriesSQL(component *vmetricsv1.ComponentSelector) (string, []any) {
	componentSQL := ""
	args := []any{}
	if component != nil {
		if component.Type != "" {
			componentSQL += " AND s.component_type = ?"
			args = append(args, component.Type)
		}
		if component.Namespace != "" {
			componentSQL += " AND s.component_namespace = ?"
			args = append(args, component.Namespace)
		}
		if component.Name != "" {
			componentSQL += " AND s.component_name = ?"
			args = append(args, component.Name)
		}
	}
	return componentSQL, args
}

func descriptorActiveSeriesSQL(alias string, component *vmetricsv1.ComponentSelector,
	from, to, snapshot time.Time) (string, []any) {
	componentSQL, args := componentSeriesSQL(component)

	query := fmt.Sprintf(`EXISTS (
	SELECT 1
	FROM metric_series s
	WHERE s.descriptor_id = %[1]s.id%[2]s
	  AND (
		(%[1]s.kind IN ('COUNTER', 'UP_DOWN_COUNTER', 'GAUGE') AND EXISTS (
			SELECT 1 FROM metric_number_points p
			WHERE p.series_id = s.id AND p.timestamp >= ? AND p.timestamp < ? AND p.ingested_at <= ?
		)) OR
		(%[1]s.kind = 'HISTOGRAM' AND EXISTS (
			SELECT 1 FROM metric_histogram_points p
			WHERE p.series_id = s.id AND p.timestamp >= ? AND p.timestamp < ? AND p.ingested_at <= ?
		)) OR
		(%[1]s.kind = 'EXPONENTIAL_HISTOGRAM' AND EXISTS (
			SELECT 1 FROM metric_exponential_histogram_points p
			WHERE p.series_id = s.id AND p.timestamp >= ? AND p.timestamp < ? AND p.ingested_at <= ?
		))
	  )
)`, alias, componentSQL)
	args = append(args, metricTimeToDB(from), metricTimeToDB(to), metricTimeToDB(snapshot),
		metricTimeToDB(from), metricTimeToDB(to), metricTimeToDB(snapshot),
		metricTimeToDB(from), metricTimeToDB(to), metricTimeToDB(snapshot))
	return query, args
}

func (s *srvMetric) GetMetricsCapabilities(ctx context.Context,
	req *vmetricsv1.GetMetricsCapabilitiesRequest) (*vmetricsv1.GetMetricsCapabilitiesResponse, error) {
	_ = ctx
	_ = req

	return &vmetricsv1.GetMetricsCapabilitiesResponse{
		QueryLimits: &vmetricsv1.QueryLimits{
			MaximumTimeRange:         durationPB(rawMetricRetention),
			MinimumStep:              durationPB(minimumQueryStep),
			MaximumSeries:            maxSeriesPerQuery,
			MaximumPointsPerSeries:   maxPointsPerSeries,
			MaximumTotalPoints:       maxTotalPoints,
			MaximumGroupByAttributes: maxGroupByAttributes,
			MaximumFilters:           maxFilters,
			MaximumFilterValues:      maxFilterValues,
			MaximumSourceSeries:      maximumSourceSeries,
			MaximumRawHistogramRows:  maximumRawHistogramRowsPerQuery,
			MaximumRawNumberRows:     maximumRawNumberRowsPerQuery,
		},
		RetentionTiers: []*vmetricsv1.MetricRetentionTier{
			{
				Name:      "raw",
				Retention: durationPB(rawMetricRetention),
				Raw:       true,
			},
		},
		ServerTime: pbutils.Now(),
		IngestionLimits: &vmetricsv1.MetricIngestionLimits{
			MaximumDataPointsPerExport:          maxDataPointsPerExport,
			MaximumEffectiveAttributesPerSeries: maxAttributesPerPoint,
			MaximumAttributeKeyBytes:            maxAttributeKeyBytes,
			MaximumAttributeValueBytes:          maxAttributeValueBytes,
			MaximumSeriesLabelsBytes:            maxSeriesLabelsBytes,
			MaximumHistogramBuckets:             maxHistogramBuckets,
			MaximumQueuedExports:                maxQueuedExports,
			MaximumQueuedDataPoints:             uint64(maxQueuedDataPoints),
			MaximumQueuedEstimatedBytes:         uint64(maxQueuedEstimatedBytes),
			MaximumGRPCMessageBytes:             8 << 20,
			MaximumFutureSkew:                   durationPB(maximumFutureSkew),
			AcceptedPastWindow:                  durationPB(maximumPastSkew),
		},
		MetricKinds: []*vmetricsv1.MetricKindCapability{
			{
				Kind: vmetricsv1.MetricDescriptor_COUNTER,
				CounterFunctions: []vmetricsv1.CounterOperation_Function{
					vmetricsv1.CounterOperation_RAW,
					vmetricsv1.CounterOperation_RATE,
					vmetricsv1.CounterOperation_INCREASE,
				},
				SeriesAggregations: numberSeriesAggregations(),
			},
			{
				Kind:               vmetricsv1.MetricDescriptor_UP_DOWN_COUNTER,
				GaugeFunctions:     gaugeFunctions(),
				SeriesAggregations: numberSeriesAggregations(),
			},
			{
				Kind:               vmetricsv1.MetricDescriptor_GAUGE,
				GaugeFunctions:     gaugeFunctions(),
				SeriesAggregations: numberSeriesAggregations(),
			},
			{
				Kind:               vmetricsv1.MetricDescriptor_HISTOGRAM,
				HistogramFunctions: histogramFunctions(),
				SeriesAggregations: []vmetricsv1.QueryMetricsRequest_SeriesAggregation{
					vmetricsv1.QueryMetricsRequest_NONE,
					vmetricsv1.QueryMetricsRequest_MERGE,
				},
			},
			{
				Kind:               vmetricsv1.MetricDescriptor_EXPONENTIAL_HISTOGRAM,
				HistogramFunctions: histogramFunctions(),
				SeriesAggregations: []vmetricsv1.QueryMetricsRequest_SeriesAggregation{
					vmetricsv1.QueryMetricsRequest_NONE,
					vmetricsv1.QueryMetricsRequest_MERGE,
				},
			},
		},
	}, nil
}

func numberSeriesAggregations() []vmetricsv1.QueryMetricsRequest_SeriesAggregation {
	return []vmetricsv1.QueryMetricsRequest_SeriesAggregation{
		vmetricsv1.QueryMetricsRequest_NONE,
		vmetricsv1.QueryMetricsRequest_SUM,
		vmetricsv1.QueryMetricsRequest_AVG,
		vmetricsv1.QueryMetricsRequest_MIN,
		vmetricsv1.QueryMetricsRequest_MAX,
		vmetricsv1.QueryMetricsRequest_LAST,
	}
}

func gaugeFunctions() []vmetricsv1.GaugeOperation_Function {
	return []vmetricsv1.GaugeOperation_Function{
		vmetricsv1.GaugeOperation_LAST,
		vmetricsv1.GaugeOperation_AVG,
		vmetricsv1.GaugeOperation_MIN,
		vmetricsv1.GaugeOperation_MAX,
		vmetricsv1.GaugeOperation_SUM,
	}
}

func histogramFunctions() []vmetricsv1.HistogramOperation_Function {
	return []vmetricsv1.HistogramOperation_Function{
		vmetricsv1.HistogramOperation_BUCKETS,
		vmetricsv1.HistogramOperation_QUANTILE,
		vmetricsv1.HistogramOperation_AVG,
		vmetricsv1.HistogramOperation_COUNT,
		vmetricsv1.HistogramOperation_SUM,
		vmetricsv1.HistogramOperation_MIN,
		vmetricsv1.HistogramOperation_MAX,
	}
}
