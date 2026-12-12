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
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAssignMatches(t *testing.T) {
	idx := 0
	newUID := func() string {
		idx++
		return fmt.Sprintf("sig-%d", idx)
	}

	newMatch := func(occurrence, groupKey string, offset time.Duration) *match {
		return &match{
			occurrence: occurrence,
			groupKey:   groupKey,
			triggerAt:  testBase.Add(offset),
		}
	}

	existing := &signalRange{
		uid:          "existing",
		groupKey:     "alice",
		firstTrigger: testBase.Add(-2 * time.Hour),
		lastTrigger:  testBase.Add(-30 * time.Minute),
	}

	matches := []*match{
		newMatch("m3", "alice", 3*time.Hour),
		newMatch("m1", "alice", 0),
		newMatch("m2", "alice", 50*time.Minute),
		newMatch("m4", "bob", 0),
		newMatch("m5", "carol", 0),
	}

	ranges := assignMatches([]*signalRange{existing}, map[string]string{"m5": "previous"},
		matches, time.Hour, newUID)

	byOccurrence := make(map[string]*match)
	for _, m := range matches {
		byOccurrence[m.occurrence] = m
	}

	assert.Equal(t, "existing", byOccurrence["m1"].signalUID)
	assert.Equal(t, "existing", byOccurrence["m2"].signalUID)
	assert.Equal(t, "sig-2", byOccurrence["m3"].signalUID)
	assert.Equal(t, "sig-1", byOccurrence["m4"].signalUID)
	assert.Equal(t, "previous", byOccurrence["m5"].signalUID)

	assert.Len(t, ranges, 3)
	assert.Equal(t, testBase.Add(50*time.Minute), existing.lastTrigger)
	assert.False(t, ranges[0].isNew)
	assert.True(t, ranges[1].isNew)
	assert.True(t, ranges[2].isNew)

	matches = []*match{newMatch("m6", "alice", 0)}
	assignMatches(nil, nil, matches, 0, newUID)
	assert.Equal(t, "sig-3", matches[0].signalUID)
}

func TestAggregateSignal(t *testing.T) {
	det := newTestDetection("det", newFailureThresholdSpec(3))

	sig := newSignal(det, "sig")
	assert.Equal(t, "det", sig.Spec.DetectionRef.Name)
	assert.Equal(t, riskv1.Severity_HIGH, sig.Spec.Severity)

	aggregateSignal(sig, nil)
	assert.Equal(t, riskv1.Signal_Status_RETRACTED, sig.Status.State)

	var evidence []string
	for i := range 30 {
		evidence = append(evidence, fmt.Sprintf("ev-%d", i))
	}

	matches := []*match{
		{
			triggerAt: testBase.Add(5 * time.Minute),
			firstAt:   testBase.Add(5 * time.Minute),
			lastAt:    testBase.Add(9 * time.Minute),
			refs:      matchRefs{userUID: "uid-alice", userName: "alice", sourceIP: "203.0.113.7"},
			measures:  []*riskv1.Signal_Spec_Measure{{Name: "count", Value: 7}},
			evidence:  append([]string{"latest"}, evidence[:15]...),
		},
		{
			triggerAt: testBase,
			firstAt:   testBase.Add(time.Minute),
			lastAt:    testBase.Add(2 * time.Minute),
			refs:      matchRefs{userUID: "uid-bob", userName: "bob"},
			measures:  []*riskv1.Signal_Spec_Measure{{Name: "count", Value: 3}},
			evidence:  evidence[10:],
			isPartial: true,
		},
	}

	aggregateSignal(sig, matches)
	assert.Equal(t, riskv1.Signal_Status_ACTIVE, sig.Status.State)
	assert.Equal(t, riskv1.Signal_Status_PARTIAL, sig.Status.Coverage)
	assert.Equal(t, uint32(2), sig.Spec.MatchCount)
	assert.Equal(t, testBase.Add(time.Minute), sig.Spec.FirstEventAt.AsTime())
	assert.Equal(t, testBase.Add(9*time.Minute), sig.Spec.LastEventAt.AsTime())
	assert.Equal(t, "alice", sig.Spec.UserRef.Name)
	assert.Equal(t, "User", sig.Spec.UserRef.Kind)
	assert.Nil(t, sig.Spec.SessionRef)
	assert.Equal(t, "203.0.113.7", sig.Spec.SourceIP)
	assert.Equal(t, float64(7), sig.Spec.Measures[0].Value)
	assert.Len(t, sig.Spec.Evidence, maxEvidence)
	assert.Equal(t, "latest", sig.Spec.Evidence[0].Id)

	ids := make(map[string]bool)
	for _, ev := range sig.Spec.Evidence {
		assert.False(t, ids[ev.Id])
		ids[ev.Id] = true
	}
}

type testSignalRow struct {
	uid        string
	state      riskv1.Signal_Status_State
	matchCount uint32
}

func (ts *testServer) getSignals(t *testing.T, detectionUID string) []*testSignalRow {
	t.Helper()

	rows, err := ts.srv.db.Query(
		`SELECT uid, state, match_count FROM signal WHERE detection_uid = ? ORDER BY first_trigger_at`, detectionUID)
	require.Nil(t, err)
	defer rows.Close()

	var ret []*testSignalRow
	for rows.Next() {
		row := &testSignalRow{}
		var state int32
		require.Nil(t, rows.Scan(&row.uid, &state, &row.matchCount))
		row.state = riskv1.Signal_Status_State(state)
		ret = append(ret, row)
	}

	return ret
}

func (ts *testServer) countMatches(t *testing.T, detectionUID string) int {
	t.Helper()

	var ret int
	require.Nil(t, ts.srv.db.QueryRow(
		`SELECT COUNT(*) FROM match WHERE detection_uid = ?`, detectionUID).Scan(&ret))
	return ret
}

func TestRunDetection(t *testing.T) {
	ts := newTestServer(t)
	det := newTestDetection("failures", newFailureThresholdSpec(3))
	uid := det.Metadata.Uid

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, time.Time{}, time.Time{}, testBase.Add(3*time.Minute)))
	state, err := ts.srv.getDetectionState(ts.ctx, uid)
	require.Nil(t, err)
	assert.Equal(t, testBase, state.evaluatedThrough)

	var bucket1 []string
	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
		record := newTestAuth(testBase.Add(5*time.Minute+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, "")
		bucket1 = append(bucket1, record.ev.Id)
		ts.insert(t, record)
	}

	now := testBase.Add(12 * time.Minute)
	watermark := testBase.Add(11 * time.Minute)

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, watermark, time.Time{}, now))

	state, err = ts.srv.getDetectionState(ts.ctx, uid)
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(10*time.Minute), state.evaluatedThrough)
	assert.Equal(t, now, state.lastRunAt)

	signals := ts.getSignals(t, uid)
	require.Len(t, signals, 1)
	assert.Equal(t, riskv1.Signal_Status_ACTIVE, signals[0].state)
	assert.Equal(t, uint32(2), signals[0].matchCount)
	assert.Equal(t, 2, ts.countMatches(t, uid))
	signalUID := signals[0].uid

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, watermark, time.Time{}, now))
	assert.Equal(t, 2, ts.countMatches(t, uid))

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, watermark, testBase.Add(time.Minute), now))
	signals = ts.getSignals(t, uid)
	require.Len(t, signals, 1)
	assert.Equal(t, signalUID, signals[0].uid)
	assert.Equal(t, uint32(2), signals[0].matchCount)
	assert.Equal(t, 2, ts.countMatches(t, uid))

	_, err = ts.srv.db.Exec(fmt.Sprintf(`DELETE FROM event WHERE id IN (%s)`, placeholders(len(bucket1))),
		bucket1[0], bucket1[1], bucket1[2])
	require.Nil(t, err)

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, watermark, testBase.Add(5*time.Minute), now))
	signals = ts.getSignals(t, uid)
	require.Len(t, signals, 1)
	assert.Equal(t, signalUID, signals[0].uid)
	assert.Equal(t, riskv1.Signal_Status_ACTIVE, signals[0].state)
	assert.Equal(t, uint32(1), signals[0].matchCount)

	_, err = ts.srv.db.Exec(`DELETE FROM event`)
	require.Nil(t, err)

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, watermark, testBase, now))
	signals = ts.getSignals(t, uid)
	require.Len(t, signals, 1)
	assert.Equal(t, riskv1.Signal_Status_RETRACTED, signals[0].state)
	assert.Equal(t, uint32(0), signals[0].matchCount)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(3*time.Hour+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(4*time.Hour), testBase.Add(-time.Hour), testBase.Add(4*time.Hour)))
	state, err = ts.srv.getDetectionState(ts.ctx, uid)
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(4*time.Hour), state.evaluatedThrough)

	signals = ts.getSignals(t, uid)
	require.Len(t, signals, 2)
	assert.Equal(t, riskv1.Signal_Status_ACTIVE, signals[1].state)
	assert.NotEqual(t, signalUID, signals[1].uid)
}

func TestRunDetectionPartial(t *testing.T) {
	ts := newTestServer(t)
	det := newTestDetection("failures", newFailureThresholdSpec(1))

	require.Nil(t, ts.srv.saveDetectionState(ts.ctx, ts.srv.db, &detectionState{
		uid:              det.Metadata.Uid,
		evaluatedThrough: testBase,
	}))

	ts.insert(t, newTestAuth(testBase.Add(time.Minute), "alice", riskv1.Event_FAILURE, ""))

	_, err := ts.srv.db.Exec(`INSERT INTO coverage_gap (kind, reason, from_ts, to_ts, detected_at) VALUES (?, ?, ?, ?, ?)`,
		int32(riskv1.Event_AUTHENTICATION), int32(riskv1.GetStatusResponse_Gap_RESET),
		testBase.Add(2*time.Minute), testBase.Add(3*time.Minute), testBase)
	require.Nil(t, err)

	isPartial, err := ts.srv.hasGap(ts.ctx, testBase.Add(5*time.Minute), testBase.Add(10*time.Minute))
	require.Nil(t, err)
	assert.False(t, isPartial)

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(6*time.Minute), time.Time{}, testBase.Add(6*time.Minute)))

	sig, err := ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{})
	require.Nil(t, err)
	require.Len(t, sig.Items, 1)
	assert.Equal(t, riskv1.Signal_Status_PARTIAL, sig.Items[0].Status.Coverage)
}

func TestSchedule(t *testing.T) {
	ts := newTestServer(t)

	enabled := newTestDetection("enabled", newFailureThresholdSpec(3))
	disabled := newTestDetection("disabled", newFailureThresholdSpec(3))
	disabled.Spec.IsDisabled = true
	invalid := newTestDetection("invalid", &riskv1.Detection_Spec{Severity: riskv1.Severity_LOW})

	ts.riskC.items = []*riskv1.Detection{enabled, disabled, invalid}

	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(time.Minute)))

	state, err := ts.srv.getDetectionState(ts.ctx, enabled.Metadata.Uid)
	require.Nil(t, err)
	assert.Equal(t, testBase, state.evaluatedThrough)

	state, err = ts.srv.getDetectionState(ts.ctx, disabled.Metadata.Uid)
	require.Nil(t, err)
	assert.Nil(t, state)

	assert.False(t, ts.srv.isDue(invalid.Metadata.Uid, testBase.Add(time.Minute)))
	assert.True(t, ts.srv.isDue(invalid.Metadata.Uid, testBase.Add(time.Hour)))

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i+1)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(6*time.Minute))
	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(7*time.Minute)))

	assert.Len(t, ts.getSignals(t, enabled.Metadata.Uid), 1)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i+1)*time.Minute), "bob", riskv1.Event_FAILURE, ""))
	}

	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(8*time.Minute)))
	assert.Len(t, ts.getSignals(t, enabled.Metadata.Uid), 2)
	assert.Equal(t, 2, ts.countMatches(t, enabled.Metadata.Uid))

	ts.riskC.items = []*riskv1.Detection{disabled}
	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(9*time.Minute)))

	state, err = ts.srv.getDetectionState(ts.ctx, enabled.Metadata.Uid)
	require.Nil(t, err)
	assert.Nil(t, state)
	assert.Equal(t, 0, ts.countMatches(t, enabled.Metadata.Uid))
	assert.Len(t, ts.getSignals(t, enabled.Metadata.Uid), 2)
}

func TestCleanup(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(100 * 24 * time.Hour)

	ts.insert(t,
		newTestAuth(now.Add(-31*24*time.Hour), "alice", riskv1.Event_FAILURE, ""),
		newTestAuth(now.Add(-time.Hour), "alice", riskv1.Event_FAILURE, ""),
	)

	det := newTestDetection("failures", newFailureThresholdSpec(1))
	require.Nil(t, ts.srv.saveDetectionState(ts.ctx, ts.srv.db, &detectionState{
		uid:              det.Metadata.Uid,
		evaluatedThrough: alignDown(now.Add(-91*24*time.Hour), 5*time.Minute),
	}))
	ts.insert(t, newTestAuth(now.Add(-91*24*time.Hour), "bob", riskv1.Event_FAILURE, ""))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, now.Add(-90*24*time.Hour),
		time.Time{}, now.Add(-90*24*time.Hour)))
	require.Len(t, ts.getSignals(t, det.Metadata.Uid), 1)

	assert.Equal(t, 3, ts.countEvents(t))

	require.Nil(t, ts.srv.cleanup(ts.ctx, now))

	assert.Equal(t, 1, ts.countEvents(t))
	assert.Len(t, ts.getSignals(t, det.Metadata.Uid), 0)
	assert.Equal(t, 0, ts.countMatches(t, det.Metadata.Uid))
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
