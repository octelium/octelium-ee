// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package suite

import (
	"context"
	"net/http"
	"slices"
	"testing"

	eeharness "github.com/octelium/octelium-ee/cluster/e2e/harness"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func azureSecretStore(t *testing.T, h *eeharness.H) *eeharness.AzureKeyVault {
	t.Helper()

	vault := h.AzureKeyVault(t)
	original := h.SecretStore(t, "default")
	t.Cleanup(func() {
		vault.SetDenied(false)
		vault.SetDeniedOperation("")
		vault.SetFailures()
		vault.SetWrapResponse("")
		vault.SetEnabled(t, vault.Key, "", true)
		ss := h.SetSecretStoreSpec(t, "default", original.Spec)
		synchronizeCurrentSecretStore(t, h, ss)
	})
	return vault
}

func testSecretStoreAzureKeyVault(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	vault := azureSecretStore(t, h)
	consumers := []*secretConsumer{newSecretConsumer(t, h), newSecretConsumer(t, h)}

	require.True(t, t.Run("MigrateExistingSecrets", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", vault.SecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		assert.Equal(t, enterprisev1.SecretStore_Status_TYPE_AZURE_KEY_VAULT, h.SecretStore(t, "default").Status.Type)
		require.Positive(t, vault.Authentications())
		require.True(t, slices.ContainsFunc(vault.Requests(), func(req eeharness.AzureKeyVaultRequest) bool {
			return req.Operation == "wrapkey" && req.Key == vault.Key &&
				req.Version == vault.Version(vault.Key) && req.Status == http.StatusOK
		}))
		for _, consumer := range consumers {
			consumer.probe(t)
		}
	}))

	consumers = append(consumers, newSecretConsumer(t, h))
	t.Run("NewSecretsAndLiveUpdates", func(t *testing.T) {
		restarts := h.EnterpriseRestarts(t, "secretman")
		for _, consumer := range consumers {
			consumer.rotate(t, h)
		}
		assert.Equal(t, restarts, h.EnterpriseRestarts(t, "secretman"))
	})

	require.True(t, t.Run("AfterSecretManRestart", func(t *testing.T) {
		before := len(vault.Requests())
		h.RestartEnterprise(t, "secretman")
		for _, consumer := range consumers {
			probeStoredSecret(t, h, consumer)
		}
		require.True(t, slices.ContainsFunc(vault.Requests()[before:], func(req eeharness.AzureKeyVaultRequest) bool {
			return req.Operation == "unwrapkey" && req.Status == http.StatusOK
		}))
	}))

	t.Run("AfterRscServerRestart", func(t *testing.T) {
		h.RestartEnterprise(t, "rscserver")
		for _, consumer := range consumers {
			probeStoredSecret(t, h, consumer)
		}
	})

	t.Run("BackToKubernetesWithoutAzure", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		vault.SetEnabled(t, vault.Key, "", false)
		before := len(vault.Requests())
		h.RestartEnterprise(t, "secretman")
		for _, consumer := range consumers {
			probeStoredSecret(t, h, consumer)
		}
		newSecretConsumer(t, h)
		assert.Len(t, vault.Requests(), before)
	})
}

func testSecretStoreAzureKeyVaultKeyRotation(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	vault := azureSecretStore(t, h)
	consumer := newSecretConsumer(t, h)
	ss := h.SetSecretStoreSpec(t, "default", vault.SecretStoreSpec())
	synchronizeCurrentSecretStore(t, h, ss)
	oldVersion := vault.Version(vault.Key)
	nextVersion := vault.Rotate(t, vault.Key)
	require.NotEqual(t, oldVersion, nextVersion)

	require.True(t, t.Run("OldCiphertextSurvivesKeyRotation", func(t *testing.T) {
		before := len(vault.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		require.True(t, slices.ContainsFunc(vault.Requests()[before:], func(req eeharness.AzureKeyVaultRequest) bool {
			return req.Operation == "unwrapkey" && req.Version == oldVersion && req.Status == http.StatusOK
		}))
	}))

	require.True(t, t.Run("SynchronizationRewrapsEveryDataEncryptionKey", func(t *testing.T) {
		synchronizeCurrentSecretStore(t, h, h.SecretStore(t, "default"))
		vault.SetEnabled(t, vault.Key, oldVersion, false)
		before := len(vault.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		newSecretConsumer(t, h)
		requests := vault.Requests()[before:]
		require.NotEmpty(t, requests)
		for _, req := range requests {
			assert.Equal(t, nextVersion, req.Version)
			assert.Equal(t, http.StatusOK, req.Status)
		}
	}))

	t.Run("RewrappedSecretsMigrateBackToKubernetes", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		vault.SetDenied(true)
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
	})
}

func testSecretStoreAzureKeyVaultKeyMove(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	vault := azureSecretStore(t, h)
	consumer := newSecretConsumer(t, h)
	nextKey := vault.Key + "-next"
	nextVersion := vault.Rotate(t, nextKey)
	ss := h.SetSecretStoreSpec(t, "default", vault.SecretStoreSpec())
	synchronizeCurrentSecretStore(t, h, ss)

	next := vault.SecretStoreSpec()
	next.GetAzureKeyVault().Key = nextKey
	h.SetSecretStoreSpec(t, "default", next)

	require.True(t, t.Run("RestartBeforeSynchronizationUsesOriginalKey", func(t *testing.T) {
		before := len(vault.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		require.True(t, slices.ContainsFunc(vault.Requests()[before:], func(req eeharness.AzureKeyVaultRequest) bool {
			return req.Operation == "unwrapkey" && req.Key == vault.Key && req.Status == http.StatusOK
		}))
	}))

	require.True(t, t.Run("SynchronizationMovesEveryDataEncryptionKey", func(t *testing.T) {
		synchronizeCurrentSecretStore(t, h, h.SecretStore(t, "default"))
		vault.SetEnabled(t, vault.Key, "", false)
		before := len(vault.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		newSecretConsumer(t, h)
		requests := vault.Requests()[before:]
		require.NotEmpty(t, requests)
		for _, req := range requests {
			assert.Equal(t, nextKey, req.Key)
			assert.Equal(t, nextVersion, req.Version)
			assert.Equal(t, http.StatusOK, req.Status)
		}
	}))

	t.Run("MovedSecretsMigrateBackToKubernetes", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		vault.SetEnabled(t, nextKey, "", false)
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
	})
}

func testSecretStoreAzureKeyVaultFailure(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	vault := azureSecretStore(t, h)
	consumer := newSecretConsumer(t, h)

	for _, name := range []string{
		"UnknownKey", "InvalidWorkloadIdentity", "PermissionDenied", "UnwrapPermissionDenied", "DisabledKey",
		"EmptyWrappedKey", "MissingKeyVersion", "ProviderUnavailable",
	} {
		require.True(t, t.Run(name, func(t *testing.T) {
			spec := vault.SecretStoreSpec()
			switch name {
			case "UnknownKey":
				spec.GetAzureKeyVault().Key = "nonexistent"
			case "InvalidWorkloadIdentity":
				spec.GetAzureKeyVault().ClientID = "00000000-0000-0000-0000-000000000001"
			case "PermissionDenied":
				vault.SetDenied(true)
			case "UnwrapPermissionDenied":
				vault.SetDeniedOperation("unwrapkey")
			case "DisabledKey":
				vault.SetEnabled(t, vault.Key, "", false)
			case "EmptyWrappedKey":
				vault.SetWrapResponse("empty-result")
			case "MissingKeyVersion":
				vault.SetWrapResponse("missing-version")
			case "ProviderUnavailable":
				vault.SetFailures(slices.Repeat([]int{http.StatusServiceUnavailable}, 8)...)
			}
			ss := h.SetSecretStoreSpec(t, "default", spec)
			waitAzureSecretStoreFailure(t, h, ss)
			probeStoredSecret(t, h, consumer)

			vault.SetDenied(false)
			vault.SetDeniedOperation("")
			vault.SetFailures()
			vault.SetEnabled(t, vault.Key, "", true)
			vault.SetWrapResponse("")
			ss = h.SetSecretStoreSpec(t, "default", vault.SecretStoreSpec())
			synchronizeCurrentSecretStore(t, h, ss)
			h.RestartEnterprise(t, "secretman")
			probeStoredSecret(t, h, consumer)

			ss = h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
			synchronizeCurrentSecretStore(t, h, ss)
		}))
	}

	t.Run("TransientProviderFailuresAreRetried", func(t *testing.T) {
		before := len(vault.Requests())
		vault.SetFailures(http.StatusTooManyRequests, http.StatusServiceUnavailable)
		ss := h.SetSecretStoreSpec(t, "default", vault.SecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		requests := vault.Requests()[before:]
		require.GreaterOrEqual(t, len(requests), 3)
		assert.Equal(t, http.StatusTooManyRequests, requests[0].Status)
		assert.Equal(t, http.StatusServiceUnavailable, requests[1].Status)
		assert.Equal(t, http.StatusOK, requests[2].Status)
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
	})
}

func waitAzureSecretStoreFailure(t *testing.T, h *eeharness.H, ss *enterprisev1.SecretStore) {
	t.Helper()

	before := ss.GetStatus().GetSynchronization().GetCreatedAt().AsTime()
	h.SynchronizeSecretStore(t, ss)
	h.Eventually(t, "a new Azure Key Vault synchronization to fail", eeharness.SyncBudget,
		func(ctx context.Context) error {
			cur, err := h.EnterpriseC().GetSecretStore(ctx, &metav1.GetOptions{Uid: ss.Metadata.Uid})
			if err != nil {
				return err
			}
			sync := cur.GetStatus().GetSynchronization()
			if sync == nil || !sync.GetCreatedAt().AsTime().After(before) ||
				sync.State != enterprisev1.SecretStore_Status_Synchronization_FAILED ||
				!sync.CompletedAt.IsValid() {
				return errors.New("The new Azure Key Vault synchronization has not failed")
			}
			if len(cur.Status.LastSynchronizations) == 0 ||
				cur.Status.LastSynchronizations[0].State != enterprisev1.SecretStore_Status_Synchronization_FAILED ||
				!cur.Status.LastSynchronizations[0].GetCreatedAt().AsTime().Equal(sync.CreatedAt.AsTime()) ||
				!cur.Status.LastSynchronizations[0].GetCompletedAt().AsTime().Equal(sync.CompletedAt.AsTime()) {
				return errors.New("The failed Azure Key Vault synchronization has no terminal history record")
			}
			return nil
		})
}

func kubernetesSecretStoreSpec() *enterprisev1.SecretStore_Spec {
	return &enterprisev1.SecretStore_Spec{
		Type: &enterprisev1.SecretStore_Spec_Kubernetes_{
			Kubernetes: &enterprisev1.SecretStore_Spec_Kubernetes{},
		},
	}
}
