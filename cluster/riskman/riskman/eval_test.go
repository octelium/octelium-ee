// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"fmt"
	"slices"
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

func TestRunRule(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	rule.Spec.MergePeriod = minutes(60)
	uid := rule.Metadata.Uid

	ts.run(t, rule, testBase.Add(ts.srv.lateness))
	state := ts.getRuleState(t, uid)
	assert.Equal(t, testBase, state.evaluatedThrough)
	assert.Equal(t, testBase, state.activeFrom)
	assert.Equal(t, getRuleRevision(rule), state.revision)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
		ts.insert(t, newTestAuth(testBase.Add(5*time.Minute+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	now := testBase.Add(12 * time.Minute)
	ts.setWatermarks(t, testBase.Add(11*time.Minute))
	ts.run(t, rule, now)

	state = ts.getRuleState(t, uid)
	assert.Equal(t, testBase.Add(11*time.Minute), state.evaluatedThrough)
	assert.Equal(t, now, state.lastRunAt)
	assert.False(t, state.scannedThrough.IsZero())

	detections := ts.getDetections(t, uid)
	require.Len(t, detections, 1)
	det := detections[0].item
	assert.Equal(t, getRuleRevision(rule), detections[0].revision)
	assert.Equal(t, uint32(3), det.Status.GetThreshold().Count)
	assert.Equal(t, testBase.Add(2*time.Minute), det.Status.FirstMatchAt.AsTime())
	assert.Equal(t, testBase.Add(7*time.Minute), det.Status.LastMatchAt.AsTime())
	assert.Equal(t, testBase.Add(5*time.Minute), det.Status.GetThreshold().WindowStartAt.AsTime())
	assert.Equal(t, uint32(4), det.Status.MatchCount)
	assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, det.Status.Triage.Status)
	assert.Equal(t, rule.Metadata.ResourceVersion, det.Status.DetectionRuleRef.ResourceVersion)
	assert.Equal(t, now, det.Metadata.CreatedAt.AsTime())
	assert.Nil(t, det.Metadata.UpdatedAt)

	ts.run(t, rule, now)
	ts.insert(t, newTestAuth(testBase.Add(time.Minute), "alice", riskv1.Event_SUCCESS, ""))
	ts.run(t, rule, now.Add(time.Minute))
	detections = ts.getDetections(t, uid)
	require.Len(t, detections, 1)
	assert.True(t, pbutils.IsEqual(det, detections[0].item))

	ts.insert(t, newTestAuth(testBase.Add(90*time.Second), "alice", riskv1.Event_FAILURE, ""))
	ts.run(t, rule, now.Add(2*time.Minute))
	detections = ts.getDetections(t, uid)
	require.Len(t, detections, 1)
	assert.Equal(t, uint32(3), detections[0].item.Status.GetThreshold().Count)
	assert.Equal(t, uint32(5), detections[0].item.Status.MatchCount)
	assert.Equal(t, testBase.Add(90*time.Second), detections[0].item.Status.FirstMatchAt.AsTime())
	assert.Equal(t, testBase.Add(2*time.Minute), detections[0].anchorAt)
	assert.Equal(t, det.Metadata.ResourceVersion, detections[0].item.Metadata.LastResourceVersion)
	assert.NotNil(t, detections[0].item.Metadata.UpdatedAt)
	assert.Len(t, ts.listEvents(t, det.Metadata.Uid), 6)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(3*time.Hour+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(4*time.Hour))
	ts.run(t, rule, testBase.Add(4*time.Hour))
	assert.Equal(t, testBase.Add(4*time.Hour), ts.getRuleState(t, uid).evaluatedThrough)

	detections = ts.getDetections(t, uid)
	require.Len(t, detections, 2)
	assert.NotEqual(t, det.Metadata.Uid, detections[1].item.Metadata.Uid)
}

func TestRunRuleOngoing(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	rule.Spec.MergePeriod = minutes(60)
	uid := rule.Metadata.Uid
	ts.activate(t, rule, testBase)

	for i := range 180 {
		at := testBase.Add(time.Duration(i) * time.Minute)
		ts.insert(t, newTestAuth(at, "alice", riskv1.Event_FAILURE, ""))
		ts.setWatermarks(t, at.Add(time.Second))
		ts.run(t, rule, at.Add(time.Second))
	}

	detections := ts.getDetections(t, uid)
	require.Len(t, detections, 3)
	for i, det := range detections {
		assert.Equal(t, testBase.Add(time.Duration(2+60*i)*time.Minute), det.item.Status.FirstMatchAt.AsTime())
	}
}

func TestRunRuleActivation(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	uid := rule.Metadata.Uid

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	activeFrom := testBase.Add(10 * time.Minute)
	ts.run(t, rule, activeFrom.Add(ts.srv.lateness))
	assert.Equal(t, activeFrom, ts.getRuleState(t, uid).activeFrom)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "bob", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(16*time.Minute))
	ts.run(t, rule, testBase.Add(16*time.Minute))
	assert.Len(t, ts.getDetections(t, uid), 0)

	state := ts.getRuleState(t, uid)
	assert.Equal(t, activeFrom, state.activeFrom)
	assert.Equal(t, testBase.Add(16*time.Minute), state.evaluatedThrough)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(11*time.Minute+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	ts.run(t, rule, testBase.Add(17*time.Minute))
	assert.Len(t, ts.getDetections(t, uid), 1)
}

func TestGetRuleRevision(t *testing.T) {
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	assert.Equal(t, rule.Metadata.Uid, getRuleRevision(rule))

	rule.Status = &riskv1.DetectionRule_Status{}
	assert.Equal(t, rule.Metadata.Uid, getRuleRevision(rule))

	rule.Status.Revision = "rev-2"
	assert.Equal(t, "rev-2", getRuleRevision(rule))
}

func TestRunRuleRevision(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(2))
	uid := rule.Metadata.Uid
	oldRevision := getRuleRevision(rule)

	ts.activate(t, rule, testBase)
	for _, offset := range []time.Duration{1, 6, 7} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(11*time.Minute))
	ts.run(t, rule, testBase.Add(11*time.Minute))
	require.Len(t, ts.getDetections(t, uid), 1)

	rule.Spec.Severity = riskv1.Severity_CRITICAL
	rule.Spec.GetThreshold().Window = minutes(10)
	rule.Status = &riskv1.DetectionRule_Status{Revision: "rev-2"}
	newRevision := getRuleRevision(rule)

	ts.setWatermarks(t, testBase.Add(21*time.Minute))
	ts.run(t, rule, testBase.Add(21*time.Minute))

	state := ts.getRuleState(t, uid)
	assert.Equal(t, newRevision, state.revision)
	assert.Equal(t, testBase.Add(11*time.Minute), state.activeFrom)

	ts.insert(t, newTestAuth(testBase.Add(5*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	ts.run(t, rule, testBase.Add(21*time.Minute))
	require.Len(t, ts.getDetections(t, uid), 1)

	for _, offset := range []time.Duration{22, 23} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(31*time.Minute))
	ts.run(t, rule, testBase.Add(31*time.Minute))

	detections := ts.getDetections(t, uid)
	require.Len(t, detections, 2)
	assert.Equal(t, oldRevision, detections[0].revision)
	assert.Equal(t, riskv1.Severity_HIGH, detections[0].item.Status.Severity)
	assert.Equal(t, newRevision, detections[1].revision)
	assert.Equal(t, riskv1.Severity_CRITICAL, detections[1].item.Status.Severity)
}

func TestRunRuleGaps(t *testing.T) {
	ts := newTestServer(t)

	threshold := newTestRule("threshold", newFailureThresholdSpec(1))
	newCountry := newTestRule("new-country", newNewCountrySpec())
	for _, rule := range []*riskv1.DetectionRule{threshold, newCountry} {
		ts.activate(t, rule, testBase)
	}

	for day := range 4 {
		at := testBase.Add(-time.Duration(day+1) * 24 * time.Hour)
		ts.insert(t,
			newTestLocatedAuth(at, "alice", "FR", 48, 2),
			newTestLocatedAuth(at, "bob", "FR", 48, 2))
	}
	ts.insert(t,
		newTestLocatedAuth(testBase.Add(time.Minute), "alice", "US", 40, -74),
		newTestAuth(testBase.Add(time.Minute), "alice", riskv1.Event_FAILURE, ""))

	for _, gap := range []struct {
		kind     riskv1.Event_Kind
		from, to time.Time
	}{
		{kind: riskv1.Event_AUTHENTICATION, from: testBase.Add(-3 * time.Hour), to: testBase.Add(-2 * time.Hour)},
		{kind: riskv1.Event_AUDIT, from: testBase.Add(10 * time.Minute), to: testBase.Add(12 * time.Minute)},
	} {
		_, err := ts.srv.db.Exec(`INSERT INTO coverage_gap (kind, reason, from_ts, to_ts, detected_at) VALUES (?, ?, ?, ?, ?)`,
			int32(gap.kind), int32(riskv1.GetStatusResponse_Source_Gap_RESET), gap.from, gap.to, testBase)
		require.Nil(t, err)
	}

	gaps, err := ts.srv.getGaps(ts.ctx, ts.srv.db, []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION}, testBase)
	require.Nil(t, err)
	assert.False(t, hasGap(gaps, testBase.Add(5*time.Minute), testBase.Add(10*time.Minute)))
	assert.True(t, hasGap(gaps, testBase.Add(-4*time.Hour), testBase))
	assert.True(t, hasGap(gaps, testBase.Add(-190*24*time.Hour), testBase.Add(-189*24*time.Hour)))

	ts.setWatermarks(t, testBase.Add(16*time.Minute))
	for _, rule := range []*riskv1.DetectionRule{threshold, newCountry} {
		ts.run(t, rule, testBase.Add(16*time.Minute))
	}

	detections := ts.getDetections(t, threshold.Metadata.Uid)
	require.Len(t, detections, 1)
	assert.Equal(t, riskv1.Detection_Status_ACTIVE, detections[0].getState(testBase.Add(16*time.Minute)))

	detections = ts.getDetections(t, newCountry.Metadata.Uid)
	require.Len(t, detections, 1)
	assert.Equal(t, riskv1.Detection_Status_ACTIVE, detections[0].getState(testBase.Add(16*time.Minute)))
}

func TestRunRuleWatermark(t *testing.T) {
	ts := newTestServer(t)
	auth := newTestRule("auth", newFailureThresholdSpec(1))
	mixed := newTestRule("mixed", newFailureThresholdSpec(1))
	mixed.Spec.Condition = nil

	for _, rule := range []*riskv1.DetectionRule{auth, mixed} {
		ts.activate(t, rule, testBase)
	}

	ts.insert(t, newTestAuth(testBase.Add(time.Minute), "alice", riskv1.Event_FAILURE, ""))
	ts.setWatermarks(t, testBase.Add(6*time.Minute))

	tx, err := ts.srv.db.BeginTx(ts.ctx, nil)
	require.Nil(t, err)
	require.Nil(t, ts.srv.saveSourceState(ts.ctx, tx, &sourceState{
		kind:   riskv1.Event_AUDIT,
		exists: true,
		epoch:  "epoch",
	}))
	require.Nil(t, tx.Commit())

	for _, rule := range []*riskv1.DetectionRule{auth, mixed} {
		ts.run(t, rule, testBase.Add(6*time.Minute))
	}

	assert.Len(t, ts.getDetections(t, auth.Metadata.Uid), 1)
	assert.Len(t, ts.getDetections(t, mixed.Metadata.Uid), 0)
	assert.Equal(t, testBase, ts.getRuleState(t, mixed.Metadata.Uid).evaluatedThrough)
}

func TestRunRuleLimit(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(1))
	ts.activate(t, rule, testBase)

	var records []*eventRecord
	for i := range maxRuleDetections + 10 {
		records = append(records, newTestAuth(testBase.Add(time.Minute), fmt.Sprintf("user-%d", i), riskv1.Event_FAILURE, ""))
	}
	ts.insert(t, records...)

	now := testBase.Add(5 * time.Minute)
	ts.setWatermarks(t, now)
	ts.run(t, rule, now)
	assert.Len(t, ts.getDetections(t, rule.Metadata.Uid), maxRuleDetections)
	assert.NotEmpty(t, ts.getRuleState(t, rule.Metadata.Uid).lastError)

	now = testBase.Add(2 * time.Hour)
	ts.insert(t, newTestAuth(testBase.Add(90*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	ts.setWatermarks(t, now)
	ts.run(t, rule, now)
	assert.Empty(t, ts.getRuleState(t, rule.Metadata.Uid).lastError)
	assert.Greater(t, len(ts.getDetections(t, rule.Metadata.Uid)), maxRuleDetections)
}

func TestSchedule(t *testing.T) {
	ts := newTestServer(t)

	enabled := newTestRule("enabled", newFailureThresholdSpec(3))
	disabled := newTestRule("disabled", newFailureThresholdSpec(3))
	disabled.Spec.IsDisabled = true
	invalid := newTestRule("invalid", &riskv1.DetectionRule_Spec{Severity: riskv1.Severity_LOW})

	ts.riskC.items = []*riskv1.DetectionRule{enabled, disabled, invalid}

	now := testBase.Add(ts.srv.lateness)
	require.Nil(t, ts.srv.schedule(ts.ctx, now))

	assert.Equal(t, testBase, ts.getRuleState(t, enabled.Metadata.Uid).evaluatedThrough)
	assert.Nil(t, ts.getRuleState(t, disabled.Metadata.Uid))

	state := ts.getRuleState(t, invalid.Metadata.Uid)
	require.NotNil(t, state)
	assert.NotEmpty(t, state.lastError)
	assert.True(t, state.evaluatedThrough.IsZero())

	revision := getRuleRevision(invalid)
	assert.Equal(t, 1, ts.srv.attempts[invalid.Metadata.Uid].failures)
	assert.False(t, ts.srv.isDue(invalid.Metadata.Uid, revision, now))
	assert.True(t, ts.srv.isDue(invalid.Metadata.Uid, revision, now.Add(time.Hour)))
	assert.True(t, ts.srv.isDue(invalid.Metadata.Uid, "changed", now))

	require.Nil(t, ts.srv.schedule(ts.ctx, now.Add(time.Minute)))
	assert.Equal(t, 2, ts.srv.attempts[invalid.Metadata.Uid].failures)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i+1)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(6*time.Minute))
	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(7*time.Minute)))
	assert.Len(t, ts.getDetections(t, enabled.Metadata.Uid), 1)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i+1)*time.Minute), "bob", riskv1.Event_FAILURE, ""))
	}
	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(7*time.Minute+10*time.Second)))
	assert.Len(t, ts.getDetections(t, enabled.Metadata.Uid), 1)

	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(8*time.Minute)))
	assert.Len(t, ts.getDetections(t, enabled.Metadata.Uid), 2)

	ts.riskC.items = []*riskv1.DetectionRule{disabled}
	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(15*time.Minute)))
	assert.Nil(t, ts.getRuleState(t, enabled.Metadata.Uid))
	assert.Len(t, ts.getDetections(t, enabled.Metadata.Uid), 2)
	assert.Len(t, ts.srv.attempts, 0)
}

func TestScheduleCatchUp(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("rule", newFailureThresholdSpec(1))
	ts.riskC.items = []*riskv1.DetectionRule{rule}
	ts.activate(t, rule, testBase)

	for day := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(day)*24*time.Hour+time.Hour), "alice", riskv1.Event_FAILURE, ""))
	}

	now := testBase.Add(3 * 24 * time.Hour)
	ts.setWatermarks(t, now)
	for day := range 3 {
		require.Nil(t, ts.srv.schedule(ts.ctx, now))
		assert.Equal(t, testBase.Add(time.Duration(day+1)*24*time.Hour), ts.getRuleState(t, rule.Metadata.Uid).evaluatedThrough)
		assert.Len(t, ts.getDetections(t, rule.Metadata.Uid), day+1)
	}
	assert.False(t, ts.srv.isDue(rule.Metadata.Uid, getRuleRevision(rule), now))
}

func TestRunRuleManyEvents(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("rule", newFailureThresholdSpec(3))
	ts.activate(t, rule, testBase)

	var records []*eventRecord
	for i := range 60 {
		records = append(records, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}
	ts.insert(t, records...)

	expected := ts.evaluate(t, rule.Spec, testBase, testBase.Add(time.Hour))
	require.Len(t, expected, 1)

	now := testBase.Add(time.Hour)
	ts.setWatermarks(t, now)
	ts.srv.maxRunEvents = 25

	for _, tst := range []struct {
		offset   time.Duration
		isBehind bool
	}{
		{offset: 25 * time.Minute, isBehind: true},
		{offset: 50 * time.Minute, isBehind: true},
		{offset: time.Hour},
	} {
		res, err := ts.srv.prepareAndRunRule(ts.ctx, rule, now)
		require.Nil(t, err)
		assert.Equal(t, tst.isBehind, res.isBehind)
		assert.Equal(t, testBase.Add(tst.offset), ts.getRuleState(t, rule.Metadata.Uid).evaluatedThrough)
	}

	detections := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, detections, 1)
	assert.Equal(t, expected[0].Status.MatchCount, detections[0].item.Status.MatchCount)
	assert.Equal(t, expected[0].Status.LastMatchAt.AsTime(), detections[0].item.Status.LastMatchAt.AsTime())
}

func TestGetRunEnd(t *testing.T) {
	ts := newTestServer(t)
	ts.srv.maxRunEvents = 5

	var records []*eventRecord
	for i := range 20 {
		records = append(records, newTestAuth(testBase.Add(time.Duration(i)*time.Second), "alice", riskv1.Event_FAILURE, ""))
	}
	ts.insert(t, records...)
	ts.insert(t, newTestEvent(riskv1.Event_ACCESS, testBase.Add(2*time.Hour), "alice", riskv1.Event_DENIED))

	for _, tst := range []struct {
		spec *riskv1.DetectionRule_Spec
		from time.Time
		to   time.Time
		end  time.Time
	}{
		{spec: newFailureThresholdSpec(3), from: testBase, to: testBase, end: testBase},
		{spec: newFailureThresholdSpec(3), from: testBase, to: testBase.Add(30 * time.Second), end: testBase.Add(30 * time.Second)},
		{spec: newFailureThresholdSpec(3), from: testBase, to: testBase.Add(time.Hour), end: testBase.Add(time.Minute)},
		{spec: newFailureThresholdSpec(3), from: testBase.Add(-time.Hour), to: testBase.Add(time.Hour), end: testBase.Add(5 * time.Second)},
		{spec: newFailureThresholdSpec(3), from: testBase.Add(time.Minute), to: testBase.Add(72 * time.Hour), end: testBase.Add(24*time.Hour + time.Minute)},
		{spec: newNewCountrySpec(), from: testBase.Add(-time.Hour), to: testBase.Add(time.Hour), end: testBase.Add(time.Hour)},
	} {
		end, err := ts.srv.getRunEnd(ts.ctx, ts.srv.db, tst.spec, tst.from, tst.to)
		require.Nil(t, err)
		assert.Equal(t, tst.end, end)
	}
}

func TestRunRuleUsers(t *testing.T) {
	ts := newTestServer(t)

	spec := newFailureThresholdSpec(1)
	spec.Condition = groupOf("admins")
	rule := newTestRule("admins", spec)

	ts.run(t, rule, testBase)
	activeFrom := ts.getRuleState(t, rule.Metadata.Uid).activeFrom

	ts.setWatermarks(t, testBase.Add(time.Hour))
	ts.run(t, rule, testBase.Add(time.Hour))
	assert.Equal(t, activeFrom, ts.getRuleState(t, rule.Metadata.Uid).evaluatedThrough)

	require.Nil(t, ts.srv.syncUsers(ts.ctx))
	ts.run(t, rule, testBase.Add(time.Hour))
	state := ts.getRuleState(t, rule.Metadata.Uid)
	assert.Equal(t, activeFrom, state.activeFrom)
	assert.True(t, state.evaluatedThrough.After(activeFrom))
}

func TestCleanup(t *testing.T) {
	ts := newTestServer(t)
	ts.srv.eventRetention = minEventRetention
	now := testBase.Add(100 * 24 * time.Hour)

	ts.insert(t,
		newTestAuth(now.Add(-32*24*time.Hour), "alice", riskv1.Event_FAILURE, ""),
		newTestAuth(now.Add(-time.Hour), "alice", riskv1.Event_FAILURE, ""),
	)
	for _, at := range []time.Time{now.Add(-32 * 24 * time.Hour), now.Add(-time.Hour)} {
		_, err := ts.srv.db.Exec(`INSERT INTO event_match (id, ts, expr) VALUES (?, ?, 1)`, at.String(), at)
		require.Nil(t, err)
	}

	rule := newTestRule("failures", newFailureThresholdSpec(1))
	for _, at := range []time.Time{now.Add(-92 * 24 * time.Hour), now.Add(-89 * 24 * time.Hour)} {
		ts.activate(t, rule, at.Add(-time.Minute))
		ts.insert(t, newTestAuth(at, "bob", riskv1.Event_FAILURE, ""))
		ts.setWatermarks(t, at.Add(time.Minute))
		ts.run(t, rule, at.Add(time.Minute))
	}
	require.Len(t, ts.getDetections(t, rule.Metadata.Uid), 2)
	assert.Equal(t, 4, ts.countEvents(t))

	countFeed := func() int {
		var ret int
		require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM detection_feed`).Scan(&ret))
		return ret
	}
	assert.Equal(t, 2, countFeed())

	require.Nil(t, ts.srv.cleanup(ts.ctx, now))

	assert.Equal(t, 1, ts.countEvents(t))
	assert.Len(t, ts.getDetections(t, rule.Metadata.Uid), 1)
	assert.Equal(t, 1, countFeed())
	assert.Equal(t, []string{now.Add(-time.Hour).String() + "/1"}, ts.getMatchHits(t))
}

func TestSyncUsers(t *testing.T) {
	ts := newTestServer(t)

	ts.coreC.users = []*corev1.User{
		{
			Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"},
			Spec: &corev1.User_Spec{
				Type:   corev1.User_Spec_HUMAN,
				Groups: []string{"admins"},
			},
		},
		{
			Metadata: &metav1.Metadata{Uid: "uid-bob", Name: "bob"},
			Spec:     &corev1.User_Spec{},
		},
	}

	require.Nil(t, ts.srv.syncUsers(ts.ctx))
	require.Nil(t, ts.srv.syncUsers(ts.ctx))

	var count int
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM dim_user`).Scan(&count))
	assert.Equal(t, 2, count)

	require.Nil(t, ts.srv.db.QueryRow(
		`SELECT COUNT(*) FROM dim_user WHERE list_has_any(groups, ['admins']) AND type = ?`,
		int32(corev1.User_Spec_HUMAN)).Scan(&count))
	assert.Equal(t, 1, count)

	ts.coreC.users = ts.coreC.users[1:]
	require.Nil(t, ts.srv.syncUsers(ts.ctx))
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM dim_user`).Scan(&count))
	assert.Equal(t, 1, count)
}

func TestRunRuleIngestedCorrection(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	now := time.Now().UTC()

	ts.activate(t, rule, now.Add(-2*time.Hour))
	ts.setWatermarks(t, now)
	ts.run(t, rule, now)

	for i := range 3 {
		ts.insert(t, newTestAuth(now.Add(-55*time.Minute+time.Duration(i)*time.Second), "alice", riskv1.Event_FAILURE, ""))
	}

	later := now.Add(6 * time.Minute)
	ts.setWatermarks(t, later)
	ts.run(t, rule, later)
	assert.Len(t, ts.getDetections(t, rule.Metadata.Uid), 1)
}

func TestRunRuleReviewed(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	uid := rule.Metadata.Uid
	ts.activate(t, rule, testBase)

	run := func(from time.Duration) {
		for i := range 3 {
			ts.insert(t, newTestAuth(testBase.Add(from+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
		}
		now := testBase.Add(from + 5*time.Minute)
		ts.setWatermarks(t, now)
		ts.run(t, rule, now)
	}

	triage := func(det *detection, req *riskv1.TriageDetectionRequest) {
		req.DetectionRefs = []*metav1.ObjectReference{getDetectionRef(det)}
		_, err := ts.srv.triageDetection(ts.newActorCtx(t), req, testBase.Add(5*time.Minute))
		require.Nil(t, err)
	}

	run(0)
	detections := ts.getDetections(t, uid)
	require.Len(t, detections, 1)
	triage(detections[0], &riskv1.TriageDetectionRequest{
		Status:  riskv1.Detection_Status_Triage_CLOSED,
		Verdict: riskv1.Detection_Status_Triage_FALSE_POSITIVE,
		Reason:  "test",
	})

	run(10 * time.Minute)
	detections = ts.getDetections(t, uid)
	require.Len(t, detections, 2)
	assert.Equal(t, riskv1.Detection_Status_Triage_FALSE_POSITIVE, detections[0].item.Status.Triage.Verdict)
	assert.Equal(t, riskv1.Detection_Status_CLOSED, detections[0].getState(testBase.Add(15*time.Minute)))
	assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, detections[1].item.Status.Triage.Status)
	triage(detections[1], &riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_INVESTIGATING,
	})

	run(20 * time.Minute)
	detections = ts.getDetections(t, uid)
	require.Len(t, detections, 2)
	assert.Equal(t, uint32(2), detections[1].item.Status.MatchCount)

	ts.insert(t, newTestAuth(testBase.Add(90*time.Second), "alice", riskv1.Event_FAILURE, ""))
	ts.run(t, rule, testBase.Add(25*time.Minute))
	detections = ts.getDetections(t, uid)
	assert.Len(t, detections, 2)
	assert.Equal(t, uint32(1), detections[0].item.Status.MatchCount)
}

func TestRunRuleReactivation(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	rule.Spec.MergePeriod = minutes(60)
	uid := rule.Metadata.Uid
	ts.activate(t, rule, testBase)

	insert := func(from time.Duration) {
		for i := range 3 {
			ts.insert(t, newTestAuth(testBase.Add(from+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
		}
	}

	insert(0)
	ts.setWatermarks(t, testBase.Add(5*time.Minute))
	ts.run(t, rule, testBase.Add(5*time.Minute))
	require.Len(t, ts.getDetections(t, uid), 1)

	require.Nil(t, ts.srv.cleanupRuleStates(ts.ctx, nil))
	insert(30 * time.Minute)
	ts.run(t, rule, testBase.Add(90*time.Minute).Add(ts.srv.lateness))

	insert(90 * time.Minute)
	ts.setWatermarks(t, testBase.Add(95*time.Minute))
	ts.run(t, rule, testBase.Add(95*time.Minute))
	detections := ts.getDetections(t, uid)
	require.Len(t, detections, 2)
	assert.Equal(t, testBase.Add(92*time.Minute), detections[1].item.Status.FirstMatchAt.AsTime())
}

func TestRunRuleRiskEdited(t *testing.T) {
	ts := newTestServer(t)

	spec := newFailureThresholdSpec(3)
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{
		Target:   riskv1.EntityRisk_USER,
		Duration: minutes(15),
	}
	rule := newTestRule("failures", spec)
	ts.activate(t, rule, testBase)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i+1)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}
	ts.setWatermarks(t, testBase.Add(4*time.Minute))
	ts.run(t, rule, testBase.Add(4*time.Minute))

	detections := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, detections, 1)
	assert.Equal(t, testBase.Add(18*time.Minute), detections[0].item.Status.ExpiresAt.AsTime())

	rule.Spec.Risk = nil
	ts.insert(t, newTestAuth(testBase.Add(5*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	ts.setWatermarks(t, testBase.Add(6*time.Minute))
	ts.run(t, rule, testBase.Add(6*time.Minute))

	detections = ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, detections, 2)
	assert.Equal(t, testBase.Add(18*time.Minute), detections[0].item.Status.ExpiresAt.AsTime())
	assert.Equal(t, uint32(1), detections[0].item.Status.MatchCount)
	assert.Equal(t, testBase.Add(5*time.Minute), detections[1].item.Status.FirstMatchAt.AsTime())
	assert.Equal(t, testBase.Add(5*time.Minute+24*time.Hour), detections[1].item.Status.ExpiresAt.AsTime())
}

func TestRunRuleLimitWarning(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(1))
	ts.activate(t, rule, testBase)

	var records []*eventRecord
	for i := range maxRuleDetections + 1 {
		records = append(records, newTestAuth(testBase.Add(time.Minute), fmt.Sprintf("user-%d", i), riskv1.Event_FAILURE, ""))
	}
	ts.insert(t, records...)

	for i, itm := range []struct {
		at         time.Duration
		isExceeded bool
	}{
		{at: 5 * time.Minute, isExceeded: true},
		{at: 6 * time.Minute, isExceeded: true},
		{at: 64 * time.Minute, isExceeded: true},
		{at: 66 * time.Minute},
	} {
		now := testBase.Add(itm.at)
		ts.setWatermarks(t, now)
		ts.run(t, rule, now)
		assert.Len(t, ts.getDetections(t, rule.Metadata.Uid), maxRuleDetections)
		assert.Equal(t, itm.isExceeded, ts.getRuleState(t, rule.Metadata.Uid).lastError != "", "%d", i)
	}
}

func TestSyncUsersMany(t *testing.T) {
	ts := newRiskTestServer(t)

	const count = usersPageSize + 5
	names := make(map[string]bool)
	for range count {
		names[ts.createUser(t).Metadata.Name] = true
	}
	require.Nil(t, ts.srv.syncUsers(ts.ctx))

	require.Nil(t, queryRows(ts.ctx, ts.srv.db, `SELECT name FROM dim_user`, nil, func(row rowScanner) error {
		var name string
		if err := row.Scan(&name); err != nil {
			return err
		}
		delete(names, name)
		return nil
	}))
	assert.Len(t, names, 0)
}

func TestRunRuleRetracted(t *testing.T) {
	ts := newTestServer(t)

	spec := newBruteForceSpec()
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER}
	rule := newTestRule("brute-force", spec)
	uid := rule.Metadata.Uid
	ts.activate(t, rule, testBase)

	insert := func(user string, outcome riskv1.Event_Outcome, offsets ...time.Duration) {
		for _, offset := range offsets {
			ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), user, outcome, ""))
		}
	}
	run := func(offset time.Duration) {
		ts.setWatermarks(t, testBase.Add(offset*time.Minute))
		ts.run(t, rule, testBase.Add(offset*time.Minute))
	}
	getRisks := func(offset time.Duration) []string {
		risks, err := ts.srv.listEntityRisk(ts.ctx, &riskv1.ListEntityRiskOptions{}, testBase.Add(offset*time.Minute))
		require.Nil(t, err)
		var ret []string
		for _, risk := range risks.Items {
			ret = append(ret, risk.EntityRef.Uid)
		}
		slices.Sort(ret)
		return ret
	}

	users := []string{"alice", "bob", "carol", "dave"}
	for _, user := range users {
		insert(user, riskv1.Event_FAILURE, 1, 2, 4)
		insert(user, riskv1.Event_SUCCESS, 5)
	}
	run(6)
	detections := ts.getDetections(t, uid)
	require.Len(t, detections, 4)
	assert.Len(t, getRisks(6), 4)

	byUser := func() map[string]*detection {
		ret := make(map[string]*detection)
		for _, det := range ts.getDetections(t, uid) {
			ret[det.item.Status.UserRef.Name] = det
		}
		return ret
	}
	_, err := ts.srv.triageDetection(ts.newActorCtx(t), &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{getDetectionRef(byUser()["carol"])},
		Status:        riskv1.Detection_Status_Triage_CLOSED,
		Verdict:       riskv1.Detection_Status_Triage_TRUE_POSITIVE,
		Reason:        "test",
	}, testBase.Add(6*time.Minute))
	require.Nil(t, err)
	before := byUser()

	insert("alice", riskv1.Event_SUCCESS, 3)
	insert("bob", riskv1.Event_FAILURE, 3)
	insert("carol", riskv1.Event_SUCCESS, 3)
	run(7)

	after := byUser()
	require.Len(t, after, 4)
	for _, user := range users {
		assert.Equal(t, user == "alice", after[user].isRetracted, user)
		assert.Equal(t, before[user].item.Metadata.Uid, after[user].item.Metadata.Uid)
	}
	assert.Equal(t, riskv1.Detection_Status_RETRACTED, after["alice"].getState(testBase.Add(7*time.Minute)))
	assert.NotEqual(t, before["alice"].item.Metadata.ResourceVersion, after["alice"].item.Metadata.ResourceVersion)
	assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, after["alice"].item.Status.Triage.Status)
	assert.True(t, pbutils.IsEqual(before["carol"].item, after["carol"].item))
	assert.True(t, pbutils.IsEqual(before["dave"].item, after["dave"].item))
	assert.Equal(t, []string{"uid-bob", "uid-dave"}, getRisks(7))

	var eventBytes []byte
	require.Nil(t, ts.srv.db.QueryRow(`SELECT event FROM detection_feed ORDER BY seq DESC LIMIT 1`).Scan(&eventBytes))
	event := &rmetav1.WatchEvent_Event{}
	require.Nil(t, pbutils.Unmarshal(eventBytes, event))
	newItem, oldItem := &riskv1.Detection{}, &riskv1.Detection{}
	require.Nil(t, event.GetUpdate().NewItem.UnmarshalTo(newItem))
	require.Nil(t, event.GetUpdate().OldItem.UnmarshalTo(oldItem))
	assert.True(t, pbutils.IsEqual(after["alice"].getProto(testBase.Add(7*time.Minute)), newItem))
	assert.True(t, pbutils.IsEqual(before["alice"].getProto(testBase.Add(7*time.Minute)), oldItem))

	insert("alice", riskv1.Event_FAILURE, 8, 9, 10)
	insert("alice", riskv1.Event_SUCCESS, 11)
	run(12)
	detections = ts.getDetections(t, uid)
	require.Len(t, detections, 5)
	assert.True(t, pbutils.IsEqual(after["alice"].getProto(testBase.Add(12*time.Minute)),
		detections[slices.IndexFunc(detections, func(det *detection) bool {
			return det.item.Metadata.Uid == after["alice"].item.Metadata.Uid
		})].getProto(testBase.Add(12*time.Minute))))
	assert.Equal(t, testBase.Add(11*time.Minute), detections[4].item.Status.FirstMatchAt.AsTime())
	assert.False(t, detections[4].isRetracted)
	assert.Equal(t, []string{"uid-alice", "uid-bob", "uid-dave"}, getRisks(12))
}

func TestRunRuleRetractedUsers(t *testing.T) {
	ts := newTestServer(t)

	spec := newBruteForceSpec()
	spec.Condition = groupOf("admins")
	rule := newTestRule("brute-force", spec)
	ts.activate(t, rule, testBase)

	alice := &corev1.User{
		Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"},
		Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN, Groups: []string{"admins"}},
	}
	ts.coreC.users = []*corev1.User{alice}
	require.Nil(t, ts.srv.syncUsers(ts.ctx))

	for _, offset := range []time.Duration{1, 2, 4} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}
	ts.insert(t, newTestAuth(testBase.Add(5*time.Minute), "alice", riskv1.Event_SUCCESS, ""))
	ts.setWatermarks(t, testBase.Add(6*time.Minute))
	ts.run(t, rule, testBase.Add(6*time.Minute))
	require.Len(t, ts.getDetections(t, rule.Metadata.Uid), 1)

	alice.Spec.Groups = nil
	require.Nil(t, ts.srv.syncUsers(ts.ctx))
	ts.insert(t, newTestAuth(testBase.Add(3*time.Minute), "bob", riskv1.Event_SUCCESS, ""))
	ts.run(t, rule, testBase.Add(7*time.Minute))

	detections := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, detections, 1)
	assert.False(t, detections[0].isRetracted)
}
