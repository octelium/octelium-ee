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
	"fmt"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
)

const manyEvents = 300000

func (ts *testServer) runWith(t *testing.T, rule *riskv1.DetectionRule, now time.Time, fn func()) {
	t.Helper()

	run := newRuleRun(rule, ts.getRuleState(t, rule.Metadata.Uid), nil, now)
	_, err := ts.srv.evaluateRule(ts.ctx, run)
	require.Nil(t, err, "%+v", err)
	require.False(t, run.hi.IsZero())

	fn()

	require.Nil(t, ts.srv.withTx(ts.ctx, func(tx *sql.Tx) error {
		return ts.srv.saveRun(ts.ctx, tx, run)
	}))
}

func newSlowThresholdSpec() *riskv1.DetectionRule_Spec {
	ret := newFailureThresholdSpec(manyEvents - 10)
	ret.GetThreshold().Window = &metav1.Duration{
		Type: &metav1.Duration_Hours{
			Hours: 24,
		},
	}
	ret.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
		{Field: riskv1.Event_SOURCE_IP, Min: 1},
		{Field: riskv1.Event_SESSION, Min: 1},
	}

	return ret
}

func (ts *testServer) insertMany(t *testing.T, at time.Time) {
	t.Helper()

	_, err := ts.srv.db.Exec(`
INSERT INTO event (id, kind, ts, ingested_at, outcome, mode, user_uid, user_name, session_uid, session_name, source_ip, flags)
SELECT 'many-' || i, ?, ? - to_microseconds(CAST(i AS BIGINT) * 1000), ?, ?, 0, 'uid-alice', 'alice',
	'sess-' || (i % 1000), 'sess', '10.0.0.' || (i % 250), 0
FROM range(?) t(i)`,
		int32(riskv1.Event_AUTHENTICATION), at, at, int32(riskv1.Event_FAILURE), manyEvents)
	require.Nil(t, err)
}

func TestRunRuleWithChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, ts *testServer, uid string, now time.Time)
		check  func(t *testing.T, before *riskv1.Detection, rows []*detection)
		counts []uint32
	}{
		{
			name: "triage",
			change: func(t *testing.T, ts *testServer, uid string, now time.Time) {
				ts.triage(t, uid, now, &riskv1.TriageDetectionRequest{
					Status: riskv1.Detection_Status_Triage_INVESTIGATING,
					Reason: "looking",
				})
			},
			check: func(t *testing.T, before *riskv1.Detection, rows []*detection) {
				triage := rows[0].item.Status.Triage
				assert.Equal(t, riskv1.Detection_Status_Triage_INVESTIGATING, triage.Status)
				assert.Equal(t, "looking", triage.Reason)
			},
			counts: []uint32{6},
		},
		{
			name: "confirmed",
			change: func(t *testing.T, ts *testServer, uid string, now time.Time) {
				ts.confirm(t, uid, now)
			},
			check: func(t *testing.T, before *riskv1.Detection, rows []*detection) {
				assert.Equal(t, riskv1.Detection_Status_Triage_TRUE_POSITIVE, rows[0].item.Status.Triage.Verdict)
			},
			counts: []uint32{6},
		},
		{
			name: "closed",
			change: func(t *testing.T, ts *testServer, uid string, now time.Time) {
				ts.triage(t, uid, now, &riskv1.TriageDetectionRequest{
					Status:  riskv1.Detection_Status_Triage_CLOSED,
					Verdict: riskv1.Detection_Status_Triage_FALSE_POSITIVE,
					Reason:  "expected",
				})
			},
			check: func(t *testing.T, before *riskv1.Detection, rows []*detection) {
				assert.Equal(t, riskv1.Detection_Status_Triage_CLOSED, rows[0].item.Status.Triage.Status)
				assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, rows[1].item.Status.Triage.Status)
				assert.True(t, rows[1].item.Status.FirstMatchAt.AsTime().After(before.Status.LastMatchAt.AsTime()))
			},
			counts: []uint32{3, 3},
		},
		{
			name: "response",
			change: func(t *testing.T, ts *testServer, uid string, now time.Time) {
				row := ts.getRow(t, uid)
				row.snapshot(now)
				row.respondedMatchAt = row.item.Status.LastMatchAt.AsTime()
				row.item.Status.Responses = []*riskv1.Detection_Status_Response{
					{
						ResponsePolicyRef: &metav1.ObjectReference{Uid: "uid-policy"},
						CreatedAt:         pbutils.Timestamp(now),
					},
				}
				ts.saveRows(t, []*detection{row}, now)
			},
			check: func(t *testing.T, before *riskv1.Detection, rows []*detection) {
				require.Len(t, rows[0].item.Status.Responses, 1)
				assert.Equal(t, "uid-policy", rows[0].item.Status.Responses[0].ResponsePolicyRef.Uid)
			},
			counts: []uint32{6},
		},
		{
			name: "events",
			change: func(t *testing.T, ts *testServer, uid string, now time.Time) {
				_, err := ts.srv.db.Exec(`DELETE FROM event`)
				require.Nil(t, err)
			},
			check:  func(t *testing.T, before *riskv1.Detection, rows []*detection) {},
			counts: []uint32{6},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServer(t)
			ts.coreC.users = []*corev1.User{
				{Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"}, Spec: &corev1.User_Spec{}},
			}

			rule := newTestRule("rule", newFailureThresholdSpec(1))
			ts.activate(t, rule, testBase)

			for i := range 3 {
				ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
			}
			rows := ts.runUntil(t, rule, testBase.Add(5*time.Minute))
			require.Len(t, rows, 1)
			before := rows[0].item

			for i := range 3 {
				ts.insert(t, newTestAuth(testBase.Add(time.Duration(i+10)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
			}

			now := testBase.Add(15 * time.Minute)
			ts.setWatermarks(t, now)
			ts.runWith(t, rule, now, func() {
				tc.change(t, ts, before.Metadata.Uid, now)
			})

			rows = ts.getDetections(t, rule.Metadata.Uid)
			require.Len(t, rows, len(tc.counts))
			for i, count := range tc.counts {
				assert.Equal(t, count, rows[i].item.Status.MatchCount)
				assert.NotEmpty(t, ts.listEvents(t, rows[i].item.Metadata.Uid))
			}

			last := rows[len(rows)-1]
			assert.Equal(t, testBase.Add(12*time.Minute), last.item.Status.LastMatchAt.AsTime())
			events := ts.listEvents(t, last.item.Metadata.Uid)
			assert.Equal(t, testBase.Add(12*time.Minute), events[len(events)-1].CreatedAt.AsTime())
			tc.check(t, before, rows)

			state := ts.getRuleState(t, rule.Metadata.Uid)
			assert.Equal(t, now, state.evaluatedThrough)
			assert.Empty(t, state.lastError)
		})
	}
}

func TestEvaluateRuleLock(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("rule", newFailureThresholdSpec(1))
	ts.activate(t, rule, testBase)
	ts.insert(t, newTestAuth(testBase.Add(time.Minute), "alice", riskv1.Event_FAILURE, ""))
	ts.setWatermarks(t, testBase.Add(2*time.Minute))

	run := newRuleRun(rule, ts.getRuleState(t, rule.Metadata.Uid), nil, testBase.Add(2*time.Minute))

	ts.srv.dbMu.Lock()
	isBehind, err := ts.srv.evaluateRule(ts.ctx, run)
	ts.srv.dbMu.Unlock()
	require.Nil(t, err, "%+v", err)
	assert.False(t, isBehind)
	assert.Len(t, run.matches, 1)
	assert.Len(t, run.evidence.byMatch, 1)
	assert.Equal(t, testBase.Add(2*time.Minute), run.hi)

	assert.Len(t, ts.getDetections(t, rule.Metadata.Uid), 0)
	assert.Equal(t, testBase, ts.getRuleState(t, rule.Metadata.Uid).evaluatedThrough)
}

func TestScheduleDuration(t *testing.T) {
	ts := newTestServer(t)

	slow := newTestRule("slow", newSlowThresholdSpec())
	fast := newTestRule("fast", newNewCountrySpec())
	ts.riskC.items = []*riskv1.DetectionRule{slow, fast}
	ts.activate(t, slow, testBase.Add(-time.Hour))
	ts.activate(t, fast, testBase.Add(-time.Hour))
	ts.insertMany(t, testBase)
	ts.setWatermarks(t, testBase)
	ts.srv.maxRunEvents = 10000000

	uid := slow.Metadata.Uid
	revision := getRuleRevision(slow)

	run := newRuleRun(slow, ts.getRuleState(t, uid), nil, testBase)
	ctx, cancel := context.WithCancel(ts.ctx)
	cancel()
	_, err := ts.srv.evaluateRule(ctx, run)
	assert.ErrorIs(t, err, context.Canceled)

	ts.srv.maxRunDuration = 20 * time.Millisecond
	for i := range 2 {
		now := testBase.Add(time.Duration(i) * time.Hour)
		require.Nil(t, ts.srv.schedule(ts.ctx, now))

		state := ts.getRuleState(t, uid)
		assert.Equal(t, "The evaluation was stopped because it took more than 20ms. "+
			"Narrow down the Condition of the DetectionRule or shorten its time window", state.lastError)
		assert.Equal(t, now, state.lastRunAt)
		assert.GreaterOrEqual(t, state.lastRunDurationMs, uint32(20))
		assert.Equal(t, testBase.Add(-time.Hour), state.evaluatedThrough)
		assert.Len(t, ts.getDetections(t, uid), 0)
		assert.Equal(t, i+1, ts.srv.attempts[uid].failures)
		assert.False(t, ts.srv.isDue(uid, revision, now.Add(scheduleInterval)))
		assert.True(t, ts.srv.isDue(uid, revision, now.Add(maxBackoff)))
	}

	ts.srv.maxRunDuration = time.Minute
	now := testBase.Add(2 * time.Hour)
	require.Nil(t, ts.srv.schedule(ts.ctx, now))

	state := ts.getRuleState(t, uid)
	assert.Empty(t, state.lastError)
	assert.Equal(t, testBase, state.evaluatedThrough)
	rows := ts.getDetections(t, uid)
	require.Len(t, rows, 1)
	assert.NotEmpty(t, ts.listEvents(t, rows[0].item.Metadata.Uid))
}

func TestSetRuleFailure(t *testing.T) {
	ts := newTestServer(t)

	for i, tc := range []struct {
		duration time.Duration
		expected time.Duration
	}{
		{expected: 20 * time.Second},
		{duration: time.Second, expected: 40 * time.Second},
		{duration: 30 * time.Second, expected: 5 * time.Minute},
		{expected: 160 * time.Second},
		{duration: 30 * time.Second, expected: 320 * time.Second},
		{expected: maxBackoff},
		{duration: 30 * time.Second, expected: maxBackoff},
	} {
		ts.srv.setRuleFailure("uid", "revision", tc.duration, testBase)
		assert.Equal(t, testBase.Add(tc.expected), ts.srv.attempts["uid"].nextAt, "%d", i)
	}
}

func TestGetRunInterval(t *testing.T) {
	for _, tc := range []struct {
		spec     *riskv1.DetectionRule_Spec
		res      runResult
		expected time.Duration
	}{
		{spec: newFailureThresholdSpec(1), expected: time.Minute},
		{spec: newFailureThresholdSpec(1), res: runResult{duration: 6 * time.Second}, expected: time.Minute},
		{spec: newFailureThresholdSpec(1), res: runResult{duration: 20 * time.Second}, expected: 200 * time.Second},
		{spec: newFailureThresholdSpec(1), res: runResult{duration: 20 * time.Second, isBehind: true}},
		{spec: newNewCountrySpec(), expected: 5 * time.Minute},
		{spec: newNewCountrySpec(), res: runResult{duration: 29 * time.Second}, expected: 5 * time.Minute},
		{spec: newNewCountrySpec(), res: runResult{duration: 40 * time.Second}, expected: 400 * time.Second},
		{spec: newNewCountrySpec(), res: runResult{isBehind: true}},
	} {
		assert.Equal(t, tc.expected, getRunInterval(tc.spec, tc.res), "%+v", tc.res)
	}
}

func TestPreviewDetectionRuleDuration(t *testing.T) {
	ts := newTestServer(t)
	ts.insertMany(t, testBase)
	ts.setWatermarks(t, testBase)
	ts.srv.maxRunEvents = 10000000

	req := &riskv1.PreviewDetectionRuleRequest{
		Spec: newSlowThresholdSpec(),
		From: pbutils.Timestamp(testBase.Add(-time.Hour)),
		To:   pbutils.Timestamp(testBase),
	}

	ts.srv.maxPreviewDuration = 20 * time.Millisecond
	for range 2 {
		_, err := ts.srv.previewDetectionRule(ts.ctx, req, testBase)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
		assert.Contains(t, err.Error(), "The preview takes more than 20ms")
	}

	ts.srv.maxPreviewDuration = time.Minute
	resp, err := ts.srv.previewDetectionRule(ts.ctx, req, testBase)
	require.Nil(t, err, "%+v", err)
	assert.Len(t, resp.Items, 1)
}

func TestPreviewDetectionRuleConcurrent(t *testing.T) {
	ts := newTestServer(t)
	ts.insert(t, newTestAuth(testBase.Add(time.Minute), "alice", riskv1.Event_FAILURE, ""))
	ts.setWatermarks(t, testBase.Add(time.Hour))

	req := &riskv1.PreviewDetectionRuleRequest{
		Spec: newFailureThresholdSpec(1),
		From: pbutils.Timestamp(testBase),
		To:   pbutils.Timestamp(testBase.Add(time.Hour)),
	}

	ts.srv.previewCh <- struct{}{}

	ctx, cancel := context.WithTimeout(ts.ctx, 50*time.Millisecond)
	defer cancel()
	_, err := ts.srv.previewDetectionRule(ctx, req, testBase.Add(time.Hour))
	assert.Equal(t, codes.DeadlineExceeded, getCode(err), "%+v", err)

	errCh := make(chan error, 3)
	for range 3 {
		go func() {
			resp, err := ts.srv.previewDetectionRule(ts.ctx, req, testBase.Add(time.Hour))
			if err == nil && len(resp.Items) != 1 {
				err = fmt.Errorf("Unexpected items: %d", len(resp.Items))
			}
			errCh <- err
		}()
	}

	select {
	case err := <-errCh:
		t.Fatalf("The preview did not wait: %+v", err)
	case <-time.After(50 * time.Millisecond):
	}

	<-ts.srv.previewCh
	for range 3 {
		assert.Nil(t, <-errCh)
	}
	assert.Len(t, ts.srv.previewCh, 0)
}

func TestListDetectionPublic(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(time.Hour)

	alert := newModeRule("alert", modeAlert, riskv1.Severity_HIGH)
	signal := newModeRule("signal", modeSignal, riskv1.Severity_HIGH)

	var names []string
	for i := range 3 {
		det := ts.insertDetection(t, &testDetection{
			rule: alert, userUID: "uid-alice", userName: "alice", at: testBase.Add(time.Duration(i) * time.Minute),
		})
		names = append(names, det.item.Metadata.Name)
	}
	ts.insertDetection(t, &testDetection{rule: signal, userUID: "uid-alice", userName: "alice", at: testBase})

	list := func(common *metav1.CommonListOptions) []string {
		ret, err := ts.srv.listDetection(ts.ctx, &riskv1.ListDetectionOptions{Common: common}, now)
		require.Nil(t, err, "%+v", err)
		assert.Equal(t, uint32(3), ret.ListResponseMeta.TotalCount)

		var items []string
		for _, item := range ret.Items {
			items = append(items, item.Metadata.Name)
		}
		return items
	}

	latest := []string{names[2], names[1], names[0]}
	assert.Equal(t, latest, list(nil))
	assert.Equal(t, latest[:2], list(&metav1.CommonListOptions{ItemsPerPage: 2}))
	assert.Equal(t, latest[2:], list(&metav1.CommonListOptions{ItemsPerPage: 2, Page: 1}))

	order := func(typ metav1.CommonListOptions_OrderBy_Type, mode metav1.CommonListOptions_OrderBy_Mode) []string {
		return list(&metav1.CommonListOptions{
			OrderBy: &metav1.CommonListOptions_OrderBy{Type: typ, Mode: mode},
		})
	}
	asc := order(metav1.CommonListOptions_OrderBy_NAME, metav1.CommonListOptions_OrderBy_ASC)
	desc := order(metav1.CommonListOptions_OrderBy_NAME, metav1.CommonListOptions_OrderBy_DESC)
	assert.IsIncreasing(t, asc)
	assert.IsDecreasing(t, desc)
	assert.ElementsMatch(t, names, asc)
}

func TestRunRuleNotMatch(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(11 * time.Minute)

	items := newSessionMatchItems()
	ts.insertTailItems(t, items...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))
	ts.setLogStore(items[1:]...)

	spec := newSessionMatchSpec()
	spec.Condition = allOf(kindOf(riskv1.Event_AUTHENTICATION),
		notOf(matchOf(`ctx.authenticationLog.entry.unknown.name == "x"`)))
	rule := newTestRule("sessions", spec)
	ts.activate(t, rule, testBase)
	require.Nil(t, ts.srv.syncExprs(ts.ctx, []*riskv1.DetectionRule{rule}, now))
	ts.run(t, rule, now)

	assert.Len(t, ts.getMatchHits(t), 0)
	rows := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, rows, 1)
	assert.Equal(t, []string{"auth-2", "auth-3", "auth-4"}, getIDs(ts.listEvents(t, rows[0].item.Metadata.Uid)))
}
