// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"context"
	"database/sql"
	"net"
	"sync"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
	"github.com/octelium/octelium-ee/cluster/common/logutils"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/octelium/octelium/cluster/common/commoninit"
	"github.com/octelium/octelium/cluster/common/healthcheck"
	oc "github.com/octelium/octelium/cluster/common/octeliumc"
	"github.com/octelium/octelium/cluster/common/spiffec"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

const (
	tstAddr       = "localhost:32126"
	mockAddr      = "localhost:40002"
	logStoreHost  = "octeliumee-logstore.octelium.svc:8080"
	tstLogStore   = "localhost:32123"
	mockLogStore  = "localhost:40001"
	maxDBConns    = 8
	shutdownGrace = 10 * time.Second
)

type Server struct {
	octeliumC octeliumc.ClientInterface
	tailC     criskv1.LogTailServiceClient
	logC      plogotlp.GRPCClient
	db        *sql.DB

	lateness           time.Duration
	correctionHorizon  time.Duration
	eventRetention     time.Duration
	detectionRetention time.Duration
	tailLimit          uint32
	maxRunEvents       int
	maxRunDuration     time.Duration
	maxPreviewMatches  int
	maxPreviewDuration time.Duration

	dbPath   string
	statfsFn func(path string) (uint64, uint64, error)
	dbMu     sync.Mutex

	exprMu         sync.Mutex
	exprs          map[string]*matchExpr
	lastExprID     uint32
	lastIngestedAt time.Time

	mu            sync.Mutex
	sourceErrors  map[riskv1.Event_Kind]string
	policyErrors  map[string]string
	matchErrors   map[string]*riskv1.MatchError
	attempts      map[string]*ruleAttempt
	usersSynced   bool
	responseRunAt time.Time
	responseError string
	sweeps        map[riskv1.Event_Kind]*sweep
	watermarks    map[riskv1.Event_Kind]time.Time
	feedCh        chan struct{}
	previewCh     chan struct{}

	feedEpoch string
	celEngine *celengine.CELEngine
	doneCh    chan struct{}
	grpcDone  chan struct{}
}

func newServer(octeliumC octeliumc.ClientInterface, tailC criskv1.LogTailServiceClient, db *sql.DB) *Server {
	return &Server{
		octeliumC:          octeliumC,
		tailC:              tailC,
		db:                 db,
		lateness:           time.Minute,
		correctionHorizon:  time.Hour,
		eventRetention:     180 * 24 * time.Hour,
		detectionRetention: 90 * 24 * time.Hour,
		tailLimit:          1000,
		maxRunEvents:       100000,
		maxRunDuration:     30 * time.Second,
		maxPreviewMatches:  200000,
		maxPreviewDuration: time.Minute,
		sourceErrors:       make(map[riskv1.Event_Kind]string),
		policyErrors:       make(map[string]string),
		matchErrors:        make(map[string]*riskv1.MatchError),
		attempts:           make(map[string]*ruleAttempt),
		sweeps:             make(map[riskv1.Event_Kind]*sweep),
		watermarks:         make(map[riskv1.Event_Kind]time.Time),
		exprs:              make(map[string]*matchExpr),
		feedCh:             make(chan struct{}),
		previewCh:          make(chan struct{}, 1),
		doneCh:             make(chan struct{}),
	}
}

func getLogStoreHost() string {
	switch {
	case ovutils.IsMockMode():
		return mockLogStore
	case ldflags.IsTest():
		return tstLogStore
	default:
		return logStoreHost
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

	grpcOpts, err := oc.DefaultDialOpts(ctx)
	if err != nil {
		return err
	}

	conn, err := grpc.NewClient(getLogStoreHost(), grpcOpts...)
	if err != nil {
		return err
	}
	defer conn.Close()

	dsn := ovutils.GetDuckDBDSNWithOpts(&ovutils.DuckDBOpts{})
	db, err := sql.Open("duckdb", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	db.SetMaxOpenConns(maxDBConns)
	db.SetMaxIdleConns(maxDBConns)
	db.SetConnMaxLifetime(0)

	s := newServer(octeliumC, criskv1.NewLogTailServiceClient(conn), db)
	s.dbPath = ovutils.GetDuckDBDatabasePath(dsn)
	s.logC, err = logutils.NewClient(ctx)
	if err != nil {
		return err
	}

	if err := s.initDB(ctx); err != nil {
		return err
	}

	s.celEngine, err = celengine.New(ctx, &celengine.Opts{})
	if err != nil {
		return err
	}

	if err := s.initGRPC(ctx); err != nil {
		return err
	}

	s.observeMetrics()

	var wg sync.WaitGroup
	for _, fn := range []func(ctx context.Context){
		s.runIngest, s.runUsers, s.runScheduler, s.runCleanup, s.runStoragePressure, s.runResponses, s.runAuditLogs,
	} {
		wg.Go(func() {
			fn(ctx)
		})
	}

	healthcheck.Run(vutils.HealthCheckPortMain)
	zap.S().Infof("RiskMan is running...")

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

	riskv1.RegisterMainServiceServer(grpcSrv, &srvMain{
		s: s,
	})
	vriskv1.RegisterResourceServiceServer(grpcSrv, &srvVisibility{
		s: s,
	})
	criskv1.RegisterDetectionWatchServiceServer(grpcSrv, &srvDetectionWatch{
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
		close(s.doneCh)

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
