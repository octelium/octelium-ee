// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package octeliumdecoupleprocessor

import (
	"errors"
	"testing"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/processor/memorylimiterprocessor"
	"go.opentelemetry.io/collector/processor/processortest"
)

func getLostCount(m *metricstest.Reader, signal, destination, reason string) int {
	return int(m.GetValue(metricsee.TelemetryPipelineRecords.Definition,
		metricsee.AttrTelemetrySignal.String(signal),
		metricsee.AttrTelemetryDestination.String(destination),
		metrics.AttrOutcome.String(metrics.OutcomeFailure),
		metrics.AttrReason.String(reason)))
}

func TestMetricsDrops(t *testing.T) {
	m := metricstest.New(t)

	cfg := newTestConfig()
	cfg.QueueSize = 1
	cfg.Destinations = []string{"OTLP", "KAFKA"}

	next := newBlockingLogs()
	logs, _ := createTestLogs(t, cfg, next)

	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(2)))
	assert.Equal(t, 2, getLostCount(m, "LOGS", "OTLP", "SHUTDOWN"))
	assert.Equal(t, 2, getLostCount(m, "LOGS", "KAFKA", "SHUTDOWN"))

	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))
	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(1)))
	<-next.received
	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(2)))
	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(5)))
	assert.Equal(t, 5, getLostCount(m, "LOGS", "OTLP", "QUEUE_FULL"))
	assert.Equal(t, 5, getLostCount(m, "LOGS", "KAFKA", "QUEUE_FULL"))

	close(next.release)
	require.NoError(t, logs.Shutdown(t.Context()))
	assert.Len(t, m.ListPoints(metricsee.TelemetryPipelineRecords.Definition), 4)
}

func TestMetricsShutdown(t *testing.T) {
	m := metricstest.New(t)

	cfg := newTestConfig()
	cfg.ShutdownTimeout = 10 * time.Millisecond
	cfg.Destinations = []string{"OTLP"}

	next := newBlockingLogs()
	logs, _ := createTestLogs(t, cfg, next)
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))
	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(1)))
	<-next.received
	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(2)))
	require.NoError(t, logs.Shutdown(t.Context()))
	assert.Equal(t, 3, getLostCount(m, "LOGS", "OTLP", "SHUTDOWN"))
}

func TestMetricsMemoryLimit(t *testing.T) {
	m := metricstest.New(t)

	limiterFactory := memorylimiterprocessor.NewFactory()
	limiterCfg := limiterFactory.CreateDefaultConfig().(*memorylimiterprocessor.Config)
	limiterCfg.CheckInterval = 10 * time.Millisecond
	limiterCfg.MemoryLimitMiB = 1
	require.NoError(t, limiterCfg.Validate())
	limiter, err := limiterFactory.CreateMetrics(t.Context(),
		processortest.NewNopSettings(limiterFactory.Type()), limiterCfg, &consumertest.MetricsSink{})
	require.NoError(t, err)
	require.NoError(t, limiter.Start(t.Context(), componenttest.NewNopHost()))
	defer limiter.Shutdown(t.Context())

	require.Eventually(t, func() bool {
		return limiter.ConsumeMetrics(t.Context(), newTestMetrics(1)) != nil
	}, 5*time.Second, 10*time.Millisecond)

	cfg := newTestConfig()
	cfg.Destinations = []string{"DATADOG"}
	proc, err := NewFactory().CreateMetrics(t.Context(), newTestSettings(t), cfg, limiter)
	require.NoError(t, err)
	require.NoError(t, proc.Start(t.Context(), componenttest.NewNopHost()))
	require.NoError(t, proc.ConsumeMetrics(t.Context(), newTestMetrics(4)))
	require.NoError(t, proc.Shutdown(t.Context()))
	assert.Equal(t, 4, getLostCount(m, "METRICS", "DATADOG", "MEMORY_LIMIT"))
}

func TestMetricsDownstreamErrors(t *testing.T) {
	m := metricstest.New(t)

	cfg := newTestConfig()
	cfg.Destinations = []string{"OTLP"}
	next := newBlockingLogs()
	next.err = errors.New("downstream failure")
	close(next.release)

	logs, _ := createTestLogs(t, cfg, next)
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))
	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(2)))
	require.NoError(t, logs.Shutdown(t.Context()))
	assert.Empty(t, m.ListPoints(metricsee.TelemetryPipelineRecords.Definition))
}
