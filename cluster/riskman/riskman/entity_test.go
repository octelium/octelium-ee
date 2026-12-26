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
	"math/rand"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type riskTestServer struct {
	*testServer
	tst *tests.T
}

func newRiskTestServer(t *testing.T) *riskTestServer {
	t.Helper()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	db, err := sql.Open("duckdb", "")
	require.Nil(t, err)
	t.Cleanup(func() {
		db.Close()
	})

	ret := &riskTestServer{
		testServer: &testServer{
			ctx:    context.Background(),
			srv:    newServer(tst.C.OcteliumC, nil, db),
			events: make(map[*riskv1.Detection][]*riskv1.Event),
		},
		tst: tst,
	}

	ret.srv.celEngine, err = celengine.New(ret.ctx, &celengine.Opts{})
	require.Nil(t, err)
	require.Nil(t, ret.srv.initDB(ret.ctx))

	return ret
}

func (ts *riskTestServer) createRule(t *testing.T, spec *riskv1.DetectionRule_Spec) *riskv1.DetectionRule {
	t.Helper()

	ret, err := ts.srv.octeliumC.RiskC().CreateDetectionRule(ts.ctx, &riskv1.DetectionRule{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   spec,
		Status: &riskv1.DetectionRule_Status{},
	})
	require.Nil(t, err)

	return ret
}

func (ts *riskTestServer) createUser(t *testing.T, groups ...string) *corev1.User {
	t.Helper()

	ret, err := ts.srv.octeliumC.CoreC().CreateUser(ts.ctx, &corev1.User{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &corev1.User_Spec{
			Type:   corev1.User_Spec_HUMAN,
			Groups: groups,
		},
		Status: &corev1.User_Status{},
	})
	require.Nil(t, err)

	return ret
}

func (ts *riskTestServer) createSession(t *testing.T, usr *corev1.User) *corev1.Session {
	t.Helper()

	ret, err := ts.srv.octeliumC.CoreC().CreateSession(ts.ctx, &corev1.Session{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &corev1.Session_Spec{
			State: corev1.Session_Spec_ACTIVE,
		},
		Status: &corev1.Session_Status{
			Type:    corev1.Session_Status_CLIENT,
			UserRef: umetav1.GetObjectReference(usr),
		},
	})
	require.Nil(t, err)

	return ret
}

type testDetection struct {
	rule      *riskv1.DetectionRule
	userUID   string
	userName  string
	sessUID   string
	sessName  string
	at        time.Time
	now       time.Time
	isRetired bool
}

func (ts *testServer) insertDetection(t *testing.T, arg *testDetection) *detection {
	t.Helper()

	now := arg.now
	if now.IsZero() {
		now = arg.at
	}

	sw := newSweeper(arg.rule, "rev", arg.at, 1, now)
	sw.run([]*match{
		{
			groupKey: uuid.New().String(),
			at:       arg.at,
			firstAt:  arg.at,
			refs: matchRefs{
				userUID:     arg.userUID,
				userName:    arg.userName,
				sessionUID:  arg.sessUID,
				sessionName: arg.sessName,
			},
			status: &riskv1.Detection_Status{
				Type: &riskv1.Detection_Status_Threshold_{
					Threshold: &riskv1.Detection_Status_Threshold{Count: 1},
				},
			},
		},
	})
	require.Len(t, sw.touched, 1)
	if arg.isRetired {
		sw.touched[0].item.Status.Retirement = &riskv1.Detection_Status_Retirement{
			Reason:    riskv1.Detection_Status_Retirement_REVISED,
			CreatedAt: pbutils.Timestamp(now),
		}
	}
	ts.saveRows(t, sw.touched, now)

	return sw.touched[0]
}

func newEntityRule(name string, severity riskv1.Severity, target riskv1.EntityRisk_Kind,
	decay *metav1.Duration) *riskv1.DetectionRule {
	spec := newFailureThresholdSpec(3)
	spec.Severity = severity
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{
		Target:        target,
		DecayInterval: decay,
	}

	return newTestRule(name, spec)
}

func getContributions(item *riskv1.EntityRisk) []uint32 {
	var ret []uint32
	for _, c := range item.Contributions {
		ret = append(ret, c.Score)
	}

	return ret
}

func TestEntityRisk(t *testing.T) {
	ts := newTestServer(t)

	alice := &corev1.User{Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"}, Spec: &corev1.User_Spec{}}
	bob := &corev1.User{Metadata: &metav1.Metadata{Uid: "uid-bob", Name: "bob"}, Spec: &corev1.User_Spec{}}
	sess := &corev1.Session{
		Metadata: &metav1.Metadata{Uid: "uid-sess", Name: "sess"},
		Status:   &corev1.Session_Status{UserRef: &metav1.ObjectReference{Uid: "uid-alice", Name: "alice"}},
	}
	ts.coreC.users = []*corev1.User{alice, bob}
	ts.coreC.sessions = []*corev1.Session{sess}

	high := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, minutes(30))
	critical := newEntityRule("critical", riskv1.Severity_CRITICAL, riskv1.EntityRisk_USER, nil)
	medium := newEntityRule("medium", riskv1.Severity_MEDIUM, riskv1.EntityRisk_SESSION, nil)
	low := newEntityRule("low", riskv1.Severity_LOW, riskv1.EntityRisk_USER, nil)
	untargeted := newTestRule("untargeted", newFailureThresholdSpec(3))

	detHigh := ts.insertDetection(t, &testDetection{rule: high, userUID: "uid-alice", userName: "alice", at: testBase})
	detCritical := ts.insertDetection(t, &testDetection{
		rule: critical, userUID: "uid-alice", userName: "alice", at: testBase.Add(10 * time.Minute),
	})
	ts.insertDetection(t, &testDetection{
		rule: medium, userUID: "uid-alice", userName: "alice", sessUID: "uid-sess", sessName: "sess", at: testBase,
	})
	ts.insertDetection(t, &testDetection{
		rule: untargeted, userUID: "uid-bob", userName: "bob", at: testBase,
	})
	ts.insertDetection(t, &testDetection{
		rule: low, userUID: "uid-bob", userName: "bob", at: testBase, isRetired: true,
	})

	closed := ts.insertDetection(t, &testDetection{rule: low, userUID: "uid-bob", userName: "bob", at: testBase})
	closed.snapshot(testBase)
	closed.item.Status.Triage.Status = riskv1.Detection_Status_Triage_CLOSED
	closed.item.Status.Triage.Verdict = riskv1.Detection_Status_Triage_TRUE_POSITIVE
	closed.item.Status.ClosedAt = pbutils.Timestamp(testBase)
	ts.saveRows(t, []*detection{closed}, testBase)

	now := testBase.Add(20 * time.Minute)
	list := func(req *vriskv1.ListEntityRiskOptions, now time.Time) []*riskv1.EntityRisk {
		ret, err := ts.srv.doListEntityRisk(ts.ctx, req, now)
		require.Nil(t, err)
		if req.Common == nil {
			assert.Equal(t, uint32(len(ret.Items)), ret.ListResponseMeta.TotalCount)
		}
		return ret.Items
	}

	items := list(&vriskv1.ListEntityRiskOptions{}, now)
	require.Len(t, items, 2)
	assert.Equal(t, "uid-alice", items[0].EntityRef.Uid)
	assert.Equal(t, ucorev1.KindUser, items[0].EntityRef.Kind)
	assert.Equal(t, uint32(99), items[0].Score)
	assert.Equal(t, corev1.RiskState_CRITICAL, items[0].Level)
	assert.Equal(t, uint32(2), items[0].ContributionCount)
	assert.Equal(t, []uint32{90, 65}, getContributions(items[0]))
	assert.Equal(t, detCritical.item.Metadata.Uid, items[0].Contributions[0].DetectionRef.Uid)
	assert.Equal(t, critical.Metadata.Uid, items[0].Contributions[0].DetectionRuleRef.Uid)
	assert.Equal(t, detHigh.item.Status.ExpiresAt.AsTime(), items[0].Contributions[1].ExpiresAt.AsTime())
	assert.Equal(t, testBase.Add(30*time.Minute), items[0].Contributions[1].ScoreExpiresAt.AsTime())
	assert.Equal(t, testBase.Add(10*time.Minute+72*time.Hour), items[0].ExpiresAt.AsTime())
	assert.Equal(t, testBase.Add(30*time.Minute), items[0].ScoreExpiresAt.AsTime())

	assert.Equal(t, "uid-sess", items[1].EntityRef.Uid)
	assert.Equal(t, ucorev1.KindSession, items[1].EntityRef.Kind)
	assert.Equal(t, "uid-alice", items[1].UserRef.Uid)
	assert.Equal(t, uint32(40), items[1].Score)

	assert.Len(t, list(&vriskv1.ListEntityRiskOptions{MinLevel: corev1.RiskState_HIGH}, now), 1)
	assert.Len(t, list(&vriskv1.ListEntityRiskOptions{MinLevel: corev1.RiskState_CRITICAL}, now), 1)
	assert.Len(t, list(&vriskv1.ListEntityRiskOptions{Kind: riskv1.EntityRisk_SESSION}, now), 1)
	assert.Len(t, list(&vriskv1.ListEntityRiskOptions{UserRef: &metav1.ObjectReference{Name: "bob"}}, now), 0)
	assert.Len(t, list(&vriskv1.ListEntityRiskOptions{UserRef: &metav1.ObjectReference{Name: "alice"}}, now), 2)

	items = list(&vriskv1.ListEntityRiskOptions{
		Common: &vmetav1.CommonListOptions{ItemsPerPage: 1, Page: 1},
	}, now)
	require.Len(t, items, 1)
	assert.Equal(t, "uid-sess", items[0].EntityRef.Uid)

	items = list(&vriskv1.ListEntityRiskOptions{UserRef: &metav1.ObjectReference{Name: "alice"}},
		testBase.Add(10*time.Minute+72*time.Hour))
	assert.Len(t, items, 0)

	get := func(ref *metav1.ObjectReference, now time.Time) *riskv1.EntityRisk {
		ret, err := ts.srv.getEntityRisk(ts.ctx, &riskv1.GetEntityRiskRequest{EntityRef: ref}, now)
		require.Nil(t, err, "%+v", err)
		return ret
	}

	item := get(&metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"}, now)
	assert.Equal(t, uint32(99), item.Score)
	assert.Equal(t, "uid-alice", item.EntityRef.Uid)

	item = get(&metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: "uid-bob"}, now)
	assert.Equal(t, uint32(0), item.Score)
	assert.Equal(t, "bob", item.EntityRef.Name)
	assert.Equal(t, "bob", item.UserRef.Name)
	assert.Nil(t, item.ExpiresAt)

	item = get(&metav1.ObjectReference{Kind: ucorev1.KindSession, Name: "sess"}, now)
	assert.Equal(t, uint32(40), item.Score)
	assert.Equal(t, "alice", item.UserRef.Name)

	_, err := ts.srv.getEntityRisk(ts.ctx, &riskv1.GetEntityRiskRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "carol"},
	}, now)
	assert.True(t, grpcerr.IsNotFound(err))
}

func TestEntityRiskDecay(t *testing.T) {
	ts := newTestServer(t)

	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, minutes(30))
	ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-alice", userName: "alice", at: testBase})

	for _, itm := range []struct {
		at             time.Duration
		score          uint32
		scoreExpiresAt time.Duration
	}{
		{at: 0, score: 65, scoreExpiresAt: 30 * time.Minute},
		{at: 35 * time.Minute, score: 40, scoreExpiresAt: time.Hour},
		{at: 40 * time.Minute, score: 65, scoreExpiresAt: 70 * time.Minute},
		{at: 45 * time.Minute, score: 65, scoreExpiresAt: 70 * time.Minute},
		{at: 3 * time.Hour, score: 1, scoreExpiresAt: 40*time.Minute + 24*time.Hour},
	} {
		if itm.at == 40*time.Minute {
			ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-alice", userName: "alice", at: testBase.Add(itm.at)})
		}

		ret, err := ts.srv.listEntityRisk(ts.ctx, &riskv1.ListEntityRiskOptions{}, testBase.Add(itm.at))
		require.Nil(t, err)
		require.Len(t, ret.Items, 1, "%s", itm.at)
		assert.Equal(t, itm.score, ret.Items[0].Score, "%s", itm.at)
		assert.Equal(t, testBase.Add(itm.scoreExpiresAt), ret.Items[0].ScoreExpiresAt.AsTime(), "%s", itm.at)
	}
}

func TestScoreSQL(t *testing.T) {
	ts := newTestServer(t)

	for range 2000 {
		baseScore := uint32(1 + rand.Intn(100))
		lastMatchAt := testBase.Add(time.Duration(rand.Int63n(int64(time.Hour)))).Truncate(time.Microsecond)
		decay := time.Duration(rand.Intn(3)) * time.Duration(1+rand.Intn(120)) * time.Minute
		expiresAt := lastMatchAt.Add(time.Duration(1+rand.Intn(48)) * time.Hour)
		now := testBase.Add(time.Duration(rand.Int63n(int64(50 * time.Hour)))).Truncate(time.Microsecond)

		var decayArg any
		if decay > 0 {
			decayArg = decay.Microseconds()
		}

		var score int64
		var scoreExpiresAt time.Time
		require.Nil(t, ts.srv.db.QueryRow(`SELECT detection_score(?, ?, ?, ?),
	detection_score_expires_at(?, ?, ?, ?, ?)`,
			baseScore, lastMatchAt, decayArg, now,
			baseScore, lastMatchAt, decayArg, expiresAt, now).Scan(&score, &scoreExpiresAt))

		assert.Equal(t, int64(riskutils.GetScore(baseScore, lastMatchAt, decay, now)), score)
		assert.Equal(t, riskutils.GetScoreExpiresAt(baseScore, lastMatchAt, decay, expiresAt, now),
			scoreExpiresAt.UTC())
	}
}
