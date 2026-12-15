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
	"net/netip"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIntegration(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	octeliumC := tst.C.OcteliumC

	db, err := sql.Open("duckdb", "")
	require.Nil(t, err)
	t.Cleanup(func() {
		db.Close()
	})

	srv, err := newServer(ctx, octeliumC, db)
	require.Nil(t, err)
	require.Nil(t, srv.initDB(ctx))
	require.Nil(t, srv.loadClusterConfig(ctx))
	assert.Equal(t, "example.com", srv.getClusterConfig().domain)

	srv.cfg.allowed = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}

	require.Nil(t, srv.keys.reconcile(ctx))

	rcv := newTestReceiver(t)

	n, err := octeliumC.EnterpriseC().CreateNotification(ctx, &enterprisev1.Notification{
		Metadata: &metav1.Metadata{
			Name: "svc1-updates",
		},
		Spec: newWebhookSpec(rcv.srv.URL, fResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1",
			Kind:       "Service",
			Name:       "svc1.default",
		})),
		Status: &enterprisev1.Notification_Status{
			State: enterprisev1.Notification_Status_ACTIVE,
		},
	})
	require.Nil(t, err)

	require.Nil(t, srv.loadNotifications(ctx))
	require.NotNil(t, srv.getNotification(n.Metadata.Uid))

	startLoops := func() context.CancelFunc {
		loopCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{}, 2)

		go func() {
			srv.sources.run(loopCtx)
			done <- struct{}{}
		}()
		go func() {
			srv.runDispatcher(loopCtx)
			done <- struct{}{}
		}()

		require.Eventually(t, func() bool {
			srv.sources.mu.Lock()
			defer srv.sources.mu.Unlock()
			return len(srv.sources.readers) == 1
		}, 10*time.Second, 50*time.Millisecond)

		time.Sleep(time.Second)

		return func() {
			cancel()
			<-done
			<-done
		}
	}

	waitForEvents := func(count int) []*cloudEvent {
		require.Eventually(t, func() bool {
			return len(rcv.getRequests()) >= count
		}, 15*time.Second, 50*time.Millisecond)

		var ret []*cloudEvent
		for _, req := range rcv.getRequests() {
			ce := &cloudEvent{}
			require.Nil(t, json.Unmarshal(req.body, ce))
			ret = append(ret, ce)
		}

		return ret
	}

	stop := startLoops()

	svc, err := octeliumC.CoreC().CreateService(ctx, newTestService("svc1.default", nil))
	require.Nil(t, err)

	_, err = octeliumC.CoreC().CreateService(ctx, newTestService("svc2.default", nil))
	require.Nil(t, err)

	svc.Spec.Port = 9090
	svc, err = octeliumC.CoreC().UpdateService(ctx, svc)
	require.Nil(t, err)

	events := waitForEvents(2)
	require.Len(t, events, 2)
	assert.Equal(t, "com.octelium.core.v1.Service.created", events[0].Type)
	assert.Equal(t, "com.octelium.core.v1.Service.updated", events[1].Type)
	assert.Equal(t, "core/v1/Service/svc1.default", events[1].Subject)
	assert.Equal(t, "https://example.com", events[1].Source)

	data := getPayloadData(t, rcv.getRequests()[1].body)
	assert.Equal(t, []string{"spec.port"}, data.ChangedPaths)
	assert.Equal(t, svc.Metadata.ResourceVersion, data.ResourceRef.ResourceVersion)

	jwksSec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{Name: notificationutils.JWKSSecretName})
	require.Nil(t, err)

	keySet := &jwks{}
	require.Nil(t, json.Unmarshal([]byte(uenterprisev1.ToSecret(jwksSec).GetValueStr()), keySet))
	require.Len(t, keySet.Keys, 1)

	wh, err := standardwebhooks.NewWebhookAsymmetric(getEndpointID(n.Metadata.Uid), getTestPublicKeys(&testServer{
		srv: srv, clock: &testClock{now: time.Now()},
	}))
	require.Nil(t, err)

	for _, req := range rcv.getRequests() {
		assert.Nil(t, wh.Verify(req.body, req.header))
	}

	stop()

	cursor, err := getCursor(ctx, db, "core/v1/Service")
	require.Nil(t, err)

	if cursor == "" {
		t.Log("The rscserver watch is not resumable. Skipping the resume checks")
		return
	}

	svc.Spec.Port = 9191
	svc, err = octeliumC.CoreC().UpdateService(ctx, svc)
	require.Nil(t, err)

	_, err = octeliumC.CoreC().DeleteService(ctx, &rmetav1.DeleteOptions{Uid: svc.Metadata.Uid})
	require.Nil(t, err)

	stop = startLoops()
	defer stop()

	events = waitForEvents(4)
	require.Len(t, events, 4)
	assert.Equal(t, "com.octelium.core.v1.Service.updated", events[2].Type)
	assert.Equal(t, "com.octelium.core.v1.Service.deleted", events[3].Type)

	deleted := getPayloadData(t, rcv.getRequests()[3].body)
	assert.Equal(t, svc.Metadata.ResourceVersion, deleted.PreviousResourceVersion)
	assert.Equal(t, float64(9191), deleted.Object.AsMap()["spec"].(map[string]any)["port"])

	ids := map[string]bool{}
	for _, ev := range events {
		assert.False(t, ids[ev.ID])
		ids[ev.ID] = true
	}

}
