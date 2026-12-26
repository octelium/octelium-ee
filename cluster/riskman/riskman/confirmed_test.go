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
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (ts *testServer) triage(t *testing.T, uid string, now time.Time, req *riskv1.TriageDetectionRequest) *riskv1.Detection {
	t.Helper()

	req.DetectionRefs = []*metav1.ObjectReference{getDetectionRef(ts.getRow(t, uid))}
	_, err := ts.srv.triageDetection(ts.newActorCtx(t), req, now)
	require.Nil(t, err, "%+v", err)

	return ts.getDetectionAt(t, uid, now)
}

func (ts *testServer) confirm(t *testing.T, uid string, now time.Time) *riskv1.Detection {
	t.Helper()

	return ts.triage(t, uid, now, &riskv1.TriageDetectionRequest{
		Verdict: riskv1.Detection_Status_Triage_TRUE_POSITIVE,
	})
}

func (ts *testServer) getDetectionAt(t *testing.T, uid string, now time.Time) *riskv1.Detection {
	t.Helper()

	ret, err := ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Uid: uid}, now)
	require.Nil(t, err)

	return ret
}

func (ts *testServer) listEntityRiskAt(t *testing.T, now time.Time) []*riskv1.EntityRisk {
	t.Helper()

	ret, err := ts.srv.listEntityRisk(ts.ctx, &riskv1.ListEntityRiskOptions{}, now)
	require.Nil(t, err)

	return ret.Items
}

func (ts *testServer) checkConfirmed(t *testing.T, uid string, score uint32, now time.Time) {
	t.Helper()

	status := ts.getDetectionAt(t, uid, now).Status
	assert.Equal(t, riskv1.Detection_Status_ACTIVE, status.State)
	assert.Equal(t, score, status.Score)
	assert.NotNil(t, status.ActiveAt)
	assert.Nil(t, status.ScoreExpiresAt)
	assert.Nil(t, status.ExpiresAt)

	items := ts.listEntityRiskAt(t, now)
	require.Len(t, items, 1)
	assert.Equal(t, score, items[0].Score)
	assert.Nil(t, items[0].ScoreExpiresAt)
	assert.Nil(t, items[0].ExpiresAt)
	require.Len(t, items[0].Contributions, 1)
	assert.Equal(t, score, items[0].Contributions[0].Score)
	assert.Nil(t, items[0].Contributions[0].ScoreExpiresAt)
	assert.Nil(t, items[0].Contributions[0].ExpiresAt)
}

func TestConfirmed(t *testing.T) {
	ts := newTestServer(t)

	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, minutes(30))
	uid := ts.insertDetection(t, &testDetection{
		rule: rule, userUID: "uid-alice", userName: "alice", at: testBase,
	}).item.Metadata.Uid

	now := testBase.Add(40 * time.Minute)
	det := ts.getDetectionAt(t, uid, now)
	assert.Equal(t, uint32(40), det.Status.Score)
	assert.Equal(t, testBase.Add(24*time.Hour), det.Status.ExpiresAt.AsTime())

	det = ts.confirm(t, uid, now)
	assert.Equal(t, corev1.RiskState_HIGH, det.Status.Level)
	assert.Equal(t, testBase, det.Status.ActiveAt.AsTime())
	for _, at := range []time.Time{now, testBase.Add(25 * time.Hour), testBase.Add(365 * 24 * time.Hour)} {
		ts.checkConfirmed(t, uid, 65, at)
	}

	now = testBase.Add(48 * time.Hour)
	det = ts.triage(t, uid, now, &riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_CLOSED,
		Reason: "password reset",
	})
	assert.Equal(t, riskv1.Detection_Status_CLOSED, det.Status.State)
	assert.Equal(t, uint32(0), det.Status.Score)
	assert.Equal(t, corev1.RiskState_LEVEL_UNSET, det.Status.Level)
	assert.Equal(t, testBase.Add(24*time.Hour), det.Status.ExpiresAt.AsTime())
	assert.Len(t, ts.listEntityRiskAt(t, now), 0)

	ts.triage(t, uid, now, &riskv1.TriageDetectionRequest{Status: riskv1.Detection_Status_Triage_INVESTIGATING})
	ts.checkConfirmed(t, uid, 65, now)

	ts.triage(t, uid, now, &riskv1.TriageDetectionRequest{
		Status:  riskv1.Detection_Status_Triage_CLOSED,
		Verdict: riskv1.Detection_Status_Triage_FALSE_POSITIVE,
		Reason:  "test",
	})
	det = ts.triage(t, uid, now, &riskv1.TriageDetectionRequest{Status: riskv1.Detection_Status_Triage_OPEN})
	assert.Equal(t, riskv1.Detection_Status_EXPIRED, det.Status.State)
	assert.Len(t, ts.listEntityRiskAt(t, now), 0)
}

func TestConfirmedStates(t *testing.T) {
	now := testBase.Add(48 * time.Hour)

	for state, set := range map[riskv1.Detection_Status_State]func(det *detection){
		riskv1.Detection_Status_EXPIRED: func(det *detection) {},
		riskv1.Detection_Status_PARTIAL: func(det *detection) {
			det.item.Status.LastMatchAt = pbutils.Timestamp(now.Add(-time.Hour))
			det.item.Status.IsPartial = true
			det.item.Status.ActiveAt = nil
		},
		riskv1.Detection_Status_RETIRED: func(det *detection) {
			det.item.Status.Retirement = &riskv1.Detection_Status_Retirement{
				Reason:    riskv1.Detection_Status_Retirement_REVISED,
				CreatedAt: pbutils.Timestamp(testBase),
			}
		},
		riskv1.Detection_Status_RETRACTED: func(det *detection) {
			det.isRetracted = true
		},
	} {
		t.Run(state.String(), func(t *testing.T) {
			ts := newTestServer(t)

			rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, minutes(30))
			det := ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-alice", userName: "alice", at: testBase})
			uid := det.item.Metadata.Uid
			set(det)
			ts.saveRows(t, []*detection{det}, testBase)

			assert.Equal(t, state, ts.getDetectionAt(t, uid, now).Status.State)
			assert.Len(t, ts.listEntityRiskAt(t, now), 0)

			ts.confirm(t, uid, now)
			ts.checkConfirmed(t, uid, 65, now)

			ts.triage(t, uid, now, &riskv1.TriageDetectionRequest{
				Status:  riskv1.Detection_Status_Triage_CLOSED,
				Verdict: riskv1.Detection_Status_Triage_BENIGN_POSITIVE,
				Reason:  "test",
			})
			assert.Len(t, ts.listEntityRiskAt(t, now), 0)

			ts.triage(t, uid, now, &riskv1.TriageDetectionRequest{Status: riskv1.Detection_Status_Triage_OPEN})
			assert.Equal(t, state, ts.getDetectionAt(t, uid, now).Status.State)
		})
	}
}

func TestConfirmedSQL(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(time.Hour)

	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, minutes(30))

	var rows []*detection
	for _, evidence := range []int32{evidenceComplete, evidencePartial, evidenceRetracted} {
		for _, triageStatus := range []riskv1.Detection_Status_Triage_Status{1, 2, 3} {
			for _, verdict := range []riskv1.Detection_Status_Triage_Verdict{0, 1, 2, 3, 4} {
				for _, isRetired := range []bool{false, true} {
					for _, at := range []time.Time{testBase, testBase.Add(-24 * time.Hour)} {
						det := ts.insertDetection(t, &testDetection{
							rule: rule, userUID: fmt.Sprintf("uid-%d", len(rows)), userName: "alice", at: at,
						})
						status := det.item.Status
						status.IsPartial = evidence == evidencePartial
						det.isRetracted = evidence == evidenceRetracted
						status.Triage.Status = triageStatus
						status.Triage.Verdict = verdict
						if isRetired {
							status.Retirement = &riskv1.Detection_Status_Retirement{
								Reason:    riskv1.Detection_Status_Retirement_DISABLED,
								CreatedAt: pbutils.Timestamp(at),
							}
						}
						rows = append(rows, det)
					}
				}
			}
		}
	}
	ts.saveRows(t, rows, now)

	want := make(map[string]*riskv1.Detection_Status)
	active := make(map[string]*riskv1.Detection_Status)
	var confirmedCount uint64
	for _, det := range rows {
		status := det.getProto(now).Status
		want[det.item.Metadata.Uid] = status
		if status.State == riskv1.Detection_Status_ACTIVE {
			active[status.UserRef.Uid] = status
		}
		if det.isConfirmed() {
			confirmedCount++
			assert.Equal(t, riskv1.Detection_Status_ACTIVE, status.State)
		}
	}
	assert.Equal(t, uint64(24), confirmedCount)

	b := &builder{}
	count := 0
	require.Nil(t, queryRows(ts.ctx, ts.srv.db, fmt.Sprintf(`SELECT uid, %s, %s FROM detection`,
		stateExpr(b, now), scoreExpr(b, now)), b.args, func(row rowScanner) error {
		var uid string
		var state riskv1.Detection_Status_State
		var score uint32
		if err := row.Scan(&uid, &state, &score); err != nil {
			return err
		}
		assert.Equal(t, want[uid].State, state)
		assert.Equal(t, want[uid].Score, score)
		count++
		return nil
	}))
	assert.Equal(t, len(rows), count)

	risks, err := ts.srv.doListEntityRisk(ts.ctx, &vriskv1.ListEntityRiskOptions{
		Common: &vmetav1.CommonListOptions{ItemsPerPage: 200},
	}, now)
	require.Nil(t, err)
	assert.Len(t, risks.Items, len(active))
	for _, item := range risks.Items {
		status := active[item.EntityRef.Uid]
		require.NotNil(t, status)
		assert.Equal(t, status.Score, item.Score)
		assert.True(t, pbutils.IsEqual(status.ScoreExpiresAt, item.ScoreExpiresAt))
		assert.True(t, pbutils.IsEqual(status.ExpiresAt, item.ExpiresAt))
	}

	summary, err := ts.srv.getDetectionSummary(ts.ctx, &vriskv1.GetDetectionSummaryRequest{}, now)
	require.Nil(t, err)
	assert.Equal(t, confirmedCount, summary.TotalConfirmed)
	assert.Equal(t, uint64(len(active)), summary.TotalActive)
}

func TestConfirmedEntityRisk(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(time.Hour)

	low := newEntityRule("low", riskv1.Severity_LOW, riskv1.EntityRisk_USER, nil)
	high := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	critical := newEntityRule("critical", riskv1.Severity_CRITICAL, riskv1.EntityRisk_USER, nil)

	alice := ts.insertDetection(t, &testDetection{rule: low, userUID: "uid-alice", userName: "alice", at: testBase})
	ts.insertDetection(t, &testDetection{rule: high, userUID: "uid-alice", userName: "alice", at: testBase})
	bob := ts.insertDetection(t, &testDetection{rule: high, userUID: "uid-bob", userName: "bob", at: testBase})
	ts.insertDetection(t, &testDetection{rule: high, userUID: "uid-bob", userName: "bob", at: testBase})
	ts.insertDetection(t, &testDetection{rule: critical, userUID: "uid-carol", userName: "carol", at: testBase})
	ts.confirm(t, alice.item.Metadata.Uid, now)
	ts.confirm(t, bob.item.Metadata.Uid, now)

	list := func(at time.Time) map[string]*riskv1.EntityRisk {
		ret := make(map[string]*riskv1.EntityRisk)
		for _, item := range ts.listEntityRiskAt(t, at) {
			ret[item.EntityRef.Name] = item
		}
		return ret
	}

	items := list(now)
	require.Len(t, items, 3)
	assert.Equal(t, uint32(65), items["alice"].Score)
	assert.Equal(t, testBase.Add(24*time.Hour), items["alice"].ScoreExpiresAt.AsTime())
	assert.Nil(t, items["alice"].ExpiresAt)
	assert.Equal(t, uint32(65), items["bob"].Score)
	assert.Nil(t, items["bob"].ScoreExpiresAt)
	assert.Nil(t, items["bob"].ExpiresAt)
	assert.Equal(t, uint32(90), items["carol"].Score)
	assert.Equal(t, testBase.Add(72*time.Hour), items["carol"].ExpiresAt.AsTime())

	items = list(testBase.Add(100 * time.Hour))
	require.Len(t, items, 2)
	assert.Equal(t, uint32(15), items["alice"].Score)
	assert.Equal(t, uint32(65), items["bob"].Score)

	for mode, names := range map[vmetav1.CommonListOptions_OrderBy_Mode][]string{
		vmetav1.CommonListOptions_OrderBy_ASC:  {"alice", "carol", "bob"},
		vmetav1.CommonListOptions_OrderBy_DESC: {"bob", "carol", "alice"},
	} {
		ret, err := ts.srv.doListEntityRisk(ts.ctx, &vriskv1.ListEntityRiskOptions{
			OrderBy: &vriskv1.ListEntityRiskOptions_OrderBy{
				Type: vriskv1.ListEntityRiskOptions_OrderBy_SCORE_EXPIRES_AT,
				Mode: mode,
			},
		}, now)
		require.Nil(t, err)
		var got []string
		for _, item := range ret.Items {
			got = append(got, item.EntityRef.Name)
		}
		assert.Equal(t, names, got, "%s", mode)
	}
}

func TestConfirmedRetirement(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(time.Hour)

	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	alice := ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-alice", userName: "alice", at: testBase})
	bob := ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-bob", userName: "bob", at: testBase})
	ts.confirm(t, alice.item.Metadata.Uid, now)

	require.Nil(t, ts.srv.reconcileRules(ts.ctx, nil, now))

	ts.checkConfirmed(t, alice.item.Metadata.Uid, 65, now)
	assert.Equal(t, riskv1.Detection_Status_Retirement_DELETED,
		ts.getDetectionAt(t, alice.item.Metadata.Uid, now).Status.Retirement.Reason)
	assert.Equal(t, riskv1.Detection_Status_RETIRED, ts.getDetectionAt(t, bob.item.Metadata.Uid, now).Status.State)
}

func TestConfirmedLateLogs(t *testing.T) {
	ts := newTestServer(t)

	spec := newBruteForceSpec()
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER}
	rule := newTestRule("brute-force", spec)
	ts.activate(t, rule, testBase)

	insert := func(outcome riskv1.Event_Outcome, offsets ...time.Duration) {
		for _, offset := range offsets {
			ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", outcome, ""))
		}
	}
	run := func(offset time.Duration) []*detection {
		ts.setWatermarks(t, testBase.Add(offset*time.Minute))
		ts.run(t, rule, testBase.Add(offset*time.Minute))
		return ts.getDetections(t, rule.Metadata.Uid)
	}

	insert(riskv1.Event_FAILURE, 1, 2, 4)
	insert(riskv1.Event_SUCCESS, 5)
	rows := run(6)
	require.Len(t, rows, 1)
	uid := rows[0].item.Metadata.Uid
	ts.confirm(t, uid, testBase.Add(6*time.Minute))
	events := len(ts.listEvents(t, uid))
	assert.NotZero(t, events)

	insert(riskv1.Event_SUCCESS, 3)
	rows = run(7)
	require.Len(t, rows, 1)
	assert.False(t, rows[0].isRetracted)
	assert.Len(t, ts.listEvents(t, uid), events)
	ts.checkConfirmed(t, uid, rows[0].item.Status.BaseScore, testBase.Add(7*time.Minute))

	insert(riskv1.Event_FAILURE, 8, 9, 10)
	insert(riskv1.Event_SUCCESS, 11)
	rows = run(12)
	require.Len(t, rows, 1)
	assert.Equal(t, uint32(2), rows[0].item.Status.MatchCount)
	assert.Equal(t, testBase.Add(11*time.Minute), rows[0].item.Status.LastMatchAt.AsTime())
	ts.checkConfirmed(t, uid, rows[0].item.Status.BaseScore, testBase.Add(12*time.Minute))
}

func TestConfirmedMatches(t *testing.T) {
	ts := newTestServer(t)

	spec := newFailureThresholdSpec(1)
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER, Duration: minutes(15)}
	rule := newTestRule("failures", spec)
	ts.activate(t, rule, testBase)

	run := func(offsets ...time.Duration) []*detection {
		for _, offset := range offsets {
			ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, ""))
		}
		at := testBase.Add((offsets[len(offsets)-1] + 1) * time.Minute)
		ts.setWatermarks(t, at)
		ts.run(t, rule, at)
		return ts.getDetections(t, rule.Metadata.Uid)
	}

	rows := run(1)
	require.Len(t, rows, 1)
	uid := rows[0].item.Metadata.Uid
	ts.confirm(t, uid, testBase.Add(2*time.Minute))

	rows = run(3, 5, 10)
	require.Len(t, rows, 1)
	assert.Equal(t, uint32(4), rows[0].item.Status.MatchCount)
	assert.Equal(t, testBase.Add(25*time.Minute), rows[0].getExpiresAt())
	ts.checkConfirmed(t, uid, rows[0].item.Status.BaseScore, testBase.Add(20*time.Minute))

	rows = run(30)
	require.Len(t, rows, 2)
	assert.Equal(t, uid, rows[0].item.Metadata.Uid)
	assert.Equal(t, uint32(4), rows[0].item.Status.MatchCount)
	assert.Equal(t, uint32(1), rows[1].item.Status.MatchCount)
	assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, rows[1].item.Status.Triage.Status)
}

func TestConfirmedCleanup(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(200 * 24 * time.Hour)

	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	confirmed := ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-alice", userName: "alice", at: testBase})
	closed := ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-bob", userName: "bob", at: testBase})
	ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-carol", userName: "carol", at: testBase})
	ts.confirm(t, confirmed.item.Metadata.Uid, testBase)
	ts.triage(t, closed.item.Metadata.Uid, testBase, &riskv1.TriageDetectionRequest{
		Status:  riskv1.Detection_Status_Triage_CLOSED,
		Verdict: riskv1.Detection_Status_Triage_TRUE_POSITIVE,
		Reason:  "handled",
	})

	require.Nil(t, ts.srv.cleanup(ts.ctx, now))

	rows := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, rows, 1)
	ts.checkConfirmed(t, confirmed.item.Metadata.Uid, 65, now)

	ts.triage(t, confirmed.item.Metadata.Uid, now, &riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_CLOSED,
		Reason: "handled",
	})
	require.Nil(t, ts.srv.cleanup(ts.ctx, now))
	assert.Len(t, ts.getDetections(t, rule.Metadata.Uid), 1)
	require.Nil(t, ts.srv.cleanup(ts.ctx, now.Add(200*24*time.Hour)))
	assert.Len(t, ts.getDetections(t, rule.Metadata.Uid), 0)
}

func TestConfirmedManual(t *testing.T) {
	ts := newTestServer(t)
	ts.coreC.users = []*corev1.User{
		{Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"}, Spec: &corev1.User_Spec{}},
	}
	req := &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"},
		Severity:  riskv1.Severity_HIGH,
		Reason:    "phishing victim",
	}

	det, err := ts.srv.createDetection(ts.newActorCtx(t), req, testBase)
	require.Nil(t, err)
	assert.Equal(t, riskv1.Detection_Status_Triage_TRUE_POSITIVE, det.Status.Triage.Verdict)
	ts.checkConfirmed(t, det.Metadata.Uid, 65, testBase.Add(30*24*time.Hour))
	ts.triage(t, det.Metadata.Uid, testBase, &riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_CLOSED,
		Reason: "password reset",
	})
	assert.Len(t, ts.listEntityRiskAt(t, testBase), 0)

	req.Duration = minutes(60)
	det, err = ts.srv.createDetection(ts.newActorCtx(t), req, testBase)
	require.Nil(t, err)
	assert.Equal(t, riskv1.Detection_Status_Triage_INVESTIGATING, det.Status.Triage.Status)
	assert.Equal(t, riskv1.Detection_Status_Triage_VERDICT_UNSET, det.Status.Triage.Verdict)
	assert.Equal(t, testBase.Add(time.Hour), det.Status.ExpiresAt.AsTime())
	assert.Len(t, ts.listEntityRiskAt(t, testBase.Add(59*time.Minute)), 1)
	assert.Len(t, ts.listEntityRiskAt(t, testBase.Add(time.Hour)), 0)

	ts.confirm(t, det.Metadata.Uid, testBase.Add(2*time.Hour))
	ts.checkConfirmed(t, det.Metadata.Uid, 65, testBase.Add(30*24*time.Hour))
}

func TestConfirmedRespond(t *testing.T) {
	ts := newRiskTestServer(t)

	usr := ts.createUser(t)
	rule := ts.createRule(t, newResponseRuleSpec())
	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
		Target:  riskv1.EntityRisk_USER,
		Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect()},
	})
	now := time.Now().UTC().Truncate(time.Microsecond).Add(time.Minute)

	insert := func(at time.Time, isPartial bool) string {
		return ts.insertDetection(t, &testDetection{
			rule: rule, userUID: usr.Metadata.Uid, userName: usr.Metadata.Name, at: at, isPartial: isPartial,
		}).item.Metadata.Uid
	}
	confirm := func(uid string) {
		det := ts.getRow(t, uid)
		det.item.Status.Triage.Verdict = riskv1.Detection_Status_Triage_TRUE_POSITIVE
		det.setActive(now)
		ts.saveRows(t, []*detection{det}, now)
	}

	partial, expired := insert(now.Add(-3*time.Hour), true), insert(now.Add(-48*time.Hour), false)
	ts.respond(t, now)
	assert.Len(t, ts.listActions(t, policy), 0)

	confirm(partial)
	confirm(expired)
	ts.respond(t, now)

	actions := ts.listActions(t, policy)
	require.Len(t, actions, 1)
	assert.Equal(t, partial, actions[0].Spec.DetectionRef.Uid)
	assert.Len(t, ts.getRow(t, expired).item.Status.Responses, 0)
}
