// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package octeliumc

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/cordiumv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/raccessv1"
	"github.com/octelium/octelium/apis/rsc/rcordiumv1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/renterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

func TestClientRoutesByAPI(t *testing.T) {

	t.Setenv("OCTELIUM_ENABLE_SPIFFE_CSI", "false")
	t.Setenv("SPIFFE_ENDPOINT_SOCKET", "")

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	coreAddr := startTstRscServer(t, "core")
	enterpriseAddr := startTstRscServer(t, "enterprise")
	cordiumAddr := startTstRscServer(t, "cordium")

	client, err := NewClient(ctx, &Opts{
		Addr:        enterpriseAddr,
		CoreAddr:    coreAddr,
		CordiumAddr: cordiumAddr,
	})
	require.Nil(t, err)

	cc, err := client.CoreC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)
	assert.Equal(t, "core", cc.Metadata.Uid)

	cc, err = client.CoreV1Utils().GetClusterConfig(ctx)
	require.Nil(t, err)
	assert.Equal(t, "core", cc.Metadata.Uid)

	enterpriseCC, err := client.EnterpriseV1Utils().GetClusterConfig(ctx)
	require.Nil(t, err)
	assert.Equal(t, "enterprise", enterpriseCC.Metadata.Uid)

	accessCC, err := client.AccessV1Utils().GetClusterConfig(ctx)
	require.Nil(t, err)
	assert.Equal(t, "enterprise", accessCC.Metadata.Uid)

	cordiumCC, err := client.CordiumV1Utils().GetClusterConfig(ctx)
	require.Nil(t, err)
	assert.Equal(t, "cordium", cordiumCC.Metadata.Uid)
}

func TestGetCoreAddr(t *testing.T) {
	previous := ldflags.TestMode
	t.Cleanup(func() { ldflags.TestMode = previous })
	t.Setenv("OCTELIUM_TEST_RSCSERVER_PORT", "12345")

	ldflags.TestMode = "false"
	assert.Equal(t, "octelium-rscserver.octelium.svc:8080", getCoreAddr(&Opts{}))
	assert.Equal(t, "octelium-rscserver.octelium.svc:8080", getCoreAddr(&Opts{Addr: "enterprise:8080"}))
	assert.Equal(t, "core:8080", getCoreAddr(&Opts{CoreAddr: "core:8080"}))

	ldflags.TestMode = "true"
	assert.Equal(t, "localhost:12345", getCoreAddr(&Opts{}))
	assert.Equal(t, "core:8080", getCoreAddr(&Opts{CoreAddr: "core:8080"}))
}

func startTstRscServer(t *testing.T, uid string) string {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.Nil(t, err)
	t.Cleanup(func() {
		lis.Close()
	})

	grpcSrv := grpc.NewServer()
	rcorev1.RegisterResourceServiceServer(grpcSrv, &coreServer{uid: uid})
	renterprisev1.RegisterResourceServiceServer(grpcSrv, &enterpriseServer{uid: uid})
	raccessv1.RegisterResourceServiceServer(grpcSrv, &accessServer{uid: uid})
	rcordiumv1.RegisterResourceServiceServer(grpcSrv, &cordiumServer{uid: uid})
	t.Cleanup(grpcSrv.Stop)
	go grpcSrv.Serve(lis)

	return lis.Addr().String()
}

type coreServer struct {
	rcorev1.UnimplementedResourceServiceServer
	uid string
}

func (s *coreServer) GetClusterConfig(ctx context.Context, req *rmetav1.GetOptions) (*corev1.ClusterConfig, error) {
	return &corev1.ClusterConfig{Metadata: &metav1.Metadata{Name: req.Name, Uid: s.uid}}, nil
}

type enterpriseServer struct {
	renterprisev1.UnimplementedResourceServiceServer
	uid string
}

func (s *enterpriseServer) GetClusterConfig(ctx context.Context, req *rmetav1.GetOptions) (*enterprisev1.ClusterConfig, error) {
	return &enterprisev1.ClusterConfig{Metadata: &metav1.Metadata{Name: req.Name, Uid: s.uid}}, nil
}

type accessServer struct {
	raccessv1.UnimplementedResourceServiceServer
	uid string
}

func (s *accessServer) GetClusterConfig(ctx context.Context, req *rmetav1.GetOptions) (*accessv1.ClusterConfig, error) {
	return &accessv1.ClusterConfig{Metadata: &metav1.Metadata{Name: req.Name, Uid: s.uid}}, nil
}

type cordiumServer struct {
	rcordiumv1.UnimplementedResourceServiceServer
	uid string
}

func (s *cordiumServer) GetClusterConfig(ctx context.Context, req *rmetav1.GetOptions) (*cordiumv1.ClusterConfig, error) {
	return &cordiumv1.ClusterConfig{Metadata: &metav1.Metadata{Name: req.Name, Uid: s.uid}}, nil
}
