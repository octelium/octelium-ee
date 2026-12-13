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
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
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
			firstAt:    testBase.Add(offset),
			lastAt:     testBase.Add(offset),
		}
	}

	existing := &signalRange{
		uid:      "existing",
		groupKey: "alice",
		firstAt:  testBase.Add(-2 * time.Hour),
		lastAt:   testBase.Add(-30 * time.Minute),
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
	assert.Equal(t, testBase.Add(50*time.Minute), existing.lastAt)
	assert.False(t, ranges[0].isNew)
	assert.True(t, ranges[1].isNew)
	assert.True(t, ranges[2].isNew)

	matches = []*match{newMatch("m6", "alice", 0)}
	assignMatches(nil, nil, matches, 0, newUID)
	assert.Equal(t, "sig-3", matches[0].signalUID)

	first := &match{
		occurrence: "first",
		groupKey:   "alice",
		triggerAt:  testBase,
		firstAt:    testBase.Add(4 * time.Minute),
		lastAt:     testBase.Add(4*time.Minute + 59*time.Second),
	}
	second := &match{
		occurrence: "second",
		groupKey:   "alice",
		triggerAt:  testBase.Add(5 * time.Minute),
		firstAt:    testBase.Add(5 * time.Minute),
		lastAt:     testBase.Add(5 * time.Minute),
	}
	ranges = assignMatches(nil, nil, []*match{second, first}, 2*time.Minute, newUID)
	require.Len(t, ranges, 1)
	assert.Equal(t, first.signalUID, second.signalUID)
	assert.Equal(t, testBase.Add(4*time.Minute), ranges[0].firstAt)
	assert.Equal(t, testBase.Add(5*time.Minute), ranges[0].lastAt)

	third := &match{
		occurrence: "third",
		groupKey:   "alice",
		triggerAt:  testBase.Add(10 * time.Minute),
		firstAt:    testBase.Add(10 * time.Minute),
		lastAt:     testBase.Add(10 * time.Minute),
	}
	assignMatches(ranges, nil, []*match{third}, 2*time.Minute, newUID)
	assert.NotEqual(t, first.signalUID, third.signalUID)
}

func TestAssignMatchesManyGroups(t *testing.T) {
	var matches []*match
	for i := range 20000 {
		matches = append(matches, &match{
			occurrence: fmt.Sprintf("m-%d", i),
			groupKey:   fmt.Sprintf("g-%d", i),
			triggerAt:  testBase,
			firstAt:    testBase,
			lastAt:     testBase,
		})
	}

	idx := 0
	startedAt := time.Now()
	ranges := assignMatches(nil, nil, matches, time.Hour, func() string {
		idx++
		return fmt.Sprintf("sig-%d", idx)
	})
	assert.Len(t, ranges, 20000)
	assert.Less(t, time.Since(startedAt), 5*time.Second)
}

func TestGetSignalName(t *testing.T) {
	name := getSignalName("detection")
	assert.True(t, strings.HasPrefix(name, "detection-"))
	assert.Len(t, name, len("detection-")+signalNameRandomSize)

	name = getSignalName(strings.Repeat("a", 30) + "-" + strings.Repeat("b", 9))
	assert.True(t, strings.HasPrefix(name, strings.Repeat("a", 30)+"-"))
	assert.Len(t, name, 30+1+signalNameRandomSize)
	assert.LessOrEqual(t, len(name), 40)

	name = getSignalName(strings.Repeat("c", 40))
	assert.LessOrEqual(t, len(name), 40)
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
			occurrence: "later",
			triggerAt:  testBase.Add(5 * time.Minute),
			firstAt:    testBase.Add(5 * time.Minute),
			lastAt:     testBase.Add(9 * time.Minute),
			refs:       matchRefs{userUID: "uid-alice", userName: "alice", sourceIP: "203.0.113.7"},
			measures:   []*riskv1.Signal_Spec_Measure{{Name: "count", Value: 60}},
			labels: []*riskv1.Signal_Spec_Label{
				{Name: "user", Value: "alice"},
				{Name: "country", Value: "DE"},
			},
			evidence: append([]string{"latest"}, evidence[:15]...),
		},
		{
			occurrence: "earlier",
			triggerAt:  testBase,
			firstAt:    testBase.Add(time.Minute),
			lastAt:     testBase.Add(2 * time.Minute),
			refs:       matchRefs{userUID: "uid-alice", userName: "alice", sessionUID: "uid-session"},
			measures:   []*riskv1.Signal_Spec_Measure{{Name: "count", Value: 110}},
			labels: []*riskv1.Signal_Spec_Label{
				{Name: "user", Value: "alice"},
				{Name: "country", Value: "FR"},
			},
			evidence:  evidence[10:20],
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
	assert.Equal(t, "uid-session", sig.Spec.SessionRef.Uid)
	assert.Equal(t, "", sig.Spec.SourceIP)
	require.Len(t, sig.Spec.Measures, 1)
	assert.Equal(t, float64(110), sig.Spec.Measures[0].Value)
	assert.Equal(t, []*riskv1.Signal_Spec_Label{
		{Name: "user", Value: "alice"},
		{Name: "country", Value: "FR"},
		{Name: "country", Value: "DE"},
	}, sig.Spec.Labels)
	assert.Len(t, sig.Spec.Evidence, maxEvidence)
	assert.Equal(t, "ev-10", sig.Spec.Evidence[0].Id)
	assert.Equal(t, "latest", sig.Spec.Evidence[10].Id)

	ids := make(map[string]bool)
	for _, ev := range sig.Spec.Evidence {
		assert.False(t, ids[ev.Id])
		ids[ev.Id] = true
	}
}

type testSignalRow struct {
	uid        string
	revision   string
	state      riskv1.Signal_Status_State
	matchCount uint32
}

func (ts *testServer) getSignals(t *testing.T, detectionUID string) []*testSignalRow {
	t.Helper()

	rows, err := ts.srv.db.Query(
		`SELECT uid, revision, state, match_count FROM signal WHERE detection_uid = ? ORDER BY first_at`, detectionUID)
	require.Nil(t, err)
	defer rows.Close()

	var ret []*testSignalRow
	for rows.Next() {
		row := &testSignalRow{}
		var state int32
		require.Nil(t, rows.Scan(&row.uid, &row.revision, &state, &row.matchCount))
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

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(3*time.Minute)))
	state, err := ts.srv.getDetectionState(ts.ctx, ts.srv.db, uid)
	require.Nil(t, err)
	assert.Equal(t, testBase, state.evaluatedThrough)
	assert.Equal(t, testBase, state.activeFrom)
	assert.Equal(t, getRevision(det.Spec), state.revision)

	var bucket1 []string
	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
		record := newTestAuth(testBase.Add(5*time.Minute+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, "")
		bucket1 = append(bucket1, record.ev.Id)
		ts.insert(t, record)
	}

	now := testBase.Add(12 * time.Minute)
	ts.setWatermarks(t, testBase.Add(11*time.Minute))

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, now))

	state, err = ts.srv.getDetectionState(ts.ctx, ts.srv.db, uid)
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(10*time.Minute), state.evaluatedThrough)
	assert.Equal(t, now, state.lastRunAt)
	assert.False(t, state.scannedThrough.IsZero())

	signals := ts.getSignals(t, uid)
	require.Len(t, signals, 1)
	assert.Equal(t, riskv1.Signal_Status_ACTIVE, signals[0].state)
	assert.Equal(t, uint32(2), signals[0].matchCount)
	assert.Equal(t, getRevision(det.Spec), signals[0].revision)
	assert.Equal(t, 2, ts.countMatches(t, uid))
	signalUID := signals[0].uid

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, now))
	assert.Equal(t, 2, ts.countMatches(t, uid))

	ts.insert(t, newTestAuth(testBase.Add(time.Minute), "alice", riskv1.Event_SUCCESS, ""))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, now))
	signals = ts.getSignals(t, uid)
	require.Len(t, signals, 1)
	assert.Equal(t, signalUID, signals[0].uid)
	assert.Equal(t, uint32(2), signals[0].matchCount)
	assert.Equal(t, 2, ts.countMatches(t, uid))

	_, err = ts.srv.db.Exec(fmt.Sprintf(`DELETE FROM event WHERE id IN (%s)`, placeholders(len(bucket1))),
		bucket1[0], bucket1[1], bucket1[2])
	require.Nil(t, err)

	ts.insert(t, newTestAuth(testBase.Add(5*time.Minute), "alice", riskv1.Event_SUCCESS, ""))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, now))
	signals = ts.getSignals(t, uid)
	require.Len(t, signals, 1)
	assert.Equal(t, signalUID, signals[0].uid)
	assert.Equal(t, riskv1.Signal_Status_ACTIVE, signals[0].state)
	assert.Equal(t, uint32(1), signals[0].matchCount)

	_, err = ts.srv.db.Exec(`DELETE FROM event`)
	require.Nil(t, err)

	ts.insert(t, newTestAuth(testBase, "alice", riskv1.Event_SUCCESS, ""))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, now))
	signals = ts.getSignals(t, uid)
	require.Len(t, signals, 1)
	assert.Equal(t, riskv1.Signal_Status_RETRACTED, signals[0].state)
	assert.Equal(t, uint32(0), signals[0].matchCount)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(3*time.Hour+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(4*time.Hour))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(4*time.Hour)))
	state, err = ts.srv.getDetectionState(ts.ctx, ts.srv.db, uid)
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(4*time.Hour), state.evaluatedThrough)

	signals = ts.getSignals(t, uid)
	require.Len(t, signals, 2)
	assert.Equal(t, riskv1.Signal_Status_ACTIVE, signals[1].state)
	assert.NotEqual(t, signalUID, signals[1].uid)
}

func TestRunDetectionActivation(t *testing.T) {
	ts := newTestServer(t)
	det := newTestDetection("failures", newFailureThresholdSpec(3))

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(11*time.Minute)))
	state, err := ts.srv.getDetectionState(ts.ctx, ts.srv.db, det.Metadata.Uid)
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(10*time.Minute), state.activeFrom)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "bob", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(16*time.Minute))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(16*time.Minute)))
	assert.Len(t, ts.getSignals(t, det.Metadata.Uid), 0)

	state, err = ts.srv.getDetectionState(ts.ctx, ts.srv.db, det.Metadata.Uid)
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(10*time.Minute), state.activeFrom)
	assert.Equal(t, testBase.Add(15*time.Minute), state.evaluatedThrough)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(11*time.Minute+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(17*time.Minute)))
	assert.Len(t, ts.getSignals(t, det.Metadata.Uid), 1)
}

func TestRunDetectionRevision(t *testing.T) {
	ts := newTestServer(t)
	det := newTestDetection("failures", newFailureThresholdSpec(2))
	uid := det.Metadata.Uid
	oldRevision := getRevision(det.Spec)

	ts.activate(t, det, testBase)
	for _, offset := range []time.Duration{1, 6, 7} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(11*time.Minute))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(11*time.Minute)))
	require.Len(t, ts.getSignals(t, uid), 1)

	det.Spec.Severity = riskv1.Severity_CRITICAL
	det.Spec.Interval = minutes(10)
	newRevision := getRevision(det.Spec)
	assert.NotEqual(t, oldRevision, newRevision)

	disabled := pbutils.Clone(det.Spec).(*riskv1.Detection_Spec)
	disabled.IsDisabled = true
	assert.Equal(t, newRevision, getRevision(disabled))

	ts.setWatermarks(t, testBase.Add(21*time.Minute))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(21*time.Minute)))

	state, err := ts.srv.getDetectionState(ts.ctx, ts.srv.db, uid)
	require.Nil(t, err)
	assert.Equal(t, newRevision, state.revision)
	assert.Equal(t, testBase.Add(10*time.Minute), state.activeFrom)

	ts.insert(t, newTestAuth(testBase.Add(5*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(21*time.Minute)))

	var count int
	require.Nil(t, ts.srv.db.QueryRow(
		`SELECT COUNT(*) FROM match WHERE detection_uid = ? AND revision = ?`, uid, newRevision).Scan(&count))
	assert.Equal(t, 0, count)
	require.Nil(t, ts.srv.db.QueryRow(
		`SELECT COUNT(*) FROM match WHERE detection_uid = ? AND revision = ? AND trigger_at = ?`,
		uid, oldRevision, testBase.Add(5*time.Minute)).Scan(&count))
	assert.Equal(t, 1, count)

	for _, offset := range []time.Duration{22, 23} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(31*time.Minute))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(31*time.Minute)))

	signals := ts.getSignals(t, uid)
	require.Len(t, signals, 2)
	assert.Equal(t, oldRevision, signals[0].revision)
	assert.Equal(t, newRevision, signals[1].revision)

	list, err := ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{})
	require.Nil(t, err)
	require.Len(t, list.Items, 2)
	for _, sig := range list.Items {
		if sig.Metadata.Uid == signals[0].uid {
			assert.Equal(t, riskv1.Severity_HIGH, sig.Spec.Severity)
		} else {
			assert.Equal(t, riskv1.Severity_CRITICAL, sig.Spec.Severity)
		}
	}
}

func TestRunDetectionPartial(t *testing.T) {
	ts := newTestServer(t)
	det := newTestDetection("failures", newFailureThresholdSpec(1))

	ts.activate(t, det, testBase)

	ts.insert(t,
		newTestAuth(testBase.Add(time.Minute), "alice", riskv1.Event_FAILURE, ""),
		newTestAuth(testBase.Add(11*time.Minute), "alice", riskv1.Event_FAILURE, ""),
	)

	for _, gap := range []struct {
		kind     riskv1.Event_Kind
		from, to time.Time
	}{
		{kind: riskv1.Event_AUTHENTICATION, from: testBase.Add(2 * time.Minute), to: testBase.Add(3 * time.Minute)},
		{kind: riskv1.Event_AUDIT, from: testBase.Add(10 * time.Minute), to: testBase.Add(12 * time.Minute)},
	} {
		_, err := ts.srv.db.Exec(`INSERT INTO coverage_gap (kind, reason, from_ts, to_ts, detected_at) VALUES (?, ?, ?, ?, ?)`,
			int32(gap.kind), int32(riskv1.GetStatusResponse_Gap_RESET), gap.from, gap.to, testBase)
		require.Nil(t, err)
	}

	gaps, err := ts.srv.getGaps(ts.ctx, ts.srv.db, []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION}, testBase)
	require.Nil(t, err)
	assert.False(t, hasGap(gaps, testBase.Add(5*time.Minute), testBase.Add(10*time.Minute)))
	assert.True(t, hasGap(gaps, testBase, testBase.Add(5*time.Minute)))
	assert.True(t, hasGap(gaps, testBase.Add(-40*24*time.Hour), testBase.Add(-39*24*time.Hour)))

	ts.setWatermarks(t, testBase.Add(16*time.Minute))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(16*time.Minute)))

	rows, err := ts.srv.db.Query(`SELECT trigger_at, is_partial FROM match ORDER BY trigger_at`)
	require.Nil(t, err)
	defer rows.Close()

	partial := make(map[time.Time]bool)
	for rows.Next() {
		var triggerAt time.Time
		var isPartial bool
		require.Nil(t, rows.Scan(&triggerAt, &isPartial))
		partial[triggerAt] = isPartial
	}
	assert.Equal(t, map[time.Time]bool{
		testBase:                       true,
		testBase.Add(10 * time.Minute): false,
	}, partial)

	sig, err := ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{})
	require.Nil(t, err)
	require.Len(t, sig.Items, 1)
	assert.Equal(t, riskv1.Signal_Status_PARTIAL, sig.Items[0].Status.Coverage)
}

func TestRunDetectionWatermark(t *testing.T) {
	ts := newTestServer(t)
	auth := newTestDetection("auth", newFailureThresholdSpec(1))
	mixed := newTestDetection("mixed", newFailureThresholdSpec(1))
	mixed.Spec.Filter.Kinds = nil

	for _, det := range []*riskv1.Detection{auth, mixed} {
		ts.activate(t, det, testBase)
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

	for _, det := range []*riskv1.Detection{auth, mixed} {
		require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(6*time.Minute)))
	}

	assert.Len(t, ts.getSignals(t, auth.Metadata.Uid), 1)
	assert.Len(t, ts.getSignals(t, mixed.Metadata.Uid), 0)

	state, err := ts.srv.getDetectionState(ts.ctx, ts.srv.db, mixed.Metadata.Uid)
	require.Nil(t, err)
	assert.Equal(t, testBase, state.evaluatedThrough)
}

func TestSchedule(t *testing.T) {
	ts := newTestServer(t)

	enabled := newTestDetection("enabled", newFailureThresholdSpec(3))
	disabled := newTestDetection("disabled", newFailureThresholdSpec(3))
	disabled.Spec.IsDisabled = true
	invalid := newTestDetection("invalid", &riskv1.Detection_Spec{Severity: riskv1.Severity_LOW})

	ts.riskC.items = []*riskv1.Detection{enabled, disabled, invalid}

	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(time.Minute)))

	state, err := ts.srv.getDetectionState(ts.ctx, ts.srv.db, enabled.Metadata.Uid)
	require.Nil(t, err)
	assert.Equal(t, testBase, state.evaluatedThrough)

	state, err = ts.srv.getDetectionState(ts.ctx, ts.srv.db, disabled.Metadata.Uid)
	require.Nil(t, err)
	assert.Nil(t, state)

	state, err = ts.srv.getDetectionState(ts.ctx, ts.srv.db, invalid.Metadata.Uid)
	require.Nil(t, err)
	require.NotNil(t, state)
	assert.NotEmpty(t, state.lastError)
	assert.Equal(t, uint32(1), state.consecutiveFailures)
	assert.True(t, state.evaluatedThrough.IsZero())

	assert.False(t, ts.srv.isDue(invalid.Metadata.Uid, testBase.Add(time.Minute)))
	assert.True(t, ts.srv.isDue(invalid.Metadata.Uid, testBase.Add(time.Hour)))

	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(time.Hour)))
	state, err = ts.srv.getDetectionState(ts.ctx, ts.srv.db, invalid.Metadata.Uid)
	require.Nil(t, err)
	assert.Equal(t, uint32(2), state.consecutiveFailures)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i+1)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}

	ts.setWatermarks(t, testBase.Add(6*time.Minute))
	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(7*time.Minute)))

	assert.Len(t, ts.getSignals(t, enabled.Metadata.Uid), 1)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i+1)*time.Minute), "bob", riskv1.Event_FAILURE, ""))
	}

	ts.srv.mu.Lock()
	ts.srv.nextAttempts[enabled.Metadata.Uid] = testBase.Add(14 * time.Minute)
	ts.srv.mu.Unlock()

	for i := range 6 {
		require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(time.Duration(8+i)*time.Minute)))
	}
	assert.Len(t, ts.getSignals(t, enabled.Metadata.Uid), 1)

	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(14*time.Minute)))
	assert.Len(t, ts.getSignals(t, enabled.Metadata.Uid), 2)
	assert.Equal(t, 2, ts.countMatches(t, enabled.Metadata.Uid))

	ts.riskC.items = []*riskv1.Detection{disabled}
	require.Nil(t, ts.srv.schedule(ts.ctx, testBase.Add(15*time.Minute)))

	state, err = ts.srv.getDetectionState(ts.ctx, ts.srv.db, enabled.Metadata.Uid)
	require.Nil(t, err)
	assert.Nil(t, state)
	assert.Equal(t, 2, ts.countMatches(t, enabled.Metadata.Uid))
	assert.Len(t, ts.getSignals(t, enabled.Metadata.Uid), 2)
}

func TestRunDetectionUsers(t *testing.T) {
	ts := newTestServer(t)

	spec := newFailureThresholdSpec(1)
	spec.Filter.Groups = []string{"admins"}
	det := newTestDetection("admins", spec)

	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase))
	state, err := ts.srv.getDetectionState(ts.ctx, ts.srv.db, det.Metadata.Uid)
	require.Nil(t, err)
	require.NotNil(t, state)
	activeFrom := state.activeFrom

	ts.setWatermarks(t, testBase.Add(time.Hour))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(time.Hour)))
	state, err = ts.srv.getDetectionState(ts.ctx, ts.srv.db, det.Metadata.Uid)
	require.Nil(t, err)
	assert.Equal(t, activeFrom, state.activeFrom)
	assert.Equal(t, activeFrom, state.evaluatedThrough)

	require.Nil(t, ts.srv.runDetection(ts.ctx, newTestDetection("plain", newFailureThresholdSpec(1)), testBase))
	state, err = ts.srv.getDetectionState(ts.ctx, ts.srv.db, "uid-plain")
	require.Nil(t, err)
	assert.NotNil(t, state)

	require.Nil(t, ts.srv.syncUsers(ts.ctx))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(time.Hour)))
	state, err = ts.srv.getDetectionState(ts.ctx, ts.srv.db, det.Metadata.Uid)
	require.Nil(t, err)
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

	det := newTestDetection("failures", newFailureThresholdSpec(1))
	ts.activate(t, det, alignDown(now.Add(-91*24*time.Hour), 5*time.Minute))
	ts.insert(t, newTestAuth(now.Add(-91*24*time.Hour), "bob", riskv1.Event_FAILURE, ""))
	ts.setWatermarks(t, now.Add(-90*24*time.Hour))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, now.Add(-90*24*time.Hour)))
	require.Len(t, ts.getSignals(t, det.Metadata.Uid), 1)

	chain := newTestDetection("chain", newFailureThresholdSpec(1))
	revision := getRevision(chain.Spec)
	require.Nil(t, ts.srv.applyMatches(ts.ctx, chain, revision, now.Add(-92*24*time.Hour), now, []*match{
		{
			occurrence: "old",
			groupKey:   "alice",
			triggerAt:  now.Add(-91 * 24 * time.Hour),
			firstAt:    now.Add(-91 * 24 * time.Hour),
			lastAt:     now.Add(-91 * 24 * time.Hour),
		},
	}, &detectionState{uid: chain.Metadata.Uid, revision: revision}, time.Now()))
	_, err := ts.srv.db.Exec(`UPDATE signal SET last_at = ? WHERE detection_uid = ?`,
		now.Add(-time.Hour), chain.Metadata.Uid)
	require.Nil(t, err)

	assert.Equal(t, 3, ts.countEvents(t))

	require.Nil(t, ts.srv.cleanup(ts.ctx, now))

	assert.Equal(t, 1, ts.countEvents(t))
	assert.Len(t, ts.getSignals(t, det.Metadata.Uid), 0)
	assert.Equal(t, 0, ts.countMatches(t, det.Metadata.Uid))
	assert.Len(t, ts.getSignals(t, chain.Metadata.Uid), 1)
	assert.Equal(t, 1, ts.countMatches(t, chain.Metadata.Uid))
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

func TestRunDetectionIngestedCorrection(t *testing.T) {
	ts := newTestServer(t)
	det := newTestDetection("failures", newFailureThresholdSpec(3))
	now := time.Now().UTC()

	ts.activate(t, det, alignDown(now.Add(-2*time.Hour), 5*time.Minute))
	ts.setWatermarks(t, now)
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, now))

	bucket := alignDown(now.Add(-55*time.Minute), 5*time.Minute)
	for i := range 3 {
		ts.insert(t, newTestAuth(bucket.Add(time.Duration(i)*time.Second), "alice", riskv1.Event_FAILURE, ""))
	}

	later := now.Add(6 * time.Minute)
	ts.setWatermarks(t, later)
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, later))
	assert.Len(t, ts.getSignals(t, det.Metadata.Uid), 1)
}

func TestRunDetectionSealedSignal(t *testing.T) {
	ts := newTestServer(t)
	det := newTestDetection("failures", newFailureThresholdSpec(3))
	uid := det.Metadata.Uid
	ts.activate(t, det, testBase)

	run := func(from time.Duration) {
		for i := range 3 {
			ts.insert(t, newTestAuth(testBase.Add(from+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
		}
		now := testBase.Add(from + 5*time.Minute)
		ts.setWatermarks(t, now)
		require.Nil(t, ts.srv.runDetection(ts.ctx, det, now))
	}

	run(0)
	signals := ts.getSignals(t, uid)
	require.Len(t, signals, 1)

	_, err := ts.srv.dismissSignal(ts.ctx, &riskv1.DismissSignalRequest{
		SignalRef: &metav1.ObjectReference{Uid: signals[0].uid},
	}, testBase.Add(5*time.Minute))
	require.Nil(t, err)

	run(5 * time.Minute)
	signals = ts.getSignals(t, uid)
	require.Len(t, signals, 2)

	_, err = ts.srv.db.Exec(`UPDATE signal SET case_uid = 'case', case_resolved = true WHERE uid = ?`, signals[1].uid)
	require.Nil(t, err)

	run(10 * time.Minute)
	require.Len(t, ts.getSignals(t, uid), 3)

	ts.insert(t, newTestAuth(testBase.Add(4*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(15*time.Minute)))
	signals = ts.getSignals(t, uid)
	require.Len(t, signals, 3)
	assert.Equal(t, 3, ts.countMatches(t, uid))
}

func TestRunDetectionReactivation(t *testing.T) {
	ts := newTestServer(t)
	det := newTestDetection("failures", newFailureThresholdSpec(3))
	uid := det.Metadata.Uid
	ts.activate(t, det, testBase)

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}
	ts.setWatermarks(t, testBase.Add(5*time.Minute))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(5*time.Minute)))
	require.Len(t, ts.getSignals(t, uid), 1)

	require.Nil(t, ts.srv.cleanupDetectionStates(ts.ctx, map[string]bool{}))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(10*time.Minute)))

	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(10*time.Minute+time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}
	ts.setWatermarks(t, testBase.Add(15*time.Minute))
	require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(15*time.Minute)))
	assert.Len(t, ts.getSignals(t, uid), 2)
}
