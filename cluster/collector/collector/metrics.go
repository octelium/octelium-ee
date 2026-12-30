// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package collector

import (
	"context"

	"github.com/octelium/octelium-ee/cluster/collector/collector/octeliumotlpexporter"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
)

const shutdownErrorType = "Shutdown"

var telemetryDestinations = map[string]string{
	"awss3":                   "AWS_S3",
	"azuredataexplorer":       "AZURE_DATA_EXPLORER",
	"azure_monitor":           "AZURE_MONITOR",
	"azuremonitor":            "AZURE_MONITOR",
	"clickhouse":              "CLICKHOUSE",
	"datadog":                 "DATADOG",
	"elasticsearch":           "ELASTICSEARCH",
	"influxdb":                "INFLUXDB",
	"kafka":                   "KAFKA",
	"logzio":                  "LOGZIO",
	"otlp":                    "OTLP",
	"otlp_grpc":               "OTLP",
	"otlp_http":               "OTLP_HTTP",
	"otlphttp":                "OTLP_HTTP",
	"prometheus_remote_write": "PROMETHEUS_REMOTE_WRITE",
	"prometheusremotewrite":   "PROMETHEUS_REMOTE_WRITE",
	"splunk_hec":              "SPLUNK",
	"sumologic":               "SUMO_LOGIC",
}

func getTelemetryDestination(id component.ID) string {
	if id.Type().String() == "octelium_otlp" {
		switch id.Name() {
		case "logstore":
			return metricsee.TelemetryDestinationLogStore
		case "metricstore":
			return metricsee.TelemetryDestinationMetricStore
		}
	}

	if ret, ok := telemetryDestinations[id.Type().String()]; ok {
		return ret
	}

	return metricsee.TelemetryDestinationOther
}

func getTelemetryDestinations(exporters []string) []string {
	ret := make([]string, 0, len(exporters))
	for _, name := range exporters {
		var id component.ID
		if err := id.UnmarshalText([]byte(name)); err != nil {
			ret = append(ret, metricsee.TelemetryDestinationOther)
			continue
		}
		ret = append(ret, getTelemetryDestination(id))
	}

	return ret
}

type exporterRecords struct {
	signal  string
	outcome string
	reason  string
}

var exporterRecordsByName = map[string]*exporterRecords{
	"otelcol_exporter_sent_log_records": {
		signal: metricsee.TelemetrySignalLogs, outcome: metrics.OutcomeSuccess,
	},
	"otelcol_exporter_sent_metric_points": {
		signal: metricsee.TelemetrySignalMetrics, outcome: metrics.OutcomeSuccess,
	},
	"otelcol_exporter_send_failed_log_records": {
		signal: metricsee.TelemetrySignalLogs, outcome: metrics.OutcomeFailure,
		reason: metricsee.TelemetryPipelineReasonExport,
	},
	"otelcol_exporter_send_failed_metric_points": {
		signal: metricsee.TelemetrySignalMetrics, outcome: metrics.OutcomeFailure,
		reason: metricsee.TelemetryPipelineReasonExport,
	},
	"otelcol_exporter_enqueue_failed_log_records": {
		signal: metricsee.TelemetrySignalLogs, outcome: metrics.OutcomeFailure,
		reason: metricsee.TelemetryPipelineReasonQueueFull,
	},
	"otelcol_exporter_enqueue_failed_metric_points": {
		signal: metricsee.TelemetrySignalMetrics, outcome: metrics.OutcomeFailure,
		reason: metricsee.TelemetryPipelineReasonQueueFull,
	},
}

func withExporterMetrics(set exporter.Settings, isPersistent bool) exporter.Settings {
	set.MeterProvider = &exporterMeterProvider{
		MeterProvider: set.MeterProvider,
		destination:   getTelemetryDestination(set.ID),
		isPersistent:  isPersistent,
	}

	return set
}

type exporterMeterProvider struct {
	metric.MeterProvider
	destination  string
	isPersistent bool
}

func (p *exporterMeterProvider) Meter(name string, opts ...metric.MeterOption) metric.Meter {
	return &exporterMeter{
		Meter: p.MeterProvider.Meter(name, opts...),
		p:     p,
	}
}

type exporterMeter struct {
	metric.Meter
	p *exporterMeterProvider
}

func (m *exporterMeter) Int64Counter(name string, opts ...metric.Int64CounterOption) (metric.Int64Counter, error) {
	ret, err := m.Meter.Int64Counter(name, opts...)
	if err != nil {
		return ret, err
	}

	records, ok := exporterRecordsByName[name]
	if !ok {
		return ret, nil
	}

	return &exporterCounter{
		Int64Counter: ret,
		p:            m.p,
		records:      records,
	}, nil
}

type exporterCounter struct {
	metric.Int64Counter
	p       *exporterMeterProvider
	records *exporterRecords
}

func (c *exporterCounter) Enabled(context.Context) bool {
	return true
}

func (c *exporterCounter) Add(ctx context.Context, incr int64, opts ...metric.AddOption) {
	c.Int64Counter.Add(ctx, incr, opts...)

	if incr < 1 {
		return
	}

	reason := c.records.reason
	if reason == metricsee.TelemetryPipelineReasonExport && isShutdownFailure(opts) {
		if c.p.isPersistent {
			return
		}
		reason = metricsee.TelemetryPipelineReasonShutdown
	}

	metricsee.AddTelemetryPipelineRecords(ctx, int(incr), c.records.signal, c.p.destination,
		c.records.outcome, reason)
}

func isShutdownFailure(opts []metric.AddOption) bool {
	attrs := metric.NewAddConfig(opts).Attributes()
	val, ok := attrs.Value(semconv.ErrorTypeKey)
	return ok && val.AsString() == shutdownErrorType
}

func newInternalExporterFactory(o *octeliumotlpexporter.Opts) exporter.Factory {
	f := octeliumotlpexporter.NewFactory(o)

	return exporter.NewFactory(f.Type(), f.CreateDefaultConfig,
		exporter.WithLogs(func(ctx context.Context, set exporter.Settings, cfg component.Config) (exporter.Logs, error) {
			return f.CreateLogs(ctx, withExporterMetrics(set, hasPersistentQueue(cfg)), cfg)
		}, f.LogsStability()),
		exporter.WithMetrics(func(ctx context.Context, set exporter.Settings, cfg component.Config) (exporter.Metrics, error) {
			return f.CreateMetrics(ctx, withExporterMetrics(set, hasPersistentQueue(cfg)), cfg)
		}, f.MetricsStability()),
	)
}

func hasPersistentQueue(cfg component.Config) bool {
	c, ok := cfg.(*octeliumotlpexporter.Config)
	return ok && c.QueueConfig.HasValue() && c.QueueConfig.Get().StorageID != nil
}

type configStatus struct {
	isExporterIgnored     bool
	isInlineConfigIgnored bool
	isInternalOnly        bool
	isMemoryQueue         bool
}

func (c *provider) observeMetrics() {
	metricsee.TelemetryPipelineDegraded.Observe(func(observe metrics.ObserveFn[int64]) {
		s := c.getServedStatus()
		if s == nil {
			return
		}

		observeBool := func(val bool, reason string) {
			var ret int64
			if val {
				ret = 1
			}
			observe(ret, metrics.AttrReason.String(reason))
		}

		observeBool(s.isExporterIgnored, metricsee.TelemetryPipelineDegradedReasonExporterIgnored)
		observeBool(s.isInlineConfigIgnored, metricsee.TelemetryPipelineDegradedReasonInlineConfigIgnored)
		observeBool(s.isInternalOnly, metricsee.TelemetryPipelineDegradedReasonInternalOnly)
		observeBool(s.isMemoryQueue, metricsee.TelemetryPipelineDegradedReasonMemoryQueue)
	})
}
