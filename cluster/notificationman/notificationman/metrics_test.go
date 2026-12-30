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
	"net/http"
	"testing"

	"github.com/google/uuid"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func getDeliveryCounts(m *metricstest.Reader) map[string]int {
	ret := map[string]int{}
	for _, outcome := range []string{metrics.OutcomeSuccess, metrics.OutcomeFailure, metrics.OutcomeCancelled} {
		if val := m.GetValue(metricsee.NotificationDeliveries.Definition, metrics.AttrOutcome.String(outcome)); val > 0 {
			ret[outcome] = int(val)
		}
	}

	return ret
}

func getDropCount(m *metricstest.Reader, reason string) int {
	return int(m.GetValue(metricsee.NotificationDrops.Definition, metrics.AttrReason.String(reason)))
}

func TestDeliveryMetrics(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	m := metricstest.New(t)

	spec := newWebhookSpec(rcv.srv.URL, nil)
	spec.Delivery = &enterprisev1.Notification_Spec_Delivery{
		Retry: &enterprisev1.Notification_Spec_Delivery_Retry{MaxAttempts: 2},
	}
	n := tst.addNotification(t, "n1", spec)

	attempt := func(d *delivery) {
		t.Helper()
		_, err := tst.srv.attemptDelivery(tst.ctx, n, d)
		require.Nil(t, err)
	}

	attempt(insertTestDelivery(t, tst, n))
	assert.Equal(t, map[string]int{"SUCCESS": 1}, getDeliveryCounts(m))

	rcv.setStatus(http.StatusInternalServerError)
	d := insertTestDelivery(t, tst, n)
	attempt(d)
	assert.Equal(t, map[string]int{"SUCCESS": 1}, getDeliveryCounts(m))
	attempt(d)
	assert.Equal(t, map[string]int{"SUCCESS": 1, "FAILURE": 1}, getDeliveryCounts(m))

	{
		d := insertTestDelivery(t, tst, n)
		_, err := tst.srv.db.ExecContext(tst.ctx, `UPDATE delivery SET is_test = true WHERE id = ?`, d.id)
		require.Nil(t, err)
		d.isTest = true
		attempt(d)
		assert.Equal(t, enterprisev1.NotificationDelivery_FAILED, getStoredDelivery(t, tst, d.id).state)
		assert.Equal(t, map[string]int{"SUCCESS": 1, "FAILURE": 1}, getDeliveryCounts(m))
	}

	{
		ctx, cancel := context.WithCancel(tst.ctx)
		cancel()
		_, err := tst.srv.attemptDelivery(ctx, n, insertTestDelivery(t, tst, n))
		require.NotNil(t, err)
		assert.Equal(t, map[string]int{"SUCCESS": 1, "FAILURE": 1}, getDeliveryCounts(m))
	}

	insertTestDelivery(t, tst, n)
	tst.srv.deleteNotification(tst.ctx, n.uid())
	assert.Equal(t, map[string]int{"SUCCESS": 1, "FAILURE": 1, "CANCELLED": 2}, getDeliveryCounts(m))

	orphan := newDelivery(uuid.NewString(), &eventInfo{id: uuid.NewString(), time: tst.clock.get()},
		[]byte("{}"), false, tst.clock.get())
	require.Nil(t, tst.srv.withTx(tst.ctx, func(tx *sql.Tx) error {
		_, err := insertDelivery(tst.ctx, tx, orphan)
		return err
	}))
	for range 2 {
		require.Nil(t, tst.srv.cleanup(tst.ctx))
		assert.Equal(t, map[string]int{"SUCCESS": 1, "FAILURE": 1, "CANCELLED": 3}, getDeliveryCounts(m))
	}
}

func TestDropMetrics(t *testing.T) {
	tst := newTestServer(t)
	m := metricstest.New(t)

	newSpec := func() *enterprisev1.Notification_Spec {
		return newWebhookSpec("https://example.com", svcFilter())
	}
	full := tst.addNotification(t, "n1", newSpec())
	suspended := tst.addNotification(t, "n2", newSpec())
	tst.addNotification(t, "n3", newSpec())
	invalidPayload := newSpec()
	invalidPayload.GetWebhook().Payload = &enterprisev1.Notification_Spec_Webhook_Payload{
		Type: &enterprisev1.Notification_Spec_Webhook_Payload_Eval{Eval: `"invalid"`},
	}
	tst.addNotification(t, "n4", invalidPayload)

	tst.srv.backlog[full.uid()] = maxBacklog
	require.Nil(t, tst.srv.setStatus(tst.ctx, suspended.uid(), enterprisev1.Notification_Status_SUSPENDED, "x"))

	r := newTestReader(tst)
	for _, id := range []string{"1-0", "2-0"} {
		require.Nil(t, tst.srv.processEvent(tst.ctx, r,
			&rmetav1.WatchEvent{Id: id, Event: newCreateEvent(newTestService("svc", nil))}))
	}
	assert.Equal(t, 2, getDropCount(m, "QUEUE_FULL"))
	assert.Equal(t, 2, getDropCount(m, "SUSPENDED"))
	assert.Equal(t, map[string]int{"FAILURE": 2}, getDeliveryCounts(m))

	require.Nil(t, tst.srv.processEvent(tst.ctx, r,
		&rmetav1.WatchEvent{Id: "3-0", Event: &rmetav1.WatchEvent_Event{}}))
	assert.Equal(t, 4, getDropCount(m, "INVALID_EVENT"))

	tst.coreC.streams <- newFakeWatchStream(status.Error(codes.OutOfRange, "trimmed"))
	require.NotNil(t, r.doRun(tst.ctx))
	assert.Equal(t, 4, getDropCount(m, "SOURCE_TRIMMED"))

	r.cursor = "4-0"
	tst.coreC.streams <- newFakeWatchStream(status.Error(codes.Unavailable, "closed"), &rmetav1.WatchEvent{})
	require.NotNil(t, r.doRun(tst.ctx))
	assert.Equal(t, 4, getDropCount(m, "SOURCE_INTERRUPTED"))
}
