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

	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var metricPoints = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.metric_store.points",
	Unit: "{point}",
	Description: "Number of metric data points that MetricStore received by their result. " +
		"The Collector sends the points again when the queue is full or the storage fails.",
	Attributes: []attribute.Key{metrics.AttrOutcome, metrics.AttrReason},
})

const (
	metricPointsReasonInvalid   = "INVALID"
	metricPointsReasonQueueFull = "QUEUE_FULL"
	metricPointsReasonStorage   = "STORAGE"
)

func addMetricPoints(count int64, outcome, reason string) {
	if count <= 0 {
		return
	}

	attrs := []attribute.KeyValue{metrics.AttrOutcome.String(outcome)}
	if reason != "" {
		attrs = append(attrs, metrics.AttrReason.String(reason))
	}
	metricPoints.Add(context.Background(), count, attrs...)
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
		addRejectedMetricPoints(count, metricPointsReasonInvalid)
	default:
		addMetricPoints(count, metrics.OutcomeFailure, metricPointsReasonStorage)
	}
}
