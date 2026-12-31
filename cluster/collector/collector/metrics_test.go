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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/otel/attribute"
)

func getPipelineRecords(m *metricstest.Reader, signal, destination, outcome, reason string) int {
	attrs := []attribute.KeyValue{
		metricsee.AttrTelemetrySignal.String(signal),
		metricsee.AttrTelemetryDestination.String(destination),
		metrics.AttrOutcome.String(outcome),
	}
	if reason != "" {
		attrs = append(attrs, metrics.AttrReason.String(reason))
	}

	return int(m.GetValue(metricsee.TelemetryPipelineRecords.Definition, attrs...))
}

func getDegradedReasons(t *testing.T, m *metricstest.Reader) []string {
	t.Helper()

	points := m.ListPoints(metricsee.TelemetryPipelineDegraded.Definition)
	require.Len(t, points, 4)

	ret := []string{}
	for _, point := range points {
		if point.Value == 0 {
			continue
		}
		reason, ok := point.Attributes.Value(metrics.AttrReason)
		require.True(t, ok)
		ret = append(ret, reason.AsString())
	}

	return ret
}

func TestTelemetryDestinations(t *testing.T) {
	factories, err := getFactories(nil)
	require.NoError(t, err)

	for typ := range factories.Exporters {
		if typ.String() == "octelium_otlp" {
			continue
		}
		assert.NotEqual(t, metricsee.TelemetryDestinationOther,
			getTelemetryDestination(component.NewIDWithName(typ, "name")), typ.String())
	}

	defined := metrics.GetAttributeDefinition(metricsee.AttrTelemetryDestination).Values
	for typ, destination := range telemetryDestinations {
		assert.Contains(t, defined, destination, typ)
	}

	assert.Equal(t, []string{"LOG_STORE", "METRIC_STORE", "OTHER", "OTLP", "OTLP_HTTP", "OTHER", "OTHER"},
		getTelemetryDestinations([]string{"octelium_otlp/logstore", "octelium_otlp/metricstore",
			"octelium_otlp/extra", "otlp/uid", "otlp_http", "unknown/uid", "/"}))
}

func newTestMetricsExporter(t *testing.T, isPersistent bool, push func(context.Context, plog.Logs) error,
	opts ...exporterhelper.Option) exporter.Logs {
	t.Helper()

	set := exportertest.NewNopSettings(component.MustNewType("kafka"))
	ret, err := exporterhelper.NewLogs(t.Context(), withExporterMetrics(set, isPersistent), &struct{}{}, push, opts...)
	require.NoError(t, err)
	require.NoError(t, ret.Start(t.Context(), componenttest.NewNopHost()))
	return ret
}

func TestExporterMetrics(t *testing.T) {
	t.Run("sent", func(t *testing.T) {
		m := metricstest.New(t)
		exp := newTestMetricsExporter(t, false, func(context.Context, plog.Logs) error { return nil })
		require.NoError(t, exp.ConsumeLogs(t.Context(), newTestGuardedLogRecords(3)))
		require.NoError(t, exp.Shutdown(t.Context()))
		assert.Equal(t, 3, getPipelineRecords(m, "LOGS", "KAFKA", "SUCCESS", ""))
		assert.Len(t, m.ListPoints(metricsee.TelemetryPipelineRecords.Definition), 1)
	})

	t.Run("failed", func(t *testing.T) {
		m := metricstest.New(t)
		exp := newTestMetricsExporter(t, false, func(context.Context, plog.Logs) error { return errors.New("failed") })
		require.Error(t, exp.ConsumeLogs(t.Context(), newTestGuardedLogRecords(3)))
		require.NoError(t, exp.Shutdown(t.Context()))
		assert.Equal(t, 3, getPipelineRecords(m, "LOGS", "KAFKA", "FAILURE", "EXPORT"))
		assert.Len(t, m.ListPoints(metricsee.TelemetryPipelineRecords.Definition), 1)
	})

	t.Run("queue full", func(t *testing.T) {
		m := metricstest.New(t)
		started := make(chan struct{}, 8)
		release := make(chan struct{})
		queue := exporterhelper.NewDefaultQueueConfig()
		queue.QueueSize = 1
		queue.NumConsumers = 1
		exp := newTestMetricsExporter(t, false, func(context.Context, plog.Logs) error {
			started <- struct{}{}
			<-release
			return nil
		}, exporterhelper.WithQueue(configoptional.Some(queue)))

		failed := 0
		for range 5 {
			if err := exp.ConsumeLogs(t.Context(), newTestGuardedLogRecords(2)); err != nil {
				failed += 2
			}
		}
		require.NotZero(t, failed)
		<-started
		close(release)
		require.NoError(t, exp.Shutdown(t.Context()))
		assert.Equal(t, failed, getPipelineRecords(m, "LOGS", "KAFKA", "FAILURE", "QUEUE_FULL"))
		assert.Equal(t, 10-failed, getPipelineRecords(m, "LOGS", "KAFKA", "SUCCESS", ""))
	})

	for _, isPersistent := range []bool{false, true} {
		t.Run(fmt.Sprintf("shutdown persistent %t", isPersistent), func(t *testing.T) {
			m := metricstest.New(t)
			attempted := make(chan struct{}, 8)
			retry := configretry.NewDefaultBackOffConfig()
			retry.InitialInterval = time.Hour
			retry.MaxInterval = time.Hour
			retry.MaxElapsedTime = 0
			exp := newTestMetricsExporter(t, isPersistent, func(context.Context, plog.Logs) error {
				attempted <- struct{}{}
				return errors.New("unavailable")
			}, exporterhelper.WithRetry(retry),
				exporterhelper.WithQueue(configoptional.Some(exporterhelper.NewDefaultQueueConfig())))
			require.NoError(t, exp.ConsumeLogs(t.Context(), newTestGuardedLogRecords(2)))
			<-attempted
			require.NoError(t, exp.Shutdown(t.Context()))

			if isPersistent {
				assert.Empty(t, m.ListPoints(metricsee.TelemetryPipelineRecords.Definition))
			} else {
				assert.Equal(t, 2, getPipelineRecords(m, "LOGS", "KAFKA", "FAILURE", "SHUTDOWN"))
			}
		})
	}
}

func TestGuardedExporterMetrics(t *testing.T) {
	m := metricstest.New(t)

	logs := newTestGuardedLogs(t, func() *testGuardedLogs { return nil })
	require.ErrorIs(t, logs.ConsumeLogs(t.Context(), newTestGuardedLogRecords(3)), errGuardedExporterNotReady)
	require.ErrorIs(t, logs.ConsumeLogs(t.Context(), plog.NewLogs()), errGuardedExporterNotReady)
	assert.Equal(t, 3, getPipelineRecords(m, "LOGS", "OTHER", "FAILURE", "NOT_READY"))
}

func TestDegradedMetrics(t *testing.T) {
	m := metricstest.New(t)
	p := newCollectorProviderTest(t)
	p.storageDir = t.TempDir()
	p.observeMetrics()
	assert.Empty(t, m.ListPoints(metricsee.TelemetryPipelineDegraded.Definition))

	retrieve := func(level int32) []string {
		t.Helper()
		p.activeLevel.Store(level)
		_, err := p.retrieveConfig(t.Context())
		require.NoError(t, err)
		return getDegradedReasons(t, m)
	}

	assert.Empty(t, retrieve(collectorLevelFull))

	setTestInlineConfig(t, p, "processors:\n  batch/inline: {}\n")
	assert.Empty(t, retrieve(collectorLevelFull))
	assert.ElementsMatch(t, []string{"INLINE_CONFIG_IGNORED"}, retrieve(collectorLevelWithoutInlineConfig))
	assert.ElementsMatch(t, []string{"INTERNAL_ONLY"}, retrieve(collectorLevelInternal))
	assert.ElementsMatch(t, []string{"INTERNAL_ONLY", "MEMORY_QUEUE"}, retrieve(collectorLevelInternalMemoryQueue))

	setTestInlineConfig(t, p, "processors:\n  unknown/inline: {}\n")
	assert.ElementsMatch(t, []string{"INLINE_CONFIG_IGNORED"}, retrieve(collectorLevelFull))

	createOTLPHTTPExporter(t.Context(), t, p.octeliumC, "http://localhost:1",
		otlpHTTPBasicAuth("u", "nonexistent-secret"), true)
	assert.ElementsMatch(t, []string{"INLINE_CONFIG_IGNORED"}, retrieve(collectorLevelFull))

	createOTLPHTTPExporter(t.Context(), t, p.octeliumC, "http://localhost:1",
		otlpHTTPBasicAuth("u", "nonexistent-secret"), false)
	assert.ElementsMatch(t, []string{"EXPORTER_IGNORED", "INLINE_CONFIG_IGNORED"}, retrieve(collectorLevelFull))

	client := p.octeliumC
	p.octeliumC = &collectorErrorClient{ClientInterface: client,
		resources: &collectorErrorResources{err: errors.New("unavailable")}}
	assert.ElementsMatch(t, []string{"EXPORTER_IGNORED", "INLINE_CONFIG_IGNORED"}, retrieve(collectorLevelFull))
	assert.ElementsMatch(t, []string{"INTERNAL_ONLY"}, retrieve(collectorLevelInternal))
}

func TestServerPipelineMetrics(t *testing.T) {
	tst, err := otests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })

	m := metricstest.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	sink := newOTLPSink(t)
	t.Cleanup(sink.close)
	rejecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(rejecting.Close)

	srv := newTestCollectorServer(ctx, t, tst.C.OcteliumC)
	t.Cleanup(func() {
		cancel()
		srv.waitCollector(collectorStopTimeout)
	})

	accepting := createOTLPHTTPExporter(ctx, t, tst.C.OcteliumC, sink.endpoint(), nil, false)
	failing := createOTLPHTTPExporter(ctx, t, tst.C.OcteliumC, rejecting.URL, nil, false)
	setCollectorPipelines(ctx, t, tst.C.OcteliumC, []*enterprisev1.ClusterConfig_Spec_Collector_Pipeline{
		{
			Name:      "logs",
			Type:      enterprisev1.ClusterConfig_Spec_Collector_Pipeline_LOGS,
			Exporters: []string{accepting.Metadata.Name, failing.Metadata.Name},
		},
		{
			Name:      "metrics",
			Type:      enterprisev1.ClusterConfig_Spec_Collector_Pipeline_METRICS,
			Exporters: []string{accepting.Metadata.Name},
		},
	})
	srv.p.sendUpdate()

	requireEventuallyExportLogToSink(ctx, t, srv.receiverPort, sink)
	requireEventuallyExportMetricToSink(ctx, t, srv.receiverPort, sink)

	require.Eventually(t, func() bool {
		return getPipelineRecords(m, "LOGS", "LOG_STORE", "SUCCESS", "") > 0 &&
			getPipelineRecords(m, "METRICS", "METRIC_STORE", "SUCCESS", "") > 0 &&
			getPipelineRecords(m, "LOGS", "OTLP_HTTP", "SUCCESS", "") > 0 &&
			getPipelineRecords(m, "METRICS", "OTLP_HTTP", "SUCCESS", "") > 0 &&
			getPipelineRecords(m, "LOGS", "OTLP_HTTP", "FAILURE", "EXPORT") > 0
	}, 10*time.Second, 50*time.Millisecond)
	assert.Empty(t, getDegradedReasons(t, m))
}
