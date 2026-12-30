// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	skipUnset     = riskv1.Detection_Status_Response_SKIP_REASON_UNSET
	skipProtected = riskv1.Detection_Status_Response_PROTECTED
	skipDisabled  = riskv1.Detection_Status_Response_DISABLED
	skipLimited   = riskv1.Detection_Status_Response_RATE_LIMITED
	skipResponded = riskv1.Detection_Status_Response_ALREADY_RESPONDED
)

func (ts *riskTestServer) matchAgain(t *testing.T, det *detection, at time.Time) {
	t.Helper()

	row := ts.getRow(t, det.item.Metadata.Uid)
	row.snapshot(at)
	addMatch(row.item.Status, &match{at: at})
	row.item.Status.LastMatchAt = pbutils.Timestamp(at)
	row.item.Status.ExpiresAt = pbutils.Timestamp(at.Add(row.duration))
	row.setActive(at)
	ts.saveRows(t, []*detection{row}, at)
}

func (ts *riskTestServer) setActionState(t *testing.T, action *riskv1.ResponseAction,
	state riskv1.ResponseAction_Status_State, startedAt time.Time) {
	t.Helper()

	action, err := ts.srv.octeliumC.RiskC().GetResponseAction(ts.ctx, &rmetav1.GetOptions{Uid: action.Metadata.Uid})
	require.Nil(t, err)
	action.Status.State = state
	if !startedAt.IsZero() {
		action.Status.StartedAt = pbutils.Timestamp(startedAt)
	}
	_, err = ts.srv.octeliumC.RiskC().UpdateResponseAction(ts.ctx, action)
	require.Nil(t, err)
}

func (ts *riskTestServer) getSkips(t *testing.T, det *detection) []riskv1.Detection_Status_Response_SkipReason {
	t.Helper()

	return getSkipReasons(ts.getRow(t, det.item.Metadata.Uid))
}

func (ts *riskTestServer) getPendingCount(t *testing.T) uint32 {
	t.Helper()

	state, err := ts.srv.getResponseState(ts.ctx, ts.srv.db)
	require.Nil(t, err)
	return state.PendingCount
}

func newRepeatPolicySpec(rule *riskv1.DetectionRule, mode riskv1.ResponsePolicy_Spec_Mode,
	effects ...*riskv1.ResponseAction_Spec_Effect) *riskv1.ResponsePolicy_Spec {
	return &riskv1.ResponsePolicy_Spec{
		Mode:      mode,
		Condition: policyRule(rule.Metadata.Uid),
		Target:    riskv1.EntityRisk_USER,
		Effects:   effects,
	}
}

func getTestNow() time.Time {
	return time.Now().UTC().Add(time.Second).Truncate(time.Microsecond)
}

func TestRespondRepeat(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	policy := ts.createPolicy(t, newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_AUTOMATIC, newRevokeEffect()))

	now := getTestNow()
	det := ts.insertActive(t, rule, ts.createUser(t), nil, now)
	ts.respond(t, now)
	actions := ts.listActions(t, policy)
	require.Len(t, actions, 1)
	first := actions[0]

	match := func(offset time.Duration, count int) {
		at := now.Add(offset * time.Minute)
		ts.matchAgain(t, det, at)
		ts.respond(t, at.Add(time.Second))
		assert.Len(t, ts.listActions(t, policy), count, "%d", offset)
		assert.Len(t, ts.getSkips(t, det), count, "%d", offset)
		assert.Equal(t, at, ts.getRow(t, det.item.Metadata.Uid).respondedMatchAt)
	}

	match(1, 1)
	ts.setActionState(t, first, riskv1.ResponseAction_Status_COMPLETED, now.Add(5*time.Minute))
	match(10, 1)
	match(62, 1)
	match(70, 2)
	match(71, 2)

	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{skipUnset, skipUnset}, ts.getSkips(t, det))
	responses := ts.getRow(t, det.item.Metadata.Uid).item.Status.Responses
	assert.Equal(t, first.Metadata.Uid, responses[0].ResponseActionRefs[0].Uid)
	assert.NotEmpty(t, responses[1].ResponseActionRefs[0].Uid)
	assert.NotEqual(t, first.Metadata.Uid, responses[1].ResponseActionRefs[0].Uid)
	assert.NotEqual(t, first.Metadata.Name, responses[1].ResponseActionRefs[0].Name)

	version := ts.getRow(t, det.item.Metadata.Uid).item.Metadata.ResourceVersion
	ts.respond(t, now.Add(100*time.Minute))
	assert.Equal(t, version, ts.getRow(t, det.item.Metadata.Uid).item.Metadata.ResourceVersion)
	assert.Len(t, ts.listActions(t, policy), 2)
}

func TestRespondRepeatStates(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	policy := ts.createPolicy(t, newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL, newRestrictEffect()))
	policy.Spec.MaxActionsPerHour = 1000
	policy, err := ts.srv.octeliumC.RiskC().UpdateResponsePolicy(ts.ctx, policy)
	require.Nil(t, err)

	now := getTestNow()
	items := []struct {
		state      riskv1.ResponseAction_Status_State
		isRepeated bool
		isAtOnce   bool
	}{
		{state: riskv1.ResponseAction_Status_PENDING_APPROVAL},
		{state: riskv1.ResponseAction_Status_APPROVED},
		{state: riskv1.ResponseAction_Status_APPLYING},
		{state: riskv1.ResponseAction_Status_APPLIED},
		{state: riskv1.ResponseAction_Status_REVERTING},
		{state: riskv1.ResponseAction_Status_REJECTED},
		{state: riskv1.ResponseAction_Status_EXPIRED},
		{state: riskv1.ResponseAction_Status_REVERTED},
		{state: riskv1.ResponseAction_Status_FAILED},
		{state: riskv1.ResponseAction_Status_COMPLETED, isRepeated: true},
		{state: riskv1.ResponseAction_Status_CANCELLED, isRepeated: true, isAtOnce: true},
	}

	var rows []*detection
	for range items {
		rows = append(rows, ts.insertActive(t, rule, ts.createUser(t), nil, now))
	}
	ts.respond(t, now)
	require.Len(t, ts.listActions(t, policy), len(items))

	for i, itm := range items {
		ref := ts.getRow(t, rows[i].item.Metadata.Uid).item.Status.Responses[0].ResponseActionRefs[0]
		ts.setActionState(t, &riskv1.ResponseAction{Metadata: &metav1.Metadata{Uid: ref.Uid}}, itm.state, now)
	}

	for _, itm := range []struct {
		at       time.Duration
		isAtOnce bool
	}{
		{at: time.Minute, isAtOnce: true},
		{at: 61 * time.Minute},
	} {
		for _, row := range rows {
			ts.matchAgain(t, row, now.Add(itm.at))
		}
		ts.respond(t, now.Add(itm.at))
		for i, row := range rows {
			count := 1
			if items[i].isRepeated && (items[i].isAtOnce || !itm.isAtOnce) {
				count = 2
			}
			assert.Len(t, ts.getSkips(t, row), count, "%s", items[i].state)
		}
	}
}

func TestRespondReportOnly(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	effect := newRestrictEffect()
	effect.GetRestrictAccess().Duration = minutes(120)
	policy := ts.createPolicy(t, newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_REPORT_ONLY, effect))

	usr := ts.createUser(t)
	now := getTestNow()
	det := ts.insertActive(t, rule, usr, nil, now)
	ts.respond(t, now)

	other := ts.insertActive(t, rule, usr, nil, now)
	ts.respond(t, now)
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{skipResponded}, ts.getSkips(t, other))

	for _, itm := range []struct {
		at    time.Duration
		count int
	}{
		{at: 30 * time.Minute, count: 1},
		{at: 90 * time.Minute, count: 1},
		{at: 121 * time.Minute, count: 2},
	} {
		ts.matchAgain(t, det, now.Add(itm.at))
		ts.respond(t, now.Add(itm.at))
		assert.Len(t, ts.listActions(t, policy), itm.count, "%s", itm.at)
	}
}

func TestRespondShared(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	policy := ts.createPolicy(t, newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
		newRestrictEffect(), newRevokeEffect()))

	usr, other := ts.createUser(t), ts.createUser(t)
	now := getTestNow()
	first := ts.insertActive(t, rule, usr, nil, now)
	ts.respond(t, now)
	second := ts.insertActive(t, rule, usr, nil, now)
	third := ts.insertActive(t, rule, other, nil, now)
	ts.respond(t, now)

	actions := ts.listActions(t, policy)
	require.Len(t, actions, 4)
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{skipUnset}, ts.getSkips(t, first))
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{skipResponded}, ts.getSkips(t, second))
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{skipUnset}, ts.getSkips(t, third))

	getUIDs := func(det *detection, idx int) []string {
		var ret []string
		for _, ref := range ts.getRow(t, det.item.Metadata.Uid).item.Status.Responses[idx].ResponseActionRefs {
			ret = append(ret, ref.Uid)
		}
		return ret
	}
	uids := getUIDs(first, 0)
	assert.Len(t, uids, 2)
	assert.Equal(t, uids, getUIDs(second, 0))

	counts, err := ts.srv.getPolicyCounts(ts.ctx, now.Add(-time.Hour))
	require.Nil(t, err)
	assert.Equal(t, 4, counts[policy.Metadata.Uid])

	setStates := func(uids []string, state riskv1.ResponseAction_Status_State) {
		for _, uid := range uids {
			ts.setActionState(t, &riskv1.ResponseAction{Metadata: &metav1.Metadata{Uid: uid}}, state, time.Time{})
		}
	}

	ts.matchAgain(t, second, now.Add(time.Minute))
	ts.respond(t, now.Add(time.Minute))
	assert.Len(t, ts.getSkips(t, second), 1)

	setStates(uids[:1], riskv1.ResponseAction_Status_APPLIED)
	setStates(uids[1:], riskv1.ResponseAction_Status_COMPLETED)
	fourth := ts.insertActive(t, rule, usr, nil, now.Add(2*time.Minute))
	ts.respond(t, now.Add(2*time.Minute))
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{skipUnset}, ts.getSkips(t, fourth))
	fourthUIDs := getUIDs(fourth, 0)
	require.Len(t, fourthUIDs, 1)
	assert.NotContains(t, uids, fourthUIDs[0])
	action, err := ts.srv.octeliumC.RiskC().GetResponseAction(ts.ctx, &rmetav1.GetOptions{Uid: fourthUIDs[0]})
	require.Nil(t, err)
	assert.NotNil(t, action.Spec.Effect.GetRevokeSessions())
	counts, err = ts.srv.getPolicyCounts(ts.ctx, now.Add(-time.Hour))
	require.Nil(t, err)
	assert.Equal(t, 5, counts[policy.Metadata.Uid])

	setStates(append(uids, fourthUIDs...), riskv1.ResponseAction_Status_COMPLETED)
	for _, det := range []*detection{second, first, fourth} {
		ts.matchAgain(t, det, now.Add(62*time.Minute))
		ts.respond(t, now.Add(62*time.Minute))
	}
	assert.Len(t, ts.listActions(t, policy), 7)
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{skipResponded, skipUnset}, ts.getSkips(t, second))
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{skipUnset, skipResponded}, ts.getSkips(t, first))
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{skipUnset, skipResponded}, ts.getSkips(t, fourth))
	assert.Equal(t, getUIDs(second, 1), getUIDs(first, 1))

	setStates(getUIDs(second, 1), riskv1.ResponseAction_Status_REJECTED)
	for _, det := range []*detection{first, second, fourth} {
		ts.matchAgain(t, det, now.Add(130*time.Minute))
	}
	ts.respond(t, now.Add(130*time.Minute))
	assert.Len(t, ts.listActions(t, policy), 7)

	ts.insertActive(t, rule, usr, nil, now.Add(131*time.Minute))
	ts.respond(t, now.Add(131*time.Minute))
	assert.Len(t, ts.listActions(t, policy), 9)
}

func TestRespondEffects(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	stepUp := &riskv1.ResponseAction_Spec_Effect{
		Type: &riskv1.ResponseAction_Spec_Effect_RequireStepUp_{
			RequireStepUp: &riskv1.ResponseAction_Spec_Effect_RequireStepUp{AllServices: true},
		},
	}
	spec := newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL, stepUp, newRevokeEffect())
	spec.MaxActionsPerHour = 3
	policy := ts.createPolicy(t, spec)

	usr := ts.createUser(t)
	now := getTestNow()

	respond := func(usr *corev1.User) *riskv1.Detection_Status_Response {
		det := ts.insertActive(t, rule, usr, nil, now)
		ts.respond(t, now)
		responses := ts.getRow(t, det.item.Metadata.Uid).item.Status.Responses
		require.Len(t, responses, 1)
		return responses[0]
	}
	getAction := func(ref *metav1.ObjectReference) *riskv1.ResponseAction {
		ret, err := ts.srv.octeliumC.RiskC().GetResponseAction(ts.ctx, &rmetav1.GetOptions{Uid: ref.Uid})
		require.Nil(t, err)
		return ret
	}

	first := respond(usr)
	require.Len(t, first.ResponseActionRefs, 2)
	assert.NotNil(t, getAction(first.ResponseActionRefs[0]).Spec.Effect.GetRequireStepUp())
	ts.setActionState(t, getAction(first.ResponseActionRefs[0]), riskv1.ResponseAction_Status_APPLIED, now)
	ts.setActionState(t, getAction(first.ResponseActionRefs[1]), riskv1.ResponseAction_Status_COMPLETED, now)

	second := respond(usr)
	assert.Equal(t, skipUnset, second.SkipReason)
	require.Len(t, second.ResponseActionRefs, 1)
	assert.NotNil(t, getAction(second.ResponseActionRefs[0]).Spec.Effect.GetRevokeSessions())
	assert.NotEqual(t, first.ResponseActionRefs[1].Uid, second.ResponseActionRefs[0].Uid)

	third := respond(usr)
	assert.Equal(t, skipResponded, third.SkipReason)
	assert.Equal(t, []string{first.ResponseActionRefs[0].Uid, second.ResponseActionRefs[0].Uid},
		[]string{third.ResponseActionRefs[0].Uid, third.ResponseActionRefs[1].Uid})

	ts.setActionState(t, getAction(second.ResponseActionRefs[0]), riskv1.ResponseAction_Status_COMPLETED, now)
	assert.Equal(t, skipLimited, respond(usr).SkipReason)
	assert.Equal(t, skipLimited, respond(ts.createUser(t)).SkipReason)
	assert.Len(t, ts.listActions(t, policy), 3)
}

func TestRespondSharedBatch(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	policy := ts.createPolicy(t, newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_AUTOMATIC, newRevokeEffect()))
	spec := newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_AUTOMATIC, newRevokeEffect())
	spec.Target = riskv1.EntityRisk_SESSION
	sessPolicy := ts.createPolicy(t, spec)

	usr := ts.createUser(t)
	sessions := []*corev1.Session{ts.createSession(t, usr), ts.createSession(t, usr)}
	now := getTestNow()
	for i := range 10 {
		ts.insertActive(t, rule, usr, sessions[i%2], now)
	}
	assert.Equal(t, uint32(10), ts.getPendingCount(t))
	ts.respond(t, now)
	assert.Equal(t, uint32(0), ts.getPendingCount(t))

	assert.Len(t, ts.listActions(t, policy), 1)
	assert.Len(t, ts.listActions(t, sessPolicy), 2)
}

func TestRespondPolicyUpdated(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	policy := ts.createPolicy(t, newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL, newRestrictEffect()))

	now := getTestNow()
	det := ts.insertActive(t, rule, ts.createUser(t), nil, now)
	ts.respond(t, now)
	require.Len(t, ts.listActions(t, policy), 1)

	policy.Spec.Mode = riskv1.ResponsePolicy_Spec_AUTOMATIC
	policy, err := ts.srv.octeliumC.RiskC().UpdateResponsePolicy(ts.ctx, policy)
	require.Nil(t, err)

	ts.respond(t, now.Add(time.Minute))
	assert.Len(t, ts.listActions(t, policy), 1)

	at := getTestNow().Add(time.Minute)
	ts.matchAgain(t, det, at)
	ts.respond(t, at)
	actions := ts.listActions(t, policy)
	require.Len(t, actions, 2)
	assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, actions[1].Status.State)

	ts.setActionState(t, actions[1], riskv1.ResponseAction_Status_APPLIED, at)
	policy.Spec.Mode = riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL
	policy, err = ts.srv.octeliumC.RiskC().UpdateResponsePolicy(ts.ctx, policy)
	require.Nil(t, err)
	at = at.Add(time.Minute)
	ts.matchAgain(t, det, at)
	ts.respond(t, at)
	assert.Len(t, ts.listActions(t, policy), 2)
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{skipUnset, skipUnset, skipResponded}, ts.getSkips(t, det))
}

func TestRespondRepeatSkips(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	spec := newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL, newRestrictEffect())
	spec.MaxActionsPerHour = 1
	policy := ts.createPolicy(t, spec)

	usr := ts.createUser(t)
	now := getTestNow()
	det := ts.insertActive(t, rule, usr, nil, now)
	ts.updateClusterConfig(t, &riskv1.ClusterConfig_Spec_Response{
		ProtectedUserRefs: []*metav1.ObjectReference{{Uid: usr.Metadata.Uid, Name: usr.Metadata.Name}},
	})

	match := func(offset time.Duration, expected ...riskv1.Detection_Status_Response_SkipReason) {
		at := now.Add(offset * time.Minute)
		ts.matchAgain(t, det, at)
		ts.respond(t, at)
		assert.Equal(t, expected, ts.getSkips(t, det), "%d", offset)
	}

	match(1, skipProtected)
	version := ts.getRow(t, det.item.Metadata.Uid).item.Metadata.ResourceVersion
	at := now.Add(90 * time.Second)
	ts.respond(t, at)
	assert.Equal(t, version, ts.getRow(t, det.item.Metadata.Uid).item.Metadata.ResourceVersion)
	match(2, skipProtected)

	ts.updateClusterConfig(t, &riskv1.ClusterConfig_Spec_Response{IsDisabled: true})
	match(3, skipProtected, skipDisabled)
	match(4, skipProtected, skipDisabled)

	ts.updateClusterConfig(t, &riskv1.ClusterConfig_Spec_Response{})
	limiter := ts.insertActive(t, rule, ts.createUser(t), nil, now.Add(5*time.Minute))
	ts.respond(t, now.Add(5*time.Minute))
	assert.Equal(t, []riskv1.Detection_Status_Response_SkipReason{skipUnset}, ts.getSkips(t, limiter))
	match(6, skipProtected, skipDisabled, skipLimited)
	match(7, skipProtected, skipDisabled, skipLimited)
	match(66, skipProtected, skipDisabled, skipLimited, skipUnset)
	assert.Len(t, ts.listActions(t, policy), 2)
}

func TestRespondMatchCount(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	spec := newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL, newRestrictEffect())
	spec.Condition = policyMatch(`ctx.detection.status.matchCount >= 3`)
	policy := ts.createPolicy(t, spec)

	now := getTestNow()
	det := ts.insertActive(t, rule, ts.createUser(t), nil, now)
	ts.respond(t, now)
	for i, count := range []int{0, 1, 1} {
		at := now.Add(time.Duration(i+1) * time.Minute)
		ts.matchAgain(t, det, at)
		ts.respond(t, at)
		assert.Len(t, ts.listActions(t, policy), count, "%d", i)
	}
}

func TestRespondHorizon(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	policy := ts.createPolicy(t, newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL, newRestrictEffect()))

	now := getTestNow()
	det := ts.insertActive(t, rule, ts.createUser(t), nil, now)
	ts.respond(t, now.Add(61*time.Minute))
	assert.Len(t, ts.listActions(t, policy), 0)

	ts.matchAgain(t, det, now.Add(62*time.Minute))
	ts.respond(t, now.Add(63*time.Minute))
	assert.Len(t, ts.listActions(t, policy), 1)
}

func TestRespondDispatchError(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	policy := ts.createPolicy(t, newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL, newRestrictEffect()))

	now := getTestNow()
	det := ts.insertActive(t, rule, ts.createUser(t), nil, now)
	rc, err := ts.srv.getResponseCtx(ts.ctx, now)
	require.Nil(t, err)
	rc.counts = map[string]int{}
	dec, err := ts.srv.decide(ts.ctx, rc, det)
	require.Nil(t, err)
	require.Len(t, dec.actions, 1)
	isWritten, err := ts.srv.saveDecision(ts.ctx, det, dec, now)
	require.Nil(t, err)
	require.True(t, isWritten)

	row := ts.getRow(t, det.item.Metadata.Uid)
	require.Len(t, row.actions, 1)
	assert.Empty(t, row.item.Status.Responses[0].ResponseActionRefs[0].Uid)

	ts.matchAgain(t, det, now.Add(time.Minute))
	require.Len(t, ts.getRow(t, det.item.Metadata.Uid).actions, 1)
	ts.respond(t, now.Add(time.Minute))

	actions := ts.listActions(t, policy)
	require.Len(t, actions, 1)
	row = ts.getRow(t, det.item.Metadata.Uid)
	assert.Len(t, row.actions, 0)
	require.Len(t, row.item.Status.Responses, 1)
	assert.Equal(t, actions[0].Metadata.Uid, row.item.Status.Responses[0].ResponseActionRefs[0].Uid)
	assert.Equal(t, row.item.Status.LastMatchAt.AsTime(), row.respondedMatchAt)
}
