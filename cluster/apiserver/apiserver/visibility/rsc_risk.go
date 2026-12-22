// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package visibility

import (
	"context"

	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
)

func (s *ServerResourceRisk) GetDetectionRuleSummary(ctx context.Context, req *vriskv1.GetDetectionRuleSummaryRequest) (*vriskv1.GetDetectionRuleSummaryResponse, error) {
	return s.riskC.GetDetectionRuleSummary(ctx, req)
}

func (s *ServerResourceRisk) GetDetectionSummary(ctx context.Context, req *vriskv1.GetDetectionSummaryRequest) (*vriskv1.GetDetectionSummaryResponse, error) {
	return s.detectionC.GetDetectionSummary(ctx, req)
}

func (s *ServerResourceRisk) GetEntityRiskSummary(ctx context.Context, req *vriskv1.GetEntityRiskSummaryRequest) (*vriskv1.GetEntityRiskSummaryResponse, error) {
	return s.detectionC.GetEntityRiskSummary(ctx, req)
}

func (s *ServerResourceRisk) GetResponsePolicySummary(ctx context.Context, req *vriskv1.GetResponsePolicySummaryRequest) (*vriskv1.GetResponsePolicySummaryResponse, error) {
	return s.riskC.GetResponsePolicySummary(ctx, req)
}

func (s *ServerResourceRisk) GetResponseActionSummary(ctx context.Context, req *vriskv1.GetResponseActionSummaryRequest) (*vriskv1.GetResponseActionSummaryResponse, error) {
	return s.riskC.GetResponseActionSummary(ctx, req)
}

func (s *ServerResourceRisk) ListDetectionRule(ctx context.Context, req *vriskv1.ListDetectionRuleOptions) (*riskv1.DetectionRuleList, error) {
	return s.riskC.ListDetectionRule(ctx, req)
}

func (s *ServerResourceRisk) ListDetection(ctx context.Context, req *vriskv1.ListDetectionOptions) (*riskv1.DetectionList, error) {
	return s.detectionC.ListDetection(ctx, req)
}

func (s *ServerResourceRisk) ListEntityRisk(ctx context.Context, req *vriskv1.ListEntityRiskOptions) (*riskv1.EntityRiskList, error) {
	return s.detectionC.ListEntityRisk(ctx, req)
}

func (s *ServerResourceRisk) ListResponsePolicy(ctx context.Context, req *vriskv1.ListResponsePolicyOptions) (*riskv1.ResponsePolicyList, error) {
	return s.riskC.ListResponsePolicy(ctx, req)
}

func (s *ServerResourceRisk) ListResponseAction(ctx context.Context, req *vriskv1.ListResponseActionOptions) (*riskv1.ResponseActionList, error) {
	return s.riskC.ListResponseAction(ctx, req)
}

func (s *ServerResourceRisk) GetDetectionDataPoint(ctx context.Context, req *vriskv1.GetDetectionDataPointRequest) (*vriskv1.GetDataPointResponse, error) {
	return s.detectionC.GetDetectionDataPoint(ctx, req)
}

func (s *ServerResourceRisk) ListDetectionTop(ctx context.Context, req *vriskv1.ListDetectionTopRequest) (*vriskv1.ListDetectionTopResponse, error) {
	return s.detectionC.ListDetectionTop(ctx, req)
}

func (s *ServerResourceRisk) GetResponseActionDataPoint(ctx context.Context, req *vriskv1.GetResponseActionDataPointRequest) (*vriskv1.GetDataPointResponse, error) {
	return s.riskC.GetResponseActionDataPoint(ctx, req)
}

func (s *ServerResourceRisk) ListResponseActionTop(ctx context.Context, req *vriskv1.ListResponseActionTopRequest) (*vriskv1.ListResponseActionTopResponse, error) {
	return s.riskC.ListResponseActionTop(ctx, req)
}
