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
	"fmt"
	"os"
	"testing"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	vault "github.com/hashicorp/vault/api"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/cluster/secretman/secretman/migrations"
	"github.com/octelium/octelium/apis/cluster/csecretmanv1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/postgresutils"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	t.Setenv("OCTELIUM_VAULT_TRANSIT_MOUNT_PATH", mount)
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
			HashicorpVault: &enterprisev1.SecretStore_Spec_HashicorpVault{Address: addr, Role: "octelium", Key: "octelium"},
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
