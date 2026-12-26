// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"slices"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	modeUnset  = riskv1.DetectionRule_Spec_MODE_UNSET
	modeAlert  = riskv1.DetectionRule_Spec_ALERT
	modeSignal = riskv1.DetectionRule_Spec_SIGNAL
	modeTest   = riskv1.DetectionRule_Spec_TEST
)

func newModeRule(name string, mode riskv1.DetectionRule_Spec_Mode, severity riskv1.Severity) *riskv1.DetectionRule {
	ret := newEntityRule(name, severity, riskv1.EntityRisk_USER, nil)
	ret.Spec.Mode = mode
	return ret
}

func (ts *testServer) countFeed(t *testing.T) int {
	t.Helper()

	var ret int
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM detection_feed`).Scan(&ret))
	return ret
}

func getRowModes(rows []*detection) []riskv1.DetectionRule_Spec_Mode {
	var ret []riskv1.DetectionRule_Spec_Mode
	for _, row := range rows {
		ret = append(ret, row.item.Status.Mode)
	}

	return ret
}

func getRuleNames(items []*riskv1.Detection) []string {
	var ret []string
	for _, item := range items {
		ret = append(ret, item.Status.DetectionRuleRef.GetName())
	}
	slices.Sort(ret)

	return ret
}

func TestModeVisibility(t *testing.T) {
	ts := newTestServer(t)
	alice := testRef("alice")
	now := testBase.Add(time.Minute)

	rows := make(map[string]*detection)
	for _, rule := range []*riskv1.DetectionRule{
		newModeRule("unset", modeUnset, riskv1.Severity_LOW),
		newModeRule("alert", modeAlert, riskv1.Severity_MEDIUM),
		newModeRule("signal", modeSignal, riskv1.Severity_HIGH),
		newModeRule("test", modeTest, riskv1.Severity_CRITICAL),
	} {
		ts.riskC.items = append(ts.riskC.items, rule)
		uid := ts.insertDetection(t, &testDetection{
			rule: rule, userUID: alice.Uid, userName: alice.Name, at: testBase,
		}).item.Metadata.Uid
		rows[rule.Metadata.Name] = ts.getRow(t, uid)
	}

	for name, mode := range map[string]riskv1.DetectionRule_Spec_Mode{
		"unset": modeAlert, "alert": modeAlert, "signal": modeSignal, "test": modeTest,
	} {
		row := rows[name]
		assert.Equal(t, mode, row.item.Status.Mode, name)
		assert.Equal(t, mode != modeTest, row.item.Status.EntityRef != nil, name)
		assert.Equal(t, "uid-alice", row.item.Status.UserRef.Uid, name)

		det, err := ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Uid: row.item.Metadata.Uid}, now)
		require.Nil(t, err, "%+v", err)
		assert.Equal(t, mode, det.Status.Mode, name)
		assert.Equal(t, riskv1.Detection_Status_ACTIVE, det.Status.State, name)
	}

	all := []riskv1.DetectionRule_Spec_Mode{modeAlert, modeSignal, modeTest}

	for _, tc := range []struct {
		modes []riskv1.DetectionRule_Spec_Mode
		want  []string
	}{
		{modes: nil, want: []string{"alert", "unset"}},
		{modes: all[:1], want: []string{"alert", "unset"}},
		{modes: all[1:2], want: []string{"signal"}},
		{modes: all[2:], want: []string{"test"}},
		{modes: all[:2], want: []string{"alert", "signal", "unset"}},
		{modes: all, want: []string{"alert", "signal", "test", "unset"}},
	} {
		count := len(tc.want)

		list, err := ts.srv.doListDetection(ts.ctx, &vriskv1.ListDetectionOptions{Modes: tc.modes}, now)
		require.Nil(t, err, "%+v", err)
		assert.Equal(t, tc.want, getRuleNames(list.Items))
		assert.Equal(t, uint32(count), list.ListResponseMeta.TotalCount)

		list, err = ts.srv.doListDetection(ts.ctx, &vriskv1.ListDetectionOptions{Modes: tc.modes, UserRef: alice}, now)
		require.Nil(t, err, "%+v", err)
		assert.Equal(t, tc.want, getRuleNames(list.Items))

		summary, err := ts.srv.getDetectionSummary(ts.ctx, &vriskv1.GetDetectionSummaryRequest{Modes: tc.modes}, now)
		require.Nil(t, err, "%+v", err)
		assert.Equal(t, uint64(count), summary.TotalNumber)
		assert.Equal(t, uint64(count), summary.TotalTriageOpen)

		points, err := ts.srv.getDetectionDataPoint(ts.ctx, &vriskv1.GetDetectionDataPointRequest{Modes: tc.modes}, now)
		require.Nil(t, err, "%+v", err)
		assert.Equal(t, int64(count), getDataPointSum(points.Datapoints))

		top, err := ts.srv.listDetectionTop(ts.ctx, &vriskv1.ListDetectionTopRequest{
			Dimension: vriskv1.ListDetectionTopRequest_DETECTION_RULE,
			Modes:     tc.modes,
		}, now)
		require.Nil(t, err, "%+v", err)
		assert.Len(t, top.Items, count)
	}

	for _, mode := range []riskv1.DetectionRule_Spec_Mode{modeUnset, 100} {
		_, err := ts.srv.doListDetection(ts.ctx, &vriskv1.ListDetectionOptions{
			Modes: []riskv1.DetectionRule_Spec_Mode{mode},
		}, now)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}

	risks, err := ts.srv.listEntityRisk(ts.ctx, &riskv1.ListEntityRiskOptions{}, now)
	require.Nil(t, err, "%+v", err)
	require.Len(t, risks.Items, 1)
	risk := risks.Items[0]
	assert.Equal(t, uint32(65), risk.Score)
	assert.Equal(t, uint32(3), risk.ContributionCount)
	require.Len(t, risk.Contributions, 3)
	assert.Equal(t, "signal", risk.Contributions[0].DetectionRuleRef.Name)
	assert.Equal(t, modeSignal, risk.Contributions[0].Mode)
	assert.Equal(t, modeAlert, risk.Contributions[1].Mode)
	assert.Equal(t, modeAlert, risk.Contributions[2].Mode)

	assert.Equal(t, 2, ts.countFeed(t))

	ts.coreC.users = nil
	ctx := ts.newActorCtx(t)
	triage := func(name string) {
		_, err := ts.srv.triageDetection(ctx, &riskv1.TriageDetectionRequest{
			DetectionRefs: []*metav1.ObjectReference{getDetectionRef(rows[name])},
			Status:        riskv1.Detection_Status_Triage_CLOSED,
			Verdict:       riskv1.Detection_Status_Triage_BENIGN_POSITIVE,
			Reason:        "expected",
		}, now)
		require.Nil(t, err, "%+v", err)
	}

	triage("signal")
	triage("test")
	assert.Equal(t, 2, ts.countFeed(t))
	assert.Equal(t, riskv1.Detection_Status_CLOSED, ts.getRow(t, rows["signal"].item.Metadata.Uid).getState(now))
	triage("alert")
	assert.Equal(t, 3, ts.countFeed(t))

	risks, err = ts.srv.listEntityRisk(ts.ctx, &riskv1.ListEntityRiskOptions{}, now)
	require.Nil(t, err, "%+v", err)
	require.Len(t, risks.Items, 1)
	assert.Equal(t, uint32(15), risks.Items[0].Score)
}

func TestModeManual(t *testing.T) {
	ts := newTestServer(t)
	ctx := ts.newActorCtx(t)
	ts.coreC.users = append(ts.coreC.users, ts.coreC.actors[0])

	det, err := ts.srv.createDetection(ctx, &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "actor"},
		Severity:  riskv1.Severity_HIGH,
		Reason:    "suspicious",
	}, testBase)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, modeAlert, det.Status.Mode)
	assert.Equal(t, modeAlert, ts.getRow(t, det.Metadata.Uid).item.Status.Mode)
	assert.Equal(t, 1, ts.countFeed(t))
}

func TestModeRespond(t *testing.T) {
	ts := newRiskTestServer(t)
	usr := ts.createUser(t)

	rules := make(map[riskv1.DetectionRule_Spec_Mode]*riskv1.DetectionRule)
	for _, mode := range []riskv1.DetectionRule_Spec_Mode{modeUnset, modeAlert, modeSignal, modeTest} {
		spec := newResponseRuleSpec()
		spec.Mode = mode
		rules[mode] = ts.createRule(t, spec)
	}

	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:      riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Condition: policySeverity(riskv1.Severity_HIGH),
		Target:    riskv1.EntityRisk_USER,
		Effects:   []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
	})

	now := time.Now().UTC().Add(time.Second).Truncate(time.Microsecond)
	rows := make(map[riskv1.DetectionRule_Spec_Mode]*detection)
	for mode, rule := range rules {
		rows[mode] = ts.insertActive(t, rule, usr, nil, now)
	}

	state, err := ts.srv.getResponseState(ts.ctx, ts.srv.db)
	require.Nil(t, err)
	assert.Equal(t, uint32(2), state.PendingCount)

	ts.respond(t, now)

	var ruleUIDs []string
	for _, action := range ts.listActions(t, policy) {
		ruleUIDs = append(ruleUIDs, action.Status.DetectionRuleRef.Uid)
	}
	assert.ElementsMatch(t, []string{rules[modeUnset].Metadata.Uid, rules[modeAlert].Metadata.Uid}, ruleUIDs)

	for mode, row := range rows {
		isAlert := mode == modeUnset || mode == modeAlert
		row = ts.getRow(t, row.item.Metadata.Uid)
		assert.Equal(t, isAlert, len(row.item.Status.Responses) > 0, "%s", mode)
		assert.Equal(t, isAlert, !row.respondedMatchAt.IsZero(), "%s", mode)
	}

	state, err = ts.srv.getResponseState(ts.ctx, ts.srv.db)
	require.Nil(t, err)
	assert.Equal(t, uint32(0), state.PendingCount)
}

func TestModeChange(t *testing.T) {
	ts := newTestServer(t)
	rule := newModeRule("failures", modeTest, riskv1.Severity_HIGH)
	rule.Spec.GetThreshold().MinCount = 1
	ts.riskC.items = []*riskv1.DetectionRule{rule}
	ts.activate(t, rule, testBase)

	now := testBase
	raise := func(mode riskv1.DetectionRule_Spec_Mode) {
		rule.Spec.Mode = mode
		ts.insert(t, newTestAuth(now.Add(time.Minute), "alice", riskv1.Event_FAILURE, ""))
		now = now.Add(2 * time.Minute)
		ts.setWatermarks(t, now)
		ts.run(t, rule, now)
	}

	getScore := func() uint32 {
		itemList, err := ts.srv.listEntityRisk(ts.ctx, &riskv1.ListEntityRiskOptions{}, now)
		require.Nil(t, err, "%+v", err)
		if len(itemList.Items) == 0 {
			return 0
		}
		return itemList.Items[0].Score
	}

	getCounts := func() []uint32 {
		var ret []uint32
		for _, row := range ts.getDetections(t, rule.Metadata.Uid) {
			assert.Nil(t, row.item.Status.Retirement)
			ret = append(ret, row.item.Status.MatchCount)
		}
		return ret
	}

	getModes := func() []riskv1.DetectionRule_Spec_Mode {
		return getRowModes(ts.getDetections(t, rule.Metadata.Uid))
	}

	raise(modeTest)
	raise(modeTest)
	assert.Equal(t, []uint32{2}, getCounts())
	assert.Equal(t, uint32(0), getScore())
	assert.Equal(t, 0, ts.countFeed(t))

	raise(modeSignal)
	raise(modeSignal)
	assert.Equal(t, []uint32{2, 2}, getCounts())
	assert.Equal(t, []riskv1.DetectionRule_Spec_Mode{modeTest, modeSignal}, getModes())
	assert.Equal(t, uint32(65), getScore())
	assert.Equal(t, 0, ts.countFeed(t))

	raise(modeAlert)
	assert.Equal(t, 1, ts.countFeed(t))
	raise(modeUnset)
	assert.Equal(t, []uint32{2, 2, 2}, getCounts())
	assert.Equal(t, []riskv1.DetectionRule_Spec_Mode{modeTest, modeSignal, modeAlert}, getModes())
	assert.Equal(t, 2, ts.countFeed(t))

	list, err := ts.srv.listDetection(ts.ctx, &riskv1.ListDetectionOptions{}, now)
	require.Nil(t, err, "%+v", err)
	assert.Len(t, list.Items, 1)

	raise(modeSignal)
	assert.Equal(t, []uint32{2, 2, 2, 1}, getCounts())
	assert.Equal(t, 2, ts.countFeed(t))

	rule.Status = &riskv1.DetectionRule_Status{Revision: "rev-2"}
	require.Nil(t, ts.srv.reconcileRules(ts.ctx, ts.riskC.items, now))
	for _, row := range ts.getDetections(t, rule.Metadata.Uid) {
		require.NotNil(t, row.item.Status.Retirement)
		assert.Equal(t, riskv1.Detection_Status_Retirement_REVISED, row.item.Status.Retirement.Reason)
	}
	assert.Equal(t, 3, ts.countFeed(t))
	assert.Equal(t, uint32(0), getScore())
}

func TestSweeperMode(t *testing.T) {
	ts := newTestServer(t)
	rule := newModeRule("failures", modeSignal, riskv1.Severity_HIGH)
	uid := rule.Metadata.Uid
	now := testBase.Add(2 * time.Hour)

	sw := newSweeper(rule, "rev", testBase, 100, now)
	sw.run([]*match{
		newTestMatch("alice", 0),
		newTestMatch("bob", 0),
	})
	require.Len(t, sw.touched, 2)
	ts.saveRows(t, sw.getChanged(), now)

	rule.Spec.Mode = modeAlert
	frontier := testBase.Add(20 * time.Minute)

	run := func(key string, matches ...*match) []*detection {
		sw := newSweeper(rule, "rev", frontier, 100, now)
		sw.setLate(key, testBase.Add(5*time.Minute))
		sw.addRows(ts.loadRows(t, uid, []string{key}, testBase.Add(5*time.Minute)))
		sw.run(matches)
		return sw.getChanged()
	}

	t.Run("late", func(t *testing.T) {
		changed := run("alice",
			newTestMatch("alice", 0),
			newTestMatch("alice", 5*time.Minute),
			newTestMatch("alice", 25*time.Minute),
			newTestMatch("alice", 30*time.Minute))
		require.Len(t, changed, 2)
		assert.Equal(t, []riskv1.DetectionRule_Spec_Mode{modeSignal, modeAlert}, getRowModes(changed))
		assert.False(t, changed[0].isNew)
		assert.Equal(t, uint32(2), changed[0].item.Status.MatchCount)
		assert.Equal(t, testBase.Add(5*time.Minute), changed[0].item.Status.LastMatchAt.AsTime())
		assert.True(t, changed[1].isNew)
		assert.Equal(t, uint32(2), changed[1].item.Status.MatchCount)
	})

	t.Run("retracted", func(t *testing.T) {
		changed := run("bob", newTestMatch("bob", 25*time.Minute))
		require.Len(t, changed, 2)
		assert.Equal(t, []riskv1.DetectionRule_Spec_Mode{modeSignal, modeAlert}, getRowModes(changed))
		assert.True(t, changed[0].isRetracted)
		assert.True(t, changed[1].isNew)
		assert.False(t, changed[1].isRetracted)
	})
}
