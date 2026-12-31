// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metrics

import (
	"context"

	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
)

var TelemetryPipelineRecords = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.telemetry.pipeline.records",
	Unit: "{record}",
	Description: "Number of log records and metric data points that left the Collector by their final result. " +
		"What goes to two destinations counts twice.",
	Components: []string{componentCollector},
	Attributes: []attribute.Key{AttrTelemetrySignal, AttrTelemetryDestination,
		metrics.AttrOutcome, metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrOutcome: {metrics.OutcomeSuccess, metrics.OutcomeFailure},
		metrics.AttrReason: {TelemetryPipelineReasonQueueFull, TelemetryPipelineReasonMemoryLimit,
			TelemetryPipelineReasonNotReady, TelemetryPipelineReasonExport,
			TelemetryPipelineReasonShutdown},
	},
})

const (
	TelemetrySignalLogs    = "LOGS"
	TelemetrySignalMetrics = "METRICS"

	TelemetryDestinationLogStore    = "LOG_STORE"
	TelemetryDestinationMetricStore = "METRIC_STORE"
	TelemetryDestinationOther       = "OTHER"

	TelemetryPipelineReasonQueueFull   = "QUEUE_FULL"
	TelemetryPipelineReasonMemoryLimit = "MEMORY_LIMIT"
	TelemetryPipelineReasonNotReady    = "NOT_READY"
	TelemetryPipelineReasonExport      = "EXPORT"
	TelemetryPipelineReasonShutdown    = "SHUTDOWN"
)

var TelemetryPipelineDegraded = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name: "octelium.telemetry.pipeline.degraded",
	Unit: "1",
	Description: "Whether the Collector runs without a part of its configuration, 1 or 0 for each reason. " +
		"It is ready then too, but some destinations can get nothing.",
	Components: []string{componentCollector},
	Attributes: []attribute.Key{metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrReason: {TelemetryPipelineDegradedReasonExporterIgnored,
			TelemetryPipelineDegradedReasonInlineConfigIgnored,
			TelemetryPipelineDegradedReasonInternalOnly, TelemetryPipelineDegradedReasonMemoryQueue},
	},
})

const (
	TelemetryPipelineDegradedReasonExporterIgnored     = "EXPORTER_IGNORED"
	TelemetryPipelineDegradedReasonInlineConfigIgnored = "INLINE_CONFIG_IGNORED"
	TelemetryPipelineDegradedReasonInternalOnly        = "INTERNAL_ONLY"
	TelemetryPipelineDegradedReasonMemoryQueue         = "MEMORY_QUEUE"
)

func AddTelemetryPipelineRecords(ctx context.Context, count int, signal, destination, outcome, reason string) {
	attrs := []attribute.KeyValue{
		AttrTelemetrySignal.String(signal),
		AttrTelemetryDestination.String(destination),
		metrics.AttrOutcome.String(outcome),
	}
	if reason != "" {
		attrs = append(attrs, metrics.AttrReason.String(reason))
	}

	TelemetryPipelineRecords.Add(ctx, int64(count), attrs...)
}
