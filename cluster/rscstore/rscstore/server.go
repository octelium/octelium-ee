// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package rscstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/auditutils"
	"github.com/octelium/octelium-ee/cluster/common/logutils"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	watchersee "github.com/octelium/octelium-ee/cluster/common/watchers"
	"github.com/octelium/octelium/apis/cluster/caccessv1"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/cordiumv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vaccessv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vcordiumv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vcorev1"
	"github.com/octelium/octelium/apis/main/visibilityv1/venterprisev1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/commoninit"
	"github.com/octelium/octelium/cluster/common/healthcheck"
	"github.com/octelium/octelium/cluster/common/spiffec"
	"github.com/octelium/octelium/cluster/common/vutils"
	watchercore "github.com/octelium/octelium/cluster/common/watchers"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"github.com/patrickmn/go-cache"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

const tstAddr = "localhost:32123"

const removedResourceTTL = 1 * time.Hour

const versionInfoKeyCordium = "cordium"

type Server struct {
	octeliumC octeliumc.ClientInterface

	clusterDomain string
	genCache      *cache.Cache
	db            *sql.DB
	client        plogotlp.GRPCClient

	writeMu         sync.Mutex
	removedUIDs     *cache.Cache
	auditedVersions map[string]struct{}

	cordiumMu         sync.Mutex
	isWatchingCordium bool
}

func newServer(ctx context.Context, octeliumC octeliumc.ClientInterface) (*Server, error) {

	var err error
	ret := &Server{
		octeliumC:   octeliumC,
		genCache:    cache.New(cache.NoExpiration, 1*time.Minute),
		removedUIDs: cache.New(removedResourceTTL, 10*time.Minute),
	}

	cc, err := octeliumC.CoreV1Utils().GetClusterConfig(ctx)
	if err != nil {
		return nil, err
	}

	ret.clusterDomain = cc.Status.Domain

	ret.db, err = openRscStoreDB(ctx, ovutils.GetDuckDBDSN())
	if err != nil {
		return nil, err
	}

	ret.client, err = logutils.NewClient(ctx)
	if err != nil {
		return nil, err
	}

	return ret, nil
}

func (s *Server) Run(ctx context.Context) error {
	if err := s.initDB(ctx); err != nil {
		return err
	}

	if err := s.validateCoreReconcileKinds(); err != nil {
		return err
	}

	if err := s.validateEnterpriseReconcileKinds(); err != nil {
		return err
	}

	if err := s.validateAccessReconcileKinds(); err != nil {
		return err
	}

	if err := s.validateRiskReconcileKinds(); err != nil {
		return err
	}

	if err := s.validateCordiumReconcileKinds(); err != nil {
		return err
	}

	if err := s.initGRPC(ctx); err != nil {
		return err
	}

	if err := s.setResources(ctx); err != nil {
		return err
	}

	if err := s.setCordiumResources(ctx); err != nil {
		zap.L().Warn("Could not set Cordium resources", zap.Error(err))
	}

	go s.startExportAuditLogLoop(ctx)
	go s.startReconciliationLoop(ctx)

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

	if err := s.Run(ctx); err != nil {
		return err
	}

	healthcheck.Run(vutils.HealthCheckPortMain)
	zap.S().Infof("RscStore is running...")

	<-ctx.Done()

	return nil
}

func (s *Server) initGRPC(ctx context.Context) error {
	cred, err := spiffec.GetGRPCServerCred(ctx, nil)
	if err != nil {
		return err
	}

	grpcSrv := grpc.NewServer(
		cred,
		grpc.ReadBufferSize(32*1024),
		grpc.MaxConcurrentStreams(10000),
		grpc.MaxRecvMsgSize(4<<20),
		grpc.MaxSendMsgSize(32<<20),
	)

	vcorev1.RegisterResourceServiceServer(grpcSrv, &srvCore{
		s: s,
	})

	venterprisev1.RegisterResourceServiceServer(grpcSrv, &srvEnterprise{
		s: s,
	})

	vaccessv1.RegisterResourceServiceServer(grpcSrv, &srvAccess{
		s: s,
	})

	vriskv1.RegisterResourceServiceServer(grpcSrv, &srvRisk{
		s: s,
	})

	vcordiumv1.RegisterResourceServiceServer(grpcSrv, &srvCordium{
		s: s,
	})

	caccessv1.RegisterInternalServiceServer(grpcSrv, &srvClusterAccess{
		s: s,
	})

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

	go func() {
		if err := grpcSrv.Serve(lis); err != nil {
			zap.L().Error("rscstore gRPC server exited", zap.Error(err))
		}
	}()

	return nil
}

func (s *Server) initDB(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS resources (api VARCHAR, version VARCHAR, kind VARCHAR, uid VARCHAR, resource_version VARCHAR, rsc JSON, rsc_str VARCHAR, PRIMARY KEY (uid))`); err != nil {
		return err
	}

	if _, err := s.db.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS versioned_resources (api VARCHAR, version VARCHAR, kind VARCHAR, uid VARCHAR, deleted BOOLEAN, resource_version VARCHAR, rsc JSON, PRIMARY KEY (uid, resource_version))`); err != nil {
		return err
	}

	if _, err := s.db.ExecContext(ctx, auditutils.PendingAuditLogTable); err != nil {
		return err
	}

	if err := s.initResourceColumns(ctx); err != nil {
		return err
	}

	if err := s.setAuditedVersions(ctx); err != nil {
		return err
	}

	s.dropLegacyFTSIndex(ctx)

	return nil
}

func openRscStoreDB(ctx context.Context, dsn string) (*sql.DB, error) {
	database, rawQuery, _ := strings.Cut(dsn, "?")
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, err
	}
	values.Set("storage_compatibility_version", "v2.0.0")
	dsn = database + "?" + values.Encode()

	db, err := sql.Open("duckdb", dsn)
	if err != nil {
		return nil, err
	}
	if database == "" || database == ":memory:" {
		return db, nil
	}

	var storageVersion string
	if err := db.QueryRowContext(ctx, `
SELECT tags['storage_version'] FROM duckdb_databases() WHERE database_name = current_database()
`).Scan(&storageVersion); err != nil {
		_ = db.Close()
		return nil, err
	}
	if storageVersion == "v2.0.0+" {
		return db, nil
	}

	var tables, resourceTables, resourceColumns int
	if err := db.QueryRowContext(ctx, `SELECT
	(SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'main'),
	(SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'main'
	 AND table_name IN ('resources', 'versioned_resources')),
	(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = 'main'
	 AND table_name = 'resources' AND column_name IN ('api', 'version', 'kind', 'uid', 'resource_version', 'rsc'))
`).Scan(&tables, &resourceTables, &resourceColumns); err != nil {
		_ = db.Close()
		return nil, err
	}
	if tables != resourceTables || (tables > 0 && resourceColumns != 6) {
		_ = db.Close()
		return nil, fmt.Errorf("cannot reset a database that does not contain rscstore storage: %s", database)
	}
	if err := db.Close(); err != nil {
		return nil, err
	}

	zap.L().Warn("Resetting rscstore storage to use the DuckDB v2 format",
		zap.String("database", database), zap.String("storageVersion", storageVersion))
	if err := removeRscStoreDatabase(database); err != nil {
		return nil, err
	}
	return sql.Open("duckdb", dsn)
}

func removeRscStoreDatabase(database string) error {
	if database == "" {
		return nil
	}
	for _, path := range []string{database, database + ".wal"} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.RemoveAll(database + ".tmp")
}

func (s *Server) dropLegacyFTSIndex(ctx context.Context) {
	var hasIndex bool
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) > 0 FROM duckdb_tables() WHERE schema_name = 'fts_main_resources'`).
		Scan(&hasIndex); err != nil || !hasIndex {
		return
	}

	if _, err := s.db.ExecContext(ctx, `PRAGMA drop_fts_index('resources')`); err != nil {
		zap.L().Warn("Could not drop the legacy FTS index", zap.Error(err))
		return
	}

	zap.L().Info("Dropped the legacy RscStore FTS index")
}

func (s *Server) setResources(ctx context.Context) error {
	w := watchercore.NewCoreV1(s.octeliumC)

	if err := w.User(ctx, nil,
		func(ctx context.Context, item *corev1.User) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.User) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.User) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Session(ctx, nil,
		func(ctx context.Context, item *corev1.Session) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.Session) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.Session) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Device(ctx, nil,
		func(ctx context.Context, item *corev1.Device) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.Device) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.Device) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Group(ctx, nil,
		func(ctx context.Context, item *corev1.Group) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.Group) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.Group) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Service(ctx, nil,
		func(ctx context.Context, item *corev1.Service) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.Service) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.Service) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Namespace(ctx, nil,
		func(ctx context.Context, item *corev1.Namespace) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.Namespace) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.Namespace) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Secret(ctx, nil,
		func(ctx context.Context, item *corev1.Secret) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.Secret) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.Secret) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Policy(ctx, nil,
		func(ctx context.Context, item *corev1.Policy) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.Policy) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.Policy) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.IdentityProvider(ctx, nil,
		func(ctx context.Context, item *corev1.IdentityProvider) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.IdentityProvider) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.IdentityProvider) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Authenticator(ctx, nil,
		func(ctx context.Context, item *corev1.Authenticator) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.Authenticator) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.Authenticator) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Region(ctx, nil,
		func(ctx context.Context, item *corev1.Region) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.Region) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.Region) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Gateway(ctx, nil,
		func(ctx context.Context, item *corev1.Gateway) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.Gateway) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.Gateway) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Credential(ctx, nil,
		func(ctx context.Context, item *corev1.Credential) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *corev1.Credential) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *corev1.Credential) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.ClusterConfig(ctx, nil,
		func(ctx context.Context, new, old *corev1.ClusterConfig) error {
			return s.updateClusterConfig(ctx, new, old)
		}); err != nil {
		return err
	}

	we := watchersee.NewEnterpriseV1(s.octeliumC)

	if err := we.ClusterConfig(ctx, nil,
		func(ctx context.Context, new, old *enterprisev1.ClusterConfig) error {
			return s.updateClusterConfig(ctx, new, old)
		}); err != nil {
		return err
	}

	if err := we.CollectorExporter(ctx, nil,
		func(ctx context.Context, item *enterprisev1.CollectorExporter) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *enterprisev1.CollectorExporter) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *enterprisev1.CollectorExporter) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := we.Secret(ctx, nil,
		func(ctx context.Context, item *enterprisev1.Secret) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *enterprisev1.Secret) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *enterprisev1.Secret) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := we.SecretStore(ctx, nil,
		func(ctx context.Context, item *enterprisev1.SecretStore) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *enterprisev1.SecretStore) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *enterprisev1.SecretStore) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := we.Certificate(ctx, nil,
		func(ctx context.Context, item *enterprisev1.Certificate) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *enterprisev1.Certificate) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *enterprisev1.Certificate) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := we.CertificateIssuer(ctx, nil,
		func(ctx context.Context, item *enterprisev1.CertificateIssuer) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *enterprisev1.CertificateIssuer) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *enterprisev1.CertificateIssuer) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := we.DNSProvider(ctx, nil,
		func(ctx context.Context, item *enterprisev1.DNSProvider) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *enterprisev1.DNSProvider) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *enterprisev1.DNSProvider) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := we.DirectoryProvider(ctx, nil,
		func(ctx context.Context, item *enterprisev1.DirectoryProvider) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *enterprisev1.DirectoryProvider) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *enterprisev1.DirectoryProvider) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := we.DirectoryProviderUser(ctx, nil,
		func(ctx context.Context, item *enterprisev1.DirectoryProviderUser) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *enterprisev1.DirectoryProviderUser) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *enterprisev1.DirectoryProviderUser) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := we.DirectoryProviderGroup(ctx, nil,
		func(ctx context.Context, item *enterprisev1.DirectoryProviderGroup) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *enterprisev1.DirectoryProviderGroup) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *enterprisev1.DirectoryProviderGroup) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := we.DeviceManager(ctx, nil,
		func(ctx context.Context, item *enterprisev1.DeviceManager) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *enterprisev1.DeviceManager) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *enterprisev1.DeviceManager) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	wa := watchersee.NewAccessV1(s.octeliumC)

	if err := wa.ClusterConfig(ctx, nil,
		func(ctx context.Context, new, old *accessv1.ClusterConfig) error {
			return s.updateClusterConfig(ctx, new, old)
		}); err != nil {
		return err
	}

	if err := wa.Catalog(ctx, nil,
		func(ctx context.Context, item *accessv1.Catalog) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *accessv1.Catalog) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *accessv1.Catalog) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := wa.Policy(ctx, nil,
		func(ctx context.Context, item *accessv1.Policy) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *accessv1.Policy) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *accessv1.Policy) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := wa.Request(ctx, nil,
		func(ctx context.Context, item *accessv1.Request) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *accessv1.Request) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *accessv1.Request) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := wa.Review(ctx, nil,
		func(ctx context.Context, item *accessv1.Review) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *accessv1.Review) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *accessv1.Review) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := wa.Secret(ctx, nil,
		func(ctx context.Context, item *accessv1.Secret) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *accessv1.Secret) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *accessv1.Secret) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := wa.Integration(ctx, nil,
		func(ctx context.Context, item *accessv1.Integration) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *accessv1.Integration) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *accessv1.Integration) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := wa.IntegrationIdentity(ctx, nil,
		func(ctx context.Context, item *accessv1.IntegrationIdentity) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *accessv1.IntegrationIdentity) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *accessv1.IntegrationIdentity) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := wa.IntegrationBinding(ctx, nil,
		func(ctx context.Context, item *accessv1.IntegrationBinding) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *accessv1.IntegrationBinding) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *accessv1.IntegrationBinding) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	wr := watchersee.NewRiskV1(s.octeliumC)

	if err := wr.DetectionRule(ctx, nil,
		func(ctx context.Context, item *riskv1.DetectionRule) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *riskv1.DetectionRule) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *riskv1.DetectionRule) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := wr.ResponsePolicy(ctx, nil,
		func(ctx context.Context, item *riskv1.ResponsePolicy) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *riskv1.ResponsePolicy) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *riskv1.ResponsePolicy) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := wr.ResponseAction(ctx, nil,
		func(ctx context.Context, item *riskv1.ResponseAction) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *riskv1.ResponseAction) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *riskv1.ResponseAction) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	return wr.ClusterConfig(ctx, nil,
		func(ctx context.Context, new, old *riskv1.ClusterConfig) error {
			return s.updateClusterConfig(ctx, new, old)
		})
}

func (s *Server) isCordiumInstalled(ctx context.Context) (bool, error) {
	rgn, err := s.octeliumC.CoreC().GetRegion(ctx, &rmetav1.GetOptions{
		Name: "default",
	})
	if err != nil {
		return false, err
	}

	_, ok := rgn.GetStatus().GetVersionInfoMap()[versionInfoKeyCordium]
	return ok, nil
}

func (s *Server) setCordiumResources(ctx context.Context) error {
	isInstalled, err := s.isCordiumInstalled(ctx)
	if err != nil {
		return err
	}

	if !isInstalled {
		zap.L().Debug("Cordium is not installed. Skipping watching its resources")
		return nil
	}

	return s.watchCordiumResources(ctx)
}

func (s *Server) watchCordiumResources(ctx context.Context) error {
	s.cordiumMu.Lock()
	defer s.cordiumMu.Unlock()

	if s.isWatchingCordium {
		return nil
	}

	w := watchersee.NewCordiumV1(s.octeliumC)

	if err := w.ClusterConfig(ctx, nil,
		func(ctx context.Context, new, old *cordiumv1.ClusterConfig) error {
			return s.updateClusterConfig(ctx, new, old)
		}); err != nil {
		return err
	}

	if err := w.Workspace(ctx, nil,
		func(ctx context.Context, item *cordiumv1.Workspace) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *cordiumv1.Workspace) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *cordiumv1.Workspace) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Template(ctx, nil,
		func(ctx context.Context, item *cordiumv1.Template) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *cordiumv1.Template) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *cordiumv1.Template) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Space(ctx, nil,
		func(ctx context.Context, item *cordiumv1.Space) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *cordiumv1.Space) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *cordiumv1.Space) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Membership(ctx, nil,
		func(ctx context.Context, item *cordiumv1.Membership) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *cordiumv1.Membership) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *cordiumv1.Membership) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.GitProvider(ctx, nil,
		func(ctx context.Context, item *cordiumv1.GitProvider) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *cordiumv1.GitProvider) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *cordiumv1.GitProvider) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.Secret(ctx, nil,
		func(ctx context.Context, item *cordiumv1.Secret) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *cordiumv1.Secret) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *cordiumv1.Secret) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	if err := w.UserSecret(ctx, nil,
		func(ctx context.Context, item *cordiumv1.UserSecret) error {
			return s.insertResource(ctx, item)
		}, func(ctx context.Context, new, old *cordiumv1.UserSecret) error {
			return s.updateResource(ctx, new, old)
		}, func(ctx context.Context, item *cordiumv1.UserSecret) error {
			return s.removeResource(ctx, item)
		}); err != nil {
		return err
	}

	s.isWatchingCordium = true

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
