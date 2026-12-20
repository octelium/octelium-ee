// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func newTestDetections(t *testing.T) (*testServer, *riskv1.DetectionRule, *riskv1.DetectionRule) {
	ts := newTestServer(t)

	failures := newTestRule("failures", newFailureThresholdSpec(3))
	bruteForce := newTestRule("brute-force", newBruteForceSpec())
	bruteForce.Spec.Severity = riskv1.Severity_CRITICAL
	ts.riskC.items = []*riskv1.DetectionRule{failures, bruteForce}

	for _, rule := range ts.riskC.items {
		ts.activate(t, rule, testBase)
	}

	for _, user := range []string{"alice", "bob"} {
		for i := range 3 {
			ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), user, riskv1.Event_FAILURE, "203.0.113.7"))
		}
	}
	ts.insert(t, newTestAuth(testBase.Add(4*time.Minute), "alice", riskv1.Event_SUCCESS, "203.0.113.7"))

	ts.setWatermarks(t, testBase.Add(6*time.Minute))

	for _, rule := range ts.riskC.items {
		ts.run(t, rule, testBase.Add(6*time.Minute))
	}

	return ts, failures, bruteForce
}

func TestListDetection(t *testing.T) {
	ts, failures, bruteForce := newTestDetections(t)

	list, err := ts.srv.listDetection(ts.ctx, &riskv1.ListDetectionOptions{}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Len(t, list.Items, 3)
	assert.Equal(t, uint32(3), list.ListResponseMeta.TotalCount)
	assert.False(t, list.ListResponseMeta.HasMore)

	list, err = ts.srv.listDetection(ts.ctx, &riskv1.ListDetectionOptions{
		DetectionRuleRef: &metav1.ObjectReference{Name: failures.Metadata.Name},
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Len(t, list.Items, 2)
	for _, det := range list.Items {
		assert.Equal(t, failures.Metadata.Uid, det.Status.DetectionRuleRef.Uid)
		assert.Equal(t, riskv1.Severity_HIGH, det.Status.Severity)
		assert.Equal(t, []string{"T1110.001"}, det.Status.MitreTechniqueIDs)
		assert.Equal(t, uint32(3), det.Status.GetThreshold().Count)
		assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, det.Status.Triage.Status)
		assert.Equal(t, riskv1.Detection_Status_ACTIVE, det.Status.State)
	}

	list, err = ts.srv.listDetection(ts.ctx, &riskv1.ListDetectionOptions{
		UserRef:    &metav1.ObjectReference{Uid: "uid-alice"},
		Severities: []riskv1.Severity{riskv1.Severity_CRITICAL},
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	require.Len(t, list.Items, 1)
	assert.Equal(t, bruteForce.Metadata.Uid, list.Items[0].Status.DetectionRuleRef.Uid)
	assert.Equal(t, "alice", list.Items[0].Status.UserRef.Name)

	for _, itm := range []struct {
		req   *riskv1.ListDetectionOptions
		count int
	}{
		{req: &riskv1.ListDetectionOptions{Common: &metav1.CommonListOptions{ItemsPerPage: 2}}, count: 2},
		{req: &riskv1.ListDetectionOptions{Common: &metav1.CommonListOptions{ItemsPerPage: 2, Page: 1}}, count: 1},
		{req: &riskv1.ListDetectionOptions{From: pbutils.Timestamp(testBase.Add(time.Hour))}, count: 0},
		{req: &riskv1.ListDetectionOptions{From: pbutils.Timestamp(testBase.Add(3 * time.Minute))}, count: 1},
		{req: &riskv1.ListDetectionOptions{To: pbutils.Timestamp(testBase.Add(6 * time.Minute))}, count: 3},
		{req: &riskv1.ListDetectionOptions{To: pbutils.Timestamp(testBase.Add(3 * time.Minute))}, count: 2},
		{req: &riskv1.ListDetectionOptions{SourceIP: "203.0.113.7"}, count: 0},
		{req: &riskv1.ListDetectionOptions{SourceIP: "203.0.113.8"}, count: 0},
		{req: &riskv1.ListDetectionOptions{
			TriageStatuses: []riskv1.Detection_Status_Triage_Status{riskv1.Detection_Status_Triage_OPEN},
		}, count: 3},
		{req: &riskv1.ListDetectionOptions{
			TriageStatuses: []riskv1.Detection_Status_Triage_Status{riskv1.Detection_Status_Triage_CLOSED},
		}, count: 0},
		{req: &riskv1.ListDetectionOptions{
			Verdicts: []riskv1.Detection_Status_Triage_Verdict{riskv1.Detection_Status_Triage_VERDICT_UNSET},
		}, count: 3},
		{req: &riskv1.ListDetectionOptions{
			Verdicts: []riskv1.Detection_Status_Triage_Verdict{riskv1.Detection_Status_Triage_TRUE_POSITIVE},
		}, count: 0},
		{req: &riskv1.ListDetectionOptions{
			States: []riskv1.Detection_Status_State{riskv1.Detection_Status_EXPIRED},
		}, count: 0},
		{req: &riskv1.ListDetectionOptions{
			States: []riskv1.Detection_Status_State{riskv1.Detection_Status_ACTIVE, riskv1.Detection_Status_CLOSED},
		}, count: 3},
		{req: &riskv1.ListDetectionOptions{AssigneeRef: testRef("alice")}, count: 0},
		{req: &riskv1.ListDetectionOptions{
			EntityRef: &metav1.ObjectReference{Kind: "User", Name: "alice"},
		}, count: 0},
		{req: &riskv1.ListDetectionOptions{SessionRef: testRef("sess")}, count: 0},
		{req: &riskv1.ListDetectionOptions{ServiceRef: testRef("svc")}, count: 0},
	} {
		list, err = ts.srv.listDetection(ts.ctx, itm.req, testBase.Add(time.Hour))
		require.Nil(t, err)
		assert.Len(t, list.Items, itm.count, "%+v", itm.req)
	}

	for _, req := range []*riskv1.ListDetectionOptions{
		{UserRef: &metav1.ObjectReference{}},
		{From: pbutils.Timestamp(testBase.Add(time.Hour)), To: pbutils.Timestamp(testBase)},
		{From: &timestamppb.Timestamp{Nanos: -1}},
	} {
		_, err = ts.srv.listDetection(ts.ctx, req, testBase.Add(time.Hour))
		assert.True(t, grpcerr.IsInvalidArg(err))
	}
}

func TestGetDetection(t *testing.T) {
	ts, _, bruteForce := newTestDetections(t)

	detections := ts.getDetections(t, bruteForce.Metadata.Uid)
	require.Len(t, detections, 1)
	md := detections[0].item.Metadata

	det, err := ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Name: md.Name}, testBase.Add(5*time.Minute))
	require.Nil(t, err)
	assert.Equal(t, md.Uid, det.Metadata.Uid)
	assert.Equal(t, riskv1.Detection_Status_ACTIVE, det.Status.State)
	assert.Equal(t, uint32(90), det.Status.Score)
	assert.Equal(t, corev1.RiskState_CRITICAL, det.Status.Level)

	events := ts.listEvents(t, md.Uid)
	require.Len(t, events, 4)
	assert.Equal(t, riskv1.Event_SUCCESS, events[3].Outcome)
	for _, ev := range events {
		assert.Equal(t, riskv1.Event_AUTHENTICATION, ev.Kind)
		assert.Equal(t, "alice", ev.UserRef.Name)
		assert.Equal(t, "203.0.113.7", ev.SourceIP)
		assert.NotNil(t, ev.CreatedAt)
	}

	_, err = ts.srv.db.Exec(`DELETE FROM event`)
	require.Nil(t, err)

	det, err = ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Uid: md.Uid}, testBase.Add(5*time.Minute))
	require.Nil(t, err)
	assert.Equal(t, md.Name, det.Metadata.Name)
	assert.Len(t, ts.listEvents(t, md.Uid), 4)

	_, err = ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Name: "does-not-exist"}, testBase)
	assert.True(t, grpcerr.IsNotFound(err))

	_, err = ts.srv.getDetection(ts.ctx, &metav1.GetOptions{}, testBase)
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = ts.srv.listDetectionEvent(ts.ctx, &riskv1.ListDetectionEventOptions{
		DetectionRef: &metav1.ObjectReference{Name: "does-not-exist"},
	})
	assert.True(t, grpcerr.IsNotFound(err))

	_, err = ts.srv.listDetectionEvent(ts.ctx, &riskv1.ListDetectionEventOptions{})
	assert.True(t, grpcerr.IsInvalidArg(err))
}

func TestGetDetectionSummary(t *testing.T) {
	ts, failures, bruteForce := newTestDetections(t)

	resp, err := ts.srv.getDetectionSummary(ts.ctx, &riskv1.GetDetectionSummaryRequest{}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Equal(t, uint32(3), resp.TotalCount)
	require.Len(t, resp.Severities, 2)
	assert.Equal(t, riskv1.Severity_HIGH, resp.Severities[0].Severity)
	assert.Equal(t, uint32(2), resp.Severities[0].Count)
	assert.Equal(t, riskv1.Severity_CRITICAL, resp.Severities[1].Severity)
	assert.Equal(t, uint32(1), resp.Severities[1].Count)
	assert.Equal(t, uint32(3), resp.ActiveCount)
	require.Len(t, resp.TriageStatuses, 1)
	assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, resp.TriageStatuses[0].Status)
	assert.Equal(t, uint32(3), resp.TriageStatuses[0].Count)
	require.Len(t, resp.Verdicts, 1)
	assert.Equal(t, riskv1.Detection_Status_Triage_VERDICT_UNSET, resp.Verdicts[0].Verdict)
	require.Len(t, resp.TopDetectionRules, 2)
	assert.Equal(t, failures.Metadata.Name, resp.TopDetectionRules[0].Ref.Name)
	assert.Equal(t, uint32(2), resp.TopDetectionRules[0].Count)
	assert.Equal(t, riskv1.Severity_HIGH, resp.TopDetectionRules[0].MaxSeverity)
	require.Len(t, resp.TopUsers, 2)
	assert.Equal(t, "alice", resp.TopUsers[0].Ref.Name)
	assert.Equal(t, uint32(2), resp.TopUsers[0].Count)
	assert.Equal(t, riskv1.Severity_CRITICAL, resp.TopUsers[0].MaxSeverity)
	require.Len(t, resp.DataPoints, 1)
	assert.Equal(t, uint32(2), resp.DataPoints[0].High)
	assert.Equal(t, uint32(1), resp.DataPoints[0].Critical)
	assert.Equal(t, testBase.Truncate(24*time.Hour), resp.DataPoints[0].Timestamp.AsTime())

	resp, err = ts.srv.getDetectionSummary(ts.ctx, &riskv1.GetDetectionSummaryRequest{}, testBase.Add(5*time.Minute))
	require.Nil(t, err)
	assert.Equal(t, uint32(3), resp.ActiveCount)

	_, err = ts.srv.triageDetection(ts.newActorCtx(t), &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{
			getDetectionRef(ts.getDetections(t, bruteForce.Metadata.Uid)[0]),
		},
		Status:  riskv1.Detection_Status_Triage_CLOSED,
		Verdict: riskv1.Detection_Status_Triage_TRUE_POSITIVE,
		Reason:  "confirmed",
	}, testBase)
	require.Nil(t, err)

	resp, err = ts.srv.getDetectionSummary(ts.ctx, &riskv1.GetDetectionSummaryRequest{
		TriageStatuses: []riskv1.Detection_Status_Triage_Status{riskv1.Detection_Status_Triage_OPEN},
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Equal(t, uint32(2), resp.TotalCount)
	assert.Len(t, resp.TopDetectionRules, 1)

	resp, err = ts.srv.getDetectionSummary(ts.ctx, &riskv1.GetDetectionSummaryRequest{}, testBase.Add(5*time.Minute))
	require.Nil(t, err)
	assert.Equal(t, uint32(2), resp.ActiveCount)
	require.Len(t, resp.Verdicts, 2)
	assert.Equal(t, riskv1.Detection_Status_Triage_TRUE_POSITIVE, resp.Verdicts[1].Verdict)
	assert.Equal(t, uint32(1), resp.Verdicts[1].Count)

	resp, err = ts.srv.getDetectionSummary(ts.ctx, &riskv1.GetDetectionSummaryRequest{
		From: pbutils.Timestamp(testBase.Add(time.Hour)),
		To:   pbutils.Timestamp(testBase.Add(2 * time.Hour)),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Equal(t, uint32(0), resp.TotalCount)

	for _, req := range []*riskv1.GetDetectionSummaryRequest{
		{From: pbutils.Timestamp(testBase.Add(time.Hour)), To: pbutils.Timestamp(testBase)},
		{To: &timestamppb.Timestamp{Nanos: -1}},
	} {
		_, err = ts.srv.getDetectionSummary(ts.ctx, req, testBase)
		assert.True(t, grpcerr.IsInvalidArg(err))
	}
}

func TestGetStatus(t *testing.T) {
	ts, failures, _ := newTestDetections(t)

	ts.riskC.policies = []*riskv1.ResponsePolicy{
		{Metadata: &metav1.Metadata{Uid: "uid-policy", Name: "policy"}},
	}
	ts.srv.setPolicyErrors(map[string]string{"uid-policy": "invalid"})

	ts.srv.setSourceError(riskv1.Event_AUDIT, assert.AnError)
	_, err := ts.srv.db.Exec(`INSERT INTO coverage_gap (kind, reason, to_ts, detected_at) VALUES (?, ?, ?, ?)`,
		int32(riskv1.Event_ACCESS), int32(riskv1.GetStatusResponse_Source_Gap_RETENTION), testBase, testBase)
	require.Nil(t, err)

	resp, err := ts.srv.getStatus(ts.ctx)
	require.Nil(t, err)

	require.Len(t, resp.Sources, 3)
	for _, src := range resp.Sources {
		assert.Equal(t, testBase.Add(6*time.Minute), src.ReadThrough.AsTime())
		assert.True(t, src.IsCaughtUp)
		if src.Kind == riskv1.Event_AUTHENTICATION {
			assert.Equal(t, testBase, src.OldestEventAt.AsTime())
		} else {
			assert.Nil(t, src.OldestEventAt)
		}
	}
	assert.Equal(t, riskv1.Event_ACCESS, resp.Sources[1].Kind)
	require.Len(t, resp.Sources[1].Gaps, 1)
	assert.Equal(t, riskv1.GetStatusResponse_Source_Gap_RETENTION, resp.Sources[1].Gaps[0].Reason)
	assert.Nil(t, resp.Sources[1].Gaps[0].From)
	assert.Equal(t, assert.AnError.Error(), resp.Sources[2].LastError)

	require.Len(t, resp.DetectionRules, 2)
	assert.Equal(t, failures.Metadata.Name, resp.DetectionRules[0].DetectionRuleRef.Name)
	assert.Equal(t, testBase.Add(6*time.Minute), resp.DetectionRules[0].EvaluatedThrough.AsTime())
	assert.Equal(t, testBase.Add(6*time.Minute), resp.DetectionRules[0].LastRunAt.AsTime())
	assert.NotNil(t, resp.DetectionRules[0].LastRunDuration)

	assert.Equal(t, uint64(0), resp.DetectionRules[0].DroppedCount)
	assert.Nil(t, resp.DetectionRules[0].LastDroppedAt)

	require.Len(t, resp.ResponsePolicies, 1)
	assert.Equal(t, "invalid", resp.ResponsePolicies[0].LastError)
	require.NotNil(t, resp.ResponseState)
	assert.Nil(t, resp.ResponseState.LastRunAt)
}

func TestPreviewDetectionRule(t *testing.T) {
	ts, _, _ := newTestDetections(t)

	for _, req := range []*riskv1.PreviewDetectionRuleRequest{
		{},
		{
			Spec: newFailureThresholdSpec(3),
			From: pbutils.Timestamp(testBase.Add(-8 * 24 * time.Hour)),
			To:   pbutils.Timestamp(testBase),
		},
		{
			Spec: newFailureThresholdSpec(3),
			From: pbutils.Timestamp(testBase),
			To:   pbutils.Timestamp(testBase),
		},
		{
			Spec: newFailureThresholdSpec(3),
			From: &timestamppb.Timestamp{Seconds: -62135596801},
		},
	} {
		_, err := ts.srv.previewDetectionRule(ts.ctx, req, testBase)
		assert.True(t, grpcerr.IsInvalidArg(err))
	}

	resp, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: newFailureThresholdSpec(3),
	}, testBase.Add(5*time.Minute))
	require.Nil(t, err)
	assert.Equal(t, uint32(2), resp.TotalCount)
	assert.False(t, resp.IsPartial)
	assert.Equal(t, testBase.Add(5*time.Minute), resp.To.AsTime())
	require.Len(t, resp.Items, 2)
	for _, det := range resp.Items {
		assert.Equal(t, uint32(3), det.Status.GetThreshold().Count)
		assert.Nil(t, det.Status.DetectionRuleRef)
		assert.Nil(t, det.Status.ActiveAt)
		assert.Equal(t, riskv1.Detection_Status_ACTIVE, det.Status.State)
		assert.Equal(t, testBase.Add(2*time.Minute), det.Metadata.CreatedAt.AsTime())
	}

	resp, err = ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: newFailureThresholdSpec(3),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(6*time.Minute), resp.To.AsTime())
	assert.False(t, resp.IsPartial)

	resp, err = ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: newFailureThresholdSpec(2),
		From: pbutils.Timestamp(testBase),
		To:   pbutils.Timestamp(testBase.Add(time.Hour)),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.True(t, resp.IsPartial)
	assert.Equal(t, uint32(2), resp.TotalCount)

	resp, err = ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: newFailureThresholdSpec(3),
		From: pbutils.Timestamp(testBase.Add(-40 * 24 * time.Hour)),
		To:   pbutils.Timestamp(testBase.Add(-39 * 24 * time.Hour)),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.True(t, resp.IsPartial)
	assert.Equal(t, uint32(0), resp.TotalCount)

	var count int
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM detection`).Scan(&count))
	assert.Equal(t, 3, count)
}

func TestPreviewDetectionRuleMatchesRuns(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	from := testBase.Add(-60 * time.Hour)
	ts.activate(t, rule, from)

	for i := range 720 {
		ts.insert(t, newTestAuth(from.Add(time.Duration(i*5)*time.Minute+time.Second*time.Duration(i%7)), "alice", riskv1.Event_FAILURE, ""))
		if i%3 == 0 {
			ts.insert(t, newTestAuth(from.Add(time.Duration(i*5+1)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
		}
	}
	ts.setWatermarks(t, testBase)

	for range 3 {
		ts.run(t, rule, testBase)
	}

	resp, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: rule.Spec,
		From: pbutils.Timestamp(from),
		To:   pbutils.Timestamp(testBase),
	}, testBase)
	require.Nil(t, err)

	detections := ts.getDetections(t, rule.Metadata.Uid)
	require.Greater(t, len(detections), 10)
	require.Len(t, resp.Items, len(detections))
	for i, det := range detections {
		item := resp.Items[len(detections)-1-i]
		assert.Equal(t, det.item.Status.FirstMatchAt.AsTime(), item.Metadata.CreatedAt.AsTime())
		assert.Equal(t, det.item.Status.LastMatchAt.AsTime(), item.Status.LastMatchAt.AsTime())
		assert.Equal(t, det.item.Status.MatchCount, item.Status.MatchCount)
		assert.Equal(t, det.item.Status.GetThreshold().Count, item.Status.GetThreshold().Count)
	}
}

func TestPreviewDetectionRuleUsers(t *testing.T) {
	ts := newTestServer(t)

	spec := newFailureThresholdSpec(1)
	spec.Condition = groupOf("admins")

	_, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{Spec: spec}, testBase)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)

	require.Nil(t, ts.srv.syncUsers(ts.ctx))
	_, err = ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{Spec: spec}, testBase)
	assert.Nil(t, err)
}

func TestInitDB(t *testing.T) {
	ts := newTestServer(t)

	ts.insert(t, newTestAuth(testBase, "alice", riskv1.Event_FAILURE, ""))
	epoch := ts.srv.feedEpoch
	assert.NotEmpty(t, epoch)
	require.Nil(t, ts.srv.initDB(ts.ctx))
	assert.Equal(t, 1, ts.countEvents(t))
	assert.Equal(t, epoch, ts.srv.feedEpoch)

	for _, query := range []string{
		`UPDATE schema_meta SET value = '1' WHERE key = 'version'`,
		`UPDATE schema_meta SET value = '2' WHERE key = 'version'`,
	} {
		_, err := ts.srv.db.Exec(query)
		require.Nil(t, err)
		_, err = ts.srv.db.Exec(`CREATE TABLE response_episode (uid VARCHAR PRIMARY KEY)`)
		require.Nil(t, err)
		ts.insert(t, newTestAuth(testBase, "alice", riskv1.Event_FAILURE, ""))

		require.Nil(t, ts.srv.initDB(ts.ctx))
		assert.Equal(t, 0, ts.countEvents(t))
		assert.NotEqual(t, epoch, ts.srv.feedEpoch)

		var count int
		require.Nil(t, ts.srv.db.QueryRow(
			`SELECT COUNT(*) FROM duckdb_tables() WHERE table_name = 'response_episode'`).Scan(&count))
		assert.Equal(t, 0, count)
	}

	var version string
	require.Nil(t, ts.srv.db.QueryRow(`SELECT value FROM schema_meta WHERE key = 'version'`).Scan(&version))
	assert.Equal(t, schemaVersion, version)

	ts.insert(t, newTestAuth(testBase, "alice", riskv1.Event_FAILURE, ""))
	_, err := ts.srv.db.Exec(`DELETE FROM schema_meta`)
	require.Nil(t, err)
	assert.NotNil(t, ts.srv.initDB(ts.ctx))
	assert.Equal(t, 1, ts.countEvents(t))

	for _, table := range schemaTables {
		_, err := ts.srv.db.Exec(`DROP TABLE ` + table)
		require.Nil(t, err)
	}
	require.Nil(t, ts.srv.initDB(ts.ctx))
	assert.Equal(t, 0, ts.countEvents(t))
}

func TestInitDBIngestedAt(t *testing.T) {
	ts := newTestServer(t)

	future := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	ts.srv.lastIngestedAt = future
	ts.insert(t, newTestAuth(testBase, "alice", riskv1.Event_FAILURE, ""))
	ts.insert(t, newTestAuth(testBase, "alice", riskv1.Event_FAILURE, ""))

	ts.srv.lastIngestedAt = time.Time{}
	require.Nil(t, ts.srv.initDB(ts.ctx))
	assert.Equal(t, future.Add(2*time.Microsecond), ts.srv.lastIngestedAt)

	at := ts.srv.getIngestedAtLocked()
	assert.Equal(t, future.Add(3*time.Microsecond), at)

	var count int
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(DISTINCT ingested_at) FROM event`).Scan(&count))
	assert.Equal(t, 2, count)
}

func TestLimitDetectionBytes(t *testing.T) {
	var items []*riskv1.Detection
	for range 10 {
		items = append(items, &riskv1.Detection{
			Status: &riskv1.Detection_Status{
				MitreTechniqueIDs: []string{strings.Repeat("a", 1000)},
			},
		})
	}

	size := proto.Size(items[0])
	assert.Len(t, limitDetectionBytes(items, 3*size), 3)
	assert.Len(t, limitDetectionBytes(items, 3*size-1), 2)
	assert.Len(t, limitDetectionBytes(items, 100*size), 10)
	assert.Len(t, limitDetectionBytes(nil, size), 0)
}

func TestGetStatusActivation(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	ts.riskC.items = []*riskv1.DetectionRule{rule}

	resp, err := ts.srv.getStatus(ts.ctx)
	require.Nil(t, err)
	require.Len(t, resp.DetectionRules, 1)
	assert.Nil(t, resp.DetectionRules[0].EvaluatedThrough)

	ts.activate(t, rule, testBase)
	resp, err = ts.srv.getStatus(ts.ctx)
	require.Nil(t, err)
	assert.Equal(t, testBase, resp.DetectionRules[0].EvaluatedThrough.AsTime())
	assert.Nil(t, resp.DetectionRules[0].LastRunAt)
}

func TestServiceCriticalityMigration(t *testing.T) {
	ts := newTestServer(t)
	log := newTestAccessLog(nil)
	ts.insert(t, getAccessEvent(log))
	epoch := ts.srv.feedEpoch

	_, err := ts.srv.db.Exec(`ALTER TABLE event DROP COLUMN service_criticality`)
	require.Nil(t, err)
	_, err = ts.srv.db.Exec(`UPDATE schema_meta SET value = '3' WHERE key = 'version'`)
	require.Nil(t, err)
	require.Nil(t, ts.srv.initDB(ts.ctx))
	assert.Equal(t, epoch, ts.srv.feedEpoch)

	log.Metadata.Id = "access-2"
	log.Entry.Common.ServiceCriticality = corev1.Service_Spec_CRITICAL
	ts.insert(t, getAccessEvent(log))
	require.Nil(t, ts.srv.initDB(ts.ctx))
	assert.Equal(t, 2, ts.countEvents(t))

	for id, expected := range map[string]corev1.Service_Spec_Criticality{
		"access-1": corev1.Service_Spec_CRITICALITY_UNSET,
		"access-2": corev1.Service_Spec_CRITICAL,
	} {
		ev, err := scanEvent(ts.srv.db.QueryRow(`SELECT `+eventCols+` FROM event WHERE id = ?`, id))
		require.Nil(t, err)
		assert.Equal(t, expected, ev.ServiceCriticality)
	}
}

func TestInitDBUnknownVersion(t *testing.T) {
	ts := newTestServer(t)
	ts.insert(t, newTestAuth(testBase, "alice", riskv1.Event_FAILURE, ""))
	_, err := ts.srv.db.Exec(`UPDATE schema_meta SET value = '999' WHERE key = 'version'`)
	require.Nil(t, err)

	assert.NotNil(t, ts.srv.initDB(ts.ctx))
	assert.Equal(t, 1, ts.countEvents(t))

	_, err = ts.srv.db.Exec(`UPDATE schema_meta SET value = ? WHERE key = 'version'`, schemaVersion)
	require.Nil(t, err)
	require.Nil(t, ts.srv.initDB(ts.ctx))
	assert.Equal(t, 1, ts.countEvents(t))
}

func TestListFilters(t *testing.T) {
	ts, failures, _ := newTestDetections(t)

	for _, req := range []*riskv1.ListDetectionOptions{
		{UserRef: &metav1.ObjectReference{Kind: "Session", Name: "alice"}},
		{UserRef: &metav1.ObjectReference{}},
		{SessionRef: &metav1.ObjectReference{Kind: "User", Name: "alice"}},
		{ServiceRef: &metav1.ObjectReference{Kind: "User", Name: "alice"}},
		{DetectionRuleRef: &metav1.ObjectReference{Kind: "Detection", Name: failures.Metadata.Name}},
		{Severities: []riskv1.Severity{riskv1.Severity_SEVERITY_UNSET}},
		{Severities: []riskv1.Severity{riskv1.Severity_HIGH, 100}},
		{MitreTechniqueIDs: []string{"T1110", "brute-force"}},
		{TriageStatuses: []riskv1.Detection_Status_Triage_Status{100}},
		{Verdicts: []riskv1.Detection_Status_Triage_Verdict{100}},
		{States: []riskv1.Detection_Status_State{100}},
		{EntityRef: &metav1.ObjectReference{Kind: "Device", Name: "alice"}},
		{AssigneeRef: &metav1.ObjectReference{Kind: "Session", Name: "alice"}},
	} {
		_, err := ts.srv.listDetection(ts.ctx, req, testBase.Add(time.Hour))
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", req)
	}

	for _, ref := range []*metav1.ObjectReference{
		{Name: "alice"},
		{Kind: "User", Name: "alice"},
		{ApiVersion: "core/v1", Kind: "User", Uid: "uid-alice"},
	} {
		itemList, err := ts.srv.listDetection(ts.ctx, &riskv1.ListDetectionOptions{UserRef: ref}, testBase.Add(time.Hour))
		require.Nil(t, err)
		assert.NotEmpty(t, itemList.Items, "%+v", ref)
	}

	_, err := ts.srv.getDetectionSummary(ts.ctx, &riskv1.GetDetectionSummaryRequest{
		TriageStatuses: []riskv1.Detection_Status_Triage_Status{100},
	}, testBase.Add(time.Hour))
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = ts.srv.listEntityRisk(ts.ctx, &riskv1.ListEntityRiskOptions{
		UserRef: &metav1.ObjectReference{Kind: "Session", Name: "alice"},
	}, testBase)
	assert.True(t, grpcerr.IsInvalidArg(err))
}

func TestListDetectionMitre(t *testing.T) {
	ts := newTestServer(t)

	now := testBase.Add(time.Minute)
	for name, ids := range map[string][]string{
		"none":       nil,
		"technique":  {"T1078"},
		"sub":        {"T1110.003"},
		"both":       {"T1110", "T1078.004"},
		"unrelated":  {"T1485"},
		"same-start": {"T1111"},
	} {
		spec := newFailureThresholdSpec(1)
		spec.MitreTechniqueIDs = ids
		rule := newTestRule(name, spec)
		ts.activate(t, rule, testBase)
		ts.insert(t, newTestAuth(now, "user-"+name, riskv1.Event_FAILURE, ""))
		ts.setWatermarks(t, now.Add(time.Minute))
		ts.run(t, rule, now.Add(time.Minute))

		rule.Spec.MitreTechniqueIDs = []string{"T1046"}
		for _, det := range ts.getDetections(t, rule.Metadata.Uid) {
			assert.ElementsMatch(t, ids, det.item.Status.MitreTechniqueIDs)
		}
	}

	for _, tc := range []struct {
		ids   []string
		rules []string
	}{
		{ids: []string{"T1078"}, rules: []string{"technique", "both"}},
		{ids: []string{"T1078.004"}, rules: []string{"both"}},
		{ids: []string{"T1110"}, rules: []string{"sub", "both"}},
		{ids: []string{"T1110.003"}, rules: []string{"sub"}},
		{ids: []string{"T1110.001"}},
		{ids: []string{"T1111", "T1110.003"}, rules: []string{"sub", "same-start"}},
	} {
		itemList, err := ts.srv.listDetection(ts.ctx, &riskv1.ListDetectionOptions{MitreTechniqueIDs: tc.ids}, testBase.Add(time.Hour))
		require.Nil(t, err)

		rules := make(map[string]bool)
		for _, item := range itemList.Items {
			rules[item.Status.DetectionRuleRef.Name] = true
		}
		assert.ElementsMatch(t, tc.rules, slices.Collect(maps.Keys(rules)), "%+v", tc.ids)
	}
}
