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

	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func newTestSignals(t *testing.T) (*testServer, *riskv1.Detection, *riskv1.Detection) {
	ts := newTestServer(t)

	failures := newTestDetection("failures", newFailureThresholdSpec(3))
	bruteForce := newTestDetection("brute-force", newBruteForceSpec())
	bruteForce.Spec.Severity = riskv1.Severity_CRITICAL
	ts.riskC.items = []*riskv1.Detection{failures, bruteForce}

	for _, det := range ts.riskC.items {
		ts.activate(t, det, testBase)
	}

	for _, user := range []string{"alice", "bob"} {
		for i := range 3 {
			ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), user, riskv1.Event_FAILURE, "203.0.113.7"))
		}
	}
	ts.insert(t, newTestAuth(testBase.Add(4*time.Minute), "alice", riskv1.Event_SUCCESS, "203.0.113.7"))

	ts.setWatermarks(t, testBase.Add(6*time.Minute))

	for _, det := range ts.riskC.items {
		require.Nil(t, ts.srv.runDetection(ts.ctx, det, testBase.Add(6*time.Minute)))
	}

	return ts, failures, bruteForce
}

func TestListSignal(t *testing.T) {
	ts, failures, bruteForce := newTestSignals(t)

	list, err := ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{})
	require.Nil(t, err)
	assert.Len(t, list.Items, 3)
	assert.Equal(t, uint32(3), list.ListResponseMeta.TotalCount)
	assert.False(t, list.ListResponseMeta.HasMore)

	list, err = ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{
		DetectionRef: &metav1.ObjectReference{Name: failures.Metadata.Name},
	})
	require.Nil(t, err)
	assert.Len(t, list.Items, 2)
	for _, sig := range list.Items {
		assert.Equal(t, failures.Metadata.Uid, sig.Spec.DetectionRef.Uid)
		assert.Equal(t, riskv1.Severity_HIGH, sig.Spec.Severity)
		assert.Equal(t, riskv1.Detection_Spec_AUTHENTICATION, sig.Spec.Category)
		assert.Equal(t, uint32(1), sig.Spec.MatchCount)
		assert.Len(t, sig.Spec.Evidence, 3)
		assert.Equal(t, riskv1.Signal_Status_ACTIVE, sig.Status.State)
		assert.Equal(t, "count", sig.Spec.Measures[0].Name)
	}

	list, err = ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{
		UserRef:    &metav1.ObjectReference{Uid: "uid-alice"},
		Severities: []riskv1.Severity{riskv1.Severity_CRITICAL},
	})
	require.Nil(t, err)
	require.Len(t, list.Items, 1)
	assert.Equal(t, bruteForce.Metadata.Uid, list.Items[0].Spec.DetectionRef.Uid)
	assert.Equal(t, "alice", list.Items[0].Spec.UserRef.Name)

	list, err = ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{
		Common: &metav1.CommonListOptions{ItemsPerPage: 2},
	})
	require.Nil(t, err)
	assert.Len(t, list.Items, 2)
	assert.True(t, list.ListResponseMeta.HasMore)

	list, err = ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{
		Common: &metav1.CommonListOptions{ItemsPerPage: 2, Page: 1},
	})
	require.Nil(t, err)
	assert.Len(t, list.Items, 1)
	assert.False(t, list.ListResponseMeta.HasMore)

	list, err = ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{
		From: pbutils.Timestamp(testBase.Add(time.Hour)),
	})
	require.Nil(t, err)
	assert.Len(t, list.Items, 0)

	_, err = ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{
		UserRef: &metav1.ObjectReference{},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{
		From: pbutils.Timestamp(testBase.Add(time.Hour)),
		To:   pbutils.Timestamp(testBase),
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{
		From: &timestamppb.Timestamp{Nanos: -1},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = ts.srv.db.Exec(`DELETE FROM event WHERE user_uid = 'uid-bob'`)
	require.Nil(t, err)
	ts.insert(t, newTestAuth(testBase, "carol", riskv1.Event_SUCCESS, ""))
	require.Nil(t, ts.srv.runDetection(ts.ctx, failures, testBase.Add(6*time.Minute)))

	list, err = ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{})
	require.Nil(t, err)
	assert.Len(t, list.Items, 2)

	list, err = ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{IncludeRetracted: true})
	require.Nil(t, err)
	assert.Len(t, list.Items, 3)
}

func TestGetSignal(t *testing.T) {
	ts, _, bruteForce := newTestSignals(t)

	list, err := ts.srv.listSignal(ts.ctx, &riskv1.ListSignalOptions{
		DetectionRef: &metav1.ObjectReference{Uid: bruteForce.Metadata.Uid},
	})
	require.Nil(t, err)
	require.Len(t, list.Items, 1)

	sig, err := ts.srv.getSignal(ts.ctx, &metav1.GetOptions{Name: list.Items[0].Metadata.Name})
	require.Nil(t, err)
	assert.Equal(t, list.Items[0].Metadata.Uid, sig.Metadata.Uid)
	require.Len(t, sig.Spec.Evidence, 4)
	assert.Equal(t, riskv1.Event_SUCCESS, sig.Spec.Evidence[0].Outcome)
	for _, ev := range sig.Spec.Evidence {
		assert.Equal(t, riskv1.Event_AUTHENTICATION, ev.Kind)
		assert.Equal(t, "alice", ev.UserRef.Name)
		assert.Equal(t, "203.0.113.7", ev.SourceIP)
		assert.NotNil(t, ev.CreatedAt)
	}

	sig, err = ts.srv.getSignal(ts.ctx, &metav1.GetOptions{Uid: list.Items[0].Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, list.Items[0].Metadata.Name, sig.Metadata.Name)

	_, err = ts.srv.getSignal(ts.ctx, &metav1.GetOptions{Name: "does-not-exist"})
	assert.True(t, grpcerr.IsNotFound(err))

	_, err = ts.srv.getSignal(ts.ctx, &metav1.GetOptions{})
	assert.True(t, grpcerr.IsInvalidArg(err))
}

func TestGetSignalSummary(t *testing.T) {
	ts, failures, _ := newTestSignals(t)

	resp, err := ts.srv.getSignalSummary(ts.ctx, &riskv1.GetSignalSummaryRequest{}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Equal(t, uint32(3), resp.TotalCount)
	require.Len(t, resp.Severities, 2)
	assert.Equal(t, riskv1.Severity_HIGH, resp.Severities[0].Severity)
	assert.Equal(t, uint32(2), resp.Severities[0].Count)
	assert.Equal(t, riskv1.Severity_CRITICAL, resp.Severities[1].Severity)
	assert.Equal(t, uint32(1), resp.Severities[1].Count)
	require.Len(t, resp.TopDetections, 2)
	assert.Equal(t, failures.Metadata.Name, resp.TopDetections[0].Ref.Name)
	assert.Equal(t, uint32(2), resp.TopDetections[0].Count)
	require.Len(t, resp.TopUsers, 2)
	assert.Equal(t, "alice", resp.TopUsers[0].Ref.Name)
	assert.Equal(t, uint32(2), resp.TopUsers[0].Count)
	require.Len(t, resp.DataPoints, 1)
	assert.Equal(t, uint32(2), resp.DataPoints[0].High)
	assert.Equal(t, uint32(1), resp.DataPoints[0].Critical)

	resp, err = ts.srv.getSignalSummary(ts.ctx, &riskv1.GetSignalSummaryRequest{
		From: pbutils.Timestamp(testBase.Add(time.Hour)),
		To:   pbutils.Timestamp(testBase.Add(2 * time.Hour)),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Equal(t, uint32(0), resp.TotalCount)

	_, err = ts.srv.getSignalSummary(ts.ctx, &riskv1.GetSignalSummaryRequest{
		From: pbutils.Timestamp(testBase.Add(time.Hour)),
		To:   pbutils.Timestamp(testBase),
	}, testBase)
	assert.True(t, grpcerr.IsInvalidArg(err))
}

func TestGetStatus(t *testing.T) {
	ts, failures, _ := newTestSignals(t)

	ts.srv.setSourceError(riskv1.Event_AUDIT, assert.AnError)
	_, err := ts.srv.db.Exec(`INSERT INTO coverage_gap (kind, reason, to_ts, detected_at) VALUES (?, ?, ?, ?)`,
		int32(riskv1.Event_ACCESS), int32(riskv1.GetStatusResponse_Gap_RETENTION), testBase, testBase)
	require.Nil(t, err)

	resp, err := ts.srv.getStatus(ts.ctx)
	require.Nil(t, err)

	require.Len(t, resp.Sources, 3)
	for _, src := range resp.Sources {
		assert.Equal(t, testBase.Add(6*time.Minute), src.Watermark.AsTime())
		assert.True(t, src.IsCaughtUp)
	}
	assert.Equal(t, riskv1.Event_ACCESS, resp.Sources[1].Kind)
	require.Len(t, resp.Sources[1].Gaps, 1)
	assert.Equal(t, riskv1.GetStatusResponse_Gap_RETENTION, resp.Sources[1].Gaps[0].Reason)
	assert.Nil(t, resp.Sources[1].Gaps[0].From)
	assert.Equal(t, assert.AnError.Error(), resp.Sources[2].LastError)

	require.Len(t, resp.Detections, 2)
	assert.Equal(t, failures.Metadata.Name, resp.Detections[0].DetectionRef.Name)
	assert.Equal(t, testBase.Add(5*time.Minute), resp.Detections[0].EvaluatedThrough.AsTime())
	assert.Equal(t, testBase, resp.Detections[0].ActiveFrom.AsTime())
	assert.Equal(t, uint64(2), resp.Detections[0].ActiveSignalCount)
	assert.Equal(t, uint64(1), resp.Detections[1].ActiveSignalCount)
	assert.Equal(t, testBase, resp.OldestEventAt.AsTime())
}

func TestPreviewDetection(t *testing.T) {
	ts, _, _ := newTestSignals(t)

	_, err := ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{}, testBase)
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{
		Spec: newFailureThresholdSpec(3),
		From: pbutils.Timestamp(testBase.Add(-8 * 24 * time.Hour)),
		To:   pbutils.Timestamp(testBase),
	}, testBase)
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{
		Spec: newFailureThresholdSpec(3),
		From: pbutils.Timestamp(testBase),
		To:   pbutils.Timestamp(testBase),
	}, testBase)
	assert.True(t, grpcerr.IsInvalidArg(err))

	resp, err := ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{
		Spec: newFailureThresholdSpec(3),
	}, testBase.Add(5*time.Minute))
	require.Nil(t, err)
	assert.Equal(t, uint32(2), resp.TotalCount)
	assert.Equal(t, uint32(2), resp.MatchCount)
	assert.False(t, resp.IsPartial)
	assert.Equal(t, testBase.Add(5*time.Minute), resp.To.AsTime())
	require.Len(t, resp.Items, 2)
	for _, sig := range resp.Items {
		assert.Equal(t, riskv1.Signal_Status_ACTIVE, sig.Status.State)
		require.Len(t, sig.Spec.Evidence, 3)
		assert.Equal(t, riskv1.Event_FAILURE, sig.Spec.Evidence[0].Outcome)
		assert.Equal(t, "preview", sig.Spec.DetectionRef.Name)
	}

	resp, err = ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{
		Spec: newFailureThresholdSpec(2),
		From: pbutils.Timestamp(testBase),
		To:   pbutils.Timestamp(testBase.Add(time.Hour)),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.True(t, resp.IsPartial)
	assert.Equal(t, uint32(2), resp.TotalCount)

	var count int
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM signal`).Scan(&count))
	assert.Equal(t, 3, count)
}

func TestPreviewDetectionBounds(t *testing.T) {
	ts, _, _ := newTestSignals(t)

	resp, err := ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{
		Spec: newFailureThresholdSpec(3),
		From: pbutils.Timestamp(testBase.Add(2 * time.Minute)),
		To:   pbutils.Timestamp(testBase.Add(3 * time.Minute)),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Equal(t, testBase, resp.From.AsTime())
	assert.Equal(t, testBase.Add(5*time.Minute), resp.To.AsTime())
	assert.False(t, resp.IsPartial)
	assert.Equal(t, uint32(2), resp.TotalCount)

	resp, err = ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{
		Spec: newFailureThresholdSpec(3),
		From: pbutils.Timestamp(testBase.Add(2 * time.Minute)),
		To:   pbutils.Timestamp(testBase.Add(6 * time.Minute)),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(10*time.Minute), resp.To.AsTime())
	assert.True(t, resp.IsPartial)

	resp, err = ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{
		Spec: newFailureThresholdSpec(3),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(5*time.Minute), resp.To.AsTime())
	assert.False(t, resp.IsPartial)
	assert.Equal(t, uint32(2), resp.TotalCount)

	resp, err = ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{
		Spec: newFailureThresholdSpec(3),
		From: pbutils.Timestamp(testBase.Add(-40 * 24 * time.Hour)),
		To:   pbutils.Timestamp(testBase.Add(-39 * 24 * time.Hour)),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.True(t, resp.IsPartial)
	assert.Equal(t, uint32(0), resp.TotalCount)

	_, err = ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{
		Spec: newFailureThresholdSpec(3),
		From: &timestamppb.Timestamp{Seconds: -62135596801},
	}, testBase.Add(time.Hour))
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = ts.srv.evaluate(ts.ctx, ts.srv.db, newFailureThresholdSpec(3), testBase, testBase.Add(5*time.Minute), 1)
	assert.ErrorIs(t, err, errTooManyMatches)
}

func TestGetSignalSummaryFirstEvent(t *testing.T) {
	ts, _, _ := newTestSignals(t)

	resp, err := ts.srv.getSignalSummary(ts.ctx, &riskv1.GetSignalSummaryRequest{
		From: pbutils.Timestamp(testBase.Add(time.Minute)),
		To:   pbutils.Timestamp(testBase.Add(time.Hour)),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Equal(t, uint32(0), resp.TotalCount)
	assert.Len(t, resp.DataPoints, 0)

	resp, err = ts.srv.getSignalSummary(ts.ctx, &riskv1.GetSignalSummaryRequest{
		From: pbutils.Timestamp(testBase.Add(-time.Hour)),
		To:   pbutils.Timestamp(testBase.Add(time.Minute)),
	}, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.Equal(t, uint32(3), resp.TotalCount)
	require.Len(t, resp.DataPoints, 1)
	assert.Equal(t, testBase, resp.DataPoints[0].Timestamp.AsTime())

	_, err = ts.srv.getSignalSummary(ts.ctx, &riskv1.GetSignalSummaryRequest{
		To: &timestamppb.Timestamp{Nanos: -1},
	}, testBase)
	assert.True(t, grpcerr.IsInvalidArg(err))
}

func TestInitDB(t *testing.T) {
	ts := newTestServer(t)

	ts.insert(t, newTestAuth(testBase, "alice", riskv1.Event_FAILURE, ""))
	require.Nil(t, ts.srv.initDB(ts.ctx))
	assert.Equal(t, 1, ts.countEvents(t))

	_, err := ts.srv.db.Exec(`UPDATE schema_meta SET value = '100' WHERE key = 'version'`)
	require.Nil(t, err)
	assert.NotNil(t, ts.srv.initDB(ts.ctx))

	_, err = ts.srv.db.Exec(`DELETE FROM schema_meta`)
	require.Nil(t, err)
	_, err = ts.srv.db.Exec(`DROP TABLE signal`)
	require.Nil(t, err)
	_, err = ts.srv.db.Exec(`CREATE TABLE signal (uid VARCHAR PRIMARY KEY, first_trigger_at TIMESTAMP)`)
	require.Nil(t, err)

	require.Nil(t, ts.srv.initDB(ts.ctx))
	assert.Equal(t, 0, ts.countEvents(t))

	var count int
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM signal WHERE revision IS NOT NULL`).Scan(&count))
	assert.Equal(t, 0, count)

	var version string
	require.Nil(t, ts.srv.db.QueryRow(`SELECT value FROM schema_meta WHERE key = 'version'`).Scan(&version))
	assert.Equal(t, schemaVersion, version)
}

func TestPreviewDetectionUsers(t *testing.T) {
	ts := newTestServer(t)

	spec := newFailureThresholdSpec(1)
	spec.Filter.Groups = []string{"admins"}

	_, err := ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{Spec: spec}, testBase)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)

	require.Nil(t, ts.srv.syncUsers(ts.ctx))
	_, err = ts.srv.previewDetection(ts.ctx, &riskv1.PreviewDetectionRequest{Spec: spec}, testBase)
	assert.Nil(t, err)
}

func TestLimitSignalBytes(t *testing.T) {
	var items []*riskv1.Signal
	for range 10 {
		items = append(items, &riskv1.Signal{
			Spec: &riskv1.Signal_Spec{
				SourceIP: strings.Repeat("a", 1000),
			},
		})
	}

	size := proto.Size(items[0])
	assert.Len(t, limitSignalBytes(items, 3*size), 3)
	assert.Len(t, limitSignalBytes(items, 3*size-1), 2)
	assert.Len(t, limitSignalBytes(items, 100*size), 10)
	assert.Len(t, limitSignalBytes(nil, size), 0)
}

func TestGetStatusActivation(t *testing.T) {
	ts := newTestServer(t)
	det := newTestDetection("failures", newFailureThresholdSpec(3))
	ts.riskC.items = []*riskv1.Detection{det}
	ts.activate(t, det, testBase)

	resp, err := ts.srv.getStatus(ts.ctx)
	require.Nil(t, err)
	require.Len(t, resp.Detections, 1)
	assert.Equal(t, testBase, resp.Detections[0].ActiveFrom.AsTime())
	assert.Nil(t, resp.Detections[0].EvaluatedThrough)
	assert.Nil(t, resp.Detections[0].LastRunAt)
}
