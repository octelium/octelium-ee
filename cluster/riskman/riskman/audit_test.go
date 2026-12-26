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
	"testing"

	"github.com/octelium/octelium-ee/cluster/common/auditutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

const testServicePath = "/octelium.api.main.risk.v1.MainService/"

type fakeLogC struct {
	plogotlp.GRPCClient
	err      error
	rejected int64
	calls    int
	items    []*enterprisev1.AuditLog
}

func (c *fakeLogC) Export(ctx context.Context, req plogotlp.ExportRequest,
	opts ...grpc.CallOption) (plogotlp.ExportResponse, error) {
	resp := plogotlp.NewExportResponse()
	c.calls++
	if c.err != nil {
		return resp, c.err
	}

	resp.PartialSuccess().SetRejectedLogRecords(c.rejected)
	records := req.Logs().ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
	for i := range records.Len() {
		item := &enterprisev1.AuditLog{}
		if err := pbutils.UnmarshalFromMap(records.At(i).Body().Map().AsRaw(), item); err != nil {
			return resp, err
		}
		c.items = append(c.items, item)
	}

	return resp, nil
}

func (ts *testServer) countPendingAuditLogs(t *testing.T) int {
	t.Helper()

	var ret int
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM pending_audit_log`).Scan(&ret))
	return ret
}

func withOperation(ctx context.Context, method string) context.Context {
	md, _ := metadata.FromIncomingContext(ctx)
	md = md.Copy()
	md.Set("x-octelium-req-path", testServicePath+method)
	return metadata.NewIncomingContext(ctx, md)
}

func TestDetectionAuditLogs(t *testing.T) {
	ts := newTestServer(t)
	logC := &fakeLogC{}
	ts.srv.logC = logC
	ts.coreC.users = []*corev1.User{
		{Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"}, Spec: &corev1.User_Spec{}},
	}
	ctx := ts.newActorCtx(t)
	ts.coreC.sessions[0].Status.DeviceRef = &metav1.ObjectReference{Uid: "uid-device", Name: "device"}

	require.Nil(t, ts.srv.exportAuditLogs(ts.ctx))
	assert.Equal(t, 0, logC.calls)

	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	rule.Spec.Mode = riskv1.DetectionRule_Spec_SIGNAL
	det := ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-bob", userName: "bob", at: testBase})

	triageReq := &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{getDetectionRef(det)},
		Status:        riskv1.Detection_Status_Triage_CLOSED,
		Verdict:       riskv1.Detection_Status_Triage_FALSE_POSITIVE,
		AssigneeRef:   &metav1.ObjectReference{Name: "alice"},
		Reason:        "private reason",
	}
	resp, err := ts.srv.triageDetection(withOperation(ctx, "TriageDetection"), triageReq, testBase)
	require.Nil(t, err)

	triageReq.DetectionRefs = resp.DetectionRefs
	_, err = ts.srv.triageDetection(withOperation(ctx, "TriageDetection"), triageReq, testBase)
	require.Nil(t, err)

	_, err = ts.srv.createDetectionComment(withOperation(ctx, "CreateDetectionComment"),
		&riskv1.CreateDetectionCommentRequest{
			DetectionRef: getDetectionRef(det),
			Text:         "private comment",
		}, testBase)
	require.Nil(t, err)

	manual, err := ts.srv.createDetection(withOperation(ctx, "CreateDetection"), &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"},
		Severity:  riskv1.Severity_HIGH,
		Reason:    "private manual",
	}, testBase)
	require.Nil(t, err)

	require.Equal(t, 3, ts.countPendingAuditLogs(t))
	require.Nil(t, ts.srv.exportAuditLogs(ts.ctx))
	assert.Equal(t, 0, ts.countPendingAuditLogs(t))
	require.Len(t, logC.items, 3)

	ids := make(map[string]bool)
	for i, want := range []struct {
		uid          string
		method       string
		changedPaths []string
	}{
		{uid: det.item.Metadata.Uid, method: "TriageDetection", changedPaths: []string{
			"status.triage.status", "status.triage.verdict", "status.triage.assigneeRef", "status.triage.reason"}},
		{uid: det.item.Metadata.Uid, method: "CreateDetectionComment"},
		{uid: manual.Metadata.Uid, method: "CreateDetection"},
	} {
		item := logC.items[i]
		ids[item.Metadata.Id] = true
		assert.Equal(t, uenterprisev1.KindAuditLog, item.Kind)
		assert.Equal(t, testBase, item.Metadata.CreatedAt.AsTime())
		assert.Equal(t, "uid-actor-sess", item.Metadata.ActorRef.Uid)
		assert.Equal(t, want.uid, item.Metadata.TargetRef.Uid)
		assert.Equal(t, uriskv1.KindDetection, item.Entry.ResourceRef.Kind)
		assert.Equal(t, uriskv1.APIVersion, item.Entry.ResourceRef.ApiVersion)
		assert.Equal(t, want.uid, item.Entry.ResourceRef.Uid)
		assert.Equal(t, "uid-actor-sess", item.Entry.SessionRef.Uid)
		assert.Equal(t, "uid-actor", item.Entry.UserRef.Uid)
		assert.Equal(t, "uid-device", item.Entry.DeviceRef.Uid)
		assert.Equal(t, "octelium.api.main.risk.v1.MainService/"+want.method, item.Entry.Operation)
		assert.Equal(t, "octelium.api.main.risk.v1", item.Entry.Package)
		assert.Equal(t, "MainService", item.Entry.Service)
		assert.Equal(t, want.method, item.Entry.Method)
		assert.Equal(t, want.changedPaths, item.Entry.ChangedPaths)

		itemJSON, err := pbutils.MarshalJSON(item, false)
		require.Nil(t, err)
		assert.NotContains(t, string(itemJSON), "private")
	}
	assert.Len(t, ids, 3)
}

func TestExportAuditLogs(t *testing.T) {
	ts := newTestServer(t)
	logC := &fakeLogC{err: errors.Errorf("LogStore is down")}
	ts.srv.logC = logC

	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	uid := ts.insertDetection(t, &testDetection{
		rule: rule, userUID: "uid-bob", userName: "bob", at: testBase}).item.Metadata.Uid

	_, err := ts.srv.createDetectionComment(ts.ctx, &riskv1.CreateDetectionCommentRequest{
		DetectionRef: &metav1.ObjectReference{Uid: uid},
		Text:         "anonymous",
	}, testBase)
	require.NotNil(t, err)
	assert.Equal(t, 0, ts.countPendingAuditLogs(t))

	ts.confirm(t, uid, testBase)
	ts.comment(t, uid, "text", testBase)
	assert.NotNil(t, ts.srv.exportAuditLogs(ts.ctx))
	assert.Equal(t, 2, ts.countPendingAuditLogs(t))
	assert.Empty(t, logC.items)

	require.Nil(t, ts.srv.initDB(ts.ctx))
	assert.Equal(t, 2, ts.countPendingAuditLogs(t))
	assert.Len(t, ts.listActivity(t, uid), 2)

	logC.err = nil
	require.Nil(t, ts.srv.exportAuditLogs(ts.ctx))
	assert.Equal(t, 0, ts.countPendingAuditLogs(t))
	require.Len(t, logC.items, 2)
	assert.Equal(t, []string{"status.triage.verdict"}, logC.items[0].Entry.ChangedPaths)

	ts.comment(t, uid, "text", testBase)
	logC.rejected = 1
	require.Nil(t, ts.srv.exportAuditLogs(ts.ctx))
	assert.Equal(t, 0, ts.countPendingAuditLogs(t))
}

func TestExportAuditLogsMany(t *testing.T) {
	ts := newTestServer(t)
	logC := &fakeLogC{}
	ts.srv.logC = logC

	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	det := ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-bob", userName: "bob", at: testBase})
	actor, err := ts.srv.getActor(ts.newActorCtx(t), "Test")
	require.Nil(t, err)

	want := auditutils.MaxExportAuditLogs + 1
	items := make([]*enterprisev1.AuditLog, 0, want)
	for range want {
		items = append(items, actor.newAuditLog(det, nil, testBase))
	}

	tx, err := ts.srv.db.BeginTx(ts.ctx, nil)
	require.Nil(t, err)
	require.Nil(t, auditutils.InsertAuditLogs(ts.ctx, tx, items...))
	require.Nil(t, tx.Commit())

	require.Nil(t, ts.srv.exportAuditLogs(ts.ctx))
	assert.Equal(t, 0, ts.countPendingAuditLogs(t))
	assert.Equal(t, 2, logC.calls)
	require.Len(t, logC.items, want)
	for i := range items {
		assert.Equal(t, items[i].Metadata.Id, logC.items[i].Metadata.Id)
	}
}
