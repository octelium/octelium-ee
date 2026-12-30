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
	"errors"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func addMetricPoints(count int64, outcome, reason string) {
	if count <= 0 {
		return
	}

	attrs := []attribute.KeyValue{metrics.AttrOutcome.String(outcome)}
	if reason != "" {
		attrs = append(attrs, metrics.AttrReason.String(reason))
	}
	metricsee.MetricStorePoints.Add(context.Background(), count, attrs...)
}

func addRejectedMetricPoints(count int64, reason string) {
	addMetricPoints(count, metrics.OutcomeRejected, reason)
}

func addFinishedMetricPoints(count int64, err error) {
	switch {
	case err == nil:
		addMetricPoints(count, metrics.OutcomeSuccess, "")
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		addMetricPoints(count, metrics.OutcomeCancelled, "")
	case status.Code(err) == codes.InvalidArgument:
		addRejectedMetricPoints(count, metricsee.MetricStorePointReasonInvalid)
	default:
		addMetricPoints(count, metrics.OutcomeFailure, metricsee.MetricStorePointReasonStorage)
	}
}

func (s *Server) observeMetrics() {
	metricsee.MetricStoreStorageUsage.Observe(func(observe metrics.ObserveFn[int64]) {
		if usage := s.storageUsage.Load(); usage != nil && usage.TotalBytes > 0 {
			observe(usage.UsedBytes())
		}
	})

	metricsee.MetricStoreStorageLimit.Observe(func(observe metrics.ObserveFn[int64]) {
		if usage := s.storageUsage.Load(); usage != nil && usage.TotalBytes > 0 {
			observe(int64(usage.TotalBytes))
		}
	})
}
