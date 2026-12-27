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
	"github.com/octelium/octelium/cluster/common/celengine"
	oc "github.com/octelium/octelium/cluster/common/octeliumc"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"google.golang.org/grpc"
)

type Server struct {
	octeliumC octeliumc.ClientInterface
	riskv1.UnimplementedMainServiceServer

	c         riskv1.MainServiceClient
	celEngine *celengine.CELEngine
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

	celEngine, err := celengine.New(ctx, &celengine.Opts{})
	if err != nil {
		return nil, err
	}

	return &Server{
		octeliumC: octeliumC,
		c:         riskv1.NewMainServiceClient(grpcConn),
		celEngine: celEngine,
	}, nil
}

func (s *Server) GetDetection(ctx context.Context, req *metav1.GetOptions) (*riskv1.Detection, error) {
	return s.c.GetDetection(ctx, req)
}

func (s *Server) ListDetection(ctx context.Context, req *riskv1.ListDetectionOptions) (*riskv1.DetectionList, error) {
	return s.c.ListDetection(ctx, req)
}

func (s *Server) ListDetectionEvent(ctx context.Context, req *riskv1.ListDetectionEventOptions) (*riskv1.EventList, error) {
	return s.c.ListDetectionEvent(ctx, req)
}

func (s *Server) TriageDetection(ctx context.Context, req *riskv1.TriageDetectionRequest) (*riskv1.TriageDetectionResponse, error) {
	return s.c.TriageDetection(ctx, req)
}

func (s *Server) CreateDetectionComment(ctx context.Context, req *riskv1.CreateDetectionCommentRequest) (*riskv1.DetectionActivity, error) {
	return s.c.CreateDetectionComment(ctx, req)
}

func (s *Server) ListDetectionActivity(ctx context.Context, req *riskv1.ListDetectionActivityOptions) (*riskv1.DetectionActivityList, error) {
	return s.c.ListDetectionActivity(ctx, req)
}

func (s *Server) CreateDetection(ctx context.Context, req *riskv1.CreateDetectionRequest) (*riskv1.Detection, error) {
	return s.c.CreateDetection(ctx, req)
}

func (s *Server) GetEntityRisk(ctx context.Context, req *riskv1.GetEntityRiskRequest) (*riskv1.EntityRisk, error) {
	return s.c.GetEntityRisk(ctx, req)
}

func (s *Server) ListEntityRisk(ctx context.Context, req *riskv1.ListEntityRiskOptions) (*riskv1.EntityRiskList, error) {
	return s.c.ListEntityRisk(ctx, req)
}

func (s *Server) GetStatus(ctx context.Context, req *riskv1.GetStatusRequest) (*riskv1.GetStatusResponse, error) {
	return s.c.GetStatus(ctx, req)
}
