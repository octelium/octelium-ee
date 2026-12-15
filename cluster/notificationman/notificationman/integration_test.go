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
	"encoding/base64"
	"encoding/json"
	"net/netip"
	"path/filepath"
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
	dbPath := filepath.Join(t.TempDir(), "notificationman.db")

	openServer := func() *Server {
		db, err := sql.Open("duckdb", dbPath)
		require.Nil(t, err)

		srv, err := newServer(ctx, octeliumC, db)
		require.Nil(t, err)
		require.Nil(t, srv.initDB(ctx))
		require.Nil(t, srv.loadClusterConfig(ctx))
		assert.Equal(t, "example.com", srv.getClusterConfig().domain)

		srv.cfg.allowed = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}

		require.Nil(t, srv.keys.reconcile(ctx))
		require.Nil(t, srv.loadNotifications(ctx))

		return srv
	}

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

	_, err = octeliumC.CoreC().CreateService(ctx, newTestService("svc0.default", nil))
	require.Nil(t, err)

	srv := openServer()
	require.NotNil(t, srv.getNotification(n.Metadata.Uid))

	startLoops := func(srv *Server) context.CancelFunc {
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
			cursor, err := getCursor(ctx, srv.db, "core/v1/Service")
			return err == nil && cursor != ""
		}, 10*time.Second, 50*time.Millisecond)

		return func() {
			cancel()
			<-done
			<-done
		}
	}

	waitForEvents := func(count int) map[string][]*receivedRequest {
		require.Eventually(t, func() bool {
			return len(rcv.getRequests()) >= count
		}, 15*time.Second, 50*time.Millisecond)

		reqs := rcv.getRequests()
		require.Len(t, reqs, count)

		ret := map[string][]*receivedRequest{}
		for _, req := range reqs {
			ce := &cloudEvent{}
			require.Nil(t, json.Unmarshal(req.body, ce))
			assert.Equal(t, "core/v1/Service/svc1.default", ce.Subject)
			ret[ce.Type] = append(ret[ce.Type], req)
		}

		return ret
	}

	stop := startLoops(srv)

	svc, err := octeliumC.CoreC().CreateService(ctx, newTestService("svc1.default", nil))
	require.Nil(t, err)

	_, err = octeliumC.CoreC().CreateService(ctx, newTestService("svc2.default", nil))
	require.Nil(t, err)

	svc.Spec.Port = 9090
	svc, err = octeliumC.CoreC().UpdateService(ctx, svc)
	require.Nil(t, err)

	events := waitForEvents(2)
	require.Len(t, events["com.octelium.core.v1.Service.created"], 1)
	require.Len(t, events["com.octelium.core.v1.Service.updated"], 1)

	ce := &cloudEvent{}
	require.Nil(t, json.Unmarshal(events["com.octelium.core.v1.Service.updated"][0].body, ce))
	assert.Equal(t, "https://example.com", ce.Source)

	data := getPayloadData(t, events["com.octelium.core.v1.Service.updated"][0].body)
	assert.Equal(t, []string{"spec.port"}, data.ChangedPaths)
	assert.Equal(t, svc.Metadata.ResourceVersion, data.ResourceRef.ResourceVersion)

	stop()

	cursor, err := getCursor(ctx, srv.db, "core/v1/Service")
	require.Nil(t, err)
	require.NotEmpty(t, cursor)
	require.Nil(t, srv.db.Close())

	svc.Spec.Port = 9191
	svc, err = octeliumC.CoreC().UpdateService(ctx, svc)
	require.Nil(t, err)

	_, err = octeliumC.CoreC().DeleteService(ctx, &rmetav1.DeleteOptions{Uid: svc.Metadata.Uid})
	require.Nil(t, err)

	srv = openServer()
	t.Cleanup(func() {
		srv.db.Close()
	})

	stop = startLoops(srv)
	defer stop()

	events = waitForEvents(4)
	require.Len(t, events["com.octelium.core.v1.Service.created"], 1)
	require.Len(t, events["com.octelium.core.v1.Service.updated"], 2)
	require.Len(t, events["com.octelium.core.v1.Service.deleted"], 1)

	deleted := getPayloadData(t, events["com.octelium.core.v1.Service.deleted"][0].body)
	assert.Equal(t, svc.Metadata.ResourceVersion, deleted.PreviousResourceVersion)
	assert.Equal(t, float64(9191), deleted.Object.AsMap()["spec"].(map[string]any)["port"])

	jwksSec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{Name: notificationutils.JWKSSecretName})
	require.Nil(t, err)

	keySet := &jwks{}
	require.Nil(t, json.Unmarshal([]byte(uenterprisev1.ToSecret(jwksSec).GetValueStr()), keySet))
	require.Len(t, keySet.Keys, 1)

	var publicKeys []string
	for _, k := range keySet.Keys {
		pub, err := base64.RawURLEncoding.DecodeString(k.X)
		require.Nil(t, err)
		publicKeys = append(publicKeys, "whpk_"+base64.StdEncoding.EncodeToString(pub))
	}

	wh, err := standardwebhooks.NewWebhookAsymmetric(getEndpointID(n.Metadata.Uid), publicKeys)
	require.Nil(t, err)

	ids := map[string]bool{}
	for _, req := range rcv.getRequests() {
		assert.Nil(t, wh.Verify(req.body, req.header))

		ce := &cloudEvent{}
		require.Nil(t, json.Unmarshal(req.body, ce))
		assert.False(t, ids[ce.ID])
		ids[ce.ID] = true
	}
}
