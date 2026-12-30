// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package apiserver

import (
	"context"
	"net"

	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/access"
	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/agent"
	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/cluster"
	eesrv "github.com/octelium/octelium-ee/cluster/apiserver/apiserver/enterprise"
	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/policyportal"
	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/risk"
	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/support"
	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/visibility"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vaccessv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vcordiumv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vcorev1"
	"github.com/octelium/octelium/apis/main/visibilityv1/venterprisev1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vllmv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetricsv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/common/commoninit"
	"github.com/octelium/octelium/cluster/common/healthcheck"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/userctx"
	"github.com/octelium/octelium/cluster/common/vutils"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

func Run(ctx context.Context) error {
	zap.L().Debug("Starting Enterprise octelium API server...")

	if err := commoninit.Run(ctx, nil); err != nil {
		return err
	}

	octeliumC, err := octeliumc.NewClient(ctx, nil)
	if err != nil {
		return err
	}

	lis, err := net.Listen("tcp", vutils.ManagedServiceAddr)
	if err != nil {
		return err
	}

	srv, err := eesrv.NewServer(ctx, octeliumC)
	if err != nil {
		return err
	}

	zap.L().Debug("starting gRPC server....")

	mdlwr, err := userctx.New(ctx, octeliumC)
	if err != nil {
		return err
	}

	s := newGRPCServer(
		grpc.ChainStreamInterceptor(mdlwr.StreamServerInterceptor()),
		grpc.ChainUnaryInterceptor(mdlwr.UnaryServerInterceptor()),
	)
	enterprisev1.RegisterMainServiceServer(s, srv)

	srvVisibilityAccessLog, err := visibility.NewServerMain(ctx, octeliumC)
	if err != nil {
		return err
	}

	srvVisibilityAuthenticationLog, err := visibility.NewServerAuthenticationLog(ctx, octeliumC)
	if err != nil {
		return err
	}

	srvVisibilityAuditLog, err := visibility.NewServerAuditLog(ctx, octeliumC)
	if err != nil {
		return err
	}

	srvVisibilityComponentLog, err := visibility.NewServerComponentLog(ctx, octeliumC)
	if err != nil {
		return err
	}

	srvVisibilityLLM, err := visibility.NewServerLLM(ctx, octeliumC)
	if err != nil {
		return err
	}

	srvVisibilityResource, err := visibility.NewServerResource(ctx, octeliumC)
	if err != nil {
		return err
	}

	srvVisibilityResourceEnterprise, err := visibility.NewServerResourceEnterprise(ctx, octeliumC)
	if err != nil {
		return err
	}

	srvVisibilityResourceAccess, err := visibility.NewServerResourceAccess(ctx, octeliumC)
	if err != nil {
		return err
	}

	srvVisibilityResourceCordium, err := visibility.NewServerResourceCordium(ctx, octeliumC)
	if err != nil {
		return err
	}

	srvVisibilityResourceRisk, err := visibility.NewServerResourceRisk(ctx, octeliumC)
	if err != nil {
		return err
	}

	srvVisibilityMetric, err := visibility.NewServerMetric(ctx, octeliumC)
	if err != nil {
		return err
	}

	srvVisibilityCluster, err := visibility.NewServerCluster(ctx, octeliumC)
	if err != nil {
		return err
	}

	policyPortalSrv, err := policyportal.NewServer(ctx, octeliumC)
	if err != nil {
		return err
	}

	clusterSrv, err := cluster.NewServer(octeliumC)
	if err != nil {
		return err
	}
	clusterSrv.ObserveMetrics(ctx)

	agentSrv := agent.NewServer(octeliumC)
	supportSrv := support.NewServer(octeliumC)

	accessMainSrv := access.NewServerMain(octeliumC)
	accessReviewSrv := access.NewServerReviewer(octeliumC)
	accessUserSrv, err := access.NewServerUser(ctx, octeliumC)
	if err != nil {
		return err
	}

	riskSrv, err := risk.NewServer(ctx, octeliumC)
	if err != nil {
		return err
	}

	visibilityv1.RegisterAccessLogServiceServer(s, srvVisibilityAccessLog)
	visibilityv1.RegisterAuthenticationLogServiceServer(s, srvVisibilityAuthenticationLog)
	visibilityv1.RegisterAuditLogServiceServer(s, srvVisibilityAuditLog)
	vmetricsv1.RegisterMetricsServiceServer(s, srvVisibilityMetric)
	visibilityv1.RegisterComponentLogServiceServer(s, srvVisibilityComponentLog)
	vllmv1.RegisterLLMServiceServer(s, srvVisibilityLLM)
	vcorev1.RegisterResourceServiceServer(s, srvVisibilityResource)
	venterprisev1.RegisterResourceServiceServer(s, srvVisibilityResourceEnterprise)
	vaccessv1.RegisterResourceServiceServer(s, srvVisibilityResourceAccess)
	vcordiumv1.RegisterResourceServiceServer(s, srvVisibilityResourceCordium)
	vriskv1.RegisterResourceServiceServer(s, srvVisibilityResourceRisk)
	visibilityv1.RegisterClusterServiceServer(s, srvVisibilityCluster)
	enterprisev1.RegisterPolicyPortalServiceServer(s, policyPortalSrv)
	enterprisev1.RegisterClusterServiceServer(s, clusterSrv)
	enterprisev1.RegisterAgentServiceServer(s, agentSrv)
	enterprisev1.RegisterSupportServiceServer(s, supportSrv)

	accessv1.RegisterMainServiceServer(s, accessMainSrv)
	accessv1.RegisterReviewerServiceServer(s, accessReviewSrv)
	accessv1.RegisterUserServiceServer(s, accessUserSrv)

	riskv1.RegisterMainServiceServer(s, riskSrv)

	go func() {
		zap.L().Debug("running gRPC server.")
		if err := s.Serve(lis); err != nil {
			zap.L().Info("gRPC server closed", zap.Error(err))
		}
	}()

	healthcheck.Run(vutils.HealthCheckPortManagedService)
	zap.L().Info("Enterprise APIServer is now running")
	<-ctx.Done()
	zap.L().Debug("Shutting down gRPC server")
	s.Stop()

	return nil
}

func newGRPCServer(opts ...grpc.ServerOption) *grpc.Server {
	return grpc.NewServer(append([]grpc.ServerOption{
		grpc.ChainUnaryInterceptor(metrics.UnaryServerInterceptor(), unaryRecoverInterceptor),
		grpc.ChainStreamInterceptor(streamRecoverInterceptor),
	}, opts...)...)
}

func unaryRecoverInterceptor(ctx context.Context, req any,
	info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
	defer ovutils.RecoverErr(&err, zap.String("method", info.FullMethod))

	return handler(ctx, req)
}

func streamRecoverInterceptor(srv any, stream grpc.ServerStream,
	info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
	defer ovutils.RecoverErr(&err, zap.String("method", info.FullMethod))

	return handler(srv, stream)
}
