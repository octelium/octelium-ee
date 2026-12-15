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
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestAPITestNotification(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	api := &srvMain{s: tst.srv}

	spec := newWebhookSpec(rcv.srv.URL, nil)
	spec.IsDisabled = true
	n := tst.addNotification(t, "n1", spec)

	_, err := api.TestNotification(tst.ctx, &enterprisev1.TestNotificationRequest{})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = api.TestNotification(tst.ctx, &enterprisev1.TestNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Name: "unknown"},
	})
	assert.True(t, grpcerr.IsNotFound(err))

	res, err := api.TestNotification(tst.ctx, &enterprisev1.TestNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
	})
	require.Nil(t, err)

	assert.True(t, res.IsTest)
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, res.State)
	assert.Equal(t, uint32(1), res.AttemptCount)
	assert.Equal(t, uint32(http.StatusNoContent), res.LastAttempt.StatusCode)
	assert.Equal(t, n.uid(), res.NotificationRef.Uid)
	require.Len(t, res.Events, 1)
	assert.Equal(t, "com.octelium.enterprise.v1.Notification.test", res.Events[0].Type)
	assert.Equal(t, "enterprise/v1/Notification/n1", res.Events[0].Subject)

	reqs := rcv.getRequests()
	require.Len(t, reqs, 1)
	assert.Equal(t, res.Id, reqs[0].header.Get("Webhook-Id"))

	rcv.setStatus(http.StatusInternalServerError)

	res, err = api.TestNotification(tst.ctx, &enterprisev1.TestNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Uid: n.uid()},
	})
	require.Nil(t, err)
	assert.Equal(t, enterprisev1.NotificationDelivery_FAILED, res.State)
	assert.Nil(t, res.NextAttemptAt)

	assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, tst.enterpriseC.getNotification(n.uid()).Status.State)

	st, err := getNotificationState(tst.ctx, tst.srv.db, n.uid())
	require.Nil(t, err)
	assert.Zero(t, st.consecutiveFailures)

	summary, err := api.GetNotificationSummary(tst.ctx, &enterprisev1.GetNotificationSummaryRequest{
		NotificationRef: &metav1.ObjectReference{Uid: n.uid()},
	})
	require.Nil(t, err)
	assert.Zero(t, summary.TotalSucceeded)
	assert.Zero(t, summary.TotalFailed)
}

func TestAPIDeliveries(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	api := &srvMain{s: tst.srv}

	n := tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))
	other := tst.addNotification(t, "n2", newWebhookSpec(rcv.srv.URL, nil))
	insertTestDelivery(t, tst, other)

	var ids []string
	for range 120 {
		ids = append(ids, insertTestDelivery(t, tst, n).id)
	}

	var listed []string
	cursor := ""
	for {
		res, err := api.ListNotificationDelivery(tst.ctx, &enterprisev1.ListNotificationDeliveryOptions{
			NotificationRef: &metav1.ObjectReference{Name: "n1"},
			Cursor:          cursor,
		})
		require.Nil(t, err)

		for _, d := range res.Items {
			assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, d.State)
			assert.Empty(t, d.Payload)
			assert.NotNil(t, d.NextAttemptAt)
			listed = append(listed, d.Id)
		}

		if res.NextCursor == "" {
			break
		}
		assert.Len(t, res.Items, listDeliveryPageSize)
		cursor = res.NextCursor
	}

	require.Len(t, listed, len(ids))
	for i := range ids {
		assert.Equal(t, ids[len(ids)-1-i], listed[i])
	}

	_, err := api.ListNotificationDelivery(tst.ctx, &enterprisev1.ListNotificationDeliveryOptions{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
		Cursor:          "invalid",
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	d := getStoredDelivery(t, tst, ids[0])
	_, err = tst.srv.attemptDelivery(tst.ctx, n, d)
	require.Nil(t, err)

	rcv.setStatus(http.StatusGone)
	d2 := getStoredDelivery(t, tst, ids[1])
	_, err = tst.srv.attemptDelivery(tst.ctx, n, d2)
	require.Nil(t, err)

	res, err := api.ListNotificationDelivery(tst.ctx, &enterprisev1.ListNotificationDeliveryOptions{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
		States: []enterprisev1.NotificationDelivery_State{
			enterprisev1.NotificationDelivery_SUCCEEDED, enterprisev1.NotificationDelivery_FAILED,
		},
	})
	require.Nil(t, err)
	require.Len(t, res.Items, 2)
	assert.Equal(t, ids[1], res.Items[0].Id)
	assert.Equal(t, enterprisev1.NotificationDelivery_FAILED, res.Items[0].State)
	assert.Equal(t, uint32(http.StatusGone), res.Items[0].LastAttempt.StatusCode)
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, res.Items[1].State)
	assert.Equal(t, uint32(http.StatusNoContent), res.Items[1].LastAttempt.StatusCode)

	full, err := api.GetNotificationDelivery(tst.ctx, &enterprisev1.GetNotificationDeliveryRequest{Id: ids[1]})
	require.Nil(t, err)
	assert.Equal(t, string(d2.payload), full.Payload)
	require.Len(t, full.Attempts, 1)
	assert.Equal(t, "The receiver returned the status code 410", full.Attempts[0].Error)

	_, err = api.GetNotificationDelivery(tst.ctx, &enterprisev1.GetNotificationDeliveryRequest{Id: "msg_unknown"})
	assert.True(t, grpcerr.IsNotFound(err))

	_, err = api.RedeliverNotificationDelivery(tst.ctx, &enterprisev1.RedeliverNotificationDeliveryRequest{Id: ids[2]})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = api.RedeliverNotificationDelivery(tst.ctx, &enterprisev1.RedeliverNotificationDeliveryRequest{Id: "msg_x"})
	assert.True(t, grpcerr.IsNotFound(err))

	rcv.setStatus(http.StatusOK)
	tst.clock.add(time.Minute)

	redelivered, err := api.RedeliverNotificationDelivery(tst.ctx,
		&enterprisev1.RedeliverNotificationDeliveryRequest{Id: ids[1]})
	require.Nil(t, err)
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, redelivered.State)
	assert.Equal(t, tst.clock.get(), redelivered.NextAttemptAt.AsTime())

	_, err = tst.srv.attemptDelivery(tst.ctx, n, getStoredDelivery(t, tst, ids[1]))
	require.Nil(t, err)

	full, err = api.GetNotificationDelivery(tst.ctx, &enterprisev1.GetNotificationDeliveryRequest{Id: ids[1]})
	require.Nil(t, err)
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, full.State)
	require.Len(t, full.Attempts, 2)
	assert.Equal(t, uint32(2), full.Attempts[1].Attempt)

	reqs := rcv.getRequests()
	assert.Equal(t, reqs[len(reqs)-2].body, reqs[len(reqs)-1].body)
	assert.Equal(t, ids[1], reqs[len(reqs)-1].header.Get("Webhook-Id"))
	assert.Equal(t, reqs[len(reqs)-2].header.Get("Webhook-Id"), reqs[len(reqs)-1].header.Get("Webhook-Id"))
	assert.NotEqual(t, reqs[len(reqs)-2].header.Get("Webhook-Timestamp"), reqs[len(reqs)-1].header.Get("Webhook-Timestamp"))

	summary, err := api.GetNotificationSummary(tst.ctx, &enterprisev1.GetNotificationSummaryRequest{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
	})
	require.Nil(t, err)
	assert.Equal(t, uint64(118), summary.TotalPending)
	assert.Equal(t, uint64(2), summary.TotalSucceeded)
	assert.Zero(t, summary.TotalFailed)
	assert.NotNil(t, summary.LastSuccessAt)
	assert.NotNil(t, summary.LastFailureAt)
	assert.Equal(t, "The receiver returned the status code 410", summary.LastError)
	assert.Equal(t, getEndpointID(n.uid()), summary.Verification.EndpointID)
	assert.Equal(t, "https://public.octelium.example.com/.well-known/notifications/jwks", summary.Verification.JwksURL)
}

func TestAPIResume(t *testing.T) {
	tst := newTestServer(t)
	api := &srvMain{s: tst.srv}

	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", svcFilter()))

	_, err := api.ResumeNotification(tst.ctx, &enterprisev1.ResumeNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	require.Nil(t, tst.srv.setStatus(tst.ctx, n.uid(), enterprisev1.Notification_Status_SUSPENDED, "x"))

	require.Nil(t, tst.srv.withTx(tst.ctx, func(tx *sql.Tx) error {
		return saveNotificationState(tst.ctx, tx, &notificationState{
			uid:                 n.uid(),
			consecutiveFailures: 10,
			failingSince:        tst.clock.get().Add(-100 * time.Hour),
		})
	}))

	r := newTestReader(tst)
	for _, id := range []string{"1-0", "2-0"} {
		require.Nil(t, tst.srv.processEvent(tst.ctx, r,
			&rmetav1.WatchEvent{Id: id, Event: newCreateEvent(newTestService("svc", nil))}))
	}

	_, err = api.ResumeNotification(tst.ctx, &enterprisev1.ResumeNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
	})
	require.Nil(t, err)

	assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, tst.enterpriseC.getNotification(n.uid()).Status.State)
	assert.False(t, tst.srv.getNotification(n.uid()).isSuspended())

	deliveries := listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 1)

	data := getEventsDroppedData(t, deliveries[0])
	assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_SUSPENDED, data.Reason)
	assert.Equal(t, uint64(2), data.Count)

	st, err := getNotificationState(tst.ctx, tst.srv.db, n.uid())
	require.Nil(t, err)
	assert.Zero(t, st.consecutiveFailures)
	assert.True(t, st.failingSince.IsZero())
	assert.Zero(t, st.droppedCount)
	assert.Equal(t, uint64(2), st.totalDropped)

	summary, err := api.GetNotificationSummary(tst.ctx, &enterprisev1.GetNotificationSummaryRequest{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
	})
	require.Nil(t, err)
	assert.Equal(t, uint64(2), summary.TotalDropped)
	assert.Equal(t, uint64(1), summary.TotalPending)
}

func TestAPISigningKeysAndEventTypes(t *testing.T) {
	tst := newTestServer(t)
	api := &srvMain{s: tst.srv}

	keys, err := api.ListNotificationSigningKey(tst.ctx, &enterprisev1.ListNotificationSigningKeyRequest{})
	require.Nil(t, err)
	require.Len(t, keys.Items, 1)
	assert.Equal(t, enterprisev1.NotificationSigningKey_PRIMARY, keys.Items[0].State)
	assert.Contains(t, keys.Items[0].PublicKey, "whpk_")
	assert.NotEmpty(t, keys.Items[0].Kid)
	assert.Nil(t, keys.Items[0].RetireAt)
	assert.Equal(t, "https://public.octelium.example.com/.well-known/notifications/jwks", keys.JwksURL)

	types, err := api.ListNotificationEventType(tst.ctx, &enterprisev1.ListNotificationEventTypeRequest{})
	require.Nil(t, err)
	assert.NotEmpty(t, types.Items)
}

func TestDispatchDue(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	n := tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))
	disabledSpec := newWebhookSpec(rcv.srv.URL, nil)
	disabledSpec.IsDisabled = true
	disabled := tst.addNotification(t, "n2", disabledSpec)

	for range 10 {
		insertTestDelivery(t, tst, n)
	}
	insertTestDelivery(t, tst, disabled)

	tst.srv.dispatchDue(tst.ctx)
	tst.srv.dispatchWG.Wait()

	assert.Len(t, rcv.getRequests(), defaultMaxConcurrency)

	for range 3 {
		tst.srv.dispatchDue(tst.ctx)
		tst.srv.dispatchWG.Wait()
	}

	assert.Len(t, rcv.getRequests(), 10)

	for _, d := range listAllDeliveries(t, tst, n.uid()) {
		assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, d.state)
	}

	for _, d := range listAllDeliveries(t, tst, disabled.uid()) {
		assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, d.state)
	}
}

func TestNotificationLifecycle(t *testing.T) {
	tst := newTestServer(t)

	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", nil))
	d := insertTestDelivery(t, tst, n)

	disabledSpec := newWebhookSpec("https://example.com", nil)
	disabledSpec.IsDisabled = true
	disabled := tst.addNotification(t, "n2", disabledSpec)
	dDisabled := insertTestDelivery(t, tst, disabled)

	tst.srv.addFilterError(n.uid())

	tst.enterpriseC.mu.Lock()
	delete(tst.enterpriseC.notifications, n.uid())
	tst.enterpriseC.mu.Unlock()

	require.Nil(t, tst.srv.loadNotifications(tst.ctx))
	assert.Nil(t, tst.srv.getNotification(n.uid()))
	assert.NotNil(t, tst.srv.getNotification(disabled.uid()))
	assert.Zero(t, tst.srv.getFilterErrors(n.uid()))
	assert.Equal(t, enterprisev1.NotificationDelivery_CANCELLED, getStoredDelivery(t, tst, d.id).state)

	require.Nil(t, tst.srv.cleanup(tst.ctx))
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, getStoredDelivery(t, tst, dDisabled.id).state)

	tst.clock.add(disabled.getRetryWindow() + time.Second)
	require.Nil(t, tst.srv.cleanup(tst.ctx))
	assert.Equal(t, enterprisev1.NotificationDelivery_CANCELLED, getStoredDelivery(t, tst, dDisabled.id).state)

	orphan := newDelivery(uuid.NewString(), &eventInfo{id: uuid.NewString(), time: tst.clock.get()},
		[]byte("{}"), false, tst.clock.get())
	require.Nil(t, tst.srv.withTx(tst.ctx, func(tx *sql.Tx) error {
		_, err := insertDelivery(tst.ctx, tx, orphan)
		return err
	}))

	require.Nil(t, tst.srv.cleanup(tst.ctx))
	assert.Equal(t, enterprisev1.NotificationDelivery_CANCELLED, getStoredDelivery(t, tst, orphan.id).state)

	tst.clock.add(retention)
	require.Nil(t, tst.srv.cleanup(tst.ctx))

	_, err := getDelivery(tst.ctx, tst.srv.db, dDisabled.id)
	assert.ErrorIs(t, err, errDeliveryNotFound)

	attempts, err := listAttempts(tst.ctx, tst.srv.db, d.id)
	require.Nil(t, err)
	assert.Empty(t, attempts)

	nPB := proto.CloneOf(disabled.n)
	tst.srv.setNotification(nPB)
	assert.Equal(t, disabled, tst.srv.getNotification(disabled.uid()))
}

func TestAPITestNotificationCallerCancelled(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	api := &srvMain{s: tst.srv}

	tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))

	ctx, cancel := context.WithCancel(tst.ctx)
	defer cancel()

	rcv.setHandler(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		w.WriteHeader(http.StatusNoContent)
	})

	res, err := api.TestNotification(ctx, &enterprisev1.TestNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
	})
	require.Nil(t, err)
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, res.State)
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, getStoredDelivery(t, tst, res.Id).state)
}

func TestFailInterruptedDeliveries(t *testing.T) {
	tst := newTestServer(t)

	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", nil))
	d := insertTestDelivery(t, tst, n)

	info := newSystemEventInfo(n.n, "test", tst.clock.get())
	payload, err := getTestPayload(info, "https://example.com", n.n)
	require.Nil(t, err)

	interrupted := newDelivery(n.uid(), info, payload, true, tst.clock.get())
	interrupted.nextAttemptAt = time.Time{}

	require.Nil(t, tst.srv.withTx(tst.ctx, func(tx *sql.Tx) error {
		if _, err := insertDelivery(tst.ctx, tx, interrupted); err != nil {
			return err
		}
		return failInterruptedDeliveries(tst.ctx, tx, tst.clock.get())
	}))

	assert.Equal(t, enterprisev1.NotificationDelivery_FAILED, getStoredDelivery(t, tst, interrupted.id).state)
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, getStoredDelivery(t, tst, d.id).state)
}

func TestAPIResolveAuthoritative(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	api := &srvMain{s: tst.srv}

	n := &enterprisev1.Notification{
		ApiVersion: "enterprise/v1",
		Kind:       "Notification",
		Metadata:   testMetadata("n1"),
		Spec:       newWebhookSpec(rcv.srv.URL, nil),
		Status: &enterprisev1.Notification_Status{
			State: enterprisev1.Notification_Status_ACTIVE,
		},
	}

	tst.enterpriseC.mu.Lock()
	tst.enterpriseC.notifications[n.Metadata.Uid] = proto.CloneOf(n)
	tst.enterpriseC.mu.Unlock()

	res, err := api.TestNotification(tst.ctx, &enterprisev1.TestNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
	})
	require.Nil(t, err)
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, res.State)
	assert.Len(t, rcv.getRequests(), 1)

	_, err = api.GetNotificationSummary(tst.ctx, &enterprisev1.GetNotificationSummaryRequest{
		NotificationRef: &metav1.ObjectReference{Uid: n.Metadata.Uid},
	})
	require.Nil(t, err)

	_, err = api.TestNotification(tst.ctx, &enterprisev1.TestNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Uid: n.Metadata.Uid, Name: "other"},
	})
	assert.True(t, grpcerr.IsNotFound(err))

	other := tst.addNotification(t, "n2", newWebhookSpec(rcv.srv.URL, nil))
	require.Nil(t, tst.srv.setStatus(tst.ctx, other.uid(), enterprisev1.Notification_Status_SUSPENDED, "x"))

	tst.enterpriseC.mu.Lock()
	delete(tst.enterpriseC.notifications, other.uid())
	tst.enterpriseC.mu.Unlock()

	_, err = api.ResumeNotification(tst.ctx, &enterprisev1.ResumeNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Uid: other.uid()},
	})
	assert.True(t, grpcerr.IsNotFound(err))
}

func TestAPIListDeliveryStates(t *testing.T) {
	tst := newTestServer(t)
	api := &srvMain{s: tst.srv}

	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", nil))
	insertTestDelivery(t, tst, n)

	for _, state := range []enterprisev1.NotificationDelivery_State{
		enterprisev1.NotificationDelivery_STATE_UNKNOWN, 257, 100,
	} {
		_, err := api.ListNotificationDelivery(tst.ctx, &enterprisev1.ListNotificationDeliveryOptions{
			NotificationRef: &metav1.ObjectReference{Uid: n.uid()},
			States:          []enterprisev1.NotificationDelivery_State{state},
		})
		assert.True(t, grpcerr.IsInvalidArg(err), "%d", state)
	}

	res, err := api.ListNotificationDelivery(tst.ctx, &enterprisev1.ListNotificationDeliveryOptions{
		NotificationRef: &metav1.ObjectReference{Uid: n.uid()},
		States:          []enterprisev1.NotificationDelivery_State{enterprisev1.NotificationDelivery_PENDING},
	})
	require.Nil(t, err)
	assert.Len(t, res.Items, 1)
}

func TestLoadNotificationsPaged(t *testing.T) {
	tst := newTestServer(t)

	var uids []string
	for i := range 2*listPageSize + 5 {
		n := &enterprisev1.Notification{
			ApiVersion: "enterprise/v1",
			Kind:       "Notification",
			Metadata:   testMetadata(fmt.Sprintf("n%d", i)),
			Spec:       newWebhookSpec("https://example.com", nil),
			Status:     &enterprisev1.Notification_Status{},
		}
		uids = append(uids, n.Metadata.Uid)

		tst.enterpriseC.mu.Lock()
		tst.enterpriseC.notifications[n.Metadata.Uid] = n
		tst.enterpriseC.mu.Unlock()
	}

	require.Nil(t, tst.srv.loadNotifications(tst.ctx))
	assert.Len(t, tst.srv.getNotifications(), len(uids))

	d := insertTestDelivery(t, tst, tst.srv.getNotification(uids[0]))

	tst.enterpriseC.mu.Lock()
	tst.enterpriseC.listExcluded = map[string]bool{uids[0]: true}
	tst.enterpriseC.mu.Unlock()

	require.Nil(t, tst.srv.loadNotifications(tst.ctx))
	assert.NotNil(t, tst.srv.getNotification(uids[0]))
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, getStoredDelivery(t, tst, d.id).state)

	tst.enterpriseC.mu.Lock()
	delete(tst.enterpriseC.notifications, uids[0])
	tst.enterpriseC.mu.Unlock()

	require.Nil(t, tst.srv.loadNotifications(tst.ctx))
	assert.Nil(t, tst.srv.getNotification(uids[0]))
	assert.Equal(t, enterprisev1.NotificationDelivery_CANCELLED, getStoredDelivery(t, tst, d.id).state)
}

func TestCleanupKeepsPendingDeliveries(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	n := tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))
	pending := insertTestDelivery(t, tst, n)
	done := insertTestDelivery(t, tst, n)

	_, err := tst.srv.attemptDelivery(tst.ctx, n, done)
	require.Nil(t, err)

	tst.clock.add(retention + time.Minute)
	require.Nil(t, tst.srv.cleanup(tst.ctx))

	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, getStoredDelivery(t, tst, pending.id).state)

	_, err = getDelivery(tst.ctx, tst.srv.db, done.id)
	assert.ErrorIs(t, err, errDeliveryNotFound)

	attempts, err := listAttempts(tst.ctx, tst.srv.db, done.id)
	require.Nil(t, err)
	assert.Empty(t, attempts)
}
