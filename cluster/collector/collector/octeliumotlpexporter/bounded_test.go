// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package octeliumotlpexporter

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.uber.org/zap"
)

type exporterTestComponent struct {
	shutdown func(context.Context) error
}

func (c *exporterTestComponent) Start(context.Context, component.Host) error {
	return nil
}

func (c *exporterTestComponent) Shutdown(ctx context.Context) error {
	return c.shutdown(ctx)
}

func TestExporterKeepaliveAndShutdownTimeoutValidation(t *testing.T) {
	for _, mutate := range []func(*Config){
		func(c *Config) { c.ShutdownTimeout = -time.Second },
		func(c *Config) { c.Keepalive = &KeepaliveConfig{Timeout: time.Second} },
		func(c *Config) { c.Keepalive = &KeepaliveConfig{Time: time.Second} },
		func(c *Config) { c.Keepalive = &KeepaliveConfig{Time: -time.Second, Timeout: time.Second} },
	} {
		cfg := createDefaultConfig().(*Config)
		cfg.Endpoint = "localhost:4317"
		mutate(cfg)
		assert.Error(t, cfg.Validate())
	}

	cfg := createDefaultConfig().(*Config)
	cfg.Endpoint = "localhost:4317"
	assert.Nil(t, cfg.Keepalive)
	assert.Zero(t, cfg.ShutdownTimeout)
	require.NoError(t, cfg.Validate())

	cfg.Keepalive = &KeepaliveConfig{Time: 30 * time.Second, Timeout: 10 * time.Second}
	cfg.ShutdownTimeout = time.Second
	require.NoError(t, cfg.Validate())
}

func TestExporterWithKeepaliveAndShutdownTimeoutDelivers(t *testing.T) {
	endpoint, logs, metrics := newExporterTestServer(t)
	factory := NewFactory(nil)

	cfg := factory.CreateDefaultConfig().(*Config)
	cfg.Endpoint, cfg.WaitForReady = endpoint, true
	cfg.RetryConfig.Enabled = false
	cfg.Keepalive = &KeepaliveConfig{Time: 10 * time.Second, Timeout: 5 * time.Second}
	cfg.ShutdownTimeout = 5 * time.Second

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	lr, err := factory.CreateLogs(ctx, exportertest.NewNopSettings(componentType), cfg)
	require.NoError(t, err)
	assert.IsType(t, &boundedLogs{}, lr)
	mr, err := factory.CreateMetrics(ctx, exportertest.NewNopSettings(componentType), cfg)
	require.NoError(t, err)
	assert.IsType(t, &boundedMetrics{}, mr)

	require.NoError(t, lr.Start(ctx, nil))
	require.NoError(t, mr.Start(ctx, nil))
	require.NoError(t, lr.ConsumeLogs(ctx, exporterTestLogs()))
	require.NoError(t, mr.ConsumeMetrics(ctx, exporterTestMetrics()))
	require.Eventually(t, func() bool {
		return logs.count.Load() == 1 && metrics.count.Load() == 1
	}, 5*time.Second, 10*time.Millisecond)

	require.NoError(t, lr.Shutdown(ctx))
	require.NoError(t, mr.Shutdown(ctx))

	cfg.ShutdownTimeout = 0
	lr, err = factory.CreateLogs(ctx, exportertest.NewNopSettings(componentType), cfg)
	require.NoError(t, err)
	_, ok := lr.(*boundedLogs)
	assert.False(t, ok)
}

func TestShutdownWithTimeout(t *testing.T) {
	failure := errors.New("shutdown failure")
	assert.ErrorIs(t, shutdownWithTimeout(t.Context(), &exporterTestComponent{
		shutdown: func(context.Context) error { return failure },
	}, time.Second, zap.NewNop()), failure)

	release := make(chan struct{})
	defer close(release)
	stuck := &exporterTestComponent{
		shutdown: func(context.Context) error {
			<-release
			return nil
		},
	}

	startedAt := time.Now()
	assert.NoError(t, shutdownWithTimeout(t.Context(), stuck, 100*time.Millisecond, zap.NewNop()))
	assert.Less(t, time.Since(startedAt), time.Second)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	startedAt = time.Now()
	assert.NoError(t, shutdownWithTimeout(ctx, stuck, time.Hour, zap.NewNop()))
	assert.Less(t, time.Since(startedAt), time.Second)
}
