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
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/exporter/otlphttpexporter"
	"go.opentelemetry.io/collector/exporter/xexporter"
	"go.opentelemetry.io/collector/otelcol"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

var testGuardedType = component.MustNewType("test_guarded")

type testGuardedLogs struct {
	*consumertest.LogsSink
	start    func(context.Context) error
	shutdown func(context.Context) error
	stopped  atomic.Int32
}

func (c *testGuardedLogs) Start(ctx context.Context, _ component.Host) error {
	if c.start == nil {
		return nil
	}

	return c.start(ctx)
}

func (c *testGuardedLogs) Shutdown(ctx context.Context) error {
	c.stopped.Add(1)
	if c.shutdown == nil {
		return nil
	}

	return c.shutdown(ctx)
}

func newTestGuardedLogs(t *testing.T, create func() *testGuardedLogs) exporter.Logs {
	t.Helper()

	f := newGuardedExporterFactory(xexporter.NewFactory(testGuardedType,
		func() component.Config { return &struct{}{} },
		xexporter.WithLogs(func(context.Context, exporter.Settings, component.Config) (exporter.Logs, error) {
			return create(), nil
		}, component.StabilityLevelBeta)))

	ret, err := f.CreateLogs(t.Context(), exportertest.NewNopSettings(testGuardedType), f.CreateDefaultConfig())
	require.NoError(t, err)
	return ret
}

func newTestGuardedLogRecords(count int) plog.Logs {
	ret := plog.NewLogs()
	logs := ret.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	for range count {
		logs.AppendEmpty().Body().SetStr("log")
	}
	return ret
}

func TestGuardedExporterFactoryKeepsTypeAliasAndSignals(t *testing.T) {
	inner := otlphttpexporter.NewFactory()
	f := newGuardedExporterFactory(inner)

	assert.Equal(t, inner.Type(), f.Type())
	assert.Equal(t, inner.LogsStability(), f.LogsStability())
	assert.Equal(t, inner.MetricsStability(), f.MetricsStability())
	assert.Equal(t, component.StabilityLevelUndefined, f.TracesStability())

	alias, ok := f.(deprecatedTypeAliasHolder)
	require.True(t, ok)
	assert.Equal(t, inner.(deprecatedTypeAliasHolder).DeprecatedAlias(), alias.DeprecatedAlias())

	factories, err := otelcol.MakeFactoryMap(f)
	require.NoError(t, err)
	assert.Contains(t, factories, inner.Type())
	assert.Contains(t, factories, component.MustNewType("otlphttp"))

	_, err = f.CreateTraces(t.Context(), exportertest.NewNopSettings(f.Type()), f.CreateDefaultConfig())
	assert.Error(t, err)

	metrics, err := f.CreateMetrics(t.Context(), exportertest.NewNopSettings(f.Type()), f.CreateDefaultConfig())
	require.NoError(t, err)
	assert.True(t, metrics.Capabilities().MutatesData)
	assert.ErrorIs(t, metrics.ConsumeMetrics(t.Context(), pmetric.NewMetrics()), errGuardedExporterNotReady)
	require.NoError(t, metrics.Shutdown(t.Context()))
}

func TestGuardedExporterStartsAsynchronouslyAndRetries(t *testing.T) {
	var attempts atomic.Int32
	var created []*testGuardedLogs
	release := make(chan struct{})

	logs := newTestGuardedLogs(t, func() *testGuardedLogs {
		ret := &testGuardedLogs{
			LogsSink: &consumertest.LogsSink{},
			start: func(ctx context.Context) error {
				if attempts.Add(1) == 1 {
					<-release
					return errors.New("unreachable")
				}
				return nil
			},
		}
		created = append(created, ret)
		return ret
	})

	startedAt := time.Now()
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))
	assert.Less(t, time.Since(startedAt), time.Second)
	assert.ErrorIs(t, logs.ConsumeLogs(t.Context(), newTestGuardedLogRecords(1)), errGuardedExporterNotReady)

	close(release)
	require.Eventually(t, func() bool {
		return logs.ConsumeLogs(t.Context(), newTestGuardedLogRecords(2)) == nil
	}, guardedExporterMinBackoff+10*time.Second, 50*time.Millisecond)

	require.EqualValues(t, 2, attempts.Load())
	require.Len(t, created, 2)
	assert.EqualValues(t, 1, created[0].stopped.Load())
	assert.Equal(t, 2, created[1].LogRecordCount())

	require.NoError(t, logs.Shutdown(t.Context()))
	require.NoError(t, logs.Shutdown(t.Context()))
	assert.EqualValues(t, 1, created[1].stopped.Load())
	assert.ErrorIs(t, logs.ConsumeLogs(t.Context(), newTestGuardedLogRecords(1)), errGuardedExporterNotReady)
}

func TestGuardedExporterShutdownDoesNotWaitForStart(t *testing.T) {
	release := make(chan struct{})
	inner := &testGuardedLogs{
		LogsSink: &consumertest.LogsSink{},
		start: func(context.Context) error {
			<-release
			return nil
		},
	}

	logs := newTestGuardedLogs(t, func() *testGuardedLogs {
		return inner
	})
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))

	startedAt := time.Now()
	require.NoError(t, logs.Shutdown(t.Context()))
	assert.Less(t, time.Since(startedAt), time.Second)

	close(release)
	require.Eventually(t, func() bool {
		return inner.stopped.Load() == 1
	}, 5*time.Second, 10*time.Millisecond)
	assert.ErrorIs(t, logs.ConsumeLogs(t.Context(), newTestGuardedLogRecords(1)), errGuardedExporterNotReady)
}

func TestGuardedExporterWithoutStart(t *testing.T) {
	var created atomic.Int32
	logs := newTestGuardedLogs(t, func() *testGuardedLogs {
		created.Add(1)
		return &testGuardedLogs{LogsSink: &consumertest.LogsSink{}}
	})

	require.NoError(t, logs.Shutdown(t.Context()))
	require.NoError(t, logs.Start(t.Context(), componenttest.NewNopHost()))
	assert.Zero(t, created.Load())
}
