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

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	apisrvcommon "github.com/octelium/octelium/cluster/apiserver/apiserver/common"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/serr"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
)

func (s *Server) CreateDetectionRule(ctx context.Context, req *riskv1.DetectionRule) (*riskv1.DetectionRule, error) {
	if err := apivalidation.ValidateCommon(req, &apivalidation.ValidateCommonOpts{
		ValidateMetadataOpts: apivalidation.ValidateMetadataOpts{
			RequireName: true,
		},
	}); err != nil {
		return nil, err
	}

	_, err := s.octeliumC.RiskC().GetDetectionRule(ctx, apivalidation.ObjectToRGetOptions(req))
	if err == nil {
		return nil, grpcutils.AlreadyExists("The DetectionRule %s already exists", req.Metadata.Name)
	}
	if !grpcerr.IsNotFound(err) {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := riskutils.ValidateDetectionRuleSpec(req.Spec); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	if err := s.validateMatches(ctx, riskutils.GetMatches(req.Spec), ruleMatchInput); err != nil {
		return nil, err
	}

	if err := s.resolveRefs(ctx, req.Spec, nil); err != nil {
		return nil, err
	}

	item := &riskv1.DetectionRule{
		Metadata: apisrvcommon.MetadataFrom(req.Metadata),
		Spec:     req.Spec,
		Status:   newRuleStatus(),
	}

	item, err = s.octeliumC.RiskC().CreateDetectionRule(ctx, item)
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return item, nil
}

func newRuleStatus() *riskv1.DetectionRule_Status {
	now := pbutils.Now()

	return &riskv1.DetectionRule_Status{
		Revision:      uuid.NewString(),
		RevisedAt:     now,
		SpecUpdatedAt: now,
	}
}

func isRuleSpecUpdated(old, new *riskv1.DetectionRule_Spec) bool {
	old = pbutils.Clone(old).(*riskv1.DetectionRule_Spec)
	old.Exceptions = new.Exceptions

	return !pbutils.IsEqual(old, new)
}

func isRuleRevised(old, new *riskv1.DetectionRule_Spec) (bool, error) {
	if old.IsDisabled && !new.IsDisabled {
		return true, nil
	}

	oldHash, err := riskutils.GetLogicHash(old)
	if err != nil {
		return false, err
	}

	newHash, err := riskutils.GetLogicHash(new)
	if err != nil {
		return false, err
	}

	return oldHash != newHash, nil
}

func (s *Server) GetDetectionRule(ctx context.Context, req *metav1.GetOptions) (*riskv1.DetectionRule, error) {
	if err := apivalidation.CheckGetOptions(req, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	item, err := s.octeliumC.RiskC().GetDetectionRule(ctx, apivalidation.GetOptionsToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	return item, nil
}

func (s *Server) ListDetectionRule(ctx context.Context, req *riskv1.ListDetectionRuleOptions) (*riskv1.DetectionRuleList, error) {
	itemList, err := s.octeliumC.RiskC().ListDetectionRule(ctx, urscsrv.GetPublicListOptions(req))
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return itemList, nil
}

func (s *Server) DeleteDetectionRule(ctx context.Context, req *metav1.DeleteOptions) (*metav1.OperationResult, error) {
	if err := apivalidation.CheckDeleteOptions(req, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	item, err := s.octeliumC.RiskC().GetDetectionRule(ctx, apivalidation.DeleteOptionsToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	if err := apivalidation.CheckIsSystem(item); err != nil {
		return nil, err
	}

	_, err = s.octeliumC.RiskC().DeleteDetectionRule(ctx, apivalidation.ObjectToRDeleteOptions(item))
	if err != nil {
		return nil, serr.K8sInternal(err)
	}

	return &metav1.OperationResult{}, nil
}

func (s *Server) UpdateDetectionRule(ctx context.Context, req *riskv1.DetectionRule) (*riskv1.DetectionRule, error) {
	if err := apivalidation.ValidateCommon(req, &apivalidation.ValidateCommonOpts{
		ValidateMetadataOpts: apivalidation.ValidateMetadataOpts{
			RequireName: true,
		},
	}); err != nil {
		return nil, err
	}

	if err := riskutils.ValidateDetectionRuleSpec(req.Spec); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	if err := s.validateMatches(ctx, riskutils.GetMatches(req.Spec), ruleMatchInput); err != nil {
		return nil, err
	}

	item, err := s.octeliumC.RiskC().GetDetectionRule(ctx, apivalidation.ObjectToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	if err := apivalidation.CheckIsSystem(item); err != nil {
		return nil, err
	}

	if err := checkResourceVersion(req.Metadata, item.Metadata); err != nil {
		return nil, err
	}

	if err := s.resolveRefs(ctx, req.Spec, item.Spec); err != nil {
		return nil, err
	}

	isRevised, err := isRuleRevised(item.Spec, req.Spec)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	isSpecUpdated := isRuleSpecUpdated(item.Spec, req.Spec)

	apisrvcommon.MetadataUpdate(item.Metadata, req.Metadata)
	item.Spec = req.Spec
	if item.Status == nil {
		item.Status = &riskv1.DetectionRule_Status{}
	}
	switch {
	case isRevised:
		item.Status = newRuleStatus()
	case isSpecUpdated:
		item.Status.SpecUpdatedAt = pbutils.Now()
	}

	item, err = s.octeliumC.RiskC().UpdateDetectionRule(ctx, item)
	if err != nil {
		return nil, serr.K8sInternal(err)
	}

	return item, nil
}

func (s *Server) ListDetectionRuleTemplate(ctx context.Context, req *riskv1.ListDetectionRuleTemplateOptions) (*riskv1.DetectionRuleTemplateList, error) {
	items := riskutils.GetTemplates()

	return &riskv1.DetectionRuleTemplateList{
		ApiVersion: uriskv1.APIVersion,
		Kind:       "DetectionRuleTemplateList",
		Items:      items,
		ListResponseMeta: &metav1.ListResponseMeta{
			TotalCount:   uint32(len(items)),
			ItemsPerPage: uint32(len(items)),
		},
	}, nil
}

func (s *Server) PreviewDetectionRule(ctx context.Context, req *riskv1.PreviewDetectionRuleRequest) (*riskv1.PreviewDetectionRuleResponse, error) {
	if err := riskutils.ValidateDetectionRuleSpec(req.Spec); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	if err := s.validateMatches(ctx, riskutils.GetMatches(req.Spec), ruleMatchInput); err != nil {
		return nil, err
	}

	if err := s.resolveRefs(ctx, req.Spec, nil); err != nil {
		return nil, err
	}

	return s.c.PreviewDetectionRule(ctx, req)
}
