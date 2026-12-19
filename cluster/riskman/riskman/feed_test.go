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
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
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
	absorbed := recv(stream).Event.GetUpdate()
	require.NotNil(t, absorbed)
	absorbedItem := &riskv1.Detection{}
	require.Nil(t, absorbed.NewItem.UnmarshalTo(absorbedItem))
	assert.Equal(t, "bob", absorbedItem.Status.UserRef.Name)
	assert.Equal(t, uint32(2), absorbedItem.Status.MatchCount)

	detections := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, detections, 3)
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
