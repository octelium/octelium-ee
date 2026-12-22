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
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	apisrvcommon "github.com/octelium/octelium/cluster/apiserver/apiserver/common"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/serr"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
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

	if err := validateMatches(ctx, listConditionMatches(req.Spec.Condition)); err != nil {
		return nil, err
	}

	if err := s.resolveRefs(ctx, req.Spec, nil); err != nil {
		return nil, err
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

	if err := validateMatches(ctx, listConditionMatches(req.Spec.Condition)); err != nil {
		return nil, err
	}

	if err := s.resolveRefs(ctx, req.Spec, item.Spec); err != nil {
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

func (s *Server) CreateResponseAction(ctx context.Context, req *riskv1.ResponseAction) (*riskv1.ResponseAction, error) {
	if err := apivalidation.ValidateCommon(req, &apivalidation.ValidateCommonOpts{
		ValidateMetadataOpts: apivalidation.ValidateMetadataOpts{
			RequireName: true,
		},
	}); err != nil {
		return nil, err
	}

	if err := riskutils.ValidateResponseActionSpec(req.Spec); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	_, err := s.octeliumC.RiskC().GetResponseAction(ctx, apivalidation.ObjectToRGetOptions(req))
	if err == nil {
		return nil, grpcutils.AlreadyExists("The ResponseAction %s already exists", req.Metadata.Name)
	}
	if !grpcerr.IsNotFound(err) {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := s.resolveRefs(ctx, req.Spec, nil); err != nil {
		return nil, err
	}

	userRef := req.Spec.EntityRef
	if userRef.Kind == ucorev1.KindSession {
		sess, err := s.octeliumC.CoreC().GetSession(ctx, &rmetav1.GetOptions{Uid: userRef.Uid})
		if err != nil {
			return nil, serr.K8sNotFoundOrInternalWithErr(err)
		}
		userRef = sess.Status.UserRef
	}

	creatorRef, err := riskutils.GetActorUserRef(ctx, s.octeliumC.CoreC())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	item := &riskv1.ResponseAction{
		Metadata: apisrvcommon.MetadataFrom(req.Metadata),
		Spec:     req.Spec,
		Status: &riskv1.ResponseAction_Status{
			State:      riskv1.ResponseAction_Status_APPROVED,
			UserRef:    userRef,
			CreatorRef: creatorRef,
		},
	}

	if req.Spec.DetectionRef != nil {
		det, err := s.c.GetDetection(ctx, &metav1.GetOptions{Uid: req.Spec.DetectionRef.Uid})
		if err != nil {
			return nil, serr.InternalWithErr(err)
		}
		if det.Status.DetectionRuleRef != nil {
			item.Status.DetectionRuleRef = pbutils.Clone(det.Status.DetectionRuleRef).(*metav1.ObjectReference)
			item.Status.DetectionRuleRef.ResourceVersion = ""
		}
		item.Status.Severity = det.Status.Severity
	}

	item, err = s.octeliumC.RiskC().CreateResponseAction(ctx, item)
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return item, nil
}

func (s *Server) GetResponseAction(ctx context.Context, req *metav1.GetOptions) (*riskv1.ResponseAction, error) {
	if err := apivalidation.CheckGetOptions(req, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	item, err := s.octeliumC.RiskC().GetResponseAction(ctx, apivalidation.GetOptionsToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	return item, nil
}

func getRefFilter(name, field string, ref *metav1.ObjectReference, kind string) (*rmetav1.ListOptions_Filter, error) {
	if err := riskutils.ValidateRef(name, ref, kind); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	if ref.Uid != "" {
		return urscsrv.FilterFieldEQValStr(field+".uid", ref.Uid), nil
	}

	return urscsrv.FilterFieldEQValStr(field+".name", ref.Name), nil
}

func (s *Server) ListResponseAction(ctx context.Context, req *riskv1.ListResponseActionOptions) (*riskv1.ResponseActionList, error) {
	var filters []*rmetav1.ListOptions_Filter

	if req.State != riskv1.ResponseAction_Status_STATE_UNSET {
		if _, ok := riskv1.ResponseAction_Status_State_name[int32(req.State)]; !ok {
			return nil, grpcutils.InvalidArg("Invalid state: %d", req.State)
		}
		filters = append(filters, urscsrv.FilterFieldEQValStr("status.state", req.State.String()))
	}

	if req.UserRef != nil {
		filter, err := getRefFilter("userRef", "status.userRef", req.UserRef, ucorev1.KindUser)
		if err != nil {
			return nil, err
		}
		filters = append(filters, filter)
	}

	if req.ResponsePolicyRef != nil {
		filter, err := getRefFilter("responsePolicyRef", "status.responsePolicyRef",
			req.ResponsePolicyRef, uriskv1.KindResponsePolicy)
		if err != nil {
			return nil, err
		}
		filters = append(filters, filter)
	}

	if req.DetectionRef != nil {
		filter, err := getRefFilter("detectionRef", "spec.detectionRef",
			req.DetectionRef, uriskv1.KindDetection)
		if err != nil {
			return nil, err
		}
		filters = append(filters, filter)
	}

	itemList, err := s.octeliumC.RiskC().ListResponseAction(ctx, urscsrv.GetPublicListOptions(req, filters...))
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return itemList, nil
}

func (s *Server) checkPolicyAction(ctx context.Context, item *riskv1.ResponseAction) error {
	cc, err := s.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return serr.InternalWithErr(err)
	}
	if cc.Spec.GetResponse().GetIsDisabled() {
		return status.Error(codes.FailedPrecondition, "The ResponsePolicies are disabled in the ClusterConfig")
	}
	if enabledAt := cc.Status.GetResponseEnabledAt(); enabledAt != nil &&
		item.Metadata.CreatedAt.AsTime().Before(enabledAt.AsTime()) {
		return status.Error(codes.FailedPrecondition,
			"The ResponseAction was created before the ResponsePolicies were last enabled")
	}

	policyRef := item.Status.ResponsePolicyRef
	policy, err := s.octeliumC.RiskC().GetResponsePolicy(ctx, &rmetav1.GetOptions{Uid: policyRef.Uid})
	switch {
	case grpcerr.IsNotFound(err):
		return status.Error(codes.FailedPrecondition, "The ResponsePolicy no longer exists")
	case err != nil:
		return serr.InternalWithErr(err)
	case policy.Spec.IsDisabled:
		return status.Error(codes.FailedPrecondition, "The ResponsePolicy is disabled")
	case policy.Metadata.ResourceVersion != policyRef.ResourceVersion:
		return status.Error(codes.FailedPrecondition, "The ResponsePolicy has been updated")
	}

	if item.Spec.DetectionRef == nil {
		return nil
	}

	det, err := s.c.GetDetection(ctx, &metav1.GetOptions{Uid: item.Spec.DetectionRef.Uid})
	switch {
	case grpcerr.IsNotFound(err):
		return status.Error(codes.FailedPrecondition, "The Detection no longer exists")
	case err != nil:
		return serr.InternalWithErr(err)
	case det.Status.State != riskv1.Detection_Status_ACTIVE || det.Status.ClosedAt != nil:
		return status.Error(codes.FailedPrecondition, "The Detection is no longer ACTIVE")
	}

	return nil
}

func (s *Server) decideResponseAction(ctx context.Context, ref *metav1.ObjectReference, reason string,
	from riskv1.ResponseAction_Status_State, to riskv1.ResponseAction_Status_State) (*riskv1.ResponseAction, error) {
	if err := riskutils.ValidateRef("responseActionRef", ref, uriskv1.KindResponseAction); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}
	if ref.Uid == "" || ref.ResourceVersion == "" {
		return nil, grpcutils.InvalidArg("The uid and the resourceVersion of the ResponseAction must be set")
	}
	if err := riskutils.ValidateReason(reason, false); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	userRef, err := riskutils.GetActorUserRef(ctx, s.octeliumC.CoreC())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	if userRef == nil {
		return nil, status.Error(codes.PermissionDenied, "The decision requires an authenticated User")
	}

	item, err := s.octeliumC.RiskC().GetResponseAction(ctx, &rmetav1.GetOptions{Uid: ref.Uid})
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	if ref.Name != "" && ref.Name != item.Metadata.Name {
		return nil, grpcutils.InvalidArg("The uid and the name of the ResponseAction do not match")
	}

	if err := checkResourceVersion(&metav1.Metadata{ResourceVersion: ref.ResourceVersion}, item.Metadata); err != nil {
		return nil, err
	}

	if item.Status.State != from {
		return nil, grpcutils.InvalidArg("The ResponseAction must be in the %s state", from)
	}

	if to == riskv1.ResponseAction_Status_APPROVED {
		if item.Status.ApprovalExpiresAt == nil || !time.Now().Before(item.Status.ApprovalExpiresAt.AsTime()) {
			return nil, status.Error(codes.FailedPrecondition, "The approval of the ResponseAction has expired")
		}
		if item.Status.ResponsePolicyRef != nil {
			if err := s.checkPolicyAction(ctx, item); err != nil {
				return nil, err
			}
		}
	}

	decision := &riskv1.ResponseAction_Status_Decision{
		UserRef:   userRef,
		Reason:    reason,
		CreatedAt: pbutils.Now(),
	}

	item.Status.State = to
	if to == riskv1.ResponseAction_Status_REVERTING {
		item.Status.Reversion = decision
	} else {
		item.Status.Approval = decision
	}

	item, err = s.octeliumC.RiskC().UpdateResponseAction(ctx, item)
	if err != nil {
		return nil, serr.K8sInternal(err)
	}

	return item, nil
}

func (s *Server) ApproveResponseAction(ctx context.Context, req *riskv1.ApproveResponseActionRequest) (*riskv1.ResponseAction, error) {
	return s.decideResponseAction(ctx, req.ResponseActionRef, req.Reason,
		riskv1.ResponseAction_Status_PENDING_APPROVAL, riskv1.ResponseAction_Status_APPROVED)
}

func (s *Server) RejectResponseAction(ctx context.Context, req *riskv1.RejectResponseActionRequest) (*riskv1.ResponseAction, error) {
	return s.decideResponseAction(ctx, req.ResponseActionRef, req.Reason,
		riskv1.ResponseAction_Status_PENDING_APPROVAL, riskv1.ResponseAction_Status_REJECTED)
}

func (s *Server) RevertResponseAction(ctx context.Context, req *riskv1.RevertResponseActionRequest) (*riskv1.ResponseAction, error) {
	return s.decideResponseAction(ctx, req.ResponseActionRef, req.Reason,
		riskv1.ResponseAction_Status_APPLIED, riskv1.ResponseAction_Status_REVERTING)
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

	if err := s.resolveRefs(ctx, req.Spec, cc.Spec); err != nil {
		return nil, err
	}

	if cc.Spec.GetResponse().GetIsDisabled() && !req.Spec.GetResponse().GetIsDisabled() {
		if cc.Status == nil {
			cc.Status = &riskv1.ClusterConfig_Status{}
		}
		cc.Status.ResponseEnabledAt = pbutils.Now()
	}

	apisrvcommon.MetadataUpdate(cc.Metadata, req.Metadata)
	cc.Spec = req.Spec

	cc, err = s.octeliumC.RiskC().UpdateClusterConfig(ctx, cc)
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return cc, nil
}
