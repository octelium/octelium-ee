// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type testReceiver struct {
	srv      *httptest.Server
	mu       sync.Mutex
	requests []*receivedRequest
	handler  func(w http.ResponseWriter, r *http.Request)
}

type receivedRequest struct {
	uri    string
	header http.Header
	body   []byte
}

func newTestReceiver(t *testing.T) *testReceiver {
	ret := &testReceiver{}
	ret.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		ret.mu.Lock()
		ret.requests = append(ret.requests, &receivedRequest{
			uri:    r.URL.RequestURI(),
			header: r.Header.Clone(),
			body:   body,
		})
		handler := ret.handler
		ret.mu.Unlock()

		if handler != nil {
			handler(w, r)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(ret.srv.Close)

	return ret
}

func (r *testReceiver) setHandler(fn func(w http.ResponseWriter, r *http.Request)) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.handler = fn
}

func (r *testReceiver) setStatus(code int, headers ...string) {
	r.setHandler(func(w http.ResponseWriter, req *http.Request) {
		for i := 0; i+1 < len(headers); i += 2 {
			w.Header().Set(headers[i], headers[i+1])
		}
		w.WriteHeader(code)
		w.Write([]byte(strings.Repeat("x", 5000)))
	})
}

func (r *testReceiver) getRequests() []*receivedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]*receivedRequest{}, r.requests...)
}

func insertTestDelivery(t *testing.T, tst *testServer, n *notification) *delivery {
	t.Helper()

	info := newSystemEventInfo(n.n, "test", tst.clock.get())
	payload, err := getTestPayload(info, "https://example.com", n.n)
	require.Nil(t, err)

	d := newDelivery(n.uid(), info, payload, false, tst.clock.get())
	require.Nil(t, tst.srv.withTx(tst.ctx, func(tx *sql.Tx) error {
		_, err := insertDelivery(tst.ctx, tx, d)
		return err
	}))

	return d
}

func getStoredDelivery(t *testing.T, tst *testServer, id string) *delivery {
	t.Helper()

	ret, err := getDelivery(tst.ctx, tst.srv.db, id)
	require.Nil(t, err)

	return ret
}

func getTestPublicKeys(tst *testServer) []string {
	var ret []string
	for _, k := range tst.srv.keys.list(tst.clock.get()) {
		ret = append(ret, k.PublicKey)
	}

	return ret
}

func TestDeliveryRequest(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	tst.enterpriseC.setSecretValue("bearer-token", "tok-1")
	tst.enterpriseC.setSecretValue("hmac-1", tstVectorHMAC)

	spec := newWebhookSpec(rcv.srv.URL+"/hook", nil)
	spec.GetWebhook().Headers = []*enterprisev1.Notification_Spec_Webhook_Header{
		{Key: "X-Custom", Value: "v1"},
		{Key: "Webhook-Id", Value: "spoofed"},
	}
	spec.GetWebhook().Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
		Type: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer_{
			Bearer: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer{
				Type: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer_FromSecret{FromSecret: "bearer-token"},
			},
		},
	}
	spec.GetWebhook().Signature = &enterprisev1.Notification_Spec_Webhook_Signature{
		Hmac: &enterprisev1.Notification_Spec_Webhook_Signature_HMAC{
			Secret: &enterprisev1.Notification_Spec_SecretRef{
				Type: &enterprisev1.Notification_Spec_SecretRef_FromSecret{FromSecret: "hmac-1"},
			},
		},
	}

	n := tst.addNotification(t, "n1", spec)

	d := insertTestDelivery(t, tst, n)

	a, err := tst.srv.attemptDelivery(tst.ctx, n, d)
	require.Nil(t, err)
	assert.Equal(t, http.StatusNoContent, a.statusCode)
	assert.Empty(t, a.err)

	reqs := rcv.getRequests()
	require.Len(t, reqs, 1)
	req := reqs[0]

	assert.Equal(t, d.payload, req.body)
	assert.Equal(t, "application/cloudevents+json; charset=utf-8", req.header.Get("Content-Type"))
	assert.Equal(t, "Octelium-Notification/1.0", req.header.Get("User-Agent"))
	assert.Equal(t, d.id, req.header.Get("Webhook-Id"))
	assert.Equal(t, "v1", req.header.Get("X-Custom"))
	assert.Equal(t, "Bearer tok-1", req.header.Get("Authorization"))

	wh, err := standardwebhooks.NewWebhookAsymmetric(getEndpointID(n.uid()), getTestPublicKeys(tst))
	require.Nil(t, err)
	assert.Nil(t, wh.VerifyIgnoringTimestamp(req.body, req.header))
	assert.Equal(t, strconv.FormatInt(tst.clock.get().Unix(), 10), req.header.Get("Webhook-Timestamp"))

	whHMAC, err := standardwebhooks.NewWebhook(tstVectorHMAC)
	require.Nil(t, err)
	assert.Nil(t, whHMAC.VerifyIgnoringTimestamp(req.body, req.header))

	stored := getStoredDelivery(t, tst, d.id)
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, stored.state)
	assert.Equal(t, uint32(1), stored.attemptCount)

	st, err := getNotificationState(tst.ctx, tst.srv.db, n.uid())
	require.Nil(t, err)
	assert.Equal(t, tst.clock.get(), st.lastSuccessAt)

	t.Run("basic and custom auth", func(t *testing.T) {
		tst.enterpriseC.setSecretValue("pass", "p@ss")

		n.n.Spec.GetWebhook().Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
			Type: &enterprisev1.Notification_Spec_Webhook_Auth_Basic_{
				Basic: &enterprisev1.Notification_Spec_Webhook_Auth_Basic{
					Username: "usr",
					Password: &enterprisev1.Notification_Spec_Webhook_Auth_Basic_Password{
						Type: &enterprisev1.Notification_Spec_Webhook_Auth_Basic_Password_FromSecret{FromSecret: "pass"},
					},
				},
			},
		}

		_, err := tst.srv.attemptDelivery(tst.ctx, n, insertTestDelivery(t, tst, n))
		require.Nil(t, err)

		reqs := rcv.getRequests()
		assert.Equal(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("usr:p@ss")),
			reqs[len(reqs)-1].header.Get("Authorization"))

		n.n.Spec.GetWebhook().Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
			Type: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_{
				Custom: &enterprisev1.Notification_Spec_Webhook_Auth_Custom{
					Header: "X-Api-Key",
					Value: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_Value{
						Type: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_Value_FromSecret{FromSecret: "pass"},
					},
				},
			},
		}

		_, err = tst.srv.attemptDelivery(tst.ctx, n, insertTestDelivery(t, tst, n))
		require.Nil(t, err)

		reqs = rcv.getRequests()
		assert.Equal(t, "p@ss", reqs[len(reqs)-1].header.Get("X-Api-Key"))
		assert.Empty(t, reqs[len(reqs)-1].header.Get("Authorization"))
	})
}

func TestDeliveryCoSign(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	n := tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))

	tst.clock.add(180 * 24 * time.Hour)
	require.Nil(t, tst.srv.keys.reconcile(tst.ctx))
	require.Len(t, tst.srv.keys.getSigners(tst.clock.get()), 1)

	tst.clock.add(31 * 24 * time.Hour)
	require.Nil(t, tst.srv.keys.reconcile(tst.ctx))
	require.Len(t, tst.srv.keys.getSigners(tst.clock.get()), 2)

	_, err := tst.srv.attemptDelivery(tst.ctx, n, insertTestDelivery(t, tst, n))
	require.Nil(t, err)

	req := rcv.getRequests()[0]
	signatures := strings.Fields(req.header.Get("Webhook-Signature"))
	require.Len(t, signatures, 2)

	keys := tst.srv.keys.list(tst.clock.get())
	require.Len(t, keys, 2)

	ts := tst.clock.get().Unix()
	for i, k := range keys {
		pub, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(k.PublicKey, "whpk_"))
		require.Nil(t, err)

		sig, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(signatures[1-i], "v2a,"))
		require.Nil(t, err)

		assert.True(t, ed25519.Verify(pub,
			getV2aDigest(getEndpointID(n.uid()), req.header.Get("Webhook-Id"), ts, req.body), sig))
	}
}

func TestDeliveryResults(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		headers     []string
		wantState   enterprisev1.NotificationDelivery_State
		wantNotif   enterprisev1.Notification_Status_State
		minNext     time.Duration
		maxNext     time.Duration
		hasResponse bool
	}{
		{
			name: "200", status: http.StatusOK,
			wantState: enterprisev1.NotificationDelivery_SUCCEEDED, wantNotif: enterprisev1.Notification_Status_ACTIVE,
			hasResponse: true,
		},
		{
			name: "500", status: http.StatusInternalServerError,
			wantState: enterprisev1.NotificationDelivery_PENDING, wantNotif: enterprisev1.Notification_Status_ACTIVE,
			minNext: 4500 * time.Millisecond, maxNext: 5500 * time.Millisecond, hasResponse: true,
		},
		{
			name: "302 not followed", status: http.StatusFound, headers: []string{"Location", "https://example.com"},
			wantState: enterprisev1.NotificationDelivery_PENDING, wantNotif: enterprisev1.Notification_Status_ACTIVE,
			minNext: 4500 * time.Millisecond, maxNext: 5500 * time.Millisecond, hasResponse: true,
		},
		{
			name: "410", status: http.StatusGone,
			wantState: enterprisev1.NotificationDelivery_FAILED, wantNotif: enterprisev1.Notification_Status_SUSPENDED,
			hasResponse: true,
		},
		{
			name: "429 with Retry-After", status: http.StatusTooManyRequests, headers: []string{"Retry-After", "120"},
			wantState: enterprisev1.NotificationDelivery_PENDING, wantNotif: enterprisev1.Notification_Status_ACTIVE,
			minNext: 120 * time.Second, maxNext: 120 * time.Second, hasResponse: true,
		},
		{
			name: "503 with a past Retry-After", status: http.StatusServiceUnavailable, headers: []string{"Retry-After", "1"},
			wantState: enterprisev1.NotificationDelivery_PENDING, wantNotif: enterprisev1.Notification_Status_ACTIVE,
			minNext: 4500 * time.Millisecond, maxNext: 5500 * time.Millisecond, hasResponse: true,
		},
		{
			name: "429 with Retry-After beyond the retry window", status: http.StatusTooManyRequests,
			headers:   []string{"Retry-After", "172800"},
			wantState: enterprisev1.NotificationDelivery_FAILED, wantNotif: enterprisev1.Notification_Status_ACTIVE,
			hasResponse: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tst := newTestServer(t)
			rcv := newTestReceiver(t)
			rcv.setStatus(tc.status, tc.headers...)

			spec := newWebhookSpec(rcv.srv.URL, nil)
			spec.Delivery = &enterprisev1.Notification_Spec_Delivery{
				Retry: &enterprisev1.Notification_Spec_Delivery_Retry{MaxAttempts: 3},
			}
			n := tst.addNotification(t, "n1", spec)
			d := insertTestDelivery(t, tst, n)

			a, err := tst.srv.attemptDelivery(tst.ctx, n, d)
			require.Nil(t, err)
			assert.Equal(t, tc.status, a.statusCode)

			if tc.hasResponse {
				assert.Len(t, a.responseBody, maxResponseBody)
			}

			stored := getStoredDelivery(t, tst, d.id)
			assert.Equal(t, tc.wantState, stored.state)

			if tc.wantState == enterprisev1.NotificationDelivery_PENDING {
				next := stored.nextAttemptAt.Sub(tst.clock.get())
				assert.GreaterOrEqual(t, next, tc.minNext)
				assert.LessOrEqual(t, next, tc.maxNext)
			} else {
				assert.True(t, stored.nextAttemptAt.IsZero())
			}

			assert.Equal(t, tc.wantNotif, tst.enterpriseC.getNotification(n.uid()).Status.State)
		})
	}
}

func TestDeliveryRetries(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	rcv.setStatus(http.StatusInternalServerError)

	spec := newWebhookSpec(rcv.srv.URL, nil)
	n := tst.addNotification(t, "n1", spec)

	d := insertTestDelivery(t, tst, n)

	for i := range 4 {
		_, err := tst.srv.attemptDelivery(tst.ctx, n, getStoredDelivery(t, tst, d.id))
		require.Nil(t, err)
		assert.Equal(t, enterprisev1.Notification_Status_ACTIVE,
			tst.enterpriseC.getNotification(n.uid()).Status.State, "attempt %d", i+1)
		tst.clock.add(time.Minute)
	}

	_, err := tst.srv.attemptDelivery(tst.ctx, n, getStoredDelivery(t, tst, d.id))
	require.Nil(t, err)

	nPB := tst.enterpriseC.getNotification(n.uid())
	assert.Equal(t, enterprisev1.Notification_Status_FAILING, nPB.Status.State)
	assert.Contains(t, nPB.Status.Message, "500")
	updates := tst.enterpriseC.updates

	stored := getStoredDelivery(t, tst, d.id)
	assert.Equal(t, uint32(5), stored.attemptCount)
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, stored.state)

	n = tst.srv.getNotification(n.uid())

	_, err = tst.srv.attemptDelivery(tst.ctx, n, getStoredDelivery(t, tst, d.id))
	require.Nil(t, err)
	assert.Equal(t, updates, tst.enterpriseC.updates)

	attempts, err := listAttempts(tst.ctx, tst.srv.db, d.id)
	require.Nil(t, err)
	require.Len(t, attempts, 6)
	for i, a := range attempts {
		assert.Equal(t, uint32(i+1), a.attempt)
		assert.Equal(t, http.StatusInternalServerError, a.statusCode)
	}

	rcv.setStatus(http.StatusOK)
	_, err = tst.srv.attemptDelivery(tst.ctx, n, insertTestDelivery(t, tst, n))
	require.Nil(t, err)
	assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, tst.enterpriseC.getNotification(n.uid()).Status.State)

	n = tst.srv.getNotification(n.uid())
	rcv.setStatus(http.StatusInternalServerError)

	stored = getStoredDelivery(t, tst, d.id)
	for stored.state == enterprisev1.NotificationDelivery_PENDING {
		_, err = tst.srv.attemptDelivery(tst.ctx, n, stored)
		require.Nil(t, err)
		stored = getStoredDelivery(t, tst, d.id)
	}

	assert.Equal(t, enterprisev1.NotificationDelivery_FAILED, stored.state)
	assert.Equal(t, uint32(defaultMaxAttempts), stored.attemptCount)
}

func TestDeliverySuspendAfterFailures(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	rcv.setStatus(http.StatusBadGateway)

	n := tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))

	for range 3 {
		_, err := tst.srv.attemptDelivery(tst.ctx, tst.srv.getNotification(n.uid()), insertTestDelivery(t, tst, n))
		require.Nil(t, err)
		tst.clock.add(24 * time.Hour)
	}

	assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, tst.enterpriseC.getNotification(n.uid()).Status.State)

	_, err := tst.srv.attemptDelivery(tst.ctx, tst.srv.getNotification(n.uid()), insertTestDelivery(t, tst, n))
	require.Nil(t, err)

	nPB := tst.enterpriseC.getNotification(n.uid())
	assert.Equal(t, enterprisev1.Notification_Status_SUSPENDED, nPB.Status.State)
	assert.Equal(t, "No successful attempt for 72 hours", nPB.Status.Message)
	assert.True(t, tst.srv.getNotification(n.uid()).isSuspended())
}

func TestDeliveryFailureStreakAfterReEnable(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	rcv.setStatus(http.StatusBadGateway)

	n := tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))

	for range failingThreshold {
		_, err := tst.srv.attemptDelivery(tst.ctx, tst.srv.getNotification(n.uid()), insertTestDelivery(t, tst, n))
		require.Nil(t, err)
	}

	assert.Equal(t, enterprisev1.Notification_Status_FAILING, tst.enterpriseC.getNotification(n.uid()).Status.State)

	tst.clock.add(suspendAfter + time.Hour)

	nPB := tst.enterpriseC.getNotification(n.uid())
	nPB.Status.State = enterprisev1.Notification_Status_ACTIVE
	nPB.Status.StateUpdatedAt = pbutils.Timestamp(tst.clock.get())
	nPB, err := tst.enterpriseC.UpdateNotification(tst.ctx, nPB)
	require.Nil(t, err)
	tst.srv.setNotification(nPB)

	tst.clock.add(time.Minute)

	_, err = tst.srv.attemptDelivery(tst.ctx, tst.srv.getNotification(n.uid()), insertTestDelivery(t, tst, n))
	require.Nil(t, err)

	assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, tst.enterpriseC.getNotification(n.uid()).Status.State)

	st, err := getNotificationState(tst.ctx, tst.srv.db, n.uid())
	require.Nil(t, err)
	assert.Equal(t, uint32(1), st.consecutiveFailures)
	assert.True(t, st.failingSince.Equal(tst.clock.get()))

	tst.clock.add(suspendAfter)

	_, err = tst.srv.attemptDelivery(tst.ctx, tst.srv.getNotification(n.uid()), insertTestDelivery(t, tst, n))
	require.Nil(t, err)

	assert.Equal(t, enterprisev1.Notification_Status_SUSPENDED, tst.enterpriseC.getNotification(n.uid()).Status.State)
}

func TestDeliveryConfigError(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	spec := newWebhookSpec(rcv.srv.URL, nil)
	spec.GetWebhook().Signature = &enterprisev1.Notification_Spec_Webhook_Signature{
		Hmac: &enterprisev1.Notification_Spec_Webhook_Signature_HMAC{
			Secret: &enterprisev1.Notification_Spec_SecretRef{
				Type: &enterprisev1.Notification_Spec_SecretRef_FromSecret{FromSecret: "missing"},
			},
		},
	}

	n := tst.addNotification(t, "n1", spec)
	d := insertTestDelivery(t, tst, n)

	a, err := tst.srv.attemptDelivery(tst.ctx, n, d)
	require.Nil(t, err)
	assert.Contains(t, a.err, "missing")
	assert.Empty(t, rcv.getRequests())

	nPB := tst.enterpriseC.getNotification(n.uid())
	assert.Equal(t, enterprisev1.Notification_Status_ERROR, nPB.Status.State)
	assert.Contains(t, nPB.Status.Message, "missing")
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, getStoredDelivery(t, tst, d.id).state)

	tst.enterpriseC.setSecretValue("missing", "whsec_invalid")
	tst.clock.add(secretCacheTTL + time.Second)

	a, err = tst.srv.attemptDelivery(tst.ctx, tst.srv.getNotification(n.uid()), getStoredDelivery(t, tst, d.id))
	require.Nil(t, err)
	assert.Contains(t, a.err, "Invalid HMAC secret")

	tst.enterpriseC.setSecretValue("missing", tstVectorHMAC)
	tst.clock.add(secretCacheTTL + time.Second)

	a, err = tst.srv.attemptDelivery(tst.ctx, tst.srv.getNotification(n.uid()), getStoredDelivery(t, tst, d.id))
	require.Nil(t, err)
	assert.Empty(t, a.err)
	assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, tst.enterpriseC.getNotification(n.uid()).Status.State)
}

func newSecretEndpoint(name string) *enterprisev1.Notification_Spec_Webhook_Endpoint {
	return &enterprisev1.Notification_Spec_Webhook_Endpoint{
		Type: &enterprisev1.Notification_Spec_Webhook_Endpoint_FromSecret{FromSecret: name},
	}
}

func TestDeliveryEndpointSecret(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	spec := newWebhookSpec("", nil)
	spec.GetWebhook().Endpoint = newSecretEndpoint("hook-url")
	n := tst.addNotification(t, "n1", spec)
	d := insertTestDelivery(t, tst, n)

	attempt := func() *attemptRecord {
		tst.clock.add(secretCacheTTL + time.Second)
		a, err := tst.srv.attemptDelivery(tst.ctx, tst.srv.getNotification(n.uid()), getStoredDelivery(t, tst, d.id))
		require.Nil(t, err)
		return a
	}

	a := attempt()
	assert.Equal(t, "The Secret hook-url does not exist", a.err)
	assert.Equal(t, enterprisev1.Notification_Status_ERROR, tst.enterpriseC.getNotification(n.uid()).Status.State)

	for _, value := range []string{
		"", "hook-token", "ftp://example.com/hook-token", "https://user:hook-token@example.com",
		"https://example.com:x/hook-token", "https://example.com/\nhook-token",
	} {
		tst.enterpriseC.setSecretValue("hook-url", value)
		a = attempt()
		assert.Contains(t, a.err, "Invalid Secret hook-url: ", value)
		assert.NotContains(t, a.err, "hook-token", value)
		assert.Zero(t, a.statusCode)

		st := tst.enterpriseC.getNotification(n.uid()).Status
		assert.Equal(t, enterprisev1.Notification_Status_ERROR, st.State)
		assert.NotContains(t, st.Message, "hook-token")
	}
	assert.Empty(t, rcv.getRequests())

	tst.enterpriseC.setSecretValue("hook-url", rcv.srv.URL+"/services/T1/hook-token?a=b\n")
	a = attempt()
	assert.Empty(t, a.err)
	assert.Equal(t, http.StatusNoContent, a.statusCode)
	require.Len(t, rcv.getRequests(), 1)
	assert.Equal(t, "/services/T1/hook-token?a=b", rcv.getRequests()[0].uri)
	assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, tst.enterpriseC.getNotification(n.uid()).Status.State)

	d = insertTestDelivery(t, tst, n)
	tst.enterpriseC.setSecretValue("hook-url", rcv.srv.URL+"/services/T1/rotated")
	a = attempt()
	assert.Empty(t, a.err)
	require.Len(t, rcv.getRequests(), 2)
	assert.Equal(t, "/services/T1/rotated", rcv.getRequests()[1].uri)
}

func TestDeliveryEndpointNotSet(t *testing.T) {
	tst := newTestServer(t)

	for i, endpoint := range []*enterprisev1.Notification_Spec_Webhook_Endpoint{
		nil, {},
	} {
		spec := newWebhookSpec("", nil)
		spec.GetWebhook().Endpoint = endpoint
		n := tst.addNotification(t, fmt.Sprintf("n%d", i), spec)

		a, err := tst.srv.attemptDelivery(tst.ctx, n, insertTestDelivery(t, tst, n))
		require.Nil(t, err)
		assert.Equal(t, "The webhook endpoint is not set", a.err)
		assert.Equal(t, enterprisev1.Notification_Status_ERROR, tst.enterpriseC.getNotification(n.uid()).Status.State)
	}
}

func TestDeliveryErrorOmitsURL(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	rcv.srv.Close()

	u := rcv.srv.URL + "/services/T1/hook-token"
	tst.enterpriseC.setSecretValue("hook-url", u)

	secretSpec := newWebhookSpec("", nil)
	secretSpec.GetWebhook().Endpoint = newSecretEndpoint("hook-url")

	for name, spec := range map[string]*enterprisev1.Notification_Spec{
		"url":    newWebhookSpec(u, nil),
		"secret": secretSpec,
	} {
		n := tst.addNotification(t, name, spec)
		d := insertTestDelivery(t, tst, n)

		for range failingThreshold {
			a, err := tst.srv.attemptDelivery(tst.ctx, tst.srv.getNotification(n.uid()), getStoredDelivery(t, tst, d.id))
			require.Nil(t, err)
			assert.Contains(t, a.err, "connection refused")
			assert.NotContains(t, a.err, "hook-token")
		}

		st, err := getNotificationState(tst.ctx, tst.srv.db, n.uid())
		require.Nil(t, err)
		assert.NotContains(t, st.lastError, "hook-token")

		status := tst.enterpriseC.getNotification(n.uid()).Status
		assert.Equal(t, enterprisev1.Notification_Status_FAILING, status.State)
		assert.Contains(t, status.Message, "connection refused")
		assert.NotContains(t, status.Message, "hook-token")
	}
}

func TestDeliveryEndpointSecretScheme(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	spec := newWebhookSpec("", nil)
	spec.GetWebhook().Endpoint = newSecretEndpoint("hook-url")
	n := tst.addNotification(t, "n1", spec)

	getClient := func(value string) *http.Client {
		tst.enterpriseC.setSecretValue("hook-url", value)
		tst.clock.add(secretCacheTTL + time.Second)

		req, err := tst.srv.newRequest(tst.ctx, n, insertTestDelivery(t, tst, n), tst.clock.get())
		require.Nil(t, err)
		assert.Equal(t, value, req.URL.String())

		ret, err := tst.srv.clients.get(n, req.URL.Scheme)
		require.Nil(t, err)
		return ret
	}

	httpsClient := getClient("https://example.com/hook")
	assert.Same(t, httpsClient, getClient("https://example.com/other"))

	httpClient := getClient(rcv.srv.URL)
	assert.NotSame(t, httpsClient, httpClient)
	assert.Same(t, httpClient, getClient(rcv.srv.URL+"/other"))
	assert.NotSame(t, httpClient, getClient("https://example.com/hook"))
}

func TestDeliveryTimeout(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	done := make(chan struct{})
	defer close(done)

	rcv.setHandler(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	})

	spec := newWebhookSpec(rcv.srv.URL, nil)
	spec.Delivery = &enterprisev1.Notification_Spec_Delivery{
		Timeout: &metav1.Duration{
			Type: &metav1.Duration_Milliseconds{Milliseconds: 200},
		},
	}

	n := tst.addNotification(t, "n1", spec)
	d := insertTestDelivery(t, tst, n)

	startedAt := time.Now()
	a, err := tst.srv.attemptDelivery(tst.ctx, n, d)
	require.Nil(t, err)
	assert.Less(t, time.Since(startedAt), 3*time.Second)
	assert.NotEmpty(t, a.err)
	assert.Zero(t, a.statusCode)
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, getStoredDelivery(t, tst, d.id).state)
}

func TestParseRetryAfter(t *testing.T) {
	now := testBase

	assert.Equal(t, 120*time.Second, parseRetryAfter("120", now))
	assert.Equal(t, time.Duration(0), parseRetryAfter("", now))
	assert.Equal(t, time.Duration(0), parseRetryAfter("-1", now))
	assert.Equal(t, time.Duration(0), parseRetryAfter("invalid", now))
	assert.Equal(t, 48*time.Hour, parseRetryAfter("999999999", now))
	assert.Equal(t, 90*time.Second, parseRetryAfter(now.Add(90*time.Second).Format(http.TimeFormat), now))
	assert.Equal(t, time.Duration(0), parseRetryAfter(now.Add(-90*time.Second).Format(http.TimeFormat), now))
}

func TestGetRetryDelay(t *testing.T) {
	for i, delay := range retrySchedule {
		for range 20 {
			ret := getRetryDelay(uint32(i + 1))
			assert.GreaterOrEqual(t, ret, delay-delay/10)
			assert.LessOrEqual(t, ret, delay+delay/10)
		}
	}

	assert.LessOrEqual(t, getRetryDelay(100), 24*time.Hour+24*time.Hour/10)
}

func TestAcquireDelivery(t *testing.T) {
	tst := newTestServer(t)

	spec := newWebhookSpec("https://example.com", nil)
	spec.Delivery = &enterprisev1.Notification_Spec_Delivery{MaxConcurrentRequests: 2}
	n := tst.addNotification(t, "n1", spec)

	assert.True(t, tst.srv.acquireDelivery(n, "d1"))
	assert.False(t, tst.srv.acquireDelivery(n, "d1"))
	assert.True(t, tst.srv.acquireDelivery(n, "d2"))
	assert.False(t, tst.srv.acquireDelivery(n, "d3"))

	tst.srv.releaseDelivery(n.uid(), "d1")
	assert.True(t, tst.srv.acquireDelivery(n, "d3"))

	tst.srv.releaseDelivery(n.uid(), "d2")
	tst.srv.releaseDelivery(n.uid(), "d3")
	assert.Empty(t, tst.srv.inflight)
	assert.Empty(t, tst.srv.inflightNum)
	assert.Empty(t, tst.srv.dispatchSem)
}

func TestDispatchStaleSelection(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	n := tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))
	d := insertTestDelivery(t, tst, n)

	stale, err := listDueDeliveries(tst.ctx, tst.srv.db, tst.clock.get(),
		[]string{n.uid()}, maxDispatchPerNotification, dispatchBatchSize)
	require.Nil(t, err)
	require.Len(t, stale, 1)
	assert.Empty(t, stale[0].payload)

	old := getStoredDelivery(t, tst, d.id)

	_, err = tst.srv.attemptDelivery(tst.ctx, n, getStoredDelivery(t, tst, d.id))
	require.Nil(t, err)

	tst.srv.dispatchDelivery(tst.ctx, n, stale[0])
	assert.Len(t, rcv.getRequests(), 1)

	rcv.setStatus(http.StatusInternalServerError)
	_, err = tst.srv.attemptDelivery(tst.ctx, n, old)
	require.Nil(t, err)

	stored := getStoredDelivery(t, tst, d.id)
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, stored.state)
	assert.Equal(t, uint32(1), stored.attemptCount)

	attempts, err := listAttempts(tst.ctx, tst.srv.db, d.id)
	require.Nil(t, err)
	assert.Len(t, attempts, 1)

	st, err := getNotificationState(tst.ctx, tst.srv.db, n.uid())
	require.Nil(t, err)
	assert.Zero(t, st.consecutiveFailures)
}

func TestDispatchFairness(t *testing.T) {
	tst := newTestServer(t)
	slow := newTestReceiver(t)
	fast := newTestReceiver(t)

	release := make(chan struct{})
	slow.setHandler(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.WriteHeader(http.StatusNoContent)
	})

	slowSpec := newWebhookSpec(slow.srv.URL, nil)
	slowSpec.Delivery = &enterprisev1.Notification_Spec_Delivery{MaxConcurrentRequests: 1}
	nSlow := tst.addNotification(t, "slow", slowSpec)
	nFast := tst.addNotification(t, "fast", newWebhookSpec(fast.srv.URL, nil))

	for range 300 {
		insertTestDelivery(t, tst, nSlow)
	}
	tst.clock.add(time.Second)
	insertTestDelivery(t, tst, nFast)

	due, err := listDueDeliveries(tst.ctx, tst.srv.db, tst.clock.get(),
		[]string{nSlow.uid(), nFast.uid()}, maxDispatchPerNotification, dispatchBatchSize)
	require.Nil(t, err)
	assert.Len(t, due, maxDispatchPerNotification+1)

	tst.srv.dispatchDue(tst.ctx)

	assert.Eventually(t, func() bool {
		return len(fast.getRequests()) == 1 && len(slow.getRequests()) == 1
	}, 5*time.Second, 10*time.Millisecond)

	close(release)
	tst.srv.dispatchWG.Wait()
}

func TestDispatchKeysNotReady(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)
	api := &srvMain{s: tst.srv}

	spec := newWebhookSpec(rcv.srv.URL, nil)
	spec.Delivery = &enterprisev1.Notification_Spec_Delivery{
		Retry: &enterprisev1.Notification_Spec_Delivery_Retry{MaxAttempts: 1},
	}
	n := tst.addNotification(t, "n1", spec)
	d := insertTestDelivery(t, tst, n)

	tst.srv.keys.mu.Lock()
	keys := tst.srv.keys.keys
	tst.srv.keys.keys = nil
	tst.srv.keys.mu.Unlock()

	tst.srv.dispatchDue(tst.ctx)
	tst.srv.dispatchWG.Wait()

	assert.Empty(t, rcv.getRequests())
	stored := getStoredDelivery(t, tst, d.id)
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, stored.state)
	assert.Zero(t, stored.attemptCount)

	_, err := api.TestNotification(tst.ctx, &enterprisev1.TestNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
	})
	assert.Equal(t, codes.Unavailable, status.Code(err))
	assert.Empty(t, rcv.getRequests())

	tst.srv.keys.mu.Lock()
	tst.srv.keys.keys = keys
	tst.srv.keys.mu.Unlock()

	tst.srv.dispatchDue(tst.ctx)
	tst.srv.dispatchWG.Wait()

	assert.Len(t, rcv.getRequests(), 1)
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, getStoredDelivery(t, tst, d.id).state)
}

func TestDeliveryRetryAfterSlowResponse(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		headers []string
		want    time.Duration
	}{
		{name: "500", status: http.StatusInternalServerError, want: 5 * time.Second},
		{name: "429", status: http.StatusTooManyRequests, headers: []string{"Retry-After", "30"}, want: 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tst := newTestServer(t)
			rcv := newTestReceiver(t)
			rcv.setHandler(func(w http.ResponseWriter, r *http.Request) {
				tst.clock.add(15 * time.Second)
				for i := 0; i+1 < len(tc.headers); i += 2 {
					w.Header().Set(tc.headers[i], tc.headers[i+1])
				}
				w.WriteHeader(tc.status)
			})

			n := tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))
			d := insertTestDelivery(t, tst, n)

			_, err := tst.srv.attemptDelivery(tst.ctx, n, d)
			require.Nil(t, err)

			stored := getStoredDelivery(t, tst, d.id)
			assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, stored.state)

			next := stored.nextAttemptAt.Sub(tst.clock.get())
			assert.GreaterOrEqual(t, next, tc.want-tc.want/10)
			assert.LessOrEqual(t, next, tc.want+tc.want/10)
		})
	}
}

func TestDeliveryLateResultAfterDelete(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	n := tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))
	d := insertTestDelivery(t, tst, n)

	rcv.setHandler(func(w http.ResponseWriter, r *http.Request) {
		tst.srv.deleteNotification(tst.ctx, n.uid())
		w.WriteHeader(http.StatusInternalServerError)
	})

	_, err := tst.srv.attemptDelivery(tst.ctx, n, d)
	require.Nil(t, err)

	stored := getStoredDelivery(t, tst, d.id)
	assert.Equal(t, enterprisev1.NotificationDelivery_CANCELLED, stored.state)
	assert.Zero(t, stored.attemptCount)

	attempts, err := listAttempts(tst.ctx, tst.srv.db, d.id)
	require.Nil(t, err)
	assert.Empty(t, attempts)

	var count int
	require.Nil(t, tst.srv.db.QueryRowContext(tst.ctx,
		`SELECT count(*) FROM notification_state WHERE uid = ?`, n.uid()).Scan(&count))
	assert.Zero(t, count)
}

func TestDeliveryStateFromLatestNotification(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	n := tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))
	d := insertTestDelivery(t, tst, n)

	require.Nil(t, tst.srv.setStatus(tst.ctx, n.uid(), enterprisev1.Notification_Status_FAILING, "x"))
	assert.Equal(t, enterprisev1.Notification_Status_FAILING, tst.srv.getNotification(n.uid()).n.Status.State)

	_, err := tst.srv.attemptDelivery(tst.ctx, n, d)
	require.Nil(t, err)

	assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, tst.enterpriseC.getNotification(n.uid()).Status.State)
}

func TestDispatchPauseOnStorageFailure(t *testing.T) {
	tst := newTestServer(t)
	rcv := newTestReceiver(t)

	n := tst.addNotification(t, "n1", newWebhookSpec(rcv.srv.URL, nil))
	d := insertTestDelivery(t, tst, n)

	_, err := tst.srv.db.ExecContext(tst.ctx, `ALTER TABLE attempt RENAME TO attempt_tmp`)
	require.Nil(t, err)

	for range 3 {
		tst.srv.dispatchDue(tst.ctx)
		tst.srv.dispatchWG.Wait()
	}

	assert.Len(t, rcv.getRequests(), 1)
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, getStoredDelivery(t, tst, d.id).state)

	_, err = tst.srv.db.ExecContext(tst.ctx, `ALTER TABLE attempt_tmp RENAME TO attempt`)
	require.Nil(t, err)

	tst.clock.add(dispatchPauseDuration)
	tst.srv.dispatchDue(tst.ctx)
	tst.srv.dispatchWG.Wait()

	assert.Len(t, rcv.getRequests(), 2)
	assert.Equal(t, enterprisev1.NotificationDelivery_SUCCEEDED, getStoredDelivery(t, tst, d.id).state)
}
