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
	"sync/atomic"
	"time"

	"github.com/octelium/octelium-ee/cluster/collector/collector/octeliumdecoupleprocessor"
	"github.com/octelium/octelium-ee/cluster/collector/collector/octeliumfilterprocessor"
	"github.com/octelium/octelium-ee/cluster/collector/collector/octeliumotlpexporter"
	"github.com/octelium/octelium-ee/cluster/collector/collector/octeliumotlpreceiver"
	"github.com/octelium/octelium-ee/cluster/common/collectorutils"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/watchers"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/commoninit"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/awss3exporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/azuredataexplorerexporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/azuremonitorexporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/clickhouseexporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/datadogexporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/elasticsearchexporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/influxdbexporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/kafkaexporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/logzioexporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/prometheusremotewriteexporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/splunkhecexporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/exporter/sumologicexporter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/basicauthextension"
	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/bearertokenauthextension"
	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/storage/filestorage"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/attributesprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/intervalprocessor"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/provider/yamlprovider"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/otlpexporter"
	"go.opentelemetry.io/collector/exporter/otlphttpexporter"
	"go.opentelemetry.io/collector/otelcol"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/batchprocessor"
	"go.opentelemetry.io/collector/processor/memorylimiterprocessor"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/service/telemetry/otelconftelemetry"
	"go.uber.org/zap"
	"google.golang.org/grpc/health"
)

const (
	collectorRestartMinBackoff   = time.Second
	collectorRestartMaxBackoff   = 30 * time.Second
	collectorStableRunDuration   = time.Minute
	collectorPromoteMinDelay     = time.Minute
	collectorPromoteMaxDelay     = 30 * time.Minute
	collectorStateCheckInterval  = 2 * time.Second
	collectorReconcileInterval   = 30 * time.Second
	collectorLivenessTimeout     = 3 * time.Minute
	collectorReadinessTimeout    = 15 * time.Second
	collectorLevelCheckTimeout   = 15 * time.Second
	collectorStopTimeout         = 25 * time.Second
	collectorReadinessService    = "readiness"
	collectorStorageDirEnv       = "OCTELIUM_COLLECTOR_STORAGE_DIR"
	collectorMemoryLimitPercents = 85
)

type Server struct {
	octeliumC    octeliumc.ClientInterface
	collector    *otelcol.Collector
	p            *provider
	ccController *ccController
	receiverPort int

	internalLogstoreEndpoint    string
	internalMetricstoreEndpoint string

	remote         *remoteController
	remoteEndpoint string
	collectorDone  chan struct{}

	storageDir       string
	memoryLimitBytes int64

	mu            sync.Mutex
	startedAt     time.Time
	lastRunningAt atomic.Int64
	lastReconcile time.Time
	health        *health.Server

	promoteMu    sync.Mutex
	promoteTimer *time.Timer
	promoteDelay time.Duration
}

func NewServer(ctx context.Context, octeliumC octeliumc.ClientInterface) (*Server, error) {

	ret := &Server{
		octeliumC:    octeliumC,
		receiverPort: 8080,
	}

	return ret, nil
}

func getFactories(o *octeliumotlpexporter.Opts) (otelcol.Factories, error) {
	var err error

	factories := otelcol.Factories{}

	factories.Receivers, err = otelcol.MakeFactoryMap[receiver.Factory](
		octeliumotlpreceiver.NewFactory(),
	)
	if err != nil {
		return factories, err
	}

	factories.Processors, err = otelcol.MakeFactoryMap[processor.Factory](
		memorylimiterprocessor.NewFactory(),
		batchprocessor.NewFactory(),
		attributesprocessor.NewFactory(),
		intervalprocessor.NewFactory(),
		octeliumdecoupleprocessor.NewFactory(),
		octeliumfilterprocessor.NewFactory(),
	)
	if err != nil {
		return factories, err
	}

	factories.Extensions, err = otelcol.MakeFactoryMap(
		basicauthextension.NewFactory(),
		bearertokenauthextension.NewFactory(),
		filestorage.NewFactory(),
	)
	if err != nil {
		return factories, err
	}

	userExporters := []exporter.Factory{
		otlpexporter.NewFactory(),
		otlphttpexporter.NewFactory(),

		elasticsearchexporter.NewFactory(),
		datadogexporter.NewFactory(),
		prometheusremotewriteexporter.NewFactory(),
		clickhouseexporter.NewFactory(),
		splunkhecexporter.NewFactory(),
		influxdbexporter.NewFactory(),
		kafkaexporter.NewFactory(),
		sumologicexporter.NewFactory(),
		azuremonitorexporter.NewFactory(),
		awss3exporter.NewFactory(),
		logzioexporter.NewFactory(),
		azuredataexplorerexporter.NewFactory(),
	}

	exporters := []exporter.Factory{
		newInternalExporterFactory(o),
	}
	for _, f := range userExporters {
		exporters = append(exporters, newGuardedExporterFactory(f))
	}

	factories.Exporters, err = otelcol.MakeFactoryMap[exporter.Factory](exporters...)
	if err != nil {
		return factories, err
	}

	factories.Telemetry = otelconftelemetry.NewFactory()

	return factories, nil
}

func (s *Server) doRun(ctx context.Context) error {
	factories, err := getFactories(s.getExporterOpts())
	if err != nil {
		return err
	}

	s.p = &provider{
		octeliumC:                   s.octeliumC,
		schemeName:                  "octelium-api",
		port:                        s.receiverPort,
		internalLogstoreEndpoint:    s.getInternalLogstoreEndpoint(),
		internalMetricstoreEndpoint: s.getInternalMetricstoreEndpoint(),
		remoteEndpoint:              s.remoteEndpoint,
		factories:                   &factories,
		storageDir:                  s.storageDir,
		memoryLimitBytes:            s.memoryLimitBytes,
	}
	s.p.observeMetrics()

	s.ccController = &ccController{
		p: s.p,
	}

	s.startedAt = time.Now()
	s.promoteDelay = collectorPromoteMinDelay

	zap.L().Debug("Starting a new collector")

	col, err := s.newCollector(factories)
	if err != nil {
		return err
	}
	s.setCollector(col)

	s.collectorDone = make(chan struct{})
	go s.runCollector(ctx, factories, col)
	go s.runStateLoop(ctx)

	return nil
}

func (s *Server) newCollector(factories otelcol.Factories) (*otelcol.Collector, error) {
	return otelcol.NewCollector(otelcol.CollectorSettings{
		Factories: func() (otelcol.Factories, error) {
			return factories, nil
		},
		ConfigProviderSettings:  s.getConfigProviderSettings(),
		DisableGracefulShutdown: true,
	})
}

func (s *Server) setCollector(col *otelcol.Collector) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.collector = col
}

func (s *Server) getCollector() *otelcol.Collector {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.collector
}

func (s *Server) runCollector(ctx context.Context, factories otelcol.Factories, col *otelcol.Collector) {
	defer close(s.collectorDone)
	defer s.stopPromotion()

	backoff := collectorRestartMinBackoff

	for {
		if col != nil {
			zap.L().Debug("Starting running the collector",
				zap.String("level", collectorLevelName(s.p.getActiveLevel())))

			startedAt := time.Now()
			err := col.Run(ctx)
			if ctx.Err() != nil {
				return
			}

			if time.Since(startedAt) > collectorStableRunDuration {
				backoff = collectorRestartMinBackoff
			}

			s.onCollectorExit(ctx, err)
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}

		backoff = min(backoff*2, collectorRestartMaxBackoff)

		s.p.closeAllWatchers()

		var err error
		col, err = s.newCollector(factories)
		if err != nil {
			zap.L().Warn("Could not create a new collector. Trying again...", zap.Error(err))
			continue
		}

		s.setCollector(col)
	}
}

func (s *Server) onCollectorExit(ctx context.Context, err error) {
	if err == nil {
		zap.L().Warn("The collector stopped unexpectedly. Restarting it...")
		return
	}

	if s.p.retrieveFailed.Load() {
		zap.L().Warn("Could not retrieve the collector config. Running the internal pipelines until it is available",
			zap.Error(err))
		s.p.activeLevel.Store(max(s.p.getActiveLevel(), collectorLevelInternal))
		s.p.retryUpdateLater()
		return
	}

	digest, level := s.p.getServed()
	s.p.setFailedDigest(level, digest)

	next := s.getFallbackLevel(ctx, level, digest)

	zap.L().Error("The collector failed with its current config. Falling back...",
		zap.String("level", collectorLevelName(level)),
		zap.String("fallbackLevel", collectorLevelName(next)),
		zap.Error(err))

	s.p.targetLevel.Store(next)
	s.p.activeLevel.Store(next)

	if next > collectorLevelFull {
		s.schedulePromotion(ctx)
	}
}

func (s *Server) getFallbackLevel(ctx context.Context, level int32, failedDigest string) int32 {
	if level >= collectorLevelInternalMemoryQueue {
		return collectorLevelInternalMemoryQueue
	}

	ctx, cancel := context.WithTimeout(ctx, collectorLevelCheckTimeout)
	defer cancel()

	next := level + 1
	for next < collectorLevelInternalMemoryQueue {
		digest, err := s.p.getLevelDigest(ctx, next)
		if err != nil || digest != failedDigest {
			break
		}
		next++
	}

	return next
}

func (s *Server) schedulePromotion(ctx context.Context) {
	s.promoteMu.Lock()
	defer s.promoteMu.Unlock()

	if s.promoteTimer != nil {
		s.promoteTimer.Stop()
	}

	delay := s.promoteDelay
	if delay <= 0 {
		delay = collectorPromoteMinDelay
	}
	s.promoteDelay = min(delay*2, collectorPromoteMaxDelay)

	zap.L().Info("Retrying the full collector config later", zap.Duration("delay", delay))

	s.promoteTimer = time.AfterFunc(delay, func() {
		if ctx.Err() != nil {
			return
		}

		zap.L().Info("Retrying the full collector config")
		s.p.targetLevel.Store(collectorLevelFull)
		s.p.sendUpdate()
	})
}

func (s *Server) stopPromotion() {
	s.promoteMu.Lock()
	defer s.promoteMu.Unlock()

	if s.promoteTimer != nil {
		s.promoteTimer.Stop()
		s.promoteTimer = nil
	}
}

func (s *Server) runStateLoop(ctx context.Context) {
	ticker := time.NewTicker(collectorStateCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			s.setHealth(false, false)
			return
		case <-ticker.C:
			s.checkState(time.Now())
		}
	}
}

func (s *Server) checkState(now time.Time) {
	running := false
	if col := s.getCollector(); col != nil && col.GetState() == otelcol.StateRunning {
		running = true
		s.lastRunningAt.Store(now.UnixNano())
	}

	live, ready := s.getHealth(now)
	s.setHealth(live, ready)

	if !running || s.p == nil {
		return
	}

	if s.p.targetLevel.Load() != s.p.getActiveLevel() && now.Sub(s.lastReconcile) > collectorReconcileInterval {
		s.lastReconcile = now
		s.p.sendUpdate()
	}

	if _, level := s.p.getServed(); level == collectorLevelFull {
		s.promoteMu.Lock()
		s.promoteDelay = collectorPromoteMinDelay
		s.promoteMu.Unlock()
	}
}

func (s *Server) getHealth(now time.Time) (bool, bool) {
	lastRunningAt := s.lastRunningAt.Load()

	notRunningSince := s.startedAt
	if lastRunningAt > 0 {
		notRunningSince = time.Unix(0, lastRunningAt)
	}

	live := now.Sub(notRunningSince) < collectorLivenessTimeout
	ready := lastRunningAt > 0 && now.Sub(time.Unix(0, lastRunningAt)) < collectorReadinessTimeout

	return live, ready
}

func (s *Server) setHealth(live, ready bool) {
	if s.health == nil {
		return
	}

	s.health.SetServingStatus("", toServingStatus(live))
	s.health.SetServingStatus(collectorReadinessService, toServingStatus(ready))
}

func (s *Server) waitCollector(timeout time.Duration) {
	if s.collectorDone == nil {
		return
	}

	select {
	case <-s.collectorDone:
	case <-time.After(timeout):
		zap.L().Warn("The collector did not stop in time")
	}
}

func (s *Server) Run(ctx context.Context) error {
	return s.doRun(ctx)
}

func (s *Server) getExporterOpts() *octeliumotlpexporter.Opts {
	if s.remote == nil {
		return nil
	}

	return &octeliumotlpexporter.Opts{
		Remote: s.remote,
	}
}

func (s *Server) setRemote(ctx context.Context) error {
	cc, err := s.octeliumC.CoreV1Utils().GetClusterConfig(ctx)
	if err != nil {
		return err
	}

	s.remote = newRemoteController(s.octeliumC)
	s.remoteEndpoint = collectorutils.GetServiceEndpoint(cc.Status.Domain)
	s.remote.Run(ctx)

	zap.L().Debug("Exporting the internal logs and metrics to the default Region",
		zap.String("endpoint", s.remoteEndpoint))

	return nil
}

func (s *Server) waitRemote() {
	if s.remote == nil {
		return
	}

	s.waitCollector(remoteShutdownTimeout)

	s.remote.Close()
}

type ccController struct {
	p *provider
}

func (c *ccController) OnUpdate(ctx context.Context, new, old *enterprisev1.ClusterConfig) error {

	if !pbutils.IsEqual(new.Spec.Collector, old.Spec.Collector) {
		zap.L().Debug("Collector spec changed. Instructing a config change...")
		c.p.sendUpdate()
	} else {
		zap.L().Debug("Cluster config changed but not Collector spec. Nothing to be done...")
	}

	return nil
}

func (s *Server) getConfigProviderSettings() otelcol.ConfigProviderSettings {
	return otelcol.ConfigProviderSettings{
		ResolverSettings: confmap.ResolverSettings{
			URIs: []string{"octelium-api:default"},
			ProviderFactories: []confmap.ProviderFactory{
				yamlprovider.NewFactory(),
				s.p.newFactory(),
			},
			DefaultScheme: "octelium-api",
			ProviderSettings: confmap.ProviderSettings{
				Logger: zap.L(),
			},
		},
	}
}

func Run(ctx context.Context) error {

	if err := commoninit.Run(ctx, &commoninit.Opts{MetricsOnly: true}); err != nil {
		return err
	}

	octeliumC, err := octeliumc.NewClient(ctx, nil)
	if err != nil {
		return err
	}

	srv, err := NewServer(ctx, octeliumC)
	if err != nil {
		return err
	}

	srv.memoryLimitBytes = detectMemoryLimitBytes()
	setGoMemoryLimit(srv.memoryLimitBytes)
	srv.storageDir = getStorageDir()

	srv.health, err = runHealthServer(ctx, vutils.HealthCheckPortMain)
	if err != nil {
		zap.L().Warn("Could not run the health check server", zap.Error(err))
	}

	if !vutils.IsDefaultRegion() {
		if err := srv.setRemote(ctx); err != nil {
			return err
		}
	}

	if err := srv.Run(ctx); err != nil {
		return err
	}

	watcher := watchers.NewEnterpriseV1(srv.octeliumC)
	if err := watcher.ClusterConfig(ctx, nil, srv.ccController.OnUpdate); err != nil {
		return err
	}

	if err := watcher.CollectorExporter(ctx, nil,
		func(ctx context.Context, item *enterprisev1.CollectorExporter) error {
			srv.p.sendUpdate()
			return nil
		}, func(ctx context.Context, new, old *enterprisev1.CollectorExporter) error {
			srv.p.sendUpdate()
			return nil
		}, func(ctx context.Context, item *enterprisev1.CollectorExporter) error {
			srv.p.sendUpdate()
			return nil
		}); err != nil {
		return err
	}

	if err := watcher.Secret(ctx, nil,
		func(ctx context.Context, item *enterprisev1.Secret) error {
			if item.Metadata.IsSystem {
				return nil
			}
			srv.p.sendUpdate()
			return nil
		}, func(ctx context.Context, new, old *enterprisev1.Secret) error {
			if new.Metadata.IsSystem {
				return nil
			}
			srv.p.sendUpdate()
			return nil
		}, func(ctx context.Context, item *enterprisev1.Secret) error {
			if item.Metadata.IsSystem {
				return nil
			}
			srv.p.sendUpdate()
			return nil
		}); err != nil {
		return err
	}

	zap.L().Debug("Collector is now running...")

	<-ctx.Done()

	srv.waitCollector(collectorStopTimeout)
	srv.waitRemote()

	return nil
}

const (
	defaultInternalLogstoreEndpoint    = "octeliumee-logstore.octelium.svc:8080"
	defaultInternalMetricstoreEndpoint = "octeliumee-metricstore.octelium.svc:8080"
)

func (s *Server) getInternalLogstoreEndpoint() string {
	if s.internalLogstoreEndpoint != "" {
		return s.internalLogstoreEndpoint
	}
	return defaultInternalLogstoreEndpoint
}

func (s *Server) getInternalMetricstoreEndpoint() string {
	if s.internalMetricstoreEndpoint != "" {
		return s.internalMetricstoreEndpoint
	}
	return defaultInternalMetricstoreEndpoint
}
