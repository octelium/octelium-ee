// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metricstore

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetricsv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func testStringFilter(key string, operator vmetricsv1.AttributeFilter_Operator,
	values ...string) *vmetricsv1.AttributeFilter {
	ret := &vmetricsv1.AttributeFilter{Key: key, Operator: operator}
	for _, value := range values {
		ret.Values = append(ret.Values, &vmetricsv1.AttributeValue{
			Value: &vmetricsv1.AttributeValue_StringValue{StringValue: value},
		})
	}
	return ret
}

func testDecisionsQuery(from, to time.Time, groupBy ...string) *vmetricsv1.QueryMetricsRequest {
	return &vmetricsv1.QueryMetricsRequest{
		Metric: &vmetricsv1.MetricSelector{
			Selector: &vmetricsv1.MetricSelector_Name{Name: "octelium.access.decisions"},
			Kind:     vmetricsv1.MetricDescriptor_COUNTER,
		},
		TimeRange: testMetricTimeRange(from, to),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Counter{Counter: &vmetricsv1.CounterOperation{
				Function: vmetricsv1.CounterOperation_INCREASE,
			}},
		},
		GroupBy:           groupBy,
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_SUM,
		LimitBehavior:     vmetricsv1.QueryMetricsRequest_TRUNCATE,
	}
}

func testSeriesValues(res *vmetricsv1.QueryMetricsResponse) ([]string, []float64) {
	var labels []string
	var values []float64
	for _, series := range res.Series {
		label := ""
		for _, attr := range series.Labels {
			label += "/" + attr.Value.GetStringValue()
		}
		labels = append(labels, label)
		points := series.GetNumber().Points
		values = append(values, points[len(points)-1].GetAsDouble())
	}
	return labels, values
}

func seedTestDecisions(t *testing.T, s *srvMetric, base time.Time) {
	t.Helper()

	metrics, sm := newVigilResourceMetrics()
	for idx := range 11 {
		at := base.Add(time.Duration(idx-10) * time.Minute)
		for _, itm := range []struct {
			service, decision, reason string
			perMinute                 int64
		}{
			{"svc-a", "ALLOWED", "", 100},
			{"svc-b", "ALLOWED", "", 300},
			{"svc-c", "ALLOWED", "", 200},
			{"svc-a", "DENIED", "NO_POLICY_MATCH", 7},
			{"svc-b", "DENIED", "UNAUTHENTICATED", 50},
			{"svc-c", "DENIED", "", 3},
		} {
			attrs := map[string]any{
				"octelium.service.name": itm.service,
				"octelium.decision":     itm.decision,
			}
			if itm.reason != "" {
				attrs["octelium.reason"] = itm.reason
			}
			appendTestCounter(sm, "octelium.access.decisions", base.Add(-10*time.Hour), at,
				1000+int64(idx)*itm.perMinute, attrs)
		}
	}
	storeTestMetrics(t, s, metrics)
}

func TestQueryWithoutAStepUsesTheWholeRange(t *testing.T) {
	s := newTestSrvMetric(t)
	base := time.Now().UTC().Truncate(time.Minute)
	seedTestDecisions(t, s, base)

	from, to := base.Add(-5*time.Minute).Add(7*time.Second), base.Add(7*time.Second)
	res, err := s.QueryMetrics(t.Context(), testDecisionsQuery(from, to, "octelium.decision"))
	require.NoError(t, err)

	labels, values := testSeriesValues(res)
	assert.ElementsMatch(t, []string{"/ALLOWED", "/DENIED"}, labels)
	assert.ElementsMatch(t, []float64{3000, 300}, values)
	for _, series := range res.Series {
		require.Len(t, series.GetNumber().Points, 1)
		assert.Equal(t, to, series.GetNumber().Points[0].Timestamp.AsTime())
	}
	assert.Equal(t, "300", fmt.Sprint(res.Step.GetMinutes()*60+res.Step.GetSeconds()))

	req := testDecisionsQuery(from, to, "octelium.decision")
	req.Operation.GetCounter().Function = vmetricsv1.CounterOperation_RATE
	res, err = s.QueryMetrics(t.Context(), req)
	require.NoError(t, err)
	_, values = testSeriesValues(res)
	assert.ElementsMatch(t, []float64{10, 1}, values)
}

func TestQueryKeepsTheSeriesWithoutAGroupByAttribute(t *testing.T) {
	s := newTestSrvMetric(t)
	base := time.Now().UTC().Truncate(time.Minute)
	seedTestDecisions(t, s, base)

	req := testDecisionsQuery(base.Add(-5*time.Minute), base.Add(time.Second),
		"octelium.decision", "octelium.reason")
	res, err := s.QueryMetrics(t.Context(), req)
	require.NoError(t, err)
	labels, _ := testSeriesValues(res)
	assert.ElementsMatch(t, []string{"/DENIED/NO_POLICY_MATCH", "/DENIED/UNAUTHENTICATED"}, labels)

	req.KeepMissingGroupBy = true
	res, err = s.QueryMetrics(t.Context(), req)
	require.NoError(t, err)
	labels, values := testSeriesValues(res)
	assert.ElementsMatch(t, []string{"/ALLOWED", "/DENIED", "/DENIED/NO_POLICY_MATCH", "/DENIED/UNAUTHENTICATED"}, labels)
	assert.ElementsMatch(t, []float64{3600, 18, 42, 300}, values)
}

func TestQueryNotInFilterKeepsAMissingAttribute(t *testing.T) {
	s := newTestSrvMetric(t)
	base := time.Now().UTC().Truncate(time.Minute)
	seedTestDecisions(t, s, base)

	req := testDecisionsQuery(base.Add(-5*time.Minute), base.Add(time.Second), "octelium.service.name")
	req.Filters = []*vmetricsv1.AttributeFilter{
		testStringFilter("octelium.decision", vmetricsv1.AttributeFilter_IN, "DENIED"),
		testStringFilter("octelium.reason", vmetricsv1.AttributeFilter_NOT_IN,
			"UNAUTHENTICATED", "AUTHORIZATION_UNAVAILABLE", "AUTHORIZATION_ERROR"),
	}
	res, err := s.QueryMetrics(t.Context(), req)
	require.NoError(t, err)
	labels, values := testSeriesValues(res)
	assert.ElementsMatch(t, []string{"/svc-a", "/svc-c"}, labels)
	assert.ElementsMatch(t, []float64{42, 18}, values)
}

func TestQueryReturnsTheLargestSeriesFirst(t *testing.T) {
	s := newTestSrvMetric(t)
	base := time.Now().UTC().Truncate(time.Minute)
	seedTestDecisions(t, s, base)

	for _, step := range []*metav1.Duration{nil, testMetricStep()} {
		req := testDecisionsQuery(base.Add(-5*time.Minute), base.Add(time.Minute), "octelium.service.name")
		req.Step = step
		req.SeriesOrder = vmetricsv1.QueryMetricsRequest_LARGEST_FIRST
		req.IncludeTotalSeries = true
		res, err := s.QueryMetrics(t.Context(), req)
		require.NoError(t, err)
		labels, _ := testSeriesValues(res)
		assert.Equal(t, []string{"/svc-b", "/svc-c", "/svc-a"}, labels)
		assert.False(t, res.Truncation.SeriesTruncated)

		req.LimitSeries = 2
		res, err = s.QueryMetrics(t.Context(), req)
		require.NoError(t, err)
		labels, _ = testSeriesValues(res)
		assert.Equal(t, []string{"/svc-b", "/svc-c"}, labels)
		assert.True(t, res.Truncation.SeriesTruncated)
		assert.EqualValues(t, 3, res.GetTotalSeries())
		if step != nil {
			assert.Len(t, res.Series[0].GetNumber().Points, 6)
		}

		req.LimitBehavior = vmetricsv1.QueryMetricsRequest_ERROR
		_, err = s.QueryMetrics(t.Context(), req)
		assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	}
}

func TestQueryReturnsTheSlowestSeriesFirst(t *testing.T) {
	s := newTestSrvMetric(t)
	base := time.Now().UTC().Truncate(time.Minute)

	metrics, sm := newVigilResourceMetrics()
	for service, counts := range map[string][]uint64{"slow": {0, 1, 9}, "middle": {0, 10, 0}, "fast": {10, 0, 0}} {
		metric := sm.Metrics().AppendEmpty()
		metric.SetName("http.server.request.duration")
		histogram := metric.SetEmptyHistogram()
		histogram.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
		point := histogram.DataPoints().AppendEmpty()
		point.SetStartTimestamp(pcommon.NewTimestampFromTime(base.Add(-5 * time.Minute)))
		point.SetTimestamp(pcommon.NewTimestampFromTime(base.Add(-time.Minute)))
		point.ExplicitBounds().FromRaw([]float64{0.1, 10})
		point.BucketCounts().FromRaw(counts)
		point.SetCount(10)
		putTestAttributes(point.Attributes(), map[string]any{"octelium.service.name": service})
	}
	storeTestMetrics(t, s, metrics)

	res, err := s.QueryMetrics(t.Context(), &vmetricsv1.QueryMetricsRequest{
		Metric:    &vmetricsv1.MetricSelector{Selector: &vmetricsv1.MetricSelector_Name{Name: "http.server.request.duration"}},
		TimeRange: testMetricTimeRange(base.Add(-10*time.Minute), base),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Histogram{Histogram: &vmetricsv1.HistogramOperation{
				Function:  vmetricsv1.HistogramOperation_QUANTILE,
				Quantiles: []float64{0.95},
			}},
		},
		GroupBy:           []string{"octelium.service.name"},
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_MERGE,
		SeriesOrder:       vmetricsv1.QueryMetricsRequest_LARGEST_FIRST,
	})
	require.NoError(t, err)
	labels, values := testSeriesValues(res)
	assert.Equal(t, []string{"/slow", "/middle", "/fast"}, labels)
	assert.Equal(t, float64(10), values[0])
	assert.True(t, res.Series[0].GetNumber().Points[0].IsLowerBound)
	assert.False(t, res.Series[1].GetNumber().Points[0].IsLowerBound)
	assert.Less(t, values[1], float64(10))
}

func TestCounterRateOfARareEventUsesTheStepLength(t *testing.T) {
	s := newTestSrvMetric(t)
	base := time.Now().UTC().Truncate(time.Minute)

	metrics, sm := newVigilResourceMetrics()
	event := base.Add(-5 * time.Minute).Add(20 * time.Second)
	for idx := range 8 {
		appendTestCounter(sm, "octelium.access.decisions", event,
			event.Add(5*time.Millisecond).Add(time.Duration(idx)*30*time.Second), 1,
			map[string]any{"octelium.service.name": "svc"})
	}
	storeTestMetrics(t, s, metrics)

	rate := testCounterPoints(t, s, base.Add(-6*time.Minute), base.Add(-time.Minute),
		testMetricStep(), vmetricsv1.CounterOperation_RATE)
	increase := testCounterPoints(t, s, base.Add(-6*time.Minute), base.Add(-time.Minute),
		testMetricStep(), vmetricsv1.CounterOperation_INCREASE)
	require.Len(t, rate, 5)
	require.Len(t, increase, 5)
	for idx := range rate {
		if idx == 1 {
			assert.InDelta(t, 1.0/60, rate[idx].GetAsDouble(), 0.0001)
			assert.Equal(t, float64(1), increase[idx].GetAsDouble())
			continue
		}
		assert.Zero(t, rate[idx].GetAsDouble())
		assert.Zero(t, increase[idx].GetAsDouble())
	}
}

type testHistogramSample struct {
	start  time.Time
	at     time.Time
	counts []uint64
}

func newTestHistogramSamples(r *rand.Rand, from, to time.Time) []testHistogramSample {
	var ret []testHistogramSample
	start := from.Add(-time.Duration(r.IntN(7200)) * time.Second)
	counts := make([]uint64, 3)
	for at := from.Add(time.Duration(r.IntN(30_000)) * time.Millisecond); at.Before(to); at = at.Add(30 * time.Second) {
		maximum := 20
		switch r.IntN(20) {
		case 0:
			start = at.Add(-time.Duration(1+r.IntN(20)) * time.Second)
			counts = make([]uint64, 3)
		case 1:
			counts = []uint64{counts[0] / 2, counts[1] / 2, counts[2] / 2}
			maximum = 1
		case 2:
			at = at.Add(time.Duration(r.IntN(20)) * time.Minute)
		}
		for idx := range counts {
			counts[idx] += uint64(r.IntN(maximum))
		}
		ret = append(ret, testHistogramSample{start: start, at: at, counts: append([]uint64{}, counts...)})
	}
	return ret
}

func TestHistogramQueryMatchesTheSumOfEveryStoredPoint(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	base := time.Now().UTC().Truncate(time.Hour).Add(-time.Hour)

	for idx := range 8 {
		s := newTestSrvMetric(t)
		samples := newTestHistogramSamples(r, base.Add(-5*time.Hour), base)
		metrics, sm := newVigilResourceMetrics()
		metric := sm.Metrics().AppendEmpty()
		metric.SetName("octelium.upstream.operation.duration")
		histogram := metric.SetEmptyHistogram()
		histogram.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
		for _, sample := range samples {
			point := histogram.DataPoints().AppendEmpty()
			point.SetStartTimestamp(pcommon.NewTimestampFromTime(sample.start))
			point.SetTimestamp(pcommon.NewTimestampFromTime(sample.at))
			point.ExplicitBounds().FromRaw([]float64{0.1, 10})
			point.BucketCounts().FromRaw(sample.counts)
			point.SetCount(sample.counts[0] + sample.counts[1] + sample.counts[2])
		}
		storeTestMetrics(t, s, metrics)

		for _, step := range []time.Duration{0, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour} {
			query := &querySpec{from: base.Add(-4 * time.Hour), to: base.Add(-10 * time.Minute), step: step}
			if step == 0 {
				query = query.toWholeRange()
			} else {
				query.to = alignMetricTimeDown(query.to, step)
			}

			want := map[int64][]uint64{}
			var previous *explicitHistogramRawPoint
			for _, sample := range samples {
				if sample.at.Before(query.baselineFrom()) || !sample.at.Before(query.to) {
					continue
				}
				current := explicitHistogramRawPoint{
					startTimestamp: &sample.start,
					count:          sample.counts[0] + sample.counts[1] + sample.counts[2],
					bucketCounts:   sample.counts,
				}
				if !sample.at.Before(query.from) && (previous != nil || !sample.start.Before(query.from)) {
					delta := current
					if previous != nil {
						delta = deltaExplicitHistogramPoint(*previous, current)
					}
					index := int64(sample.at.Sub(query.from) / query.step)
					if want[index] == nil {
						want[index] = make([]uint64, 3)
					}
					for idx, count := range delta.bucketCounts {
						want[index][idx] += count
					}
				}
				previous = &current
			}

			req := &vmetricsv1.QueryMetricsRequest{
				Metric:    &vmetricsv1.MetricSelector{Selector: &vmetricsv1.MetricSelector_Name{Name: metric.Name()}},
				TimeRange: testMetricTimeRange(query.from, query.to),
				Step:      durationPB(step),
				Operation: &vmetricsv1.QueryOperation{
					Type: &vmetricsv1.QueryOperation_Histogram{Histogram: &vmetricsv1.HistogramOperation{
						Function: vmetricsv1.HistogramOperation_BUCKETS,
					}},
				},
				SeriesAggregation: vmetricsv1.QueryMetricsRequest_MERGE,
			}
			res, err := s.QueryMetrics(t.Context(), req)
			require.NoError(t, err)
			require.Len(t, res.Series, 1)

			got := map[int64][]uint64{}
			for _, point := range res.Series[0].GetHistogram().Points {
				index := int64(point.Timestamp.AsTime().Sub(query.from)/query.step) - 1
				counts := make([]uint64, 3)
				cumulative := uint64(0)
				for idx, bucket := range point.Buckets {
					counts[idx] = bucket.Count - cumulative
					cumulative = bucket.Count
				}
				got[index] = counts
			}
			assert.Equal(t, want, got, "run %d with step %s", idx, step)
		}
	}
}

func seedTestHistogramSeries(t *testing.T, s *srvMetric, points int, from time.Time) {
	t.Helper()

	db := s.s.database()
	_, err := db.ExecContext(t.Context(), `
INSERT INTO metric_histogram_points
SELECT
	'point-' || s.id || '-' || p.idx, ? + p.idx * 30000000000, ?, ?, s.id, p.idx * 10, false, NULL, NULL, NULL,
	json_array(p.idx * 5, p.idx * 4, p.idx)
FROM metric_series s, (SELECT UNNEST(range(1, ?)) AS idx) p
`, metricTimeToDB(from), metricTimeToDB(from), metricTimeToDB(from.Add(-time.Hour)), points+1)
	require.NoError(t, err)
}

func TestHistogramQueryCoversMoreSeriesThanTheStoredPointLimit(t *testing.T) {
	s := newTestSrvMetric(t)
	base := time.Now().UTC().Truncate(time.Hour)
	from := base.Add(-6 * time.Hour)

	metrics, sm := newVigilResourceMetrics()
	metric := sm.Metrics().AppendEmpty()
	metric.SetName("octelium.upstream.operation.duration")
	histogram := metric.SetEmptyHistogram()
	histogram.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
	for idx := range 600 {
		point := histogram.DataPoints().AppendEmpty()
		point.SetStartTimestamp(pcommon.NewTimestampFromTime(from.Add(-time.Hour)))
		point.SetTimestamp(pcommon.NewTimestampFromTime(from))
		point.ExplicitBounds().FromRaw([]float64{0.1, 10})
		point.BucketCounts().FromRaw([]uint64{0, 0, 0})
		putTestAttributes(point.Attributes(), map[string]any{"octelium.service.name": fmt.Sprintf("svc-%d", idx)})
	}
	storeTestMetrics(t, s, metrics)
	seedTestHistogramSeries(t, s, 719, from)

	req := &vmetricsv1.QueryMetricsRequest{
		Metric:    &vmetricsv1.MetricSelector{Selector: &vmetricsv1.MetricSelector_Name{Name: metric.Name()}},
		TimeRange: testMetricTimeRange(from, base),
		Step:      durationPB(5 * time.Minute),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Histogram{Histogram: &vmetricsv1.HistogramOperation{
				Function: vmetricsv1.HistogramOperation_COUNT,
			}},
		},
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_MERGE,
	}
	res, err := s.QueryMetrics(t.Context(), req)
	require.NoError(t, err)
	require.Len(t, res.Series, 1)
	points := res.Series[0].GetNumber().Points
	require.Len(t, points, 72)
	for _, point := range points[1:] {
		assert.Equal(t, float64(600*10*10), point.GetAsDouble())
	}

	req.Step = testMetricStep()
	_, err = s.QueryMetrics(t.Context(), req)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	assert.ErrorContains(t, err, "histogram points of 600 series and the maximum is 200000")
}

func storeTestUptime(t *testing.T, s *srvMetric, isOld bool, from, to time.Time) {
	t.Helper()

	metrics, sm := newVigilResourceMetrics()
	metric := sm.Metrics().AppendEmpty()
	metric.SetName("process.uptime")
	var points pmetric.NumberDataPointSlice
	if isOld {
		metric.SetUnit("ms")
		sum := metric.SetEmptySum()
		sum.SetIsMonotonic(true)
		sum.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
		points = sum.DataPoints()
	} else {
		metric.SetUnit("s")
		points = metric.SetEmptyGauge().DataPoints()
	}
	for at := from; at.Before(to); at = at.Add(time.Minute) {
		point := points.AppendEmpty()
		point.SetTimestamp(pcommon.NewTimestampFromTime(at))
		if isOld {
			point.SetIntValue(at.Sub(from).Milliseconds())
		} else {
			point.SetDoubleValue(at.Sub(from).Seconds())
		}
	}
	storeTestMetrics(t, s, metrics)
}

func TestQueryAcrossAnUpgradeAndARollback(t *testing.T) {
	s := newTestSrvMetric(t)
	now := time.Now().UTC().Truncate(5 * time.Minute)
	storeTestUptime(t, s, true, now.Add(-6*time.Hour), now.Add(-3*time.Hour))
	storeTestUptime(t, s, false, now.Add(-3*time.Hour), now.Add(-time.Hour))

	query := func(metric *vmetricsv1.MetricSelector) (*vmetricsv1.QueryMetricsResponse, error) {
		metric.Selector = &vmetricsv1.MetricSelector_Name{Name: "process.uptime"}
		return s.QueryMetrics(t.Context(), &vmetricsv1.QueryMetricsRequest{
			Metric:    metric,
			TimeRange: testMetricTimeRange(now.Add(-6*time.Hour), now),
			Step:      durationPB(5 * time.Minute),
			Operation: &vmetricsv1.QueryOperation{
				Type: &vmetricsv1.QueryOperation_Gauge{Gauge: &vmetricsv1.GaugeOperation{
					Function: vmetricsv1.GaugeOperation_LAST,
				}},
			},
			SeriesAggregation: vmetricsv1.QueryMetricsRequest_MAX,
		})
	}

	_, err := query(&vmetricsv1.MetricSelector{})
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	_, err = query(&vmetricsv1.MetricSelector{Kind: vmetricsv1.MetricDescriptor_HISTOGRAM})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = query(&vmetricsv1.MetricSelector{Unit: "min"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	check := func() {
		for _, metric := range []*vmetricsv1.MetricSelector{
			{Kind: vmetricsv1.MetricDescriptor_GAUGE},
			{Unit: "s"},
			{Kind: vmetricsv1.MetricDescriptor_GAUGE, Unit: "s", Latest: true},
		} {
			res, err := query(metric)
			require.NoError(t, err)
			assert.Equal(t, "s", res.SourceDescriptor.Unit)
			require.Len(t, res.Series, 1)
			assert.Len(t, res.Series[0].GetNumber().Points, 24)
		}
	}
	check()

	res, err := query(&vmetricsv1.MetricSelector{Latest: true})
	require.NoError(t, err)
	assert.Equal(t, "s", res.SourceDescriptor.Unit)

	storeTestUptime(t, s, true, now.Add(-time.Hour), now)
	check()
	_, err = query(&vmetricsv1.MetricSelector{Latest: true})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.ErrorContains(t, err, "counter metric requires a counter operation")
}

func TestQueryUsesTheLatestHistogramBounds(t *testing.T) {
	s := newTestSrvMetric(t)
	now := time.Now().UTC().Truncate(time.Minute)

	for idx, bounds := range [][]float64{{0.1, 10}, {0.1, 1, 10}} {
		metrics, sm := newVigilResourceMetrics()
		metric := sm.Metrics().AppendEmpty()
		metric.SetName("octelium.upstream.operation.duration")
		metric.SetUnit("s")
		histogram := metric.SetEmptyHistogram()
		histogram.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
		point := histogram.DataPoints().AppendEmpty()
		at := now.Add(time.Duration(idx-2) * time.Hour)
		point.SetStartTimestamp(pcommon.NewTimestampFromTime(at.Add(-time.Minute)))
		point.SetTimestamp(pcommon.NewTimestampFromTime(at))
		point.ExplicitBounds().FromRaw(bounds)
		counts := make([]uint64, len(bounds)+1)
		counts[1] = 10
		point.BucketCounts().FromRaw(counts)
		point.SetCount(10)
		storeTestMetrics(t, s, metrics)
	}

	req := &vmetricsv1.QueryMetricsRequest{
		Metric: &vmetricsv1.MetricSelector{
			Selector: &vmetricsv1.MetricSelector_Name{Name: "octelium.upstream.operation.duration"},
			Kind:     vmetricsv1.MetricDescriptor_HISTOGRAM,
			Unit:     "s",
		},
		TimeRange: testMetricTimeRange(now.Add(-6*time.Hour), now),
		Operation: &vmetricsv1.QueryOperation{
			Type: &vmetricsv1.QueryOperation_Histogram{Histogram: &vmetricsv1.HistogramOperation{
				Function: vmetricsv1.HistogramOperation_COUNT,
			}},
		},
		SeriesAggregation: vmetricsv1.QueryMetricsRequest_MERGE,
	}
	_, err := s.QueryMetrics(t.Context(), req)
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))

	req.Metric.Latest = true
	res, err := s.QueryMetrics(t.Context(), req)
	require.NoError(t, err)
	assert.Equal(t, []float64{0.1, 1, 10}, res.SourceDescriptor.GetExplicitHistogram().Bounds)
	require.Len(t, res.Series, 1)
	assert.Equal(t, float64(10), res.Series[0].GetNumber().Points[0].GetAsDouble())

	req.TimeRange = testMetricTimeRange(now.Add(-20*time.Minute), now)
	res, err = s.QueryMetrics(t.Context(), req)
	require.NoError(t, err)
	assert.Empty(t, res.Series)
}

func TestComponentNameSelectsAnInstance(t *testing.T) {
	s := newTestSrvMetric(t)
	base := time.Now().UTC().Truncate(time.Minute)

	for idx, uid := range []string{"octelium-1", "octelium-2"} {
		metrics, sm := newVigilReplicaMetrics(uid)
		metrics.ResourceMetrics().At(0).Resource().Attributes().PutStr("service.instance.id", uid)
		appendTestCounter(sm, "octelium.access.decisions", base.Add(-5*time.Minute), base.Add(-time.Minute),
			int64(idx+1), map[string]any{"octelium.service.name": "svc"})
		storeTestMetrics(t, s, metrics)
	}

	req := testDecisionsQuery(base.Add(-10*time.Minute), base)
	req.Component = &vmetricsv1.ComponentSelector{Name: "octelium-2"}
	res, err := s.QueryMetrics(t.Context(), req)
	require.NoError(t, err)
	_, values := testSeriesValues(res)
	assert.Equal(t, []float64{2}, values)
}
