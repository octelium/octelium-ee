// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package risk

import (
	"context"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	oc "github.com/octelium/octelium/cluster/common/octeliumc"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"google.golang.org/grpc"
)

type Server struct {
	octeliumC octeliumc.ClientInterface
	riskv1.UnimplementedMainServiceServer

	c riskv1.MainServiceClient
}

func NewServer(ctx context.Context, octeliumC octeliumc.ClientInterface) (*Server, error) {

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
	grpcConn, err := grpc.NewClient(
		host, grpcOpts...,
	)
	if err != nil {
		return nil, err
	}

	return &Server{
		octeliumC: octeliumC,
		c:         riskv1.NewMainServiceClient(grpcConn),
	}, nil
}

func (s *Server) GetSignal(ctx context.Context, req *metav1.GetOptions) (*riskv1.Signal, error) {
	return s.c.GetSignal(ctx, req)
}

func (s *Server) ListSignal(ctx context.Context, req *riskv1.ListSignalOptions) (*riskv1.SignalList, error) {
	return s.c.ListSignal(ctx, req)
}

func (s *Server) GetSignalSummary(ctx context.Context, req *riskv1.GetSignalSummaryRequest) (*riskv1.GetSignalSummaryResponse, error) {
	return s.c.GetSignalSummary(ctx, req)
}

func (s *Server) GetStatus(ctx context.Context, req *riskv1.GetStatusRequest) (*riskv1.GetStatusResponse, error) {
	return s.c.GetStatus(ctx, req)
}
