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

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
)

func (ts *testServer) listActivity(t *testing.T, uid string) []*riskv1.DetectionActivity {
	t.Helper()

	ret, err := ts.srv.listDetectionActivity(ts.ctx, &riskv1.ListDetectionActivityOptions{
		DetectionRef: &metav1.ObjectReference{Uid: uid},
		Common: &metav1.CommonListOptions{
			OrderBy: &metav1.CommonListOptions_OrderBy{Mode: metav1.CommonListOptions_OrderBy_ASC},
		},
	})
	require.Nil(t, err, "%+v", err)

	return ret.Items
}

func (ts *testServer) comment(t *testing.T, uid, text string, now time.Time) *riskv1.DetectionActivity {
	t.Helper()

	ret, err := ts.srv.createDetectionComment(ts.newActorCtx(t), &riskv1.CreateDetectionCommentRequest{
		DetectionRef: &metav1.ObjectReference{Uid: uid},
		Text:         text,
	}, now)
	require.Nil(t, err, "%+v", err)

	return ret
}

func (ts *testServer) checkLastActivity(t *testing.T, uid string) {
	t.Helper()

	items := ts.listActivity(t, uid)
	require.NotEmpty(t, items)

	var last *riskv1.DetectionActivity_Triage_Value
	for _, item := range items {
		triage := item.GetTriage()
		if triage == nil {
			continue
		}
		if last != nil {
			assert.True(t, pbutils.IsEqual(last, triage.OldValue))
		}
		last = triage.NewValue
	}

	assert.True(t, pbutils.IsEqual(getActivityValue(ts.getRow(t, uid).item.Status.Triage), last))
}

func TestDetectionActivity(t *testing.T) {
	ts := newTestServer(t)
	ts.coreC.users = []*corev1.User{
		{Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"}, Spec: &corev1.User_Spec{}},
	}

	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	uid := ts.insertDetection(t, &testDetection{
		rule: rule, userUID: "uid-bob", userName: "bob", at: testBase}).item.Metadata.Uid
	assert.Empty(t, ts.listActivity(t, uid))

	at := func(minute int) time.Time {
		return testBase.Add(time.Duration(minute) * time.Minute)
	}

	det := ts.triage(t, uid, at(1), &riskv1.TriageDetectionRequest{
		AssigneeRef: &metav1.ObjectReference{Name: "alice"},
		Reason:      "on call",
	})
	assert.Equal(t, "uid-alice", det.Status.Triage.AssigneeRef.Uid)
	assert.Empty(t, det.Status.Triage.Reason)
	assert.Nil(t, det.Status.Triage.UserRef)
	assert.Nil(t, det.Status.Triage.UpdatedAt)
	ts.checkLastActivity(t, uid)

	det = ts.triage(t, uid, at(2), &riskv1.TriageDetectionRequest{
		Status:  riskv1.Detection_Status_Triage_CLOSED,
		Verdict: riskv1.Detection_Status_Triage_FALSE_POSITIVE,
		Reason:  "our scanner",
	})
	assert.Equal(t, "our scanner", det.Status.Triage.Reason)
	assert.Equal(t, at(2), det.Status.Triage.UpdatedAt.AsTime())
	ts.checkLastActivity(t, uid)

	comment := ts.comment(t, uid, "  the ticket is\nOPS-1 ", at(3))
	assert.Equal(t, "  the ticket is\nOPS-1 ", comment.GetComment().Text)
	assert.Equal(t, "uid-actor", comment.UserRef.Uid)

	det = ts.triage(t, uid, at(4), &riskv1.TriageDetectionRequest{Unassign: true})
	assert.Equal(t, "our scanner", det.Status.Triage.Reason)
	assert.Equal(t, at(2), det.Status.Triage.UpdatedAt.AsTime())

	det = ts.triage(t, uid, at(5), &riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_OPEN,
	})
	assert.Empty(t, det.Status.Triage.Reason)
	assert.Equal(t, at(5), det.Status.Triage.UpdatedAt.AsTime())
	ts.checkLastActivity(t, uid)

	ts.triage(t, uid, at(6), &riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_OPEN,
	})

	items := ts.listActivity(t, uid)
	require.Len(t, items, 5)
	for i, item := range items {
		assert.Equal(t, at(i+1), item.CreatedAt.AsTime())
		assert.Equal(t, "uid-actor", item.UserRef.Uid)
		assert.Equal(t, "actor", item.UserRef.Name)
		assert.Equal(t, ucorev1.KindUser, item.UserRef.Kind)
	}

	assert.Equal(t, "on call", items[0].GetTriage().Reason)
	assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, items[0].GetTriage().OldValue.Status)
	assert.Nil(t, items[0].GetTriage().OldValue.AssigneeRef)
	assert.Equal(t, "alice", items[0].GetTriage().NewValue.AssigneeRef.Name)
	assert.Equal(t, "our scanner", items[1].GetTriage().Reason)
	assert.Equal(t, riskv1.Detection_Status_Triage_FALSE_POSITIVE, items[1].GetTriage().NewValue.Verdict)
	assert.True(t, pbutils.IsEqual(comment, items[2]))
	assert.Empty(t, items[3].GetTriage().Reason)
	assert.Empty(t, items[4].GetTriage().Reason)
	assert.Equal(t, riskv1.Detection_Status_Triage_VERDICT_UNSET, items[4].GetTriage().NewValue.Verdict)
}

func TestDetectionActivityReason(t *testing.T) {
	ts := newTestServer(t)
	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	uid := ts.insertDetection(t, &testDetection{
		rule: rule, userUID: "uid-bob", userName: "bob", at: testBase}).item.Metadata.Uid

	for i, reason := range []string{"first", "second"} {
		now := testBase.Add(time.Duration(i+1) * time.Minute)
		det := ts.triage(t, uid, now, &riskv1.TriageDetectionRequest{
			Status: riskv1.Detection_Status_Triage_INVESTIGATING,
			Reason: reason,
		})
		assert.Equal(t, reason, det.Status.Triage.Reason)
		assert.Equal(t, now, det.Status.Triage.UpdatedAt.AsTime())
	}

	version := ts.getRow(t, uid).item.Metadata.ResourceVersion
	det := ts.triage(t, uid, testBase.Add(time.Hour), &riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_INVESTIGATING,
		Reason: "second",
	})
	assert.Equal(t, version, det.Metadata.ResourceVersion)
	assert.Len(t, ts.listActivity(t, uid), 2)

	det = ts.triage(t, uid, testBase.Add(time.Hour), &riskv1.TriageDetectionRequest{
		Unassign: true,
		Reason:   "third",
	})
	assert.Equal(t, "second", det.Status.Triage.Reason)
	assert.NotEqual(t, version, det.Metadata.ResourceVersion)

	items := ts.listActivity(t, uid)
	require.Len(t, items, 3)
	assert.Equal(t, "third", items[2].GetTriage().Reason)
	ts.checkLastActivity(t, uid)
}

func TestTriageDetectionConflict(t *testing.T) {
	ts := newTestServer(t)
	ctx := ts.newActorCtx(t)
	rule := newTestRule("failures", newFailureThresholdSpec(1))
	now := testBase.Add(time.Minute)

	ts.activate(t, rule, testBase.Add(-time.Minute))
	ts.insert(t, newTestAuth(testBase, "bob", riskv1.Event_FAILURE, ""))
	ts.setWatermarks(t, now)
	ts.run(t, rule, now)
	rows := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, rows, 1)
	uid := rows[0].item.Metadata.Uid
	seen := getDetectionRef(rows[0])

	ts.insert(t, newTestAuth(now, "bob", riskv1.Event_FAILURE, ""))
	ts.setWatermarks(t, now.Add(time.Minute))
	ts.run(t, rule, now.Add(time.Minute))
	row := ts.getRow(t, uid)
	require.Equal(t, uint32(2), row.item.Status.MatchCount)
	require.NotEqual(t, seen.ResourceVersion, row.item.Metadata.ResourceVersion)

	ts.comment(t, uid, "looking", now)
	assert.Equal(t, row.item.Metadata.ResourceVersion, ts.getRow(t, uid).item.Metadata.ResourceVersion)

	resp, err := ts.srv.triageDetection(ctx, &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{seen},
		Status:        riskv1.Detection_Status_Triage_INVESTIGATING,
	}, now)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, uint32(2), ts.getRow(t, uid).item.Status.MatchCount)

	closeReq := func(ref *metav1.ObjectReference) error {
		_, err := ts.srv.triageDetection(ctx, &riskv1.TriageDetectionRequest{
			DetectionRefs: []*metav1.ObjectReference{ref},
			Status:        riskv1.Detection_Status_Triage_CLOSED,
			Verdict:       riskv1.Detection_Status_Triage_BENIGN_POSITIVE,
			Reason:        "expected",
		}, now)
		return err
	}

	for _, ref := range []*metav1.ObjectReference{seen, getDetectionRef(row)} {
		err = closeReq(ref)
		assert.Equal(t, codes.FailedPrecondition, getCode(err))
		assert.Contains(t, err.Error(), "The User actor has already changed the triage")
	}
	assert.Equal(t, riskv1.Detection_Status_Triage_INVESTIGATING, ts.getRow(t, uid).item.Status.Triage.Status)

	for _, version := range []string{"stale", uuid.New().String()} {
		assert.Equal(t, codes.FailedPrecondition,
			getCode(closeReq(&metav1.ObjectReference{Uid: uid, ResourceVersion: version})))
	}

	require.Nil(t, closeReq(resp.DetectionRefs[0]))
	assert.Len(t, ts.listActivity(t, uid), 3)
}

func TestTriageDetectionConflictMany(t *testing.T) {
	ts := newTestServer(t)
	ctx := ts.newActorCtx(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))

	var refs []*metav1.ObjectReference
	for range riskutils.MaxTriageDetections {
		refs = append(refs, getDetectionRef(ts.insertDetection(t, &testDetection{
			rule: rule, userUID: "uid-bob", userName: "bob", at: testBase})))
	}
	last := refs[len(refs)-1].Uid
	ts.confirm(t, last, testBase)

	req := &riskv1.TriageDetectionRequest{
		DetectionRefs: refs,
		Status:        riskv1.Detection_Status_Triage_INVESTIGATING,
		Reason:        "same campaign",
	}
	_, err := ts.srv.triageDetection(ctx, req, testBase)
	assert.Equal(t, codes.FailedPrecondition, getCode(err))
	assert.Empty(t, ts.listActivity(t, refs[0].Uid))
	assert.Len(t, ts.listActivity(t, last), 1)

	refs[len(refs)-1] = getDetectionRef(ts.getRow(t, last))
	_, err = ts.srv.triageDetection(ctx, req, testBase)
	require.Nil(t, err)
	for _, ref := range refs {
		items := ts.listActivity(t, ref.Uid)
		assert.Equal(t, "same campaign", items[len(items)-1].GetTriage().Reason)
	}
	ts.checkLastActivity(t, last)
}

func TestDetectionActivityManual(t *testing.T) {
	ts := newTestServer(t)
	ts.coreC.users = []*corev1.User{
		{Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"}, Spec: &corev1.User_Spec{}},
	}

	det, err := ts.srv.createDetection(ts.newActorCtx(t), &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"},
		Severity:  riskv1.Severity_HIGH,
		Reason:    "phishing victim",
	}, testBase)
	require.Nil(t, err)

	items := ts.listActivity(t, det.Metadata.Uid)
	require.Len(t, items, 1)
	assert.Nil(t, items[0].GetTriage().OldValue)
	assert.Equal(t, "phishing victim", items[0].GetTriage().Reason)
	assert.Equal(t, "uid-actor", items[0].GetTriage().NewValue.AssigneeRef.Uid)
	ts.checkLastActivity(t, det.Metadata.Uid)

	ts.triage(t, det.Metadata.Uid, testBase, &riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_CLOSED,
		Reason: "password reset",
	})
	assert.Len(t, ts.listActivity(t, det.Metadata.Uid), 2)
	ts.checkLastActivity(t, det.Metadata.Uid)
}

func TestCreateDetectionComment(t *testing.T) {
	ts := newTestServer(t)
	ctx := ts.newActorCtx(t)
	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	det := ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-bob", userName: "bob", at: testBase})
	uid := det.item.Metadata.Uid
	feed := ts.countFeed(t)

	ref := &metav1.ObjectReference{Uid: uid}
	for _, req := range []*riskv1.CreateDetectionCommentRequest{
		{},
		{Text: "text"},
		{DetectionRef: ref},
		{DetectionRef: ref, Text: " \n\t"},
		{DetectionRef: ref, Text: strings.Repeat("a", riskutils.MaxComment+1)},
	} {
		_, err := ts.srv.createDetectionComment(ctx, req, testBase)
		assert.True(t, grpcerr.IsInvalidArg(err))
	}

	_, err := ts.srv.createDetectionComment(ctx, &riskv1.CreateDetectionCommentRequest{
		DetectionRef: &metav1.ObjectReference{Uid: "missing"},
		Text:         "text",
	}, testBase)
	assert.True(t, grpcerr.IsNotFound(err))

	_, err = ts.srv.createDetectionComment(ts.ctx, &riskv1.CreateDetectionCommentRequest{
		DetectionRef: ref,
		Text:         "text",
	}, testBase)
	assert.Equal(t, codes.PermissionDenied, getCode(err))
	assert.Empty(t, ts.listActivity(t, uid))

	ts.triage(t, uid, testBase, &riskv1.TriageDetectionRequest{
		Status:  riskv1.Detection_Status_Triage_CLOSED,
		Verdict: riskv1.Detection_Status_Triage_BENIGN_POSITIVE,
		Reason:  "expected",
	})
	before := ts.getRow(t, uid).item
	now := testBase.Add(60 * 24 * time.Hour)
	text := strings.Repeat("é", riskutils.MaxComment)

	item, err := ts.srv.createDetectionComment(ctx, &riskv1.CreateDetectionCommentRequest{
		DetectionRef: &metav1.ObjectReference{Name: det.item.Metadata.Name},
		Text:         text,
	}, now)
	require.Nil(t, err)
	assert.Equal(t, text, item.GetComment().Text)
	assert.Equal(t, now, item.CreatedAt.AsTime())
	assert.True(t, pbutils.IsEqual(before, ts.getRow(t, uid).item))
	assert.Equal(t, feed+1, ts.countFeed(t))
	assert.Len(t, ts.listActivity(t, uid), 2)
}

func TestListDetectionActivityPages(t *testing.T) {
	ts := newTestServer(t)
	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	uid := ts.insertDetection(t, &testDetection{
		rule: rule, userUID: "uid-bob", userName: "bob", at: testBase}).item.Metadata.Uid
	other := ts.insertDetection(t, &testDetection{
		rule: rule, userUID: "uid-carol", userName: "carol", at: testBase}).item.Metadata.Uid
	ts.comment(t, other, "other", testBase)

	texts := []string{"a", "b", "c", "d", "e"}
	for _, text := range texts {
		ts.comment(t, uid, text, testBase)
	}

	for _, tc := range []struct {
		page    uint32
		mode    metav1.CommonListOptions_OrderBy_Mode
		want    []string
		hasMore bool
	}{
		{page: 0, want: []string{"e", "d"}, hasMore: true},
		{page: 1, want: []string{"c", "b"}, hasMore: true},
		{page: 2, want: []string{"a"}},
		{page: 3},
		{page: 0, mode: metav1.CommonListOptions_OrderBy_ASC, want: []string{"a", "b"}, hasMore: true},
	} {
		ret, err := ts.srv.listDetectionActivity(ts.ctx, &riskv1.ListDetectionActivityOptions{
			DetectionRef: &metav1.ObjectReference{Uid: uid},
			Common: &metav1.CommonListOptions{
				Page:         tc.page,
				ItemsPerPage: 2,
				OrderBy:      &metav1.CommonListOptions_OrderBy{Mode: tc.mode},
			},
		})
		require.Nil(t, err)
		assert.Equal(t, "DetectionActivityList", ret.Kind)
		assert.Equal(t, uint32(5), ret.ListResponseMeta.TotalCount)
		assert.Equal(t, tc.hasMore, ret.ListResponseMeta.HasMore)

		var got []string
		for _, item := range ret.Items {
			got = append(got, item.GetComment().Text)
		}
		assert.Equal(t, tc.want, got)
	}

	_, err := ts.srv.listDetectionActivity(ts.ctx, &riskv1.ListDetectionActivityOptions{})
	assert.True(t, grpcerr.IsInvalidArg(err))
	_, err = ts.srv.listDetectionActivity(ts.ctx, &riskv1.ListDetectionActivityOptions{
		DetectionRef: &metav1.ObjectReference{Uid: "missing"},
	})
	assert.True(t, grpcerr.IsNotFound(err))
}

func TestDetectionActivityCleanup(t *testing.T) {
	ts := newTestServer(t)
	day := 24 * time.Hour
	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)

	uids := make([]string, 3)
	for i := range uids {
		uids[i] = ts.insertDetection(t, &testDetection{
			rule: rule, userUID: "uid-bob", userName: "bob", at: testBase}).item.Metadata.Uid
		ts.triage(t, uids[i], testBase, &riskv1.TriageDetectionRequest{
			Status:  riskv1.Detection_Status_Triage_CLOSED,
			Verdict: riskv1.Detection_Status_Triage_BENIGN_POSITIVE,
			Reason:  "expected",
		})
	}
	ts.comment(t, uids[1], "seen again", testBase.Add(80*day))
	ts.triage(t, uids[2], testBase.Add(80*day), &riskv1.TriageDetectionRequest{
		Unassign: true,
		Reason:   "handed over",
	})

	countActivities := func() int {
		var ret int
		require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM detection_activity`).Scan(&ret))
		return ret
	}
	assert.Equal(t, 5, countActivities())

	require.Nil(t, ts.srv.cleanup(ts.ctx, testBase.Add(120*day)))
	rows := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, rows, 2)
	for _, row := range rows {
		assert.NotEqual(t, uids[0], row.item.Metadata.Uid)
	}
	assert.Equal(t, 4, countActivities())
	assert.Len(t, ts.listActivity(t, uids[1]), 2)

	require.Nil(t, ts.srv.cleanup(ts.ctx, testBase.Add(171*day)))
	assert.Empty(t, ts.getDetections(t, rule.Metadata.Uid))
	assert.Equal(t, 0, countActivities())
}
