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
	"fmt"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func newTestMemoryLimitedServer(t *testing.T, memoryLimit string) *srvMetric {
	t.Helper()

	database := filepath.Join(t.TempDir(), "metricstore.db")

	values := url.Values{}
	values.Set("access_mode", "read_write")
	values.Set("memory_limit", memoryLimit)
	values.Set("preserve_insertion_order", "false")
	values.Set("threads", "2")

	s := &Server{
		dbConfig:      &metricStoreDBConfig{dsn: database + "?" + values.Encode(), database: database},
		metadataCache: newMetadataCache(),
	}

	db, err := openMetricStoreDB(s.dbConfig)
	require.NoError(t, err)
	s.setDatabase(db)
	t.Cleanup(func() {
		if db := s.database(); db != nil {
			_ = db.Close()
		}
	})

	require.NoError(t, s.initDB(context.Background()))

	return &srvMetric{s: s}
}

func newTestMetadataMetrics(descriptors, seriesPerDescriptor int,
	attributes map[string]any) pmetric.Metrics {
	now := time.Now().UTC()

	metrics := pmetric.NewMetrics()
	rm := metrics.ResourceMetrics().AppendEmpty()
	putTestAttributes(rm.Resource().Attributes(), map[string]any{
		"octelium.component.type":      "vigil",
		"octelium.component.namespace": "octelium",
		"octelium.component.uid":       "octelium-vigil-1",
	})
	sm := rm.ScopeMetrics().AppendEmpty()
	sm.Scope().SetName("default")

	for d := 0; d < descriptors; d++ {
		metric := sm.Metrics().AppendEmpty()
		metric.SetName(fmt.Sprintf("octelium.test.metric_%02d", d))
		sum := metric.SetEmptySum()
		sum.SetIsMonotonic(true)
		sum.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)

		for i := 0; i < seriesPerDescriptor; i++ {
			point := sum.DataPoints().AppendEmpty()
			point.SetStartTimestamp(pcommon.NewTimestampFromTime(now.Add(-time.Hour)))
			point.SetTimestamp(pcommon.NewTimestampFromTime(now))
			point.SetIntValue(int64(i))

			if attributes != nil {
				putTestAttributes(point.Attributes(), attributes)
				continue
			}

			putTestAttributes(point.Attributes(), map[string]any{
				"service": fmt.Sprintf("svc-%d", i%13),
				"method":  fmt.Sprintf("m-%d", i%5),
				"status":  fmt.Sprintf("s-%d", i%3),
			})
		}
	}

	return metrics
}

func storeTestMetricsErr(t *testing.T, srv *srvMetric, metrics pmetric.Metrics) error {
	t.Helper()

	batch, err := buildMetricWriteBatch(metrics)
	require.NoError(t, err)
	batch.normalize()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	return srv.storeMetricWriteBatch(ctx, batch)
}

func TestUpsertMetricMetadataStoresEveryTable(t *testing.T) {
	srv := newTestSrvMetric(t)

	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(3, 4, nil)))

	assert.Equal(t, int64(3), testTableCount(t, srv.s, "metric_descriptors"))
	assert.Equal(t, int64(12), testTableCount(t, srv.s, "metric_series"))
	assert.Equal(t, int64(12), testTableCount(t, srv.s, "metric_number_points"))

	var seriesAttributes int
	require.NoError(t, srv.s.database().QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM metric_series_attributes WHERE key = 'service'`).Scan(&seriesAttributes))
	assert.Equal(t, 12, seriesAttributes)

	var attributeKeys int
	require.NoError(t, srv.s.database().QueryRowContext(context.Background(),
		`SELECT COUNT(DISTINCT key) FROM metric_attribute_keys`).Scan(&attributeKeys))
	assert.Equal(t, 6, attributeKeys)

	var labels string
	require.NoError(t, srv.s.database().QueryRowContext(context.Background(),
		`SELECT CAST(labels AS VARCHAR) FROM metric_series LIMIT 1`).Scan(&labels))
	assert.Contains(t, labels, "service")

	for _, table := range legacyMetricStagingTables {
		assert.False(t, testTableExists(t, srv.s, table), table)
	}
}

func TestUpsertMetricMetadataIsIdempotent(t *testing.T) {
	srv := newTestSrvMetric(t)
	ctx := context.Background()

	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(2, 3, nil)))

	var createdAt int64
	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT min(created_at) FROM metric_series`).Scan(&createdAt))

	var firstSeenAt int64
	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT min(first_seen_at) FROM metric_attribute_keys`).Scan(&firstSeenAt))

	descriptors := testTableCount(t, srv.s, "metric_descriptors")
	series := testTableCount(t, srv.s, "metric_series")
	seriesAttributes := testTableCount(t, srv.s, "metric_series_attributes")
	attributeKeys := testTableCount(t, srv.s, "metric_attribute_keys")

	time.Sleep(10 * time.Millisecond)
	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(2, 3, nil)))

	var cachedUpdatedAt int64
	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT min(updated_at) FROM metric_series`).Scan(&cachedUpdatedAt))
	assert.Equal(t, createdAt, cachedUpdatedAt)

	expireTestMetadataCache(srv.s.metadataCache)
	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(2, 3, nil)))

	assert.Equal(t, descriptors, testTableCount(t, srv.s, "metric_descriptors"))
	assert.Equal(t, series, testTableCount(t, srv.s, "metric_series"))
	assert.Equal(t, seriesAttributes, testTableCount(t, srv.s, "metric_series_attributes"))
	assert.Equal(t, attributeKeys, testTableCount(t, srv.s, "metric_attribute_keys"))

	var createdAtAfter int64
	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT min(created_at) FROM metric_series`).Scan(&createdAtAfter))
	assert.Equal(t, createdAt, createdAtAfter)

	var firstSeenAtAfter int64
	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT min(first_seen_at) FROM metric_attribute_keys`).Scan(&firstSeenAtAfter))
	assert.Equal(t, firstSeenAt, firstSeenAtAfter)

	var updatedAt int64
	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT min(updated_at) FROM metric_series`).Scan(&updatedAt))
	assert.Greater(t, updatedAt, createdAt)
}

func TestUpsertMetricMetadataMergesTheAttributeSourceMask(t *testing.T) {
	srv := newTestSrvMetric(t)
	ctx := context.Background()

	resourceOnly := newTestMetadataMetrics(1, 1, map[string]any{})
	putTestAttributes(resourceOnly.ResourceMetrics().At(0).Resource().Attributes(),
		map[string]any{"shared": "value"})
	require.NoError(t, storeTestMetricsErr(t, srv, resourceOnly))

	var mask int
	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT source_mask FROM metric_attribute_keys WHERE key = 'shared'`).Scan(&mask))
	assert.Equal(t, attributeSourceResource, mask)

	pointOnly := newTestMetadataMetrics(1, 1, map[string]any{"shared": "value"})
	require.NoError(t, storeTestMetricsErr(t, srv, pointOnly))

	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT source_mask FROM metric_attribute_keys WHERE key = 'shared'`).Scan(&mask))
	assert.Equal(t, attributeSourceResource|attributeSourceDataPoint, mask)

	var seriesMask int
	require.NoError(t, srv.s.database().QueryRowContext(ctx, `
SELECT max(source_mask) FROM metric_series_attributes WHERE key = 'shared'`).Scan(&seriesMask))
	assert.NotZero(t, seriesMask)
}

func TestUpsertMetricMetadataRejectsChangedAttributeValueKind(t *testing.T) {
	srv := newTestSrvMetric(t)

	require.NoError(t, storeTestMetricsErr(t, srv,
		newTestMetadataMetrics(1, 1, map[string]any{"mixed": "text"})))

	err := storeTestMetricsErr(t, srv,
		newTestMetadataMetrics(1, 1, map[string]any{"mixed": int64(7)}))
	require.NotNil(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, err.Error(), "changed value kind")

	srv.s.metadataCache.reset()
	err = storeTestMetricsErr(t, srv,
		newTestMetadataMetrics(1, 1, map[string]any{"mixed": int64(7)}))
	require.NotNil(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, err.Error(), "changed value kind from STRING to INT64")

	var kind string
	require.NoError(t, srv.s.database().QueryRowContext(context.Background(),
		`SELECT value_kind FROM metric_attribute_keys WHERE key = 'mixed'`).Scan(&kind))
	assert.Equal(t, "STRING", kind)
}

func TestUpsertMetricMetadataKeepsTheDescriptorDescription(t *testing.T) {
	srv := newTestSrvMetric(t)
	ctx := context.Background()

	described := newTestMetadataMetrics(1, 1, nil)
	described.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).
		SetDescription("the original description")
	require.NoError(t, storeTestMetricsErr(t, srv, described))

	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(1, 1, nil)))

	var description string
	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT description FROM metric_descriptors`).Scan(&description))
	assert.Equal(t, "the original description", description)

	updated := newTestMetadataMetrics(1, 1, nil)
	updated.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).
		SetDescription("a newer description")
	require.NoError(t, storeTestMetricsErr(t, srv, updated))

	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT description FROM metric_descriptors`).Scan(&description))
	assert.Equal(t, "a newer description", description)
}

func TestStoreMetricWriteBatchRollsBackOnFailure(t *testing.T) {
	srv := newTestSrvMetric(t)

	require.NoError(t, storeTestMetricsErr(t, srv,
		newTestMetadataMetrics(1, 1, map[string]any{"mixed": "text"})))

	descriptors := testTableCount(t, srv.s, "metric_descriptors")
	points := testTableCount(t, srv.s, "metric_number_points")

	conflicting := newTestMetadataMetrics(2, 2, map[string]any{"mixed": int64(7)})
	require.NotNil(t, storeTestMetricsErr(t, srv, conflicting))

	assert.Equal(t, descriptors, testTableCount(t, srv.s, "metric_descriptors"))
	assert.Equal(t, points, testTableCount(t, srv.s, "metric_number_points"))
}

func TestStoreLargeMetadataBatchWithinTheMemoryLimit(t *testing.T) {
	srv := newTestMemoryLimitedServer(t, "256MB")

	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(20, 20, nil)))

	assert.Equal(t, int64(20), testTableCount(t, srv.s, "metric_descriptors"))
	assert.Equal(t, int64(400), testTableCount(t, srv.s, "metric_series"))
	assert.Equal(t, int64(400), testTableCount(t, srv.s, "metric_number_points"))
	assert.Equal(t, int64(2400), testTableCount(t, srv.s, "metric_series_attributes"))

	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(20, 20, nil)))
	assert.Equal(t, int64(400), testTableCount(t, srv.s, "metric_series"))
}

func testTableExists(t *testing.T, s *Server, table string) bool {
	t.Helper()

	var count int
	require.NoError(t, s.database().QueryRowContext(context.Background(), `
SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'main' AND table_name = ?
`, table).Scan(&count))

	return count > 0
}

func expireTestMetadataCache(c *metadataCache) {
	c.mu.Lock()
	defer c.mu.Unlock()

	expired := time.Now().UTC().Add(-2 * metadataRefreshInterval)
	for _, item := range c.descriptors {
		item.refreshedAt = expired
	}
	for _, item := range c.series {
		item.refreshedAt = expired
	}
	for _, item := range c.attributes {
		item.refreshedAt = expired
	}
}

func testMetadataUpdatedAt(t *testing.T, s *Server) []int64 {
	t.Helper()

	var descriptors, series, seriesAttributes, attributeKeys int64
	require.NoError(t, s.database().QueryRowContext(context.Background(), `
SELECT
	(SELECT max(updated_at) FROM metric_descriptors),
	(SELECT max(updated_at) FROM metric_series),
	(SELECT max(updated_at) FROM metric_series_attributes),
	(SELECT max(last_seen_at) FROM metric_attribute_keys)
`).Scan(&descriptors, &series, &seriesAttributes, &attributeKeys))

	return []int64{descriptors, series, seriesAttributes, attributeKeys}
}

func newTestMetadataBatch(t *testing.T, metrics pmetric.Metrics) *metricWriteBatch {
	t.Helper()

	batch, err := buildMetricWriteBatch(metrics)
	require.NoError(t, err)
	batch.normalize()

	return batch
}

func TestMetadataCacheSkipsCommittedMetadata(t *testing.T) {
	cache := newMetadataCache()
	now := time.Now().UTC()
	batch := newTestMetadataBatch(t, newTestMetadataMetrics(2, 3, nil))

	pending, err := cache.pending(batch, now)
	require.NoError(t, err)
	assert.Len(t, pending.descriptors, 2)
	assert.Len(t, pending.series, 6)
	assert.Len(t, pending.attributes, len(batch.attributes))
	assert.Empty(t, pending.numberPoints)

	pending, err = cache.pending(batch, now)
	require.NoError(t, err)
	assert.Len(t, pending.series, 6)

	cache.commit(pending, now)
	assert.Equal(t, metadataCacheStats{descriptors: 2, series: 6, attributes: len(batch.attributes)}, cache.stats())

	pending, err = cache.pending(newTestMetadataBatch(t, newTestMetadataMetrics(2, 3, nil)), now.Add(time.Minute))
	require.NoError(t, err)
	assert.Empty(t, pending.descriptors)
	assert.Empty(t, pending.series)
	assert.Empty(t, pending.attributes)

	pending, err = cache.pending(newTestMetadataBatch(t, newTestMetadataMetrics(2, 4, nil)), now.Add(time.Minute))
	require.NoError(t, err)
	assert.Empty(t, pending.descriptors)
	assert.Len(t, pending.series, 2)
	assert.Empty(t, pending.attributes)
}

func TestMetadataCacheRefreshesStaleMetadata(t *testing.T) {
	cache := newMetadataCache()
	now := time.Now().UTC()
	batch := newTestMetadataBatch(t, newTestMetadataMetrics(1, 2, nil))

	pending, err := cache.pending(batch, now)
	require.NoError(t, err)
	cache.commit(pending, now)

	pending, err = cache.pending(batch, now.Add(metadataRefreshInterval-time.Second))
	require.NoError(t, err)
	assert.Empty(t, pending.series)

	pending, err = cache.pending(batch, now.Add(metadataRefreshInterval))
	require.NoError(t, err)
	assert.Len(t, pending.descriptors, 1)
	assert.Len(t, pending.series, 2)
	assert.Len(t, pending.attributes, len(batch.attributes))

	cache.commit(pending, now.Add(metadataRefreshInterval))
	pending, err = cache.pending(batch, now.Add(metadataRefreshInterval+time.Second))
	require.NoError(t, err)
	assert.Empty(t, pending.descriptors)
	assert.Empty(t, pending.series)
	assert.Empty(t, pending.attributes)
}

func TestMetadataCacheWritesChangedDescriptors(t *testing.T) {
	cache := newMetadataCache()
	now := time.Now().UTC()
	scale := int32(2)
	threshold := 0.5
	descriptor := &descriptorRecord{
		id:                  "descriptor-1",
		description:         "described",
		expMinimumScale:     &scale,
		expMaximumScale:     &scale,
		expMinimumThreshold: &threshold,
		expMaximumThreshold: &threshold,
	}

	batch := newMetricWriteBatch()
	batch.descriptors[descriptor.id] = descriptor
	cache.commit(batch, now)

	scale = 7
	threshold = 9
	pending, err := cache.pending(batch, now)
	require.NoError(t, err)
	assert.Len(t, pending.descriptors, 1)

	for _, tc := range []struct {
		name     string
		incoming descriptorRecord
		written  bool
	}{
		{"EmptyDescription", descriptorRecord{}, false},
		{"SameDescription", descriptorRecord{description: "described"}, false},
		{"NewDescription", descriptorRecord{description: "changed"}, true},
		{"SameScale", descriptorRecord{expMinimumScale: new(int32(2)), expMaximumScale: new(int32(2))}, false},
		{"SmallerScale", descriptorRecord{expMinimumScale: new(int32(1)), expMaximumScale: new(int32(1))}, true},
		{"LargerScale", descriptorRecord{expMinimumScale: new(int32(3)), expMaximumScale: new(int32(3))}, true},
		{"SameThreshold", descriptorRecord{expMinimumThreshold: new(0.5), expMaximumThreshold: new(0.5)}, false},
		{"SmallerThreshold", descriptorRecord{expMinimumThreshold: new(0.25), expMaximumThreshold: new(0.25)}, true},
		{"LargerThreshold", descriptorRecord{expMinimumThreshold: new(1.0), expMaximumThreshold: new(1.0)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			incoming := tc.incoming
			incoming.id = descriptor.id
			batch := newMetricWriteBatch()
			batch.descriptors[incoming.id] = &incoming

			pending, err := cache.pending(batch, now)
			require.NoError(t, err)
			assert.Equal(t, tc.written, len(pending.descriptors) == 1)
		})
	}

	batch = newMetricWriteBatch()
	batch.descriptors[descriptor.id] = &descriptorRecord{
		id:              descriptor.id,
		expMinimumScale: new(int32(1)),
		expMaximumScale: new(int32(3)),
	}
	cache.commit(batch, now)

	batch.descriptors[descriptor.id] = &descriptorRecord{
		id:              descriptor.id,
		description:     "described",
		expMinimumScale: new(int32(2)),
		expMaximumScale: new(int32(3)),
	}
	pending, err = cache.pending(batch, now)
	require.NoError(t, err)
	assert.Empty(t, pending.descriptors)
}

func TestMetadataCacheWritesNewSourceMasks(t *testing.T) {
	cache := newMetadataCache()
	now := time.Now().UTC()

	resourceOnly := newTestMetadataMetrics(1, 1, map[string]any{})
	putTestAttributes(resourceOnly.ResourceMetrics().At(0).Resource().Attributes(),
		map[string]any{"shared": "value"})
	batch := newTestMetadataBatch(t, resourceOnly)
	cache.commit(batch, now)

	pending, err := cache.pending(newTestMetadataBatch(t, resourceOnly), now)
	require.NoError(t, err)
	assert.Empty(t, pending.series)
	assert.Empty(t, pending.attributes)

	both := newTestMetadataMetrics(1, 1, map[string]any{"shared": "value"})
	putTestAttributes(both.ResourceMetrics().At(0).Resource().Attributes(),
		map[string]any{"shared": "value"})
	pending, err = cache.pending(newTestMetadataBatch(t, both), now)
	require.NoError(t, err)
	assert.Len(t, pending.series, 1)
	require.Len(t, pending.attributes, 1)
	for _, attr := range pending.attributes {
		assert.Equal(t, "shared", attr.key)
		assert.Equal(t, attributeSourceResource|attributeSourceDataPoint, attr.sourceMask)
	}

	cache.commit(pending, now)
	pending, err = cache.pending(newTestMetadataBatch(t, resourceOnly), now)
	require.NoError(t, err)
	assert.Empty(t, pending.series)
	assert.Empty(t, pending.attributes)
}

func TestMetadataCacheRejectsChangedAttributeValueKind(t *testing.T) {
	cache := newMetadataCache()
	now := time.Now().UTC()

	cache.commit(newTestMetadataBatch(t, newTestMetadataMetrics(1, 1, map[string]any{"mixed": "text"})), now)

	_, err := cache.pending(newTestMetadataBatch(t,
		newTestMetadataMetrics(1, 1, map[string]any{"mixed": int64(7)})), now.Add(2*metadataRefreshInterval))
	require.NotNil(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, err.Error(), "metric attribute mixed changed value kind from STRING to INT64")
}

func TestMetadataCacheIsBounded(t *testing.T) {
	cache := newMetadataCache()
	now := time.Now().UTC()

	batch := newMetricWriteBatch()
	for i := 0; i < maxCachedSeries+10; i++ {
		id := fmt.Sprintf("series-%d", i)
		batch.series[id] = &seriesRecord{id: id}
	}
	cache.commit(batch, now)
	assert.Equal(t, maxCachedSeries, cache.stats().series)

	pending, err := cache.pending(batch, now)
	require.NoError(t, err)
	assert.Len(t, pending.series, 10)

	fresh := newMetricWriteBatch()
	fresh.series["series-fresh"] = &seriesRecord{id: "series-fresh"}
	cache.commit(fresh, now.Add(time.Minute))
	_, ok := cache.series["series-fresh"]
	assert.False(t, ok)

	cache.commit(fresh, now.Add(metadataRefreshInterval))
	assert.Equal(t, 1, cache.stats().series)
	_, ok = cache.series["series-fresh"]
	assert.True(t, ok)
}

func TestNilMetadataCacheWritesEverything(t *testing.T) {
	var cache *metadataCache
	batch := newTestMetadataBatch(t, newTestMetadataMetrics(1, 2, nil))

	pending, err := cache.pending(batch, time.Now())
	require.NoError(t, err)
	assert.Same(t, batch, pending)

	cache.commit(batch, time.Now())
	cache.reset()
	assert.Equal(t, metadataCacheStats{}, cache.stats())
}

func TestStoreMetricWriteBatchSkipsCachedMetadata(t *testing.T) {
	srv := newTestSrvMetric(t)
	ctx := context.Background()

	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(2, 3, nil)))
	updatedAt := testMetadataUpdatedAt(t, srv.s)

	time.Sleep(10 * time.Millisecond)
	metrics := newTestMetadataMetrics(2, 3, nil)
	require.NoError(t, storeTestMetricsErr(t, srv, metrics))
	assert.Equal(t, updatedAt, testMetadataUpdatedAt(t, srv.s))
	assert.Equal(t, int64(12), testTableCount(t, srv.s, "metric_number_points"))
	assert.Equal(t, uint64(2), srv.storedBatches.Load())
	assert.Equal(t, uint64(6), srv.upsertedSeries.Load())

	time.Sleep(10 * time.Millisecond)
	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(2, 4, nil)))
	assert.Equal(t, int64(8), testTableCount(t, srv.s, "metric_series"))
	assert.Equal(t, int64(20), testTableCount(t, srv.s, "metric_number_points"))
	assert.Equal(t, uint64(8), srv.upsertedSeries.Load())

	var refreshed int
	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM metric_series WHERE updated_at > ?`, updatedAt[1]).Scan(&refreshed))
	assert.Equal(t, 2, refreshed)

	expireTestMetadataCache(srv.s.metadataCache)
	time.Sleep(10 * time.Millisecond)
	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(2, 4, nil)))
	refreshedAt := testMetadataUpdatedAt(t, srv.s)
	for i := range updatedAt {
		assert.Greater(t, refreshedAt[i], updatedAt[i])
	}
	require.NoError(t, srv.s.database().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM metric_series WHERE updated_at = ?`, refreshedAt[1]).Scan(&refreshed))
	assert.Equal(t, 8, refreshed)
	assert.Equal(t, uint64(4), srv.storedBatches.Load())
	assert.Equal(t, uint64(16), srv.upsertedSeries.Load())
}

func TestStoreMetricWriteBatchDoesNotCacheRolledBackMetadata(t *testing.T) {
	srv := newTestSrvMetric(t)

	metrics := newTestMetadataMetrics(1, 1, map[string]any{"state": "ok"})
	sm := metrics.ResourceMetrics().At(0).ScopeMetrics().At(0)
	metric := sm.Metrics().AppendEmpty()
	metric.SetName("octelium.test.metric_00")
	metric.SetEmptyGauge()
	point := metric.Gauge().DataPoints().AppendEmpty()
	point.SetTimestamp(pcommon.NewTimestampFromTime(time.Now().UTC()))
	point.SetIntValue(1)

	_, err := srv.s.database().Exec(`CREATE OR REPLACE TABLE metric_number_points (
	point_id VARCHAR NOT NULL,
	timestamp BIGINT NOT NULL,
	ingested_at BIGINT NOT NULL,
	start_timestamp BIGINT,
	series_id VARCHAR NOT NULL,
	number_int BIGINT CHECK (number_int <> 1),
	number_double DOUBLE
)`)
	require.NoError(t, err)

	require.ErrorContains(t, storeTestMetricsErr(t, srv, metrics), "CHECK constraint failed")
	assert.Equal(t, metadataCacheStats{}, srv.s.metadataCache.stats())
	assert.Zero(t, testTableCount(t, srv.s, "metric_series"))

	point.SetIntValue(2)
	require.NoError(t, storeTestMetricsErr(t, srv, metrics))
	assert.Equal(t, int64(2), testTableCount(t, srv.s, "metric_descriptors"))
	assert.Equal(t, int64(2), testTableCount(t, srv.s, "metric_series"))
	assert.Equal(t, int64(2), testTableCount(t, srv.s, "metric_number_points"))
	assert.Equal(t, 2, srv.s.metadataCache.stats().series)
}

func TestOrphanedMetadataCleanupResetsTheMetadataCache(t *testing.T) {
	s := newTestStorageServer(t)
	srv := &srvMetric{s: s}
	ctx := context.Background()

	metrics := newTestMetadataMetrics(1, 2, nil)
	require.NoError(t, storeTestMetricsErr(t, srv, metrics))
	require.Equal(t, 2, s.metadataCache.stats().series)

	old := metricTimeToDB(time.Now().UTC().Add(-3 * rawMetricRetention))
	for _, statement := range []string{
		`UPDATE metric_number_points SET ingested_at = ?`,
		`UPDATE metric_descriptors SET updated_at = ?`,
		`UPDATE metric_series SET updated_at = ?`,
		`UPDATE metric_series_attributes SET updated_at = ?`,
		`UPDATE metric_attribute_keys SET last_seen_at = ?`,
	} {
		_, err := s.database().ExecContext(ctx, statement, old)
		require.NoError(t, err)
	}

	require.NoError(t, s.applyRetention(ctx))
	for _, table := range []string{
		"metric_number_points", "metric_descriptors", "metric_series",
		"metric_series_attributes", "metric_attribute_keys",
	} {
		assert.Zero(t, testTableCount(t, s, table), table)
	}
	assert.Equal(t, metadataCacheStats{}, s.metadataCache.stats())

	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(1, 2, nil)))
	assert.Equal(t, int64(1), testTableCount(t, s, "metric_descriptors"))
	assert.Equal(t, int64(2), testTableCount(t, s, "metric_series"))
	assert.Equal(t, int64(2), testTableCount(t, s, "metric_number_points"))
	assert.NotZero(t, testTableCount(t, s, "metric_series_attributes"))
	assert.NotZero(t, testTableCount(t, s, "metric_attribute_keys"))
}

func TestDatabaseReopenResetsTheMetadataCache(t *testing.T) {
	s := newTestStorageServer(t)
	srv := &srvMetric{s: s}

	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(1, 2, nil)))
	require.NotEqual(t, metadataCacheStats{}, s.metadataCache.stats())

	s.reopenDatabase(context.Background())
	assert.Equal(t, metadataCacheStats{}, s.metadataCache.stats())

	require.NoError(t, storeTestMetricsErr(t, srv, newTestMetadataMetrics(1, 2, nil)))
	assert.Equal(t, int64(2), testTableCount(t, s, "metric_series"))
}

func TestStoreMetricWriteBatchSerializesWithOrphanedMetadataCleanup(t *testing.T) {
	s := newTestStorageServer(t)
	srv := &srvMetric{s: s}
	ctx := context.Background()

	batch := newTestMetadataBatch(t, newTestMetadataMetrics(1, 1, nil))
	s.metadataMu.Lock()
	stored := make(chan error, 1)
	go func() {
		stored <- srv.storeMetricWriteBatch(ctx, batch)
	}()

	select {
	case err := <-stored:
		t.Fatalf("the metricstore write did not wait for the metadata lock: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	s.metadataMu.Unlock()
	require.NoError(t, <-stored)

	cleaned := make(chan error, 1)
	s.metadataMu.Lock()
	go func() {
		cleaned <- s.deleteOrphanedMetricMetadata(ctx, time.Now().UTC().Add(-time.Hour))
	}()

	select {
	case err := <-cleaned:
		t.Fatalf("the orphaned metadata cleanup did not wait for the metadata lock: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	s.metadataMu.Unlock()
	require.NoError(t, <-cleaned)
	assert.Equal(t, int64(1), testTableCount(t, s, "metric_series"))
}

func TestStoredSeriesLabelsMatchTheCanonicalJSON(t *testing.T) {
	srv := newTestSrvMetric(t)

	metrics := newTestMetadataMetrics(1, 1, map[string]any{
		"html":    "<a href=\"x\">&</a>",
		"enabled": true,
		"attempt": int64(3),
	})
	batch := newTestMetadataBatch(t, metrics)
	require.Len(t, batch.series, 1)
	var expected string
	for _, series := range batch.series {
		assert.Empty(t, series.labelsJSON)
		var err error
		expected, err = storedAttributesJSON(series.labels)
		require.NoError(t, err)
	}

	require.NoError(t, storeTestMetricsErr(t, srv, metrics))

	var labels string
	require.NoError(t, srv.s.database().QueryRow(
		`SELECT CAST(labels AS VARCHAR) FROM metric_series`).Scan(&labels))
	assert.JSONEq(t, expected, labels)
}

func TestCheckMetricAttributeKeyKindsAcrossDescriptorChunks(t *testing.T) {
	db := newTestDuckDB(t)
	ctx := context.Background()

	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer conn.Close()

	batch := newMetricWriteBatch()
	for i := 0; i <= maxAttributeKindCheckDescriptors; i++ {
		descriptorID := fmt.Sprintf("descriptor-%04d", i)
		_, err := conn.ExecContext(ctx, `
INSERT INTO metric_attribute_keys (
	descriptor_id, key, value_kind, source_mask, first_seen_at, last_seen_at
) VALUES (?, 'mixed', 'STRING', 1, 0, 0)
`, descriptorID)
		require.NoError(t, err)
		batch.attributes[attributeRecordKey(descriptorID, "mixed")] = &attributeKeyRecord{
			descriptorID: descriptorID,
			key:          "mixed",
			valueKind:    "STRING",
			sourceMask:   attributeSourceDataPoint,
		}
	}
	batch.attributes[attributeRecordKey("descriptor-new", "mixed")] = &attributeKeyRecord{
		descriptorID: "descriptor-new",
		key:          "mixed",
		valueKind:    "INT64",
	}

	require.NoError(t, checkMetricAttributeKeyKinds(ctx, conn, batch))

	last := fmt.Sprintf("descriptor-%04d", maxAttributeKindCheckDescriptors)
	batch.attributes[attributeRecordKey(last, "mixed")].valueKind = "INT64"
	err = checkMetricAttributeKeyKinds(ctx, conn, batch)
	require.NotNil(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, err.Error(), "metric attribute mixed changed value kind from STRING to INT64")
}
