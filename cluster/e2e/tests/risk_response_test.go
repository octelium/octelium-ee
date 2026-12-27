//go:build e2e

package tests

import (
	"context"
	"testing"
	"time"

	eeharness "github.com/octelium/octelium-ee/cluster/e2e/harness"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func riskPolicy(rule *riskv1.DetectionRule, mode riskv1.ResponsePolicy_Spec_Mode,
	effects ...*riskv1.ResponseAction_Spec_Effect) *riskv1.ResponsePolicy_Spec {
	return &riskv1.ResponsePolicy_Spec{
		Mode: mode, Target: riskv1.EntityRisk_USER, Effects: effects,
		Condition: &riskv1.ResponsePolicy_Spec_Condition{
			Type: &riskv1.ResponsePolicy_Spec_Condition_DetectionRuleRef{
				DetectionRuleRef: &metav1.ObjectReference{Name: rule.Metadata.Name},
			},
		},
	}
}

func (h *riskCluster) createPolicy(t *testing.T, spec *riskv1.ResponsePolicy_Spec) *riskv1.ResponsePolicy {
	t.Helper()
	policy, err := h.risk.CreateResponsePolicy(t.Context(), &riskv1.ResponsePolicy{
		Metadata: &metav1.Metadata{Name: h.Name()}, Spec: spec,
	})
	require.Nil(t, err)
	t.Cleanup(func() {
		ctx, cancel := h.Ctx(t)
		defer cancel()
		_, err := h.risk.DeleteResponsePolicy(ctx, &metav1.DeleteOptions{Uid: policy.Metadata.Uid})
		if !grpcerr.IsNotFound(err) {
			require.Nil(t, err)
		}
	})
	return policy
}

func (h *riskCluster) waitResponse(t *testing.T, det *riskv1.Detection, policy *riskv1.ResponsePolicy,
	index int) *riskv1.Detection_Status_Response {
	t.Helper()
	var result *riskv1.Detection_Status_Response
	h.Eventually(t, "the Detection to record the response of "+policy.Metadata.Name, eeharness.SyncBudget, func(ctx context.Context) error {
		cur, err := h.risk.GetDetection(ctx, &metav1.GetOptions{Uid: det.Metadata.Uid})
		if err != nil {
			return err
		}
		var n int
		for _, item := range cur.Status.Responses {
			if item.ResponsePolicyRef.GetUid() != policy.Metadata.Uid {
				continue
			}
			if n < index {
				n++
				continue
			}
			for _, ref := range item.ResponseActionRefs {
				if ref.Uid == "" {
					return errors.Errorf("the ResponseAction %s has not been dispatched", ref.Name)
				}
			}
			result = item
			return nil
		}
		return errors.Errorf("got responses %v", cur.Status.Responses)
	})
	require.Equal(t, policy.Metadata.ResourceVersion, result.ResponsePolicyRef.ResourceVersion)
	return result
}

func (h *riskCluster) response(t *testing.T, det *riskv1.Detection, policy *riskv1.ResponsePolicy,
	want riskv1.Detection_Status_Response_SkipReason) []*metav1.ObjectReference {
	t.Helper()
	result := h.waitResponse(t, det, policy, 0)
	require.Equal(t, want, result.SkipReason)
	if want == riskv1.Detection_Status_Response_SKIP_REASON_UNSET {
		require.Len(t, result.ResponseActionRefs, len(policy.Spec.Effects))
	} else if want != riskv1.Detection_Status_Response_ALREADY_RESPONDED {
		require.Empty(t, result.ResponseActionRefs)
	}
	return result.ResponseActionRefs
}

func (h *riskCluster) policyAction(t *testing.T, det *riskv1.Detection, policy *riskv1.ResponsePolicy,
	state riskv1.ResponseAction_Status_State) *riskv1.ResponseAction {
	t.Helper()
	refs := h.response(t, det, policy, riskv1.Detection_Status_Response_SKIP_REASON_UNSET)
	require.Len(t, refs, 1)
	action := h.waitAction(t, refs[0].Uid, state)
	require.Equal(t, det.Metadata.Uid, action.Spec.DetectionRef.GetUid())
	require.Equal(t, det.Status.DetectionRuleRef.Uid, action.Status.DetectionRuleRef.GetUid())
	require.Equal(t, det.Status.UserRef.Uid, action.Status.UserRef.GetUid())
	require.Equal(t, policy.Metadata.Uid, action.Status.ResponsePolicyRef.GetUid())
	require.Equal(t, policy.Metadata.ResourceVersion, action.Status.ResponsePolicyRef.ResourceVersion)
	require.Nil(t, action.Status.CreatorRef)
	if state == riskv1.ResponseAction_Status_PENDING_APPROVAL {
		require.True(t, action.Status.ApprovalExpiresAt.AsTime().After(time.Now()))
	}
	return action
}

func testRiskResponsePolicies(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	svc := h.NewPublicService(t, "default")
	trigger := h.NewPublicService(t, "default")
	usr := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{InlinePolicies: eeharness.ServicePolicy("allow", svc)})
	token, session := h.session(t, usr)
	first := h.ServiceClient(svc, token)
	second := h.Probe(t, usr, svc)
	h.WaitAllowed(t, first)
	second.MustBeAllowed(t)
	condition := riskAll(riskUser(usr), riskService(trigger), riskOutcome(riskv1.Event_DENIED))
	spec := riskThreshold(condition, 1)
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SESSION}
	spec.Risk.Target = riskv1.EntityRisk_SESSION
	rule := h.createRule(t, spec)
	auto := riskPolicy(rule, riskv1.ResponsePolicy_Spec_AUTOMATIC, riskRestrict(svc))
	auto.Target = riskv1.EntityRisk_SESSION
	auto.Condition = &riskv1.ResponsePolicy_Spec_Condition{Type: &riskv1.ResponsePolicy_Spec_Condition_All_{
		All: &riskv1.ResponsePolicy_Spec_Condition_All{Of: []*riskv1.ResponsePolicy_Spec_Condition{
			auto.Condition,
			{Type: &riskv1.ResponsePolicy_Spec_Condition_MinConfidence{MinConfidence: 80}},
			{Type: &riskv1.ResponsePolicy_Spec_Condition_Match{Match: `ctx.detection.status.matchCount >= 2 && ctx.user.spec.type == "WORKLOAD"`}},
		}},
	}}
	automatic := h.createPolicy(t, auto)
	report := h.createPolicy(t, riskPolicy(rule, riskv1.ResponsePolicy_Spec_REPORT_ONLY, riskRevoke()))
	review := h.createPolicy(t, riskPolicy(rule, riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL, riskRestrict(svc)))
	stale := h.createRule(t, riskThreshold(condition, 1))
	downgraded := h.createPolicy(t, riskPolicy(stale, riskv1.ResponsePolicy_Spec_AUTOMATIC, riskRevoke()))
	stale.Spec.Confidence = 95
	modified, err := h.risk.UpdateDetectionRule(t.Context(), stale)
	require.Nil(t, err)
	require.Equal(t, stale.Status.Revision, modified.Status.Revision)
	require.True(t, modified.Status.SpecUpdatedAt.AsTime().After(stale.Status.SpecUpdatedAt.AsTime()))

	excluded := h.CreateWorkloadUser(t, nil)
	rule.Spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{{
		Condition: riskUser(excluded), Reason: "Approved inventory collection",
	}}
	updated, err := h.risk.UpdateDetectionRule(t.Context(), rule)
	require.Nil(t, err)
	require.Equal(t, rule.Status.Revision, updated.Status.Revision)
	require.Equal(t, rule.Status.SpecUpdatedAt.AsTime(), updated.Status.SpecUpdatedAt.AsTime())
	h.waitRules(t, time.Time{}, updated, modified)
	sensor := h.ServiceClient(trigger, token)
	h.WaitDenied(t, sensor)
	h.WaitDenied(t, sensor)
	h.waitRules(t, time.Now(), updated, modified)
	det := h.oneDetection(t, updated)
	h.published(t, session, 65, corev1.RiskState_HIGH)
	applied := h.policyAction(t, det, automatic, riskv1.ResponseAction_Status_APPLIED)
	require.Equal(t, session.Uid, applied.Spec.EntityRef.Uid)
	require.Nil(t, applied.Status.Approval)
	simulated := h.policyAction(t, det, report, riskv1.ResponseAction_Status_SIMULATED)
	require.Nil(t, simulated.Status.StartedAt)
	pending := h.policyAction(t, det, review, riskv1.ResponseAction_Status_PENDING_APPROVAL)
	changed := h.policyAction(t, h.oneDetection(t, modified), downgraded, riskv1.ResponseAction_Status_PENDING_APPROVAL)
	h.WaitDenied(t, first)
	second.MustBeAllowed(t)

	rejected, err := h.risk.RejectResponseAction(t.Context(), &riskv1.RejectResponseActionRequest{
		ResponseActionRef: umetav1.GetObjectReference(changed), Reason: "The revised rule needs review",
	})
	require.Nil(t, err)
	require.Equal(t, riskv1.ResponseAction_Status_REJECTED, rejected.Status.State)
	require.NotEmpty(t, rejected.Status.Approval.GetUserRef().GetUid())
	_, err = h.risk.ApproveResponseAction(t.Context(), &riskv1.ApproveResponseActionRequest{ResponseActionRef: umetav1.GetObjectReference(changed)})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	h.revert(t, applied)
	h.WaitAllowed(t, first)
	second.MustBeAllowed(t)

	reason := "The second credential was also exposed"
	approved, err := h.risk.ApproveResponseAction(t.Context(), &riskv1.ApproveResponseActionRequest{
		ResponseActionRef: umetav1.GetObjectReference(pending), Reason: reason,
	})
	require.Nil(t, err)
	full := h.waitAction(t, approved.Metadata.Uid, riskv1.ResponseAction_Status_APPLIED)
	require.Equal(t, usr.Metadata.Uid, full.Spec.EntityRef.Uid)
	require.Equal(t, reason, full.Status.Approval.GetReason())
	require.NotEmpty(t, full.Status.Approval.UserRef.GetUid())
	h.WaitDenied(t, first)
	second.MustBeDenied(t)
	h.closeDetections(t, det)
	h.clear(t, session)
	second.MustBeDenied(t)
	h.revert(t, full)
	h.WaitAllowed(t, first)
	second.MustBeAllowed(t)
	h.Eventually(t, "the reverted action to link the Detection and approver", eeharness.IngestionBudget, func(ctx context.Context) error {
		list, err := h.visibility.ListResponseAction(ctx, &vriskv1.ListResponseActionOptions{
			DetectionRef: umetav1.GetObjectReference(det), ResponsePolicyRef: umetav1.GetObjectReference(review),
			ApproverRef: full.Status.Approval.UserRef, WasApplied: true, Target: riskv1.EntityRisk_USER,
			State: riskv1.ResponseAction_Status_REVERTED, EffectType: vriskv1.EffectType_RESTRICT_ACCESS,
		})
		if err != nil {
			return err
		}
		if len(list.Items) != 1 || list.Items[0].Metadata.Uid != full.Metadata.Uid {
			return errors.Errorf("got %d actions for %s", len(list.Items), det.Metadata.Name)
		}
		return nil
	})
}

func testRiskResponseCancellation(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	svc := h.NewPublicService(t, "default")
	usr := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{InlinePolicies: eeharness.ServicePolicy("allow", svc)})
	probe := h.Probe(t, usr, svc)
	cfg := h.config(t)
	rule := h.createRule(t, riskThreshold(riskAll(riskService(svc), riskUser(usr), riskOutcome(riskv1.Event_ALLOWED)), 1))
	create := func() *riskv1.ResponsePolicy {
		return h.createPolicy(t, riskPolicy(rule, riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL, riskRevoke()))
	}
	edited, deleted, disabled, closed := create(), create(), create(), create()
	noTarget := riskPolicy(rule, riskv1.ResponsePolicy_Spec_REPORT_ONLY, riskRevoke())
	noTarget.Target = riskv1.EntityRisk_SESSION
	missing := h.createPolicy(t, noTarget)
	h.waitRules(t, time.Time{}, rule)
	probe.MustBeAllowed(t)
	h.waitRules(t, time.Now(), rule)
	det := h.oneDetection(t, rule)
	h.response(t, det, missing, riskv1.Detection_Status_Response_NO_TARGET)
	var pending []*riskv1.ResponseAction
	for _, policy := range []*riskv1.ResponsePolicy{edited, deleted, disabled, closed} {
		pending = append(pending, h.policyAction(t, det, policy, riskv1.ResponseAction_Status_PENDING_APPROVAL))
	}

	restore := h.StopEnterprise(t, "nocturne")
	cannotApprove := func(action *riskv1.ResponseAction) {
		t.Helper()
		_, err := h.risk.ApproveResponseAction(t.Context(), &riskv1.ApproveResponseActionRequest{
			ResponseActionRef: umetav1.GetObjectReference(action),
		})
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
	}
	edited.Spec.MaxActionsPerHour = 5
	_, err := h.risk.UpdateResponsePolicy(t.Context(), edited)
	require.Nil(t, err)
	cannotApprove(pending[0])
	_, err = h.risk.DeleteResponsePolicy(t.Context(), &metav1.DeleteOptions{Uid: deleted.Metadata.Uid})
	require.Nil(t, err)
	cannotApprove(pending[1])
	disabled.Spec.IsDisabled = true
	_, err = h.risk.UpdateResponsePolicy(t.Context(), disabled)
	require.Nil(t, err)
	cannotApprove(pending[2])
	h.closeDetections(t, det)
	cannotApprove(pending[3])
	restore()
	for _, item := range pending {
		cur := h.waitAction(t, item.Metadata.Uid, riskv1.ResponseAction_Status_CANCELLED)
		assert.Nil(t, cur.Status.StartedAt)
		assert.NotEmpty(t, cur.Status.Message)
	}
	cfg.Spec.Response = &riskv1.ClusterConfig_Spec_Response{IsDisabled: true}
	cfg = h.updateConfig(t, cfg)
	probe.MustBeAllowed(t)
	h.waitRules(t, time.Now(), rule)
	items := h.detections(t, rule)
	require.Len(t, items, 2)
	next := items[0]
	if next.Metadata.Uid == det.Metadata.Uid {
		next = items[1]
	}
	require.Equal(t, riskv1.Detection_Status_ACTIVE, next.Status.State)
	h.response(t, next, closed, riskv1.Detection_Status_Response_DISABLED)
	cfg.Spec.Response.IsDisabled = false
	cfg = h.updateConfig(t, cfg)
	require.NotNil(t, cfg.Status.ResponseEnabledAt)
	probe.MustBeAllowed(t)
	h.waitRules(t, time.Now(), rule)
	response := h.waitResponse(t, next, closed, 1)
	require.Equal(t, riskv1.Detection_Status_Response_SKIP_REASON_UNSET, response.SkipReason)
	require.Len(t, response.ResponseActionRefs, 1)
	last := h.waitAction(t, response.ResponseActionRefs[0].Uid, riskv1.ResponseAction_Status_PENDING_APPROVAL)
	restore = h.StopEnterprise(t, "nocturne")
	cfg.Spec.Response.IsDisabled = true
	cfg = h.updateConfig(t, cfg)
	cannotApprove(last)
	cfg.Spec.Response.IsDisabled = false
	h.updateConfig(t, cfg)
	cannotApprove(last)
	restore()
	h.waitAction(t, last.Metadata.Uid, riskv1.ResponseAction_Status_CANCELLED)
	probe.MustBeAllowed(t)
}

func testRiskResponseLimits(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	svc := h.NewPublicService(t, "default")
	newUser := func() *corev1.User {
		return h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{InlinePolicies: eeharness.ServicePolicy("allow", svc)})
	}
	worker, other, emergency := newUser(), newUser(), newUser()
	cfg := h.config(t)
	cfg.Spec.Response = &riskv1.ClusterConfig_Spec_Response{
		ProtectedUserRefs: []*metav1.ObjectReference{{Name: emergency.Metadata.Name}},
	}
	h.updateConfig(t, cfg)
	spec := riskThreshold(riskAll(riskService(svc), riskOutcome(riskv1.Event_ALLOWED)), 1)
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SESSION}
	rule := h.createRule(t, spec)
	review := riskPolicy(rule, riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL, riskRestrict(svc), riskRevoke())
	review.MaxActionsPerHour = 3
	policy := h.createPolicy(t, review)
	h.waitRules(t, time.Time{}, rule)
	first := h.Probe(t, worker, svc)
	first.MustBeAllowed(t)
	h.waitRules(t, time.Now(), rule)
	det := h.oneDetection(t, rule)
	refs := h.response(t, det, policy, riskv1.Detection_Status_Response_SKIP_REASON_UNSET)
	var uids []string
	for _, ref := range refs {
		action := h.waitAction(t, ref.Uid, riskv1.ResponseAction_Status_PENDING_APPROVAL)
		require.Equal(t, worker.Metadata.Uid, action.Spec.EntityRef.Uid)
		require.Equal(t, det.Metadata.Uid, action.Spec.DetectionRef.Uid)
		uids = append(uids, ref.Uid)
	}

	h.Probe(t, worker, svc).MustBeAllowed(t)
	h.Probe(t, other, svc).MustBeAllowed(t)
	h.Probe(t, emergency, svc).MustBeAllowed(t)
	h.waitRules(t, time.Now(), rule)
	items := h.detections(t, rule)
	require.Len(t, items, 4)
	var users []string
	for _, item := range items {
		if item.Metadata.Uid == det.Metadata.Uid {
			continue
		}
		uid := item.Status.UserRef.GetUid()
		users = append(users, uid)
		switch uid {
		case worker.Metadata.Uid:
			require.NotEqual(t, det.Status.SessionRef.GetUid(), item.Status.SessionRef.GetUid())
			previous := h.response(t, item, policy, riskv1.Detection_Status_Response_ALREADY_RESPONDED)
			var got []string
			for _, ref := range previous {
				got = append(got, ref.Uid)
			}
			require.ElementsMatch(t, uids, got)
		case other.Metadata.Uid:
			h.response(t, item, policy, riskv1.Detection_Status_Response_RATE_LIMITED)
		case emergency.Metadata.Uid:
			h.response(t, item, policy, riskv1.Detection_Status_Response_PROTECTED)
		}
	}
	require.ElementsMatch(t, []string{worker.Metadata.Uid, other.Metadata.Uid, emergency.Metadata.Uid}, users)
	h.Eventually(t, "rscstore to count only the first pair of actions", eeharness.IngestionBudget, func(ctx context.Context) error {
		summary, err := h.visibility.GetResponseActionSummary(ctx, &vriskv1.GetResponseActionSummaryRequest{
			ResponsePolicyRef: umetav1.GetObjectReference(policy),
		})
		if err != nil {
			return err
		}
		if summary.TotalNumber != 2 || summary.TotalPendingApproval != 2 || summary.TotalUser != 1 ||
			summary.TotalRestrictAccess != 1 || summary.TotalRevokeSessions != 1 || summary.TotalWasApplied != 0 {
			return errors.Errorf("unexpected ResponseAction summary: %v", summary)
		}
		return nil
	})
	first.MustBeAllowed(t)
	h.closeDetections(t, items...)
	for _, uid := range uids {
		h.waitAction(t, uid, riskv1.ResponseAction_Status_CANCELLED)
	}
}
