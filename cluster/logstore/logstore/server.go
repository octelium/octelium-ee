// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package logstore

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/collectorutils"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/visibilityv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vllmv1"
	"github.com/octelium/octelium/cluster/common/commoninit"
	"github.com/octelium/octelium/cluster/common/healthcheck"
	"github.com/octelium/octelium/cluster/common/spiffec"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"github.com/patrickmn/go-cache"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	_ "google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/status"
)

const (
	tstAddr       = "localhost:32123"
	tstIngestAddr = "localhost:32124"
)

const (
	maxDBConns            = 8
	maxConcurrentQueries  = 4
	queryTimeout          = 60 * time.Second
	otlpLogsServicePrefix = "/opentelemetry.proto.collector.logs.v1.LogsService/"
)

const (
	minLogRetention       = 30 * 24 * time.Hour
	accessLogRetention    = 180 * 24 * time.Hour
	componentLogRetention = 30 * 24 * time.Hour
	maxLogRetention       = 365 * 24 * time.Hour
	minRetentionLogs      = 100_000
)

type Server struct {
	octeliumC octeliumc.ClientInterface

	clusterDomain   string
	genCache        *cache.Cache
	db              *sql.DB
	dbPath          string
	cleanupDuration time.Duration
	querySem        chan struct{}
	grpcDone        chan struct{}

	statfsFn     func(path string) (uint64, uint64, error)
	storageUsage atomic.Pointer[ovutils.StorageUsage]

	tailEpoch string
}

func newServer(ctx context.Context, octeliumC octeliumc.ClientInterface) (*Server, error) {

	var err error
	ret := &Server{
		octeliumC:       octeliumC,
		genCache:        cache.New(cache.NoExpiration, 1*time.Minute),
		cleanupDuration: maxLogRetention,
		querySem:        make(chan struct{}, maxConcurrentQueries),
	}

	cc, err := octeliumC.CoreV1Utils().GetClusterConfig(ctx)
	if err != nil {
		return nil, err
	}

	ret.clusterDomain = cc.Status.Domain

	dsn := ovutils.GetDuckDBDSNWithOpts(&ovutils.DuckDBOpts{})
	ret.dbPath = ovutils.GetDuckDBDatabasePath(dsn)

	ret.db, err = openLogStoreDB(ctx, dsn)
	if err != nil {
		return nil, err
	}

	ret.db.SetMaxOpenConns(maxDBConns)
	ret.db.SetMaxIdleConns(maxDBConns)
	ret.db.SetConnMaxLifetime(0)

	return ret, nil
}

func (s *Server) limitQueries(ctx context.Context, req any,
	info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {

	if strings.HasPrefix(info.FullMethod, otlpLogsServicePrefix) {
		return handler(ctx, req)
	}

	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	select {
	case s.querySem <- struct{}{}:
		defer func() { <-s.querySem }()
	case <-ctx.Done():
		return nil, status.Error(codes.ResourceExhausted, "LogStore is busy")
	}

	return handler(ctx, req)
}

func (s *Server) Run(ctx context.Context) error {

	if err := s.initDB(ctx); err != nil {
		return err
	}

	if err := s.applyStoragePressureCleanup(ctx); err != nil {
		zap.L().Warn("Could not apply the LogStore storage pressure cleanup", zap.Error(err))
	}

	s.observeMetrics()

	if err := s.initGRPC(ctx); err != nil {
		return err
	}

	go s.startCleanupLoop(ctx)
	go s.startStoragePressureLoop(ctx)

	return nil
}

func DoRun(ctx context.Context, octeliumC octeliumc.ClientInterface) error {
	s, err := newServer(ctx, octeliumC)
	if err != nil {
		return err
	}

	if err := s.Run(ctx); err != nil {
		return err
	}

	return nil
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
	defer s.db.Close()

	if err := s.Run(ctx); err != nil {
		return err
	}

	healthcheck.Run(vutils.HealthCheckPortMain)
	zap.S().Infof("LogStore is running...")

	<-ctx.Done()
	<-s.grpcDone

	return nil
}

func (s *Server) initGRPC(ctx context.Context) error {
	cred, err := spiffec.GetGRPCServerCred(ctx, nil)
	if err != nil {
		return err
	}

	lis, err := net.Listen("tcp", func() string {
		if ovutils.IsMockMode() {
			return "localhost:40001"
		}

		if ldflags.IsTest() {
			return tstAddr
		}

		return ":8080"
	}())
	if err != nil {
		return err
	}

	ingestLis, err := s.listenIngest()
	if err != nil {
		lis.Close()
		return err
	}

	grpcSrv := grpc.NewServer(
		cred,
		grpc.ReadBufferSize(32*1024),
		grpc.MaxConcurrentStreams(1000000),
		grpc.MaxRecvMsgSize(maxRecvMsgSize),
		grpc.KeepaliveParams(getKeepaliveServerParameters()),
		grpc.KeepaliveEnforcementPolicy(getKeepaliveEnforcementPolicy()),
		grpc.ChainUnaryInterceptor(s.limitQueries),
	)

	srvLog := s.newSrvLog()
	processDone := make(chan struct{})
	go func() {
		defer close(processDone)
		srvLog.startProcessLoop(ctx)
	}()

	plogotlp.RegisterGRPCServer(grpcSrv, srvLog)

	var ingestSrv *grpc.Server
	if ingestLis != nil {
		ingestSrv = grpc.NewServer(
			grpc.Creds(insecure.NewCredentials()),
			grpc.ReadBufferSize(32*1024),
			grpc.MaxConcurrentStreams(1000),
			grpc.MaxRecvMsgSize(maxRecvMsgSize),
			grpc.KeepaliveParams(getKeepaliveServerParameters()),
			grpc.KeepaliveEnforcementPolicy(getKeepaliveEnforcementPolicy()),
		)
		plogotlp.RegisterGRPCServer(ingestSrv, srvLog)
	}

	visibilityv1.RegisterAccessLogServiceServer(grpcSrv, &srvAccessLog{
		s: s,
	})

	visibilityv1.RegisterAuthenticationLogServiceServer(grpcSrv, &srvAuthenticationLog{
		s: s,
	})

	visibilityv1.RegisterAuditLogServiceServer(grpcSrv, &srvAuditLog{
		s: s,
	})

	visibilityv1.RegisterComponentLogServiceServer(grpcSrv, &srvComponentLog{
		s: s,
	})

	vllmv1.RegisterLLMServiceServer(grpcSrv, &srvLLM{
		s: s,
	})

	criskv1.RegisterLogTailServiceServer(grpcSrv, &srvLogTail{
		s: s,
	})

	zap.L().Debug("Starting gRPC sever", zap.Bool("mockMode", ovutils.IsMockMode()))

	go grpcSrv.Serve(lis)
	if ingestSrv != nil {
		go ingestSrv.Serve(ingestLis)
	}

	grpcDone := make(chan struct{})
	s.grpcDone = grpcDone
	go func() {
		defer close(grpcDone)
		<-ctx.Done()

		stopped := make(chan struct{})
		go func() {
			if ingestSrv != nil {
				ingestSrv.GracefulStop()
			}
			grpcSrv.GracefulStop()
			close(stopped)
		}()

		timer := time.NewTimer(logShutdownTimeout)
		defer timer.Stop()
		select {
		case <-stopped:
		case <-timer.C:
			if ingestSrv != nil {
				ingestSrv.Stop()
			}
			grpcSrv.Stop()
		}

		<-processDone
	}()

	return nil
}

const maxRecvMsgSize = 16 << 20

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

func (s *Server) listenIngest() (net.Listener, error) {
	if ovutils.IsMockMode() {
		return nil, nil
	}

	if ldflags.IsTest() {
		return net.Listen("tcp", tstIngestAddr)
	}

	return net.Listen("tcp", collectorutils.GetIngestAddr())
}

func (s *Server) initDB(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS access_logs (rsc JSON)`)
	if err != nil {
		return err
	}

	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS component_logs (rsc JSON)`); err != nil {
		return err
	}

	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS authentication_logs (rsc JSON)`); err != nil {
		return err
	}

	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS audit_logs (rsc JSON)`); err != nil {
		return err
	}

	if err := s.initSessionLocations(ctx); err != nil {
		return err
	}

	if err := s.initLogColumns(ctx); err != nil {
		return err
	}

	if err := s.initLogSequences(ctx); err != nil {
		return err
	}

	if err := s.initLogTail(ctx); err != nil {
		return err
	}

	return s.setSessionLocations(ctx)
}

func (s *Server) startCleanupLoop(ctx context.Context) {
	tickerCh := time.NewTicker(15 * time.Minute)
	defer tickerCh.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-tickerCh.C:
			if err := s.doCleanup(ctx); err != nil {
				zap.L().Error("Could not do cleanup", zap.Error(err))
			}
		}
	}
}

var maxDBAccessLogs = 2_000_000
var maxDBAuthenticationLogs = 1_000_000
var maxDBAuthenticationLogsFailure = 250_000
var maxDBAuditLogs = 1_000_000
var maxDBComponentLogs = 1_000_000
var maxDBComponentLogsDebug = 10_000

type maxCleanup struct {
	table string
	where string
	limit int
}

func getCleanupMaxCounts() []*maxCleanup {
	return []*maxCleanup{
		{table: "access_logs", limit: maxDBAccessLogs},
		{table: "component_logs", limit: maxDBComponentLogs},
		{
			table: "component_logs",
			where: fmt.Sprintf(`%s = '%s'`, colLevel, corev1.ComponentLog_Entry_DEBUG.String()),
			limit: maxDBComponentLogsDebug,
		},
		{table: "audit_logs", limit: maxDBAuditLogs},
		{
			table: "authentication_logs",
			where: fmt.Sprintf(`%s = '%s'`, sqlAuthenticationStatus,
				enterprisev1.AuthenticationLog_Entry_FAILURE.String()),
			limit: maxDBAuthenticationLogsFailure,
		},
		{table: "authentication_logs", limit: maxDBAuthenticationLogs},
	}
}

func (s *Server) getLogRetention(table string) time.Duration {
	switch table {
	case "access_logs":
		return min(accessLogRetention, s.cleanupDuration)
	case "component_logs":
		return min(componentLogRetention, s.cleanupDuration)
	default:
		return s.cleanupDuration
	}
}

func (s *Server) doCleanup(ctx context.Context) error {
	now := pbutils.Now().AsTime().UTC()

	{
		for _, table := range getLogTables() {
			count, err := s.deleteLogs(ctx, table,
				fmt.Sprintf(`%s < $1`, colCreatedAt), now.Add(-1*s.getLogRetention(table)))
			if err != nil {
				zap.L().Warn("Could not cleanup logs", zap.String("table", table), zap.Error(err))
				continue
			}
			addTrimmedRecords(ctx, table, count, metricsee.LogStoreTrimReasonRetention)
		}
	}

	if _, err := s.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM %s WHERE updated_at < ?`, tableSessionLocations),
		now.Add(-1*minLogRetention)); err != nil {
		zap.L().Warn("Could not cleanup Session locations", zap.Error(err))
	}

	{
		for _, c := range getCleanupMaxCounts() {
			count, err := s.cleanupByMaxCount(ctx, c.table, c.where, c.limit)
			if err != nil {
				zap.L().Warn("Could not cleanup by max",
					zap.String("table", c.table), zap.String("where", c.where), zap.Error(err))
				continue
			}
			addTrimmedRecords(ctx, c.table, count, metricsee.LogStoreTrimReasonCountLimit)
		}
	}

	if err := s.checkpointStorage(ctx); err != nil {
		zap.L().Warn("Could not checkpoint", zap.Error(err))
	}

	return nil
}

func (s *Server) cleanupByMaxCount(ctx context.Context, table, where string, limit int) (int64, error) {
	whereClause := ""
	if where != "" {
		whereClause = fmt.Sprintf(" WHERE %s", where)
	}

	var count int
	if err := s.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT count(*) FROM %s%s`, table, whereClause)).Scan(&count); err != nil {
		return 0, err
	}

	if count <= limit {
		return 0, nil
	}

	var cutoff time.Time
	if err := s.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT %s FROM %s%s ORDER BY %s DESC LIMIT 1 OFFSET %d`,
			colCreatedAt, table, whereClause, colCreatedAt, limit-1)).Scan(&cutoff); err != nil {
		return 0, err
	}

	deleteWhere := fmt.Sprintf(`%s < $1`, colCreatedAt)
	if where != "" {
		deleteWhere = fmt.Sprintf(`%s AND %s`, where, deleteWhere)
	}

	return s.deleteLogs(ctx, table, deleteWhere, cutoff)
}
