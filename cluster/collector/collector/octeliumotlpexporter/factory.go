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
	"net"
	"strconv"
	"time"

	"go.uber.org/zap"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configcompression"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
)

var componentType = component.MustNewType("octelium_otlp")

type Opts struct {
	Remote Remote
}

func NewFactory(o *Opts) exporter.Factory {
	if o == nil {
		o = &Opts{}
	}

	f := &factory{
		remote: o.Remote,
	}

	return exporter.NewFactory(
		componentType,
		createDefaultConfig,
		exporter.WithLogs(f.createLogs, component.StabilityLevelStable),
		exporter.WithMetrics(f.createMetrics, component.StabilityLevelStable),
	)
}

type factory struct {
	remote Remote
}

func createDefaultConfig() component.Config {
	return &Config{
		TimeoutConfig:         exporterhelper.NewDefaultTimeoutConfig(),
		RetryConfig:           configretry.NewDefaultBackOffConfig(),
		QueueConfig:           configoptional.Some(exporterhelper.NewDefaultQueueConfig()),
		Compression:           string(configcompression.TypeGzip),
		MaxCallRecvMsgSizeMiB: 16,
		MaxCallSendMsgSizeMiB: 16,
	}
}

func endpointAttributes(cfg *Config) []attribute.KeyValue {
	endpoint := cfg.sanitizedEndpoint()

	host, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		return []attribute.KeyValue{semconv.ServerAddress(endpoint)}
	}

	out := []attribute.KeyValue{
		semconv.ServerAddress(host),
	}

	if portNumber, err := strconv.Atoi(port); err == nil {
		out = append(out, semconv.ServerPort(portNumber))
	}

	return out
}

func (f *factory) createLogs(
	ctx context.Context,
	set exporter.Settings,
	cfg component.Config,
) (exporter.Logs, error) {
	oCfg := cfg.(*Config)
	oce := newExporter(oCfg, set)
	oce.remote = f.remote

	ret, err := exporterhelper.NewLogs(
		ctx,
		set,
		cfg,
		oce.pushLogs,
		exporterhelper.WithCapabilities(consumer.Capabilities{MutatesData: false}),
		exporterhelper.WithTimeout(oCfg.TimeoutConfig),
		exporterhelper.WithRetry(oCfg.RetryConfig),
		exporterhelper.WithQueue(oCfg.QueueConfig),
		exporterhelper.WithStart(oce.start),
		exporterhelper.WithShutdown(oce.shutdown),
		exporterhelper.WithAttrs(endpointAttributes(oCfg)...),
	)
	if err != nil {
		return nil, err
	}

	if oCfg.ShutdownTimeout <= 0 {
		return ret, nil
	}

	return &boundedLogs{
		Logs:    ret,
		timeout: oCfg.ShutdownTimeout,
		logger:  set.Logger,
	}, nil
}

func (f *factory) createMetrics(
	ctx context.Context,
	set exporter.Settings,
	cfg component.Config,
) (exporter.Metrics, error) {
	oCfg := cfg.(*Config)
	oce := newExporter(oCfg, set)
	oce.remote = f.remote

	ret, err := exporterhelper.NewMetrics(
		ctx,
		set,
		cfg,
		oce.pushMetrics,
		exporterhelper.WithCapabilities(consumer.Capabilities{MutatesData: false}),
		exporterhelper.WithTimeout(oCfg.TimeoutConfig),
		exporterhelper.WithRetry(oCfg.RetryConfig),
		exporterhelper.WithQueue(oCfg.QueueConfig),
		exporterhelper.WithStart(oce.start),
		exporterhelper.WithShutdown(oce.shutdown),
		exporterhelper.WithAttrs(endpointAttributes(oCfg)...),
	)
	if err != nil {
		return nil, err
	}

	if oCfg.ShutdownTimeout <= 0 {
		return ret, nil
	}

	return &boundedMetrics{
		Metrics: ret,
		timeout: oCfg.ShutdownTimeout,
		logger:  set.Logger,
	}, nil
}

type boundedLogs struct {
	exporter.Logs
	timeout time.Duration
	logger  *zap.Logger
}

func (e *boundedLogs) Shutdown(ctx context.Context) error {
	return shutdownWithTimeout(ctx, e.Logs, e.timeout, e.logger)
}

type boundedMetrics struct {
	exporter.Metrics
	timeout time.Duration
	logger  *zap.Logger
}

func (e *boundedMetrics) Shutdown(ctx context.Context) error {
	return shutdownWithTimeout(ctx, e.Metrics, e.timeout, e.logger)
}

func shutdownWithTimeout(
	ctx context.Context,
	c component.Component,
	timeout time.Duration,
	logger *zap.Logger,
) error {
	errCh := make(chan error, 1)
	go func() {
		errCh <- c.Shutdown(ctx)
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case err := <-errCh:
		return err
	case <-timer.C:
	case <-ctx.Done():
	}

	logger.Warn("The exporter did not shut down in time. Letting it finish in the background",
		zap.Duration("timeout", timeout))

	return nil
}