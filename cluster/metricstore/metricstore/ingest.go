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
	"database/sql/driver"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetricsv1"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	maxQueuedExports        = 32
	maxQueuedDataPoints     = int64(200000)
	maxQueuedEstimatedBytes = int64(128 << 20)
	maxDataPointsPerExport  = 100000
	maxAttributesPerPoint   = 64
	maxAttributeKeyBytes    = 255
	maxAttributeValueBytes  = 4096
	maxSeriesLabelsBytes    = 64 << 10
	maxHistogramBuckets     = 512
	maxMetricNameLength     = 255
	maxMetricUnitLength     = 64
	maxMetricDescriptionLen = 1024
	maximumFutureSkew       = 10 * time.Minute
	maximumPastSkew         = rawMetricRetention + 10*time.Minute

	maxIngestBatchExports = 8
	maxIngestBatchPoints  = 100000
	ingestBatchDelay      = 20 * time.Millisecond
	ingestCommitTimeout   = 2 * time.Minute

	pointDedupeWindowGap             = 15 * time.Minute
	maxPointDedupeWindows            = 8
	maxAttributeKindCheckDescriptors = 500
)

type srvMetric struct {
	pmetricotlp.UnimplementedGRPCServer
	vmetricsv1.UnimplementedMetricsServiceServer

	s *Server

	itemCh chan *pendingMetricExport
	budget queueBudget

	accepting atomic.Bool
	closeOnce sync.Once

	acceptedExports atomic.Uint64
	rejectedExports atomic.Uint64
	storedPoints    atomic.Uint64
	storedBatches   atomic.Uint64
	upsertedSeries  atomic.Uint64
}

type pendingMetricExport struct {
	ctx            context.Context
	metrics        pmetric.Metrics
	dataPoints     int64
	estimatedBytes int64
	done           chan error
}

type queueBudget struct {
	mu sync.Mutex

	requests int64
	points   int64
	bytes    int64
}

func (b *queueBudget) reserve(points, bytes int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.requests+1 > maxQueuedExports || b.points+points > maxQueuedDataPoints || b.bytes+bytes > maxQueuedEstimatedBytes {
		return false
	}

	b.requests++
	b.points += points
	b.bytes += bytes
	return true
}

func (b *queueBudget) release(points, bytes int64) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.requests--
	b.points -= points
	b.bytes -= bytes
	if b.requests < 0 {
		b.requests = 0
	}
	if b.points < 0 {
		b.points = 0
	}
	if b.bytes < 0 {
		b.bytes = 0
	}
}

func (s *Server) newSrvMetric() *srvMetric {
	ret := &srvMetric{
		s:      s,
		itemCh: make(chan *pendingMetricExport, maxQueuedExports),
	}
	ret.accepting.Store(true)
	return ret
}

func (s *srvMetric) stopAccepting() {
	s.accepting.Store(false)
}

func (s *srvMetric) closeQueue() {
	s.closeOnce.Do(func() {
		close(s.itemCh)
	})
}

func (s *srvMetric) Export(ctx context.Context, req pmetricotlp.ExportRequest) (pmetricotlp.ExportResponse, error) {
	if !s.accepting.Load() {
		return pmetricotlp.NewExportResponse(), status.Error(codes.Unavailable, "metricstore is shutting down")
	}

	resp := pmetricotlp.NewExportResponse()
	metrics := req.Metrics()
	copied := false

	points, estimatedBytes, err := inspectMetrics(metrics)
	if status.Code(err) == codes.InvalidArgument {
		metrics = pmetric.NewMetrics()
		req.Metrics().CopyTo(metrics)
		copied = true

		rejected, rejectErr := dropInvalidMetricPoints(metrics)
		if rejectErr != nil {
			zap.L().Debug("Rejecting invalid OTLP metric data points",
				zap.Int64("rejected", rejected), zap.Error(rejectErr))
			resp.PartialSuccess().SetRejectedDataPoints(rejected)
			resp.PartialSuccess().SetErrorMessage(status.Convert(rejectErr).Message())
			addRejectedMetricPoints(rejected, metricsee.MetricStorePointReasonInvalid)
		}

		points, estimatedBytes, err = inspectMetrics(metrics)
		if err == nil && points == 0 {
			s.rejectedExports.Add(1)
			return resp, nil
		}
	}
	if err != nil {
		s.rejectedExports.Add(1)
		addRejectedMetricPoints(int64(metrics.DataPointCount()), metricsee.MetricStorePointReasonInvalid)
		return pmetricotlp.NewExportResponse(), err
	}

	if !s.budget.reserve(points, estimatedBytes) {
		s.rejectedExports.Add(1)
		addRejectedMetricPoints(points, metricsee.MetricStorePointReasonQueueFull)
		return pmetricotlp.NewExportResponse(), status.Error(codes.Unavailable, "metricstore ingestion queue is full")
	}

	if !copied {
		metrics = pmetric.NewMetrics()
		req.Metrics().CopyTo(metrics)
	}

	item := &pendingMetricExport{
		ctx:            ctx,
		metrics:        metrics,
		dataPoints:     points,
		estimatedBytes: estimatedBytes,
		done:           make(chan error, 1),
	}

	select {
	case s.itemCh <- item:
	case <-ctx.Done():
		s.budget.release(points, estimatedBytes)
		return pmetricotlp.NewExportResponse(), ctx.Err()
	}

	select {
	case err := <-item.done:
		if err != nil {
			s.rejectedExports.Add(1)
			return pmetricotlp.NewExportResponse(), err
		}
		s.acceptedExports.Add(1)
		return resp, nil

	case <-ctx.Done():
		return pmetricotlp.NewExportResponse(), ctx.Err()
	}
}

func inspectMetrics(metrics pmetric.Metrics) (int64, int64, error) {
	var points int64
	var estimatedBytes int64
	now := time.Now().UTC()

	resourceMetrics := metrics.ResourceMetrics()
	for i := 0; i < resourceMetrics.Len(); i++ {
		resourceMetric := resourceMetrics.At(i)
		resourceSize, err := inspectAttributeMap(resourceMetric.Resource().Attributes())
		if err != nil {
			return 0, 0, err
		}

		scopeMetrics := resourceMetric.ScopeMetrics()
		for j := 0; j < scopeMetrics.Len(); j++ {
			scopeMetric := scopeMetrics.At(j)
			scopeSize, err := inspectAttributeMap(scopeMetric.Scope().Attributes())
			if err != nil {
				return 0, 0, err
			}

			metricsSlice := scopeMetric.Metrics()
			for k := 0; k < metricsSlice.Len(); k++ {
				metric := metricsSlice.At(k)
				if len(metric.Name()) == 0 || len(metric.Name()) > maxMetricNameLength {
					return 0, 0, status.Error(codes.InvalidArgument, "invalid metric name length")
				}
				if len(metric.Unit()) > maxMetricUnitLength || len(metric.Description()) > maxMetricDescriptionLen {
					return 0, 0, status.Error(codes.InvalidArgument, "metric metadata is too large")
				}

				baseSize := int64(len(metric.Name())+len(metric.Unit())+len(metric.Description())) + resourceSize + scopeSize

				switch metric.Type() {
				case pmetric.MetricTypeGauge:
					dps := metric.Gauge().DataPoints()
					for idx := 0; idx < dps.Len(); idx++ {
						dp := dps.At(idx)
						if err := validateNumberPointValue(dp, false); err != nil {
							return 0, 0, err
						}
						if err := validateMetricPointTimes(dp.Timestamp(), dp.StartTimestamp(), now); err != nil {
							return 0, 0, err
						}
						attrSize, err := inspectAttributeMap(dp.Attributes())
						if err != nil {
							return 0, 0, err
						}
						points++
						estimatedBytes += baseSize + attrSize + 192
					}

				case pmetric.MetricTypeSum:
					sum := metric.Sum()
					if !isSupportedAggregationTemporality(sum.AggregationTemporality()) {
						return 0, 0, status.Error(codes.InvalidArgument, "sum aggregation temporality must be DELTA or CUMULATIVE")
					}
					if !sum.IsMonotonic() && sum.AggregationTemporality() == pmetric.AggregationTemporalityDelta {
						return 0, 0, status.Error(codes.InvalidArgument,
							"delta non-monotonic sums are not accepted; normalize them to cumulative state before export")
					}
					dps := sum.DataPoints()
					for idx := 0; idx < dps.Len(); idx++ {
						dp := dps.At(idx)
						if err := validateNumberPointValue(dp, sum.IsMonotonic()); err != nil {
							return 0, 0, err
						}
						if err := validateMetricPointTimes(dp.Timestamp(), dp.StartTimestamp(), now); err != nil {
							return 0, 0, err
						}
						attrSize, err := inspectAttributeMap(dp.Attributes())
						if err != nil {
							return 0, 0, err
						}
						points++
						estimatedBytes += baseSize + attrSize + 208
					}

				case pmetric.MetricTypeHistogram:
					histogram := metric.Histogram()
					if !isSupportedAggregationTemporality(histogram.AggregationTemporality()) {
						return 0, 0, status.Error(codes.InvalidArgument,
							"histogram aggregation temporality must be DELTA or CUMULATIVE")
					}
					dps := histogram.DataPoints()
					for idx := 0; idx < dps.Len(); idx++ {
						dp := dps.At(idx)
						if err := validateMetricPointTimes(dp.Timestamp(), dp.StartTimestamp(), now); err != nil {
							return 0, 0, err
						}
						if dp.ExplicitBounds().Len() > maxHistogramBuckets || dp.BucketCounts().Len() > maxHistogramBuckets+1 {
							return 0, 0, status.Error(codes.InvalidArgument, "histogram has too many buckets")
						}
						if err := validateHistogramPoint(dp); err != nil {
							return 0, 0, err
						}
						attrSize, err := inspectAttributeMap(dp.Attributes())
						if err != nil {
							return 0, 0, err
						}
						points++
						estimatedBytes += baseSize + attrSize + 256 + int64(dp.BucketCounts().Len()+dp.ExplicitBounds().Len())*8
					}

				case pmetric.MetricTypeExponentialHistogram:
					histogram := metric.ExponentialHistogram()
					if !isSupportedAggregationTemporality(histogram.AggregationTemporality()) {
						return 0, 0, status.Error(codes.InvalidArgument,
							"exponential histogram aggregation temporality must be DELTA or CUMULATIVE")
					}
					dps := histogram.DataPoints()
					for idx := 0; idx < dps.Len(); idx++ {
						dp := dps.At(idx)
						if err := validateMetricPointTimes(dp.Timestamp(), dp.StartTimestamp(), now); err != nil {
							return 0, 0, err
						}
						bucketCount := dp.Positive().BucketCounts().Len() + dp.Negative().BucketCounts().Len()
						if bucketCount > maxHistogramBuckets {
							return 0, 0, status.Error(codes.InvalidArgument, "exponential histogram has too many buckets")
						}
						if err := validateExponentialHistogramPoint(dp); err != nil {
							return 0, 0, err
						}
						attrSize, err := inspectAttributeMap(dp.Attributes())
						if err != nil {
							return 0, 0, err
						}
						points++
						estimatedBytes += baseSize + attrSize + 288 + int64(bucketCount)*8
					}

				case pmetric.MetricTypeSummary:
					return 0, 0, status.Error(codes.InvalidArgument, "OTLP summary metrics are not supported")
				default:
					return 0, 0, status.Error(codes.InvalidArgument, "unsupported OTLP metric type")
				}

				if points > maxDataPointsPerExport {
					return 0, 0, status.Error(codes.ResourceExhausted, "metric export contains too many data points")
				}
			}
		}
	}

	return points, estimatedBytes, nil
}

func dropInvalidMetricPoints(metrics pmetric.Metrics) (int64, error) {
	var rejected int64
	var firstErr error

	reject := func(count int, err error) bool {
		if err == nil {
			return false
		}

		rejected += int64(count)
		if firstErr == nil {
			firstErr = err
		}
		return true
	}

	metrics.ResourceMetrics().RemoveIf(func(rm pmetric.ResourceMetrics) bool {
		rm.ScopeMetrics().RemoveIf(func(sm pmetric.ScopeMetrics) bool {
			sm.Metrics().RemoveIf(func(metric pmetric.Metric) bool {
				switch metric.Type() {
				case pmetric.MetricTypeGauge:
					metric.Gauge().DataPoints().RemoveIf(func(dp pmetric.NumberDataPoint) bool {
						return reject(1, checkMetricPoint(rm, sm, metric, func(m pmetric.Metric) {
							dp.CopyTo(m.SetEmptyGauge().DataPoints().AppendEmpty())
						}))
					})
					return metric.Gauge().DataPoints().Len() == 0

				case pmetric.MetricTypeSum:
					sum := metric.Sum()
					sum.DataPoints().RemoveIf(func(dp pmetric.NumberDataPoint) bool {
						return reject(1, checkMetricPoint(rm, sm, metric, func(m pmetric.Metric) {
							dest := m.SetEmptySum()
							dest.SetAggregationTemporality(sum.AggregationTemporality())
							dest.SetIsMonotonic(sum.IsMonotonic())
							dp.CopyTo(dest.DataPoints().AppendEmpty())
						}))
					})
					return sum.DataPoints().Len() == 0

				case pmetric.MetricTypeHistogram:
					histogram := metric.Histogram()
					histogram.DataPoints().RemoveIf(func(dp pmetric.HistogramDataPoint) bool {
						return reject(1, checkMetricPoint(rm, sm, metric, func(m pmetric.Metric) {
							dest := m.SetEmptyHistogram()
							dest.SetAggregationTemporality(histogram.AggregationTemporality())
							dp.CopyTo(dest.DataPoints().AppendEmpty())
						}))
					})
					return histogram.DataPoints().Len() == 0

				case pmetric.MetricTypeExponentialHistogram:
					histogram := metric.ExponentialHistogram()
					histogram.DataPoints().RemoveIf(func(dp pmetric.ExponentialHistogramDataPoint) bool {
						return reject(1, checkMetricPoint(rm, sm, metric, func(m pmetric.Metric) {
							dest := m.SetEmptyExponentialHistogram()
							dest.SetAggregationTemporality(histogram.AggregationTemporality())
							dp.CopyTo(dest.DataPoints().AppendEmpty())
						}))
					})
					return histogram.DataPoints().Len() == 0

				case pmetric.MetricTypeSummary:
					reject(metric.Summary().DataPoints().Len(),
						status.Error(codes.InvalidArgument, "OTLP summary metrics are not supported"))
					return true

				default:
					reject(0, status.Error(codes.InvalidArgument, "unsupported OTLP metric type"))
					return true
				}
			})
			return sm.Metrics().Len() == 0
		})
		return rm.ScopeMetrics().Len() == 0
	})

	return rejected, firstErr
}

func checkMetricPoint(rm pmetric.ResourceMetrics, sm pmetric.ScopeMetrics, metric pmetric.Metric,
	setPoint func(pmetric.Metric)) error {
	single := pmetric.NewMetrics()

	singleRM := single.ResourceMetrics().AppendEmpty()
	rm.Resource().CopyTo(singleRM.Resource())
	singleRM.SetSchemaUrl(rm.SchemaUrl())

	singleSM := singleRM.ScopeMetrics().AppendEmpty()
	sm.Scope().CopyTo(singleSM.Scope())
	singleSM.SetSchemaUrl(sm.SchemaUrl())

	singleMetric := singleSM.Metrics().AppendEmpty()
	singleMetric.SetName(metric.Name())
	singleMetric.SetUnit(metric.Unit())
	singleMetric.SetDescription(metric.Description())
	setPoint(singleMetric)

	if _, _, err := inspectMetrics(single); err != nil {
		return err
	}

	_, err := buildMetricWriteBatch(single)
	return err
}

func validateNumberPointValue(point pmetric.NumberDataPoint, monotonic bool) error {
	switch point.ValueType() {
	case pmetric.NumberDataPointValueTypeInt:
		if monotonic && point.IntValue() < 0 {
			return status.Error(codes.InvalidArgument, "monotonic sum data points must not be negative")
		}
	case pmetric.NumberDataPointValueTypeDouble:
		value := point.DoubleValue()
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return status.Error(codes.InvalidArgument, "number metric data points must be finite")
		}
		if monotonic && value < 0 {
			return status.Error(codes.InvalidArgument, "monotonic sum data points must not be negative")
		}
	default:
		return status.Error(codes.InvalidArgument, "number metric data point has no value")
	}
	return nil
}

func isSupportedAggregationTemporality(value pmetric.AggregationTemporality) bool {
	return value == pmetric.AggregationTemporalityDelta || value == pmetric.AggregationTemporalityCumulative
}

func inspectAttributeMap(attrs pcommon.Map) (int64, error) {
	if attrs.Len() > maxAttributesPerPoint {
		return 0, status.Error(codes.InvalidArgument, "metric point has too many attributes")
	}

	var size int64
	var retErr error
	attrs.Range(func(key string, value pcommon.Value) bool {
		if len(key) == 0 || len(key) > maxAttributeKeyBytes {
			retErr = status.Error(codes.InvalidArgument, "metric attribute key is too large")
			return false
		}
		size += int64(len(key) + 16)

		switch value.Type() {
		case pcommon.ValueTypeStr:
			if len(value.Str()) > maxAttributeValueBytes {
				retErr = status.Error(codes.InvalidArgument, "metric attribute value is too large")
				return false
			}
			size += int64(len(value.Str()))
		case pcommon.ValueTypeBool, pcommon.ValueTypeInt:
			size += 8
		case pcommon.ValueTypeDouble:
			if math.IsNaN(value.Double()) || math.IsInf(value.Double(), 0) {
				retErr = status.Error(codes.InvalidArgument, "metric attribute double value must be finite")
				return false
			}
			size += 8
		default:
			retErr = status.Error(codes.InvalidArgument, "metric attributes must use scalar values")
			return false
		}
		return true
	})

	return size, retErr
}

func validateMetricPointTimes(timestamp, startTimestamp pcommon.Timestamp, now time.Time) error {
	if timestamp == 0 {
		return status.Error(codes.InvalidArgument, "metric point timestamp must be set")
	}

	value := timestamp.AsTime().UTC()
	if value.After(now.Add(maximumFutureSkew)) {
		return status.Error(codes.InvalidArgument, "metric point timestamp is too far in the future")
	}
	if value.Before(now.Add(-maximumPastSkew)) {
		return status.Error(codes.InvalidArgument, "metric point timestamp is older than the accepted retention window")
	}

	if startTimestamp != 0 {
		start := startTimestamp.AsTime().UTC()
		if start.After(value) {
			return status.Error(codes.InvalidArgument, "metric point start timestamp is after its timestamp")
		}
		if start.After(now.Add(maximumFutureSkew)) {
			return status.Error(codes.InvalidArgument, "metric point start timestamp is too far in the future")
		}
	}

	return nil
}

func (s *srvMetric) startProcessLoop(ctx context.Context) {
	defer zap.L().Debug("Exiting metricstore process loop")

	for first := range s.itemCh {
		items := []*pendingMetricExport{first}
		pointCount := first.dataPoints

		timer := time.NewTimer(ingestBatchDelay)
	collect:
		for len(items) < maxIngestBatchExports && pointCount < maxIngestBatchPoints {
			select {
			case item, ok := <-s.itemCh:
				if !ok {
					break collect
				}
				items = append(items, item)
				pointCount += item.dataPoints
			case <-timer.C:
				break collect
			}
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}

		s.processPendingExports(items)
	}
}

func (s *srvMetric) processPendingExports(items []*pendingMetricExport) {
	batch := newMetricWriteBatch()
	valid := make([]*pendingMetricExport, 0, len(items))

	for _, item := range items {
		if err := item.ctx.Err(); err != nil {
			s.finishPendingExport(item, err)
			continue
		}
		itemBatch, err := buildMetricWriteBatch(item.metrics)
		if err != nil {
			zap.L().Warn("Could not build a metricstore write batch",
				zap.Int64("dataPoints", item.dataPoints), zap.Error(err))
			s.finishPendingExport(item, err)
			continue
		}
		if err := batch.merge(itemBatch); err != nil {
			zap.L().Warn("Could not merge a metricstore write batch",
				zap.Int64("dataPoints", item.dataPoints), zap.Error(err))
			s.finishPendingExport(item, status.Error(codes.InvalidArgument, err.Error()))
			continue
		}
		valid = append(valid, item)
	}

	if len(valid) == 0 {
		return
	}

	batch.normalize()

	ctx, cancel := context.WithTimeout(context.Background(), ingestCommitTimeout)
	err := s.storeMetricWriteBatch(ctx, batch)
	cancel()

	if err != nil && len(valid) > 1 && status.Code(err) == codes.InvalidArgument {
		zap.L().Warn("Could not store a merged metricstore write batch. Storing the exports separately",
			zap.Int("exports", len(valid)), zap.Error(err))
		for _, item := range valid {
			s.finishPendingExport(item, toStoreStatusError(s.storePendingExport(item)))
		}
		return
	}

	if err == nil {
		points := len(batch.numberPoints) + len(batch.histogramPoints) + len(batch.exponentialPoints)
		s.storedPoints.Add(uint64(points))
		if ce := zap.L().Check(zapcore.DebugLevel, "Stored a metricstore write batch"); ce != nil {
			ce.Write(zap.Int("points", points),
				zap.Strings("metrics", batchMetricNames(batch)),
				zap.Strings("components", batchComponentTypes(batch)))
		}
	} else {
		zap.L().Warn("Could not store a metricstore write batch",
			zap.Int("exports", len(valid)),
			zap.Int("descriptors", len(batch.descriptors)),
			zap.Int("series", len(batch.series)),
			zap.Error(err))
		s.s.requestDatabaseRecovery(err)
	}

	err = toStoreStatusError(err)
	for _, item := range valid {
		s.finishPendingExport(item, err)
	}
}

func (s *srvMetric) storePendingExport(item *pendingMetricExport) error {
	batch, err := buildMetricWriteBatch(item.metrics)
	if err != nil {
		return err
	}
	batch.normalize()

	ctx, cancel := context.WithTimeout(context.Background(), ingestCommitTimeout)
	defer cancel()

	if err := s.storeMetricWriteBatch(ctx, batch); err != nil {
		s.s.requestDatabaseRecovery(err)
		return err
	}

	s.storedPoints.Add(uint64(len(batch.numberPoints) + len(batch.histogramPoints) + len(batch.exponentialPoints)))
	return nil
}

type storeError struct {
	err error
}

func (e *storeError) Error() string {
	return e.err.Error()
}

func (e *storeError) Unwrap() error {
	return e.err
}

func (e *storeError) GRPCStatus() *status.Status {
	return status.Newf(codes.Unavailable, "Could not store metrics: %s", e.err)
}

func toStoreStatusError(err error) error {
	if err == nil {
		return nil
	}

	if st, ok := status.FromError(err); ok && st.Code() != codes.Unknown {
		return err
	}

	return &storeError{
		err: err,
	}
}

func batchMetricNames(batch *metricWriteBatch) []string {
	seen := map[string]struct{}{}
	ret := make([]string, 0, len(batch.descriptors))
	for _, descriptor := range batch.descriptors {
		if _, ok := seen[descriptor.name]; ok {
			continue
		}
		seen[descriptor.name] = struct{}{}
		ret = append(ret, descriptor.name)
	}
	sort.Strings(ret)
	return ret
}

func batchComponentTypes(batch *metricWriteBatch) []string {
	seen := map[string]struct{}{}
	ret := make([]string, 0, 4)
	for _, series := range batch.series {
		if _, ok := seen[series.componentType]; ok {
			continue
		}
		seen[series.componentType] = struct{}{}
		ret = append(ret, series.componentType)
	}
	sort.Strings(ret)
	return ret
}

func (s *srvMetric) finishPendingExport(item *pendingMetricExport, err error) {
	s.budget.release(item.dataPoints, item.estimatedBytes)
	addFinishedMetricPoints(item.dataPoints, err)
	item.done <- err
}

func buildMetricWriteBatch(metrics pmetric.Metrics) (*metricWriteBatch, error) {
	ret := newMetricWriteBatch()
	ingestedAt := normalizeMetricTime(time.Now())

	resourceMetrics := metrics.ResourceMetrics()
	for i := 0; i < resourceMetrics.Len(); i++ {
		rm := resourceMetrics.At(i)
		scopeMetrics := rm.ScopeMetrics()

		for j := 0; j < scopeMetrics.Len(); j++ {
			sm := scopeMetrics.At(j)
			metricsSlice := sm.Metrics()

			for k := 0; k < metricsSlice.Len(); k++ {
				metric := metricsSlice.At(k)

				switch metric.Type() {
				case pmetric.MetricTypeGauge:
					if err := appendGaugeMetric(ret, metric, sm, rm, ingestedAt); err != nil {
						return nil, err
					}
				case pmetric.MetricTypeSum:
					if err := appendSumMetric(ret, metric, sm, rm, ingestedAt); err != nil {
						return nil, err
					}
				case pmetric.MetricTypeHistogram:
					if err := appendHistogramMetric(ret, metric, sm, rm, ingestedAt); err != nil {
						return nil, err
					}
				case pmetric.MetricTypeExponentialHistogram:
					if err := appendExponentialHistogramMetric(ret, metric, sm, rm, ingestedAt); err != nil {
						return nil, err
					}
				case pmetric.MetricTypeSummary:
					return nil, status.Error(codes.InvalidArgument, "OTLP summary metrics are not supported")
				}
			}
		}
	}

	sort.Slice(ret.numberPoints, func(i, j int) bool {
		if ret.numberPoints[i].seriesID != ret.numberPoints[j].seriesID {
			return ret.numberPoints[i].seriesID < ret.numberPoints[j].seriesID
		}
		return ret.numberPoints[i].timestamp.Before(ret.numberPoints[j].timestamp)
	})
	sort.Slice(ret.histogramPoints, func(i, j int) bool {
		if ret.histogramPoints[i].seriesID != ret.histogramPoints[j].seriesID {
			return ret.histogramPoints[i].seriesID < ret.histogramPoints[j].seriesID
		}
		return ret.histogramPoints[i].timestamp.Before(ret.histogramPoints[j].timestamp)
	})
	sort.Slice(ret.exponentialPoints, func(i, j int) bool {
		if ret.exponentialPoints[i].seriesID != ret.exponentialPoints[j].seriesID {
			return ret.exponentialPoints[i].seriesID < ret.exponentialPoints[j].seriesID
		}
		return ret.exponentialPoints[i].timestamp.Before(ret.exponentialPoints[j].timestamp)
	})

	return ret, nil
}

func appendGaugeMetric(batch *metricWriteBatch, metric pmetric.Metric, sm pmetric.ScopeMetrics,
	rm pmetric.ResourceMetrics, ingestedAt time.Time) error {
	dps := metric.Gauge().DataPoints()
	for i := 0; i < dps.Len(); i++ {
		dp := dps.At(i)
		valueType, intValue, doubleValue, err := numberDataPointValue(dp)
		if err != nil {
			return err
		}

		descriptor := newNumberDescriptor(metric, sm, vmetricsv1.MetricDescriptor_GAUGE,
			valueType, vmetricsv1.MetricDescriptor_TEMPORALITY_UNSET)
		series, err := ensureSeries(batch, descriptor, rm.Resource().Attributes(), sm.Scope().Attributes(),
			dp.Attributes(), ingestedAt)
		if err != nil {
			return err
		}

		timestamp := timestampOrNow(dp.Timestamp(), ingestedAt)
		startTimestamp := optionalTimestamp(dp.StartTimestamp())
		batch.numberPoints = append(batch.numberPoints, numberPointRecord{
			pointID:        pointID("NUMBER", series.id, timestamp, startTimestamp),
			timestamp:      timestamp,
			ingestedAt:     ingestedAt,
			startTimestamp: startTimestamp,
			seriesID:       series.id,
			intValue:       intValue,
			doubleValue:    doubleValue,
		})
	}
	return nil
}

func appendSumMetric(batch *metricWriteBatch, metric pmetric.Metric, sm pmetric.ScopeMetrics,
	rm pmetric.ResourceMetrics, ingestedAt time.Time) error {
	sum := metric.Sum()
	if !isSupportedAggregationTemporality(sum.AggregationTemporality()) {
		return status.Error(codes.InvalidArgument, "sum aggregation temporality must be DELTA or CUMULATIVE")
	}
	if !sum.IsMonotonic() && sum.AggregationTemporality() == pmetric.AggregationTemporalityDelta {
		return status.Error(codes.InvalidArgument,
			"delta non-monotonic sums are not accepted; normalize them to cumulative state before export")
	}

	kind := vmetricsv1.MetricDescriptor_UP_DOWN_COUNTER
	if sum.IsMonotonic() {
		kind = vmetricsv1.MetricDescriptor_COUNTER
	}
	temporality := aggregationTemporalityToProto(sum.AggregationTemporality())

	dps := sum.DataPoints()
	for i := 0; i < dps.Len(); i++ {
		dp := dps.At(i)
		valueType, intValue, doubleValue, err := numberDataPointValue(dp)
		if err != nil {
			return err
		}
		if sum.IsMonotonic() && ((intValue != nil && *intValue < 0) || (doubleValue != nil && *doubleValue < 0)) {
			return status.Error(codes.InvalidArgument, "monotonic sum data points must not be negative")
		}

		descriptor := newNumberDescriptor(metric, sm, kind, valueType, temporality)
		series, err := ensureSeries(batch, descriptor, rm.Resource().Attributes(), sm.Scope().Attributes(),
			dp.Attributes(), ingestedAt)
		if err != nil {
			return err
		}

		timestamp := timestampOrNow(dp.Timestamp(), ingestedAt)
		startTimestamp := optionalTimestamp(dp.StartTimestamp())
		batch.numberPoints = append(batch.numberPoints, numberPointRecord{
			pointID:        pointID("NUMBER", series.id, timestamp, startTimestamp),
			timestamp:      timestamp,
			ingestedAt:     ingestedAt,
			startTimestamp: startTimestamp,
			seriesID:       series.id,
			intValue:       intValue,
			doubleValue:    doubleValue,
		})
	}
	return nil
}

func appendHistogramMetric(batch *metricWriteBatch, metric pmetric.Metric, sm pmetric.ScopeMetrics,
	rm pmetric.ResourceMetrics, ingestedAt time.Time) error {
	histogram := metric.Histogram()
	if !isSupportedAggregationTemporality(histogram.AggregationTemporality()) {
		return status.Error(codes.InvalidArgument, "histogram aggregation temporality must be DELTA or CUMULATIVE")
	}
	temporality := aggregationTemporalityToProto(histogram.AggregationTemporality())

	dps := histogram.DataPoints()
	for i := 0; i < dps.Len(); i++ {
		dp := dps.At(i)
		bounds := dp.ExplicitBounds().AsRaw()
		counts := dp.BucketCounts().AsRaw()
		if err := validateHistogramPoint(dp); err != nil {
			return err
		}

		descriptor := &descriptorRecord{
			name:            metric.Name(),
			kind:            vmetricsv1.MetricDescriptor_HISTOGRAM,
			numberValueType: vmetricsv1.MetricDescriptor_DOUBLE,
			unit:            metric.Unit(),
			description:     metric.Description(),
			temporality:     temporality,
			scopeName:       sm.Scope().Name(),
			scopeVersion:    sm.Scope().Version(),
			scopeSchemaURL:  sm.SchemaUrl(),
			explicitBounds:  bounds,
		}
		descriptor.id = descriptorID(descriptor)

		series, err := ensureSeries(batch, descriptor, rm.Resource().Attributes(), sm.Scope().Attributes(),
			dp.Attributes(), ingestedAt)
		if err != nil {
			return err
		}

		timestamp := timestampOrNow(dp.Timestamp(), ingestedAt)
		startTimestamp := optionalTimestamp(dp.StartTimestamp())
		batch.histogramPoints = append(batch.histogramPoints, histogramPointRecord{
			pointID:        pointID("HISTOGRAM", series.id, timestamp, startTimestamp),
			timestamp:      timestamp,
			ingestedAt:     ingestedAt,
			startTimestamp: startTimestamp,
			seriesID:       series.id,
			count:          dp.Count(),
			hasSum:         dp.HasSum(),
			sum:            optionalFloat(dp.HasSum(), dp.Sum()),
			min:            optionalFloat(dp.HasMin(), dp.Min()),
			max:            optionalFloat(dp.HasMax(), dp.Max()),
			bucketCounts:   counts,
		})
	}
	return nil
}

func appendExponentialHistogramMetric(batch *metricWriteBatch, metric pmetric.Metric, sm pmetric.ScopeMetrics,
	rm pmetric.ResourceMetrics, ingestedAt time.Time) error {
	histogram := metric.ExponentialHistogram()
	if !isSupportedAggregationTemporality(histogram.AggregationTemporality()) {
		return status.Error(codes.InvalidArgument,
			"exponential histogram aggregation temporality must be DELTA or CUMULATIVE")
	}
	temporality := aggregationTemporalityToProto(histogram.AggregationTemporality())

	dps := histogram.DataPoints()
	for i := 0; i < dps.Len(); i++ {
		dp := dps.At(i)
		positiveCounts := dp.Positive().BucketCounts().AsRaw()
		negativeCounts := dp.Negative().BucketCounts().AsRaw()
		if err := validateExponentialHistogramPoint(dp); err != nil {
			return err
		}

		scale := dp.Scale()
		zeroThreshold := dp.ZeroThreshold()
		descriptor := &descriptorRecord{
			name:                metric.Name(),
			kind:                vmetricsv1.MetricDescriptor_EXPONENTIAL_HISTOGRAM,
			numberValueType:     vmetricsv1.MetricDescriptor_DOUBLE,
			unit:                metric.Unit(),
			description:         metric.Description(),
			temporality:         temporality,
			scopeName:           sm.Scope().Name(),
			scopeVersion:        sm.Scope().Version(),
			scopeSchemaURL:      sm.SchemaUrl(),
			expMinimumScale:     &scale,
			expMaximumScale:     &scale,
			expMinimumThreshold: &zeroThreshold,
			expMaximumThreshold: &zeroThreshold,
		}
		descriptor.id = descriptorID(descriptor)

		series, err := ensureSeries(batch, descriptor, rm.Resource().Attributes(), sm.Scope().Attributes(),
			dp.Attributes(), ingestedAt)
		if err != nil {
			return err
		}

		timestamp := timestampOrNow(dp.Timestamp(), ingestedAt)
		startTimestamp := optionalTimestamp(dp.StartTimestamp())
		batch.exponentialPoints = append(batch.exponentialPoints, exponentialHistogramPointRecord{
			pointID:        pointID("EXPONENTIAL_HISTOGRAM", series.id, timestamp, startTimestamp),
			timestamp:      timestamp,
			ingestedAt:     ingestedAt,
			startTimestamp: startTimestamp,
			seriesID:       series.id,
			count:          dp.Count(),
			hasSum:         dp.HasSum(),
			sum:            optionalFloat(dp.HasSum(), dp.Sum()),
			min:            optionalFloat(dp.HasMin(), dp.Min()),
			max:            optionalFloat(dp.HasMax(), dp.Max()),
			scale:          scale,
			zeroCount:      dp.ZeroCount(),
			zeroThreshold:  zeroThreshold,
			positiveOffset: dp.Positive().Offset(),
			positiveCounts: positiveCounts,
			negativeOffset: dp.Negative().Offset(),
			negativeCounts: negativeCounts,
		})
	}
	return nil
}

func newNumberDescriptor(metric pmetric.Metric, sm pmetric.ScopeMetrics, kind vmetricsv1.MetricDescriptor_Kind,
	valueType vmetricsv1.MetricDescriptor_NumberValueType,
	temporality vmetricsv1.MetricDescriptor_Temporality) *descriptorRecord {
	ret := &descriptorRecord{
		name:            metric.Name(),
		kind:            kind,
		numberValueType: valueType,
		unit:            metric.Unit(),
		description:     metric.Description(),
		temporality:     temporality,
		scopeName:       sm.Scope().Name(),
		scopeVersion:    sm.Scope().Version(),
		scopeSchemaURL:  sm.SchemaUrl(),
	}
	ret.id = descriptorID(ret)
	return ret
}

func ensureSeries(batch *metricWriteBatch, descriptor *descriptorRecord, resourceAttrs, scopeAttrs,
	pointAttrs pcommon.Map, observedAt time.Time) (*seriesRecord, error) {
	if current := batch.descriptors[descriptor.id]; current != nil {
		mergeDescriptorRecord(current, descriptor)
	} else {
		batch.descriptors[descriptor.id] = descriptor
	}

	labels, err := attributesFromMaps(resourceAttrs, scopeAttrs, pointAttrs)
	if err != nil {
		return nil, err
	}
	if len(labels) > maxAttributesPerPoint {
		return nil, status.Error(codes.InvalidArgument, "metric series has too many effective attributes")
	}
	labelsKey := storedAttributesKey(labels)
	id := seriesID(descriptor.id, labelsKey)

	series := batch.series[id]
	if series == nil {
		labelsJSON := ""
		if storedAttributesJSONSizeBound(labels) > maxSeriesLabelsBytes {
			labelsJSON, err = storedAttributesJSON(labels)
			if err != nil {
				return nil, err
			}
			if len(labelsJSON) > maxSeriesLabelsBytes {
				return nil, status.Error(codes.InvalidArgument, "metric series labels are too large")
			}
		}

		componentType, componentNamespace, componentName := componentValues(labels)
		series = &seriesRecord{
			id:                 id,
			descriptorID:       descriptor.id,
			labels:             labels,
			labelsJSON:         labelsJSON,
			labelsKey:          labelsKey,
			componentType:      componentType,
			componentNamespace: componentNamespace,
			componentName:      componentName,
		}
		batch.series[id] = series
	}

	for _, attr := range labels {
		key := attributeRecordKey(descriptor.id, attr.Key)
		if current := batch.attributes[key]; current != nil {
			if current.valueKind != attr.Kind {
				return nil, status.Errorf(codes.InvalidArgument,
					"metric attribute %s changed value kind from %s to %s", attr.Key, current.valueKind, attr.Kind)
			}
			current.sourceMask |= attr.SourceMask
		} else {
			batch.attributes[key] = &attributeKeyRecord{
				descriptorID: descriptor.id,
				key:          attr.Key,
				valueKind:    attr.Kind,
				sourceMask:   attr.SourceMask,
			}
		}
	}

	_ = observedAt
	return series, nil
}

func numberDataPointValue(
	dp pmetric.NumberDataPoint,
) (vmetricsv1.MetricDescriptor_NumberValueType, *int64, *float64, error) {
	switch dp.ValueType() {
	case pmetric.NumberDataPointValueTypeInt:
		value := dp.IntValue()
		return vmetricsv1.MetricDescriptor_INT64, &value, nil, nil
	case pmetric.NumberDataPointValueTypeDouble:
		value := dp.DoubleValue()
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return vmetricsv1.MetricDescriptor_NUMBER_VALUE_TYPE_UNSET, nil, nil,
				status.Error(codes.InvalidArgument, "non-finite number metric value")
		}
		return vmetricsv1.MetricDescriptor_DOUBLE, nil, &value, nil
	default:
		return vmetricsv1.MetricDescriptor_NUMBER_VALUE_TYPE_UNSET, nil, nil,
			status.Error(codes.InvalidArgument, "number metric point has no value")
	}
}

func aggregationTemporalityToProto(value pmetric.AggregationTemporality) vmetricsv1.MetricDescriptor_Temporality {
	switch value {
	case pmetric.AggregationTemporalityDelta:
		return vmetricsv1.MetricDescriptor_DELTA
	case pmetric.AggregationTemporalityCumulative:
		return vmetricsv1.MetricDescriptor_CUMULATIVE
	default:
		return vmetricsv1.MetricDescriptor_TEMPORALITY_UNSET
	}
}

func validateHistogramPoint(dp pmetric.HistogramDataPoint) error {
	if err := validateExplicitHistogram(dp.BucketCounts().AsRaw(), dp.ExplicitBounds().AsRaw(), dp.Count()); err != nil {
		return err
	}
	return validateHistogramValues(dp.HasSum(), dp.Sum(), dp.HasMin(), dp.Min(), dp.HasMax(), dp.Max())
}

func validateExponentialHistogramPoint(dp pmetric.ExponentialHistogramDataPoint) error {
	positiveCounts := dp.Positive().BucketCounts().AsRaw()
	negativeCounts := dp.Negative().BucketCounts().AsRaw()
	if err := validateExponentialHistogram(positiveCounts, negativeCounts, dp.ZeroCount(), dp.Count()); err != nil {
		return err
	}
	if err := validateHistogramValues(dp.HasSum(), dp.Sum(), dp.HasMin(), dp.Min(), dp.HasMax(), dp.Max()); err != nil {
		return err
	}

	if dp.Scale() < -10 || dp.Scale() > 20 {
		return status.Error(codes.InvalidArgument, "exponential histogram scale must be within [-10, 20]")
	}
	zeroThreshold := dp.ZeroThreshold()
	if math.IsNaN(zeroThreshold) || math.IsInf(zeroThreshold, 0) || zeroThreshold < 0 {
		return status.Error(codes.InvalidArgument, "invalid exponential histogram zero threshold")
	}
	if err := validateBucketOffset(dp.Positive().Offset(), len(positiveCounts)); err != nil {
		return err
	}
	return validateBucketOffset(dp.Negative().Offset(), len(negativeCounts))
}

func validateExplicitHistogram(counts []uint64, bounds []float64, count uint64) error {
	if len(counts) != len(bounds)+1 {
		return status.Error(codes.InvalidArgument, "invalid explicit histogram bucket layout")
	}
	for i, bound := range bounds {
		if math.IsNaN(bound) || math.IsInf(bound, 0) {
			return status.Error(codes.InvalidArgument, "explicit histogram bounds must be finite")
		}
		if i > 0 && !(bound > bounds[i-1]) {
			return status.Error(codes.InvalidArgument, "explicit histogram bounds must be strictly increasing")
		}
	}
	return validateHistogramCount(counts, 0, count)
}

func validateExponentialHistogram(positive, negative []uint64, zeroCount, count uint64) error {
	return validateHistogramCount(append(append([]uint64{}, positive...), negative...), zeroCount, count)
}

func validateHistogramValues(hasSum bool, sum float64, hasMin bool, min float64, hasMax bool, max float64) error {
	if hasSum && (math.IsNaN(sum) || math.IsInf(sum, 0)) {
		return status.Error(codes.InvalidArgument, "histogram sum must be finite")
	}
	if hasMin && (math.IsNaN(min) || math.IsInf(min, 0)) {
		return status.Error(codes.InvalidArgument, "histogram min must be finite")
	}
	if hasMax && (math.IsNaN(max) || math.IsInf(max, 0)) {
		return status.Error(codes.InvalidArgument, "histogram max must be finite")
	}
	if hasMin && hasMax && min > max {
		return status.Error(codes.InvalidArgument, "histogram min is greater than max")
	}
	return nil
}

func validateBucketOffset(offset int32, count int) error {
	if count == 0 {
		return nil
	}
	last := int64(offset) + int64(count) - 1
	if last < math.MinInt32 || last > math.MaxInt32 {
		return status.Error(codes.InvalidArgument, "exponential histogram bucket index overflows int32")
	}
	return nil
}

func validateHistogramCount(counts []uint64, initial, expected uint64) error {
	total := initial
	for _, count := range counts {
		if math.MaxUint64-total < count {
			return status.Error(codes.InvalidArgument, "histogram bucket count overflow")
		}
		total += count
	}
	if total != expected {
		return status.Error(codes.InvalidArgument, "histogram bucket counts do not match point count")
	}
	return nil
}

func timestampOrNow(timestamp pcommon.Timestamp, now time.Time) time.Time {
	if timestamp == 0 {
		return normalizeMetricTime(now)
	}
	return normalizeMetricTime(timestamp.AsTime())
}

func optionalTimestamp(timestamp pcommon.Timestamp) *time.Time {
	if timestamp == 0 {
		return nil
	}
	value := normalizeMetricTime(timestamp.AsTime())
	return &value
}

func optionalFloat(ok bool, value float64) *float64 {
	if !ok {
		return nil
	}
	ret := value
	return &ret
}

func (s *srvMetric) storeMetricWriteBatch(ctx context.Context, batch *metricWriteBatch) error {
	s.s.metadataMu.Lock()
	defer s.s.metadataMu.Unlock()

	now := time.Now().UTC()
	metadata, err := s.s.metadataCache.pending(batch, now)
	if err != nil {
		return err
	}

	conn, err := s.s.database().Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `BEGIN TRANSACTION`); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = conn.ExecContext(rollbackCtx, `ROLLBACK`)
		}
	}()

	if err := upsertMetricMetadata(ctx, conn, metadata); err != nil {
		return err
	}
	if err := replaceNumberPoints(ctx, conn, batch.numberPoints); err != nil {
		return err
	}
	if err := replaceHistogramPoints(ctx, conn, batch.histogramPoints); err != nil {
		return err
	}
	if err := replaceExponentialHistogramPoints(ctx, conn, batch.exponentialPoints); err != nil {
		return err
	}

	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return err
	}
	committed = true

	s.s.metadataCache.commit(metadata, now)
	s.storedBatches.Add(1)
	s.upsertedSeries.Add(uint64(len(metadata.series)))
	return nil
}

func upsertMetricMetadata(ctx context.Context, conn *sql.Conn, batch *metricWriteBatch) error {
	now := metricTimeToDB(time.Now().UTC())

	if err := checkMetricAttributeKeyKinds(ctx, conn, batch); err != nil {
		return err
	}
	if err := upsertMetricDescriptors(ctx, conn, batch, now); err != nil {
		return err
	}
	if err := upsertMetricSeries(ctx, conn, batch, now); err != nil {
		return err
	}
	if err := upsertMetricSeriesAttributes(ctx, conn, batch, now); err != nil {
		return err
	}

	return upsertMetricAttributeKeys(ctx, conn, batch, now)
}

type stagedColumn struct {
	name string
	kind duckdb.Type
}

var (
	stagedDescriptorColumns = []stagedColumn{
		{"id", duckdb.TYPE_VARCHAR},
		{"name", duckdb.TYPE_VARCHAR},
		{"kind", duckdb.TYPE_VARCHAR},
		{"number_value_type", duckdb.TYPE_VARCHAR},
		{"unit", duckdb.TYPE_VARCHAR},
		{"description", duckdb.TYPE_VARCHAR},
		{"temporality", duckdb.TYPE_VARCHAR},
		{"scope_name", duckdb.TYPE_VARCHAR},
		{"scope_version", duckdb.TYPE_VARCHAR},
		{"scope_schema_url", duckdb.TYPE_VARCHAR},
		{"explicit_bounds", duckdb.TYPE_VARCHAR},
		{"exp_min_scale", duckdb.TYPE_INTEGER},
		{"exp_max_scale", duckdb.TYPE_INTEGER},
		{"exp_zero_threshold_min", duckdb.TYPE_DOUBLE},
		{"exp_zero_threshold_max", duckdb.TYPE_DOUBLE},
		{"created_at", duckdb.TYPE_BIGINT},
		{"updated_at", duckdb.TYPE_BIGINT},
	}
	stagedSeriesColumns = []stagedColumn{
		{"id", duckdb.TYPE_VARCHAR},
		{"descriptor_id", duckdb.TYPE_VARCHAR},
		{"labels", duckdb.TYPE_VARCHAR},
		{"labels_key", duckdb.TYPE_VARCHAR},
		{"component_type", duckdb.TYPE_VARCHAR},
		{"component_namespace", duckdb.TYPE_VARCHAR},
		{"component_name", duckdb.TYPE_VARCHAR},
		{"created_at", duckdb.TYPE_BIGINT},
		{"updated_at", duckdb.TYPE_BIGINT},
	}
	stagedSeriesAttributeColumns = []stagedColumn{
		{"series_id", duckdb.TYPE_VARCHAR},
		{"descriptor_id", duckdb.TYPE_VARCHAR},
		{"key", duckdb.TYPE_VARCHAR},
		{"value_kind", duckdb.TYPE_VARCHAR},
		{"value_key", duckdb.TYPE_VARCHAR},
		{"value_string", duckdb.TYPE_VARCHAR},
		{"value_bool", duckdb.TYPE_BOOLEAN},
		{"value_int", duckdb.TYPE_BIGINT},
		{"value_double", duckdb.TYPE_DOUBLE},
		{"source_mask", duckdb.TYPE_INTEGER},
		{"updated_at", duckdb.TYPE_BIGINT},
	}
	stagedAttributeKeyColumns = []stagedColumn{
		{"descriptor_id", duckdb.TYPE_VARCHAR},
		{"key", duckdb.TYPE_VARCHAR},
		{"value_kind", duckdb.TYPE_VARCHAR},
		{"source_mask", duckdb.TYPE_INTEGER},
		{"first_seen_at", duckdb.TYPE_BIGINT},
		{"last_seen_at", duckdb.TYPE_BIGINT},
	}
	stagedNumberPointColumns = []stagedColumn{
		{"point_id", duckdb.TYPE_VARCHAR},
		{"timestamp", duckdb.TYPE_BIGINT},
		{"ingested_at", duckdb.TYPE_BIGINT},
		{"start_timestamp", duckdb.TYPE_BIGINT},
		{"series_id", duckdb.TYPE_VARCHAR},
		{"number_int", duckdb.TYPE_BIGINT},
		{"number_double", duckdb.TYPE_DOUBLE},
	}
	stagedHistogramPointColumns = []stagedColumn{
		{"point_id", duckdb.TYPE_VARCHAR},
		{"timestamp", duckdb.TYPE_BIGINT},
		{"ingested_at", duckdb.TYPE_BIGINT},
		{"start_timestamp", duckdb.TYPE_BIGINT},
		{"series_id", duckdb.TYPE_VARCHAR},
		{"count", duckdb.TYPE_UBIGINT},
		{"has_sum", duckdb.TYPE_BOOLEAN},
		{"sum", duckdb.TYPE_DOUBLE},
		{"min", duckdb.TYPE_DOUBLE},
		{"max", duckdb.TYPE_DOUBLE},
		{"bucket_counts", duckdb.TYPE_VARCHAR},
	}
	stagedExponentialHistogramPointColumns = []stagedColumn{
		{"point_id", duckdb.TYPE_VARCHAR},
		{"timestamp", duckdb.TYPE_BIGINT},
		{"ingested_at", duckdb.TYPE_BIGINT},
		{"start_timestamp", duckdb.TYPE_BIGINT},
		{"series_id", duckdb.TYPE_VARCHAR},
		{"count", duckdb.TYPE_UBIGINT},
		{"has_sum", duckdb.TYPE_BOOLEAN},
		{"sum", duckdb.TYPE_DOUBLE},
		{"min", duckdb.TYPE_DOUBLE},
		{"max", duckdb.TYPE_DOUBLE},
		{"scale", duckdb.TYPE_INTEGER},
		{"zero_count", duckdb.TYPE_UBIGINT},
		{"zero_threshold", duckdb.TYPE_DOUBLE},
		{"positive_offset", duckdb.TYPE_INTEGER},
		{"positive_counts", duckdb.TYPE_VARCHAR},
		{"negative_offset", duckdb.TYPE_INTEGER},
		{"negative_counts", duckdb.TYPE_VARCHAR},
	}
)

func upsertMetricDescriptors(ctx context.Context, conn *sql.Conn, batch *metricWriteBatch, now int64) error {
	if len(batch.descriptors) == 0 {
		return nil
	}

	return appendStagedRows(ctx, conn, `
INSERT INTO metric_descriptors (
	id, name, kind, number_value_type, unit, description, temporality,
	scope_name, scope_version, scope_schema_url, explicit_bounds,
	exp_min_scale, exp_max_scale, exp_zero_threshold_min, exp_zero_threshold_max,
	created_at, updated_at
)
SELECT
	id, name, kind, number_value_type, unit, description, temporality,
	scope_name, scope_version, scope_schema_url, CAST(explicit_bounds AS JSON),
	exp_min_scale, exp_max_scale, exp_zero_threshold_min, exp_zero_threshold_max,
	created_at, updated_at
FROM staged
ON CONFLICT (id) DO UPDATE SET
	description = CASE
		WHEN EXCLUDED.description = '' THEN metric_descriptors.description
		ELSE EXCLUDED.description
	END,
	exp_min_scale = CASE
		WHEN metric_descriptors.exp_min_scale IS NULL THEN EXCLUDED.exp_min_scale
		WHEN EXCLUDED.exp_min_scale IS NULL THEN metric_descriptors.exp_min_scale
		ELSE LEAST(metric_descriptors.exp_min_scale, EXCLUDED.exp_min_scale)
	END,
	exp_max_scale = CASE
		WHEN metric_descriptors.exp_max_scale IS NULL THEN EXCLUDED.exp_max_scale
		WHEN EXCLUDED.exp_max_scale IS NULL THEN metric_descriptors.exp_max_scale
		ELSE GREATEST(metric_descriptors.exp_max_scale, EXCLUDED.exp_max_scale)
	END,
	exp_zero_threshold_min = CASE
		WHEN metric_descriptors.exp_zero_threshold_min IS NULL THEN EXCLUDED.exp_zero_threshold_min
		WHEN EXCLUDED.exp_zero_threshold_min IS NULL THEN metric_descriptors.exp_zero_threshold_min
		ELSE LEAST(metric_descriptors.exp_zero_threshold_min, EXCLUDED.exp_zero_threshold_min)
	END,
	exp_zero_threshold_max = CASE
		WHEN metric_descriptors.exp_zero_threshold_max IS NULL THEN EXCLUDED.exp_zero_threshold_max
		WHEN EXCLUDED.exp_zero_threshold_max IS NULL THEN metric_descriptors.exp_zero_threshold_max
		ELSE GREATEST(metric_descriptors.exp_zero_threshold_max, EXCLUDED.exp_zero_threshold_max)
	END,
	updated_at = EXCLUDED.updated_at
`, stagedDescriptorColumns, func(appender *duckdb.Appender) error {
		for _, descriptor := range batch.descriptors {
			var explicitBounds any
			if descriptor.kind == vmetricsv1.MetricDescriptor_HISTOGRAM {
				explicitBounds = marshalFloat64Slice(descriptor.explicitBounds)
			}

			if err := appender.AppendRow(descriptor.id, descriptor.name, kindToString(descriptor.kind),
				numberValueTypeToString(descriptor.numberValueType), descriptor.unit, descriptor.description,
				temporalityToString(descriptor.temporality), descriptor.scopeName, descriptor.scopeVersion,
				descriptor.scopeSchemaURL, explicitBounds,
				nullableInt32(descriptor.expMinimumScale), nullableInt32(descriptor.expMaximumScale),
				nullableFloat64(descriptor.expMinimumThreshold), nullableFloat64(descriptor.expMaximumThreshold),
				now, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func upsertMetricSeries(ctx context.Context, conn *sql.Conn, batch *metricWriteBatch, now int64) error {
	if len(batch.series) == 0 {
		return nil
	}

	return appendStagedRows(ctx, conn, `
INSERT INTO metric_series (
	id, descriptor_id, labels, labels_key,
	component_type, component_namespace, component_name,
	created_at, updated_at
)
SELECT
	id, descriptor_id, CAST(labels AS JSON), labels_key,
	component_type, component_namespace, component_name,
	created_at, updated_at
FROM staged
ON CONFLICT (id) DO UPDATE SET updated_at = EXCLUDED.updated_at
`, stagedSeriesColumns, func(appender *duckdb.Appender) error {
		for _, series := range batch.series {
			labelsJSON, err := series.storedLabelsJSON()
			if err != nil {
				return err
			}
			if err := appender.AppendRow(series.id, series.descriptorID, labelsJSON, series.labelsKey,
				series.componentType, series.componentNamespace, series.componentName, now, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func upsertMetricSeriesAttributes(ctx context.Context, conn *sql.Conn, batch *metricWriteBatch, now int64) error {
	total := 0
	for _, series := range batch.series {
		total += len(series.labels)
	}
	if total == 0 {
		return nil
	}

	return appendStagedRows(ctx, conn, `
INSERT INTO metric_series_attributes (
	series_id, descriptor_id, key, value_kind, value_key,
	value_string, value_bool, value_int, value_double,
	source_mask, updated_at
)
SELECT
	series_id, descriptor_id, key, value_kind, value_key,
	value_string, value_bool, value_int, value_double,
	source_mask, updated_at
FROM staged
ON CONFLICT (series_id, key) DO UPDATE SET
	source_mask = metric_series_attributes.source_mask | EXCLUDED.source_mask,
	updated_at = EXCLUDED.updated_at
`, stagedSeriesAttributeColumns, func(appender *duckdb.Appender) error {
		for _, series := range batch.series {
			for _, attr := range series.labels {
				var stringValue any
				var boolValue any
				var intValue any
				var doubleValue any
				switch attr.Kind {
				case "STRING":
					stringValue = attr.StringValue
				case "BOOL":
					boolValue = nullableBool(attr.BoolValue)
				case "INT64":
					intValue = nullableInt64(attr.IntValue)
				case "DOUBLE":
					doubleValue = nullableFloat64(attr.DoubleValue)
				}

				if err := appender.AppendRow(series.id, series.descriptorID, attr.Key, attr.Kind, attr.valueKey(),
					stringValue, boolValue, intValue, doubleValue, int32(attr.SourceMask), now); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func checkMetricAttributeKeyKinds(ctx context.Context, conn *sql.Conn, batch *metricWriteBatch) error {
	if len(batch.attributes) == 0 {
		return nil
	}

	seen := map[string]struct{}{}
	descriptorIDs := make([]string, 0, len(batch.descriptors))
	for _, attr := range batch.attributes {
		if _, ok := seen[attr.descriptorID]; ok {
			continue
		}
		seen[attr.descriptorID] = struct{}{}
		descriptorIDs = append(descriptorIDs, attr.descriptorID)
	}
	sort.Strings(descriptorIDs)

	for len(descriptorIDs) > 0 {
		chunk := descriptorIDs[:min(len(descriptorIDs), maxAttributeKindCheckDescriptors)]
		descriptorIDs = descriptorIDs[len(chunk):]

		placeholders := make([]string, 0, len(chunk))
		args := make([]any, 0, len(chunk))
		for _, descriptorID := range chunk {
			placeholders = append(placeholders, "?")
			args = append(args, descriptorID)
		}

		if err := func() error {
			rows, err := conn.QueryContext(ctx, `
SELECT descriptor_id, key, value_kind
FROM metric_attribute_keys
WHERE descriptor_id IN (`+strings.Join(placeholders, ",")+`)
`, args...)
			if err != nil {
				return err
			}
			defer rows.Close()

			for rows.Next() {
				var descriptorID, key, storedKind string
				if err := rows.Scan(&descriptorID, &key, &storedKind); err != nil {
					return err
				}
				attr := batch.attributes[attributeRecordKey(descriptorID, key)]
				if attr != nil && attr.valueKind != storedKind {
					return status.Errorf(codes.InvalidArgument,
						"metric attribute %s changed value kind from %s to %s", key, storedKind, attr.valueKind)
				}
			}
			return rows.Err()
		}(); err != nil {
			return err
		}
	}

	return nil
}

func upsertMetricAttributeKeys(ctx context.Context, conn *sql.Conn, batch *metricWriteBatch, now int64) error {
	if len(batch.attributes) == 0 {
		return nil
	}

	return appendStagedRows(ctx, conn, `
INSERT INTO metric_attribute_keys (
	descriptor_id, key, value_kind, source_mask, first_seen_at, last_seen_at
)
SELECT
	descriptor_id, key, value_kind, source_mask, first_seen_at, last_seen_at
FROM staged
ON CONFLICT (descriptor_id, key) DO UPDATE SET
	source_mask = metric_attribute_keys.source_mask | EXCLUDED.source_mask,
	last_seen_at = EXCLUDED.last_seen_at
`, stagedAttributeKeyColumns, func(appender *duckdb.Appender) error {
		for _, attr := range batch.attributes {
			if err := appender.AppendRow(attr.descriptorID, attr.key, attr.valueKind,
				int32(attr.sourceMask), now, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func replaceNumberPoints(ctx context.Context, conn *sql.Conn, points []numberPointRecord) error {
	if len(points) == 0 {
		return nil
	}

	for _, window := range splitMetricPointWindows(points, func(point numberPointRecord) time.Time {
		return point.timestamp
	}) {
		from, to := metricPointTimeRange(window, func(point numberPointRecord) time.Time { return point.timestamp })
		if err := appendStagedRows(ctx, conn, fmt.Sprintf(`
INSERT INTO metric_number_points (
	point_id, timestamp, ingested_at, start_timestamp, series_id, number_int, number_double
)
SELECT
	s.point_id, s.timestamp, s.ingested_at, s.start_timestamp, s.series_id, s.number_int, s.number_double
FROM staged s
WHERE NOT EXISTS (
	SELECT 1 FROM metric_number_points p
	WHERE p.timestamp >= %d AND p.timestamp <= %d AND p.point_id = s.point_id
)
`, from, to), stagedNumberPointColumns, func(appender *duckdb.Appender) error {
			for _, point := range window {
				if err := appender.AppendRow(point.pointID, metricTimeToDB(point.timestamp),
					metricTimeToDB(point.ingestedAt), nullableMetricTimeToDB(point.startTimestamp),
					point.seriesID, nullableInt64(point.intValue), nullableFloat64(point.doubleValue)); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}

	return nil
}

func replaceHistogramPoints(ctx context.Context, conn *sql.Conn, points []histogramPointRecord) error {
	if len(points) == 0 {
		return nil
	}

	for _, window := range splitMetricPointWindows(points, func(point histogramPointRecord) time.Time {
		return point.timestamp
	}) {
		from, to := metricPointTimeRange(window, func(point histogramPointRecord) time.Time { return point.timestamp })
		if err := appendStagedRows(ctx, conn, fmt.Sprintf(`
INSERT INTO metric_histogram_points (
	point_id, timestamp, ingested_at, start_timestamp, series_id,
	count, has_sum, sum, min, max, bucket_counts
)
SELECT
	s.point_id, s.timestamp, s.ingested_at, s.start_timestamp, s.series_id,
	s.count, s.has_sum, s.sum, s.min, s.max, CAST(s.bucket_counts AS JSON)
FROM staged s
WHERE NOT EXISTS (
	SELECT 1 FROM metric_histogram_points p
	WHERE p.timestamp >= %d AND p.timestamp <= %d AND p.point_id = s.point_id
)
`, from, to), stagedHistogramPointColumns, func(appender *duckdb.Appender) error {
			for _, point := range window {
				if err := appender.AppendRow(point.pointID, metricTimeToDB(point.timestamp),
					metricTimeToDB(point.ingestedAt), nullableMetricTimeToDB(point.startTimestamp),
					point.seriesID, point.count, point.hasSum,
					nullableFloat64(point.sum), nullableFloat64(point.min), nullableFloat64(point.max),
					marshalUint64Slice(point.bucketCounts)); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}

	return nil
}

func replaceExponentialHistogramPoints(ctx context.Context, conn *sql.Conn,
	points []exponentialHistogramPointRecord) error {
	if len(points) == 0 {
		return nil
	}

	for _, window := range splitMetricPointWindows(points, func(point exponentialHistogramPointRecord) time.Time {
		return point.timestamp
	}) {
		from, to := metricPointTimeRange(window, func(point exponentialHistogramPointRecord) time.Time {
			return point.timestamp
		})
		if err := appendStagedRows(ctx, conn, fmt.Sprintf(`
INSERT INTO metric_exponential_histogram_points (
	point_id, timestamp, ingested_at, start_timestamp, series_id,
	count, has_sum, sum, min, max, scale, zero_count, zero_threshold,
	positive_offset, positive_counts, negative_offset, negative_counts
)
SELECT
	s.point_id, s.timestamp, s.ingested_at, s.start_timestamp, s.series_id,
	s.count, s.has_sum, s.sum, s.min, s.max, s.scale, s.zero_count, s.zero_threshold,
	s.positive_offset, CAST(s.positive_counts AS JSON), s.negative_offset, CAST(s.negative_counts AS JSON)
FROM staged s
WHERE NOT EXISTS (
	SELECT 1 FROM metric_exponential_histogram_points p
	WHERE p.timestamp >= %d AND p.timestamp <= %d AND p.point_id = s.point_id
)
`, from, to), stagedExponentialHistogramPointColumns, func(appender *duckdb.Appender) error {
			for _, point := range window {
				if err := appender.AppendRow(point.pointID, metricTimeToDB(point.timestamp),
					metricTimeToDB(point.ingestedAt), nullableMetricTimeToDB(point.startTimestamp),
					point.seriesID, point.count, point.hasSum,
					nullableFloat64(point.sum), nullableFloat64(point.min), nullableFloat64(point.max), point.scale,
					point.zeroCount, point.zeroThreshold, point.positiveOffset, marshalUint64Slice(point.positiveCounts),
					point.negativeOffset, marshalUint64Slice(point.negativeCounts)); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}

	return nil
}

func metricPointTimeRange[T any](points []T, timestamp func(T) time.Time) (int64, int64) {
	from := metricTimeToDB(timestamp(points[0]))
	to := from
	for _, point := range points[1:] {
		value := metricTimeToDB(timestamp(point))
		if value < from {
			from = value
		}
		if value > to {
			to = value
		}
	}
	return from, to
}

func splitMetricPointWindows[T any](points []T, timestamp func(T) time.Time) [][]T {
	from, to := metricPointTimeRange(points, timestamp)
	if time.Duration(to-from) <= pointDedupeWindowGap {
		return [][]T{points}
	}

	sorted := append([]T(nil), points...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return timestamp(sorted[i]).Before(timestamp(sorted[j]))
	})

	type windowGap struct {
		index int
		size  time.Duration
	}

	var gaps []windowGap
	for i := 1; i < len(sorted); i++ {
		if size := timestamp(sorted[i]).Sub(timestamp(sorted[i-1])); size > pointDedupeWindowGap {
			gaps = append(gaps, windowGap{index: i, size: size})
		}
	}
	if len(gaps) >= maxPointDedupeWindows {
		sort.SliceStable(gaps, func(i, j int) bool {
			return gaps[i].size > gaps[j].size
		})
		gaps = gaps[:maxPointDedupeWindows-1]
		sort.Slice(gaps, func(i, j int) bool {
			return gaps[i].index < gaps[j].index
		})
	}

	ret := make([][]T, 0, len(gaps)+1)
	start := 0
	for _, gap := range gaps {
		ret = append(ret, sorted[start:gap.index])
		start = gap.index
	}
	return append(ret, sorted[start:])
}

func appendStagedRows(ctx context.Context, conn *sql.Conn, query string, columns []stagedColumn,
	fn func(*duckdb.Appender) error) error {
	types := make([]duckdb.TypeInfo, 0, len(columns))
	names := make([]string, 0, len(columns))
	for _, column := range columns {
		info, err := duckdb.NewTypeInfo(column.kind)
		if err != nil {
			return err
		}
		types = append(types, info)
		names = append(names, column.name)
	}

	return conn.Raw(func(raw any) error {
		driverConn, ok := raw.(driver.Conn)
		if !ok {
			return fmt.Errorf("unexpected DuckDB driver connection type: %T", raw)
		}

		appender, err := duckdb.NewQueryAppender(driverConn, query, "staged", types, names)
		if err != nil {
			return err
		}

		if err := fn(appender); err != nil {
			_ = appender.Clear()
			_ = appender.CloseWithCancel(ctx)
			return err
		}
		return appender.CloseWithCancel(ctx)
	})
}

func nullableInt64(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableInt32(value *int32) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableBool(value *bool) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableFloat64(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}
