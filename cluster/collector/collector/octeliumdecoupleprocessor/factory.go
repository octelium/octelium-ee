// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package octeliumdecoupleprocessor

import (
	"context"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/processor"
)

var componentType = component.MustNewType("octelium_decouple")

var (
	logsSizer    = &plog.ProtoMarshaler{}
	metricsSizer = &pmetric.ProtoMarshaler{}
)

func NewFactory() processor.Factory {
	return processor.NewFactory(
		componentType,
		createDefaultConfig,
		processor.WithLogs(createLogs, component.StabilityLevelStable),
		processor.WithMetrics(createMetrics, component.StabilityLevelStable),
	)
}

func createDefaultConfig() component.Config {
	return &Config{
		QueueSize:       128,
		MaxQueuedBytes:  32 << 20,
		ShutdownTimeout: 5 * time.Second,
	}
}

func createLogs(
	_ context.Context,
	set processor.Settings,
	cfg component.Config,
	next consumer.Logs,
) (processor.Logs, error) {
	return &logsProcessor{
		decoupler: newDecoupler(set, cfg.(*Config), metricsee.TelemetrySignalLogs, func(ld plog.Logs) (int, int) {
			return ld.LogRecordCount(), logsSizer.LogsSize(ld)
		}, next.ConsumeLogs),
	}, nil
}

func createMetrics(
	_ context.Context,
	set processor.Settings,
	cfg component.Config,
	next consumer.Metrics,
) (processor.Metrics, error) {
	return &metricsProcessor{
		decoupler: newDecoupler(set, cfg.(*Config), metricsee.TelemetrySignalMetrics, func(md pmetric.Metrics) (int, int) {
			return md.DataPointCount(), metricsSizer.MetricsSize(md)
		}, next.ConsumeMetrics),
	}, nil
}
