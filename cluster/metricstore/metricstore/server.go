// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metricstore

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/collectorutils"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetricsv1"
	"github.com/octelium/octelium/cluster/common/commoninit"
	"github.com/octelium/octelium/cluster/common/healthcheck"
	"github.com/octelium/octelium/cluster/common/spiffec"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	_ "google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/keepalive"
)

const (
	tstAddr       = "localhost:32123"
	tstIngestAddr = "localhost:32124"
)

type Server struct {
	octeliumC octeliumc.ClientInterface

	clusterDomain string
	db            *sql.DB
	dbMu          sync.RWMutex
	dbConfig      *metricStoreDBConfig
	dbRecoverCh   chan struct{}

	grpcSrv        *grpc.Server
	listener       net.Listener
	ingestSrv      *grpc.Server
	ingestListener net.Listener
	metricSrv      *srvMetric

	statfsFn     func(path string) (uint64, uint64, error)
	storageUsage atomic.Pointer[ovutils.StorageUsage]
	retentionMu  sync.Mutex

	metadataMu    sync.Mutex
	metadataCache *metadataCache

	workerCtx    context.Context
	workerCancel context.CancelFunc
	workerWG     sync.WaitGroup

	shutdownOnce sync.Once
	shutdownDone chan struct{}
}

func newServer(ctx context.Context, octeliumC octeliumc.ClientInterface) (*Server, error) {
	cc, err := octeliumC.CoreV1Utils().GetClusterConfig(ctx)
	if err != nil {
		return nil, err
	}

	dbConfig, err := getMetricStoreDBConfig()
	if err != nil {
		return nil, err
	}

	db, err := openMetricStoreDB(dbConfig)
	if err != nil {
		if dbConfig.cleanupFn != nil {
			dbConfig.cleanupFn()
		}
		return nil, err
	}

	workerCtx, workerCancel := context.WithCancel(context.Background())

	ret := &Server{
		octeliumC:     octeliumC,
		clusterDomain: cc.Status.Domain,
		db:            db,
		dbConfig:      dbConfig,
		dbRecoverCh:   make(chan struct{}, 1),
		metadataCache: newMetadataCache(),
		workerCtx:     workerCtx,
		workerCancel:  workerCancel,
		shutdownDone:  make(chan struct{}),
	}

	return ret, nil
}

func openMetricStoreDB(dbConfig *metricStoreDBConfig) (*sql.DB, error) {
	db, err := sql.Open("duckdb", dbConfig.dsn)
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(0)

	return db, nil
}

func (s *Server) database() *sql.DB {
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()

	return s.db
}

func (s *Server) setDatabase(db *sql.DB) {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()

	s.db = db
}

func (s *Server) Run(ctx context.Context) error {
	if err := s.initDB(ctx); err != nil {
		s.closeStorage()
		return err
	}

	if err := s.applyRetention(ctx); err != nil {
		s.closeStorage()
		return err
	}

	if err := s.applyStoragePressureRetention(ctx); err != nil {
		zap.L().Warn("Could not apply metricstore storage pressure retention", zap.Error(err))
	}

	s.observeMetrics()

	if err := s.initGRPC(ctx); err != nil {
		s.workerCancel()
		if s.metricSrv != nil {
			s.metricSrv.stopAccepting()
			s.metricSrv.closeQueue()
		}
		s.workerWG.Wait()
		s.closeStorage()
		return err
	}

	s.workerWG.Add(1)
	go func() {
		defer s.workerWG.Done()
		s.runRetentionLoop(s.workerCtx)
	}()

	s.workerWG.Add(1)
	go func() {
		defer s.workerWG.Done()
		s.runStoragePressureLoop(s.workerCtx)
	}()

	s.workerWG.Add(1)
	go func() {
		defer s.workerWG.Done()
		s.runDiagnosticsLoop(s.workerCtx)
	}()

	s.workerWG.Add(1)
	go func() {
		defer s.workerWG.Done()
		s.runDatabaseRecoveryLoop(s.workerCtx)
	}()

	go func() {
		<-ctx.Done()
		s.shutdown()
	}()

	return nil
}

func (s *Server) initGRPC(ctx context.Context) error {
	cred, err := spiffec.GetGRPCServerCred(ctx, nil)
	if err != nil {
		return err
	}

	s.grpcSrv = grpc.NewServer(
		cred,
		grpc.ReadBufferSize(64*1024),
		grpc.WriteBufferSize(64*1024),
		grpc.MaxRecvMsgSize(8<<20),
		grpc.MaxSendMsgSize(32<<20),
		grpc.MaxConcurrentStreams(128),
		grpc.KeepaliveParams(getKeepaliveServerParameters()),
		grpc.KeepaliveEnforcementPolicy(getKeepaliveEnforcementPolicy()),
	)

	s.metricSrv = s.newSrvMetric()
	s.workerWG.Add(1)
	go func() {
		defer s.workerWG.Done()
		s.metricSrv.startProcessLoop(s.workerCtx)
	}()

	pmetricotlp.RegisterGRPCServer(s.grpcSrv, s.metricSrv)
	vmetricsv1.RegisterMetricsServiceServer(s.grpcSrv, s.metricSrv)

	addr := func() string {
		if ovutils.IsMockMode() {
			return "localhost:40004"
		}
		if ldflags.IsTest() {
			return tstAddr
		}
		return ":8080"
	}()

	s.listener, err = net.Listen("tcp", addr)
	if err != nil {
		return err
	}

	s.ingestListener, err = s.listenIngest()
	if err != nil {
		_ = s.listener.Close()
		return err
	}

	if s.ingestListener != nil {
		s.ingestSrv = grpc.NewServer(
			grpc.Creds(insecure.NewCredentials()),
			grpc.ReadBufferSize(64*1024),
			grpc.WriteBufferSize(64*1024),
			grpc.MaxRecvMsgSize(8<<20),
			grpc.MaxConcurrentStreams(128),
			grpc.KeepaliveParams(getKeepaliveServerParameters()),
			grpc.KeepaliveEnforcementPolicy(getKeepaliveEnforcementPolicy()),
		)
		pmetricotlp.RegisterGRPCServer(s.ingestSrv, s.metricSrv)
	}

	zap.L().Debug("Starting MetricStore gRPC server",
		zap.String("addr", addr),
		zap.Bool("mockMode", ovutils.IsMockMode()),
		zap.Bool("testMode", ldflags.IsTest()))

	go func() {
		if err := s.grpcSrv.Serve(s.listener); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			zap.L().Error("MetricStore gRPC server exited", zap.Error(err))
		}
	}()

	if s.ingestSrv != nil {
		go func() {
			if err := s.ingestSrv.Serve(s.ingestListener); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
				zap.L().Error("MetricStore ingest gRPC server exited", zap.Error(err))
			}
		}()
	}

	return nil
}

func (s *Server) listenIngest() (net.Listener, error) {
	if ovutils.IsMockMode() {
		return nil, nil
	}

	if ldflags.IsTest() {
		return net.Listen("tcp", tstIngestAddr)
	}

	return net.Listen("tcp", collectorutils.GetIngestAddr())
}

func (s *Server) closeStorage() {
	if db := s.database(); db != nil {
		_ = db.Close()
		s.setDatabase(nil)
	}
	if s.dbConfig != nil && s.dbConfig.cleanupFn != nil {
		s.dbConfig.cleanupFn()
		s.dbConfig.cleanupFn = nil
	}
}

func (s *Server) shutdown() {
	s.shutdownOnce.Do(func() {
		defer close(s.shutdownDone)

		if s.metricSrv != nil {
			s.metricSrv.stopAccepting()
		}

		for _, srv := range []*grpc.Server{s.ingestSrv, s.grpcSrv} {
			if srv == nil {
				continue
			}

			done := make(chan struct{})
			go func() {
				srv.GracefulStop()
				close(done)
			}()

			select {
			case <-done:
			case <-time.After(10 * time.Second):
				srv.Stop()
				<-done
			}
		}

		if s.metricSrv != nil {
			s.metricSrv.closeQueue()
		}

		s.workerCancel()
		s.workerWG.Wait()

		if s.listener != nil {
			_ = s.listener.Close()
		}
		if s.ingestListener != nil {
			_ = s.ingestListener.Close()
		}
		s.closeStorage()
	})
}

func (s *Server) WaitForShutdown() {
	<-s.shutdownDone
}

func DoRun(ctx context.Context, octeliumC octeliumc.ClientInterface) error {
	s, err := newServer(ctx, octeliumC)
	if err != nil {
		return err
	}

	return s.Run(ctx)
}

func Run(ctx context.Context) error {
	if err := commoninit.Run(ctx, &commoninit.Opts{MetricsOnly: true}); err != nil {
		return err
	}

	octeliumC, err := octeliumc.NewClient(ctx, nil)
	if err != nil {
		return err
	}

	s, err := newServer(ctx, octeliumC)
	if err != nil {
		return err
	}

	if err := s.Run(ctx); err != nil {
		return err
	}

	healthcheck.Run(vutils.HealthCheckPortMain)
	zap.L().Info("MetricStore is running")

	<-ctx.Done()
	s.WaitForShutdown()

	return nil
}

func getKeepaliveServerParameters() keepalive.ServerParameters {
	return keepalive.ServerParameters{
		Time:    time.Minute,
		Timeout: 20 * time.Second,
	}
}

func getKeepaliveEnforcementPolicy() keepalive.EnforcementPolicy {
	return keepalive.EnforcementPolicy{
		MinTime:             10 * time.Second,
		PermitWithoutStream: true,
	}
}
