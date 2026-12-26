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
	"fmt"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

type fakeWatchStream struct {
	grpc.ServerStream
	ctx context.Context
	ch  chan *rmetav1.WatchEvent
}

func (s *fakeWatchStream) Context() context.Context {
	return s.ctx
}

func (s *fakeWatchStream) Send(arg *rmetav1.WatchEvent) error {
	s.ch <- arg
	return nil
}

var _ criskv1.DetectionWatchService_WatchDetectionServer = (*fakeWatchStream)(nil)

func TestWatchDetection(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(1))
	ts.activate(t, rule, testBase)

	now := testBase
	raise := func(name string) {
		ts.insert(t, newTestAuth(now.Add(time.Minute), name, riskv1.Event_FAILURE, ""))
		now = now.Add(2 * time.Minute)
		ts.setWatermarks(t, now)
		ts.run(t, rule, now)
	}

	watch := func(req *rmetav1.WatchOptions) (*fakeWatchStream, chan error, context.CancelFunc) {
		ctx, cancel := context.WithCancel(ts.ctx)
		stream := &fakeWatchStream{ctx: ctx, ch: make(chan *rmetav1.WatchEvent, 1000)}
		errCh := make(chan error, 1)
		go func() {
			errCh <- ts.srv.watchDetection(req, stream)
		}()
		return stream, errCh, cancel
	}

	recv := func(stream *fakeWatchStream) *rmetav1.WatchEvent {
		select {
		case ev := <-stream.ch:
			return ev
		case <-time.After(5 * time.Second):
			require.Fail(t, "No event")
			return nil
		}
	}

	getCreated := func(ev *rmetav1.WatchEvent) string {
		require.NotNil(t, ev.Event.GetCreate())
		assert.Equal(t, uriskv1.KindDetection, ev.Event.Kind)
		det := &riskv1.Detection{}
		require.Nil(t, ev.Event.GetCreate().Item.UnmarshalTo(det))
		assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, det.Status.Triage.Status)
		return det.Status.UserRef.Name
	}

	raise("alice")

	stream, _, cancel := watch(&rmetav1.WatchOptions{SkipInitial: true})
	time.Sleep(200 * time.Millisecond)
	raise("bob")
	raise("carol")
	first := recv(stream)
	assert.Equal(t, "bob", getCreated(first))
	assert.Equal(t, "carol", getCreated(recv(stream)))

	ts.run(t, rule, now)
	time.Sleep(200 * time.Millisecond)
	assert.Len(t, stream.ch, 0)

	raise("bob")
	detections := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, detections, 3)
	assert.Equal(t, uint32(2), detections[1].item.Status.MatchCount)
	time.Sleep(200 * time.Millisecond)
	assert.Len(t, stream.ch, 0)

	_, err := ts.srv.triageDetection(ts.newActorCtx(t), &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{getDetectionRef(detections[0])},
		Status:        riskv1.Detection_Status_Triage_CLOSED,
		Verdict:       riskv1.Detection_Status_Triage_FALSE_POSITIVE,
		Reason:        "noise",
	}, now)
	require.Nil(t, err)
	update := recv(stream).Event.GetUpdate()
	require.NotNil(t, update)
	newItem, oldItem := &riskv1.Detection{}, &riskv1.Detection{}
	require.Nil(t, update.NewItem.UnmarshalTo(newItem))
	require.Nil(t, update.OldItem.UnmarshalTo(oldItem))
	assert.Equal(t, riskv1.Detection_Status_Triage_FALSE_POSITIVE, newItem.Status.Triage.Verdict)
	assert.Equal(t, riskv1.Detection_Status_CLOSED, newItem.Status.State)
	assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, oldItem.Status.Triage.Status)
	assert.Equal(t, oldItem.Metadata.ResourceVersion, newItem.Metadata.LastResourceVersion)
	cancel()

	stream, _, cancel = watch(&rmetav1.WatchOptions{AfterID: first.Id})
	assert.Equal(t, "carol", getCreated(recv(stream)))
	assert.NotNil(t, recv(stream).Event.GetUpdate())
	cancel()

	epoch := ts.srv.feedEpoch
	for _, id := range []string{"invalid", epoch + "-x"} {
		_, errCh, cancel := watch(&rmetav1.WatchOptions{AfterID: id})
		assert.True(t, grpcerr.IsInvalidArg(<-errCh))
		cancel()
	}

	require.Nil(t, ts.srv.cleanup(ts.ctx, now.Add(feedRetention).Add(time.Hour)))
	stream, errCh, cancel := watch(&rmetav1.WatchOptions{AfterID: first.Id})
	select {
	case err := <-errCh:
		assert.NotNil(t, err)
	case ev := <-stream.ch:
		require.Fail(t, fmt.Sprintf("Unexpected event %+v", ev))
	}
	cancel()
}

func TestIsFeedUpdate(t *testing.T) {
	newItem := func() *riskv1.Detection {
		return &riskv1.Detection{
			Status: &riskv1.Detection_Status{
				State:      riskv1.Detection_Status_ACTIVE,
				MatchCount: 1,
				Score:      65,
				Level:      corev1.RiskState_HIGH,
				Triage:     &riskv1.Detection_Status_Triage{Status: riskv1.Detection_Status_Triage_OPEN},
				Responses: []*riskv1.Detection_Status_Response{
					{ResponsePolicyRef: getRiskRef(uriskv1.KindResponsePolicy, "uid-1", "policy-1")},
				},
				Type: &riskv1.Detection_Status_NewValue_{
					NewValue: &riskv1.Detection_Status_NewValue{
						Values: []*riskv1.Detection_Status_NewValue_Value{newTestValue("DE", 0)},
					},
				},
			},
		}
	}

	for _, tc := range []struct {
		name     string
		fn       func(status *riskv1.Detection_Status)
		isUpdate bool
	}{
		{name: "unchanged", fn: func(status *riskv1.Detection_Status) {}},
		{name: "matched again", fn: func(status *riskv1.Detection_Status) {
			status.MatchCount = 10
			status.LastMatchAt = pbutils.Timestamp(testBase)
			status.ExpiresAt = pbutils.Timestamp(testBase)
			status.MatchBuckets = []*riskv1.Detection_Status_MatchBucket{{Count: 10}}
		}},
		{name: "score", fn: func(status *riskv1.Detection_Status) {
			status.Score = 90
			status.Level = corev1.RiskState_CRITICAL
		}},
		{name: "expired", fn: func(status *riskv1.Detection_Status) {
			status.State = riskv1.Detection_Status_EXPIRED
		}},
		{name: "same value", fn: func(status *riskv1.Detection_Status) {
			status.GetNewValue().Values = []*riskv1.Detection_Status_NewValue_Value{newTestValue("DE", time.Hour)}
		}},
		{name: "removed value", fn: func(status *riskv1.Detection_Status) {
			status.GetNewValue().Values = nil
		}},
		{name: "new value", isUpdate: true, fn: func(status *riskv1.Detection_Status) {
			status.GetNewValue().Values = append(status.GetNewValue().Values, newTestValue("US", 0))
		}},
		{name: "triage", isUpdate: true, fn: func(status *riskv1.Detection_Status) {
			status.Triage.Status = riskv1.Detection_Status_Triage_INVESTIGATING
		}},
		{name: "assignee", isUpdate: true, fn: func(status *riskv1.Detection_Status) {
			status.Triage.AssigneeRef = getRef("User", "uid-alice", "alice")
		}},
		{name: "retracted", isUpdate: true, fn: func(status *riskv1.Detection_Status) {
			status.State = riskv1.Detection_Status_RETRACTED
		}},
		{name: "retired", isUpdate: true, fn: func(status *riskv1.Detection_Status) {
			status.State = riskv1.Detection_Status_RETIRED
			status.Retirement = &riskv1.Detection_Status_Retirement{Reason: riskv1.Detection_Status_Retirement_REVISED}
		}},
		{name: "response", isUpdate: true, fn: func(status *riskv1.Detection_Status) {
			status.Responses = append(status.Responses, &riskv1.Detection_Status_Response{
				ResponsePolicyRef: getRiskRef(uriskv1.KindResponsePolicy, "uid-2", "policy-2"),
			})
		}},
		{name: "skipped response", isUpdate: true, fn: func(status *riskv1.Detection_Status) {
			status.Responses[0].SkipReason = riskv1.Detection_Status_Response_PROTECTED
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := newItem()
			tc.fn(item.Status)
			assert.Equal(t, tc.isUpdate, isFeedUpdate(item, newItem()))
		})
	}
}

func newTestValue(country string, offset time.Duration) *riskv1.Detection_Status_NewValue_Value {
	return &riskv1.Detection_Status_NewValue_Value{
		Fields: []*riskv1.Detection_Status_FieldValue{{Field: riskv1.Event_COUNTRY, Value: country}},
		SeenAt: pbutils.Timestamp(testBase.Add(offset)),
	}
}

func TestFeedNewValue(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("new-country", newNewCountrySpec())
	ts.activate(t, rule, testBase)

	for day := range 13 {
		ts.insert(t, newTestLocatedAuth(testBase.Add(-time.Duration(day+1)*24*time.Hour), "alice", "FR", 48, 2))
	}

	for i, tc := range []struct {
		country string
		feed    int
	}{
		{country: "US", feed: 1},
		{country: "FR", feed: 1},
		{country: "DE", feed: 2},
		{country: "DE", feed: 2},
	} {
		at := testBase.Add(time.Duration(i+1) * time.Hour)
		ts.insert(t, newTestLocatedAuth(at.Add(-time.Minute), "alice", tc.country, 48, 2))
		ts.setWatermarks(t, at)
		ts.run(t, rule, at)
		assert.Equal(t, tc.feed, ts.countFeed(t), "%d", i)
	}

	detections := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, detections, 1)
	assert.Equal(t, []string{"US", "DE"}, getNewValues(detections[0].item))
}
