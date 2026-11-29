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
	"net"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetricsv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func newTestSrvMetric(t *testing.T) *srvMetric {
	return &srvMetric{s: &Server{db: newTestDuckDB(t), metadataCache: newMetadataCache()}}
}

func putTestAttributes(attrs pcommon.Map, values map[string]any) {
	for key, value := range values {
		switch typed := value.(type) {
		case string:
			attrs.PutStr(key, typed)
		case bool:
			attrs.PutBool(key, typed)
		case int64:
			attrs.PutInt(key, typed)
		}
	}
}

func newVigilResourceMetrics() (pmetric.Metrics, pmetric.ScopeMetrics) {
	return newVigilReplicaMetrics("octelium-vigil-1")
}

func newVigilReplicaMetrics(uid string) (pmetric.Metrics, pmetric.ScopeMetrics) {
	metrics := pmetric.NewMetrics()
	rm := metrics.ResourceMetrics().AppendEmpty()
	putTestAttributes(rm.Resource().Attributes(), map[string]any{
		"octelium.component.type":      "vigil",
		"octelium.component.namespace": "octelium",
		"octelium.component.uid":       uid,
		"octelium.region.name":         "default",
	})

	sm := rm.ScopeMetrics().AppendEmpty()
	sm.Scope().SetName("default")

	return metrics, sm
}

func appendTestCounter(sm pmetric.ScopeMetrics, name string, start, at time.Time,
	value int64, attrs map[string]any) {
	metric := sm.Metrics().AppendEmpty()
	metric.SetName(name)

	sum := metric.SetEmptySum()
	sum.SetIsMonotonic(true)
	sum.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)

	point := sum.DataPoints().AppendEmpty()
	point.SetStartTimestamp(pcommon.NewTimestampFromTime(start))
	point.SetTimestamp(pcommon.NewTimestampFromTime(at))
	point.SetIntValue(value)
	putTestAttributes(point.Attributes(), attrs)
}

func appendTestUpDownCounter(sm pmetric.ScopeMetrics, name string, start, at time.Time,
	value int64, attrs map[string]any) {
	metric := sm.Metrics().AppendEmpty()
	metric.SetName(name)

	sum := metric.SetEmptySum()
	sum.SetIsMonotonic(false)
	sum.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)

	point := sum.DataPoints().AppendEmpty()
	point.SetStartTimestamp(pcommon.NewTimestampFromTime(start))
	point.SetTimestamp(pcommon.NewTimestampFromTime(at))
	point.SetIntValue(value)
	putTestAttributes(point.Attributes(), attrs)
}

func appendTestHistogram(sm pmetric.ScopeMetrics, name, unit string, start, at time.Time) {
	metric := sm.Metrics().AppendEmpty()
	metric.SetName(name)
	metric.SetUnit(unit)

	histogram := metric.SetEmptyHistogram()
	histogram.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)

	point := histogram.DataPoints().AppendEmpty()
	point.SetStartTimestamp(pcommon.NewTimestampFromTime(start))
	point.SetTimestamp(pcommon.NewTimestampFromTime(at))
	point.ExplicitBounds().FromRaw([]float64{10, 100})
	point.BucketCounts().FromRaw([]uint64{1, 1, 1})
	point.SetCount(3)
	point.SetSum(100)
}

func storeTestMetrics(t *testing.T, s *srvMetric, metrics pmetric.Metrics) {
	t.Helper()

	_, _, err := inspectMetrics(metrics)
	require.NoError(t, err)

	batch, err := buildMetricWriteBatch(metrics)
	require.NoError(t, err)
	batch.normalize()

	require.NoError(t, s.storeMetricWriteBatch(context.Background(), batch))
}

func testMetricTimeRange(from, to time.Time) *vmetricsv1.TimeRange {
	return &vmetricsv1.TimeRange{
		From: pbutils.Timestamp(from),
		To:   pbutils.Timestamp(to),
	}
}

func testMetricStep() *metav1.Duration {
	return &metav1.Duration{Type: &metav1.Duration_Minutes{Minutes: 1}}
}

func TestVigilRequestAttributesAreQueryable(t *testing.T) {
	s := newTestSrvMetric(t)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Minute)
	start := now.Add(-10 * time.Minute)

	for idx, at := range []time.Time{now.Add(-3 * time.Minute), now.Add(-time.Minute)} {
		metrics, sm := newVigilResourceMetrics()
		for _, status := range []string{"OK", "PERMISSION_DENIED"} {
			appendTestCounter(sm, "req.total", start, at, int64(idx+1)*10, map[string]any{
				"octelium.vigil.svc.name":    "svc",
				"octelium.vigil.svc.mode":    "GRPC",
				"state":                      "ALLOWED",
				"req.grpc.status":            status,
				"req.grpc.service_full_name": "octelium.api.main.core.v1.MainService",
				"req.grpc.method":            "GetService",
				"req.authenticated":          true,
			})
		}
		storeTestMetrics(t, s, metrics)
	}

	descriptors, err := s.ListMetricDescriptors(ctx, &vmetricsv1.ListMetricDescriptorsRequest{
		NamePrefix: "req.total",
	})
	require.NoError(t, err)
	require.Len(t, descriptors.Items, 1)

	byKey := map[string]*vmetricsv1.MetricAttributeDescriptor{}
	for _, attribute := range descriptors.Items[0].Attributes {
		byKey[attribute.Key] = attribute
	}

	for _, key := range []string{
		"req.grpc.status",
		"req.grpc.service_full_name",
		"req.grpc.method",
		"req.authenticated",
		"octelium.vigil.svc.mode",
		"state",
	} {
		attribute := byKey[key]
		require.NotNil(t, attribute, key)
		assert.True(t, attribute.Groupable, key)
		assert.True(t, attribute.Filterable, key)
		assert.Empty(t, attribute.GroupUnsupportedReason, key)
		assert.Empty(t, attribute.FilterUnsupportedReason, key)
	}

	assert.Equal(t, vmetricsv1.AttributeValue_BOOL, byKey["req.authenticated"].ValueKind)

	res, err := s.QueryMetrics(ctx, &vmetricsv1.QueryMetricsRequest{
		Metric: &vmetricsv1.MetricSelector{
			Selector: &vmetricsv1.MetricSelector_Name{Name: "req.total"},
			Kind:     vmetricsv1.MetricDescriptor_COUNTER,
		},
		TimeRange: testMetricTimeRange(now.Add(-10*time.Minute), now),
		Step:      testMetricStep(),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Counter{Counter: &vmetricsv1.CounterOperation{
				Function: vmetricsv1.CounterOperation_RATE,
			}},
		},
		GroupBy:           []string{"req.grpc.status"},
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_SUM,
	})
	require.NoError(t, err)
	assert.Len(t, res.Series, 2)

	res, err = s.QueryMetrics(ctx, &vmetricsv1.QueryMetricsRequest{
		Metric: &vmetricsv1.MetricSelector{
			Selector: &vmetricsv1.MetricSelector_Name{Name: "req.total"},
			Kind:     vmetricsv1.MetricDescriptor_COUNTER,
		},
		TimeRange: testMetricTimeRange(now.Add(-10*time.Minute), now),
		Step:      testMetricStep(),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Counter{Counter: &vmetricsv1.CounterOperation{
				Function: vmetricsv1.CounterOperation_RATE,
			}},
		},
		Filters: []*vmetricsv1.AttributeFilter{
			{
				Key:      "req.authenticated",
				Operator: vmetricsv1.AttributeFilter_EQ,
				Value: &vmetricsv1.AttributeValue{
					Value: &vmetricsv1.AttributeValue_BoolValue{BoolValue: true},
				},
			},
			{
				Key:      "req.grpc.status",
				Operator: vmetricsv1.AttributeFilter_EQ,
				Value: &vmetricsv1.AttributeValue{
					Value: &vmetricsv1.AttributeValue_StringValue{StringValue: "OK"},
				},
			},
		},
		GroupBy:           []string{"octelium.vigil.svc.mode"},
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_SUM,
	})
	require.NoError(t, err)
	assert.Len(t, res.Series, 1)
}

func TestVigilActiveSessionsAreSummedAcrossServices(t *testing.T) {
	s := newTestSrvMetric(t)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Minute)
	start := now.Add(-10 * time.Minute)
	at := now.Add(-time.Minute)

	metrics, sm := newVigilResourceMetrics()
	appendTestUpDownCounter(sm, "session.active", start, at, 3, map[string]any{
		"octelium.vigil.svc.name": "svc-tcp",
		"octelium.vigil.svc.mode": "TCP",
	})
	appendTestUpDownCounter(sm, "session.active", start, at, 4, map[string]any{
		"octelium.vigil.svc.name": "svc-ssh",
		"octelium.vigil.svc.mode": "SSH",
	})
	storeTestMetrics(t, s, metrics)

	res, err := s.QueryMetrics(ctx, &vmetricsv1.QueryMetricsRequest{
		Metric: &vmetricsv1.MetricSelector{
			Selector: &vmetricsv1.MetricSelector_Name{Name: "session.active"},
			Kind:     vmetricsv1.MetricDescriptor_UP_DOWN_COUNTER,
		},
		TimeRange: testMetricTimeRange(now.Add(-10*time.Minute), now),
		Step:      testMetricStep(),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Gauge{Gauge: &vmetricsv1.GaugeOperation{
				Function: vmetricsv1.GaugeOperation_LAST,
			}},
		},
		GroupBy:           []string{"octelium.component.type"},
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_SUM,
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)

	points := res.Series[0].GetNumber().Points
	require.Len(t, points, 1)
	assert.Equal(t, float64(7), points[0].GetAsDouble())
}

func TestVigilCatalogItemsResolveTheirGroupByKeys(t *testing.T) {
	s := newTestSrvMetric(t)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Minute)
	start := now.Add(-10 * time.Minute)
	at := now.Add(-time.Minute)

	metrics, sm := newVigilResourceMetrics()
	appendTestUpDownCounter(sm, "session.active", start, at, 2, map[string]any{
		"octelium.vigil.svc.name": "svc",
		"octelium.vigil.svc.mode": "TCP",
	})
	appendTestCounter(sm, "conn.rejected", start, at, 5, map[string]any{
		"octelium.vigil.svc.name": "svc",
		"octelium.vigil.svc.mode": "TCP",
		"stage":                   "UPSTREAM_DIAL",
	})
	storeTestMetrics(t, s, metrics)

	catalog, err := s.ListMetricCatalog(ctx, &vmetricsv1.ListMetricCatalogRequest{
		Component: &vmetricsv1.ComponentSelector{Type: "vigil"},
	})
	require.NoError(t, err)

	for _, item := range catalog.Items {
		if item.Id != "active_sessions" && item.Id != "rejected_connections_rate" {
			continue
		}

		res, err := s.QueryMetrics(ctx, &vmetricsv1.QueryMetricsRequest{
			Metric:            item.Metric,
			TimeRange:         testMetricTimeRange(now.Add(-10*time.Minute), now),
			Step:              item.DefaultStep,
			Operation:         item.DefaultOperation,
			GroupBy:           item.DefaultGroupBy,
			Filters:           item.DefaultFilters,
			SeriesAggregation: item.DefaultSeriesAggregation,
		})
		require.NoError(t, err, item.Id)
		assert.NotEmpty(t, res.Series, item.Id)
	}
}

func testTokensQuery(from, to time.Time, component *vmetricsv1.ComponentSelector,
	filters []*vmetricsv1.AttributeFilter) *vmetricsv1.QueryMetricsRequest {
	return &vmetricsv1.QueryMetricsRequest{
		Metric: &vmetricsv1.MetricSelector{
			Selector: &vmetricsv1.MetricSelector_Name{Name: "llm.tokens.input"},
			Kind:     vmetricsv1.MetricDescriptor_COUNTER,
		},
		Component: component,
		TimeRange: testMetricTimeRange(from, to),
		Step:      testMetricStep(),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Counter{Counter: &vmetricsv1.CounterOperation{
				Function: vmetricsv1.CounterOperation_RATE,
			}},
		},
		Filters:           filters,
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_SUM,
	}
}

func TestQuietTimeRangeReturnsAnEmptyResultInsteadOfNotFound(t *testing.T) {
	s := newTestSrvMetric(t)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Minute)
	component := &vmetricsv1.ComponentSelector{Type: "vigil", Namespace: "octelium"}

	metrics, sm := newVigilResourceMetrics()
	appendTestCounter(sm, "llm.tokens.input", now.Add(-3*time.Hour), now.Add(-2*time.Hour), 100,
		map[string]any{
			"octelium.vigil.svc.name": "svc-llm",
			"octelium.vigil.svc.mode": "LLM",
			"req.llm.model":           "claude-opus-5",
		})
	storeTestMetrics(t, s, metrics)

	res, err := s.QueryMetrics(ctx, testTokensQuery(now.Add(-4*time.Hour), now, component, nil))
	require.NoError(t, err)
	assert.NotEmpty(t, res.Series)

	res, err = s.QueryMetrics(ctx, testTokensQuery(now.Add(-15*time.Minute), now, component, nil))
	require.NoError(t, err)
	assert.Empty(t, res.Series)
	assert.NotNil(t, res.SourceDescriptor)

	res, err = s.QueryMetrics(ctx, testTokensQuery(now.Add(-4*time.Hour), now, component,
		[]*vmetricsv1.AttributeFilter{
			{
				Key:      "octelium.vigil.svc.name",
				Operator: vmetricsv1.AttributeFilter_EQ,
				Value: &vmetricsv1.AttributeValue{
					Value: &vmetricsv1.AttributeValue_StringValue{StringValue: "svc-other"},
				},
			},
		}))
	require.NoError(t, err)
	assert.Empty(t, res.Series)
}

func TestUnknownMetricNameStaysNotFound(t *testing.T) {
	s := newTestSrvMetric(t)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Minute)

	metrics, sm := newVigilResourceMetrics()
	appendTestCounter(sm, "llm.tokens.input", now.Add(-3*time.Hour), now.Add(-2*time.Hour), 100,
		map[string]any{"octelium.vigil.svc.name": "svc-llm"})
	storeTestMetrics(t, s, metrics)

	req := testTokensQuery(now.Add(-4*time.Hour), now, nil, nil)
	req.Metric.Selector = &vmetricsv1.MetricSelector_Name{Name: "llm.tokens.nonexistent"}

	_, err := s.QueryMetrics(ctx, req)
	require.Error(t, err)
	assert.Equal(t, codes.NotFound, status.Code(err))

	req = testTokensQuery(now.Add(-4*time.Hour), now,
		&vmetricsv1.ComponentSelector{Type: "rscserver"}, nil)

	_, err = s.QueryMetrics(ctx, req)
	require.Error(t, err)
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestAmbiguousMetricNameIsResolvedByComponent(t *testing.T) {
	s := newTestSrvMetric(t)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Minute)
	start, at := now.Add(-3*time.Hour), now.Add(-2*time.Hour)

	vigil, vigilScope := newVigilResourceMetrics()
	appendTestHistogram(vigilScope, "req.duration", "ms", start, at)
	storeTestMetrics(t, s, vigil)

	rscserver := pmetric.NewMetrics()
	rm := rscserver.ResourceMetrics().AppendEmpty()
	putTestAttributes(rm.Resource().Attributes(), map[string]any{
		"octelium.component.type":      "rscserver",
		"octelium.component.namespace": "octelium",
		"octelium.component.uid":       "octelium-rscserver-1",
	})
	rscserverScope := rm.ScopeMetrics().AppendEmpty()
	rscserverScope.Scope().SetName("default")
	appendTestHistogram(rscserverScope, "req.duration", "us", start, at)
	storeTestMetrics(t, s, rscserver)

	query := func(component *vmetricsv1.ComponentSelector, from time.Time) error {
		_, err := s.QueryMetrics(ctx, &vmetricsv1.QueryMetricsRequest{
			Metric: &vmetricsv1.MetricSelector{
				Selector: &vmetricsv1.MetricSelector_Name{Name: "req.duration"},
				Kind:     vmetricsv1.MetricDescriptor_HISTOGRAM,
			},
			Component: component,
			TimeRange: testMetricTimeRange(from, now),
			Step:      testMetricStep(),
			Operation: &vmetricsv1.QueryOperation{
				Type: &vmetricsv1.QueryOperation_Histogram{Histogram: &vmetricsv1.HistogramOperation{
					Function:  vmetricsv1.HistogramOperation_QUANTILE,
					Quantiles: []float64{0.95},
				}},
			},
			SeriesAggregation: vmetricsv1.QueryMetricsRequest_MERGE,
		})
		return err
	}

	assert.NoError(t, query(&vmetricsv1.ComponentSelector{Type: "vigil"}, now.Add(-4*time.Hour)))
	assert.NoError(t, query(&vmetricsv1.ComponentSelector{Type: "rscserver"}, now.Add(-4*time.Hour)))
	assert.NoError(t, query(&vmetricsv1.ComponentSelector{Type: "vigil"}, now.Add(-15*time.Minute)))

	err := query(nil, now.Add(-4*time.Hour))
	require.Error(t, err)
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
}

func testRefetchPoints(t *testing.T, s *srvMetric, from, to time.Time) []string {
	t.Helper()

	res, err := s.QueryMetrics(context.Background(), &vmetricsv1.QueryMetricsRequest{
		Metric: &vmetricsv1.MetricSelector{
			Selector: &vmetricsv1.MetricSelector_Name{Name: "req.total"},
			Kind:     vmetricsv1.MetricDescriptor_COUNTER,
		},
		TimeRange: testMetricTimeRange(from, to),
		Step:      testMetricStep(),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Counter{Counter: &vmetricsv1.CounterOperation{
				Function: vmetricsv1.CounterOperation_RATE,
			}},
		},
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_SUM,
		LimitBehavior:     vmetricsv1.QueryMetricsRequest_TRUNCATE,
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)

	ret := make([]string, 0)
	for _, point := range res.Series[0].GetNumber().Points {
		ret = append(ret, point.Timestamp.AsTime().Format(time.RFC3339Nano)+
			"="+formatQuantile(point.GetAsDouble()))
	}
	return ret
}

func TestQueryBucketsAreStableAcrossRefetches(t *testing.T) {
	s := newTestSrvMetric(t)

	base := time.Now().UTC().Truncate(time.Hour)
	start := base.Add(-2 * time.Hour)

	value := int64(0)
	for at := base.Add(-5 * time.Minute); at.Before(base); at = at.Add(10 * time.Second) {
		value += 5
		metrics, sm := newVigilResourceMetrics()
		appendTestCounter(sm, "req.total", start, at, value,
			map[string]any{"octelium.vigil.svc.name": "svc"})
		storeTestMetrics(t, s, metrics)
	}

	lookback := 6 * time.Hour
	expected := testRefetchPoints(t, s, base.Add(-lookback), base)
	assert.NotEmpty(t, expected)

	for _, skew := range []time.Duration{
		time.Second,
		15 * time.Second,
		30 * time.Second,
		59 * time.Second,
	} {
		assert.Equal(t, expected,
			testRefetchPoints(t, s, base.Add(-lookback).Add(skew), base.Add(skew)),
			skew.String())
	}
}

func TestAlignMetricTimeDown(t *testing.T) {
	step := time.Minute
	aligned := time.Date(2026, time.August, 22, 10, 30, 0, 0, time.UTC)

	assert.Equal(t, aligned, alignMetricTimeDown(aligned, step))
	assert.Equal(t, aligned, alignMetricTimeDown(aligned.Add(time.Second), step))
	assert.Equal(t, aligned, alignMetricTimeDown(aligned.Add(59*time.Second), step))
	assert.Equal(t, aligned.Add(step), alignMetricTimeDown(aligned.Add(step), step))

	value := aligned.Add(time.Second)
	assert.Equal(t, value, alignMetricTimeDown(value, 0))
}

func seedTestVigilCounter(t *testing.T, s *srvMetric, uid string, procStart time.Time,
	first time.Time, period time.Duration, samples int, perSample int64) {
	t.Helper()

	metrics, sm := newVigilReplicaMetrics(uid)
	value := int64(0)
	for i := 0; i < samples; i++ {
		value += perSample
		appendTestCounter(sm, "req.total", procStart, first.Add(time.Duration(i)*period), value,
			map[string]any{"octelium.vigil.svc.name": "svc"})
	}
	storeTestMetrics(t, s, metrics)
}

func testCounterPoints(t *testing.T, s *srvMetric, from, to time.Time, step *metav1.Duration,
	function vmetricsv1.CounterOperation_Function) []*vmetricsv1.NumberPoint {
	t.Helper()

	res, err := s.QueryMetrics(context.Background(), &vmetricsv1.QueryMetricsRequest{
		Metric:    &vmetricsv1.MetricSelector{Selector: &vmetricsv1.MetricSelector_Name{Name: "req.total"}},
		TimeRange: testMetricTimeRange(from, to),
		Step:      step,
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Counter{Counter: &vmetricsv1.CounterOperation{Function: function}},
		},
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_SUM,
		LimitBehavior:     vmetricsv1.QueryMetricsRequest_TRUNCATE,
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)
	return res.Series[0].GetNumber().Points
}

func TestQueryExcludesTheIncompleteTrailingBucket(t *testing.T) {
	s := newTestSrvMetric(t)

	base := time.Now().UTC().Truncate(time.Hour)
	procStart := base.Add(-2 * time.Hour)
	seedTestVigilCounter(t, s, "octelium-vigil-1", procStart,
		base.Add(-10*time.Minute), 10*time.Second, 60, 5)

	to := base.Add(-5 * time.Minute).Add(25 * time.Second)
	points := testCounterPoints(t, s, to.Add(-3*time.Minute), to,
		testMetricStep(), vmetricsv1.CounterOperation_RATE)

	require.NotEmpty(t, points)
	for _, point := range points {
		assert.False(t, point.Timestamp.AsTime().After(alignMetricTimeDown(to, time.Minute)),
			"bucket %s ends after the aligned query end", point.Timestamp.AsTime())
	}

	assert.Equal(t, alignMetricTimeDown(to, time.Minute), points[len(points)-1].Timestamp.AsTime())
	for _, point := range points {
		assert.InDelta(t, 0.5, point.GetAsDouble(), 0.0001)
	}
}

func TestCounterRateUsesTheCoveredSampleInterval(t *testing.T) {
	s := newTestSrvMetric(t)

	base := time.Now().UTC().Truncate(time.Hour)
	procStart := base.Add(-2 * time.Hour)
	seedTestVigilCounter(t, s, "octelium-vigil-1", procStart,
		base.Add(-10*time.Minute), 11*time.Second, 55, 11)

	points := testCounterPoints(t, s, base.Add(-5*time.Minute), base.Add(-1*time.Minute),
		testMetricStep(), vmetricsv1.CounterOperation_RATE)

	require.Len(t, points, 4)
	for _, point := range points {
		assert.InDelta(t, 1, point.GetAsDouble(), 0.0001,
			"bucket %s reports %v instead of the true 1 req/s",
			point.Timestamp.AsTime(), point.GetAsDouble())
	}
}

func TestCounterBucketsAreZeroFilled(t *testing.T) {
	s := newTestSrvMetric(t)

	base := time.Now().UTC().Truncate(time.Hour)
	procStart := base.Add(-2 * time.Hour)
	seedTestVigilCounter(t, s, "octelium-vigil-1", procStart,
		base.Add(-10*time.Minute), 10*time.Second, 30, 5)

	points := testCounterPoints(t, s, base.Add(-8*time.Minute), base.Add(-3*time.Minute),
		testMetricStep(), vmetricsv1.CounterOperation_RATE)

	require.Len(t, points, 5)
	for index, point := range points {
		assert.Equal(t, base.Add(time.Duration(index-8+1)*time.Minute), point.Timestamp.AsTime())
	}

	assert.InDelta(t, 0.5, points[0].GetAsDouble(), 0.0001)
	assert.InDelta(t, 0.5, points[1].GetAsDouble(), 0.0001)
	assert.Zero(t, points[3].GetAsDouble())
	assert.Zero(t, points[4].GetAsDouble())
}

func TestRetriedExportsAreStoredAndCountedOnce(t *testing.T) {
	s := newTestSrvMetric(t)

	base := time.Now().UTC().Truncate(time.Hour)
	procStart := base.Add(-2 * time.Hour)
	seedTestVigilCounter(t, s, "octelium-vigil-1", procStart,
		base.Add(-10*time.Minute), 10*time.Second, 60, 10)
	seedTestVigilCounter(t, s, "octelium-vigil-1", procStart,
		base.Add(-10*time.Minute), 10*time.Second, 60, 10)

	metrics, sm := newVigilResourceMetrics()
	appendTestHistogram(sm, "authorization.req.duration", "us", procStart, base.Add(-5*time.Minute))
	storeTestMetrics(t, s, metrics)
	storeTestMetrics(t, s, metrics)

	assert.Equal(t, int64(60), testTableCount(t, s.s, "metric_number_points"))
	assert.Equal(t, int64(1), testTableCount(t, s.s, "metric_histogram_points"))

	points := testCounterPoints(t, s, base.Add(-8*time.Minute), base.Add(-3*time.Minute),
		testMetricStep(), vmetricsv1.CounterOperation_RATE)

	require.Len(t, points, 5)
	for _, point := range points {
		assert.InDelta(t, 1, point.GetAsDouble(), 0.0001,
			"bucket %s reports %v instead of the true 1 req/s",
			point.Timestamp.AsTime(), point.GetAsDouble())
	}
}

func TestGaugeSumIsNotDilutedByAPartialBucket(t *testing.T) {
	s := newTestSrvMetric(t)

	base := time.Now().UTC().Truncate(time.Hour)
	procStart := base.Add(-2 * time.Hour)
	replicas := []struct {
		uid    string
		phase  time.Duration
		active int64
	}{
		{"octelium-vigil-1", 1 * time.Second, 4},
		{"octelium-vigil-2", 24 * time.Second, 3},
		{"octelium-vigil-3", 47 * time.Second, 5},
	}

	for _, replica := range replicas {
		metrics, sm := newVigilReplicaMetrics(replica.uid)
		for i := 0; i < 20; i++ {
			at := base.Add(-10 * time.Minute).Add(time.Duration(i)*time.Minute + replica.phase)
			appendTestUpDownCounter(sm, "req.active", procStart, at, replica.active,
				map[string]any{"octelium.vigil.svc.name": "svc"})
		}
		storeTestMetrics(t, s, metrics)
	}

	to := base.Add(-5 * time.Minute).Add(30 * time.Second)
	res, err := s.QueryMetrics(context.Background(), &vmetricsv1.QueryMetricsRequest{
		Metric:    &vmetricsv1.MetricSelector{Selector: &vmetricsv1.MetricSelector_Name{Name: "req.active"}},
		TimeRange: testMetricTimeRange(to.Add(-3*time.Minute), to),
		Step:      testMetricStep(),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Gauge{Gauge: &vmetricsv1.GaugeOperation{
				Function: vmetricsv1.GaugeOperation_LAST,
			}},
		},
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_SUM,
		LimitBehavior:     vmetricsv1.QueryMetricsRequest_TRUNCATE,
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)

	points := res.Series[0].GetNumber().Points
	require.NotEmpty(t, points)
	for _, point := range points {
		assert.Equal(t, float64(12), point.GetAsDouble(),
			"bucket %s only saw a subset of the replicas", point.Timestamp.AsTime())
	}
}

func TestQueryRangeShorterThanASingleStepIsRejected(t *testing.T) {
	s := newTestSrvMetric(t)

	base := time.Now().UTC().Truncate(time.Hour)
	procStart := base.Add(-2 * time.Hour)
	seedTestVigilCounter(t, s, "octelium-vigil-1", procStart,
		base.Add(-10*time.Minute), 10*time.Second, 30, 5)

	to := base.Add(-5 * time.Minute).Add(40 * time.Second)
	_, err := s.QueryMetrics(context.Background(), &vmetricsv1.QueryMetricsRequest{
		Metric:    &vmetricsv1.MetricSelector{Selector: &vmetricsv1.MetricSelector_Name{Name: "req.total"}},
		TimeRange: testMetricTimeRange(to.Add(-20*time.Second), to),
		Step:      testMetricStep(),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Counter{Counter: &vmetricsv1.CounterOperation{
				Function: vmetricsv1.CounterOperation_RATE,
			}},
		},
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_SUM,
		LimitBehavior:     vmetricsv1.QueryMetricsRequest_TRUNCATE,
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestQuerySpecBaselineLookbackIsBounded(t *testing.T) {
	from := time.Date(2026, time.August, 22, 10, 0, 0, 0, time.UTC)

	minute := &querySpec{from: from, to: from.Add(time.Hour), step: time.Minute}
	assert.Equal(t, from.Add(-minimumBaselineLookback), minute.baselineFrom())
	assert.Equal(t, int64(60), minute.bucketCount())

	hourly := &querySpec{from: from, to: from.Add(24 * time.Hour), step: 2 * time.Hour}
	assert.Equal(t, from.Add(-4*time.Hour), hourly.baselineFrom())
	assert.Equal(t, int64(12), hourly.bucketCount())

	raw := &querySpec{from: from, to: from.Add(time.Hour)}
	assert.Equal(t, from.Add(-minimumBaselineLookback), raw.baselineFrom())
	assert.Zero(t, raw.bucketCount())
}

func TestCounterBaselineIsTakenFromBeforeTheQueryWindow(t *testing.T) {
	s := newTestSrvMetric(t)

	base := time.Now().UTC().Truncate(time.Hour)
	procStart := base.Add(-2 * time.Hour)
	seedTestVigilCounter(t, s, "octelium-vigil-1", procStart,
		base.Add(-10*time.Minute), 10*time.Second, 60, 5)

	points := testCounterPoints(t, s, base.Add(-5*time.Minute), base.Add(-2*time.Minute),
		testMetricStep(), vmetricsv1.CounterOperation_INCREASE)

	require.Len(t, points, 3)
	for _, point := range points {
		assert.Equal(t, float64(30), point.GetAsDouble(),
			"bucket %s lost its baseline sample", point.Timestamp.AsTime())
	}
}

func newMetricStoreRPCConn(t *testing.T) (*grpc.ClientConn, *srvMetric) {
	t.Helper()
	s := &Server{db: newTestDuckDB(t), dbRecoverCh: make(chan struct{}, 1), metadataCache: newMetadataCache()}
	metric := s.newSrvMetric()
	done := make(chan struct{})
	go func() { defer close(done); metric.startProcessLoop(t.Context()) }()
	listener := bufconn.Listen(8 << 20)
	server := grpc.NewServer(grpc.MaxRecvMsgSize(8 << 20))
	pmetricotlp.RegisterGRPCServer(server, metric)
	vmetricsv1.RegisterMetricsServiceServer(server, metric)
	go server.Serve(listener)
	conn, err := grpc.NewClient("passthrough:///metricstore", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() {
		conn.Close()
		server.Stop()
		listener.Close()
		metric.stopAccepting()
		metric.closeQueue()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("metric processor did not drain")
		}
	})
	return conn, metric
}

func metricStoreAllKindsExport(at time.Time, index int) pmetricotlp.ExportRequest {
	metrics, sm := newVigilResourceMetrics()
	appendTestCounter(sm, "test.requests", at.Add(-time.Duration(index+1)*time.Minute), at, int64(100+index*10), nil)
	appendTestUpDownCounter(sm, "test.inflight", at.Add(-time.Duration(index+1)*time.Minute), at, int64(20+index), nil)
	gauge := sm.Metrics().AppendEmpty()
	gauge.SetName("test.gauge")
	point := gauge.SetEmptyGauge().DataPoints().AppendEmpty()
	point.SetTimestamp(pcommon.NewTimestampFromTime(at))
	point.SetDoubleValue(float64(2 + index))
	hist := sm.Metrics().AppendEmpty()
	hist.SetName("test.histogram")
	hist.SetUnit("ms")
	h := hist.SetEmptyHistogram()
	h.SetAggregationTemporality(pmetric.AggregationTemporalityDelta)
	hp := h.DataPoints().AppendEmpty()
	hp.SetTimestamp(pcommon.NewTimestampFromTime(at))
	hp.SetStartTimestamp(pcommon.NewTimestampFromTime(at.Add(-10 * time.Second)))
	hp.ExplicitBounds().FromRaw([]float64{1, 2})
	hp.BucketCounts().FromRaw([]uint64{1, 1, 1})
	hp.SetCount(3)
	hp.SetSum(6)
	hp.SetMin(0.5)
	hp.SetMax(3)
	exp := sm.Metrics().AppendEmpty()
	exp.SetName("test.exponential")
	exp.SetUnit("ms")
	e := exp.SetEmptyExponentialHistogram()
	e.SetAggregationTemporality(pmetric.AggregationTemporalityDelta)
	ep := e.DataPoints().AppendEmpty()
	ep.SetTimestamp(pcommon.NewTimestampFromTime(at))
	ep.SetStartTimestamp(pcommon.NewTimestampFromTime(at.Add(-10 * time.Second)))
	ep.SetScale(0)
	ep.SetZeroCount(1)
	ep.SetZeroThreshold(0.5)
	ep.Positive().SetOffset(0)
	ep.Positive().BucketCounts().FromRaw([]uint64{1, 1})
	ep.Negative().SetOffset(0)
	ep.Negative().BucketCounts().FromRaw([]uint64{1})
	ep.SetCount(4)
	ep.SetSum(3)
	ep.SetMin(-2)
	ep.SetMax(4)
	return pmetricotlp.NewExportRequestFromMetrics(metrics)
}

func TestMetricStoreRPCIngestionAndAllQueryKinds(t *testing.T) {
	conn, metric := newMetricStoreRPCConn(t)
	exporter := pmetricotlp.NewGRPCClient(conn)
	client := vmetricsv1.NewMetricsServiceClient(conn)
	base := time.Now().UTC().Truncate(time.Minute).Add(-5 * time.Minute)
	for i := range 3 {
		_, err := exporter.Export(t.Context(), metricStoreAllKindsExport(base.Add(time.Duration(i)*time.Minute+10*time.Second), i))
		require.NoError(t, err)
	}
	assert.EqualValues(t, 3, metric.acceptedExports.Load())
	assert.EqualValues(t, 15, metric.storedPoints.Load())
	descriptors, err := client.ListMetricDescriptors(t.Context(), &vmetricsv1.ListMetricDescriptorsRequest{})
	require.NoError(t, err)
	require.Len(t, descriptors.Items, 5)
	for _, descriptor := range descriptors.Items {
		assert.True(t, isValidContentID(descriptor.Id))
		assert.NotEmpty(t, descriptor.Name)
	}
	caps, err := client.GetMetricsCapabilities(t.Context(), &vmetricsv1.GetMetricsCapabilitiesRequest{})
	require.NoError(t, err)
	assert.EqualValues(t, maxSeriesPerQuery, caps.QueryLimits.MaximumSeries)
	assert.EqualValues(t, maxDataPointsPerExport, caps.IngestionLimits.MaximumDataPointsPerExport)
	query := func(t *testing.T, name string, operation *vmetricsv1.QueryOperation, aggregation vmetricsv1.QueryMetricsRequest_SeriesAggregation) *vmetricsv1.QueryMetricsResponse {
		t.Helper()
		req := &vmetricsv1.QueryMetricsRequest{
			Metric:             &vmetricsv1.MetricSelector{Selector: &vmetricsv1.MetricSelector_Name{Name: name}},
			TimeRange:          testMetricTimeRange(base, base.Add(3*time.Minute)),
			Step:               testMetricStep(),
			Operation:          operation,
			SeriesAggregation:  aggregation,
			IncludeTotalSeries: true,
		}
		if operation.GetCounter().GetFunction() == vmetricsv1.CounterOperation_RAW {
			req.Step = nil
		}
		res, err := client.QueryMetrics(t.Context(), req)
		require.NoError(t, err)
		require.NotEmpty(t, res.Series)
		require.NotNil(t, res.SourceDescriptor)
		assert.NotNil(t, res.SnapshotTime)
		return res
	}
	for _, fn := range []vmetricsv1.CounterOperation_Function{vmetricsv1.CounterOperation_RAW, vmetricsv1.CounterOperation_RATE, vmetricsv1.CounterOperation_INCREASE} {
		t.Run("Counter/"+fn.String(), func(t *testing.T) {
			aggregation := vmetricsv1.QueryMetricsRequest_SUM
			if fn == vmetricsv1.CounterOperation_RAW {
				aggregation = vmetricsv1.QueryMetricsRequest_NONE
			}
			res := query(t, "test.requests", &vmetricsv1.QueryOperation{Type: &vmetricsv1.QueryOperation_Counter{Counter: &vmetricsv1.CounterOperation{Function: fn}}}, aggregation)
			require.Len(t, res.Series, 1)
			require.NotEmpty(t, res.Series[0].GetNumber().Points)
			if fn == vmetricsv1.CounterOperation_RAW {
				assert.Len(t, res.Series[0].GetNumber().Points, 3)
				assert.EqualValues(t, 100, res.Series[0].GetNumber().Points[0].GetAsInt())
			}
		})
	}
	for _, name := range []string{"test.gauge", "test.inflight"} {
		for _, fn := range []vmetricsv1.GaugeOperation_Function{vmetricsv1.GaugeOperation_LAST, vmetricsv1.GaugeOperation_AVG, vmetricsv1.GaugeOperation_MIN, vmetricsv1.GaugeOperation_MAX, vmetricsv1.GaugeOperation_SUM} {
			t.Run(name+"/"+fn.String(), func(t *testing.T) {
				res := query(t, name, &vmetricsv1.QueryOperation{Type: &vmetricsv1.QueryOperation_Gauge{Gauge: &vmetricsv1.GaugeOperation{Function: fn}}}, vmetricsv1.QueryMetricsRequest_SUM)
				require.Len(t, res.Series, 1)
				assert.Len(t, res.Series[0].GetNumber().Points, 3)
			})
		}
	}
	for _, name := range []string{"test.histogram", "test.exponential"} {
		for _, fn := range []vmetricsv1.HistogramOperation_Function{vmetricsv1.HistogramOperation_BUCKETS, vmetricsv1.HistogramOperation_QUANTILE, vmetricsv1.HistogramOperation_AVG, vmetricsv1.HistogramOperation_COUNT, vmetricsv1.HistogramOperation_SUM, vmetricsv1.HistogramOperation_MIN, vmetricsv1.HistogramOperation_MAX} {
			t.Run(name+"/"+fn.String(), func(t *testing.T) {
				op := &vmetricsv1.HistogramOperation{Function: fn}
				if fn == vmetricsv1.HistogramOperation_QUANTILE {
					op.Quantiles = []float64{0, 0.5, 1}
				}
				res := query(t, name, &vmetricsv1.QueryOperation{Type: &vmetricsv1.QueryOperation_Histogram{Histogram: op}}, vmetricsv1.QueryMetricsRequest_MERGE)
				if fn == vmetricsv1.HistogramOperation_QUANTILE {
					assert.Len(t, res.Series, 3)
				} else {
					assert.Len(t, res.Series, 1)
				}
				if fn == vmetricsv1.HistogramOperation_BUCKETS {
					if name == "test.histogram" {
						assert.Len(t, res.Series[0].GetHistogram().Points, 3)
						assert.EqualValues(t, 3, res.Series[0].GetHistogram().Points[0].Count)
					} else {
						assert.Len(t, res.Series[0].GetExponentialHistogram().Points, 3)
						assert.EqualValues(t, 4, res.Series[0].GetExponentialHistogram().Points[0].Count)
					}
				} else {
					for _, series := range res.Series {
						assert.Len(t, series.GetNumber().Points, 3)
					}
				}
			})
		}
	}
}

func TestMetricStoreRPCResponseLimitsAndRetryDeduplication(t *testing.T) {
	conn, metric := newMetricStoreRPCConn(t)
	exporter := pmetricotlp.NewGRPCClient(conn)
	client := vmetricsv1.NewMetricsServiceClient(conn)
	base := time.Now().UTC().Truncate(time.Minute).Add(-4 * time.Minute)
	for i := range 3 {
		_, err := exporter.Export(t.Context(), metricStoreAllKindsExport(base.Add(time.Duration(i)*time.Minute+10*time.Second), i))
		require.NoError(t, err)
	}
	_, err := exporter.Export(t.Context(), metricStoreAllKindsExport(base.Add(10*time.Second), 0))
	require.NoError(t, err)
	var count int
	require.NoError(t, metric.s.database().QueryRow(`SELECT COUNT(*) FROM metric_number_points`).Scan(&count))
	assert.Equal(t, 9, count)
	req := &vmetricsv1.QueryMetricsRequest{
		Metric:    &vmetricsv1.MetricSelector{Selector: &vmetricsv1.MetricSelector_Name{Name: "test.gauge"}},
		TimeRange: testMetricTimeRange(base, base.Add(3*time.Minute)),
		Step:      testMetricStep(),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Gauge{Gauge: &vmetricsv1.GaugeOperation{Function: vmetricsv1.GaugeOperation_LAST}},
		},
		SeriesAggregation:    vmetricsv1.QueryMetricsRequest_SUM,
		LimitPointsPerSeries: 1,
	}
	_, err = client.QueryMetrics(t.Context(), req)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	req.LimitBehavior = vmetricsv1.QueryMetricsRequest_TRUNCATE
	res, err := client.QueryMetrics(t.Context(), req)
	require.NoError(t, err)
	require.Len(t, res.Series, 1)
	require.Len(t, res.Series[0].GetNumber().Points, 1)
	assert.Equal(t, base.Add(3*time.Minute), res.Series[0].GetNumber().Points[0].Timestamp.AsTime())
	assert.True(t, res.Truncation.PointsTruncated)
	req.Filters = []*vmetricsv1.AttributeFilter{{Key: "unknown", Operator: vmetricsv1.AttributeFilter_EXISTS}}
	res, err = client.QueryMetrics(t.Context(), req)
	require.NoError(t, err)
	assert.Empty(t, res.Series)
}
