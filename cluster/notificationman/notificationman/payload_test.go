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
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newEvalPayload(exp string) *enterprisev1.Notification_Spec_Webhook_Payload {
	return &enterprisev1.Notification_Spec_Webhook_Payload{
		Type: &enterprisev1.Notification_Spec_Webhook_Payload_Eval{
			Eval: exp,
		},
	}
}

func newEvalSpec(url, exp string) *enterprisev1.Notification_Spec {
	ret := newWebhookSpec(url, svcFilter())
	ret.GetWebhook().Payload = newEvalPayload(exp)

	return ret
}

func setTestPayload(tst *testServer, n *notification, payload *enterprisev1.Notification_Spec_Webhook_Payload) {
	item := cloneNotification(n)
	item.Spec.GetWebhook().Payload = payload

	tst.enterpriseC.mu.Lock()
	tst.enterpriseC.notifications[n.uid()] = item
	tst.enterpriseC.mu.Unlock()
}

func TestEvalPayload(t *testing.T) {
	tst := newTestServer(t)

	svc := newTestService("svc.default", map[string]string{"tier": "critical"})
	ev, err := tst.srv.newResourceEvent(tst.ctx, notificationutils.GetKind("core/v1", "Service"), newCreateEvent(svc))
	require.Nil(t, err)

	input, err := ev.getCELInput()
	require.Nil(t, err)

	for _, tc := range []struct {
		name string
		exp  string
		want string
		err  string
	}{
		{
			name: "fields",
			exp: `{"type": ctx.event.type, "service": {"name": ctx.event.data.object.metadata.name, ` +
				`"port": ctx.event.data.object.spec.port}, "tags": ["octelium", ctx.event.data.object.metadata.labels["tier"]]}`,
			want: `{"type": "com.octelium.core.v1.Service.created", "service": {"name": "svc.default", "port": 8080}, ` +
				`"tags": ["octelium", "critical"]}`,
		},
		{
			name: "multiline with a comment",
			exp:  "{\n  \"text\": ctx.event.subject // subject\n} // end",
			want: `{"text": "core/v1/Service/svc.default"}`,
		},
		{
			name: "omitted field",
			exp:  `{"actor": has(ctx.event.data.actor) ? ctx.event.data.actor.userRef.name : "cluster"}`,
			want: `{"actor": "cluster"}`,
		},
		{
			name: "types",
			exp:  `{"null": null, "bool": true, "double": 1.5, "duration": duration("5s"), "bytes": b"abc"}`,
			want: `{"null": null, "bool": true, "double": 1.5, "duration": "5s", "bytes": "YWJj"}`,
		},
		{name: "empty", exp: `{}`, want: `{}`},
		{name: "missing field", exp: `{"actor": ctx.event.data.actor.userRef.name}`, err: "no such key: actor"},
		{name: "string", exp: `ctx.event.type`, err: "The result must be a map"},
		{name: "list", exp: `[ctx.event]`, err: "The result must be a map"},
		{name: "null", exp: `null`, err: "The result must be a map"},
		{name: "non string key", exp: `{1: "a"}`, err: "unsupported type conversion"},
		{name: "infinity", exp: `{"a": 1.0 / 0.0}`, err: "invalid +Inf value"},
		{name: "invalid", exp: `{"a": }`, err: "Could not compile CEL expression"},
		{
			name: "too large",
			exp: `{"a": cel.bind(a, "` + strings.Repeat("x", 1024) + `", cel.bind(b, a + a + a + a + a + a + a + a, ` +
				`cel.bind(c, b + b + b + b + b + b + b + b, c + c + c + c + c)))}`,
			err: "The result is larger than 262144 bytes",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := tst.srv.evalPayload(tst.ctx, tc.exp, input)
			if tc.err != "" {
				require.NotNil(t, err)
				assert.Contains(t, err.Error(), tc.err)
				return
			}
			require.Nil(t, err)
			assert.JSONEq(t, tc.want, string(res))
		})
	}
}

func TestIngestCustomPayload(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	full := tst.addNotification(t, "full", newWebhookSpec(rcv.srv.URL, svcFilter()))
	custom := tst.addNotification(t, "custom",
		newEvalSpec(rcv.srv.URL, `{"text": "Changed " + ctx.event.data.resourceRef.name, "id": ctx.event.id}`))

	r := newTestReader(tst)
	require.Nil(t, tst.srv.processEvent(tst.ctx, r,
		&rmetav1.WatchEvent{Id: "1-0", Event: newCreateEvent(newTestService("svc1", nil))}))

	fullDeliveries := listAllDeliveries(t, tst, full.uid())
	deliveries := listAllDeliveries(t, tst, custom.uid())
	require.Len(t, fullDeliveries, 1)
	require.Len(t, deliveries, 1)
	d := deliveries[0]

	assert.False(t, fullDeliveries[0].isCustom)
	assert.True(t, d.isCustom)
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, d.state)
	assert.Empty(t, d.err)
	assert.Empty(t, d.event)
	assert.JSONEq(t, `{"text": "Changed svc1", "id": "`+fullDeliveries[0].eventID+`"}`, string(d.payload))
	assert.Equal(t, 1, tst.srv.backlog[custom.uid()])

	rcv.setStatus(http.StatusInternalServerError)
	_, err := tst.srv.attemptDelivery(tst.ctx, custom, d)
	require.Nil(t, err)

	setTestPayload(tst, custom, nil)
	tst.srv.setNotification(tst.enterpriseC.getNotification(custom.uid()))
	custom = tst.srv.getNotification(custom.uid())
	require.Empty(t, custom.getPayloadEval())

	rcv.setStatus(http.StatusOK)
	tst.clock.add(time.Minute)
	_, err = tst.srv.attemptDelivery(tst.ctx, custom, getStoredDelivery(t, tst, d.id))
	require.Nil(t, err)

	reqs := rcv.getRequests()
	require.Len(t, reqs, 2)

	wh, err := standardwebhooks.NewWebhookAsymmetric(getEndpointID(custom.uid()), getTestPublicKeys(tst))
	require.Nil(t, err)

	for _, req := range reqs {
		assert.Equal(t, d.payload, req.body)
		assert.Equal(t, "application/json", req.header.Get("Content-Type"))
		assert.Equal(t, d.id, req.header.Get("Webhook-Id"))
		assert.Nil(t, wh.VerifyIgnoringTimestamp(req.body, req.header))
	}

	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, getStoredDelivery(t, tst, d.id).state)
}

func TestIngestPayloadError(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	api := &srvMain{s: tst.srv}

	const exp = `{"tier": ctx.event.data.object.metadata.labels["tier"]}`

	n := tst.addNotification(t, "n1", newEvalSpec(rcv.srv.URL, exp))
	other := tst.addNotification(t, "n2", newWebhookSpec(rcv.srv.URL, svcFilter()))

	r := newTestReader(tst)
	require.Nil(t, tst.srv.processEvent(tst.ctx, r,
		&rmetav1.WatchEvent{Id: "1-0", Event: newCreateEvent(newTestService("svc1", nil))}))
	require.Nil(t, tst.srv.processEvent(tst.ctx, r,
		&rmetav1.WatchEvent{Id: "2-0", Event: newCreateEvent(newTestService("svc2", map[string]string{"tier": "critical"}))}))

	assert.Equal(t, "2-0", getDBCursor(t, tst))
	assert.Len(t, listAllDeliveries(t, tst, other.uid()), 2)
	assert.Equal(t, 1, tst.srv.backlog[n.uid()])

	deliveries := listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 2)
	assert.JSONEq(t, `{"tier": "critical"}`, string(deliveries[0].payload))

	d := deliveries[1]
	assert.Equal(t, enterprisev1.NotificationDelivery_FAILED, d.state)
	assert.True(t, d.nextAttemptAt.IsZero())
	assert.Equal(t, "svc1", getPayloadData(t, d.event).ResourceRef.Name)

	res, err := api.GetNotificationDelivery(tst.ctx, &enterprisev1.GetNotificationDeliveryRequest{Id: d.id})
	require.Nil(t, err)
	assert.Equal(t, enterprisev1.NotificationDelivery_FAILED, res.State)
	assert.Contains(t, res.Error, "Could not evaluate the payload: no such key")
	assert.Empty(t, res.Payload)
	assert.Empty(t, res.Attempts)
	assert.Nil(t, res.LastAttempt)

	list, err := api.ListNotificationDelivery(tst.ctx, &enterprisev1.ListNotificationDeliveryOptions{
		NotificationRef: &metav1.ObjectReference{Uid: n.uid()},
		States:          []enterprisev1.NotificationDelivery_State{enterprisev1.NotificationDelivery_FAILED},
	})
	require.Nil(t, err)
	require.Len(t, list.Items, 1)
	assert.Equal(t, res.Error, list.Items[0].Error)

	summary, err := api.GetNotificationSummary(tst.ctx, &enterprisev1.GetNotificationSummaryRequest{
		NotificationRef: &metav1.ObjectReference{Uid: n.uid()},
	})
	require.Nil(t, err)
	assert.Equal(t, uint64(1), summary.TotalFailed)
	assert.Equal(t, uint64(1), summary.TotalPending)
	assert.Empty(t, summary.LastError)
	assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, tst.enterpriseC.getNotification(n.uid()).Status.State)

	res, err = api.RedeliverNotificationDelivery(tst.ctx, &enterprisev1.RedeliverNotificationDeliveryRequest{Id: d.id})
	require.Nil(t, err)
	assert.Equal(t, enterprisev1.NotificationDelivery_FAILED, res.State)
	assert.Contains(t, res.Error, "no such key")
	assert.Nil(t, res.NextAttemptAt)
	assert.NotEmpty(t, getStoredDelivery(t, tst, d.id).event)

	setTestPayload(tst, n, newEvalPayload(`{"name": ctx.event.data.resourceRef.name}`))

	res, err = api.RedeliverNotificationDelivery(tst.ctx, &enterprisev1.RedeliverNotificationDeliveryRequest{Id: d.id})
	require.Nil(t, err)
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, res.State)
	assert.Empty(t, res.Error)
	assert.JSONEq(t, `{"name": "svc1"}`, res.Payload)

	stored := getStoredDelivery(t, tst, d.id)
	assert.Empty(t, stored.event)
	assert.True(t, stored.isCustom)

	_, err = tst.srv.attemptDelivery(tst.ctx, tst.srv.getNotification(n.uid()), stored)
	require.Nil(t, err)

	reqs := rcv.getRequests()
	require.Len(t, reqs, 1)
	assert.JSONEq(t, `{"name": "svc1"}`, string(reqs[0].body))
	assert.Equal(t, "application/json", reqs[0].header.Get("Content-Type"))
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, getStoredDelivery(t, tst, d.id).state)
}

func TestReevaluatePayloadMode(t *testing.T) {
	tst := newTestServer(t)

	thinPayload := &enterprisev1.Notification_Spec_Webhook_Payload{
		Type: &enterprisev1.Notification_Spec_Webhook_Payload_Mode_{
			Mode: enterprisev1.Notification_Spec_Webhook_Payload_THIN,
		},
	}

	n := tst.addNotification(t, "n1", newEvalSpec("https://example.com", `{"a": ctx.event.data.unknown}`))
	thinSpec := newWebhookSpec("https://example.com", svcFilter())
	thinSpec.GetWebhook().Payload = thinPayload
	thin := tst.addNotification(t, "thin", thinSpec)
	full := tst.addNotification(t, "full", newWebhookSpec("https://example.com", svcFilter()))

	svc := newTestService("svc1", nil)
	updated := newUpdatedService(svc, func(svc *corev1.Service) {
		svc.Spec.Port = 9090
	})

	r := newTestReader(tst)
	require.Nil(t, tst.srv.processEvent(tst.ctx, r, &rmetav1.WatchEvent{Id: "1-0", Event: newUpdateEvent(updated, svc)}))
	require.Nil(t, r.resetWithGap(tst.ctx, enterprisev1.NotificationEvent_EventsDroppedData_SOURCE_TRIMMED))

	deliveries := listAllDeliveries(t, tst, n.uid())
	thinDeliveries := listAllDeliveries(t, tst, thin.uid())
	fullDeliveries := listAllDeliveries(t, tst, full.uid())
	require.Len(t, deliveries, 2)
	require.Len(t, thinDeliveries, 2)
	require.Len(t, fullDeliveries, 2)

	for _, d := range deliveries {
		assert.Equal(t, enterprisev1.NotificationDelivery_FAILED, d.state)
	}

	for _, tc := range []struct {
		payload *enterprisev1.Notification_Spec_Webhook_Payload
		want    []byte
	}{
		{payload: thinPayload, want: thinDeliveries[1].payload},
		{payload: nil, want: fullDeliveries[1].payload},
	} {
		setTestPayload(tst, n, tc.payload)
		cur, err := tst.srv.resolveNotification(tst.ctx, &metav1.ObjectReference{Uid: n.uid()}, true)
		require.Nil(t, err)

		d := getStoredDelivery(t, tst, deliveries[1].id)
		require.Nil(t, tst.srv.reevaluatePayload(tst.ctx, cur, d))
		assert.JSONEq(t, string(tc.want), string(d.payload))
		assert.False(t, d.isCustom)
		assert.Empty(t, d.err)
		assert.Empty(t, d.event)

		dropped := getStoredDelivery(t, tst, deliveries[0].id)
		require.Nil(t, tst.srv.reevaluatePayload(tst.ctx, cur, dropped))
		assert.Equal(t, enterprisev1.NotificationEvent_EventsDroppedData_SOURCE_TRIMMED,
			getEventsDroppedData(t, dropped).Reason)
	}
}

func TestSystemEventCustomPayload(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	api := &srvMain{s: tst.srv}

	n := tst.addNotification(t, "n1", newEvalSpec(rcv.srv.URL, `{"text": ctx.event.type}`))

	res, err := api.TestNotification(tst.ctx, &enterprisev1.TestNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Uid: n.uid()},
	})
	require.Nil(t, err)
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, res.State)

	reqs := rcv.getRequests()
	require.Len(t, reqs, 1)
	assert.JSONEq(t, `{"text": "com.octelium.enterprise.v1.Notification.test"}`, string(reqs[0].body))
	assert.Equal(t, "application/json", reqs[0].header.Get("Content-Type"))

	r := newTestReader(tst)
	require.Nil(t, r.resetWithGap(tst.ctx, enterprisev1.NotificationEvent_EventsDroppedData_SOURCE_TRIMMED))

	deliveries := listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 2)
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, deliveries[0].state)
	assert.JSONEq(t, `{"text": "com.octelium.enterprise.v1.Notification.events_dropped"}`, string(deliveries[0].payload))

	setTestPayload(tst, n, newEvalPayload(`{"name": ctx.event.data.object.metadata.name}`))

	res, err = api.TestNotification(tst.ctx, &enterprisev1.TestNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Uid: n.uid()},
	})
	require.Nil(t, err)
	assert.True(t, res.IsTest)
	assert.Equal(t, enterprisev1.NotificationDelivery_FAILED, res.State)
	assert.Contains(t, res.Error, "no such key: object")
	assert.Zero(t, res.AttemptCount)
	assert.Nil(t, res.LastAttempt)
	assert.Len(t, rcv.getRequests(), 1)
	assert.Equal(t, enterprisev1.NotificationDelivery_FAILED, getStoredDelivery(t, tst, res.Id).state)
}

func TestPayloadCancelled(t *testing.T) {
	tst := newTestServer(t)
	n := tst.addNotification(t, "n1", newEvalSpec("https://example.com", `{"text": ctx.event.type}`))

	ctx, cancel := context.WithCancel(tst.ctx)
	cancel()

	r := newTestReader(tst)
	require.NotNil(t, tst.srv.processEvent(ctx, r,
		&rmetav1.WatchEvent{Id: "1-0", Event: newCreateEvent(newTestService("svc1", nil))}))

	assert.Empty(t, listAllDeliveries(t, tst, n.uid()))
	assert.Empty(t, r.cursor)
}

func TestRedeliverPayloadErrorNotFound(t *testing.T) {
	tst := newTestServer(t)
	api := &srvMain{s: tst.srv}

	n := tst.addNotification(t, "n1", newEvalSpec("https://example.com", `{"a": ctx.event.data.unknown}`))

	r := newTestReader(tst)
	require.Nil(t, tst.srv.processEvent(tst.ctx, r,
		&rmetav1.WatchEvent{Id: "1-0", Event: newCreateEvent(newTestService("svc1", nil))}))

	deliveries := listAllDeliveries(t, tst, n.uid())
	require.Len(t, deliveries, 1)

	tst.enterpriseC.mu.Lock()
	delete(tst.enterpriseC.notifications, n.uid())
	tst.enterpriseC.mu.Unlock()

	_, err := api.RedeliverNotificationDelivery(tst.ctx,
		&enterprisev1.RedeliverNotificationDeliveryRequest{Id: deliveries[0].id})
	assert.True(t, grpcerr.IsNotFound(err))
}
