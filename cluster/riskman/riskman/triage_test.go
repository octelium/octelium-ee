// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (ts *testServer) getRow(t *testing.T, uid string) *detection {
	t.Helper()

	ret, err := listDetections(ts.ctx, ts.srv.db, `uid = ?`, []any{uid})
	require.Nil(t, err)
	require.Len(t, ret, 1)
	return ret[0]
}

func getCode(err error) codes.Code {
	return status.Code(err)
}

func TestTriageDetection(t *testing.T) {
	ts := newTestServer(t)
	ts.coreC.users = []*corev1.User{
		{Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"}, Spec: &corev1.User_Spec{}},
	}

	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	det := ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-bob", userName: "bob", at: testBase})
	uid := det.item.Metadata.Uid
	now := testBase.Add(time.Minute)
	ctx := ts.newActorCtx(t)

	triage := func(req *riskv1.TriageDetectionRequest) (*detection, error) {
		req.DetectionRefs = []*metav1.ObjectReference{getDetectionRef(ts.getRow(t, uid))}
		resp, err := ts.srv.triageDetection(ctx, req, now)
		if err != nil {
			return nil, err
		}
		ret := ts.getRow(t, uid)
		require.Len(t, resp.DetectionRefs, 1)
		assert.Equal(t, ret.item.Metadata.ResourceVersion, resp.DetectionRefs[0].ResourceVersion)
		return ret, nil
	}

	_, err := ts.srv.triageDetection(ts.ctx, &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{getDetectionRef(det)},
		Status:        riskv1.Detection_Status_Triage_INVESTIGATING,
	}, now)
	assert.Equal(t, codes.PermissionDenied, getCode(err))

	_, err = ts.srv.triageDetection(ctx, &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{{Uid: uid, ResourceVersion: "stale"}},
		Status:        riskv1.Detection_Status_Triage_INVESTIGATING,
	}, now)
	assert.Equal(t, codes.FailedPrecondition, getCode(err))

	_, err = ts.srv.triageDetection(ctx, &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{getDetectionRef(det), getDetectionRef(det)},
		Status:        riskv1.Detection_Status_Triage_INVESTIGATING,
	}, now)
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = triage(&riskv1.TriageDetectionRequest{})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = triage(&riskv1.TriageDetectionRequest{
		Status:      riskv1.Detection_Status_Triage_INVESTIGATING,
		AssigneeRef: &metav1.ObjectReference{Name: "carol"},
	})
	assert.True(t, grpcerr.IsNotFound(err))

	version := ts.getRow(t, uid).item.Metadata.ResourceVersion
	row, err := triage(&riskv1.TriageDetectionRequest{
		Status:      riskv1.Detection_Status_Triage_INVESTIGATING,
		AssigneeRef: &metav1.ObjectReference{Name: "alice"},
	})
	require.Nil(t, err)
	tr := row.item.Status.Triage
	assert.Equal(t, riskv1.Detection_Status_Triage_INVESTIGATING, tr.Status)
	assert.Equal(t, "uid-alice", tr.AssigneeRef.Uid)
	assert.Equal(t, ucorev1.KindUser, tr.AssigneeRef.Kind)
	assert.Equal(t, "uid-actor", tr.UserRef.Uid)
	assert.Equal(t, now, tr.UpdatedAt.AsTime())
	assert.Equal(t, version, row.item.Metadata.LastResourceVersion)
	assert.Equal(t, "uid-actor-sess", row.item.Metadata.ActorRef.Uid)
	assert.Nil(t, row.item.Status.ClosedAt)

	version = row.item.Metadata.ResourceVersion
	row, err = triage(&riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_INVESTIGATING,
	})
	require.Nil(t, err)
	assert.Equal(t, version, row.item.Metadata.ResourceVersion)

	_, err = triage(&riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_CLOSED,
		Reason: "done",
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = triage(&riskv1.TriageDetectionRequest{
		Status:  riskv1.Detection_Status_Triage_CLOSED,
		Verdict: riskv1.Detection_Status_Triage_FALSE_POSITIVE,
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = triage(&riskv1.TriageDetectionRequest{
		Verdict: riskv1.Detection_Status_Triage_FALSE_POSITIVE,
		Reason:  "noise",
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	row, err = triage(&riskv1.TriageDetectionRequest{
		Status:  riskv1.Detection_Status_Triage_CLOSED,
		Verdict: riskv1.Detection_Status_Triage_FALSE_POSITIVE,
		Reason:  "noise",
	})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Detection_Status_CLOSED, row.getState(now))
	assert.Equal(t, now, row.item.Status.ClosedAt.AsTime())
	assert.Equal(t, "uid-alice", row.item.Status.Triage.AssigneeRef.Uid)

	_, err = triage(&riskv1.TriageDetectionRequest{
		Verdict: riskv1.Detection_Status_Triage_BENIGN_POSITIVE,
		Status:  riskv1.Detection_Status_Triage_CLOSED,
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	row, err = triage(&riskv1.TriageDetectionRequest{
		Status:   riskv1.Detection_Status_Triage_OPEN,
		Unassign: true,
	})
	require.Nil(t, err)
	tr = row.item.Status.Triage
	assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, tr.Status)
	assert.Equal(t, riskv1.Detection_Status_Triage_VERDICT_UNSET, tr.Verdict)
	assert.Equal(t, "noise", tr.Reason)
	assert.Nil(t, tr.AssigneeRef)
	assert.Equal(t, now, row.item.Status.ClosedAt.AsTime())
	assert.Equal(t, riskv1.Detection_Status_ACTIVE, row.getState(now))

	row, err = triage(&riskv1.TriageDetectionRequest{
		Verdict: riskv1.Detection_Status_Triage_TRUE_POSITIVE,
	})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Detection_Status_Triage_TRUE_POSITIVE, row.item.Status.Triage.Verdict)

	row, err = triage(&riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_CLOSED,
		Reason: "confirmed",
	})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Detection_Status_Triage_TRUE_POSITIVE, row.item.Status.Triage.Verdict)

	row, err = triage(&riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_INVESTIGATING,
	})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Detection_Status_Triage_TRUE_POSITIVE, row.item.Status.Triage.Verdict)

	var count int
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM detection_feed`).Scan(&count))
	assert.Equal(t, 7, count)
}

func TestTriageDetectionMany(t *testing.T) {
	ts := newTestServer(t)
	ctx := ts.newActorCtx(t)
	now := testBase.Add(time.Minute)

	rule := newTestRule("failures", newFailureThresholdSpec(3))
	var refs []*metav1.ObjectReference
	for range 3 {
		det := ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-bob", userName: "bob", at: testBase})
		refs = append(refs, getDetectionRef(det))
	}

	_, err := ts.srv.triageDetection(ctx, &riskv1.TriageDetectionRequest{
		DetectionRefs: append(refs, &metav1.ObjectReference{Uid: "missing", ResourceVersion: "v"}),
		Status:        riskv1.Detection_Status_Triage_INVESTIGATING,
	}, now)
	assert.True(t, grpcerr.IsNotFound(err))

	for _, ref := range refs {
		assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, ts.getRow(t, ref.Uid).item.Status.Triage.Status)
	}

	resp, err := ts.srv.triageDetection(ctx, &riskv1.TriageDetectionRequest{
		DetectionRefs: refs,
		Status:        riskv1.Detection_Status_Triage_CLOSED,
		Verdict:       riskv1.Detection_Status_Triage_BENIGN_POSITIVE,
		Reason:        "expected",
	}, now)
	require.Nil(t, err)
	require.Len(t, resp.DetectionRefs, 3)
	for i, ref := range refs {
		row := ts.getRow(t, ref.Uid)
		assert.Equal(t, riskv1.Detection_Status_CLOSED, row.getState(now))
		assert.Equal(t, row.item.Metadata.ResourceVersion, resp.DetectionRefs[i].ResourceVersion)
		assert.Equal(t, ref.Uid, resp.DetectionRefs[i].Uid)
	}
}

func TestCreateDetection(t *testing.T) {
	ts := newTestServer(t)
	ts.coreC.users = []*corev1.User{
		{Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"}, Spec: &corev1.User_Spec{}},
	}
	ts.coreC.sessions = []*corev1.Session{
		{
			Metadata: &metav1.Metadata{Uid: "uid-sess", Name: "sess"},
			Status:   &corev1.Session_Status{UserRef: &metav1.ObjectReference{Uid: "uid-alice", Name: "alice"}},
		},
		{
			Metadata: &metav1.Metadata{Uid: "uid-orphan", Name: "orphan"},
			Status:   &corev1.Session_Status{},
		},
	}

	ctx := ts.newActorCtx(t)
	now := testBase

	req := &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"},
		Severity:  riskv1.Severity_HIGH,
		Reason:    "suspicious",
	}

	_, err := ts.srv.createDetection(ts.ctx, req, now)
	assert.Equal(t, codes.PermissionDenied, getCode(err))

	_, err = ts.srv.createDetection(ctx, &riskv1.CreateDetectionRequest{
		EntityRef: req.EntityRef,
		Severity:  riskv1.Severity_HIGH,
	}, now)
	assert.True(t, grpcerr.IsInvalidArg(err))

	det, err := ts.srv.createDetection(ctx, req, now)
	require.Nil(t, err)
	assert.True(t, strings.HasPrefix(det.Metadata.Name, "manual-"))
	assert.Equal(t, riskv1.Detection_Status_ACTIVE, det.Status.State)
	assert.Equal(t, uint32(65), det.Status.Score)
	assert.Equal(t, corev1.RiskState_HIGH, det.Status.Level)
	assert.Equal(t, "uid-alice", det.Status.UserRef.Uid)
	assert.Equal(t, "uid-alice", det.Status.EntityRef.Uid)
	assert.Nil(t, det.Status.SessionRef)
	assert.Nil(t, det.Status.DetectionRuleRef)
	assert.Equal(t, "uid-actor", det.Status.GetManual().UserRef.Uid)
	assert.Equal(t, "suspicious", det.Status.GetManual().Reason)
	assert.Equal(t, riskv1.Detection_Status_Triage_INVESTIGATING, det.Status.Triage.Status)
	assert.Equal(t, riskv1.Detection_Status_Triage_TRUE_POSITIVE, det.Status.Triage.Verdict)
	assert.Equal(t, "uid-actor", det.Status.Triage.AssigneeRef.Uid)
	assert.Equal(t, now, det.Status.ActiveAt.AsTime())
	assert.Nil(t, det.Status.ExpiresAt)

	saved, err := ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Uid: det.Metadata.Uid}, now)
	require.Nil(t, err)
	assert.True(t, pbutils.IsEqual(det, saved))

	row := ts.getRow(t, det.Metadata.Uid)
	assert.True(t, row.isManual())
	assert.True(t, row.respondedMatchAt.IsZero())

	state, err := ts.srv.getResponseState(ts.ctx, ts.srv.db)
	require.Nil(t, err)
	assert.Equal(t, uint32(0), state.PendingCount)

	risk, err := ts.srv.getEntityRisk(ts.ctx, &riskv1.GetEntityRiskRequest{EntityRef: req.EntityRef}, now)
	require.Nil(t, err)
	assert.Equal(t, uint32(65), risk.Score)

	det, err = ts.srv.createDetection(ctx, &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindSession, Uid: "uid-sess"},
		Severity:  riskv1.Severity_CRITICAL,
		BaseScore: 80,
		Duration:  minutes(30),
		Reason:    "suspicious",
	}, now)
	require.Nil(t, err)
	assert.Equal(t, uint32(80), det.Status.Score)
	assert.Equal(t, "uid-sess", det.Status.EntityRef.Uid)
	assert.Equal(t, ucorev1.KindSession, det.Status.EntityRef.Kind)
	assert.Equal(t, "uid-alice", det.Status.UserRef.Uid)
	assert.Equal(t, now.Add(30*time.Minute), det.Status.ExpiresAt.AsTime())

	_, err = ts.srv.createDetection(ctx, &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "carol"},
		Severity:  riskv1.Severity_HIGH,
		Reason:    "suspicious",
	}, now)
	assert.True(t, grpcerr.IsNotFound(err))

	_, err = ts.srv.createDetection(ctx, &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindSession, Name: "orphan"},
		Severity:  riskv1.Severity_HIGH,
		Reason:    "suspicious",
	}, now)
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = ts.srv.createDetection(ctx, &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: "uid-alice", Name: "bob"},
		Severity:  riskv1.Severity_HIGH,
		Reason:    "suspicious",
	}, now)
	assert.True(t, grpcerr.IsInvalidArg(err))

	items, err := ts.srv.doListDetection(ts.ctx, &vriskv1.ListDetectionOptions{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"},
	}, now)
	require.Nil(t, err)
	assert.Len(t, items.Items, 1)
}
