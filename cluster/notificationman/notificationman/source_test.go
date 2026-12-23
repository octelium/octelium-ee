// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func newTestReader(tst *testServer) *sourceReader {
	return &sourceReader{
		s:    tst.srv,
		kind: notificationutils.GetKind("core/v1", "Service"),
		done: make(chan struct{}),
	}
}

func svcFilter() *enterprisev1.Notification_Spec_Filter {
	return fResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "Service"})
}

func getDBCursor(t *testing.T, tst *testServer) string {
	t.Helper()

	ret, err := getCursor(tst.ctx, tst.srv.db, "core/v1/Service")
	require.Nil(t, err)

	return ret
}

func getEventsDroppedData(t *testing.T, d *delivery) *enterprisev1.NotificationEvent_EventsDroppedData {
	t.Helper()

	assert.Equal(t, "com.octelium.enterprise.v1.Notification.events_dropped", d.eventType)

	ce := &cloudEvent{}
	require.Nil(t, json.Unmarshal(d.payload, ce))

	ret := &enterprisev1.NotificationEvent_EventsDroppedData{}
	require.Nil(t, protojson.Unmarshal(ce.Data, ret))

	return ret
}

func TestSourceResume(t *testing.T) {
	tst := newTestServer(t)
	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", svcFilter()))
	other := tst.addNotification(t, "n2", newWebhookSpec("https://example.com",
		fResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "User"})))

	svc1 := newTestService("svc1", nil)
	svc2 := newTestService("svc2", nil)

	r := newTestReader(tst)

	tst.coreC.streams <- newFakeWatchStream(status.Error(codes.Unavailable, "closed"),
		&rmetav1.WatchEvent{Id: "5-0"},
		&rmetav1.WatchEvent{Id: "6-0", Event: newCreateEvent(svc1)},
		&rmetav1.WatchEvent{Id: "7-0", Event: newCreateEvent(&corev1.User{})},
	)

	require.NotNil(t, r.doRun(tst.ctx))

	opts := <-tst.coreC.opts
	assert.True(t, opts.SkipInitial)
	assert.True(t, opts.SkipSecretData)
	assert.Equal(t, "$", opts.AfterID)

	deliveries := listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 1)
	assert.Equal(t, "com.octelium.core.v1.Service.created", deliveries[0].eventType)
	assert.Equal(t, "core/v1/Service/svc1", deliveries[0].eventSubject)
	assert.Empty(t, listAllDeliveries(t, tst, other.uid()))

	assert.Equal(t, "6-0", getDBCursor(t, tst))
	assert.Equal(t, "7-0", r.cursor)
	r.flushCursor(tst.ctx)
	assert.Equal(t, "7-0", getDBCursor(t, tst))

	tst.coreC.streams <- newFakeWatchStream(status.Error(codes.Unavailable, "closed"),
		&rmetav1.WatchEvent{Id: "6-0", Event: newCreateEvent(svc1)},
		&rmetav1.WatchEvent{Id: "8-0", Event: newCreateEvent(svc2)},
	)

	require.NotNil(t, r.doRun(tst.ctx))
	assert.Equal(t, "7-0", (<-tst.coreC.opts).AfterID)

	assert.Len(t, listAllDeliveries(t, tst, n.uid()), 2)
	assert.Equal(t, "8-0", getDBCursor(t, tst))

	r2 := newTestReader(tst)
	tst.coreC.streams <- newFakeWatchStream(status.Error(codes.Unavailable, "closed"))
	require.NotNil(t, r2.doRun(tst.ctx))
	assert.Equal(t, "8-0", (<-tst.coreC.opts).AfterID)
}

func TestSourceOutOfRange(t *testing.T) {
	tst := newTestServer(t)
	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", svcFilter()))
	disabledSpec := newWebhookSpec("https://example.com", svcFilter())
	disabledSpec.IsDisabled = true
	disabled := tst.addNotification(t, "n2", disabledSpec)
	other := tst.addNotification(t, "n3", newWebhookSpec("https://example.com",
		fResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "User"})))

	require.Nil(t, tst.srv.withTx(tst.ctx, func(tx *sql.Tx) error {
		return setCursor(tst.ctx, tx, "core/v1/Service", "3-0", tst.clock.get())
	}))

	r := newTestReader(tst)
	tst.coreC.streams <- newFakeWatchStream(status.Error(codes.OutOfRange, "trimmed"))

	require.NotNil(t, r.doRun(tst.ctx))
	assert.Equal(t, "3-0", (<-tst.coreC.opts).AfterID)

	assert.Empty(t, getDBCursor(t, tst))
	assert.Empty(t, r.cursor)

	deliveries := listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 1)

	data := getEventsDroppedData(t, deliveries[0])
	assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_SOURCE_TRIMMED, data.Reason)
	assert.Equal(t, "core/v1", data.SourceRef.ApiVersion)
	assert.Equal(t, "Service", data.SourceRef.Kind)
	assert.Equal(t, n.uid(), data.NotificationRef.Uid)
	assert.Equal(t, "n1", data.NotificationRef.Name)
	assert.Zero(t, data.Count)

	assert.Empty(t, listAllDeliveries(t, tst, disabled.uid()))
	assert.Empty(t, listAllDeliveries(t, tst, other.uid()))

	tst.coreC.streams <- newFakeWatchStream(status.Error(codes.Unavailable, "closed"))
	require.NotNil(t, r.doRun(tst.ctx))
	assert.Equal(t, "$", (<-tst.coreC.opts).AfterID)
}

func TestSourceNotResumable(t *testing.T) {
	tst := newTestServer(t)
	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", svcFilter()))

	require.Nil(t, tst.srv.withTx(tst.ctx, func(tx *sql.Tx) error {
		return setCursor(tst.ctx, tx, "core/v1/Service", "3-0", tst.clock.get())
	}))

	r := newTestReader(tst)
	tst.coreC.streams <- newFakeWatchStream(status.Error(codes.Unavailable, "closed"),
		&rmetav1.WatchEvent{Event: newCreateEvent(newTestService("svc1", nil))},
		&rmetav1.WatchEvent{Event: newCreateEvent(newTestService("svc2", nil))},
	)

	require.NotNil(t, r.doRun(tst.ctx))
	assert.Equal(t, "3-0", (<-tst.coreC.opts).AfterID)
	assert.Empty(t, getDBCursor(t, tst))
	assert.True(t, r.interrupted)

	deliveries := listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 3)
	assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_SOURCE_INTERRUPTED,
		getEventsDroppedData(t, deliveries[2]).Reason)

	tst.coreC.streams <- newFakeWatchStream(status.Error(codes.Unavailable, "closed"),
		&rmetav1.WatchEvent{Event: newCreateEvent(newTestService("svc3", nil))},
	)

	require.NotNil(t, r.doRun(tst.ctx))
	assert.Equal(t, "$", (<-tst.coreC.opts).AfterID)
	assert.Empty(t, getDBCursor(t, tst))

	deliveries = listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 5)
	assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_SOURCE_INTERRUPTED,
		getEventsDroppedData(t, deliveries[1]).Reason)
	assert.Equal(t, "core/v1/Service/svc3", deliveries[0].eventSubject)

	tst.coreC.streams <- newFakeWatchStream(status.Error(codes.Unavailable, "closed"),
		&rmetav1.WatchEvent{Id: "9-0", Event: newCreateEvent(newTestService("svc4", nil))},
	)

	require.NotNil(t, r.doRun(tst.ctx))
	<-tst.coreC.opts
	assert.False(t, r.interrupted)
	assert.Equal(t, "9-0", getDBCursor(t, tst))
	assert.Len(t, listAllDeliveries(t, tst, n.uid()), 7)
}

func TestIngestPayloadModes(t *testing.T) {
	tst := newTestServer(t)
	full := tst.addNotification(t, "full", newWebhookSpec("https://example.com", svcFilter()))
	thinSpec := newWebhookSpec("https://example.com", svcFilter())
	thinSpec.GetWebhook().Payload = &enterprisev1.Notification_Spec_Webhook_Payload{
		Type: &enterprisev1.Notification_Spec_Webhook_Payload_Mode_{
			Mode: enterprisev1.Notification_Spec_Webhook_Payload_THIN,
		},
	}
	thin := tst.addNotification(t, "thin", thinSpec)

	r := newTestReader(tst)
	require.Nil(t, tst.srv.processEvent(tst.ctx, r,
		&rmetav1.WatchEvent{Id: "1-0", Event: newCreateEvent(newTestService("svc1", nil))}))

	fullDeliveries := listAllDeliveries(t, tst, full.uid())
	thinDeliveries := listAllDeliveries(t, tst, thin.uid())
	require.Len(t, fullDeliveries, 1)
	require.Len(t, thinDeliveries, 1)

	assert.Equal(t, fullDeliveries[0].eventID, thinDeliveries[0].eventID)
	assert.NotEqual(t, fullDeliveries[0].id, thinDeliveries[0].id)
	assert.NotNil(t, getPayloadData(t, fullDeliveries[0].payload).Object)
	assert.Nil(t, getPayloadData(t, thinDeliveries[0].payload).Object)
}

func TestIngestFilterErrors(t *testing.T) {
	tst := newTestServer(t)
	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", fAll(svcFilter(), fCondition(&corev1.Condition{
		Type: &corev1.Condition_Match{Match: `ctx.event.type +`},
	}))))

	r := newTestReader(tst)
	require.Nil(t, tst.srv.processEvent(tst.ctx, r,
		&rmetav1.WatchEvent{Id: "1-0", Event: newCreateEvent(newTestService("svc1", nil))}))

	assert.Empty(t, listAllDeliveries(t, tst, n.uid()))
	assert.Equal(t, uint64(1), tst.srv.getFilterErrors(n.uid()))
	assert.Equal(t, "1-0", r.cursor)
	assert.True(t, r.isDirty)
}

func TestIngestSuspended(t *testing.T) {
	tst := newTestServer(t)
	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", svcFilter()))

	require.Nil(t, tst.srv.setStatus(tst.ctx, n.uid(), enterprisev1.Notification_Status_SUSPENDED, "x"))
	require.True(t, tst.srv.getNotification(n.uid()).isSuspended())

	r := newTestReader(tst)
	for i, id := range []string{"1-0", "2-0", "3-0"} {
		tst.clock.add(time.Minute)
		require.Nil(t, tst.srv.processEvent(tst.ctx, r,
			&rmetav1.WatchEvent{Id: id, Event: newCreateEvent(newTestService("svc", nil))}), i)
	}

	assert.Empty(t, listAllDeliveries(t, tst, n.uid()))
	assert.Equal(t, "3-0", getDBCursor(t, tst))

	st, err := getNotificationState(tst.ctx, tst.srv.db, n.uid())
	require.Nil(t, err)
	assert.Equal(t, uint64(3), st.droppedCount)
	assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_SUSPENDED, st.droppedReason)
}

func TestIngestSuspendedReEnabled(t *testing.T) {
	tst := newTestServer(t)
	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", svcFilter()))

	require.Nil(t, tst.srv.setStatus(tst.ctx, n.uid(), enterprisev1.Notification_Status_SUSPENDED, "x"))

	r := newTestReader(tst)
	require.Nil(t, tst.srv.processEvent(tst.ctx, r,
		&rmetav1.WatchEvent{Id: "1-0", Event: newCreateEvent(newTestService("svc", nil))}))

	require.Nil(t, tst.srv.refreshBacklog(tst.ctx))
	assert.Empty(t, listAllDeliveries(t, tst, n.uid()))

	require.Nil(t, tst.srv.setStatus(tst.ctx, n.uid(), enterprisev1.Notification_Status_ACTIVE, ""))
	require.Nil(t, tst.srv.refreshBacklog(tst.ctx))

	deliveries := listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 1)

	data := getEventsDroppedData(t, deliveries[0])
	assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_SUSPENDED, data.Reason)
	assert.Equal(t, uint64(1), data.Count)

	st, err := getNotificationState(tst.ctx, tst.srv.db, n.uid())
	require.Nil(t, err)
	assert.Zero(t, st.droppedCount)
}

func TestIngestBacklog(t *testing.T) {
	tst := newTestServer(t)
	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", svcFilter()))

	tst.srv.backlog[n.uid()] = maxBacklog

	r := newTestReader(tst)
	require.Nil(t, tst.srv.processEvent(tst.ctx, r,
		&rmetav1.WatchEvent{Id: "1-0", Event: newCreateEvent(newTestService("svc", nil))}))
	assert.Empty(t, listAllDeliveries(t, tst, n.uid()))

	st, err := getNotificationState(tst.ctx, tst.srv.db, n.uid())
	require.Nil(t, err)
	assert.Equal(t, uint64(1), st.droppedCount)
	assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_QUEUE_FULL, st.droppedReason)

	require.Nil(t, tst.srv.refreshBacklog(tst.ctx))

	deliveries := listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 1)

	data := getEventsDroppedData(t, deliveries[0])
	assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_QUEUE_FULL, data.Reason)
	assert.Equal(t, uint64(1), data.Count)
	assert.NotNil(t, data.FirstAt)

	st, err = getNotificationState(tst.ctx, tst.srv.db, n.uid())
	require.Nil(t, err)
	assert.Zero(t, st.droppedCount)
	assert.Equal(t, uint64(1), st.totalDropped)

	require.Nil(t, tst.srv.refreshBacklog(tst.ctx))
	assert.Equal(t, 1, tst.srv.backlog[n.uid()])
	assert.Len(t, listAllDeliveries(t, tst, n.uid()), 1)
}

func TestSourceController(t *testing.T) {
	tst := newTestServer(t)
	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", svcFilter()))

	require.Nil(t, tst.srv.withTx(tst.ctx, func(tx *sql.Tx) error {
		if err := setCursor(tst.ctx, tx, "core/v1/Service", "3-0", tst.clock.get()); err != nil {
			return err
		}
		return setCursor(tst.ctx, tx, "core/v1/User", "4-0", tst.clock.get())
	}))

	c := tst.srv.sources
	require.Nil(t, c.reconcile(tst.ctx))

	assert.Len(t, c.readers, 1)
	assert.Contains(t, c.readers, "core/v1/Service")
	assert.Equal(t, "3-0", (<-tst.coreC.opts).AfterID)

	streams, err := listCursorStreams(tst.ctx, tst.srv.db)
	require.Nil(t, err)
	assert.Equal(t, []string{"core/v1/Service"}, streams)

	nPB := cloneNotification(n)
	nPB.Spec.IsDisabled = true
	tst.srv.setNotification(nPB)

	require.Nil(t, c.reconcile(tst.ctx))
	assert.Empty(t, c.readers)
	assert.Empty(t, getDBCursor(t, tst))

	tst.srv.cfg = &clusterConfig{isDisabled: true}
	nPB = cloneNotification(n)
	nPB.Spec.IsDisabled = false
	tst.srv.setNotification(nPB)

	require.Nil(t, c.reconcile(tst.ctx))
	assert.Empty(t, c.readers)

	tst.srv.cfg = &clusterConfig{}
	require.Nil(t, c.reconcile(tst.ctx))
	assert.Len(t, c.readers, 1)
	assert.Equal(t, "$", (<-tst.coreC.opts).AfterID)

	c.stopAll()
	assert.Empty(t, c.readers)
}

func cloneNotification(n *notification) *enterprisev1.Notification {
	ret := proto.CloneOf(n.n)
	ret.Metadata.ResourceVersion = vutils.UUIDv7()
	return ret
}

func TestIngestBacklogRefreshConcurrent(t *testing.T) {
	tst := newTestServer(t)

	for i := range 11 {
		tst.addNotification(t, fmt.Sprintf("n%d", i), newWebhookSpec("https://example.com", svcFilter()))
	}

	r := newTestReader(tst)

	var wg sync.WaitGroup
	wg.Go(func() {
		for range 3 {
			assert.Nil(t, tst.srv.refreshBacklog(tst.ctx))
		}
	})

	for i := range 24 {
		require.Nil(t, tst.srv.processEvent(tst.ctx, r, &rmetav1.WatchEvent{
			Id:    fmt.Sprintf("%d-0", i+1),
			Event: newCreateEvent(newTestService(fmt.Sprintf("svc%d", i), nil)),
		}))
	}

	wg.Wait()

	require.Nil(t, tst.srv.refreshBacklog(tst.ctx))
	for _, n := range tst.srv.getNotifications() {
		tst.srv.mu.RLock()
		assert.Equal(t, 24, tst.srv.backlog[n.uid()])
		tst.srv.mu.RUnlock()
	}
}

func TestIngestDroppedReasons(t *testing.T) {
	tst := newTestServer(t)
	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", svcFilter()))
	r := newTestReader(tst)

	newService := func(name string, at time.Time) *corev1.Service {
		ret := newTestService(name, nil)
		ret.Metadata.ResourceVersion = uuid.NewString()
		ret.Metadata.UpdatedAt = pbutils.Timestamp(at)
		return ret
	}

	tst.srv.mu.Lock()
	tst.srv.backlog[n.uid()] = maxBacklog
	tst.srv.mu.Unlock()

	for i, at := range []time.Time{testBase.Add(2 * time.Minute), testBase, testBase.Add(time.Minute)} {
		require.Nil(t, tst.srv.processEvent(tst.ctx, r, &rmetav1.WatchEvent{
			Id:    fmt.Sprintf("%d-0", i+1),
			Event: newCreateEvent(newService(fmt.Sprintf("svc%d", i), at)),
		}))
	}

	st, err := getNotificationState(tst.ctx, tst.srv.db, n.uid())
	require.Nil(t, err)
	assert.Equal(t, uint64(3), st.droppedCount)
	assert.Equal(t, testBase, st.droppedFirstAt)
	assert.Equal(t, testBase.Add(2*time.Minute), st.droppedLastAt)

	require.Nil(t, tst.srv.setStatus(tst.ctx, n.uid(), enterprisev1.Notification_Status_SUSPENDED, "x"))

	require.Nil(t, tst.srv.processEvent(tst.ctx, r, &rmetav1.WatchEvent{
		Id:    "4-0",
		Event: newCreateEvent(newService("svc3", testBase.Add(3*time.Minute))),
	}))

	deliveries := listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 1)

	data := getEventsDroppedData(t, deliveries[0])
	assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_QUEUE_FULL, data.Reason)
	assert.Equal(t, uint64(3), data.Count)
	assert.Equal(t, testBase, data.FirstAt.AsTime())
	assert.Equal(t, testBase.Add(2*time.Minute), data.LastAt.AsTime())

	st, err = getNotificationState(tst.ctx, tst.srv.db, n.uid())
	require.Nil(t, err)
	assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_SUSPENDED, st.droppedReason)
	assert.Equal(t, uint64(1), st.droppedCount)
	assert.Equal(t, uint64(3), st.totalDropped)
}

func TestSourceGapPersistFailure(t *testing.T) {
	tst := newTestServer(t)
	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", svcFilter()))

	require.Nil(t, tst.srv.withTx(tst.ctx, func(tx *sql.Tx) error {
		return setCursor(tst.ctx, tx, "core/v1/Service", "3-0", tst.clock.get())
	}))

	r := newTestReader(tst)
	r.cursor = "3-0"
	r.isLoaded = true

	_, err := tst.srv.db.ExecContext(tst.ctx, `ALTER TABLE delivery RENAME TO delivery_tmp`)
	require.Nil(t, err)

	err = r.handleOutOfRange(tst.ctx, status.Error(codes.OutOfRange, "trimmed"))
	assert.Contains(t, err.Error(), "Could not record the gap")
	assert.Equal(t, "3-0", r.cursor)
	assert.Equal(t, "3-0", getDBCursor(t, tst))

	_, err = tst.srv.db.ExecContext(tst.ctx, `ALTER TABLE delivery_tmp RENAME TO delivery`)
	require.Nil(t, err)

	tst.coreC.streams <- newFakeWatchStream(status.Error(codes.OutOfRange, "trimmed"))
	require.NotNil(t, r.doRun(tst.ctx))
	assert.Equal(t, "3-0", (<-tst.coreC.opts).AfterID)

	assert.Empty(t, r.cursor)
	assert.Empty(t, getDBCursor(t, tst))

	deliveries := listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 1)
	assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_SOURCE_TRIMMED,
		getEventsDroppedData(t, deliveries[0]).Reason)
}

type fakeDetectionC struct {
	criskv1.DetectionWatchServiceClient
	streams chan *fakeWatchStream
	opts    chan *rmetav1.WatchOptions
}

func (c *fakeDetectionC) WatchDetection(ctx context.Context,
	req *rmetav1.WatchOptions, opts ...grpc.CallOption) (grpc.ServerStreamingClient[rmetav1.WatchEvent], error) {
	c.opts <- proto.CloneOf(req)
	stream := <-c.streams
	stream.ctx = ctx
	return stream, nil
}

func TestSourceDetection(t *testing.T) {
	tst := newTestServer(t)
	detectionC := &fakeDetectionC{
		streams: make(chan *fakeWatchStream, 10),
		opts:    make(chan *rmetav1.WatchOptions, 10),
	}
	tst.srv.detectionC = detectionC

	raised := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", fAll(
		fResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "risk/v1",
			Kind:       "Detection",
			Operations: []enterprisev1.Notification_Spec_Filter_Resource_Operation{
				enterprisev1.Notification_Spec_Filter_Resource_CREATE,
			},
		}),
		fCondition(&corev1.Condition{
			Type: &corev1.Condition_Match{
				Match: `ctx.event.data.object.status.severity in ["HIGH", "CRITICAL"]`,
			},
		}),
	)))
	reviewed := tst.addNotification(t, "n2", newWebhookSpec("https://example.com", fAll(
		fResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "risk/v1", Kind: "Detection"}),
		fChanged("status.triage"),
	)))

	newDetection := func(name string, severity riskv1.Severity) *riskv1.Detection {
		return &riskv1.Detection{
			ApiVersion: "risk/v1",
			Kind:       "Detection",
			Metadata:   testMetadata(name),
			Status: &riskv1.Detection_Status{
				Severity: severity,
				Triage: &riskv1.Detection_Status_Triage{
					Status: riskv1.Detection_Status_Triage_OPEN,
				},
			},
		}
	}

	high := newDetection("high", riskv1.Severity_HIGH)
	highReviewed := proto.CloneOf(high)
	highReviewed.Metadata.ResourceVersion = vutils.UUIDv7()
	highReviewed.Status.Triage.Status = riskv1.Detection_Status_Triage_CLOSED
	highReviewed.Status.Triage.Verdict = riskv1.Detection_Status_Triage_FALSE_POSITIVE

	newReader := func() *sourceReader {
		return &sourceReader{
			s:    tst.srv,
			kind: notificationutils.GetKind("risk/v1", "Detection"),
			done: make(chan struct{}),
		}
	}

	detectionC.streams <- newFakeWatchStream(status.Error(codes.Unavailable, "closed"),
		&rmetav1.WatchEvent{Id: "epoch-5"},
		&rmetav1.WatchEvent{Id: "epoch-6", Event: newCreateEvent(high)},
		&rmetav1.WatchEvent{Id: "epoch-7", Event: newCreateEvent(newDetection("low", riskv1.Severity_LOW))},
		&rmetav1.WatchEvent{Id: "epoch-8", Event: newUpdateEvent(highReviewed, high)},
	)

	require.NotNil(t, newReader().doRun(tst.ctx))
	assert.Equal(t, "$", (<-detectionC.opts).AfterID)

	deliveries := listAllDeliveries(t, tst, raised.uid())
	require.Len(t, deliveries, 1)
	assert.Equal(t, "com.octelium.risk.v1.Detection.created", deliveries[0].eventType)
	assert.Equal(t, "risk/v1/Detection/high", deliveries[0].eventSubject)

	deliveries = listAllDeliveries(t, tst, reviewed.uid())
	require.Len(t, deliveries, 1)
	assert.Equal(t, "com.octelium.risk.v1.Detection.updated", deliveries[0].eventType)

	detectionC.streams <- newFakeWatchStream(status.Error(codes.Unavailable, "closed"),
		&rmetav1.WatchEvent{Id: "epoch-9", Event: newCreateEvent(newDetection("critical", riskv1.Severity_CRITICAL))},
	)
	require.NotNil(t, newReader().doRun(tst.ctx))
	assert.Equal(t, "epoch-8", (<-detectionC.opts).AfterID)
	assert.Len(t, listAllDeliveries(t, tst, raised.uid()), 2)
}
