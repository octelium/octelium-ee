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
	uid := rule.Metadata.Uid

	ts.run(t, rule, testBase.Add(ts.srv.lateness))
	state := ts.getRuleState(t, uid)
	assert.Equal(t, testBase, state.evaluatedThrough)
	assert.Equal(t, testBase, state.activeFrom)
	assert.Equal(t, getRevision(rule.Spec), state.revision)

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
	assert.Equal(t, getRevision(rule.Spec), detections[0].revision)
	assert.Equal(t, uint32(3), det.Status.GetThreshold().Count)
	assert.Equal(t, testBase, det.Status.FirstEventAt.AsTime())
	assert.Equal(t, testBase.Add(7*time.Minute), det.Status.LastEventAt.AsTime())
	assert.Equal(t, riskv1.Detection_Status_Review_OPEN, det.Status.Review.State)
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
	assert.Equal(t, uint32(4), detections[0].item.Status.GetThreshold().Count)
	assert.Equal(t, det.Metadata.ResourceVersion, detections[0].item.Metadata.LastResourceVersion)
	assert.NotNil(t, detections[0].item.Metadata.UpdatedAt)
	full, err := ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Uid: det.Metadata.Uid})
	require.Nil(t, err)
	assert.Len(t, full.Status.Events, 7)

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
		assert.Equal(t, testBase.Add(time.Duration(2+60*i)*time.Minute), det.firstMatchAt)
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

func TestGetRevision(t *testing.T) {
	spec := newFailureThresholdSpec(3)
	revision := getRevision(spec)

	spec.Severity = riskv1.Severity_LOW
	spec.MitreTechniqueIDs = []string{"T1078"}
	spec.IsDisabled = true
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{}
	spec.MergePeriod = minutes(10)
	assert.Equal(t, revision, getRevision(spec))

	filter := spec.Filter
	spec.Filter = allOf(filter, &riskv1.EventFilter{Type: &riskv1.EventFilter_Match{Match: "true"}})
	withMatch := getRevision(spec)
	assert.NotEqual(t, revision, withMatch)
	spec.Filter.GetAll().Of[1] = &riskv1.EventFilter{Type: &riskv1.EventFilter_Match{Match: "false"}}
	assert.NotEqual(t, withMatch, getRevision(spec))

	spec.Filter = filter
	assert.Equal(t, revision, getRevision(spec))
	spec.GetThreshold().MinCount = 4
	assert.NotEqual(t, revision, getRevision(spec))

	travel := newTravelSpec()
	revision = getRevision(travel)
	travel.Risk = &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_SESSION}
	assert.NotEqual(t, revision, getRevision(travel))
}

func TestRunRuleRevision(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(2))
	uid := rule.Metadata.Uid
	oldRevision := getRevision(rule.Spec)

	ts.activate(t, rule, testBase)
	for _, offset := range []time.Duration{1, 6, 7} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(11*time.Minute))
	ts.run(t, rule, testBase.Add(11*time.Minute))
	require.Len(t, ts.getDetections(t, uid), 1)

	rule.Spec.Severity = riskv1.Severity_CRITICAL
	rule.Spec.GetThreshold().Window = minutes(10)
	newRevision := getRevision(rule.Spec)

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

func TestRunRulePartial(t *testing.T) {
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
	assert.True(t, hasGap(gaps, testBase.Add(-40*24*time.Hour), testBase.Add(-39*24*time.Hour)))

	ts.setWatermarks(t, testBase.Add(16*time.Minute))
	for _, rule := range []*riskv1.DetectionRule{threshold, newCountry} {
		ts.run(t, rule, testBase.Add(16*time.Minute))
	}

	detections := ts.getDetections(t, threshold.Metadata.Uid)
	require.Len(t, detections, 1)
	assert.False(t, detections[0].item.Status.IsPartial)

	detections = ts.getDetections(t, newCountry.Metadata.Uid)
	require.Len(t, detections, 1)
	assert.True(t, detections[0].item.Status.IsPartial)
}

func TestRunRuleWatermark(t *testing.T) {
	ts := newTestServer(t)
	auth := newTestRule("auth", newFailureThresholdSpec(1))
	mixed := newTestRule("mixed", newFailureThresholdSpec(1))
	mixed.Spec.Filter = nil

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

	revision := getRevision(invalid.Spec)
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
	assert.False(t, ts.srv.isDue(rule.Metadata.Uid, getRevision(rule.Spec), now))
}

func TestRunRuleUsers(t *testing.T) {
	ts := newTestServer(t)

	spec := newFailureThresholdSpec(1)
	spec.Filter = groupOf("admins")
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
	for _, at := range []time.Time{now.Add(-91 * 24 * time.Hour), now.Add(-89 * 24 * time.Hour)} {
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

	review := func(det *detection, state riskv1.Detection_Status_Review_State) {
		_, err := ts.srv.reviewDetection(ts.ctx, &riskv1.ReviewDetectionRequest{
			DetectionRefs: []*metav1.ObjectReference{getDetectionRef(det)},
			State:         state,
		}, testBase.Add(5*time.Minute))
		require.Nil(t, err)
	}

	run(0)
	detections := ts.getDetections(t, uid)
	require.Len(t, detections, 1)
	review(detections[0], riskv1.Detection_Status_Review_FALSE_POSITIVE)

	run(10 * time.Minute)
	detections = ts.getDetections(t, uid)
	require.Len(t, detections, 2)
	assert.Equal(t, riskv1.Detection_Status_Review_FALSE_POSITIVE, detections[0].item.Status.Review.State)
	assert.Equal(t, riskv1.Detection_Status_Review_OPEN, detections[1].item.Status.Review.State)
	review(detections[1], riskv1.Detection_Status_Review_ACKNOWLEDGED)

	run(20 * time.Minute)
	require.Len(t, ts.getDetections(t, uid), 2)

	ts.insert(t, newTestAuth(testBase.Add(90*time.Second), "alice", riskv1.Event_FAILURE, ""))
	ts.run(t, rule, testBase.Add(25*time.Minute))
	assert.Len(t, ts.getDetections(t, uid), 2)
}

func TestRunRuleReactivation(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))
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

	require.Nil(t, ts.srv.cleanupRuleStates(ts.ctx, map[string]bool{}, testBase.Add(5*time.Minute)))
	insert(30 * time.Minute)
	ts.run(t, rule, testBase.Add(90*time.Minute).Add(ts.srv.lateness))

	insert(90 * time.Minute)
	ts.setWatermarks(t, testBase.Add(95*time.Minute))
	ts.run(t, rule, testBase.Add(95*time.Minute))
	detections := ts.getDetections(t, uid)
	require.Len(t, detections, 2)
	assert.Equal(t, testBase.Add(92*time.Minute), detections[1].firstMatchAt)
}

func TestRunRuleRiskEdited(t *testing.T) {
	ts := newTestServer(t)

	spec := newFailureThresholdSpec(3)
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{
		Target:   riskv1.EntityRisk_USER,
		Duration: minutes(5),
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
	assert.Equal(t, testBase.Add(8*time.Minute), detections[0].item.Status.Risk.ExpiresAt.AsTime())

	rule.Spec.Risk = nil
	ts.insert(t, newTestAuth(testBase.Add(5*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	ts.setWatermarks(t, testBase.Add(6*time.Minute))
	ts.run(t, rule, testBase.Add(6*time.Minute))

	detections = ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, detections, 1)
	assert.Equal(t, testBase.Add(5*time.Minute), detections[0].item.Status.LastEventAt.AsTime())
	assert.Equal(t, testBase.Add(10*time.Minute), detections[0].item.Status.Risk.ExpiresAt.AsTime())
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

	users, err := ts.srv.getDimUsers(ts.ctx)
	require.Nil(t, err)
	for _, usr := range users {
		delete(names, usr.name)
	}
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
		risks, err := listEntityRisks(ts.ctx, ts.srv.db, `expires_at > $1 ORDER BY uid`,
			[]any{testBase.Add(offset * time.Minute)})
		require.Nil(t, err)
		var ret []string
		for _, risk := range risks {
			ret = append(ret, risk.uid)
		}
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
	_, err := ts.srv.reviewDetection(ts.ctx, &riskv1.ReviewDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{getDetectionRef(byUser()["carol"])},
		State:         riskv1.Detection_Status_Review_TRUE_POSITIVE,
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
		assert.Equal(t, user == "alice", after[user].item.Status.IsRetracted, user)
		assert.Equal(t, before[user].item.Metadata.Uid, after[user].item.Metadata.Uid)
	}
	assert.NotEqual(t, before["alice"].item.Metadata.ResourceVersion, after["alice"].item.Metadata.ResourceVersion)
	assert.Equal(t, riskv1.Detection_Status_Review_OPEN, after["alice"].item.Status.Review.State)
	assert.True(t, pbutils.IsEqual(before["dave"].item, after["dave"].item))
	assert.Equal(t, []string{"uid-bob", "uid-carol", "uid-dave"}, getRisks(7))

	var eventBytes []byte
	require.Nil(t, ts.srv.db.QueryRow(`SELECT event FROM detection_feed ORDER BY seq DESC LIMIT 1`).Scan(&eventBytes))
	event := &rmetav1.WatchEvent_Event{}
	require.Nil(t, pbutils.Unmarshal(eventBytes, event))
	newItem, oldItem := &riskv1.Detection{}, &riskv1.Detection{}
	require.Nil(t, event.GetUpdate().NewItem.UnmarshalTo(newItem))
	require.Nil(t, event.GetUpdate().OldItem.UnmarshalTo(oldItem))
	assert.True(t, pbutils.IsEqual(after["alice"].item, newItem))
	assert.True(t, pbutils.IsEqual(before["alice"].item, oldItem))

	insert("alice", riskv1.Event_FAILURE, 8, 9, 10)
	insert("alice", riskv1.Event_SUCCESS, 11)
	run(12)
	detections = ts.getDetections(t, uid)
	require.Len(t, detections, 5)
	assert.True(t, pbutils.IsEqual(after["alice"].item, detections[slices.IndexFunc(detections, func(det *detection) bool {
		return det.item.Metadata.Uid == after["alice"].item.Metadata.Uid
	})].item))
	assert.Equal(t, testBase.Add(11*time.Minute), detections[4].firstMatchAt)
	assert.False(t, detections[4].item.Status.IsRetracted)
	assert.Len(t, getRisks(12), 4)
}

func TestRunRuleRetractedUsers(t *testing.T) {
	ts := newTestServer(t)

	spec := newBruteForceSpec()
	spec.Filter = groupOf("admins")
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
	assert.False(t, detections[0].item.Status.IsRetracted)
}
