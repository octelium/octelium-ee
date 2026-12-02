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
	"slices"
	"strings"
	"testing"

	eeharness "github.com/octelium/octelium-ee/cluster/e2e/harness"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
)

func gcpSecretStore(t *testing.T, h *eeharness.H) *eeharness.GCPKMS {
	t.Helper()

	fixture := h.GCPKMS(t)
	original := h.SecretStore(t, "default")
	t.Cleanup(func() {
		fixture.Reset(t)
		ss := h.SetSecretStoreSpec(t, "default", original.Spec)
		synchronizeCurrentSecretStore(t, h, ss)
	})
	return fixture
}

func testSecretStoreGCPKMS(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	fixture := gcpSecretStore(t, h)
	consumers := []*secretConsumer{newSecretConsumer(t, h), newSecretConsumer(t, h)}

	require.True(t, t.Run("MigrateExistingSecretsWithApplicationDefaultCredentials", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", fixture.SecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		assert.Equal(t, enterprisev1.SecretStore_Status_TYPE_GCP_KMS, h.SecretStore(t, "default").Status.Type)
		requests := fixture.Requests()
		require.NotEmpty(t, requests)
		var encrypts int
		for _, req := range requests {
			assert.True(t, req.Authenticated)
			assert.True(t, req.Checksums)
			assert.Equal(t, codes.OK, req.Code)
			assert.Equal(t, fixture.KeyPath(), req.Key)
			assert.True(t, strings.HasPrefix(req.AAD, "octelium.secretman.kek.gcpkms.v1\x00uid="))
			assert.NotEmpty(t, strings.TrimPrefix(req.AAD, "octelium.secretman.kek.gcpkms.v1\x00uid="))
			if req.Operation == "Encrypt" {
				encrypts++
				assert.Equal(t, fixture.Version(t, fixture.KeyPath()), req.Version)
			}
		}
		require.Positive(t, encrypts)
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
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		for _, consumer := range consumers {
			probeStoredSecret(t, h, consumer)
		}
		require.True(t, slices.ContainsFunc(fixture.Requests()[before:], func(req eeharness.GCPKMSRequest) bool {
			return req.Operation == "Decrypt" && req.Key == fixture.KeyPath() && req.Code == codes.OK
		}))
	}))

	t.Run("AfterRscServerRestart", func(t *testing.T) {
		h.RestartEnterprise(t, "rscserver")
		for _, consumer := range consumers {
			probeStoredSecret(t, h, consumer)
		}
	})

	t.Run("BackToKubernetesWithoutGCP", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		fixture.SetUnauthenticated(true)
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		for _, consumer := range consumers {
			probeStoredSecret(t, h, consumer)
		}
		newSecretConsumer(t, h)
		assert.Len(t, fixture.Requests(), before)
	})
}

func testSecretStoreGCPKMSKeyRotation(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	fixture := gcpSecretStore(t, h)
	consumer := newSecretConsumer(t, h)
	ss := h.SetSecretStoreSpec(t, "default", fixture.SecretStoreSpec())
	synchronizeCurrentSecretStore(t, h, ss)
	oldVersion := fixture.Version(t, fixture.KeyPath())
	nextVersion := fixture.Rotate(t, fixture.KeyPath())
	require.NotEqual(t, oldVersion, nextVersion)

	require.True(t, t.Run("OldCiphertextSurvivesPrimaryVersionRotation", func(t *testing.T) {
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		require.True(t, slices.ContainsFunc(fixture.Requests()[before:], func(req eeharness.GCPKMSRequest) bool {
			return req.Operation == "Decrypt" && req.Version == oldVersion && req.Code == codes.OK
		}))
	}))

	require.True(t, t.Run("SynchronizationRewrapsEveryDataEncryptionKey", func(t *testing.T) {
		synchronizeCurrentSecretStore(t, h, h.SecretStore(t, "default"))
		fixture.SetEnabled(t, oldVersion, false)
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		newSecretConsumer(t, h)
		requests := fixture.Requests()[before:]
		require.NotEmpty(t, requests)
		for _, req := range requests {
			assert.Equal(t, nextVersion, req.Version)
			assert.Equal(t, codes.OK, req.Code)
		}
	}))

	t.Run("RewrappedSecretsMigrateBackToKubernetes", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		fixture.SetEnabled(t, nextVersion, false)
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
	})
}

func testSecretStoreGCPKMSKeyMove(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	fixture := gcpSecretStore(t, h)
	consumer := newSecretConsumer(t, h)
	ss := h.SetSecretStoreSpec(t, "default", fixture.SecretStoreSpec())
	synchronizeCurrentSecretStore(t, h, ss)
	oldVersion := fixture.Version(t, fixture.KeyPath())
	nextKey := fixture.CreateKey(t, "octelium-e2e-next", "europe-west1", "secretman-next", "secretman-next")
	nextVersion := fixture.Version(t, nextKey)
	next := fixture.SecretStoreSpec()
	next.GetGoogleCloudKeyManagementService().Project = "octelium-e2e-next"
	next.GetGoogleCloudKeyManagementService().Location = "europe-west1"
	next.GetGoogleCloudKeyManagementService().KeyRing = "secretman-next"
	next.GetGoogleCloudKeyManagementService().Key = "secretman-next"
	h.SetSecretStoreSpec(t, "default", next)

	require.True(t, t.Run("RestartBeforeSynchronizationUsesOriginalKey", func(t *testing.T) {
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		require.True(t, slices.ContainsFunc(fixture.Requests()[before:], func(req eeharness.GCPKMSRequest) bool {
			return req.Operation == "Decrypt" && req.Key == fixture.KeyPath() && req.Version == oldVersion && req.Code == codes.OK
		}))
	}))

	require.True(t, t.Run("SynchronizationMovesEveryDataEncryptionKeyAcrossProjectsAndLocations", func(t *testing.T) {
		synchronizeCurrentSecretStore(t, h, h.SecretStore(t, "default"))
		fixture.SetEnabled(t, oldVersion, false)
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		newSecretConsumer(t, h)
		requests := fixture.Requests()[before:]
		require.NotEmpty(t, requests)
		for _, req := range requests {
			assert.Equal(t, nextKey, req.Key)
			assert.Equal(t, nextVersion, req.Version)
			assert.Equal(t, codes.OK, req.Code)
		}
	}))

	t.Run("MovedSecretsMigrateBackToKubernetes", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		fixture.SetEnabled(t, nextVersion, false)
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
	})
}

func testSecretStoreGCPKMSFailure(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	fixture := gcpSecretStore(t, h)
	consumer := newSecretConsumer(t, h)

	for _, tc := range []struct {
		name      string
		operation string
		response  string
		code      codes.Code
	}{
		{name: "UnknownKey", code: codes.NotFound},
		{name: "InvalidCredentials", code: codes.Unauthenticated},
		{name: "EncryptPermissionDenied", operation: "Encrypt", code: codes.PermissionDenied},
		{name: "DecryptPermissionDenied", operation: "Decrypt", code: codes.PermissionDenied},
		{name: "DisabledPrimaryVersion", code: codes.FailedPrecondition},
		{name: "EmptyCiphertext", operation: "Encrypt", response: "empty-ciphertext"},
		{name: "MissingKeyVersion", operation: "Encrypt", response: "missing-version"},
		{name: "WrongResponseKey", operation: "Encrypt", response: "wrong-key"},
		{name: "UnverifiedPlaintext", operation: "Encrypt", response: "unverified-plaintext"},
		{name: "UnverifiedAAD", operation: "Encrypt", response: "unverified-aad"},
		{name: "MissingCiphertextChecksum", operation: "Encrypt", response: "missing-checksum"},
		{name: "CorruptCiphertextChecksum", operation: "Encrypt", response: "bad-checksum"},
		{name: "MissingPlaintextChecksum", operation: "Decrypt", response: "missing-checksum"},
		{name: "CorruptPlaintextChecksum", operation: "Decrypt", response: "bad-checksum"},
		{name: "WrongDecryptedPlaintext", operation: "Decrypt", response: "wrong-plaintext"},
	} {
		require.True(t, t.Run(tc.name, func(t *testing.T) {
			spec := fixture.SecretStoreSpec()
			switch tc.name {
			case "UnknownKey":
				spec.GetGoogleCloudKeyManagementService().Key = "nonexistent"
			case "InvalidCredentials":
				fixture.SetUnauthenticated(true)
			case "EncryptPermissionDenied", "DecryptPermissionDenied":
				fixture.SetDeniedOperation(tc.operation)
			case "DisabledPrimaryVersion":
				fixture.SetEnabled(t, fixture.Version(t, fixture.KeyPath()), false)
			default:
				fixture.SetResponse(tc.operation, tc.response)
			}
			before := len(fixture.Requests())
			ss := h.SetSecretStoreSpec(t, "default", spec)
			waitGCPSecretStoreFailure(t, h, ss)
			require.True(t, slices.ContainsFunc(fixture.Requests()[before:], func(req eeharness.GCPKMSRequest) bool {
				return req.Code == tc.code && req.Response == tc.response &&
					(tc.operation == "" || req.Operation == tc.operation)
			}))
			probeStoredSecret(t, h, consumer)

			fixture.Reset(t)
			ss = h.SetSecretStoreSpec(t, "default", fixture.SecretStoreSpec())
			synchronizeCurrentSecretStore(t, h, ss)
			h.RestartEnterprise(t, "secretman")
			probeStoredSecret(t, h, consumer)
			ss = h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
			synchronizeCurrentSecretStore(t, h, ss)
		}))
	}

	for _, tc := range []struct {
		name      string
		operation string
		responses []string
	}{
		{name: "TransientEncryptIntegrityFailuresAreRetried", operation: "Encrypt", responses: []string{"unverified-aad", "bad-checksum"}},
		{name: "TransientDecryptIntegrityFailuresAreRetried", operation: "Decrypt", responses: []string{"missing-checksum", "bad-checksum"}},
		{name: "TransientProviderFailuresAreRetried"},
	} {
		require.True(t, t.Run(tc.name, func(t *testing.T) {
			before := len(fixture.Requests())
			fixture.SetResponses(tc.operation, tc.responses...)
			if tc.operation == "" {
				fixture.SetFailures(codes.Unavailable, codes.DeadlineExceeded)
			}
			ss := h.SetSecretStoreSpec(t, "default", fixture.SecretStoreSpec())
			synchronizeCurrentSecretStore(t, h, ss)
			requests := fixture.Requests()[before:]
			if tc.operation == "" {
				require.GreaterOrEqual(t, len(requests), 3)
				assert.Equal(t, codes.Unavailable, requests[0].Code)
				assert.Equal(t, codes.DeadlineExceeded, requests[1].Code)
				assert.Equal(t, codes.OK, requests[2].Code)
			} else {
				requests = slices.DeleteFunc(requests, func(req eeharness.GCPKMSRequest) bool { return req.Operation != tc.operation })
				require.GreaterOrEqual(t, len(requests), 3)
				assert.Equal(t, tc.responses[0], requests[0].Response)
				assert.Equal(t, tc.responses[1], requests[1].Response)
				assert.Empty(t, requests[2].Response)
			}
			h.RestartEnterprise(t, "secretman")
			probeStoredSecret(t, h, consumer)
			ss = h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
			synchronizeCurrentSecretStore(t, h, ss)
		}))
	}
}

func waitGCPSecretStoreFailure(t *testing.T, h *eeharness.H, ss *enterprisev1.SecretStore) {
	t.Helper()

	before := ss.GetStatus().GetSynchronization().GetCreatedAt().AsTime()
	h.SynchronizeSecretStore(t, ss)
	h.Eventually(t, "a new GCP KMS synchronization to fail", eeharness.SyncBudget,
		func(ctx context.Context) error {
			cur, err := h.EnterpriseC().GetSecretStore(ctx, &metav1.GetOptions{Uid: ss.Metadata.Uid})
			if err != nil {
				return err
			}
			sync := cur.GetStatus().GetSynchronization()
			if sync == nil || !sync.GetCreatedAt().AsTime().After(before) ||
				sync.State != enterprisev1.SecretStore_Status_Synchronization_FAILED ||
				!sync.CompletedAt.IsValid() {
				return errors.New("The new GCP KMS synchronization has not failed")
			}
			if len(cur.Status.LastSynchronizations) == 0 ||
				cur.Status.LastSynchronizations[0].State != enterprisev1.SecretStore_Status_Synchronization_FAILED ||
				!cur.Status.LastSynchronizations[0].GetCreatedAt().AsTime().Equal(sync.CreatedAt.AsTime()) ||
				!cur.Status.LastSynchronizations[0].GetCompletedAt().AsTime().Equal(sync.CompletedAt.AsTime()) {
				return errors.New("The failed GCP KMS synchronization has no terminal history record")
			}
			return nil
		})
}
