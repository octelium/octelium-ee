// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (ts *riskTestServer) createPolicy(t *testing.T, spec *riskv1.ResponsePolicy_Spec) *riskv1.ResponsePolicy {
	t.Helper()

	ret, err := ts.srv.octeliumC.RiskC().CreateResponsePolicy(ts.ctx, &riskv1.ResponsePolicy{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   spec,
		Status: &riskv1.ResponsePolicy_Status{},
	})
	require.Nil(t, err)

	return ret
}

func (ts *riskTestServer) updateClusterConfig(t *testing.T, response *riskv1.ClusterConfig_Spec_Response) {
	t.Helper()

	cc, err := ts.srv.octeliumC.RiskC().GetClusterConfig(ts.ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)
	cc.Spec.Response = response
	_, err = ts.srv.octeliumC.RiskC().UpdateClusterConfig(ts.ctx, cc)
	require.Nil(t, err)
}

func (ts *riskTestServer) listActions(t *testing.T, policy *riskv1.ResponsePolicy) []*riskv1.ResponseAction {
	t.Helper()

	itemList, err := ts.srv.octeliumC.RiskC().ListResponseAction(ts.ctx, &rmetav1.ListOptions{})
	require.Nil(t, err)

	var ret []*riskv1.ResponseAction
	for _, item := range itemList.Items {
		if item.Status.ResponsePolicyRef.GetUid() == policy.Metadata.Uid {
			ret = append(ret, item)
		}
	}

	return ret
}

func (ts *riskTestServer) respond(t *testing.T, now time.Time) {
	t.Helper()

	ts.srv.mu.Lock()
	ts.srv.usersSynced = true
	ts.srv.mu.Unlock()

	require.Nil(t, ts.srv.respond(ts.ctx, now))
}

func (ts *riskTestServer) insertActive(t *testing.T, rule *riskv1.DetectionRule,
	usr *corev1.User, sess *corev1.Session, now time.Time) *detection {
	t.Helper()

	arg := &testDetection{
		rule:     rule,
		userUID:  usr.Metadata.Uid,
		userName: usr.Metadata.Name,
		at:       now.Add(-time.Minute),
		now:      now,
	}
	if sess != nil {
		arg.sessUID, arg.sessName = sess.Metadata.Uid, sess.Metadata.Name
	}

	return ts.insertDetection(t, arg)
}

func newRestrictEffect() *riskv1.ResponseAction_Spec_Effect {
	return &riskv1.ResponseAction_Spec_Effect{
		Type: &riskv1.ResponseAction_Spec_Effect_RestrictAccess_{
			RestrictAccess: &riskv1.ResponseAction_Spec_Effect_RestrictAccess{AllServices: true},
		},
	}
}

func newRevokeEffect() *riskv1.ResponseAction_Spec_Effect {
	return &riskv1.ResponseAction_Spec_Effect{
		Type: &riskv1.ResponseAction_Spec_Effect_RevokeSessions_{
			RevokeSessions: &riskv1.ResponseAction_Spec_Effect_RevokeSessions{},
		},
	}
}

func newResponseRuleSpec() *riskv1.DetectionRule_Spec {
	spec := newFailureThresholdSpec(3)
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER}
	return spec
}

func getSkipReasons(det *detection) []riskv1.Detection_Status_Response_SkipReason {
	var ret []riskv1.Detection_Status_Response_SkipReason
	for _, response := range det.item.Status.Responses {
		ret = append(ret, response.SkipReason)
	}

	return ret
}

func TestRespond(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	usr := ts.createUser(t)
	other := ts.createUser(t)

	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:      riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
		Condition: policySeverity(riskv1.Severity_HIGH),
		Target:    riskv1.EntityRisk_USER,
		Effects:   []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect(), newRevokeEffect()},
	})
	unmatched := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:      riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Condition: policyUser(other.Metadata.Uid),
		Target:    riskv1.EntityRisk_USER,
		Effects:   []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
	})

	now := time.Now().UTC().Add(time.Second).Truncate(time.Microsecond)
	det := ts.insertActive(t, rule, usr, nil, now)
	uid := det.item.Metadata.Uid

	state, err := ts.srv.getResponseState(ts.ctx, ts.srv.db)
	require.Nil(t, err)
	assert.Equal(t, uint32(1), state.PendingCount)
	assert.Equal(t, now, state.OldestPendingAt.AsTime())

	ts.respond(t, now)

	actions := ts.listActions(t, policy)
	require.Len(t, actions, 2)
	assert.Len(t, ts.listActions(t, unmatched), 0)

	byName := make(map[string]*riskv1.ResponseAction)
	for _, action := range actions {
		byName[action.Metadata.Name] = action
		assert.Equal(t, riskv1.ResponseAction_Status_PENDING_APPROVAL, action.Status.State)
		assert.Equal(t, now.Add(approvalTimeout), action.Status.ApprovalExpiresAt.AsTime())
		assert.Equal(t, usr.Metadata.Uid, action.Spec.EntityRef.Uid)
		assert.Equal(t, usr.Metadata.Uid, action.Status.UserRef.Uid)
		assert.Equal(t, uid, action.Spec.DetectionRef.Uid)
		assert.Equal(t, policy.Metadata.ResourceVersion, action.Status.ResponsePolicyRef.ResourceVersion)
		assert.Equal(t, det.item.Status.DetectionRuleRef.Uid, action.Status.DetectionRuleRef.Uid)
		assert.Equal(t, det.item.Status.Severity, action.Status.Severity)
		assert.True(t, strings.HasPrefix(action.Metadata.Name, policy.Metadata.Name+"-"))
	}
	restrictName := getActionName(policy.Metadata.Name, uid, policy.Metadata.Uid, riskutils.EffectKindRestrictAccess)
	require.Contains(t, byName, restrictName)
	assert.NotNil(t, byName[restrictName].Spec.Effect.GetRestrictAccess())

	row := ts.getRow(t, uid)
	assert.Equal(t, now, row.respondedAt)
	assert.Equal(t, now, row.dispatchedAt)
	require.Len(t, row.item.Status.Responses, 1)
	response := row.item.Status.Responses[0]
	assert.Equal(t, policy.Metadata.Uid, response.ResponsePolicyRef.Uid)
	assert.Equal(t, riskv1.Detection_Status_Response_SKIP_REASON_UNSET, response.SkipReason)
	require.Len(t, response.ResponseActionRefs, 2)
	for _, ref := range response.ResponseActionRefs {
		assert.Equal(t, byName[ref.Name].Metadata.Uid, ref.Uid)
	}
	require.Len(t, row.actions, 2)
	for _, action := range row.actions {
		assert.Equal(t, byName[action.Metadata.Name].Metadata.Uid, action.Metadata.Uid)
	}

	state, err = ts.srv.getResponseState(ts.ctx, ts.srv.db)
	require.Nil(t, err)
	assert.Equal(t, uint32(0), state.PendingCount)
	assert.Nil(t, state.OldestPendingAt)

	version := row.item.Metadata.ResourceVersion
	ts.respond(t, now.Add(time.Minute))
	assert.Len(t, ts.listActions(t, policy), 2)
	assert.Equal(t, version, ts.getRow(t, uid).item.Metadata.ResourceVersion)

	det = ts.insertActive(t, rule, other, nil, now)
	ts.respond(t, now)
	assert.Len(t, ts.listActions(t, unmatched), 1)
	assert.Equal(t, riskv1.ResponseAction_Status_SIMULATED, ts.listActions(t, unmatched)[0].Status.State)
	assert.Nil(t, ts.listActions(t, unmatched)[0].Status.ApprovalExpiresAt)
	assert.Len(t, ts.getRow(t, det.item.Metadata.Uid).item.Status.Responses, 2)
}

func TestRespondSkips(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	usr := ts.createUser(t, "admins")
	sess := ts.createSession(t, usr)

	early := ts.insertActive(t, rule, usr, nil, time.Now().UTC().Add(-time.Second))

	sessionPolicy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:      riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
		Condition: policySeverity(riskv1.Severity_HIGH),
		Target:    riskv1.EntityRisk_SESSION,
		Effects:   []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
	})

	now := time.Now().UTC().Add(time.Second)
	noSession := ts.insertActive(t, rule, usr, nil, now)
	withSession := ts.insertActive(t, rule, usr, sess, now)
	ts.respond(t, now)

	assert.Len(t, ts.getRow(t, early.item.Metadata.Uid).item.Status.Responses, 0)
	assert.False(t, ts.getRow(t, early.item.Metadata.Uid).respondedAt.IsZero())
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{riskv1.Detection_Status_Response_NO_TARGET},
		getSkipReasons(ts.getRow(t, noSession.item.Metadata.Uid)))
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{riskv1.Detection_Status_Response_SKIP_REASON_UNSET},
		getSkipReasons(ts.getRow(t, withSession.item.Metadata.Uid)))
	actions := ts.listActions(t, sessionPolicy)
	require.Len(t, actions, 1)
	assert.Equal(t, sess.Metadata.Uid, actions[0].Spec.EntityRef.Uid)

	ts.updateClusterConfig(t, &riskv1.ClusterConfig_Spec_Response{
		ProtectedGroupRefs: []*metav1.ObjectReference{{Name: "admins"}},
	})
	protected := ts.insertActive(t, rule, usr, sess, now)
	ts.respond(t, now)
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{riskv1.Detection_Status_Response_PROTECTED},
		getSkipReasons(ts.getRow(t, protected.item.Metadata.Uid)))

	ts.updateClusterConfig(t, &riskv1.ClusterConfig_Spec_Response{IsDisabled: true})
	disabled := ts.insertActive(t, rule, usr, sess, now)
	ts.respond(t, now)
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{riskv1.Detection_Status_Response_DISABLED},
		getSkipReasons(ts.getRow(t, disabled.item.Metadata.Uid)))
	assert.Len(t, ts.listActions(t, sessionPolicy), 1)

	ts.updateClusterConfig(t, &riskv1.ClusterConfig_Spec_Response{})

	closed := ts.insertActive(t, rule, usr, sess, now)
	closed.snapshot(now)
	closed.item.Status.Triage.Status = riskv1.Detection_Status_Triage_CLOSED
	closed.item.Status.Triage.Verdict = riskv1.Detection_Status_Triage_FALSE_POSITIVE
	closed.item.Status.ClosedAt = pbutils.Timestamp(now)
	ts.saveRows(t, []*detection{closed}, now)

	old := ts.insertActive(t, rule, usr, sess, now.Add(-2*time.Hour))
	expired := ts.insertDetection(t, &testDetection{
		rule: rule, userUID: usr.Metadata.Uid, userName: usr.Metadata.Name,
		at: now.Add(-48 * time.Hour), now: now,
	})

	ts.respond(t, now)
	for _, det := range []*detection{closed, old, expired} {
		row := ts.getRow(t, det.item.Metadata.Uid)
		assert.Len(t, row.item.Status.Responses, 0)
	}
	assert.Nil(t, ts.getRow(t, expired.item.Metadata.Uid).item.Status.ActiveAt)
	assert.Len(t, ts.listActions(t, sessionPolicy), 1)
}

func TestRespondModes(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	usr := ts.createUser(t)

	automatic := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:              riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Condition:         policyRule(rule.Metadata.Uid),
		Target:            riskv1.EntityRisk_USER,
		Effects:           []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
		MaxActionsPerHour: 2,
	})

	now := time.Now().UTC().Add(time.Second)
	for range 3 {
		ts.insertActive(t, rule, usr, nil, now)
	}
	ts.respond(t, now)

	actions := ts.listActions(t, automatic)
	require.Len(t, actions, 2)
	for _, action := range actions {
		assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, action.Status.State)
		assert.Nil(t, action.Status.ApprovalExpiresAt)
	}

	var skips []riskv1.Detection_Status_Response_SkipReason
	for _, row := range ts.getDetections(t, rule.Metadata.Uid) {
		skips = append(skips, getSkipReasons(row)...)
	}
	assert.ElementsMatch(t, []riskv1.Detection_Status_Response_SkipReason{
		riskv1.Detection_Status_Response_SKIP_REASON_UNSET,
		riskv1.Detection_Status_Response_SKIP_REASON_UNSET,
		riskv1.Detection_Status_Response_RATE_LIMITED,
	}, skips)

	rule.Spec.Severity = riskv1.Severity_CRITICAL
	rule, err := ts.srv.octeliumC.RiskC().UpdateDetectionRule(ts.ctx, rule)
	require.Nil(t, err)

	other := ts.createUser(t)
	later := time.Now().UTC().Add(2 * time.Second)
	det := ts.insertActive(t, rule, other, nil, later)
	rc, err := ts.srv.getResponseCtx(ts.ctx, later)
	require.Nil(t, err)
	rc.counts = map[string]int{}
	dec, err := ts.srv.decide(ts.ctx, rc, det)
	require.Nil(t, err)
	require.Len(t, dec.actions, 1)
	assert.Equal(t, riskv1.ResponseAction_Status_PENDING_APPROVAL, dec.actions[0].Status.State)
	assert.NotNil(t, dec.actions[0].Status.ApprovalExpiresAt)

	invalid := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:      riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Condition: policySeverity(riskv1.Severity_LOW),
		Target:    riskv1.EntityRisk_USER,
		Effects:   []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
	})
	ts.respond(t, time.Now().UTC().Add(time.Second))
	assert.NotEmpty(t, ts.srv.getPolicyError(invalid.Metadata.Uid))
	assert.Len(t, ts.listActions(t, invalid), 0)
}

func TestRespondMatchError(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	usr := ts.createUser(t)

	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:      riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Condition: policyMatch(`ctx.detection.status.severity + 1`),
		Target:    riskv1.EntityRisk_USER,
		Effects:   []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
	})

	now := time.Now().UTC().Add(time.Second).Truncate(time.Microsecond)
	det := ts.insertActive(t, rule, usr, nil, now)
	ts.respond(t, now)

	assert.NotEmpty(t, ts.srv.getPolicyError(policy.Metadata.Uid))
	assert.Len(t, ts.getRow(t, det.item.Metadata.Uid).item.Status.Responses, 0)
	assert.False(t, ts.getRow(t, det.item.Metadata.Uid).respondedAt.IsZero())

	resp, err := ts.srv.getStatus(ts.ctx)
	require.Nil(t, err)
	require.Len(t, resp.ResponsePolicies, 1)
	assert.NotEmpty(t, resp.ResponsePolicies[0].LastError)
	require.NotNil(t, resp.ResponseState)
	assert.Equal(t, now, resp.ResponseState.LastRunAt.AsTime())
}

func TestDispatch(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	usr := ts.createUser(t)

	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:      riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
		Condition: policySeverity(riskv1.Severity_LOW),
		Target:    riskv1.EntityRisk_USER,
		Effects:   []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect(), newRevokeEffect()},
	})

	now := time.Now().UTC().Add(time.Second)

	decide := func(det *detection) *decision {
		rc, err := ts.srv.getResponseCtx(ts.ctx, now)
		require.Nil(t, err)
		rc.counts = map[string]int{}
		dec, err := ts.srv.decide(ts.ctx, rc, det)
		require.Nil(t, err)
		isWritten, err := ts.srv.saveDecision(ts.ctx, det, dec, now)
		require.Nil(t, err)
		require.True(t, isWritten)
		return dec
	}

	det := ts.insertActive(t, rule, usr, nil, now)
	dec := decide(det)
	require.Len(t, dec.actions, 2)

	row := ts.getRow(t, det.item.Metadata.Uid)
	assert.True(t, row.dispatchedAt.IsZero())
	assert.Len(t, row.actions, 2)

	existing, err := ts.srv.octeliumC.RiskC().CreateResponseAction(ts.ctx, pbutils.Clone(dec.actions[0]).(*riskv1.ResponseAction))
	require.Nil(t, err)

	conflict := pbutils.Clone(dec.actions[1]).(*riskv1.ResponseAction)
	conflict.Spec.Reason = "other"
	_, err = ts.srv.octeliumC.RiskC().CreateResponseAction(ts.ctx, conflict)
	require.Nil(t, err)

	ts.respond(t, now)

	row = ts.getRow(t, det.item.Metadata.Uid)
	assert.False(t, row.dispatchedAt.IsZero())
	assert.Len(t, ts.listActions(t, policy), 2)
	require.Len(t, row.item.Status.Responses, 1)
	refs := row.item.Status.Responses[0].ResponseActionRefs
	require.Len(t, refs, 2)
	assert.Equal(t, existing.Metadata.Uid, refs[0].Uid)
	assert.Empty(t, refs[1].Uid)
	assert.Contains(t, ts.srv.getPolicyError(policy.Metadata.Uid), dec.actions[1].Metadata.Name)

	det = ts.insertActive(t, rule, usr, nil, now)
	decide(det)
	ts.updateClusterConfig(t, &riskv1.ClusterConfig_Spec_Response{IsDisabled: true})
	ts.respond(t, now)

	row = ts.getRow(t, det.item.Metadata.Uid)
	assert.False(t, row.dispatchedAt.IsZero())
	assert.Len(t, row.actions, 0)
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{riskv1.Detection_Status_Response_DISABLED},
		getSkipReasons(row))
	assert.Len(t, row.item.Status.Responses[0].ResponseActionRefs, 0)
	assert.Len(t, ts.listActions(t, policy), 2)
}
