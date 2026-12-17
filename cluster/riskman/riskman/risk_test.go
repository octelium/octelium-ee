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
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"
)

func TestComputeEntityRisks(t *testing.T) {
	now := testBase
	alice := entityKey{kind: riskv1.EntityRisk_USER, uid: "alice"}

	contribution := func(level corev1.RiskState_Level, expiresIn time.Duration, isAfter bool) *riskContribution {
		return &riskContribution{
			entityKey: alice,
			name:      "alice",
			level:     level,
			expiresAt: now.Add(expiresIn),
			isAfter:   isAfter,
		}
	}
	override := func(level corev1.RiskState_Level, expiresIn time.Duration) *riskOverride {
		return &riskOverride{
			entityKey: alice,
			name:      "alice",
			level:     level,
			expiresAt: now.Add(expiresIn),
		}
	}

	for _, itm := range []struct {
		name          string
		contributions []*riskContribution
		override      *riskOverride
		level         corev1.RiskState_Level
		computed      corev1.RiskState_Level
		expiresIn     time.Duration
	}{
		{
			name: "highest",
			contributions: []*riskContribution{
				contribution(corev1.RiskState_LOW, 10*time.Hour, false),
				contribution(corev1.RiskState_HIGH, time.Hour, false),
				contribution(corev1.RiskState_HIGH, 2*time.Hour, false),
			},
			level:     corev1.RiskState_HIGH,
			computed:  corev1.RiskState_HIGH,
			expiresIn: 2 * time.Hour,
		},
		{
			name:      "override",
			override:  override(corev1.RiskState_CRITICAL, time.Hour),
			level:     corev1.RiskState_CRITICAL,
			expiresIn: time.Hour,
		},
		{
			name:          "lowered",
			contributions: []*riskContribution{contribution(corev1.RiskState_HIGH, 10*time.Hour, false)},
			override:      override(corev1.RiskState_LOW, time.Hour),
			level:         corev1.RiskState_LOW,
			computed:      corev1.RiskState_HIGH,
			expiresIn:     time.Hour,
		},
		{
			name: "lowered then raised",
			contributions: []*riskContribution{
				contribution(corev1.RiskState_HIGH, 10*time.Hour, false),
				contribution(corev1.RiskState_CRITICAL, 5*time.Hour, true),
			},
			override:  override(corev1.RiskState_LOW, time.Hour),
			level:     corev1.RiskState_CRITICAL,
			computed:  corev1.RiskState_CRITICAL,
			expiresIn: 5 * time.Hour,
		},
		{
			name: "same level",
			contributions: []*riskContribution{
				contribution(corev1.RiskState_HIGH, 10*time.Hour, false),
			},
			override:  override(corev1.RiskState_HIGH, time.Hour),
			level:     corev1.RiskState_HIGH,
			computed:  corev1.RiskState_HIGH,
			expiresIn: 10 * time.Hour,
		},
		{
			name: "older at the raised level",
			contributions: []*riskContribution{
				contribution(corev1.RiskState_HIGH, 10*time.Hour, false),
				contribution(corev1.RiskState_HIGH, 2*time.Hour, true),
			},
			override:  override(corev1.RiskState_LOW, time.Hour),
			level:     corev1.RiskState_HIGH,
			computed:  corev1.RiskState_HIGH,
			expiresIn: 2 * time.Hour,
		},
		{
			name: "lowered with an older lower level",
			contributions: []*riskContribution{
				contribution(corev1.RiskState_HIGH, 2*time.Hour, false),
				contribution(corev1.RiskState_LOW, 24*time.Hour, false),
			},
			override:  override(corev1.RiskState_LOW, time.Hour),
			level:     corev1.RiskState_LOW,
			computed:  corev1.RiskState_HIGH,
			expiresIn: time.Hour,
		},
		{
			name: "raised below an older level",
			contributions: []*riskContribution{
				contribution(corev1.RiskState_HIGH, 2*time.Hour, false),
				contribution(corev1.RiskState_MEDIUM, 24*time.Hour, true),
			},
			override:  override(corev1.RiskState_LOW, time.Hour),
			level:     corev1.RiskState_MEDIUM,
			computed:  corev1.RiskState_HIGH,
			expiresIn: time.Hour,
		},
	} {
		t.Run(itm.name, func(t *testing.T) {
			var overrides []*riskOverride
			if itm.override != nil {
				overrides = append(overrides, itm.override)
			}

			items := computeEntityRisks(itm.contributions, overrides)
			require.Len(t, items, 1)
			item := items[alice]
			assert.Equal(t, itm.level, item.level)
			assert.Equal(t, itm.computed, item.computedLevel)
			assert.Equal(t, now.Add(itm.expiresIn), item.expiresAt)
			assert.Equal(t, "alice", item.name)
		})
	}

	assert.Len(t, computeEntityRisks(nil, nil), 0)
}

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
			ctx: context.Background(),
			srv: newServer(tst.C.OcteliumC, nil, db),
		},
		tst: tst,
	}

	ret.srv.celEngine, err = celengine.New(ret.ctx, &celengine.Opts{})
	require.Nil(t, err)
	require.Nil(t, ret.srv.initDB(ret.ctx))

	return ret
}

func (ts *riskTestServer) createRule(t *testing.T, target riskv1.EntityRisk_Kind) *riskv1.DetectionRule {
	t.Helper()

	spec := newFailureThresholdSpec(3)
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{Target: target}
	if target == riskv1.EntityRisk_SESSION {
		spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_USER, riskv1.Event_SESSION}
	}

	ret, err := ts.srv.octeliumC.RiskC().CreateDetectionRule(ts.ctx, &riskv1.DetectionRule{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   spec,
		Status: &riskv1.DetectionRule_Status{},
	})
	require.Nil(t, err)

	ts.activate(t, ret, testBase)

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
	severity  riskv1.Severity
	usr       *corev1.User
	sess      *corev1.Session
	at        time.Time
	isPartial bool
	status    *riskv1.Detection_Status
}

func (ts *riskTestServer) insertDetection(t *testing.T, arg *testDetection) *metav1.ObjectReference {
	t.Helper()

	var refs matchRefs
	if arg.usr != nil {
		refs.userUID, refs.userName = arg.usr.Metadata.Uid, arg.usr.Metadata.Name
	}
	if arg.sess != nil {
		refs.sessionUID, refs.sessionName = arg.sess.Metadata.Uid, arg.sess.Metadata.Name
	}

	rule := &riskv1.DetectionRule{
		Metadata: arg.rule.Metadata,
		Spec:     arg.rule.Spec,
	}
	rule.Spec.Severity = arg.severity

	status := arg.status
	if status == nil {
		status = &riskv1.Detection_Status{}
	}

	m := newMerger(rule, "rev", 1, nil)
	m.add(&match{
		groupKey:  uuid.New().String(),
		at:        arg.at,
		firstAt:   arg.at,
		refs:      refs,
		isPartial: arg.isPartial,
		status:    status,
	})
	m.changed[0].touch(arg.at, nil, "")

	require.Nil(t, ts.srv.withTx(ts.ctx, func(tx *sql.Tx) error {
		if err := ts.srv.saveDetections(ts.ctx, tx, m.changed); err != nil {
			return err
		}
		return ts.srv.refreshEntityRisks(ts.ctx, tx, arg.at)
	}))

	return &metav1.ObjectReference{
		Uid: m.changed[0].item.Metadata.Uid,
	}
}

func (ts *riskTestServer) review(t *testing.T, state riskv1.Detection_Status_Review_State, refs ...*metav1.ObjectReference) {
	t.Helper()

	req := &riskv1.ReviewDetectionRequest{
		State: state,
	}
	for _, ref := range refs {
		det, err := ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Uid: ref.Uid})
		require.Nil(t, err)
		req.DetectionRefs = append(req.DetectionRefs, &metav1.ObjectReference{
			Uid:             ref.Uid,
			ResourceVersion: det.Metadata.ResourceVersion,
		})
	}

	_, err := ts.srv.reviewDetection(ts.ctx, req, time.Now().UTC())
	require.Nil(t, err)
}

func (ts *riskTestServer) getLevel(t *testing.T, ref *metav1.ObjectReference, now time.Time) corev1.RiskState_Level {
	t.Helper()

	ret, err := ts.srv.getEntityRisk(ts.ctx, &riskv1.GetEntityRiskRequest{EntityRef: ref}, now)
	require.Nil(t, err)
	return ret.Level
}

func (ts *riskTestServer) getActorCtx(sess *corev1.Session) context.Context {
	refBytes, _ := pbutils.MarshalJSON(umetav1.GetObjectReference(sess), false)
	return metadata.NewIncomingContext(ts.ctx, metadata.Pairs("x-octelium-session-ref", string(refBytes)))
}

func TestEntityRiskAPI(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	sessRule := ts.createRule(t, riskv1.EntityRisk_SESSION)
	userRule := ts.createRule(t, riskv1.EntityRisk_USER)
	usr := ts.createUser(t)
	sess := ts.createSession(t, usr)
	admin := ts.createUser(t)

	sessRef := &metav1.ObjectReference{Kind: ucorev1.KindSession, Name: sess.Metadata.Name}
	usrRef := &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid}

	item, err := ts.srv.getEntityRisk(ctx, &riskv1.GetEntityRiskRequest{EntityRef: sessRef}, now)
	require.Nil(t, err)
	assert.Equal(t, corev1.RiskState_LEVEL_UNSET, item.Level)
	assert.Equal(t, sess.Metadata.Uid, item.EntityRef.Uid)
	assert.Equal(t, usr.Metadata.Uid, item.UserRef.Uid)
	assert.Nil(t, item.ExpiresAt)

	sessDetection := ts.insertDetection(t, &testDetection{
		rule: sessRule, severity: riskv1.Severity_HIGH, usr: usr, sess: sess, at: now.Add(-time.Minute),
	})
	ts.insertDetection(t, &testDetection{
		rule: userRule, severity: riskv1.Severity_MEDIUM, usr: usr, sess: sess, at: now.Add(-time.Minute),
	})

	item, err = ts.srv.getEntityRisk(ctx, &riskv1.GetEntityRiskRequest{EntityRef: sessRef}, now)
	require.Nil(t, err)
	assert.Equal(t, corev1.RiskState_HIGH, item.Level)
	require.Len(t, item.Contributions, 1)
	assert.Equal(t, sessDetection.Uid, item.Contributions[0].DetectionRef.Uid)
	assert.Equal(t, sessRule.Metadata.Uid, item.Contributions[0].DetectionRuleRef.Uid)
	assert.Equal(t, item.ExpiresAt.AsTime(), item.Contributions[0].ExpiresAt.AsTime())

	assert.Equal(t, corev1.RiskState_MEDIUM, ts.getLevel(t, usrRef, now))
	assert.Equal(t, corev1.RiskState_LEVEL_UNSET, ts.getLevel(t, usrRef, now.Add(30*24*time.Hour)))

	for _, itm := range []struct {
		req   *riskv1.ListEntityRiskOptions
		count int
	}{
		{req: &riskv1.ListEntityRiskOptions{}, count: 2},
		{req: &riskv1.ListEntityRiskOptions{Kind: riskv1.EntityRisk_SESSION}, count: 1},
		{req: &riskv1.ListEntityRiskOptions{MinLevel: corev1.RiskState_HIGH}, count: 1},
		{req: &riskv1.ListEntityRiskOptions{UserRef: &metav1.ObjectReference{Name: usr.Metadata.Name}}, count: 2},
		{req: &riskv1.ListEntityRiskOptions{UserRef: &metav1.ObjectReference{Name: admin.Metadata.Name}}, count: 0},
	} {
		list, err := ts.srv.listEntityRisk(ctx, itm.req, now)
		require.Nil(t, err)
		assert.Len(t, list.Items, itm.count)
		assert.Equal(t, uint32(itm.count), list.ListResponseMeta.TotalCount)
		for _, item := range list.Items {
			assert.Len(t, item.Contributions, 1)
		}
	}

	list, err := ts.srv.listEntityRisk(ctx, &riskv1.ListEntityRiskOptions{
		Common: &metav1.CommonListOptions{ItemsPerPage: 1, Page: 1},
	}, now)
	require.Nil(t, err)
	require.Len(t, list.Items, 1)
	assert.Equal(t, ucorev1.KindUser, list.Items[0].EntityRef.Kind)
	assert.False(t, list.ListResponseMeta.HasMore)

	_, err = ts.srv.setRiskOverride(ctx, &riskv1.SetRiskOverrideRequest{
		EntityRef: usrRef,
		Level:     corev1.RiskState_CRITICAL,
	}, now)
	assert.True(t, grpcerr.IsInvalidArg(err))

	item, err = ts.srv.setRiskOverride(ts.getActorCtx(ts.createSession(t, admin)), &riskv1.SetRiskOverrideRequest{
		EntityRef: usrRef,
		Level:     corev1.RiskState_CRITICAL,
		Reason:    "confirmed compromise",
	}, now)
	require.Nil(t, err)
	assert.Equal(t, corev1.RiskState_CRITICAL, item.Level)
	assert.Equal(t, corev1.RiskState_MEDIUM, item.ComputedLevel)
	assert.Equal(t, usr.Metadata.Name, item.EntityRef.Name)
	assert.Equal(t, "confirmed compromise", item.Override.Reason)
	assert.Equal(t, admin.Metadata.Uid, item.Override.UserRef.Uid)
	assert.Equal(t, now.UnixMicro(), item.UpdatedAt.AsTime().UnixMicro())

	_, err = ts.srv.setRiskOverride(ctx, &riskv1.SetRiskOverrideRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "missing"},
		Level:     corev1.RiskState_LOW,
		Reason:    "x",
	}, now)
	assert.True(t, grpcerr.IsNotFound(err))

	item, err = ts.srv.clearRiskOverride(ctx, &riskv1.ClearRiskOverrideRequest{
		EntityRef:       usrRef,
		ResourceVersion: item.Override.ResourceVersion,
	}, now)
	require.Nil(t, err)
	assert.Equal(t, corev1.RiskState_MEDIUM, item.Level)
	assert.Nil(t, item.Override)

	ts.review(t, riskv1.Detection_Status_Review_BENIGN_POSITIVE, sessDetection)
	assert.Equal(t, corev1.RiskState_LEVEL_UNSET, ts.getLevel(t, sessRef, now))
	ts.review(t, riskv1.Detection_Status_Review_TRUE_POSITIVE, sessDetection)
	assert.Equal(t, corev1.RiskState_HIGH, ts.getLevel(t, sessRef, now))
	ts.review(t, riskv1.Detection_Status_Review_OPEN, sessDetection)
	assert.Equal(t, corev1.RiskState_HIGH, ts.getLevel(t, sessRef, now))
}

func TestRiskOverrideRaised(t *testing.T) {
	ts := newRiskTestServer(t)
	now := time.Now().UTC()

	rule := ts.createRule(t, riskv1.EntityRisk_USER)
	usr := ts.createUser(t)
	usrRef := &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid}

	ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: usr, at: now.Add(-time.Hour)})

	_, err := ts.srv.setRiskOverride(ts.ctx, &riskv1.SetRiskOverrideRequest{
		EntityRef: usrRef,
		Level:     corev1.RiskState_LOW,
		Reason:    "travel",
	}, now)
	require.Nil(t, err)
	assert.Equal(t, corev1.RiskState_LOW, ts.getLevel(t, usrRef, now))

	ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_CRITICAL, usr: usr, at: now.Add(time.Minute)})
	assert.Equal(t, corev1.RiskState_CRITICAL, ts.getLevel(t, usrRef, now.Add(time.Minute)))
}

func TestEntityRiskUsable(t *testing.T) {
	ts := newRiskTestServer(t)
	now := time.Now().UTC()

	rule := ts.createRule(t, riskv1.EntityRisk_USER)
	usr, other := ts.createUser(t), ts.createUser(t)
	usrRef := umetav1.GetObjectReference(usr)

	ts.insertDetection(t, &testDetection{
		rule: rule, severity: riskv1.Severity_HIGH, usr: other, at: now, isPartial: true,
	})
	assert.Equal(t, corev1.RiskState_LEVEL_UNSET, ts.getLevel(t, umetav1.GetObjectReference(other), now))

	ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: usr, at: now})
	assert.Equal(t, corev1.RiskState_HIGH, ts.getLevel(t, usrRef, now))

	updatedAt := func() time.Time {
		item, err := ts.srv.getEntityRisk(ts.ctx, &riskv1.GetEntityRiskRequest{EntityRef: usrRef}, now)
		require.Nil(t, err)
		return item.UpdatedAt.AsTime()
	}
	initial := updatedAt()
	ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: usr, at: now.Add(time.Minute)})
	assert.Equal(t, initial, updatedAt())

	require.Nil(t, ts.srv.cleanupRuleStates(ts.ctx, map[string]bool{}, now))
	assert.Equal(t, corev1.RiskState_LEVEL_UNSET, ts.getLevel(t, usrRef, now))

	ts.run(t, rule, now)
	assert.Equal(t, corev1.RiskState_HIGH, ts.getLevel(t, usrRef, now))
}

func TestEntityRefs(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	alice := ts.createUser(t)
	bob := ts.createUser(t)

	mixed := &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: alice.Metadata.Uid, Name: bob.Metadata.Name}
	for _, ref := range []*metav1.ObjectReference{
		mixed, nil, {Name: alice.Metadata.Name}, {Kind: ucorev1.KindDevice, Name: "x"}, {Kind: ucorev1.KindUser},
		{Kind: ucorev1.KindUser, Uid: "invalid"},
	} {
		_, err := ts.srv.setRiskOverride(ctx, &riskv1.SetRiskOverrideRequest{
			EntityRef: ref, Level: corev1.RiskState_LOW, Reason: "x",
		}, now)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
		_, err = ts.srv.getEntityRisk(ctx, &riskv1.GetEntityRiskRequest{EntityRef: ref}, now)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
		_, err = ts.srv.clearRiskOverride(ctx, &riskv1.ClearRiskOverrideRequest{EntityRef: ref, ResourceVersion: "1"}, now)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}

	byName := &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: alice.Metadata.Name}
	item, err := ts.srv.setRiskOverride(ctx, &riskv1.SetRiskOverrideRequest{
		EntityRef: byName, Level: corev1.RiskState_LOW, Reason: "x",
	}, now)
	require.Nil(t, err)
	assert.Equal(t, alice.Metadata.Uid, item.EntityRef.Uid)
	assert.Nil(t, item.Override.UserRef)

	_, err = ts.srv.listEntityRisk(ctx, &riskv1.ListEntityRiskOptions{Kind: 100}, now)
	assert.True(t, grpcerr.IsInvalidArg(err))
	_, err = ts.srv.listEntityRisk(ctx, &riskv1.ListEntityRiskOptions{MinLevel: 100}, now)
	assert.True(t, grpcerr.IsInvalidArg(err))
	_, err = ts.srv.listEntityRisk(ctx, &riskv1.ListEntityRiskOptions{UserRef: &metav1.ObjectReference{}}, now)
	assert.True(t, grpcerr.IsInvalidArg(err))
}

func TestToRiskLevel(t *testing.T) {
	for severity, level := range map[riskv1.Severity]corev1.RiskState_Level{
		riskv1.Severity_LOW:      corev1.RiskState_LOW,
		riskv1.Severity_MEDIUM:   corev1.RiskState_MEDIUM,
		riskv1.Severity_HIGH:     corev1.RiskState_HIGH,
		riskv1.Severity_CRITICAL: corev1.RiskState_CRITICAL,
	} {
		assert.Equal(t, level, riskutils.ToRiskLevel(severity))
	}
}

func TestRefreshEntityRisksMany(t *testing.T) {
	ts := newTestServer(t)
	now := testBase

	const count = 2*entityRiskSaveBatch + 10
	insert := func(level corev1.RiskState_Level, expiresAt time.Time) {
		_, err := ts.srv.db.Exec(fmt.Sprintf(`
INSERT INTO risk_override (kind, uid, name, user_uid, user_name, level, reason, created_at, expires_at)
SELECT %d, 'uid-' || i, 'name-' || i, 'uid-' || i, 'name-' || i, ?, 'reason', ?, ? FROM range(%d) t(i)
ON CONFLICT (kind, uid) DO UPDATE SET level = excluded.level, expires_at = excluded.expires_at`,
			riskv1.EntityRisk_USER, count), int32(level), now, expiresAt)
		require.Nil(t, err)
	}
	refresh := func(now time.Time) []*entityRisk {
		require.Nil(t, ts.srv.withTx(ts.ctx, func(tx *sql.Tx) error {
			return ts.srv.refreshEntityRisks(ts.ctx, tx, now)
		}))
		items, err := listEntityRisks(ts.ctx, ts.srv.db, "true", nil)
		require.Nil(t, err)
		return items
	}

	insert(corev1.RiskState_LOW, now.Add(time.Hour))
	items := refresh(now)
	require.Len(t, items, count)
	uids := make(map[string]bool)
	for _, item := range items {
		uids[item.uid] = true
		assert.Equal(t, strings.Replace(item.uid, "uid-", "name-", 1), item.name)
		assert.Equal(t, corev1.RiskState_LOW, item.level)
		assert.Equal(t, now.Add(time.Hour), item.expiresAt)
		assert.Equal(t, now, item.updatedAt)
	}
	assert.Len(t, uids, count)

	insert(corev1.RiskState_HIGH, now.Add(2*time.Hour))
	items = refresh(now.Add(time.Minute))
	require.Len(t, items, count)
	for _, item := range items {
		assert.Equal(t, corev1.RiskState_HIGH, item.level)
		assert.Equal(t, now.Add(time.Minute), item.updatedAt)
	}

	assert.Len(t, refresh(now.Add(2*time.Hour)), 0)
}

func TestRiskOverrideVersion(t *testing.T) {
	ts := newRiskTestServer(t)
	now := time.Now().UTC()

	rule := ts.createRule(t, riskv1.EntityRisk_USER)
	usr := ts.createUser(t)
	usrRef := &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid}

	set := func(level corev1.RiskState_Level, version string, at time.Time) (*riskv1.EntityRisk, error) {
		return ts.srv.setRiskOverride(ts.ctx, &riskv1.SetRiskOverrideRequest{
			EntityRef:       usrRef,
			Level:           level,
			Duration:        minutes(30),
			Reason:          "x",
			ResourceVersion: version,
		}, at)
	}
	clearOverride := func(version string) (*riskv1.EntityRisk, error) {
		return ts.srv.clearRiskOverride(ts.ctx, &riskv1.ClearRiskOverrideRequest{
			EntityRef:       usrRef,
			ResourceVersion: version,
		}, now.Add(4*time.Minute))
	}

	_, err := set(corev1.RiskState_LOW, "unknown", now)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)

	item, err := set(corev1.RiskState_LOW, "", now)
	require.Nil(t, err)
	first := item.Override.ResourceVersion
	assert.NotEmpty(t, first)

	ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: usr, at: now.Add(time.Minute)})
	_, err = set(corev1.RiskState_LOW, "", now.Add(2*time.Minute))
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
	assert.Equal(t, corev1.RiskState_HIGH, ts.getLevel(t, usrRef, now.Add(2*time.Minute)))

	item, err = set(corev1.RiskState_CRITICAL, first, now.Add(3*time.Minute))
	require.Nil(t, err)
	second := item.Override.ResourceVersion
	assert.NotEqual(t, first, second)

	_, err = clearOverride("")
	assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	_, err = clearOverride(first)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
	assert.Equal(t, corev1.RiskState_CRITICAL, ts.getLevel(t, usrRef, now.Add(4*time.Minute)))

	for range 2 {
		item, err = clearOverride(second)
		require.Nil(t, err)
		assert.Nil(t, item.Override)
		assert.Equal(t, corev1.RiskState_HIGH, item.Level)
	}

	_, err = set(corev1.RiskState_LOW, "", now.Add(5*time.Minute))
	require.Nil(t, err)
	_, err = set(corev1.RiskState_MEDIUM, "", now.Add(time.Hour))
	assert.Nil(t, err)
}

func TestEntityRiskNextLevel(t *testing.T) {
	ts := newRiskTestServer(t)
	now := time.Now().UTC()

	rule := ts.createRule(t, riskv1.EntityRisk_USER)
	usr := ts.createUser(t)
	usrRef := &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid}

	rule.Spec.Risk.Duration = minutes(5)
	ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_CRITICAL, usr: usr, at: now})
	rule.Spec.Risk.Duration = minutes(10)
	ts.insertDetection(t, &testDetection{rule: rule, severity: riskv1.Severity_HIGH, usr: usr, at: now})

	assert.Equal(t, corev1.RiskState_CRITICAL, ts.getLevel(t, usrRef, now.Add(4*time.Minute)))

	item, err := ts.srv.getEntityRisk(ts.ctx, &riskv1.GetEntityRiskRequest{EntityRef: usrRef}, now.Add(6*time.Minute))
	require.Nil(t, err)
	assert.Equal(t, corev1.RiskState_HIGH, item.Level)
	assert.Equal(t, now.Add(10*time.Minute).UnixMicro(), item.ExpiresAt.AsTime().UnixMicro())
	assert.Len(t, item.Contributions, 1)

	assert.Equal(t, corev1.RiskState_LEVEL_UNSET, ts.getLevel(t, usrRef, now.Add(11*time.Minute)))
}
