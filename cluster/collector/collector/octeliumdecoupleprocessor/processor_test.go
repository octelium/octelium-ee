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
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/processortest"
)

func newTestLogs(records int) plog.Logs {
	ret := plog.NewLogs()
	logs := ret.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	for range records {
		logs.AppendEmpty().Body().SetStr(strings.Repeat("a", 128))
	}
	return ret
}

func newTestMetrics(points int) pmetric.Metrics {
	ret := pmetric.NewMetrics()
	metric := ret.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	metric.SetName("test")
	dps := metric.SetEmptyGauge().DataPoints()
	for range points {
		dps.AppendEmpty().SetIntValue(1)
	}
	return ret
}

func newTestSettings(t *testing.T) processor.Settings {
	ret := processortest.NewNopSettings(componentType)
	ret.ID = component.NewIDWithName(componentType, strings.ReplaceAll(t.Name(), "/", "-"))
	return ret
}

func newTestConfig() *Config {
	return createDefaultConfig().(*Config)
}

type blockingLogs struct {
	received chan plog.Logs
	release  chan struct{}
	err      error
}

func newBlockingLogs() *blockingLogs {
	return &blockingLogs{
		received: make(chan plog.Logs, 64),
		release:  make(chan struct{}),
	}
}

func (b *blockingLogs) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{}
}

func (b *blockingLogs) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	b.received <- ld
	select {
	case <-b.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return b.err
}

func createTestLogs(t *testing.T, cfg *Config, next consumer.Logs) (processor.Logs, processor.Settings) {
	t.Helper()

	set := newTestSettings(t)
	ret, err := NewFactory().CreateLogs(t.Context(), set, cfg, next)
	require.NoError(t, err)
	return ret, set
}

func TestConfigValidation(t *testing.T) {
	require.NoError(t, newTestConfig().Validate())

	for _, change := range []func(*Config){
		func(c *Config) { c.QueueSize = 0 },
		func(c *Config) { c.MaxQueuedBytes = 0 },
		func(c *Config) { c.ShutdownTimeout = 0 },
		func(c *Config) { c.ShutdownTimeout = -time.Second },
	} {
		cfg := newTestConfig()
		change(cfg)
		assert.Error(t, cfg.Validate())
	}
}

func TestProcessorForwardsLogsAndMetrics(t *testing.T) {
	logsSink := &consumertest.LogsSink{}
	logs, set := createTestLogs(t, newTestConfig(), logsSink)
	assert.True(t, logs.Capabilities().MutatesData)

	metricsSink := &consumertest.MetricsSink{}
	metricsSet := newTestSettings(t)
	metricsSet.ID = component.NewIDWithName(componentType, "metrics-"+set.ID.Name())
	metrics, err := NewFactory().CreateMetrics(t.Context(), metricsSet, newTestConfig(), metricsSink)
	require.NoError(t, err)

	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))
	require.NoError(t, metrics.Start(t.Context(), componenttest.NewNopHost()))

	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(3)))
	require.NoError(t, logs.ConsumeLogs(t.Context(), plog.NewLogs()))
	require.NoError(t, metrics.ConsumeMetrics(t.Context(), newTestMetrics(4)))

	require.Eventually(t, func() bool {
		return logsSink.LogRecordCount() == 3 && metricsSink.DataPointCount() == 4
	}, 5*time.Second, 10*time.Millisecond)

	require.NoError(t, logs.Shutdown(t.Context()))
	require.NoError(t, metrics.Shutdown(t.Context()))

	stats := GetStats()
	assert.Equal(t, Stats{Accepted: 3}, stats[set.ID.String()])
	assert.Equal(t, Stats{Accepted: 4}, stats[metricsSet.ID.String()])
}

func TestProcessorDropsWhenTheQueueIsFull(t *testing.T) {
	cfg := newTestConfig()
	cfg.QueueSize = 1

	next := newBlockingLogs()
	logs, set := createTestLogs(t, cfg, next)
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))

	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(1)))
	<-next.received

	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(2)))
	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(5)))
	assert.Equal(t, Stats{Accepted: 3, Dropped: 5}, GetStats()[set.ID.String()])

	close(next.release)
	<-next.received
	require.NoError(t, logs.Shutdown(t.Context()))
	assert.Equal(t, Stats{Accepted: 3, Dropped: 5}, GetStats()[set.ID.String()])
}

func TestProcessorDropsOverTheByteBudget(t *testing.T) {
	cfg := newTestConfig()
	cfg.MaxQueuedBytes = int64(logsSizer.LogsSize(newTestLogs(2)))

	next := newBlockingLogs()
	logs, set := createTestLogs(t, cfg, next)
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))

	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(1)))
	<-next.received

	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(2)))
	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(1)))
	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(3)))
	assert.Equal(t, Stats{Accepted: 3, Dropped: 4}, GetStats()[set.ID.String()])

	close(next.release)
	require.NoError(t, logs.Shutdown(t.Context()))
	assert.Len(t, next.received, 1)
}

func TestProcessorSwallowsDownstreamErrors(t *testing.T) {
	next := newBlockingLogs()
	next.err = errors.New("downstream failure")
	close(next.release)

	logs, set := createTestLogs(t, newTestConfig(), next)
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))

	for range 3 {
		require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(2)))
	}

	require.NoError(t, logs.Shutdown(t.Context()))
	assert.Equal(t, Stats{Accepted: 6, Failed: 6}, GetStats()[set.ID.String()])
}

func TestProcessorDropsWhenNotRunning(t *testing.T) {
	sink := &consumertest.LogsSink{}
	logs, set := createTestLogs(t, newTestConfig(), sink)

	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(2)))
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))
	require.NoError(t, logs.Shutdown(t.Context()))
	require.NoError(t, logs.Shutdown(t.Context()))
	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(3)))
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))
	require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(4)))

	assert.Equal(t, Stats{Dropped: 9}, GetStats()[set.ID.String()])
	assert.Zero(t, sink.LogRecordCount())

	unstarted, _ := createTestLogs(t, newTestConfig(), sink)
	require.NoError(t, unstarted.Shutdown(t.Context()))
}

func TestProcessorShutdownDrainsTheQueue(t *testing.T) {
	sink := &consumertest.LogsSink{}
	var calls atomic.Int32
	next, err := consumer.NewLogs(func(ctx context.Context, ld plog.Logs) error {
		calls.Add(1)
		time.Sleep(10 * time.Millisecond)
		return sink.ConsumeLogs(ctx, ld)
	})
	require.NoError(t, err)

	logs, set := createTestLogs(t, newTestConfig(), next)
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))

	for range 20 {
		require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(1)))
	}

	require.NoError(t, logs.Shutdown(t.Context()))
	assert.Equal(t, 20, sink.LogRecordCount())
	assert.EqualValues(t, 20, calls.Load())
	assert.Equal(t, Stats{Accepted: 20}, GetStats()[set.ID.String()])
}

func TestProcessorShutdownIsBounded(t *testing.T) {
	cfg := newTestConfig()
	cfg.ShutdownTimeout = 200 * time.Millisecond

	next := newBlockingLogs()
	logs, set := createTestLogs(t, cfg, next)
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))

	for range 3 {
		require.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(1)))
	}
	<-next.received

	startedAt := time.Now()
	require.NoError(t, logs.Shutdown(t.Context()))
	assert.Less(t, time.Since(startedAt), cfg.ShutdownTimeout+abandonWaitTimeout)
	assert.Equal(t, Stats{Accepted: 3, Dropped: 2, Failed: 1}, GetStats()[set.ID.String()])

	stuck, err := consumer.NewLogs(func(context.Context, plog.Logs) error {
		time.Sleep(time.Hour)
		return nil
	})
	require.NoError(t, err)

	stuckLogs, _ := createTestLogs(t, cfg, stuck)
	stuckLogs.(*logsProcessor).id += "-stuck"
	require.NoError(t, stuckLogs.Start(t.Context(), componenttest.NewNopHost()))
	require.NoError(t, stuckLogs.ConsumeLogs(t.Context(), newTestLogs(1)))

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	startedAt = time.Now()
	require.NoError(t, stuckLogs.Shutdown(ctx))
	assert.Less(t, time.Since(startedAt), cfg.ShutdownTimeout+abandonWaitTimeout)
}

func TestProcessorConcurrentConsumeAndShutdown(t *testing.T) {
	sink := &consumertest.LogsSink{}
	cfg := newTestConfig()
	cfg.QueueSize = 4

	logs, set := createTestLogs(t, cfg, sink)
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				assert.NoError(t, logs.ConsumeLogs(t.Context(), newTestLogs(1)))
			}
		})
	}

	time.Sleep(5 * time.Millisecond)
	require.NoError(t, logs.Shutdown(t.Context()))
	wg.Wait()

	stats := GetStats()[set.ID.String()]
	assert.EqualValues(t, 1600, stats.Accepted+stats.Dropped)
	assert.EqualValues(t, sink.LogRecordCount(), stats.Accepted)
}
