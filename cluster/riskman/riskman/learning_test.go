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
	"math/rand/v2"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newGap(from, to time.Duration) *gapRange {
	return &gapRange{
		from: testBase.Add(from * time.Hour),
		to:   testBase.Add(to * time.Hour),
	}
}

func (ts *testServer) insertGap(t *testing.T, kind riskv1.Event_Kind, gap *gapRange) {
	t.Helper()

	_, err := ts.srv.db.Exec(`INSERT INTO coverage_gap (kind, reason, from_ts, to_ts, detected_at) VALUES (?, ?, ?, ?, ?)`,
		int32(kind), int32(riskv1.GetStatusResponse_Source_Gap_RESET), nullTime(gap.from), nullTime(gap.to), testBase)
	require.Nil(t, err)
}

func (ts *testServer) getState(t *testing.T, now time.Time) *riskv1.GetStatusResponse_DetectionRuleState {
	t.Helper()

	resp, err := ts.srv.doGetStatus(ts.ctx, now)
	require.Nil(t, err, "%+v", err)
	require.Len(t, resp.DetectionRules, 1)
	return resp.DetectionRules[0]
}

func TestIsLearned(t *testing.T) {
	for _, tc := range []struct {
		gaps      []*gapRange
		isLearned bool
	}{
		{isLearned: true},
		{gaps: []*gapRange{newGap(-10, 0)}, isLearned: true},
		{gaps: []*gapRange{newGap(-11, 0)}},
		{gaps: []*gapRange{newGap(-60, -50)}, isLearned: true},
		{gaps: []*gapRange{newGap(-60, -49)}},
		{gaps: []*gapRange{newGap(-60, -54), newGap(-56, -50)}, isLearned: true},
		{gaps: []*gapRange{newGap(-56, -50), newGap(-60, -54)}, isLearned: true},
		{gaps: []*gapRange{newGap(-60, -54), newGap(-40, -35)}},
		{gaps: []*gapRange{newGap(-60, -50), newGap(-58, -55)}, isLearned: true},
		{gaps: []*gapRange{{to: testBase.Add(-90 * time.Hour)}}, isLearned: true},
		{gaps: []*gapRange{{to: testBase.Add(-89 * time.Hour)}}},
		{gaps: []*gapRange{newGap(-200, -100), newGap(0, 100)}, isLearned: true},
		{gaps: []*gapRange{newGap(-200, -95), newGap(-5, 100)}, isLearned: true},
		{gaps: []*gapRange{newGap(-200, -95), newGap(-6, 100)}},
	} {
		assert.Equal(t, tc.isLearned, isLearned(tc.gaps, 100*time.Hour, testBase), "%+v", tc.gaps)
	}
}

func TestGetLearningEnd(t *testing.T) {
	for _, tc := range []struct {
		gaps []*gapRange
		end  time.Duration
	}{
		{gaps: []*gapRange{{to: testBase}}, end: 90},
		{gaps: []*gapRange{{to: testBase}, {to: testBase.Add(-50 * time.Hour)}}, end: 90},
		{gaps: []*gapRange{{to: testBase.Add(-50 * time.Hour)}, newGap(-4, 0)}, end: 44},
		{gaps: []*gapRange{{to: testBase.Add(-50 * time.Hour)}, newGap(-10, 0)}, end: 50},
		{gaps: []*gapRange{{to: testBase.Add(-50 * time.Hour)}, newGap(-11, 0)}, end: 90},
		{gaps: []*gapRange{{to: testBase.Add(-2 * time.Hour)}, newGap(-4, 0)}, end: 90},
		{gaps: []*gapRange{newGap(-30, 0), newGap(-20, -10)}, end: 90},
	} {
		assert.Equal(t, testBase.Add(tc.end*time.Hour), getLearningEnd(tc.gaps, 100*time.Hour), "%+v", tc.gaps)
	}

	for _, gaps := range [][]*gapRange{nil, {newGap(-10, 0)}, {newGap(-6, 0), newGap(-60, -56)}} {
		assert.True(t, getLearningEnd(gaps, 100*time.Hour).IsZero())
	}
}

func TestLearningEndMatchesLearned(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	period := 100 * time.Hour

	for range 500 {
		var gaps []*gapRange
		if r.IntN(2) == 0 {
			gaps = append(gaps, &gapRange{to: testBase.Add(-time.Duration(r.IntN(200)) * time.Hour)})
		}
		for range r.IntN(5) {
			from := -time.Duration(r.IntN(200))
			gaps = append(gaps, newGap(from, from+time.Duration(r.IntN(20))))
		}

		var last time.Time
		for _, gap := range gaps {
			if gap.to.After(last) {
				last = gap.to
			}
		}

		end := getLearningEnd(gaps, period)
		for at := last; at.Before(last.Add(period + time.Hour)); at = at.Add(time.Hour) {
			require.Equal(t, !at.Before(end), isLearned(gaps, period, at), "%s %s %+v", end, at, gaps)
		}
	}
}

func TestRunRuleLearning(t *testing.T) {
	ts := newTestServer(t)
	day := 24 * time.Hour

	spec := newNewCountrySpec()
	spec.GetNewValue().LearningPeriod = &metav1.Duration{Type: &metav1.Duration_Days{Days: 10}}
	rule := newTestRule("new-country", spec)
	uid := rule.Metadata.Uid
	ts.riskC.items = []*riskv1.DetectionRule{rule}
	ts.activate(t, rule, testBase)

	for i := range 25 {
		ts.insert(t, newTestLocatedAuth(testBase.Add(time.Duration(i-10)*day), "alice", "FR", 48, 2))
	}
	ts.insertGap(t, riskv1.Event_AUTHENTICATION, &gapRange{to: testBase.Add(-5 * day)})
	ts.insertGap(t, riskv1.Event_AUDIT, &gapRange{to: testBase.Add(5 * day)})
	endsAt := testBase.Add(4 * day)

	run := func(at time.Time) {
		for from := ts.getRuleState(t, uid).evaluatedThrough; from.Before(at); from = ts.getRuleState(t, uid).evaluatedThrough {
			ts.setWatermarks(t, at)
			ts.run(t, rule, at)
			require.True(t, ts.getRuleState(t, uid).evaluatedThrough.After(from))
		}
	}

	ts.insert(t, newTestLocatedAuth(endsAt.Add(-time.Second), "alice", "US", 40, -74))
	run(endsAt.Add(-time.Microsecond))
	assert.Len(t, ts.getDetections(t, uid), 0)
	assert.Equal(t, endsAt, ts.getState(t, endsAt).LearningEndsAt.AsTime())

	rule.Spec.IsDisabled = true
	assert.Nil(t, ts.getState(t, endsAt).LearningEndsAt)
	rule.Spec.IsDisabled = false
	rule.Status = &riskv1.DetectionRule_Status{Revision: "rev-2"}
	assert.Nil(t, ts.getState(t, endsAt).LearningEndsAt)
	rule.Status = nil

	ts.insert(t, newTestLocatedAuth(endsAt.Add(time.Second), "alice", "DE", 52, 13))
	run(endsAt.Add(time.Minute))
	assert.Nil(t, ts.getState(t, endsAt.Add(time.Minute)).LearningEndsAt)

	detections := ts.getDetections(t, uid)
	require.Len(t, detections, 1)
	assert.Equal(t, []string{"DE"}, getNewValues(detections[0].item))
	assert.Equal(t, riskv1.Detection_Status_ACTIVE, detections[0].getState(endsAt.Add(time.Minute)))

	resp, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: rule.Spec,
		From: pbutils.Timestamp(testBase),
	}, endsAt.Add(time.Minute))
	require.Nil(t, err, "%+v", err)
	assert.False(t, resp.IsPartial)
	assert.Equal(t, endsAt, resp.LearningEndsAt.AsTime())
	require.Len(t, resp.Items, 1)
	assert.Equal(t, []string{"DE"}, getNewValues(resp.Items[0]))

	resp, err = ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: rule.Spec,
		From: pbutils.Timestamp(endsAt),
	}, endsAt.Add(time.Minute))
	require.Nil(t, err, "%+v", err)
	assert.Nil(t, resp.LearningEndsAt)
	assert.Len(t, resp.Items, 1)
}

func TestLearningMatch(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(11 * time.Minute)

	items := newSessionMatchItems()
	ts.insertTailItems(t, items...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))
	ts.setLogStore(items[1:]...)

	spec := newNewCountrySpec()
	spec.Condition = allOf(kindOf(riskv1.Event_AUTHENTICATION), matchOf(testSessionMatch))
	spec.GetNewValue().LearningPeriod = &metav1.Duration{Type: &metav1.Duration_Days{Days: 10}}
	rule := newTestRule("sessions", spec)
	ts.riskC.items = []*riskv1.DetectionRule{rule}
	ts.activate(t, rule, testBase)
	require.Nil(t, ts.srv.syncExprs(ts.ctx, ts.riskC.items, now))
	assert.Nil(t, ts.getState(t, now).LearningEndsAt)

	ts.run(t, rule, now)
	assert.Equal(t, testBase.Add(9*24*time.Hour+time.Minute), ts.getState(t, now).LearningEndsAt.AsTime())
}

func TestMatchErrors(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(11 * time.Minute)

	const failing = `ctx.authenticationLog.entry.sessionRef.name > 1`

	items := newSessionMatchItems()
	ts.insertTailItems(t, items...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))
	ts.setLogStore(items...)

	spec := newSessionMatchSpec()
	spec.Condition = allOf(kindOf(riskv1.Event_AUTHENTICATION), anyOf(matchOf(testSessionMatch), matchOf(failing),
		matchOf(`ctx.authenticationLog.entry.userRef.uid == "none"`)))
	rule := newTestRule("sessions", spec)
	ts.riskC.items = []*riskv1.DetectionRule{rule}
	ts.activate(t, rule, testBase)
	require.Nil(t, ts.srv.syncExprs(ts.ctx, ts.riskC.items, now))
	assert.Len(t, ts.getState(t, now).MatchErrors, 0)

	check := func(errs []*riskv1.MatchError) {
		require.Len(t, errs, 1)
		assert.Equal(t, failing, errs[0].Match)
		assert.Contains(t, errs[0].Error, "no such overload")
		assert.True(t, time.Since(errs[0].CreatedAt.AsTime()) < time.Minute)
	}

	resp, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: spec,
		From: pbutils.Timestamp(testBase),
	}, now)
	require.Nil(t, err, "%+v", err)
	assert.Len(t, resp.Items, 1)
	check(resp.MatchErrors)

	ts.run(t, rule, now)
	assert.Len(t, ts.getDetections(t, rule.Metadata.Uid), 1)
	check(ts.getState(t, now).MatchErrors)

	ts.srv.matchErrors[failing].CreatedAt = pbutils.Timestamp(time.Now().Add(-25 * time.Hour))
	assert.Len(t, ts.getState(t, now).MatchErrors, 0)

	ts.srv.setMatchError(failing, fmt.Errorf("no such overload"))
	require.Nil(t, ts.srv.syncExprs(ts.ctx, nil, now))
	assert.Len(t, ts.getState(t, now).MatchErrors, 1)
	require.Nil(t, ts.srv.syncExprs(ts.ctx, nil, now.Add(2*time.Hour)))
	assert.Len(t, ts.srv.matchErrors, 0)
}

func TestPreviewDetectionRuleLimit(t *testing.T) {
	ts := newTestServer(t)
	spec := newFailureThresholdSpec(1)

	_, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{Spec: spec}, testBase)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)

	ts.insert(t,
		newTestAuth(testBase.Add(-time.Minute), "alice", riskv1.Event_FAILURE, ""),
		newTestAuth(testBase.Add(time.Minute), "bob", riskv1.Event_FAILURE, ""))
	ts.setWatermarks(t, testBase)
	now := testBase.Add(2 * time.Minute)

	resp, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: spec,
		From: pbutils.Timestamp(testBase.Add(-time.Hour)),
		To:   pbutils.Timestamp(now),
	}, now)
	require.Nil(t, err, "%+v", err)
	assert.False(t, resp.IsPartial)
	assert.Equal(t, testBase, resp.To.AsTime())
	require.Len(t, resp.Items, 1)
	assert.Equal(t, "alice", resp.Items[0].Status.UserRef.Name)

	_, err = ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: spec,
		From: pbutils.Timestamp(testBase),
		To:   pbutils.Timestamp(now),
	}, now)
	assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	assert.Contains(t, err.Error(), testBase.Format(time.RFC3339))
}
