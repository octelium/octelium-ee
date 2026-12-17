// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/apis/rsc/rriskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/common/rgx"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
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

func (ts *riskTestServer) updatePolicy(t *testing.T, policy *riskv1.ResponsePolicy) *riskv1.ResponsePolicy {
	t.Helper()

	ret, err := ts.srv.octeliumC.RiskC().UpdateResponsePolicy(ts.ctx, policy)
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

func (ts *riskTestServer) completeActions(t *testing.T, policy *riskv1.ResponsePolicy) {
	t.Helper()

	for _, action := range ts.listActions(t, policy) {
		action.Status.State = riskv1.ResponseAction_Status_COMPLETED
		_, err := ts.srv.octeliumC.RiskC().UpdateResponseAction(ts.ctx, action)
		require.Nil(t, err)
	}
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

func newRiskLevelTrigger(kind riskv1.EntityRisk_Kind, level corev1.RiskState_Level) *riskv1.ResponsePolicy_Spec_Trigger {
	return &riskv1.ResponsePolicy_Spec_Trigger{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_{
			RiskLevel: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel{
				Kind:     kind,
				MinLevel: level,
			},
		},
	}
}

func newFilterTrigger(filter *riskv1.ResponsePolicy_Spec_Trigger_Filter) *riskv1.ResponsePolicy_Spec_Trigger {
	return &riskv1.ResponsePolicy_Spec_Trigger{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Detection_{
			Detection: &riskv1.ResponsePolicy_Spec_Trigger_Detection{
				Filter: filter,
			},
		},
	}
}

func newDetectionTrigger(severity riskv1.Severity, rules ...*riskv1.DetectionRule) *riskv1.ResponsePolicy_Spec_Trigger {
	if len(rules) == 0 {
		return newFilterTrigger(triggerSeverity(severity))
	}

	var refs []*riskv1.ResponsePolicy_Spec_Trigger_Filter
	for _, rule := range rules {
		refs = append(refs, triggerRule(rule))
	}

	return newFilterTrigger(triggerAll(triggerSeverity(severity), triggerAny(refs...)))
}

func triggerAll(of ...*riskv1.ResponsePolicy_Spec_Trigger_Filter) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_All_{
			All: &riskv1.ResponsePolicy_Spec_Trigger_Filter_All{Of: of},
		},
	}
}

func triggerAny(of ...*riskv1.ResponsePolicy_Spec_Trigger_Filter) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_Any_{
			Any: &riskv1.ResponsePolicy_Spec_Trigger_Filter_Any{Of: of},
		},
	}
}

func triggerNot(f *riskv1.ResponsePolicy_Spec_Trigger_Filter) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_Not{Not: f},
	}
}

func triggerRule(rule *riskv1.DetectionRule) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_DetectionRuleRef{
			DetectionRuleRef: umetav1.GetObjectReference(rule),
		},
	}
}

func triggerSeverity(severity riskv1.Severity) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_MinSeverity{MinSeverity: severity},
	}
}

func triggerUser(usr *corev1.User) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_UserRef{
			UserRef: umetav1.GetObjectReference(usr),
		},
	}
}

func triggerUserType(typ corev1.User_Spec_Type) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_UserType{UserType: typ},
	}
}

func triggerGroup(name string) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_GroupRef{
			GroupRef: &metav1.ObjectReference{Name: name},
		},
	}
}

func triggerMatch(match string) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_Match{Match: match},
	}
}

func TestResponses(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	rule := ts.createRule(t, riskv1.EntityRisk_SESSION)
	userRule := ts.createRule(t, riskv1.EntityRisk_USER)
	usr := ts.createUser(t)
	sess := ts.createSession(t, usr)
	require.Nil(t, ts.srv.syncUsers(ctx))

	userPolicy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Trigger: newRiskLevelTrigger(riskv1.EntityRisk_USER, corev1.RiskState_MEDIUM),
		Target:  riskv1.EntityRisk_USER,
		Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect(), newRevokeEffect()},
	})
	sessPolicy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
		Trigger: newRiskLevelTrigger(riskv1.EntityRisk_SESSION, corev1.RiskState_HIGH),
		Target:  riskv1.EntityRisk_SESSION,
		Effects: []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
	})

	ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_LOW, usr: usr, sess: sess, at: now})
	ts.insertDetection(t, &testDetection{rule: userRule, severity: riskv1.Severity_LOW, usr: usr, sess: sess, at: now})
	require.Nil(t, ts.srv.syncResponses(ctx, now))
	assert.Len(t, ts.listActions(t, userPolicy), 0)
	assert.Len(t, ts.listActions(t, sessPolicy), 0)

	refs := []*metav1.ObjectReference{
		ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: usr, sess: sess, at: now}),
		ts.insertDetection(t, &testDetection{rule: userRule, severity: riskv1.Severity_HIGH, usr: usr, sess: sess, at: now}),
	}
	for i := range 3 {
		require.Nil(t, ts.srv.syncResponses(ctx, now.Add(time.Duration(i)*time.Second)))
	}

	actions := ts.listActions(t, userPolicy)
	require.Len(t, actions, 2)
	for _, action := range actions {
		assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, action.Status.State)
		assert.Equal(t, "User", action.Spec.EntityRef.Kind)
		assert.Equal(t, usr.Metadata.Uid, action.Spec.EntityRef.Uid)
		assert.Equal(t, usr.Metadata.Uid, action.Status.UserRef.Uid)
		assert.Len(t, action.Spec.DetectionRefs, 2)
		assert.Equal(t, refs[1].Uid, action.Spec.DetectionRefs[0].Uid)
		assert.NotEmpty(t, action.Spec.Reason)
		assert.Nil(t, action.Status.ApprovalExpiresAt)
	}

	actions = ts.listActions(t, sessPolicy)
	require.Len(t, actions, 1)
	assert.Equal(t, riskv1.ResponseAction_Status_PENDING_APPROVAL, actions[0].Status.State)
	assert.Equal(t, "Session", actions[0].Spec.EntityRef.Kind)
	assert.Equal(t, sess.Metadata.Uid, actions[0].Spec.EntityRef.Uid)
	assert.Equal(t, usr.Metadata.Uid, actions[0].Status.UserRef.Uid)
	assert.NotNil(t, actions[0].Status.ApprovalExpiresAt)

	ts.review(t, riskv1.Detection_Status_Review_FALSE_POSITIVE, refs...)
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(4*time.Second)))

	for _, r := range []*riskv1.DetectionRule{rule, userRule} {
		ts.insertDetection(t, &testDetection{rule: r, severity: riskv1.Severity_HIGH, usr: usr, sess: sess, at: now})
	}
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(5*time.Second)))
	assert.Len(t, ts.listActions(t, userPolicy), 2)
	assert.Len(t, ts.listActions(t, sessPolicy), 1)

	ts.completeActions(t, userPolicy)
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(6*time.Second)))
	assert.Len(t, ts.listActions(t, userPolicy), 2)

	_, err := ts.srv.setRiskOverride(ctx, &riskv1.SetRiskOverrideRequest{
		EntityRef: umetav1.GetObjectReference(usr),
		Level:     corev1.RiskState_LOW,
		Reason:    "handled",
	}, now.Add(7*time.Second))
	require.Nil(t, err)
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(7*time.Second)))
	ts.insertDetection(t, &testDetection{
		rule: userRule, severity: riskv1.Severity_MEDIUM, usr: usr, sess: sess, at: now.Add(8 * time.Second),
	})
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(8*time.Second)))
	assert.Len(t, ts.listActions(t, userPolicy), 4)
}

func TestResponseProtected(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	rule := ts.createRule(t, riskv1.EntityRisk_USER)
	group, err := ts.srv.octeliumC.CoreC().CreateGroup(ctx, &corev1.Group{
		Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
		Spec:     &corev1.Group_Spec{},
		Status:   &corev1.Group_Status{},
	})
	require.Nil(t, err)

	usr, member, other := ts.createUser(t), ts.createUser(t, group.Metadata.Name), ts.createUser(t)

	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Trigger: newRiskLevelTrigger(riskv1.EntityRisk_USER, corev1.RiskState_HIGH),
		Target:  riskv1.EntityRisk_USER,
		Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect()},
	})

	for _, u := range []*corev1.User{usr, member, other} {
		ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: u, at: now})
	}

	require.Nil(t, ts.srv.syncResponses(ctx, now))
	assert.Len(t, ts.listActions(t, policy), 0)

	require.Nil(t, ts.srv.syncUsers(ctx))
	ts.updateClusterConfig(t, &riskv1.ClusterConfig_Spec_Response{IsDisabled: true})
	require.Nil(t, ts.srv.syncResponses(ctx, now))
	assert.Len(t, ts.listActions(t, policy), 0)

	ts.updateClusterConfig(t, &riskv1.ClusterConfig_Spec_Response{
		ProtectedUserRefs:  []*metav1.ObjectReference{umetav1.GetObjectReference(usr)},
		ProtectedGroupRefs: []*metav1.ObjectReference{umetav1.GetObjectReference(group)},
	})
	require.Nil(t, ts.srv.syncResponses(ctx, now))
	actions := ts.listActions(t, policy)
	require.Len(t, actions, 1)
	assert.Equal(t, other.Metadata.Uid, actions[0].Spec.EntityRef.Uid)

	ts.updateClusterConfig(t, nil)
	require.Nil(t, ts.srv.syncResponses(ctx, now))
	assert.Len(t, ts.listActions(t, policy), 3)
}

func TestResponseRateLimit(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	rule := ts.createRule(t, riskv1.EntityRisk_USER)
	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:              riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Trigger:           newRiskLevelTrigger(riskv1.EntityRisk_USER, corev1.RiskState_HIGH),
		Target:            riskv1.EntityRisk_USER,
		Effects:           []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect(), newRevokeEffect()},
		MaxActionsPerHour: 3,
	})

	insertUsers := func(at time.Time) {
		for range 2 {
			ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: ts.createUser(t), at: at})
		}
		require.Nil(t, ts.srv.syncUsers(ctx))
		require.Nil(t, ts.srv.syncResponses(ctx, at))
	}
	countStates := func() map[riskv1.ResponseAction_Status_State]int {
		ret := make(map[riskv1.ResponseAction_Status_State]int)
		for _, action := range ts.listActions(t, policy) {
			ret[action.Status.State]++
		}
		return ret
	}

	insertUsers(now)
	assert.Equal(t, map[riskv1.ResponseAction_Status_State]int{
		riskv1.ResponseAction_Status_SIMULATED: 4,
	}, countStates())

	policy.Spec.Mode = riskv1.ResponsePolicy_Spec_AUTOMATIC
	policy = ts.updatePolicy(t, policy)

	insertUsers(now.Add(time.Second))
	assert.Equal(t, map[riskv1.ResponseAction_Status_State]int{
		riskv1.ResponseAction_Status_SIMULATED:        4,
		riskv1.ResponseAction_Status_APPROVED:         2,
		riskv1.ResponseAction_Status_PENDING_APPROVAL: 2,
	}, countStates())

	insertUsers(now.Add(2 * time.Hour))
	assert.Equal(t, map[riskv1.ResponseAction_Status_State]int{
		riskv1.ResponseAction_Status_SIMULATED:        4,
		riskv1.ResponseAction_Status_APPROVED:         4,
		riskv1.ResponseAction_Status_PENDING_APPROVAL: 4,
	}, countStates())
}

func TestResponseMatch(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx

	rule := ts.createRule(t, riskv1.EntityRisk_USER)
	contractor, employee := ts.createUser(t, "contractors"), ts.createUser(t)
	require.Nil(t, ts.srv.syncUsers(ctx))

	newUserTrigger := func(match string) *riskv1.ResponsePolicy_Spec_Trigger {
		ret := newRiskLevelTrigger(riskv1.EntityRisk_USER, corev1.RiskState_MEDIUM)
		ret.GetRiskLevel().Filter = triggerMatch(match)
		return ret
	}

	riskPolicy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode: riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Trigger: newUserTrigger(
			`"contractors" in ctx.user.spec.groups && ctx.entityRisk.level == "HIGH" && ctx.entityRisk.contributions.size() == 1`),
		Target:  riskv1.EntityRisk_USER,
		Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect()},
	})
	detectionPolicy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode: riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Trigger: newFilterTrigger(triggerMatch(
			fmt.Sprintf(`ctx.detection.status.severity == "HIGH" && ctx.session.status.userRef.name == "%s"`, employee.Metadata.Name))),
		Target:  riskv1.EntityRisk_SESSION,
		Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect()},
	})
	errorPolicy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Trigger: newUserTrigger(`ctx.user.(`),
		Target:  riskv1.EntityRisk_USER,
		Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect()},
	})

	now := time.Now().UTC()
	for _, usr := range []*corev1.User{contractor, employee} {
		ts.insertDetection(t, &testDetection{
			rule: rule, severity: riskv1.Severity_HIGH, usr: usr, sess: ts.createSession(t, usr), at: now,
		})
	}
	require.Nil(t, ts.srv.syncResponses(ctx, now))

	actions := ts.listActions(t, riskPolicy)
	require.Len(t, actions, 1)
	assert.Equal(t, contractor.Metadata.Uid, actions[0].Spec.EntityRef.Uid)

	actions = ts.listActions(t, detectionPolicy)
	require.Len(t, actions, 1)
	assert.Equal(t, employee.Metadata.Uid, actions[0].Status.UserRef.Uid)
	assert.Len(t, actions[0].Spec.DetectionRefs, 1)

	countEpisodes := func(policy *riskv1.ResponsePolicy) int {
		var ret int
		require.Nil(t, ts.srv.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM response_episode WHERE policy_uid = ?`, policy.Metadata.Uid).Scan(&ret))
		return ret
	}
	assert.Equal(t, 2, countEpisodes(riskPolicy))
	assert.Equal(t, 2, countEpisodes(detectionPolicy))
	assert.Equal(t, 0, countEpisodes(errorPolicy))
	assert.NotEmpty(t, ts.srv.getPolicyError(errorPolicy.Metadata.Uid))
	assert.Empty(t, ts.srv.getPolicyError(riskPolicy.Metadata.Uid))

	riskPolicy.Spec.Trigger = newUserTrigger(`ctx.user.metadata.name != ""`)
	riskPolicy = ts.updatePolicy(t, riskPolicy)
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(time.Second)))
	assert.Len(t, ts.listActions(t, riskPolicy), 2)
}

func TestDetectionTrigger(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx

	rule, otherRule := ts.createRule(t, riskv1.EntityRisk_USER), ts.createRule(t, riskv1.EntityRisk_USER)
	usr := ts.createUser(t)
	sess := ts.createSession(t, usr)
	require.Nil(t, ts.srv.syncUsers(ctx))

	before := time.Now().UTC().Add(-time.Minute)
	ts.insertDetection(t, &testDetection{rule: rule, usr: usr, severity: riskv1.Severity_HIGH, at: before})

	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Trigger: newDetectionTrigger(riskv1.Severity_HIGH, rule),
		Target:  riskv1.EntityRisk_USER,
		Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect()},
	})

	now := time.Now().UTC()
	require.Nil(t, ts.srv.syncResponses(ctx, now))
	assert.Len(t, ts.listActions(t, policy), 0)

	falsePositive := ts.insertDetection(t, &testDetection{rule: rule, usr: usr, severity: riskv1.Severity_HIGH, at: now})
	ts.review(t, riskv1.Detection_Status_Review_FALSE_POSITIVE, falsePositive)
	for _, arg := range []*testDetection{
		{rule: otherRule, usr: usr, severity: riskv1.Severity_HIGH, at: now},
		{rule: rule, usr: usr, severity: riskv1.Severity_MEDIUM, at: now},
		{rule: rule, severity: riskv1.Severity_HIGH, at: now},
		{rule: rule, usr: usr, severity: riskv1.Severity_HIGH, at: now, isPartial: true},
	} {
		ts.insertDetection(t, arg)
	}
	require.Nil(t, ts.srv.syncResponses(ctx, now))
	assert.Len(t, ts.listActions(t, policy), 0)

	ref := ts.insertDetection(t, &testDetection{rule: rule, usr: usr, sess: sess, severity: riskv1.Severity_HIGH, at: now})
	require.Nil(t, ts.srv.syncResponses(ctx, now))

	actions := ts.listActions(t, policy)
	require.Len(t, actions, 1)
	assert.Equal(t, usr.Metadata.Uid, actions[0].Spec.EntityRef.Uid)
	require.Len(t, actions[0].Spec.DetectionRefs, 1)
	assert.Equal(t, ref.Uid, actions[0].Spec.DetectionRefs[0].Uid)

	for i, isDisabled := range []bool{true, false} {
		policy.Spec.IsDisabled = isDisabled
		policy = ts.updatePolicy(t, policy)
		require.Nil(t, ts.srv.syncResponses(ctx, now.Add(time.Duration(i+1)*time.Second)))
	}
	assert.Len(t, ts.listActions(t, policy), 1)

	policy.Spec.Trigger = newDetectionTrigger(riskv1.Severity_MEDIUM, rule)
	policy = ts.updatePolicy(t, policy)
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(3*time.Second)))
	assert.Len(t, ts.listActions(t, policy), 2)

	require.Nil(t, ts.srv.cleanupRuleStates(ctx, map[string]bool{otherRule.Metadata.Uid: true}, now))
	ts.insertDetection(t, &testDetection{rule: rule, usr: usr, severity: riskv1.Severity_HIGH, at: now.Add(4 * time.Second)})
	ts.insertDetection(t, &testDetection{rule: otherRule, usr: usr, severity: riskv1.Severity_HIGH, at: now.Add(4 * time.Second)})
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(4*time.Second)))
	assert.Len(t, ts.listActions(t, policy), 2)
}

type failCreateRiskC struct {
	rriskv1.ResourceServiceClient
	userUID string
	isLost  bool
}

func (c *failCreateRiskC) CreateResponseAction(ctx context.Context,
	in *riskv1.ResponseAction, opts ...grpc.CallOption) (*riskv1.ResponseAction, error) {
	if in.Spec.EntityRef.Uid == c.userUID {
		if c.isLost {
			if _, err := c.ResourceServiceClient.CreateResponseAction(ctx, in, opts...); err != nil {
				return nil, err
			}
		}
		return nil, errors.New("create failed")
	}
	return c.ResourceServiceClient.CreateResponseAction(ctx, in, opts...)
}

type failCreateOcteliumC struct {
	octeliumc.ClientInterface
	riskC *failCreateRiskC
}

func (c *failCreateOcteliumC) RiskC() rriskv1.ResourceServiceClient {
	return c.riskC
}

func TestCreateActionsContinue(t *testing.T) {
	for _, isLost := range []bool{false, true} {
		t.Run(fmt.Sprintf("lost-%t", isLost), func(t *testing.T) {
			ts := newRiskTestServer(t)
			ctx := ts.ctx
			now := time.Now().UTC()

			rule := ts.createRule(t, riskv1.EntityRisk_USER)
			policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
				Mode:    riskv1.ResponsePolicy_Spec_AUTOMATIC,
				Trigger: newRiskLevelTrigger(riskv1.EntityRisk_USER, corev1.RiskState_HIGH),
				Target:  riskv1.EntityRisk_USER,
				Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect(), newRevokeEffect()},
			})

			failing, other := ts.createUser(t), ts.createUser(t)
			for _, usr := range []*corev1.User{failing, other} {
				ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: usr, at: now})
			}
			require.Nil(t, ts.srv.syncUsers(ctx))

			octeliumC := ts.srv.octeliumC
			ts.srv.octeliumC = &failCreateOcteliumC{
				ClientInterface: octeliumC,
				riskC: &failCreateRiskC{
					ResourceServiceClient: octeliumC.RiskC(),
					userUID:               failing.Metadata.Uid,
					isLost:                isLost,
				},
			}

			countActions := func(usr *corev1.User) int {
				var ret int
				for _, action := range ts.listActions(t, policy) {
					if action.Spec.EntityRef.Uid == usr.Metadata.Uid {
						ret++
					}
				}
				return ret
			}

			require.Nil(t, ts.srv.syncResponses(ctx, now))
			assert.Equal(t, 2, countActions(other))
			assert.NotEmpty(t, ts.srv.getPolicyError(policy.Metadata.Uid))

			ts.srv.octeliumC = octeliumC
			require.Nil(t, ts.srv.syncResponses(ctx, now.Add(time.Second)))
			assert.Equal(t, 2, countActions(failing))
			assert.Equal(t, 2, countActions(other))
			assert.Empty(t, ts.srv.getPolicyError(policy.Metadata.Uid))
		})
	}
}

func TestGetActionPrefix(t *testing.T) {
	for _, name := range []string{
		"a", strings.Repeat("a", 29), strings.Repeat("a", 28) + "-b", strings.Repeat("a", 30), strings.Repeat("a", 40),
	} {
		prefix := getActionPrefix(name)
		for idx := range 8 {
			assert.True(t, rgx.NameMain.MatchString(fmt.Sprintf("%s-%d", prefix, idx)), prefix)
		}
	}
}

func TestDetectionTriggerSession(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx

	usr := ts.createUser(t)
	require.Nil(t, ts.srv.syncUsers(ctx))

	userField := &riskv1.Detection_Status_FieldValue{Field: riskv1.Event_USER, Value: usr.Metadata.Name}
	threshold := &riskv1.Detection_Status_Threshold_{Threshold: &riskv1.Detection_Status_Threshold{Count: 3}}

	for _, itm := range []struct {
		name   string
		status *riskv1.Detection_Status
		count  int
	}{
		{
			name:   "threshold by user",
			status: &riskv1.Detection_Status{GroupBy: []*riskv1.Detection_Status_FieldValue{userField}, Type: threshold},
		},
		{
			name: "threshold by session",
			status: &riskv1.Detection_Status{
				GroupBy: []*riskv1.Detection_Status_FieldValue{userField, {Field: riskv1.Event_SESSION, Value: "sess"}},
				Type:    threshold,
			},
			count: 1,
		},
		{
			name: "sequence by user",
			status: &riskv1.Detection_Status{
				GroupBy: []*riskv1.Detection_Status_FieldValue{userField},
				Type:    &riskv1.Detection_Status_Sequence_{Sequence: &riskv1.Detection_Status_Sequence{FirstCount: 3}},
			},
			count: 1,
		},
	} {
		t.Run(itm.name, func(t *testing.T) {
			rule := ts.createRule(t, riskv1.EntityRisk_USER)
			sess := ts.createSession(t, usr)
			policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
				Mode:    riskv1.ResponsePolicy_Spec_AUTOMATIC,
				Trigger: newDetectionTrigger(riskv1.Severity_HIGH, rule),
				Target:  riskv1.EntityRisk_SESSION,
				Effects: []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
			})

			now := time.Now().UTC()
			ts.insertDetection(t, &testDetection{
				rule: rule, severity: riskv1.Severity_HIGH, usr: usr, sess: sess, at: now, status: itm.status,
			})
			require.Nil(t, ts.srv.syncResponses(ctx, now))

			actions := ts.listActions(t, policy)
			require.Len(t, actions, itm.count)
			for _, action := range actions {
				assert.Equal(t, sess.Metadata.Uid, action.Spec.EntityRef.Uid)
				assert.Equal(t, policy.Metadata.ResourceVersion, action.Status.ResponsePolicyRef.ResourceVersion)
			}
		})
	}
}

func TestResponseDeletedRule(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	riskC := ts.srv.octeliumC.RiskC()

	deleted, disabled, enabled := ts.createRule(t, riskv1.EntityRisk_USER),
		ts.createRule(t, riskv1.EntityRisk_USER), ts.createRule(t, riskv1.EntityRisk_USER)

	var policies []*riskv1.ResponsePolicy
	for _, trigger := range []*riskv1.ResponsePolicy_Spec_Trigger{
		newRiskLevelTrigger(riskv1.EntityRisk_USER, corev1.RiskState_HIGH),
		newDetectionTrigger(riskv1.Severity_HIGH),
	} {
		policies = append(policies, ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
			Mode:    riskv1.ResponsePolicy_Spec_AUTOMATIC,
			Trigger: trigger,
			Target:  riskv1.EntityRisk_USER,
			Effects: []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
		}))
	}

	now := time.Now().UTC()
	usr := ts.createUser(t)
	for _, itm := range []struct {
		rule *riskv1.DetectionRule
		usr  *corev1.User
	}{
		{rule: deleted, usr: ts.createUser(t)},
		{rule: disabled, usr: ts.createUser(t)},
		{rule: enabled, usr: usr},
	} {
		ts.insertDetection(t, &testDetection{rule: itm.rule, severity: riskv1.Severity_HIGH, usr: itm.usr, at: now})
	}
	require.Nil(t, ts.srv.syncUsers(ctx))

	_, err := riskC.DeleteDetectionRule(ctx, &rmetav1.DeleteOptions{Uid: deleted.Metadata.Uid})
	require.Nil(t, err)
	disabled, err = riskC.GetDetectionRule(ctx, &rmetav1.GetOptions{Uid: disabled.Metadata.Uid})
	require.Nil(t, err)
	disabled.Spec.IsDisabled = true
	_, err = riskC.UpdateDetectionRule(ctx, disabled)
	require.Nil(t, err)

	require.Nil(t, ts.srv.syncResponses(ctx, now))
	for _, policy := range policies {
		actions := ts.listActions(t, policy)
		require.Len(t, actions, 1)
		assert.Equal(t, usr.Metadata.Uid, actions[0].Spec.EntityRef.Uid)
	}
}

func TestResponseReservedEffects(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx

	rule := ts.createRule(t, riskv1.EntityRisk_USER)
	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:              riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Trigger:           newDetectionTrigger(riskv1.Severity_HIGH),
		Target:            riskv1.EntityRisk_USER,
		Effects:           []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect(), newRevokeEffect()},
		MaxActionsPerHour: 2,
	})

	usr := ts.createUser(t)
	require.Nil(t, ts.srv.syncUsers(ctx))

	restriction, err := ts.srv.octeliumC.RiskC().CreateResponseAction(ctx, &riskv1.ResponseAction{
		Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
		Spec: &riskv1.ResponseAction_Spec{
			EntityRef: umetav1.GetObjectReference(usr),
			Effect:    newRestrictEffect(),
		},
		Status: &riskv1.ResponseAction_Status{
			State:             riskv1.ResponseAction_Status_APPLIED,
			UserRef:           umetav1.GetObjectReference(usr),
			ResponsePolicyRef: getRiskRef("ResponsePolicy", policy.Metadata.Uid, policy.Metadata.Name),
		},
	})
	require.Nil(t, err)

	now := time.Now().UTC()
	ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: usr, at: now})
	detections, err := ts.srv.getTriggerDetections(ctx, []*riskv1.ResponsePolicy{policy}, now)
	require.Nil(t, err)
	items, err := ts.srv.getPolicyEntities(ctx, policy, detections, now)
	require.Nil(t, err)
	require.Len(t, items, 1)
	require.Nil(t, ts.srv.startEpisode(ctx, policy, getPolicyRevision(policy.Spec), items[0], now))

	restriction.Status.State = riskv1.ResponseAction_Status_COMPLETED
	_, err = ts.srv.octeliumC.RiskC().UpdateResponseAction(ctx, restriction)
	require.Nil(t, err)

	require.Nil(t, ts.srv.syncResponses(ctx, now))

	var created []*riskv1.ResponseAction
	for _, action := range ts.listActions(t, policy) {
		if action.Metadata.Uid != restriction.Metadata.Uid {
			created = append(created, action)
		}
	}
	require.Len(t, created, 1)
	assert.NotNil(t, created[0].Spec.Effect.GetRevokeSessions())
	assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, created[0].Status.State)
}

func TestResponseMatchExpiredRisk(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx

	rule := ts.createRule(t, riskv1.EntityRisk_USER)
	newPolicy := func(match string) *riskv1.ResponsePolicy {
		return ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
			Mode:    riskv1.ResponsePolicy_Spec_AUTOMATIC,
			Trigger: newFilterTrigger(triggerMatch(match)),
			Target:  riskv1.EntityRisk_USER,
			Effects: []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
		})
	}
	policies := []*riskv1.ResponsePolicy{
		newPolicy(`has(ctx.user.status.risk) && ctx.user.status.risk.level == "HIGH"`),
		newPolicy(`has(ctx.session.status.risk) && ctx.session.status.risk.level == "HIGH"`),
	}

	now := time.Now().UTC()
	usable, expired := ts.createUser(t), ts.createUser(t)
	for usr, expiresAt := range map[*corev1.User]time.Time{
		usable:  now.Add(time.Hour),
		expired: now.Add(-time.Hour),
	} {
		risk := &corev1.RiskState{
			Level:     corev1.RiskState_HIGH,
			ExpiresAt: pbutils.Timestamp(expiresAt),
		}
		sess := ts.createSession(t, usr)
		sess.Status.Risk = risk
		sess, err := ts.srv.octeliumC.CoreC().UpdateSession(ctx, sess)
		require.Nil(t, err)
		usr.Status.Risk = risk
		_, err = ts.srv.octeliumC.CoreC().UpdateUser(ctx, usr)
		require.Nil(t, err)

		ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_LOW, usr: usr, sess: sess, at: now})
	}
	require.Nil(t, ts.srv.syncUsers(ctx))

	require.Nil(t, ts.srv.syncResponses(ctx, now))
	for _, policy := range policies {
		actions := ts.listActions(t, policy)
		require.Len(t, actions, 1)
		assert.Equal(t, usable.Metadata.Uid, actions[0].Spec.EntityRef.Uid)
	}
}

func TestResponseTriggerRef(t *testing.T) {
	ts := newRiskTestServer(t)
	now := time.Now().UTC()

	rule := ts.createRule(t, riskv1.EntityRisk_SESSION)
	usr := ts.createUser(t)
	sess := ts.createSession(t, usr)
	require.Nil(t, ts.srv.syncUsers(ts.ctx))

	create := func(trigger *riskv1.ResponsePolicy_Spec_Trigger) *riskv1.ResponsePolicy {
		return ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
			Mode:    riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
			Trigger: trigger,
			Target:  riskv1.EntityRisk_USER,
			Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect()},
		})
	}
	riskPolicy := create(newRiskLevelTrigger(riskv1.EntityRisk_SESSION, corev1.RiskState_HIGH))
	detectionPolicy := create(newDetectionTrigger(riskv1.Severity_HIGH))

	now = now.Add(time.Second)
	ref := ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: usr, sess: sess, at: now})
	require.Nil(t, ts.srv.syncResponses(ts.ctx, now))

	actions := ts.listActions(t, riskPolicy)
	require.Len(t, actions, 1)
	assert.Equal(t, ucorev1.KindUser, actions[0].Spec.EntityRef.Kind)
	assert.Equal(t, ucorev1.KindSession, actions[0].Status.TriggerRef.Kind)
	assert.Equal(t, sess.Metadata.Uid, actions[0].Status.TriggerRef.Uid)

	actions = ts.listActions(t, detectionPolicy)
	require.Len(t, actions, 1)
	assert.Equal(t, "Detection", actions[0].Status.TriggerRef.Kind)
	assert.Equal(t, ref.Uid, actions[0].Status.TriggerRef.Uid)
}

func TestResponseRetracted(t *testing.T) {
	ts := newRiskTestServer(t)
	now := time.Now().UTC()

	rule := ts.createRule(t, riskv1.EntityRisk_USER)
	usr := ts.createUser(t)
	require.Nil(t, ts.srv.syncUsers(ts.ctx))

	var policies []*riskv1.ResponsePolicy
	for _, trigger := range []*riskv1.ResponsePolicy_Spec_Trigger{
		newDetectionTrigger(riskv1.Severity_HIGH),
		newRiskLevelTrigger(riskv1.EntityRisk_USER, corev1.RiskState_HIGH),
	} {
		policies = append(policies, ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
			Mode:    riskv1.ResponsePolicy_Spec_AUTOMATIC,
			Trigger: trigger,
			Target:  riskv1.EntityRisk_USER,
			Effects: []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
		}))
	}

	now = now.Add(time.Second)
	ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: usr, at: now})
	_, err := ts.srv.db.Exec(`UPDATE detection SET is_retracted = true`)
	require.Nil(t, err)
	require.Nil(t, ts.srv.withTx(ts.ctx, func(tx *sql.Tx) error {
		return ts.srv.refreshEntityRisks(ts.ctx, tx, now)
	}))

	require.Nil(t, ts.srv.syncResponses(ts.ctx, now))
	for _, policy := range policies {
		assert.Len(t, ts.listActions(t, policy), 0)
	}
}

func TestResponseEditedEffect(t *testing.T) {
	ts := newRiskTestServer(t)
	now := time.Now().UTC()

	rule := ts.createRule(t, riskv1.EntityRisk_USER)
	usr := ts.createUser(t)
	require.Nil(t, ts.srv.syncUsers(ts.ctx))

	narrow := newRestrictEffect()
	narrow.GetRestrictAccess().AllServices = false
	narrow.GetRestrictAccess().ServiceRefs = []*metav1.ObjectReference{testRef("db.default")}
	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Trigger: newDetectionTrigger(riskv1.Severity_HIGH),
		Target:  riskv1.EntityRisk_USER,
		Effects: []*riskv1.ResponseAction_Spec_Effect{narrow},
	})

	raise := func(offset time.Duration) int {
		at := now.Add(offset)
		ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: usr, at: at})
		require.Nil(t, ts.srv.syncResponses(ts.ctx, at))
		return len(ts.listActions(t, policy))
	}

	assert.Equal(t, 1, raise(time.Second))
	assert.Equal(t, 1, raise(2*time.Second))

	policy.Spec.Effects = []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect()}
	policy = ts.updatePolicy(t, policy)
	assert.Equal(t, 2, raise(3*time.Second))
	assert.Equal(t, 2, raise(4*time.Second))
}
