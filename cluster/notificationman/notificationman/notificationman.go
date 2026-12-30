// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"context"
	"database/sql"
	"net"
	"sync"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/octelium/octelium/cluster/common/commoninit"
	"github.com/octelium/octelium/cluster/common/healthcheck"
	oc "github.com/octelium/octelium/cluster/common/octeliumc"
	"github.com/octelium/octelium/cluster/common/spiffec"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

const (
	tstAddr       = "localhost:32127"
	mockAddr      = "localhost:40003"
	maxDBConns    = 4
	shutdownGrace = 10 * time.Second
)

type Server struct {
	octeliumC  octeliumc.ClientInterface
	detectionC criskv1.DetectionWatchServiceClient
	db         *sql.DB
	celEngine  *celengine.CELEngine
	now        func() time.Time

	dbMu sync.Mutex

	mu            sync.RWMutex
	notifications map[string]*notification
	cfg           *clusterConfig
	filterErrors  map[string]uint64
	backlog       map[string]int

	sources *sourceController
	keys    *keyRing
	actors  *actorCache
	secrets *secretCache
	clients *clientCache

	dispatchMu          sync.Mutex
	dispatchWG          sync.WaitGroup
	inflight            map[string]struct{}
	inflightNum         map[string]int
	dispatchSem         chan struct{}
	dispatchCh          chan struct{}
	dispatchPausedUntil time.Time

	grpcDone chan struct{}
}

func newDetectionClient(ctx context.Context) (criskv1.DetectionWatchServiceClient, error) {
	var host string

	if ovutils.IsMockMode() {
		host = "localhost:40002"
	} else if ldflags.IsTest() {
		host = "localhost:32126"
	} else {
		host = "octeliumee-riskman.octelium.svc:8080"
	}

	grpcOpts, err := oc.DefaultDialOpts(ctx)
	if err != nil {
		return nil, err
	}

	grpcConn, err := grpc.NewClient(host, grpcOpts...)
	if err != nil {
		return nil, err
	}

	return criskv1.NewDetectionWatchServiceClient(grpcConn), nil
}

func newServer(ctx context.Context, octeliumC octeliumc.ClientInterface, db *sql.DB) (*Server, error) {
	celEngine, err := celengine.New(ctx, &celengine.Opts{})
	if err != nil {
		return nil, err
	}

	detectionC, err := newDetectionClient(ctx)
	if err != nil {
		return nil, err
	}

	ret := &Server{
		octeliumC:     octeliumC,
		detectionC:    detectionC,
		db:            db,
		celEngine:     celEngine,
		now:           time.Now,
		notifications: make(map[string]*notification),
		cfg:           &clusterConfig{},
		filterErrors:  make(map[string]uint64),
		backlog:       make(map[string]int),
		inflight:      make(map[string]struct{}),
		inflightNum:   make(map[string]int),
		dispatchSem:   make(chan struct{}, maxDispatchWorkers),
		dispatchCh:    make(chan struct{}, 1),
	}

	ret.sources = newSourceController(ret)
	ret.keys = newKeyRing(ret)
	ret.actors = newActorCache(ret)
	ret.secrets = newSecretCache(ret)
	ret.clients = newClientCache(ret)

	return ret, nil
}

func Run(ctx context.Context) error {
	if err := commoninit.Run(ctx, &commoninit.Opts{MetricsOnly: true}); err != nil {
		return err
	}

	octeliumC, err := octeliumc.NewClient(ctx, nil)
	if err != nil {
		return err
	}

	db, err := sql.Open("duckdb", ovutils.GetDuckDBDSNWithOpts(&ovutils.DuckDBOpts{}))
	if err != nil {
		return err
	}
	defer db.Close()

	db.SetMaxOpenConns(maxDBConns)
	db.SetMaxIdleConns(maxDBConns)
	db.SetConnMaxLifetime(0)

	s, err := newServer(ctx, octeliumC, db)
	if err != nil {
		return err
	}

	if err := s.initDB(ctx); err != nil {
		return err
	}

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		return failInterruptedDeliveries(ctx, tx, s.now())
	}); err != nil {
		return err
	}

	if err := s.loadClusterConfig(ctx); err != nil {
		return err
	}

	if err := s.loadNotifications(ctx); err != nil {
		return err
	}

	if err := s.refreshBacklog(ctx); err != nil {
		return err
	}

	if err := s.initGRPC(ctx); err != nil {
		return err
	}

	var wg sync.WaitGroup
	for _, fn := range []func(ctx context.Context){
		s.runNotificationWatcher, s.runClusterConfig, s.sources.run, s.keys.run,
		s.runDispatcher, s.runCleanup, s.runBacklog,
	} {
		wg.Go(func() {
			fn(ctx)
		})
	}

	healthcheck.Run(vutils.HealthCheckPortMain)
	zap.S().Infof("NotificationMan is running...")

	<-ctx.Done()
	<-s.grpcDone
	wg.Wait()

	return nil
}

func (s *Server) initGRPC(ctx context.Context) error {
	cred, err := spiffec.GetGRPCServerCred(ctx, nil)
	if err != nil {
		return err
	}

	lis, err := net.Listen("tcp", func() string {
		if ovutils.IsMockMode() {
			return mockAddr
		}

		if ldflags.IsTest() {
			return tstAddr
		}

		return ":8080"
	}())
	if err != nil {
		return err
	}

	grpcSrv := grpc.NewServer(cred)

	enterprisev1.RegisterMainServiceServer(grpcSrv, &srvMain{
		s: s,
	})

	go func() {
		if err := grpcSrv.Serve(lis); err != nil {
			zap.L().Error("Could not serve gRPC", zap.Error(err))
		}
	}()

	grpcDone := make(chan struct{})
	s.grpcDone = grpcDone
	go func() {
		defer close(grpcDone)
		<-ctx.Done()

		stopped := make(chan struct{})
		go func() {
			grpcSrv.GracefulStop()
			close(stopped)
		}()

		select {
		case <-stopped:
		case <-time.After(shutdownGrace):
			grpcSrv.Stop()
		}
	}()

	return nil
}

func runLoop(ctx context.Context, interval time.Duration, fn func(ctx context.Context)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		fn(ctx)

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
