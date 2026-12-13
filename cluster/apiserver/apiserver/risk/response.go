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
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	apisrvcommon "github.com/octelium/octelium/cluster/apiserver/apiserver/common"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/serr"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func checkResourceVersion(req, cur *metav1.Metadata) error {
	if req.ResourceVersion != "" && req.ResourceVersion != cur.ResourceVersion {
		return status.Error(codes.FailedPrecondition,
			"The resource has changed. Get its latest version and try again")
	}

	return nil
}

func (s *Server) CreateResponsePolicy(ctx context.Context, req *riskv1.ResponsePolicy) (*riskv1.ResponsePolicy, error) {
	if err := apivalidation.ValidateCommon(req, &apivalidation.ValidateCommonOpts{
		ValidateMetadataOpts: apivalidation.ValidateMetadataOpts{
			RequireName: true,
		},
	}); err != nil {
		return nil, err
	}

	_, err := s.octeliumC.RiskC().GetResponsePolicy(ctx, apivalidation.ObjectToRGetOptions(req))
	if err == nil {
		return nil, grpcutils.AlreadyExists("The ResponsePolicy %s already exists", req.Metadata.Name)
	}
	if !grpcerr.IsNotFound(err) {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := riskutils.ValidateResponsePolicySpec(req.Spec); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	item := &riskv1.ResponsePolicy{
		Metadata: apisrvcommon.MetadataFrom(req.Metadata),
		Spec:     req.Spec,
		Status:   &riskv1.ResponsePolicy_Status{},
	}

	item, err = s.octeliumC.RiskC().CreateResponsePolicy(ctx, item)
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return item, nil
}

func (s *Server) GetResponsePolicy(ctx context.Context, req *metav1.GetOptions) (*riskv1.ResponsePolicy, error) {
	if err := apivalidation.CheckGetOptions(req, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	item, err := s.octeliumC.RiskC().GetResponsePolicy(ctx, apivalidation.GetOptionsToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	return item, nil
}

func (s *Server) ListResponsePolicy(ctx context.Context, req *riskv1.ListResponsePolicyOptions) (*riskv1.ResponsePolicyList, error) {
	itemList, err := s.octeliumC.RiskC().ListResponsePolicy(ctx, urscsrv.GetPublicListOptions(req))
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return itemList, nil
}

func (s *Server) DeleteResponsePolicy(ctx context.Context, req *metav1.DeleteOptions) (*metav1.OperationResult, error) {
	if err := apivalidation.CheckDeleteOptions(req, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	item, err := s.octeliumC.RiskC().GetResponsePolicy(ctx, apivalidation.DeleteOptionsToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	if err := apivalidation.CheckIsSystem(item); err != nil {
		return nil, err
	}

	_, err = s.octeliumC.RiskC().DeleteResponsePolicy(ctx, apivalidation.ObjectToRDeleteOptions(item))
	if err != nil {
		return nil, serr.K8sInternal(err)
	}

	return &metav1.OperationResult{}, nil
}

func (s *Server) UpdateResponsePolicy(ctx context.Context, req *riskv1.ResponsePolicy) (*riskv1.ResponsePolicy, error) {
	if err := apivalidation.ValidateCommon(req, &apivalidation.ValidateCommonOpts{
		ValidateMetadataOpts: apivalidation.ValidateMetadataOpts{
			RequireName: true,
		},
	}); err != nil {
		return nil, err
	}

	if err := riskutils.ValidateResponsePolicySpec(req.Spec); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	item, err := s.octeliumC.RiskC().GetResponsePolicy(ctx, apivalidation.ObjectToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	if err := apivalidation.CheckIsSystem(item); err != nil {
		return nil, err
	}

	if err := checkResourceVersion(req.Metadata, item.Metadata); err != nil {
		return nil, err
	}

	apisrvcommon.MetadataUpdate(item.Metadata, req.Metadata)
	item.Spec = req.Spec

	item, err = s.octeliumC.RiskC().UpdateResponsePolicy(ctx, item)
	if err != nil {
		return nil, serr.K8sInternal(err)
	}

	return item, nil
}

func (s *Server) CreateAction(ctx context.Context, req *riskv1.Action) (*riskv1.Action, error) {
	if err := apivalidation.ValidateCommon(req, &apivalidation.ValidateCommonOpts{
		ValidateMetadataOpts: apivalidation.ValidateMetadataOpts{
			RequireName: true,
		},
	}); err != nil {
		return nil, err
	}

	if err := riskutils.ValidateActionSpec(req.Spec, false); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	_, err := s.octeliumC.RiskC().GetAction(ctx, apivalidation.ObjectToRGetOptions(req))
	if err == nil {
		return nil, grpcutils.AlreadyExists("The Action %s already exists", req.Metadata.Name)
	}
	if !grpcerr.IsNotFound(err) {
		return nil, grpcutils.InternalWithErr(err)
	}

	item := &riskv1.Action{
		Metadata: apisrvcommon.MetadataFrom(req.Metadata),
		Spec:     req.Spec,
		Status: &riskv1.Action_Status{
			State: riskv1.Action_Status_APPROVED,
		},
	}

	if req.Spec.Session != "" {
		sess, err := s.octeliumC.CoreC().GetSession(ctx, &rmetav1.GetOptions{Name: req.Spec.Session})
		if err != nil {
			return nil, serr.K8sNotFoundOrInternalWithErr(err)
		}
		if req.Spec.User != "" && req.Spec.User != sess.Status.UserRef.GetName() {
			return nil, grpcutils.InvalidArg("The Session does not belong to the User")
		}
		item.Spec.User = sess.Status.UserRef.GetName()
		item.Status.SessionRef = umetav1.GetObjectReference(sess)
		item.Status.UserRef = sess.Status.UserRef
	} else {
		usr, err := s.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{Name: req.Spec.User})
		if err != nil {
			return nil, serr.K8sNotFoundOrInternalWithErr(err)
		}
		item.Status.UserRef = umetav1.GetObjectReference(usr)
	}

	item, err = s.octeliumC.RiskC().CreateAction(ctx, item)
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return item, nil
}

func (s *Server) GetAction(ctx context.Context, req *metav1.GetOptions) (*riskv1.Action, error) {
	if err := apivalidation.CheckGetOptions(req, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	item, err := s.octeliumC.RiskC().GetAction(ctx, apivalidation.GetOptionsToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	return item, nil
}

func (s *Server) ListAction(ctx context.Context, req *riskv1.ListActionOptions) (*riskv1.ActionList, error) {
	itemList, err := s.octeliumC.RiskC().ListAction(ctx, urscsrv.GetPublicListOptions(req))
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return itemList, nil
}

func (s *Server) setActionState(ctx context.Context, ref *metav1.ObjectReference, reason string,
	from riskv1.Action_Status_State, to riskv1.Action_Status_State) (*riskv1.Action, error) {
	if ref == nil || (ref.Uid == "" && ref.Name == "") {
		return nil, grpcutils.InvalidArg("Either the uid or the name of the Action must be set")
	}
	if err := riskutils.ValidateReason(reason, false); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	opts := &rmetav1.GetOptions{Uid: ref.Uid}
	if ref.Uid == "" {
		opts.Name = ref.Name
	}

	item, err := s.octeliumC.RiskC().GetAction(ctx, opts)
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	if ref.Name != "" && ref.Name != item.Metadata.Name {
		return nil, grpcutils.InvalidArg("The uid and the name of the Action do not match")
	}

	if item.Status.State != from {
		return nil, grpcutils.InvalidArg("The Action must be in the %s state", from)
	}

	if from == riskv1.Action_Status_PENDING_APPROVAL && to == riskv1.Action_Status_APPROVED &&
		(item.Status.ApprovalExpiresAt == nil || !time.Now().Before(item.Status.ApprovalExpiresAt.AsTime())) {
		return nil, status.Error(codes.FailedPrecondition, "The approval of the Action has expired")
	}

	item.Status.State = to
	if reason != "" {
		item.Status.Message = reason
	}

	item, err = s.octeliumC.RiskC().UpdateAction(ctx, item)
	if err != nil {
		return nil, serr.K8sInternal(err)
	}

	return item, nil
}

func (s *Server) ApproveAction(ctx context.Context, req *riskv1.ApproveActionRequest) (*riskv1.Action, error) {
	return s.setActionState(ctx, req.ActionRef, "",
		riskv1.Action_Status_PENDING_APPROVAL, riskv1.Action_Status_APPROVED)
}

func (s *Server) RejectAction(ctx context.Context, req *riskv1.RejectActionRequest) (*riskv1.Action, error) {
	return s.setActionState(ctx, req.ActionRef, req.Reason,
		riskv1.Action_Status_PENDING_APPROVAL, riskv1.Action_Status_REJECTED)
}

func (s *Server) RevertAction(ctx context.Context, req *riskv1.RevertActionRequest) (*riskv1.Action, error) {
	return s.setActionState(ctx, req.ActionRef, req.Reason,
		riskv1.Action_Status_APPLIED, riskv1.Action_Status_REVERTING)
}

func (s *Server) GetCase(ctx context.Context, req *metav1.GetOptions) (*riskv1.Case, error) {
	if err := apivalidation.CheckGetOptions(req, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	item, err := s.octeliumC.RiskC().GetCase(ctx, apivalidation.GetOptionsToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	return item, nil
}

func (s *Server) ListCase(ctx context.Context, req *riskv1.ListCaseOptions) (*riskv1.CaseList, error) {
	itemList, err := s.octeliumC.RiskC().ListCase(ctx, urscsrv.GetPublicListOptions(req))
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return itemList, nil
}

func (s *Server) AcknowledgeCase(ctx context.Context, req *riskv1.AcknowledgeCaseRequest) (*riskv1.Case, error) {
	return s.c.AcknowledgeCase(ctx, req)
}

func (s *Server) ResolveCase(ctx context.Context, req *riskv1.ResolveCaseRequest) (*riskv1.Case, error) {
	return s.c.ResolveCase(ctx, req)
}

func (s *Server) ReopenCase(ctx context.Context, req *riskv1.ReopenCaseRequest) (*riskv1.Case, error) {
	return s.c.ReopenCase(ctx, req)
}

func (s *Server) DismissSignal(ctx context.Context, req *riskv1.DismissSignalRequest) (*riskv1.Signal, error) {
	return s.c.DismissSignal(ctx, req)
}

func (s *Server) GetEntityRisk(ctx context.Context, req *riskv1.GetEntityRiskRequest) (*riskv1.EntityRisk, error) {
	return s.c.GetEntityRisk(ctx, req)
}

func (s *Server) ListEntityRisk(ctx context.Context, req *riskv1.ListEntityRiskOptions) (*riskv1.EntityRiskList, error) {
	return s.c.ListEntityRisk(ctx, req)
}

func (s *Server) SetEntityRisk(ctx context.Context, req *riskv1.SetEntityRiskRequest) (*riskv1.EntityRisk, error) {
	return s.c.SetEntityRisk(ctx, req)
}

func (s *Server) ClearEntityRisk(ctx context.Context, req *riskv1.ClearEntityRiskRequest) (*riskv1.EntityRisk, error) {
	return s.c.ClearEntityRisk(ctx, req)
}

func (s *Server) GetClusterConfig(ctx context.Context, req *riskv1.GetClusterConfigRequest) (*riskv1.ClusterConfig, error) {
	cc, err := s.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return cc, nil
}

func (s *Server) UpdateClusterConfig(ctx context.Context, req *riskv1.ClusterConfig) (*riskv1.ClusterConfig, error) {
	if err := apivalidation.ValidateCommon(req, &apivalidation.ValidateCommonOpts{
		ValidateMetadataOpts: apivalidation.ValidateMetadataOpts{
			RequireName: true,
		},
	}); err != nil {
		return nil, err
	}

	if req.Metadata.Name != "default" {
		return nil, grpcutils.InvalidArg("The ClusterConfig name must be default")
	}

	if err := riskutils.ValidateClusterConfigSpec(req.Spec); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	cc, err := s.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	if err := checkResourceVersion(req.Metadata, cc.Metadata); err != nil {
		return nil, err
	}

	apisrvcommon.MetadataUpdate(cc.Metadata, req.Metadata)
	cc.Spec = req.Spec

	cc, err = s.octeliumC.RiskC().UpdateClusterConfig(ctx, cc)
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return cc, nil
}
