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
	"sync"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/pkg/errors"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/xexporter"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
)

const (
	guardedExporterStartTimeout    = 30 * time.Second
	guardedExporterShutdownTimeout = 10 * time.Second
	guardedExporterMinBackoff      = 5 * time.Second
	guardedExporterMaxBackoff      = 5 * time.Minute
)

var errGuardedExporterNotReady = errors.New("The exporter is not ready")

type deprecatedTypeAliasHolder interface {
	DeprecatedAlias() component.Type
}

func newGuardedExporterFactory(f exporter.Factory) exporter.Factory {
	var opts []xexporter.FactoryOption

	if aliasHolder, ok := f.(deprecatedTypeAliasHolder); ok && aliasHolder.DeprecatedAlias().String() != "" {
		opts = append(opts, xexporter.WithDeprecatedTypeAlias(aliasHolder.DeprecatedAlias()))
	}

	if f.LogsStability() != component.StabilityLevelUndefined {
		opts = append(opts, xexporter.WithLogs(func(
			ctx context.Context, set exporter.Settings, cfg component.Config) (exporter.Logs, error) {
			return &guardedLogs{
				guardedExporter: newGuardedExporter(set, func(ctx context.Context) (component.Component, error) {
					return f.CreateLogs(ctx, withExporterMetrics(set, false), cfg)
				}),
			}, nil
		}, f.LogsStability()))
	}

	if f.MetricsStability() != component.StabilityLevelUndefined {
		opts = append(opts, xexporter.WithMetrics(func(
			ctx context.Context, set exporter.Settings, cfg component.Config) (exporter.Metrics, error) {
			return &guardedMetrics{
				guardedExporter: newGuardedExporter(set, func(ctx context.Context) (component.Component, error) {
					return f.CreateMetrics(ctx, withExporterMetrics(set, false), cfg)
				}),
			}, nil
		}, f.MetricsStability()))
	}

	return xexporter.NewFactory(f.Type(), f.CreateDefaultConfig, opts...)
}

type guardedExporter struct {
	id     component.ID
	logger *zap.Logger
	create func(context.Context) (component.Component, error)

	mu      sync.RWMutex
	current component.Component
	started bool
	stopped bool

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
}

func newGuardedExporter(
	set exporter.Settings,
	create func(context.Context) (component.Component, error),
) *guardedExporter {
	ctx, cancel := context.WithCancel(context.Background())

	return &guardedExporter{
		id:     set.ID,
		logger: set.Logger,
		create: create,
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
	}
}

func (g *guardedExporter) Start(_ context.Context, host component.Host) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.started || g.stopped {
		return nil
	}

	g.started = true
	go g.run(host)

	return nil
}

func (g *guardedExporter) run(host component.Host) {
	defer close(g.done)

	backoff := guardedExporterMinBackoff

	for attempt := 1; ; attempt++ {
		resultCh := make(chan error, 1)

		go func() {
			resultCh <- g.startOnce(host)
		}()

		select {
		case err := <-resultCh:
			if err == nil {
				if attempt > 1 {
					g.logger.Info("The exporter started", zap.String("id", g.id.String()))
				}
				return
			}

			g.logger.Warn("Could not start the exporter. Trying again later",
				zap.String("id", g.id.String()),
				zap.Int("attempt", attempt),
				zap.Duration("retryIn", backoff),
				zap.Error(err))
		case <-g.ctx.Done():
			return
		}

		select {
		case <-time.After(backoff):
		case <-g.ctx.Done():
			return
		}

		backoff = min(backoff*2, guardedExporterMaxBackoff)
	}
}

func (g *guardedExporter) startOnce(host component.Host) error {
	ctx, cancel := context.WithTimeout(g.ctx, guardedExporterStartTimeout)
	defer cancel()

	c, err := g.create(ctx)
	if err != nil {
		return err
	}

	if err := c.Start(ctx, host); err != nil {
		g.shutdownComponent(c)
		return err
	}

	g.mu.Lock()
	if g.stopped {
		g.mu.Unlock()
		g.shutdownComponent(c)
		return nil
	}
	g.current = c
	g.mu.Unlock()

	return nil
}

func (g *guardedExporter) shutdownComponent(c component.Component) {
	ctx, cancel := context.WithTimeout(context.Background(), guardedExporterShutdownTimeout)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- c.Shutdown(ctx)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			g.logger.Warn("Could not shut down the exporter", zap.String("id", g.id.String()), zap.Error(err))
		}
	case <-ctx.Done():
		g.logger.Warn("The exporter did not shut down in time. Letting it finish in the background",
			zap.String("id", g.id.String()))
	}
}

func (g *guardedExporter) Shutdown(context.Context) error {
	g.mu.Lock()
	if g.stopped {
		g.mu.Unlock()
		return nil
	}

	g.stopped = true
	started := g.started
	current := g.current
	g.current = nil
	g.mu.Unlock()

	g.cancel()

	if started {
		<-g.done
	}

	if current != nil {
		g.shutdownComponent(current)
	}

	return nil
}

func (g *guardedExporter) getCurrent() component.Component {
	g.mu.RLock()
	defer g.mu.RUnlock()

	return g.current
}

func (g *guardedExporter) addNotReady(ctx context.Context, signal string, count int) {
	if count < 1 {
		return
	}

	metricsee.AddTelemetryPipelineRecords(ctx, count, signal, getTelemetryDestination(g.id),
		metrics.OutcomeFailure, metricsee.TelemetryPipelineReasonNotReady)
}

func (g *guardedExporter) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{
		MutatesData: true,
	}
}

type guardedLogs struct {
	*guardedExporter
}

func (g *guardedLogs) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	c, ok := g.getCurrent().(exporter.Logs)
	if !ok {
		g.addNotReady(ctx, metricsee.TelemetrySignalLogs, ld.LogRecordCount())
		return errGuardedExporterNotReady
	}

	return c.ConsumeLogs(ctx, ld)
}

type guardedMetrics struct {
	*guardedExporter
}

func (g *guardedMetrics) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	c, ok := g.getCurrent().(exporter.Metrics)
	if !ok {
		g.addNotReady(ctx, metricsee.TelemetrySignalMetrics, md.DataPointCount())
		return errGuardedExporterNotReady
	}

	return c.ConsumeMetrics(ctx, md)
}
