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
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newRiskSignal(detectionUID string, severity riskv1.Severity, lastAt time.Time, refs matchRefs) *riskSignal {
	return &riskSignal{
		uid:          uuid.New().String(),
		name:         utilrand.GetRandomStringLowercase(8),
		detectionUID: detectionUID,
		severity:     severity,
		refs:         refs,
		lastAt:       lastAt,
		createdAt:    lastAt,
		updatedAt:    lastAt,
	}
}

func findEntityRisk(items []*riskv1.EntityRisk, kind, uid string) *riskv1.EntityRisk {
	for _, item := range items {
		if item.EntityRef.Kind == kind && item.EntityRef.Uid == uid {
			return item
		}
	}

	return nil
}

func TestComputeEntityRisks(t *testing.T) {
	now := testBase
	targets := map[string]riskv1.Detection_Spec_RiskTarget{
		"det-user":    riskv1.Detection_Spec_USER,
		"det-session": riskv1.Detection_Spec_SESSION,
	}

	alice := matchRefs{userUID: "alice", userName: "alice"}
	aliceSess := matchRefs{userUID: "alice", userName: "alice", sessionUID: "sess-1", sessionName: "sess-1"}
	bob := matchRefs{userUID: "bob", userName: "bob", sessionUID: "sess-2", sessionName: "sess-2"}

	t.Run("targets", func(t *testing.T) {
		items := computeEntityRisks([]*riskSignal{
			newRiskSignal("det-user", riskv1.Severity_MEDIUM, now.Add(-time.Hour), alice),
			newRiskSignal("det-session", riskv1.Severity_CRITICAL, now.Add(-2*time.Hour), aliceSess),
			newRiskSignal("det-session", riskv1.Severity_LOW, now.Add(-time.Hour), bob),
			newRiskSignal("det-none", riskv1.Severity_CRITICAL, now, bob),
		}, nil, targets, now)

		require.Len(t, items, 3)

		sess := findEntityRisk(items, ucorev1.KindSession, "sess-1")
		assert.Equal(t, riskv1.Severity_CRITICAL, sess.Level)
		assert.Equal(t, "alice", sess.UserRef.Uid)
		assert.Equal(t, now.Add(70*time.Hour), sess.ExpiresAt.AsTime())

		usr := findEntityRisk(items, ucorev1.KindUser, "alice")
		assert.Equal(t, riskv1.Severity_HIGH, usr.Level)
		assert.Equal(t, riskv1.Severity_HIGH, usr.ComputedLevel)
		assert.Len(t, usr.SignalRefs, 2)
		assert.Equal(t, now.Add(70*time.Hour), usr.ExpiresAt.AsTime())

		assert.Equal(t, riskv1.Severity_LOW, findEntityRisk(items, ucorev1.KindSession, "sess-2").Level)
		assert.Nil(t, findEntityRisk(items, ucorev1.KindUser, "bob"))

		assert.Equal(t, "sess-1", items[0].EntityRef.Uid)
	})

	t.Run("expiry", func(t *testing.T) {
		items := computeEntityRisks([]*riskSignal{
			newRiskSignal("det-user", riskv1.Severity_LOW, now.Add(-4*time.Hour), alice),
			newRiskSignal("det-user", riskv1.Severity_HIGH, now.Add(-25*time.Hour), alice),
		}, nil, targets, now)
		assert.Len(t, items, 0)

		items = computeEntityRisks([]*riskSignal{
			newRiskSignal("det-user", riskv1.Severity_MEDIUM, now.Add(-20*time.Hour), alice),
			newRiskSignal("det-user", riskv1.Severity_MEDIUM, now.Add(-time.Hour), alice),
		}, nil, targets, now)
		require.Len(t, items, 1)
		assert.Equal(t, now.Add(23*time.Hour), items[0].ExpiresAt.AsTime())
	})

	t.Run("overrides", func(t *testing.T) {
		items := computeEntityRisks([]*riskSignal{
			newRiskSignal("det-user", riskv1.Severity_HIGH, now.Add(-time.Hour), alice),
		}, []*riskOverride{
			{
				kind:      ucorev1.KindUser,
				uid:       "alice",
				name:      "alice",
				level:     riskv1.Severity_LOW,
				reason:    "travel",
				createdAt: now.Add(-time.Minute),
				expiresAt: now.Add(time.Hour),
			},
			{
				kind:      ucorev1.KindUser,
				uid:       "carol",
				name:      "carol",
				level:     riskv1.Severity_CRITICAL,
				reason:    "compromised",
				createdAt: now.Add(-time.Minute),
				expiresAt: now.Add(48 * time.Hour),
			},
			{
				kind:      ucorev1.KindUser,
				uid:       "dave",
				name:      "dave",
				level:     riskv1.Severity_CRITICAL,
				createdAt: now.Add(-2 * time.Hour),
				expiresAt: now,
			},
		}, targets, now)

		require.Len(t, items, 2)

		usr := findEntityRisk(items, ucorev1.KindUser, "alice")
		assert.Equal(t, riskv1.Severity_LOW, usr.Level)
		assert.Equal(t, riskv1.Severity_HIGH, usr.ComputedLevel)
		assert.Equal(t, "travel", usr.Override.Reason)
		assert.Equal(t, now.Add(time.Hour), usr.ExpiresAt.AsTime())

		carol := findEntityRisk(items, ucorev1.KindUser, "carol")
		assert.Equal(t, riskv1.Severity_CRITICAL, carol.Level)
		assert.Equal(t, riskv1.Severity_SEVERITY_UNSET, carol.ComputedLevel)
		assert.Equal(t, "carol", items[0].EntityRef.Uid)
	})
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

	require.Nil(t, ret.srv.initDB(ret.ctx))

	return ret
}

func (ts *riskTestServer) createDetection(t *testing.T, target riskv1.Detection_Spec_RiskTarget) *riskv1.Detection {
	t.Helper()

	spec := newFailureThresholdSpec(3)
	spec.RiskTarget = target

	ret, err := ts.srv.octeliumC.RiskC().CreateDetection(ts.ctx, &riskv1.Detection{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   spec,
		Status: &riskv1.Detection_Status{},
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

type testSignal struct {
	det      *riskv1.Detection
	severity riskv1.Severity
	usr      *corev1.User
	sess     *corev1.Session
	sourceIP string
	lastAt   time.Time
}

func (ts *riskTestServer) insertSignal(t *testing.T, arg *testSignal) string {
	t.Helper()

	var refs matchRefs
	if arg.usr != nil {
		refs.userUID, refs.userName = arg.usr.Metadata.Uid, arg.usr.Metadata.Name
	}
	if arg.sess != nil {
		refs.sessionUID, refs.sessionName = arg.sess.Metadata.Uid, arg.sess.Metadata.Name
	}
	refs.sourceIP = arg.sourceIP

	uid := uuid.New().String()
	args := []any{uid, "sig-" + utilrand.GetRandomStringLowercase(8), arg.det.Metadata.Uid, arg.det.Metadata.Name,
		int32(arg.severity), int32(arg.det.Spec.Category)}
	args = append(args, refs.values()...)
	args = append(args, arg.lastAt.Add(-time.Minute), arg.lastAt,
		int32(riskv1.Signal_Status_ACTIVE), int32(riskv1.Signal_Status_COMPLETE), arg.lastAt, arg.lastAt)

	_, err := ts.srv.db.ExecContext(ts.ctx, `
INSERT INTO signal (uid, name, detection_uid, detection_name, revision, group_key, severity, category,
	user_uid, user_name, session_uid, session_name, device_uid, device_name, service_uid, service_name, source_ip,
	first_at, last_at, match_count, state, coverage, created_at, updated_at)
VALUES (?, ?, ?, ?, 'rev', '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?)`, args...)
	require.Nil(t, err, "%+v", err)

	return uid
}

func TestEntityRiskAPI(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	det := ts.createDetection(t, riskv1.Detection_Spec_SESSION)
	usr := ts.createUser(t)
	sess := ts.createSession(t, usr)

	sigUID := ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_HIGH, usr: usr, sess: sess, lastAt: now.Add(-time.Minute),
	})

	sessRef := &metav1.ObjectReference{Kind: ucorev1.KindSession, Name: sess.Metadata.Name}
	usrRef := &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid}

	item, err := ts.srv.getEntityRisk(ctx, sessRef)
	require.Nil(t, err)
	assert.Equal(t, riskv1.Severity_HIGH, item.Level)
	assert.Equal(t, usr.Metadata.Uid, item.UserRef.Uid)

	item, err = ts.srv.getEntityRisk(ctx, usrRef)
	require.Nil(t, err)
	assert.Equal(t, riskv1.Severity_MEDIUM, item.Level)

	_, err = ts.srv.getEntityRisk(ctx, &metav1.ObjectReference{Kind: ucorev1.KindDevice, Name: "x"})
	assert.NotNil(t, err)

	itemList, err := ts.srv.listEntityRisk(ctx, &riskv1.ListEntityRiskOptions{
		EntityKind: riskv1.ListEntityRiskOptions_SESSION,
	})
	require.Nil(t, err)
	assert.Len(t, itemList.Items, 1)

	itemList, err = ts.srv.listEntityRisk(ctx, &riskv1.ListEntityRiskOptions{
		MinLevel: riskv1.Severity_HIGH,
	})
	require.Nil(t, err)
	require.Len(t, itemList.Items, 1)
	assert.Equal(t, ucorev1.KindSession, itemList.Items[0].EntityRef.Kind)

	itemList, err = ts.srv.listEntityRisk(ctx, &riskv1.ListEntityRiskOptions{
		UserRef: &metav1.ObjectReference{Name: usr.Metadata.Name},
		Common:  &metav1.CommonListOptions{ItemsPerPage: 1, Page: 1},
	})
	require.Nil(t, err)
	assert.Len(t, itemList.Items, 1)
	assert.Equal(t, uint32(2), itemList.ListResponseMeta.TotalCount)
	assert.False(t, itemList.ListResponseMeta.HasMore)

	_, err = ts.srv.setEntityRisk(ctx, &riskv1.SetEntityRiskRequest{
		EntityRef: usrRef,
		Level:     riskv1.Severity_CRITICAL,
	}, now)
	assert.NotNil(t, err)

	item, err = ts.srv.setEntityRisk(ctx, &riskv1.SetEntityRiskRequest{
		EntityRef: usrRef,
		Level:     riskv1.Severity_CRITICAL,
		Reason:    "confirmed compromise",
	}, now)
	require.Nil(t, err)
	assert.Equal(t, riskv1.Severity_CRITICAL, item.Level)
	assert.Equal(t, riskv1.Severity_MEDIUM, item.ComputedLevel)
	assert.Equal(t, usr.Metadata.Name, item.EntityRef.Name)

	_, err = ts.srv.setEntityRisk(ctx, &riskv1.SetEntityRiskRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "missing"},
		Level:     riskv1.Severity_LOW,
		Reason:    "x",
	}, now)
	assert.True(t, grpcerrIsNotFound(err))

	item, err = ts.srv.clearEntityRisk(ctx, &riskv1.ClearEntityRiskRequest{EntityRef: usrRef})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Severity_MEDIUM, item.Level)
	assert.Nil(t, item.Override)

	sig, err := ts.srv.dismissSignal(ctx, &riskv1.DismissSignalRequest{
		SignalRef: &metav1.ObjectReference{Uid: sigUID},
		Reason:    "expected",
	}, now)
	require.Nil(t, err)
	assert.Equal(t, "expected", sig.Status.Dismissal.Reason)
	assert.NotNil(t, sig.Status.ExpiresAt)

	_, err = ts.srv.getEntityRisk(ctx, sessRef)
	assert.True(t, grpcerrIsNotFound(err))

	item, err = ts.srv.clearEntityRisk(ctx, &riskv1.ClearEntityRiskRequest{EntityRef: usrRef})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Severity_SEVERITY_UNSET, item.Level)

	_, err = ts.srv.dismissSignal(ctx, &riskv1.DismissSignalRequest{
		SignalRef: &metav1.ObjectReference{Uid: uuid.New().String()},
	}, now)
	assert.True(t, grpcerrIsNotFound(err))
}

func (ts *riskTestServer) listCases(t *testing.T) []*riskv1.Case {
	t.Helper()

	itemList, err := ts.srv.octeliumC.RiskC().ListCase(ts.ctx, &rmetav1.ListOptions{})
	require.Nil(t, err)

	return itemList.Items
}

func TestCases(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	det := ts.createDetection(t, riskv1.Detection_Spec_USER)
	usr := ts.createUser(t)

	sig1 := ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_MEDIUM, usr: usr, lastAt: now.Add(-time.Hour),
	})
	ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_LOW, usr: usr, lastAt: now.Add(-time.Minute),
	})
	ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_HIGH, sourceIP: "198.51.100.1", lastAt: now.Add(-time.Minute),
	})

	require.Nil(t, ts.srv.syncCases(ctx))
	require.Nil(t, ts.srv.syncCases(ctx))

	cases := ts.listCases(t)
	require.Len(t, cases, 2)

	var userCase *riskv1.Case
	for _, c := range cases {
		assert.Equal(t, riskv1.Case_Status_OPEN, c.Status.State)
		assert.Equal(t, uint32(1), c.Status.SignalCount)
		if c.Status.UserRef != nil {
			userCase = c
			assert.Equal(t, "", c.Status.SourceIP)
		} else {
			assert.Equal(t, "198.51.100.1", c.Status.SourceIP)
			assert.Equal(t, riskv1.Severity_HIGH, c.Status.Severity)
		}
	}
	require.NotNil(t, userCase)
	assert.Equal(t, usr.Metadata.Uid, userCase.Status.UserRef.Uid)
	assert.Equal(t, riskv1.Severity_MEDIUM, userCase.Status.Severity)

	ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_CRITICAL, usr: usr, lastAt: now,
	})
	require.Nil(t, ts.srv.syncCases(ctx))

	userCase, err := ts.srv.getCase(ctx, &metav1.ObjectReference{Uid: userCase.Metadata.Uid}, "")
	require.Nil(t, err)
	assert.Equal(t, uint32(2), userCase.Status.SignalCount)
	assert.Equal(t, riskv1.Severity_CRITICAL, userCase.Status.Severity)
	assert.Len(t, ts.listCases(t), 2)

	sig, err := ts.srv.getSignal(ctx, &metav1.GetOptions{Uid: sig1})
	require.Nil(t, err)
	assert.Equal(t, userCase.Metadata.Name, sig.Status.CaseRef.Name)

	caseRef := &metav1.ObjectReference{Name: userCase.Metadata.Name}

	_, err = ts.srv.reopenCase(ctx, &riskv1.ReopenCaseRequest{CaseRef: caseRef})
	assert.NotNil(t, err)

	c, err := ts.srv.acknowledgeCase(ctx, &riskv1.AcknowledgeCaseRequest{CaseRef: caseRef, Reason: "looking"})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Case_Status_ACKNOWLEDGED, c.Status.State)

	_, err = ts.srv.acknowledgeCase(ctx, &riskv1.AcknowledgeCaseRequest{CaseRef: caseRef})
	assert.NotNil(t, err)

	_, err = ts.srv.resolveCase(ctx, &riskv1.ResolveCaseRequest{CaseRef: caseRef}, now)
	assert.NotNil(t, err)

	countRisk := func() int {
		signals, err := ts.srv.getRiskSignals(ctx, ts.srv.db, now)
		require.Nil(t, err)
		return len(signals)
	}
	assert.Equal(t, 4, countRisk())

	c, err = ts.srv.resolveCase(ctx, &riskv1.ResolveCaseRequest{
		CaseRef:     caseRef,
		Disposition: riskv1.Case_Status_FALSE_POSITIVE,
		Reason:      "test traffic",
	}, now)
	require.Nil(t, err)
	assert.Equal(t, riskv1.Case_Status_RESOLVED, c.Status.State)
	assert.NotNil(t, c.Status.ResolvedAt)
	assert.Equal(t, 2, countRisk())

	sig, err = ts.srv.getSignal(ctx, &metav1.GetOptions{Uid: sig1})
	require.Nil(t, err)
	assert.NotNil(t, sig.Status.Dismissal)

	ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_HIGH, usr: usr, lastAt: now,
	})
	require.Nil(t, ts.srv.syncCases(ctx))
	assert.Len(t, ts.listCases(t), 3)

	c, err = ts.srv.reopenCase(ctx, &riskv1.ReopenCaseRequest{CaseRef: caseRef})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Case_Status_OPEN, c.Status.State)
	assert.Equal(t, riskv1.Case_Status_DISPOSITION_UNSET, c.Status.Disposition)
	assert.Nil(t, c.Status.ResolvedAt)
	assert.Equal(t, 5, countRisk())
}

func (ts *riskTestServer) createPolicy(t *testing.T, spec *riskv1.ResponsePolicy_Spec) *riskv1.ResponsePolicy {
	t.Helper()

	ret, err := ts.srv.octeliumC.RiskC().CreateResponsePolicy(ts.ctx, &riskv1.ResponsePolicy{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   spec,
		Status: &riskv1.ResponsePolicy_Status{},
	})
	require.Nil(t, err)

	return ret
}

func (ts *riskTestServer) listActions(t *testing.T, policy *riskv1.ResponsePolicy) []*riskv1.Action {
	t.Helper()

	itemList, err := ts.srv.octeliumC.RiskC().ListAction(ts.ctx, &rmetav1.ListOptions{})
	require.Nil(t, err)

	var ret []*riskv1.Action
	for _, item := range itemList.Items {
		if item.Status.ResponsePolicyRef.GetUid() == policy.Metadata.Uid {
			ret = append(ret, item)
		}
	}

	return ret
}

func newRestrictSpec() *riskv1.Action_Spec {
	return &riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RestrictAccess_{
			RestrictAccess: &riskv1.Action_Spec_RestrictAccess{},
		},
	}
}

func newRevokeSpec() *riskv1.Action_Spec {
	return &riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RevokeSession_{
			RevokeSession: &riskv1.Action_Spec_RevokeSession{},
		},
	}
}

func newRiskLevelTrigger(kind riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_EntityKind,
	level riskv1.Severity) *riskv1.ResponsePolicy_Spec_Trigger {
	return &riskv1.ResponsePolicy_Spec_Trigger{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_{
			RiskLevel: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel{
				EntityKind: kind,
				MinLevel:   level,
			},
		},
	}
}

func TestResponses(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	det := ts.createDetection(t, riskv1.Detection_Spec_SESSION)
	usr := ts.createUser(t)
	sess := ts.createSession(t, usr)
	protected := ts.createUser(t, "break-glass")
	protectedSess := ts.createSession(t, protected)

	require.Nil(t, ts.srv.syncUsers(ctx))

	userPolicy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Trigger: newRiskLevelTrigger(riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_USER, riskv1.Severity_MEDIUM),
		Actions: []*riskv1.Action_Spec{newRestrictSpec(), newRevokeSpec()},
	})
	sessPolicy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
		Trigger: newRiskLevelTrigger(riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_SESSION, riskv1.Severity_HIGH),
		Actions: []*riskv1.Action_Spec{newRevokeSpec()},
	})
	reportPolicy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode: riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Trigger: &riskv1.ResponsePolicy_Spec_Trigger{
			Type: &riskv1.ResponsePolicy_Spec_Trigger_Signal_{
				Signal: &riskv1.ResponsePolicy_Spec_Trigger_Signal{
					Detections:  []string{det.Metadata.Name},
					MinSeverity: riskv1.Severity_HIGH,
				},
			},
		},
		Actions: []*riskv1.Action_Spec{newRestrictSpec()},
	})

	cc, err := ts.srv.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)
	cc.Spec.ProtectedGroups = []string{"break-glass"}
	_, err = ts.srv.octeliumC.RiskC().UpdateClusterConfig(ctx, cc)
	require.Nil(t, err)

	ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_LOW, usr: usr, sess: sess, lastAt: now.Add(-time.Minute),
	})
	ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_CRITICAL, usr: protected, sess: protectedSess, lastAt: now,
	})

	require.Nil(t, ts.srv.syncResponses(ctx, now))
	assert.Len(t, ts.listActions(t, userPolicy), 0)
	assert.Len(t, ts.listActions(t, sessPolicy), 0)
	assert.Len(t, ts.listActions(t, reportPolicy), 0)

	ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_HIGH, usr: usr, sess: sess, lastAt: now.Add(-time.Hour),
	})
	require.Nil(t, ts.srv.syncResponses(ctx, now))
	assert.Len(t, ts.listActions(t, reportPolicy), 0)
	assert.Len(t, ts.listActions(t, userPolicy), 1)

	now = time.Now().UTC()
	sigUID := ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_HIGH, usr: usr, sess: sess, lastAt: now,
	})

	require.Nil(t, ts.srv.syncResponses(ctx, now))
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(time.Second)))

	actions := ts.listActions(t, userPolicy)
	require.Len(t, actions, 1)
	assert.Equal(t, riskv1.Action_Status_APPROVED, actions[0].Status.State)
	assert.Equal(t, usr.Metadata.Name, actions[0].Spec.User)
	assert.Equal(t, "", actions[0].Spec.Session)
	assert.NotNil(t, actions[0].Spec.GetRestrictAccess())

	actions = ts.listActions(t, sessPolicy)
	require.Len(t, actions, 1)
	assert.Equal(t, riskv1.Action_Status_PENDING_APPROVAL, actions[0].Status.State)
	assert.Equal(t, sess.Metadata.Name, actions[0].Spec.Session)
	assert.Equal(t, sess.Metadata.Uid, actions[0].Status.SessionRef.Uid)
	assert.NotNil(t, actions[0].Status.ApprovalExpiresAt)

	actions = ts.listActions(t, reportPolicy)
	require.Len(t, actions, 1)
	assert.Equal(t, riskv1.Action_Status_SIMULATED, actions[0].Status.State)

	for _, uid := range ts.getSignalUIDs(t, usr) {
		_, err = ts.srv.dismissSignal(ctx, &riskv1.DismissSignalRequest{SignalRef: &metav1.ObjectReference{Uid: uid}}, now)
		require.Nil(t, err)
	}
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(2*time.Second)))
	assert.Contains(t, ts.getSignalUIDs(t, usr), sigUID)

	ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_HIGH, usr: usr, sess: sess, lastAt: now,
	})
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(3*time.Second)))

	assert.Len(t, ts.listActions(t, userPolicy), 2)
	assert.Len(t, ts.listActions(t, sessPolicy), 2)
	assert.Len(t, ts.listActions(t, reportPolicy), 2)

	cc, err = ts.srv.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)
	cc.Spec.Responses = &riskv1.ClusterConfig_Spec_Responses{IsDisabled: true}
	_, err = ts.srv.octeliumC.RiskC().UpdateClusterConfig(ctx, cc)
	require.Nil(t, err)

	other := ts.createUser(t)
	ts.insertSignal(t, &testSignal{
		det: det, severity: riskv1.Severity_HIGH, usr: other, sess: ts.createSession(t, other), lastAt: now,
	})
	require.Nil(t, ts.srv.syncUsers(ctx))
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(4*time.Second)))
	assert.Len(t, ts.listActions(t, userPolicy), 2)

	_, err = ts.srv.db.ExecContext(ctx, `UPDATE response_episode SET is_done = false`)
	require.Nil(t, err)
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(5*time.Second)))
	assert.Len(t, ts.listActions(t, userPolicy), 2)
}

func (ts *riskTestServer) getSignalUIDs(t *testing.T, usr *corev1.User) []string {
	t.Helper()

	var ret []string
	require.Nil(t, queryRows(ts.ctx, ts.srv.db, `SELECT uid FROM signal WHERE user_uid = ?`,
		[]any{usr.Metadata.Uid}, func(row rowScanner) error {
			var uid string
			if err := row.Scan(&uid); err != nil {
				return err
			}
			ret = append(ret, uid)
			return nil
		}))

	return ret
}

func TestResponseRateLimit(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	det := ts.createDetection(t, riskv1.Detection_Spec_USER)

	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:              riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Trigger:           newRiskLevelTrigger(riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_USER, riskv1.Severity_HIGH),
		Actions:           []*riskv1.Action_Spec{newRestrictSpec()},
		MaxActionsPerHour: 1,
	})

	for range 2 {
		ts.insertSignal(t, &testSignal{
			det: det, severity: riskv1.Severity_HIGH, usr: ts.createUser(t), lastAt: now,
		})
	}
	require.Nil(t, ts.srv.syncUsers(ctx))
	require.Nil(t, ts.srv.syncResponses(ctx, now))

	actions := ts.listActions(t, policy)
	require.Len(t, actions, 2)

	var states []riskv1.Action_Status_State
	for _, action := range actions {
		states = append(states, action.Status.State)
	}
	assert.ElementsMatch(t, []riskv1.Action_Status_State{
		riskv1.Action_Status_APPROVED, riskv1.Action_Status_PENDING_APPROVAL,
	}, states)
}

func TestGetRevisionRiskTarget(t *testing.T) {
	spec := newFailureThresholdSpec(3)
	rev := getRevision(spec)
	spec.RiskTarget = riskv1.Detection_Spec_SESSION
	assert.Equal(t, rev, getRevision(spec))
}

func grpcerrIsNotFound(err error) bool {
	return err != nil && grpcerr.IsNotFound(err)
}
