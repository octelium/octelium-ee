// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package secretman

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	vault "github.com/hashicorp/vault/api"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/cluster/secretman/secretman/migrations"
	"github.com/octelium/octelium/apis/cluster/csecretmanv1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/renterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/cluster/common/postgresutils"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestSync(t *testing.T) {
	ctx := context.Background()
	tst, err := otests.Initialize(nil)
	assert.Nil(t, err, "%+v", err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	fakeC := tst.C
	db, err := postgresutils.NewDB()
	assert.Nil(t, err)
	err = migrations.Migrate(ctx, db)
	assert.Nil(t, err)

	srv, err := newServer(ctx, fakeC.OcteliumC, db)
	assert.Nil(t, err)

	{
		old := &enterprisev1.SecretStore{
			Status: &enterprisev1.SecretStore_Status{},
		}
		new := pbutils.Clone(old).(*enterprisev1.SecretStore)
		assert.False(t, srv.shouldSync(new, old))
	}
	{
		old := &enterprisev1.SecretStore{
			Status: &enterprisev1.SecretStore_Status{},
		}
		new := pbutils.Clone(old).(*enterprisev1.SecretStore)
		new.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{}
		assert.False(t, srv.shouldSync(new, old))
	}
	{
		old := &enterprisev1.SecretStore{
			Status: &enterprisev1.SecretStore_Status{},
		}
		new := pbutils.Clone(old).(*enterprisev1.SecretStore)
		new.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
			State: enterprisev1.SecretStore_Status_Synchronization_SUCCESS,
		}
		assert.False(t, srv.shouldSync(new, old))
	}
	{
		old := &enterprisev1.SecretStore{
			Status: &enterprisev1.SecretStore_Status{},
		}
		new := pbutils.Clone(old).(*enterprisev1.SecretStore)
		new.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
			State: enterprisev1.SecretStore_Status_Synchronization_FAILED,
		}
		assert.False(t, srv.shouldSync(new, old))
	}
	{
		old := &enterprisev1.SecretStore{
			Status: &enterprisev1.SecretStore_Status{},
		}
		new := pbutils.Clone(old).(*enterprisev1.SecretStore)
		new.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
			State: enterprisev1.SecretStore_Status_Synchronization_SYNCING,
		}
		assert.False(t, srv.shouldSync(new, old))
	}
	{
		old := &enterprisev1.SecretStore{
			Status: &enterprisev1.SecretStore_Status{},
		}
		new := pbutils.Clone(old).(*enterprisev1.SecretStore)
		new.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
			State: enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED,
		}
		assert.True(t, srv.shouldSync(new, old))
	}

	{
		assert.True(t, len(srv.deks.dekMap) == 0)

		getDEKCiphertext := func(uid string) []byte {
			filters := []exp.Expression{
				goqu.C("uid").Eq(uid),
			}
			ds := goqu.From(dekTable).Where(filters...).Select("key_uid", "key_version", "ciphertext")
			sqln, sqlargs, err := ds.ToSQL()
			assert.Nil(t, err)

			var ciphertext []byte
			var keyUID string
			var keyVersion string

			err = srv.db.QueryRowContext(ctx, sqln, sqlargs...).Scan(&keyUID, &keyVersion, &ciphertext)
			assert.Nil(t, err)

			return ciphertext
		}

		sec1 := utilrand.GetRandomBytesMust(32)
		os.Setenv("OCTELIUM_TEST_SS_SECRET", base64.StdEncoding.EncodeToString(sec1))

		err = srv.doCreateDEK(ctx)
		assert.Nil(t, err)

		err = srv.setDEKMap(ctx)
		assert.Nil(t, err)

		assert.True(t, len(srv.deks.dekMap) == 1)

		dek1, err := srv.chooseDEK(ctx)
		assert.Nil(t, err)

		cipher1 := getDEKCiphertext(dek1.uid)

		ss, err := fakeC.OcteliumC.EnterpriseC().CreateSecretStore(ctx, &enterprisev1.SecretStore{
			Metadata: &metav1.Metadata{
				Name:           fmt.Sprintf("sys-k8s-%s", vutils.GetMyRegionName()),
				IsSystem:       true,
				IsSystemHidden: true,
			},
			Spec: &enterprisev1.SecretStore_Spec{
				Type: &enterprisev1.SecretStore_Spec_Kubernetes_{
					Kubernetes: &enterprisev1.SecretStore_Spec_Kubernetes{},
				},
			},
			Status: &enterprisev1.SecretStore_Status{
				Synchronization: &enterprisev1.SecretStore_Status_Synchronization{
					CreatedAt: pbutils.Now(),
					State:     enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED,
				},
				State: enterprisev1.SecretStore_Status_OK,
				Type:  enterprisev1.SecretStore_Status_KUBERNETES,
			},
		})
		assert.Nil(t, err)

		sec2 := utilrand.GetRandomBytesMust(32)
		os.Setenv("OCTELIUM_TEST_SS_SECRET", base64.StdEncoding.EncodeToString(sec2))

		err = srv.doSync(ctx, ss)
		assert.Nil(t, err)

		ss, err = srv.octeliumC.EnterpriseC().GetSecretStore(ctx, &rmetav1.GetOptions{
			Uid: ss.Metadata.Uid,
		})
		assert.Nil(t, err)

		assert.NotNil(t, ss.Status.Synchronization)
		assert.True(t, len(ss.Status.LastSynchronizations) == 1)
		assert.Equal(t, enterprisev1.SecretStore_Status_OK, ss.Status.State)
		assert.Equal(t, enterprisev1.SecretStore_Status_Synchronization_SUCCESS,
			ss.Status.Synchronization.State)
		assert.NotNil(t, ss.Status.Synchronization.CompletedAt)

		last := ss.Status.LastSynchronizations[0]
		assert.Equal(t, enterprisev1.SecretStore_Status_Synchronization_SUCCESS, last.State)
		assert.NotNil(t, last.CompletedAt)

		err = srv.setDEKMap(ctx)
		assert.Nil(t, err)

		dek11, err := srv.chooseDEK(ctx)
		assert.Nil(t, err)

		cipher11 := getDEKCiphertext(dek11.uid)

		assert.Equal(t, dek1.key, dek11.key)
		assert.Equal(t, dek1.uid, dek11.uid)

		assert.NotNil(t, cipher1)
		assert.NotNil(t, cipher11)
		assert.NotEqual(t, cipher1, cipher11)

		ss.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
			CreatedAt: pbutils.Now(),
			State:     enterprisev1.SecretStore_Status_Synchronization_SYNCING,
		}
		_, err = srv.octeliumC.EnterpriseC().UpdateSecretStore(ctx, ss)
		assert.Nil(t, err)

		err = srv.markSyncFinished(ctx, ss.Metadata.Uid, assert.AnError)
		assert.Nil(t, err)

		ss, err = srv.octeliumC.EnterpriseC().GetSecretStore(ctx,
			&rmetav1.GetOptions{Uid: ss.Metadata.Uid})
		assert.Nil(t, err)
		assert.Equal(t, enterprisev1.SecretStore_Status_Synchronization_FAILED,
			ss.Status.Synchronization.State)
		assert.NotNil(t, ss.Status.Synchronization.CompletedAt)
		assert.Len(t, ss.Status.LastSynchronizations, 2)
		assert.Equal(t, enterprisev1.SecretStore_Status_Synchronization_FAILED,
			ss.Status.LastSynchronizations[0].State)
	}
}

func TestSecretStoreSyncTransitions(t *testing.T) {
	for _, tc := range []struct {
		old  enterprisev1.SecretStore_Status_Synchronization_State
		new  enterprisev1.SecretStore_Status_Synchronization_State
		want bool
	}{
		{enterprisev1.SecretStore_Status_Synchronization_SUCCESS, enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED, true},
		{enterprisev1.SecretStore_Status_Synchronization_FAILED, enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED, true},
		{enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED, enterprisev1.SecretStore_Status_Synchronization_SYNCING, false},
		{enterprisev1.SecretStore_Status_Synchronization_SYNCING, enterprisev1.SecretStore_Status_Synchronization_SUCCESS, false},
		{enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED, enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED, false},
	} {
		old := &enterprisev1.SecretStore{
			Status: &enterprisev1.SecretStore_Status{Synchronization: &enterprisev1.SecretStore_Status_Synchronization{State: tc.old}},
		}
		cur := &enterprisev1.SecretStore{
			Status: &enterprisev1.SecretStore_Status{Synchronization: &enterprisev1.SecretStore_Status_Synchronization{State: tc.new}},
		}
		assert.Equal(t, tc.want, (&server{}).shouldSync(cur, old))
	}
	assert.True(t, (&server{}).shouldSync(
		&enterprisev1.SecretStore{
			Status: &enterprisev1.SecretStore_Status{
				Synchronization: &enterprisev1.SecretStore_Status_Synchronization{State: enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED},
			},
		},
		&enterprisev1.SecretStore{Status: &enterprisev1.SecretStore_Status{}},
	))
}

func TestSecretStoreSynchronizationHistoryLimit(t *testing.T) {
	var history []*enterprisev1.SecretStore_Status_Synchronization
	for range maxLastSecretStoreSynchronizations + 5 {
		rec := &enterprisev1.SecretStore_Status_Synchronization{
			State:       enterprisev1.SecretStore_Status_Synchronization_SUCCESS,
			CreatedAt:   pbutils.Now(),
			CompletedAt: pbutils.Now(),
		}
		history = appendSecretStoreSync(history, rec)
		assert.Equal(t, rec.State, history[0].State)
		assert.NotSame(t, rec, history[0])
		rec.State = enterprisev1.SecretStore_Status_Synchronization_FAILED
		assert.Equal(t, enterprisev1.SecretStore_Status_Synchronization_SUCCESS, history[0].State)
	}
	assert.Len(t, history, maxLastSecretStoreSynchronizations)
}

func TestSecretStoreSwitchWithMultipleDEKs(t *testing.T) {
	ctx := t.Context()
	srv := newSecretManDataTestServer(t)

	addr := os.Getenv("VAULT_ADDR")
	if addr == "" {
		addr = "http://127.0.0.1:8200"
	}
	cfg := vault.DefaultConfig()
	cfg.Address = addr
	client, err := vault.NewClient(cfg)
	require.NoError(t, err)
	client.SetToken("root")
	mount := "transit-" + vutils.UUIDv4()
	require.NoError(t, client.Sys().MountWithContext(ctx, mount, &vault.MountInput{Type: "transit"}))
	t.Cleanup(func() { assert.NoError(t, client.Sys().Unmount(mount)) })
	_, err = client.Logical().WriteWithContext(ctx, mount+"/keys/octelium", map[string]any{"type": "aes256-gcm96"})
	require.NoError(t, err)

	var secrets []*csecretmanv1.SetSecretRequest
	for i := range 2 {
		if i > 0 {
			require.NoError(t, srv.doCreateDEK(ctx))
			require.NoError(t, srv.setDEKMap(ctx))
		}
		req := &csecretmanv1.SetSecretRequest{
			SecretRef: &metav1.ObjectReference{Uid: vutils.UUIDv4(), ResourceVersion: vutils.UUIDv7()},
			Data:      utilrand.GetRandomBytesMust(32),
		}
		_, err := srv.SetSecret(ctx, req)
		require.NoError(t, err)
		secrets = append(secrets, req)
	}
	var keyCount int
	require.NoError(t, srv.db.QueryRowContext(ctx, "SELECT count(DISTINCT key_uid) FROM "+dataTable).Scan(&keyCount))
	require.Equal(t, 2, keyCount)

	resourceClient := srv.octeliumC.EnterpriseC()
	ss, err := resourceClient.GetSecretStore(ctx, &rmetav1.GetOptions{Name: "default"})
	require.NoError(t, err)
	k8sSpec := ss.Spec
	vaultSpec := &enterprisev1.SecretStore_Spec{
		Type: &enterprisev1.SecretStore_Spec_HashicorpVault_{
			HashicorpVault: &enterprisev1.SecretStore_Spec_HashicorpVault{Address: addr, Role: "octelium", Key: "octelium", TransitMount: mount},
		},
	}
	for _, spec := range []*enterprisev1.SecretStore_Spec{vaultSpec, k8sSpec} {
		ss, err = resourceClient.GetSecretStore(ctx, &rmetav1.GetOptions{Name: "default"})
		require.NoError(t, err)
		ss.Spec = spec
		ss.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
			State:     enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED,
			CreatedAt: pbutils.Now(),
		}
		ss, err = resourceClient.UpdateSecretStore(ctx, ss)
		require.NoError(t, err)
		require.NoError(t, srv.doSync(ctx, ss))

		srv, err = newServer(ctx, srv.octeliumC, srv.db)
		require.NoError(t, err)
		require.NoError(t, srv.initRootDEK(ctx))
		require.NoError(t, srv.setDEKMap(ctx))
		for _, req := range secrets {
			got, err := srv.GetSecret(ctx, &csecretmanv1.GetSecretRequest{SecretRef: req.SecretRef})
			require.NoError(t, err)
			assert.Equal(t, req.Data, got.Data)
		}
	}
}

type secretStoreSyncTestEnterprise struct {
	renterprisev1.ResourceServiceClient
	beforeUpdate func(n int)
	afterUpdate  func(n int)
	updateCalls  int
}

func (c *secretStoreSyncTestEnterprise) UpdateSecretStore(ctx context.Context,
	ss *enterprisev1.SecretStore, opts ...grpc.CallOption) (*enterprisev1.SecretStore, error) {
	c.updateCalls++
	if c.beforeUpdate != nil {
		c.beforeUpdate(c.updateCalls)
	}
	ret, err := c.ResourceServiceClient.UpdateSecretStore(ctx, ss, opts...)
	if c.afterUpdate != nil {
		c.afterUpdate(c.updateCalls)
	}
	return ret, err
}

type secretStoreSyncTestClient struct {
	octeliumc.ClientInterface
	enterprise *secretStoreSyncTestEnterprise
}

func (c *secretStoreSyncTestClient) EnterpriseC() renterprisev1.ResourceServiceClient {
	return c.enterprise
}

func getSecretStoreSyncTestStore(t *testing.T, srv *server) *enterprisev1.SecretStore {
	t.Helper()
	ss, err := srv.octeliumC.EnterpriseC().GetSecretStore(t.Context(), &rmetav1.GetOptions{Name: "default"})
	require.NoError(t, err)
	return ss
}

func setSecretStoreSyncTestState(t *testing.T, srv *server,
	state enterprisev1.SecretStore_Status_Synchronization_State) *enterprisev1.SecretStore {
	t.Helper()
	ss := getSecretStoreSyncTestStore(t, srv)
	ss.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
		CreatedAt: pbutils.Now(),
		State:     state,
	}
	ss, err := srv.octeliumC.EnterpriseC().UpdateSecretStore(t.Context(), ss)
	require.NoError(t, err)
	return ss
}

func getSecretStoreSyncTestCiphertexts(t *testing.T, srv *server) map[string][]byte {
	t.Helper()
	rows, err := srv.db.QueryContext(t.Context(), "SELECT uid, ciphertext FROM "+dekTable)
	require.NoError(t, err)
	defer rows.Close()
	ret := make(map[string][]byte)
	for rows.Next() {
		var uid string
		var ciphertext []byte
		require.NoError(t, rows.Scan(&uid, &ciphertext))
		ret[uid] = ciphertext
	}
	require.NoError(t, rows.Err())
	require.NotEmpty(t, ret)
	return ret
}

func assertSecretStoreSyncTestRewrapped(t *testing.T, srv *server, before map[string][]byte) {
	t.Helper()
	after := getSecretStoreSyncTestCiphertexts(t, srv)
	require.Len(t, after, len(before))
	for uid, ciphertext := range before {
		assert.NotEqual(t, ciphertext, after[uid])
	}

	restarted, err := newServer(t.Context(), srv.octeliumC, srv.db)
	require.NoError(t, err)
	require.NoError(t, restarted.setDEKMap(t.Context()))
	require.Len(t, restarted.deks.dekMap, len(srv.deks.dekMap))
	for uid, dek := range srv.deks.dekMap {
		require.Contains(t, restarted.deks.dekMap, uid)
		assert.Equal(t, dek.key, restarted.deks.dekMap[uid].key)
	}
}

func assertSecretStoreSyncTestFinished(t *testing.T, ss *enterprisev1.SecretStore,
	state enterprisev1.SecretStore_Status_Synchronization_State, historyLen int) {
	t.Helper()
	require.NotNil(t, ss.Status.Synchronization)
	assert.Equal(t, state, ss.Status.Synchronization.State)
	assert.NotNil(t, ss.Status.Synchronization.CompletedAt)
	require.Len(t, ss.Status.LastSynchronizations, historyLen)
	assert.Equal(t, state, ss.Status.LastSynchronizations[0].State)
}

func TestSecretStoreSyncRequestChanges(t *testing.T) {
	srv := &server{}
	requested := &enterprisev1.SecretStore{
		Status: &enterprisev1.SecretStore_Status{
			Synchronization: &enterprisev1.SecretStore_Status_Synchronization{
				CreatedAt: pbutils.Now(),
				State:     enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED,
			},
		},
	}

	repeated := pbutils.Clone(requested).(*enterprisev1.SecretStore)
	repeated.Status.Synchronization.CreatedAt = timestamppb.New(
		requested.Status.Synchronization.CreatedAt.AsTime().Add(time.Second))
	assert.True(t, srv.shouldSync(repeated, requested))
	assert.False(t, srv.shouldSync(pbutils.Clone(requested).(*enterprisev1.SecretStore), requested))

	assert.True(t, srv.shouldSync(requested, nil))
	assert.True(t, srv.shouldSync(requested, &enterprisev1.SecretStore{}))
	assert.False(t, srv.shouldSync(&enterprisev1.SecretStore{}, requested))
	assert.False(t, srv.shouldSync(nil, requested))

	for _, tc := range []struct {
		state enterprisev1.SecretStore_Status_Synchronization_State
		want  bool
	}{
		{enterprisev1.SecretStore_Status_Synchronization_STATE_UNSET, false},
		{enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED, true},
		{enterprisev1.SecretStore_Status_Synchronization_SYNCING, true},
		{enterprisev1.SecretStore_Status_Synchronization_SUCCESS, false},
		{enterprisev1.SecretStore_Status_Synchronization_FAILED, false},
	} {
		assert.Equal(t, tc.want, isSecretStoreSyncPending(&enterprisev1.SecretStore{
			Status: &enterprisev1.SecretStore_Status{
				Synchronization: &enterprisev1.SecretStore_Status_Synchronization{State: tc.state},
			},
		}), tc.state.String())
	}
	assert.False(t, isSecretStoreSyncPending(nil))
	assert.False(t, isSecretStoreSyncPending(&enterprisev1.SecretStore{}))
	assert.False(t, isSecretStoreSyncPending(&enterprisev1.SecretStore{Status: &enterprisev1.SecretStore_Status{}}))
}

func TestSecretStoreSyncResumesPending(t *testing.T) {
	for _, state := range []enterprisev1.SecretStore_Status_Synchronization_State{
		enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED,
		enterprisev1.SecretStore_Status_Synchronization_SYNCING,
	} {
		t.Run(state.String(), func(t *testing.T) {
			srv := newSecretManDataTestServer(t)
			ss := setSecretStoreSyncTestState(t, srv, state)
			before := getSecretStoreSyncTestCiphertexts(t, srv)

			require.NoError(t, srv.onSecretManCreate(t.Context(), ss))

			cur := getSecretStoreSyncTestStore(t, srv)
			assertSecretStoreSyncTestFinished(t, cur, enterprisev1.SecretStore_Status_Synchronization_SUCCESS, 1)
			assert.True(t, pbutils.IsEqual(ss.Status.Synchronization.CreatedAt, cur.Status.Synchronization.CreatedAt))
			assert.Equal(t, enterprisev1.SecretStore_Status_OK, cur.Status.State)
			assertSecretStoreSyncTestRewrapped(t, srv, before)
		})
	}
}

func TestSecretStoreSyncIgnoresSettled(t *testing.T) {
	srv := newSecretManDataTestServer(t)

	for _, state := range []enterprisev1.SecretStore_Status_Synchronization_State{
		enterprisev1.SecretStore_Status_Synchronization_STATE_UNSET,
		enterprisev1.SecretStore_Status_Synchronization_SUCCESS,
		enterprisev1.SecretStore_Status_Synchronization_FAILED,
	} {
		ss := setSecretStoreSyncTestState(t, srv, state)
		before := getSecretStoreSyncTestCiphertexts(t, srv)

		require.NoError(t, srv.onSecretManCreate(t.Context(), ss))

		cur := getSecretStoreSyncTestStore(t, srv)
		assert.Equal(t, ss.Metadata.ResourceVersion, cur.Metadata.ResourceVersion, state.String())
		assert.Equal(t, before, getSecretStoreSyncTestCiphertexts(t, srv), state.String())
	}

	ss := getSecretStoreSyncTestStore(t, srv)
	ss.Status = nil
	require.NoError(t, srv.onSecretManCreate(t.Context(), ss))
}

func TestSecretStoreSyncRepeatedRequest(t *testing.T) {
	srv := newSecretManDataTestServer(t)
	old := setSecretStoreSyncTestState(t, srv, enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED)
	before := getSecretStoreSyncTestCiphertexts(t, srv)

	repeated := pbutils.Clone(old).(*enterprisev1.SecretStore)
	repeated.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
		CreatedAt: timestamppb.New(old.Status.Synchronization.CreatedAt.AsTime().Add(time.Second)),
		State:     enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED,
	}
	repeated, err := srv.octeliumC.EnterpriseC().UpdateSecretStore(t.Context(), repeated)
	require.NoError(t, err)

	require.NoError(t, srv.onSecretManUpdate(t.Context(), repeated, old))

	cur := getSecretStoreSyncTestStore(t, srv)
	assertSecretStoreSyncTestFinished(t, cur, enterprisev1.SecretStore_Status_Synchronization_SUCCESS, 1)
	assert.True(t, pbutils.IsEqual(repeated.Status.Synchronization.CreatedAt, cur.Status.Synchronization.CreatedAt))
	assertSecretStoreSyncTestRewrapped(t, srv, before)
}

func TestSecretStoreSyncSkipsCompletedRequest(t *testing.T) {
	srv := newSecretManDataTestServer(t)
	old := setSecretStoreSyncTestState(t, srv, enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED)
	require.NoError(t, srv.onSecretManCreate(t.Context(), old))

	done := getSecretStoreSyncTestStore(t, srv)
	require.Equal(t, enterprisev1.SecretStore_Status_Synchronization_SUCCESS, done.Status.Synchronization.State)
	before := getSecretStoreSyncTestCiphertexts(t, srv)

	require.NoError(t, srv.onSecretManUpdate(t.Context(), old, &enterprisev1.SecretStore{}))

	cur := getSecretStoreSyncTestStore(t, srv)
	assert.Equal(t, done.Metadata.ResourceVersion, cur.Metadata.ResourceVersion)
	assert.Len(t, cur.Status.LastSynchronizations, 1)
	assert.Equal(t, before, getSecretStoreSyncTestCiphertexts(t, srv))
}

func TestSecretStoreSyncRecordsFailureAfterDeadline(t *testing.T) {
	srv := newSecretManDataTestServer(t)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { lis.Close() })

	ss := getSecretStoreSyncTestStore(t, srv)
	ss.Spec = &enterprisev1.SecretStore_Spec{
		Type: &enterprisev1.SecretStore_Spec_HashicorpVault_{
			HashicorpVault: &enterprisev1.SecretStore_Spec_HashicorpVault{
				Address: "http://" + lis.Addr().String(),
				Role:    "octelium",
				Key:     "octelium",
			},
		},
	}
	ss.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
		CreatedAt: pbutils.Now(),
		State:     enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED,
	}
	ss, err = srv.octeliumC.EnterpriseC().UpdateSecretStore(t.Context(), ss)
	require.NoError(t, err)
	before := getSecretStoreSyncTestCiphertexts(t, srv)

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	require.NoError(t, srv.onSecretManCreate(ctx, ss))
	require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)

	cur := getSecretStoreSyncTestStore(t, srv)
	assertSecretStoreSyncTestFinished(t, cur, enterprisev1.SecretStore_Status_Synchronization_FAILED, 1)
	assert.Equal(t, before, getSecretStoreSyncTestCiphertexts(t, srv))
}

func TestSecretStoreSyncInterruptedIsResumed(t *testing.T) {
	srv := newSecretManDataTestServer(t)
	resourceC := srv.octeliumC
	ss := setSecretStoreSyncTestState(t, srv, enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED)
	before := getSecretStoreSyncTestCiphertexts(t, srv)

	{
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.Error(t, srv.onSecretManCreate(ctx, ss))

		cur := getSecretStoreSyncTestStore(t, srv)
		assert.Equal(t, ss.Metadata.ResourceVersion, cur.Metadata.ResourceVersion)
		assert.Equal(t, before, getSecretStoreSyncTestCiphertexts(t, srv))
	}

	{
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		srv.octeliumC = &secretStoreSyncTestClient{
			ClientInterface: resourceC,
			enterprise: &secretStoreSyncTestEnterprise{
				ResourceServiceClient: resourceC.EnterpriseC(),
				afterUpdate: func(n int) {
					if n == 1 {
						cancel()
					}
				},
			},
		}
		require.Error(t, srv.onSecretManCreate(ctx, ss))

		cur := getSecretStoreSyncTestStore(t, srv)
		assert.Equal(t, enterprisev1.SecretStore_Status_Synchronization_SYNCING, cur.Status.Synchronization.State)
		assert.Nil(t, cur.Status.Synchronization.CompletedAt)
		assert.Empty(t, cur.Status.LastSynchronizations)
		ss = cur
	}

	srv.octeliumC = resourceC
	require.NoError(t, srv.onSecretManCreate(t.Context(), ss))

	cur := getSecretStoreSyncTestStore(t, srv)
	assertSecretStoreSyncTestFinished(t, cur, enterprisev1.SecretStore_Status_Synchronization_SUCCESS, 1)
	assertSecretStoreSyncTestRewrapped(t, srv, before)
}

func TestSecretStoreSyncStatusConflict(t *testing.T) {
	srv := newSecretManDataTestServer(t)
	resourceC := srv.octeliumC
	ss := setSecretStoreSyncTestState(t, srv, enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED)
	before := getSecretStoreSyncTestCiphertexts(t, srv)

	var concurrent []string
	enterpriseC := &secretStoreSyncTestEnterprise{
		ResourceServiceClient: resourceC.EnterpriseC(),
	}
	enterpriseC.beforeUpdate = func(n int) {
		if n != 1 && n != 3 {
			return
		}
		cur, err := resourceC.EnterpriseC().GetSecretStore(t.Context(), &rmetav1.GetOptions{Uid: ss.Metadata.Uid})
		require.NoError(t, err)
		cur.Metadata.Description = fmt.Sprintf("concurrent-%d", n)
		_, err = resourceC.EnterpriseC().UpdateSecretStore(t.Context(), cur)
		require.NoError(t, err)
		concurrent = append(concurrent, cur.Metadata.Description)
	}
	srv.octeliumC = &secretStoreSyncTestClient{
		ClientInterface: resourceC,
		enterprise:      enterpriseC,
	}

	require.NoError(t, srv.onSecretManCreate(t.Context(), ss))
	assert.Equal(t, 4, enterpriseC.updateCalls)
	assert.Equal(t, []string{"concurrent-1", "concurrent-3"}, concurrent)

	cur := getSecretStoreSyncTestStore(t, srv)
	assertSecretStoreSyncTestFinished(t, cur, enterprisev1.SecretStore_Status_Synchronization_SUCCESS, 1)
	assert.Equal(t, "concurrent-3", cur.Metadata.Description)
	assertSecretStoreSyncTestRewrapped(t, srv, before)
}

func TestSecretStoreSyncWatcher(t *testing.T) {
	srv := newSecretManDataTestServer(t)
	setSecretStoreSyncTestState(t, srv, enterprisev1.SecretStore_Status_Synchronization_SYNCING)
	before := getSecretStoreSyncTestCiphertexts(t, srv)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	require.NoError(t, srv.watchSecretStores(ctx))

	waitSynced := func(historyLen int) {
		require.Eventually(t, func() bool {
			cur, err := srv.octeliumC.EnterpriseC().GetSecretStore(ctx, &rmetav1.GetOptions{Name: "default"})
			return err == nil &&
				cur.GetStatus().GetSynchronization().GetState() == enterprisev1.SecretStore_Status_Synchronization_SUCCESS &&
				len(cur.GetStatus().GetLastSynchronizations()) == historyLen
		}, 30*time.Second, 50*time.Millisecond)
	}

	waitSynced(1)
	assertSecretStoreSyncTestRewrapped(t, srv, before)

	before = getSecretStoreSyncTestCiphertexts(t, srv)
	setSecretStoreSyncTestState(t, srv, enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED)
	waitSynced(2)
	assertSecretStoreSyncTestRewrapped(t, srv, before)
}

func TestSecretStoreSyncOnlyInDefaultRegion(t *testing.T) {
	srv := newSecretManDataTestServer(t)
	ss := setSecretStoreSyncTestState(t, srv, enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED)
	before := getSecretStoreSyncTestCiphertexts(t, srv)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	t.Setenv("OCTELIUM_REGION_NAME", "west")
	require.NoError(t, srv.watchSecretStores(ctx))
	assert.Never(t, func() bool {
		cur, err := srv.octeliumC.EnterpriseC().GetSecretStore(ctx, &rmetav1.GetOptions{Uid: ss.Metadata.Uid})
		return err != nil || cur.Metadata.ResourceVersion != ss.Metadata.ResourceVersion
	}, 3*time.Second, 50*time.Millisecond)
	assert.Equal(t, before, getSecretStoreSyncTestCiphertexts(t, srv))

	t.Setenv("OCTELIUM_REGION_NAME", "default")
	require.NoError(t, srv.watchSecretStores(ctx))
	require.Eventually(t, func() bool {
		cur, err := srv.octeliumC.EnterpriseC().GetSecretStore(ctx, &rmetav1.GetOptions{Uid: ss.Metadata.Uid})
		return err == nil &&
			cur.GetStatus().GetSynchronization().GetState() == enterprisev1.SecretStore_Status_Synchronization_SUCCESS
	}, 30*time.Second, 50*time.Millisecond)

	cur := getSecretStoreSyncTestStore(t, srv)
	assertSecretStoreSyncTestFinished(t, cur, enterprisev1.SecretStore_Status_Synchronization_SUCCESS, 1)
	assertSecretStoreSyncTestRewrapped(t, srv, before)
}

func TestSecretStoreSyncVerifiesDecryption(t *testing.T) {
	for _, tc := range []struct {
		name        string
		decrypt     func(w http.ResponseWriter, plaintext string)
		state       enterprisev1.SecretStore_Status_Synchronization_State
		failedCalls int
	}{
		{
			name: "denied",
			decrypt: func(w http.ResponseWriter, plaintext string) {
				w.WriteHeader(http.StatusForbidden)
				json.NewEncoder(w).Encode(map[string]any{"errors": []string{"permission denied"}})
			},
			state:       enterprisev1.SecretStore_Status_Synchronization_FAILED,
			failedCalls: 1,
		},
		{
			name: "mismatch",
			decrypt: func(w http.ResponseWriter, plaintext string) {
				json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
					"plaintext": base64.StdEncoding.EncodeToString(utilrand.GetRandomBytesMust(32)),
				}})
			},
			state: enterprisev1.SecretStore_Status_Synchronization_FAILED,
		},
		{
			name: "valid",
			decrypt: func(w http.ResponseWriter, plaintext string) {
				json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
					"plaintext": plaintext,
				}})
			},
			state: enterprisev1.SecretStore_Status_Synchronization_SUCCESS,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newSecretManDataTestServer(t)

			vaultSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				body := map[string]string{}
				json.NewDecoder(r.Body).Decode(&body)
				switch r.URL.Path {
				case "/v1/transit/keys/octelium":
					json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
						"type":                "aes256-gcm96",
						"supports_encryption": true,
						"supports_decryption": true,
						"derived":             false,
					}})
				case "/v1/transit/encrypt/octelium":
					json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
						"ciphertext": "vault:v1:" + body["plaintext"],
					}})
				case "/v1/transit/decrypt/octelium":
					tc.decrypt(w, strings.TrimPrefix(body["ciphertext"], "vault:v1:"))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(vaultSrv.Close)

			ss := getSecretStoreSyncTestStore(t, srv)
			ss.Spec = &enterprisev1.SecretStore_Spec{
				Type: &enterprisev1.SecretStore_Spec_HashicorpVault_{
					HashicorpVault: &enterprisev1.SecretStore_Spec_HashicorpVault{
						Address: vaultSrv.URL,
						Role:    "octelium",
						Key:     "octelium",
					},
				},
			}
			ss.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
				CreatedAt: pbutils.Now(),
				State:     enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED,
			}
			ss, err := srv.octeliumC.EnterpriseC().UpdateSecretStore(t.Context(), ss)
			require.NoError(t, err)
			before := getSecretStoreSyncTestCiphertexts(t, srv)
			m := metricstest.New(t)

			require.NoError(t, srv.onSecretManCreate(t.Context(), ss))

			outcome := metrics.OutcomeFailure
			if tc.state == enterprisev1.SecretStore_Status_Synchronization_SUCCESS {
				outcome = metrics.OutcomeSuccess
			}
			assert.Equal(t, float64(1), m.GetValue(metricsee.SecretOperations.Definition,
				metrics.AttrOperation.String("SYNC"), metrics.AttrOutcome.String(outcome)))
			assert.Equal(t, float64(1), m.GetValue(metricsee.SecretOperations.Definition))
			assert.Equal(t, tc.failedCalls, int(m.GetCount(metricsee.SecretStoreDuration.Definition,
				metrics.AttrOutcome.String(metrics.OutcomeFailure))))
			assert.Equal(t, 2, int(m.GetCount(metricsee.SecretStoreDuration.Definition)))

			cur := getSecretStoreSyncTestStore(t, srv)
			assertSecretStoreSyncTestFinished(t, cur, tc.state, 1)
			if tc.state == enterprisev1.SecretStore_Status_Synchronization_SUCCESS {
				assertSecretStoreSyncTestRewrapped(t, srv, before)
			} else {
				assert.Equal(t, before, getSecretStoreSyncTestCiphertexts(t, srv))
			}
		})
	}
}
