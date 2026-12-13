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
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/apis/rsc/rriskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/rgx"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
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
	if target == riskv1.Detection_Spec_SESSION {
		spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_USER, riskv1.Event_SESSION}
	}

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
		getRevision(arg.det.Spec), int32(arg.severity), int32(arg.det.Spec.Category)}
	args = append(args, refs.values()...)
	args = append(args, arg.lastAt.Add(-time.Minute), arg.lastAt,
		int32(riskv1.Signal_Status_ACTIVE), int32(riskv1.Signal_Status_COMPLETE), arg.lastAt, arg.lastAt)

	_, err := ts.srv.db.ExecContext(ts.ctx, `
INSERT INTO signal (uid, name, detection_uid, detection_name, revision, group_key, severity, category,
	user_uid, user_name, session_uid, session_name, device_uid, device_name, service_uid, service_name, source_ip,
	first_at, last_at, match_count, state, coverage, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?)`, args...)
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

	_, err = ts.srv.reopenCase(ctx, &riskv1.ReopenCaseRequest{CaseRef: caseRef})
	assert.NotNil(t, err)

	for _, item := range ts.listCases(t) {
		if item.Status.UserRef != nil && item.Status.State == riskv1.Case_Status_OPEN {
			_, err = ts.srv.resolveCase(ctx, &riskv1.ResolveCaseRequest{
				CaseRef:     &metav1.ObjectReference{Uid: item.Metadata.Uid},
				Disposition: riskv1.Case_Status_TRUE_POSITIVE,
			}, now)
			require.Nil(t, err)
		}
	}
	assert.Equal(t, 3, countRisk())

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

func TestEpisodeRetryAfterPolicyEdit(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx

	det := ts.createDetection(t, riskv1.Detection_Spec_USER)
	usr := ts.createUser(t)
	require.Nil(t, ts.srv.syncUsers(ctx))

	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Trigger: newRiskLevelTrigger(riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_USER, riskv1.Severity_MEDIUM),
		Actions: []*riskv1.Action_Spec{newRestrictSpec()},
	})

	now := time.Now().UTC()
	ts.insertSignal(t, &testSignal{
		det: det, usr: usr, severity: riskv1.Severity_HIGH, lastAt: now,
	})

	detections, err := ts.srv.getRiskDetections(ctx)
	require.Nil(t, err)
	snap, err := ts.srv.getRiskSnapshot(ctx, detections, now)
	require.Nil(t, err)
	entities := getPolicyEntities(policy, snap, now)
	require.Len(t, entities, 1)
	require.Nil(t, ts.srv.startEpisodes(ctx, policy, entities, now))

	policy.Spec.Mode = riskv1.ResponsePolicy_Spec_REPORT_ONLY
	policy.Spec.ExcludedUsers = []string{usr.Metadata.Name}
	policy.Spec.Actions[0].Reason = "edited"
	policy, err = ts.srv.octeliumC.RiskC().UpdateResponsePolicy(ctx, policy)
	require.Nil(t, err)
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(time.Minute)))
	assert.Len(t, ts.listActions(t, policy), 0)

	policy.Spec.ExcludedUsers = nil
	policy, err = ts.srv.octeliumC.RiskC().UpdateResponsePolicy(ctx, policy)
	require.Nil(t, err)
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(2*time.Minute)))

	actions := ts.listActions(t, policy)
	require.Len(t, actions, 1)
	assert.Equal(t, riskv1.Action_Status_SIMULATED, actions[0].Status.State)
	assert.Equal(t, "edited", actions[0].Spec.Reason)
}

func TestResponseScope(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	det := ts.createDetection(t, riskv1.Detection_Spec_USER)
	usr := ts.createUser(t, "contractors")
	require.Nil(t, ts.srv.syncUsers(ctx))

	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Trigger: newRiskLevelTrigger(riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_USER, riskv1.Severity_MEDIUM),
		Groups:  []string{"contractors"},
		Actions: []*riskv1.Action_Spec{newRestrictSpec()},
	})
	ts.insertSignal(t, &testSignal{
		det: det, usr: usr, severity: riskv1.Severity_HIGH, lastAt: now,
	})

	setGroups := func(groups ...string) {
		usr.Spec.Groups = groups
		var err error
		usr, err = ts.srv.octeliumC.CoreC().UpdateUser(ctx, usr)
		require.Nil(t, err)
	}

	setGroups()
	ts.srv.mu.Lock()
	ts.srv.usersSynced = false
	ts.srv.mu.Unlock()
	require.Nil(t, ts.srv.syncResponses(ctx, now))
	assert.Len(t, ts.listActions(t, policy), 0)

	require.Nil(t, ts.srv.syncUsers(ctx))
	require.Nil(t, ts.srv.syncResponses(ctx, now))
	assert.Len(t, ts.listActions(t, policy), 0)

	setGroups("contractors")
	require.Nil(t, ts.srv.syncUsers(ctx))
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(time.Second)))
	assert.Len(t, ts.listActions(t, policy), 1)

	setGroups()
	require.Nil(t, ts.srv.syncUsers(ctx))
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(2*time.Second)))
	active, err := ts.srv.getActiveEpisodes(ctx)
	require.Nil(t, err)
	assert.Len(t, active, 0)

	setGroups("contractors")
	require.Nil(t, ts.srv.syncUsers(ctx))
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(3*time.Second)))
	assert.Len(t, ts.listActions(t, policy), 2)
}

func TestSignalTrigger(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx

	det := ts.createDetection(t, riskv1.Detection_Spec_USER)
	usr := ts.createUser(t)
	sess := ts.createSession(t, usr)
	require.Nil(t, ts.srv.syncUsers(ctx))

	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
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

	now := time.Now().UTC()
	ts.insertSignal(t, &testSignal{
		det: det, usr: usr, sess: sess, severity: riskv1.Severity_HIGH, lastAt: now,
	})
	require.Nil(t, ts.srv.syncResponses(ctx, now))

	actions := ts.listActions(t, policy)
	require.Len(t, actions, 1)
	assert.Equal(t, usr.Metadata.Name, actions[0].Spec.User)
	assert.Equal(t, "", actions[0].Spec.Session)
	assert.Nil(t, actions[0].Status.SessionRef)

	var err error
	for i, isDisabled := range []bool{true, false} {
		policy.Spec.IsDisabled = isDisabled
		policy, err = ts.srv.octeliumC.RiskC().UpdateResponsePolicy(ctx, policy)
		require.Nil(t, err)
		require.Nil(t, ts.srv.syncResponses(ctx, now.Add(time.Duration(i+1)*time.Second)))
	}
	assert.Len(t, ts.listActions(t, policy), 1)

	det.Spec.IsDisabled = true
	_, err = ts.srv.octeliumC.RiskC().UpdateDetection(ctx, det)
	require.Nil(t, err)
	ts.insertSignal(t, &testSignal{
		det: det, usr: usr, severity: riskv1.Severity_HIGH, lastAt: now.Add(3 * time.Second),
	})
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(3*time.Second)))
	assert.Len(t, ts.listActions(t, policy), 1)
}

func TestResponseRateLimitAutomatic(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	det := ts.createDetection(t, riskv1.Detection_Spec_USER)
	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:              riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Trigger:           newRiskLevelTrigger(riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_USER, riskv1.Severity_HIGH),
		Actions:           []*riskv1.Action_Spec{newRestrictSpec()},
		MaxActionsPerHour: 1,
	})

	insertUsers := func() {
		for range 2 {
			ts.insertSignal(t, &testSignal{
				det: det, severity: riskv1.Severity_HIGH, usr: ts.createUser(t), lastAt: now,
			})
		}
		require.Nil(t, ts.srv.syncUsers(ctx))
	}

	insertUsers()
	require.Nil(t, ts.srv.syncResponses(ctx, now))
	require.Len(t, ts.listActions(t, policy), 2)

	policy.Spec.Mode = riskv1.ResponsePolicy_Spec_AUTOMATIC
	policy, err := ts.srv.octeliumC.RiskC().UpdateResponsePolicy(ctx, policy)
	require.Nil(t, err)

	insertUsers()
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(time.Second)))

	var states []riskv1.Action_Status_State
	for _, action := range ts.listActions(t, policy) {
		if action.Status.State != riskv1.Action_Status_SIMULATED {
			states = append(states, action.Status.State)
		}
	}
	assert.ElementsMatch(t, []riskv1.Action_Status_State{
		riskv1.Action_Status_APPROVED, riskv1.Action_Status_PENDING_APPROVAL,
	}, states)
}

func TestGetActionPrefix(t *testing.T) {
	for _, name := range []string{
		"a", strings.Repeat("a", 29), strings.Repeat("a", 28) + "-b", strings.Repeat("a", 30), strings.Repeat("a", 40),
	} {
		prefix := getActionPrefix(name)
		for idx := range 8 {
			assert.True(t, rgx.NameMain.MatchString(fmt.Sprintf("%s-%d", prefix, idx)), prefix)
		}
	}
}

func TestRiskCurrentRevision(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	det := ts.createDetection(t, riskv1.Detection_Spec_USER)
	usr := ts.createUser(t)

	oldUID := ts.insertSignal(t, &testSignal{
		det: det, usr: usr, severity: riskv1.Severity_CRITICAL, lastAt: now,
	})
	_, err := ts.srv.db.ExecContext(ctx, `UPDATE signal SET revision = 'old' WHERE uid = ?`, oldUID)
	require.Nil(t, err)
	ts.insertSignal(t, &testSignal{
		det: det, usr: usr, severity: riskv1.Severity_MEDIUM, lastAt: now,
	})

	items, err := ts.srv.getEntityRisks(ctx, now)
	require.Nil(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, riskv1.Severity_MEDIUM, items[0].Level)

	det.Spec.IsDisabled = true
	_, err = ts.srv.octeliumC.RiskC().UpdateDetection(ctx, det)
	require.Nil(t, err)
	items, err = ts.srv.getEntityRisks(ctx, now)
	require.Nil(t, err)
	assert.Len(t, items, 0)
}

type lostReplyOcteliumC struct {
	octeliumc.ClientInterface
	riskC *lostReplyRiskC
}

func (c *lostReplyOcteliumC) RiskC() rriskv1.ResourceServiceClient {
	return c.riskC
}

type lostReplyRiskC struct {
	rriskv1.ResourceServiceClient
	isLost bool
}

func (c *lostReplyRiskC) UpdateCase(ctx context.Context,
	in *riskv1.Case, opts ...grpc.CallOption) (*riskv1.Case, error) {
	ret, err := c.ResourceServiceClient.UpdateCase(ctx, in, opts...)
	if err == nil && c.isLost {
		return nil, errors.New("lost reply")
	}
	return ret, err
}

func TestCaseLostReply(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	riskC := &lostReplyRiskC{ResourceServiceClient: ts.srv.octeliumC.RiskC()}
	ts.srv.octeliumC = &lostReplyOcteliumC{ClientInterface: ts.srv.octeliumC, riskC: riskC}

	det := ts.createDetection(t, riskv1.Detection_Spec_USER)
	usr := ts.createUser(t)
	ts.insertSignal(t, &testSignal{
		det: det, usr: usr, severity: riskv1.Severity_HIGH, lastAt: now,
	})
	require.Nil(t, ts.srv.syncCases(ctx))
	cases := ts.listCases(t)
	require.Len(t, cases, 1)
	caseRef := &metav1.ObjectReference{Uid: cases[0].Metadata.Uid}

	countRisk := func() int {
		items, err := ts.srv.getEntityRisks(ctx, now)
		require.Nil(t, err)
		return len(items)
	}
	require.Equal(t, 1, countRisk())

	riskC.isLost = true
	c, err := ts.srv.resolveCase(ctx, &riskv1.ResolveCaseRequest{
		CaseRef:     caseRef,
		Disposition: riskv1.Case_Status_FALSE_POSITIVE,
	}, now)
	require.Nil(t, err)
	assert.Equal(t, riskv1.Case_Status_RESOLVED, c.Status.State)
	assert.Equal(t, 0, countRisk())
	riskC.isLost = false

	_, err = ts.srv.db.ExecContext(ctx, `UPDATE signal SET case_dismissed = NULL`)
	require.Nil(t, err)
	assert.Equal(t, 1, countRisk())

	_, err = ts.srv.resolveCase(ctx, &riskv1.ResolveCaseRequest{
		CaseRef:     caseRef,
		Disposition: riskv1.Case_Status_FALSE_POSITIVE,
	}, now)
	require.Nil(t, err)
	assert.Equal(t, 0, countRisk())

	_, err = ts.srv.resolveCase(ctx, &riskv1.ResolveCaseRequest{
		CaseRef:     caseRef,
		Disposition: riskv1.Case_Status_TRUE_POSITIVE,
	}, now)
	assert.NotNil(t, err)

	_, err = ts.srv.reopenCase(ctx, &riskv1.ReopenCaseRequest{CaseRef: caseRef})
	require.Nil(t, err)
	assert.Equal(t, 1, countRisk())

	_, err = ts.srv.db.ExecContext(ctx, `UPDATE signal SET case_dismissed = true, case_resolved = true`)
	require.Nil(t, err)
	require.Nil(t, ts.srv.syncCases(ctx))
	assert.Equal(t, 1, countRisk())

	_, err = ts.srv.getCase(ctx, &metav1.ObjectReference{Uid: caseRef.Uid, Name: "other"}, "")
	assert.NotNil(t, err)
}

func TestEntityRefs(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	det := ts.createDetection(t, riskv1.Detection_Spec_USER)
	alice := ts.createUser(t)
	bob := ts.createUser(t)
	ts.insertSignal(t, &testSignal{
		det: det, usr: alice, severity: riskv1.Severity_HIGH, lastAt: now,
	})

	mixed := &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: alice.Metadata.Uid, Name: bob.Metadata.Name}
	_, err := ts.srv.setEntityRisk(ctx, &riskv1.SetEntityRiskRequest{
		EntityRef: mixed, Level: riskv1.Severity_LOW, Reason: "x",
	}, now)
	assert.NotNil(t, err)
	_, err = ts.srv.getEntityRisk(ctx, mixed)
	assert.NotNil(t, err)
	_, err = ts.srv.clearEntityRisk(ctx, &riskv1.ClearEntityRiskRequest{EntityRef: mixed})
	assert.NotNil(t, err)

	byName := &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: alice.Metadata.Name}
	item, err := ts.srv.getEntityRisk(ctx, byName)
	require.Nil(t, err)
	assert.Equal(t, alice.Metadata.Uid, item.EntityRef.Uid)

	_, err = ts.srv.db.ExecContext(ctx, `
INSERT INTO risk_override (kind, uid, name, level, reason, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ucorev1.KindUser, uuid.New().String(), alice.Metadata.Name, int32(riskv1.Severity_CRITICAL), "old",
		now, now.Add(time.Hour))
	require.Nil(t, err)

	_, err = ts.srv.setEntityRisk(ctx, &riskv1.SetEntityRiskRequest{
		EntityRef: byName, Level: riskv1.Severity_LOW, Reason: "x",
	}, now)
	require.Nil(t, err)
	_, err = ts.srv.clearEntityRisk(ctx, &riskv1.ClearEntityRiskRequest{EntityRef: byName})
	require.Nil(t, err)

	var count int
	require.Nil(t, ts.srv.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM risk_override WHERE name = ?`, alice.Metadata.Name).Scan(&count))
	assert.Equal(t, 1, count)

	_, err = ts.srv.listEntityRisk(ctx, &riskv1.ListEntityRiskOptions{EntityKind: 100})
	assert.NotNil(t, err)
	_, err = ts.srv.listEntityRisk(ctx, &riskv1.ListEntityRiskOptions{
		UserRef: &metav1.ObjectReference{Kind: ucorev1.KindSession, Name: alice.Metadata.Name},
	})
	assert.NotNil(t, err)
}

func TestDismissSignalReplay(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	det := ts.createDetection(t, riskv1.Detection_Spec_USER)
	usr := ts.createUser(t)
	uid1 := ts.insertSignal(t, &testSignal{det: det, usr: usr, severity: riskv1.Severity_HIGH, lastAt: now})
	uid2 := ts.insertSignal(t, &testSignal{det: det, usr: usr, severity: riskv1.Severity_HIGH, lastAt: now})
	_, err := ts.srv.db.ExecContext(ctx, `UPDATE signal SET name = 'dup' WHERE uid IN (?, ?)`, uid1, uid2)
	require.Nil(t, err)

	_, err = ts.srv.dismissSignal(ctx, &riskv1.DismissSignalRequest{
		SignalRef: &metav1.ObjectReference{Name: "dup"},
	}, now)
	assert.NotNil(t, err)
	assert.Len(t, ts.getSignalUIDs(t, usr), 2)

	sig, err := ts.srv.dismissSignal(ctx, &riskv1.DismissSignalRequest{
		SignalRef: &metav1.ObjectReference{Uid: uid1},
		Reason:    "expected",
	}, now)
	require.Nil(t, err)

	replay, err := ts.srv.dismissSignal(ctx, &riskv1.DismissSignalRequest{
		SignalRef: &metav1.ObjectReference{Uid: uid1},
		Reason:    "expected",
	}, now.Add(time.Minute))
	require.Nil(t, err)
	assert.Equal(t, sig.Status.Dismissal.CreatedAt.AsTime(), replay.Status.Dismissal.CreatedAt.AsTime())

	_, err = ts.srv.dismissSignal(ctx, &riskv1.DismissSignalRequest{
		SignalRef: &metav1.ObjectReference{Uid: uid1},
		Reason:    "other",
	}, now)
	assert.NotNil(t, err)

	_, err = ts.srv.dismissSignal(ctx, &riskv1.DismissSignalRequest{
		SignalRef: &metav1.ObjectReference{Uid: uid2, Name: "other"},
	}, now)
	assert.NotNil(t, err)

	signals, err := ts.srv.getRiskSignals(ctx, ts.srv.db, now)
	require.Nil(t, err)
	require.Len(t, signals, 1)
	assert.Equal(t, uid2, signals[0].uid)
}

type failCreateRiskC struct {
	rriskv1.ResourceServiceClient
	user string
}

func (c *failCreateRiskC) CreateAction(ctx context.Context,
	in *riskv1.Action, opts ...grpc.CallOption) (*riskv1.Action, error) {
	if in.Spec.User == c.user {
		return nil, errors.New("create failed")
	}
	return c.ResourceServiceClient.CreateAction(ctx, in, opts...)
}

type failCreateOcteliumC struct {
	octeliumc.ClientInterface
	riskC *failCreateRiskC
}

func (c *failCreateOcteliumC) RiskC() rriskv1.ResourceServiceClient {
	return c.riskC
}

func TestCreateActionsContinue(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	det := ts.createDetection(t, riskv1.Detection_Spec_USER)
	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
		Mode:    riskv1.ResponsePolicy_Spec_REPORT_ONLY,
		Trigger: newRiskLevelTrigger(riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_USER, riskv1.Severity_HIGH),
		Actions: []*riskv1.Action_Spec{newRestrictSpec()},
	})

	failing, other := ts.createUser(t), ts.createUser(t)
	for _, usr := range []*corev1.User{failing, other} {
		ts.insertSignal(t, &testSignal{det: det, severity: riskv1.Severity_HIGH, usr: usr, lastAt: now})
	}
	require.Nil(t, ts.srv.syncUsers(ctx))

	octeliumC := ts.srv.octeliumC
	ts.srv.octeliumC = &failCreateOcteliumC{
		ClientInterface: octeliumC,
		riskC:           &failCreateRiskC{ResourceServiceClient: octeliumC.RiskC(), user: failing.Metadata.Name},
	}

	require.Nil(t, ts.srv.syncResponses(ctx, now))
	actions := ts.listActions(t, policy)
	require.Len(t, actions, 1)
	assert.Equal(t, other.Metadata.Name, actions[0].Spec.User)

	ts.srv.octeliumC = octeliumC
	require.Nil(t, ts.srv.syncResponses(ctx, now.Add(time.Second)))
	assert.Len(t, ts.listActions(t, policy), 2)
}

func TestEntitySignalOrder(t *testing.T) {
	now := testBase
	targets := map[string]riskv1.Detection_Spec_RiskTarget{
		"det-user": riskv1.Detection_Spec_USER,
	}
	alice := matchRefs{userUID: "alice", userName: "alice"}

	var signals []*riskSignal
	for range maxEntitySignalRefs + 1 {
		signals = append(signals, newRiskSignal("det-user", riskv1.Severity_HIGH, now.Add(-time.Hour), alice))
	}

	var uids []string
	for _, sig := range signals {
		uids = append(uids, sig.uid)
	}
	slices.Sort(uids)

	for range 5 {
		rand.Shuffle(len(signals), func(i, j int) {
			signals[i], signals[j] = signals[j], signals[i]
		})

		items := computeEntityRisks(signals, nil, targets, now)
		require.Len(t, items, 1)

		var refs []string
		for _, ref := range items[0].SignalRefs {
			refs = append(refs, ref.Uid)
		}
		assert.Equal(t, uids[:maxEntitySignalRefs], refs)
	}
}

type failListRiskC struct {
	rriskv1.ResourceServiceClient
}

func (c *failListRiskC) ListDetection(ctx context.Context,
	in *rmetav1.ListOptions, opts ...grpc.CallOption) (*riskv1.DetectionList, error) {
	return nil, errors.New("list failed")
}

type failListOcteliumC struct {
	octeliumc.ClientInterface
	riskC *failListRiskC
}

func (c *failListOcteliumC) RiskC() rriskv1.ResourceServiceClient {
	return c.riskC
}

func TestSetEntityRiskReadFailure(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx
	now := time.Now().UTC()

	usr := ts.createUser(t)
	usrRef := &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid}

	octeliumC := ts.srv.octeliumC
	ts.srv.octeliumC = &failListOcteliumC{
		ClientInterface: octeliumC,
		riskC:           &failListRiskC{ResourceServiceClient: octeliumC.RiskC()},
	}

	countOverrides := func() int {
		var ret int
		require.Nil(t, ts.srv.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM risk_override`).Scan(&ret))
		return ret
	}

	_, err := ts.srv.setEntityRisk(ctx, &riskv1.SetEntityRiskRequest{
		EntityRef: usrRef, Level: riskv1.Severity_HIGH, Reason: "x",
	}, now)
	assert.NotNil(t, err)
	assert.Equal(t, 0, countOverrides())

	ts.srv.octeliumC = octeliumC
	_, err = ts.srv.setEntityRisk(ctx, &riskv1.SetEntityRiskRequest{
		EntityRef: usrRef, Level: riskv1.Severity_HIGH, Reason: "x",
	}, now)
	require.Nil(t, err)
	assert.Equal(t, 1, countOverrides())

	ts.srv.octeliumC = &failListOcteliumC{
		ClientInterface: octeliumC,
		riskC:           &failListRiskC{ResourceServiceClient: octeliumC.RiskC()},
	}
	_, err = ts.srv.clearEntityRisk(ctx, &riskv1.ClearEntityRiskRequest{EntityRef: usrRef})
	assert.NotNil(t, err)
	assert.Equal(t, 1, countOverrides())
}

func TestSignalTriggerNoUser(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx

	spec := newFailureThresholdSpec(3)
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SOURCE_IP}
	det, err := ts.srv.octeliumC.RiskC().CreateDetection(ctx, &riskv1.Detection{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   spec,
		Status: &riskv1.Detection_Status{},
	})
	require.Nil(t, err)

	usr := ts.createUser(t)
	require.Nil(t, ts.srv.syncUsers(ctx))

	policy := ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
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

	now := time.Now().UTC()
	ts.insertSignal(t, &testSignal{det: det, usr: usr, severity: riskv1.Severity_HIGH, lastAt: now})
	require.Nil(t, ts.srv.syncResponses(ctx, now))
	assert.Len(t, ts.listActions(t, policy), 0)

	var count int
	require.Nil(t, ts.srv.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM response_episode WHERE policy_uid = ?`, policy.Metadata.Uid).Scan(&count))
	assert.Equal(t, 0, count)
}
