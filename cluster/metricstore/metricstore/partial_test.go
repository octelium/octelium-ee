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
	"math"
	"testing"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func newTestPendingMetricExport(t *testing.T, metrics pmetric.Metrics) *pendingMetricExport {
	t.Helper()

	points, estimatedBytes, err := inspectMetrics(metrics)
	require.NoError(t, err)

	return &pendingMetricExport{
		ctx:            t.Context(),
		metrics:        metrics,
		dataPoints:     points,
		estimatedBytes: estimatedBytes,
		done:           make(chan error, 1),
	}
}

func TestDropInvalidMetricPoints(t *testing.T) {
	now := time.Now()
	metrics := pmetric.NewMetrics()

	valid := metrics.ResourceMetrics().AppendEmpty()
	sm := valid.ScopeMetrics().AppendEmpty()
	gauge := sm.Metrics().AppendEmpty()
	gauge.SetName("test.gauge")
	gauge.SetEmptyGauge()
	for _, value := range []float64{1, math.NaN(), 2} {
		dp := gauge.Gauge().DataPoints().AppendEmpty()
		dp.SetTimestamp(pcommon.NewTimestampFromTime(now))
		dp.SetDoubleValue(value)
	}
	summary := sm.Metrics().AppendEmpty()
	summary.SetName("test.summary")
	summary.SetEmptySummary().DataPoints().AppendEmpty()
	sm.Metrics().AppendEmpty().SetName("test.empty")
	deltaSum := sm.Metrics().AppendEmpty()
	deltaSum.SetName("test.delta")
	deltaSum.SetEmptySum().SetAggregationTemporality(pmetric.AggregationTemporalityDelta)
	deltaPoint := deltaSum.Sum().DataPoints().AppendEmpty()
	deltaPoint.SetTimestamp(pcommon.NewTimestampFromTime(now))
	deltaPoint.SetIntValue(1)

	invalid := metrics.ResourceMetrics().AppendEmpty()
	invalid.Resource().Attributes().PutEmptyMap("composite")
	sum := invalid.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	sum.SetName("test.sum")
	sum.SetEmptySum().SetIsMonotonic(true)
	sum.Sum().SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
	for range 2 {
		dp := sum.Sum().DataPoints().AppendEmpty()
		dp.SetTimestamp(pcommon.NewTimestampFromTime(now))
		dp.SetIntValue(1)
	}

	_, _, err := inspectMetrics(metrics)
	require.Error(t, err)

	rejected, err := dropInvalidMetricPoints(metrics)
	assert.EqualValues(t, 5, rejected)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, err.Error(), "must be finite")

	points, _, err := inspectMetrics(metrics)
	require.NoError(t, err)
	assert.EqualValues(t, 2, points)
	assert.Equal(t, 1, metrics.ResourceMetrics().Len())
	assert.Equal(t, 1, metrics.MetricCount())
	assert.Equal(t, 2, metrics.DataPointCount())

	rejected, err = dropInvalidMetricPoints(metrics)
	assert.Zero(t, rejected)
	assert.NoError(t, err)
	assert.Equal(t, 2, metrics.DataPointCount())
}

func TestInspectMetricsRejectsInvalidHistogramPoints(t *testing.T) {
	newMetrics := func() (pmetric.Metrics, pmetric.HistogramDataPoint, pmetric.ExponentialHistogramDataPoint) {
		req := metricStoreAllKindsExport(time.Now().Add(-time.Minute), 0)
		metricsSlice := req.Metrics().ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
		return req.Metrics(), metricsSlice.At(3).Histogram().DataPoints().At(0),
			metricsSlice.At(4).ExponentialHistogram().DataPoints().At(0)
	}

	metrics, _, _ := newMetrics()
	points, _, err := inspectMetrics(metrics)
	require.NoError(t, err)
	assert.EqualValues(t, 5, points)

	for _, change := range []func(pmetric.HistogramDataPoint, pmetric.ExponentialHistogramDataPoint){
		func(h pmetric.HistogramDataPoint, e pmetric.ExponentialHistogramDataPoint) { h.SetCount(99) },
		func(h pmetric.HistogramDataPoint, e pmetric.ExponentialHistogramDataPoint) { h.SetSum(math.NaN()) },
		func(h pmetric.HistogramDataPoint, e pmetric.ExponentialHistogramDataPoint) {
			h.ExplicitBounds().FromRaw([]float64{2, 1})
		},
		func(h pmetric.HistogramDataPoint, e pmetric.ExponentialHistogramDataPoint) { e.SetCount(99) },
		func(h pmetric.HistogramDataPoint, e pmetric.ExponentialHistogramDataPoint) { e.SetScale(21) },
		func(h pmetric.HistogramDataPoint, e pmetric.ExponentialHistogramDataPoint) { e.SetZeroThreshold(-1) },
		func(h pmetric.HistogramDataPoint, e pmetric.ExponentialHistogramDataPoint) {
			e.Positive().SetOffset(math.MaxInt32)
		},
	} {
		metrics, h, e := newMetrics()
		change(h, e)
		_, _, err := inspectMetrics(metrics)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))

		rejected, err := dropInvalidMetricPoints(metrics)
		assert.EqualValues(t, 1, rejected)
		assert.Error(t, err)
		assert.Equal(t, 4, metrics.DataPointCount())
	}
}

func TestMetricExportPartialSuccessStoresValidPoints(t *testing.T) {
	conn, metric := newMetricStoreRPCConn(t)
	client := pmetricotlp.NewGRPCClient(conn)

	req := metricStoreAllKindsExport(time.Now().Add(-time.Minute), 0)
	metricsSlice := req.Metrics().ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	metricsSlice.At(3).Histogram().DataPoints().At(0).SetCount(99)
	future := metricsSlice.At(2).Gauge().DataPoints().AppendEmpty()
	future.SetTimestamp(pcommon.NewTimestampFromTime(time.Now().Add(maximumFutureSkew + time.Hour)))
	future.SetDoubleValue(1)

	resp, err := client.Export(t.Context(), req)
	require.NoError(t, err)
	assert.EqualValues(t, 2, resp.PartialSuccess().RejectedDataPoints())
	assert.NotEmpty(t, resp.PartialSuccess().ErrorMessage())
	assert.EqualValues(t, 4, metric.storedPoints.Load())
	assert.EqualValues(t, 1, metric.acceptedExports.Load())
	assert.Equal(t, queueBudgetSnapshot{}, metric.budget.snapshot())

	var count int
	require.NoError(t, metric.s.database().QueryRow(`SELECT COUNT(*) FROM metric_descriptors`).Scan(&count))
	assert.Equal(t, 4, count)
	require.NoError(t, metric.s.database().QueryRow(
		`SELECT COUNT(*) FROM metric_descriptors WHERE name = 'test.histogram'`).Scan(&count))
	assert.Zero(t, count)

	resp, err = client.Export(t.Context(), metricStoreAllKindsExport(time.Now().Add(-time.Minute), 1))
	require.NoError(t, err)
	assert.Zero(t, resp.PartialSuccess().RejectedDataPoints())
	assert.Empty(t, resp.PartialSuccess().ErrorMessage())
	assert.EqualValues(t, 9, metric.storedPoints.Load())
}

func TestMetricExportWithOnlyInvalidPointsIsNotQueued(t *testing.T) {
	metric := (&Server{db: newTestDuckDB(t)}).newSrvMetric()

	req := metricStoreAllKindsExport(time.Now().Add(-time.Minute), 0)
	req.Metrics().ResourceMetrics().At(0).Resource().Attributes().PutEmptySlice("composite")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	resp, err := metric.Export(ctx, req)
	require.NoError(t, err)
	assert.EqualValues(t, 5, resp.PartialSuccess().RejectedDataPoints())
	assert.Contains(t, resp.PartialSuccess().ErrorMessage(), "scalar values")
	assert.Empty(t, metric.itemCh)
	assert.Equal(t, queueBudgetSnapshot{}, metric.budget.snapshot())
	assert.EqualValues(t, 1, metric.rejectedExports.Load())
	assert.Equal(t, 5, req.Metrics().DataPointCount())
}

func TestMetricProcessorIsolatesConflictingExports(t *testing.T) {
	srv := newTestSrvMetric(t)
	require.NoError(t, storeTestMetricsErr(t, srv,
		newTestMetadataMetrics(1, 1, map[string]any{"mixed": "text"})))

	conflicting := newTestPendingMetricExport(t,
		newTestMetadataMetrics(1, 1, map[string]any{"mixed": int64(7)}))

	otherMetrics := newTestMetadataMetrics(1, 1, map[string]any{"mixed": int64(7)})
	otherMetrics.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).SetName("octelium.test.other")
	other := newTestPendingMetricExport(t, otherMetrics)

	srv.processPendingExports([]*pendingMetricExport{conflicting, other})

	err := <-conflicting.done
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, err.Error(), "changed value kind")
	require.NoError(t, <-other.done)

	var count int
	require.NoError(t, srv.s.database().QueryRow(
		`SELECT COUNT(*) FROM metric_descriptors WHERE name = 'octelium.test.other'`).Scan(&count))
	assert.Equal(t, 1, count)
	assert.EqualValues(t, 1, srv.storedPoints.Load())
	assert.Equal(t, queueBudgetSnapshot{}, srv.budget.snapshot())
}

func TestMetricProcessorReturnsRetryableStoreErrors(t *testing.T) {
	srv := newTestSrvMetric(t)
	item := newTestPendingMetricExport(t, newTestMetadataMetrics(1, 1, nil))
	require.NoError(t, srv.s.database().Close())

	srv.processPendingExports([]*pendingMetricExport{item})

	err := <-item.done
	require.Error(t, err)
	assert.Equal(t, codes.Unavailable, status.Code(err))
	assert.Zero(t, srv.storedPoints.Load())

	assert.NoError(t, toStoreStatusError(nil))
	invalid := status.Error(codes.InvalidArgument, "invalid")
	assert.Equal(t, invalid, toStoreStatusError(invalid))
	err = toStoreStatusError(context.DeadlineExceeded)
	assert.Equal(t, codes.Unavailable, status.Code(err))
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestMetricStoreCountsTheReceivedPoints(t *testing.T) {
	c := metricstest.New(t)

	conn, _ := newMetricStoreRPCConn(t)
	client := pmetricotlp.NewGRPCClient(conn)
	req := metricStoreAllKindsExport(time.Now().Add(-time.Minute), 0)
	metricsSlice := req.Metrics().ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	metricsSlice.At(3).Histogram().DataPoints().At(0).SetCount(99)
	_, err := client.Export(t.Context(), req)
	require.NoError(t, err)

	full := (&Server{db: newTestDuckDB(t)}).newSrvMetric()
	full.budget.requests = maxQueuedExports
	_, err = full.Export(t.Context(), metricStoreAllKindsExport(time.Now().Add(-time.Minute), 0))
	assert.Equal(t, codes.Unavailable, status.Code(err))

	addFinishedMetricPoints(3, toStoreStatusError(fmt.Errorf("disk is full")))
	addFinishedMetricPoints(2, context.Canceled)

	outcome := func(value string) attribute.KeyValue { return metrics.AttrOutcome.String(value) }
	reason := func(value string) attribute.KeyValue { return metrics.AttrReason.String(value) }
	assert.EqualValues(t, 4, c.GetValue(metricsee.MetricStorePoints.Definition, outcome(metrics.OutcomeSuccess)))
	assert.EqualValues(t, 1, c.GetValue(metricsee.MetricStorePoints.Definition,
		outcome(metrics.OutcomeRejected), reason(metricsee.MetricStorePointReasonInvalid)))
	assert.EqualValues(t, 5, c.GetValue(metricsee.MetricStorePoints.Definition,
		outcome(metrics.OutcomeRejected), reason(metricsee.MetricStorePointReasonQueueFull)))
	assert.EqualValues(t, 3, c.GetValue(metricsee.MetricStorePoints.Definition,
		outcome(metrics.OutcomeFailure), reason(metricsee.MetricStorePointReasonStorage)))
	assert.EqualValues(t, 2, c.GetValue(metricsee.MetricStorePoints.Definition, outcome(metrics.OutcomeCancelled)))
}
