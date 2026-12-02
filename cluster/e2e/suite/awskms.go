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
	"strings"
	"testing"

	eeharness "github.com/octelium/octelium-ee/cluster/e2e/harness"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func awsSecretStore(t *testing.T, h *eeharness.H) *eeharness.AWSKMS {
	t.Helper()

	fixture := h.AWSKMS(t)
	original := h.SecretStore(t, "default")
	t.Cleanup(func() {
		fixture.Reset(t)
		ss := h.SetSecretStoreSpec(t, "default", original.Spec)
		synchronizeCurrentSecretStore(t, h, ss)
	})
	return fixture
}

func testSecretStoreAWSKMS(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	fixture := awsSecretStore(t, h)
	consumers := []*secretConsumer{newSecretConsumer(t, h), newSecretConsumer(t, h)}

	require.True(t, t.Run("MigrateExistingSecretsWithProjectedIdentity", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", fixture.SecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		assert.Equal(t, enterprisev1.SecretStore_Status_TYPE_AWS_KMS, h.SecretStore(t, "default").Status.Type)
		require.Positive(t, fixture.Assumptions())
		var encrypts int
		for _, req := range fixture.Requests() {
			if req.Operation == "AssumeRoleWithWebIdentity" {
				assert.Equal(t, fixture.RoleARN, req.RoleARN)
				assert.True(t, strings.HasPrefix(req.SessionName, "octelium-secretman-"))
				continue
			}
			assert.True(t, req.Temporary)
			assert.Equal(t, "v1", req.Context["octelium.secretman.kek.awskms"])
			assert.NotEmpty(t, req.Context["uid"])
			assert.Equal(t, fixture.KeyARN, req.KeyARN)
			assert.Equal(t, fixture.Region, req.Region)
			if req.Operation == "Encrypt" {
				encrypts++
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

	for _, keyID := range []string{
		strings.Split(fixture.KeyARN, "key/")[1], fixture.KeyARN, fixture.Alias, fixture.AliasARN,
	} {
		require.True(t, t.Run("KeyIdentifier/"+keyID, func(t *testing.T) {
			spec := fixture.SecretStoreSpec()
			spec.GetAwsKeyManagementService().KeyID = keyID
			ss := h.SetSecretStoreSpec(t, "default", spec)
			synchronizeCurrentSecretStore(t, h, ss)
			probeStoredSecret(t, h, consumers[0])
		}))
	}

	require.True(t, t.Run("AfterSecretManRestart", func(t *testing.T) {
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		for _, consumer := range consumers {
			probeStoredSecret(t, h, consumer)
		}
		require.True(t, slices.ContainsFunc(fixture.Requests()[before:], func(req eeharness.AWSKMSRequest) bool {
			return req.Operation == "Decrypt" && req.KeyID == fixture.KeyARN && req.Status == http.StatusOK
		}))
	}))

	t.Run("AfterRscServerRestart", func(t *testing.T) {
		h.RestartEnterprise(t, "rscserver")
		for _, consumer := range consumers {
			probeStoredSecret(t, h, consumer)
		}
	})

	require.True(t, t.Run("DefaultCredentialsWithoutRoleARN", func(t *testing.T) {
		before := len(fixture.Requests())
		assumptions := fixture.Assumptions()
		spec := fixture.SecretStoreSpec()
		spec.GetAwsKeyManagementService().RoleARN = ""
		ss := h.SetSecretStoreSpec(t, "default", spec)
		synchronizeCurrentSecretStore(t, h, ss)
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumers[0])
		assert.Equal(t, assumptions, fixture.Assumptions())
		requests := fixture.Requests()[before:]
		require.NotEmpty(t, requests)
		for _, req := range requests {
			assert.False(t, req.Temporary)
			assert.Equal(t, http.StatusOK, req.Status)
		}
	}))

	t.Run("BackToKubernetesWithoutAWS", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		fixture.SetUnavailable(true)
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		for _, consumer := range consumers {
			probeStoredSecret(t, h, consumer)
		}
		newSecretConsumer(t, h)
		assert.Len(t, fixture.Requests(), before)
	})
}

func testSecretStoreAWSKMSAliasRotation(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	fixture := awsSecretStore(t, h)
	consumer := newSecretConsumer(t, h)
	ss := h.SetSecretStoreSpec(t, "default", fixture.SecretStoreSpec())
	synchronizeCurrentSecretStore(t, h, ss)
	nextKey := fixture.CreateKey(t, fixture.Region)
	fixture.UpdateAlias(t, nextKey)

	require.True(t, t.Run("OldCiphertextSurvivesAliasRetargeting", func(t *testing.T) {
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		require.True(t, slices.ContainsFunc(fixture.Requests()[before:], func(req eeharness.AWSKMSRequest) bool {
			return req.Operation == "Decrypt" && req.KeyID == fixture.KeyARN && req.Status == http.StatusOK
		}))
	}))

	require.True(t, t.Run("SynchronizationRewrapsEveryDataEncryptionKey", func(t *testing.T) {
		synchronizeCurrentSecretStore(t, h, h.SecretStore(t, "default"))
		fixture.SetEnabled(t, fixture.KeyARN, false)
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		newSecretConsumer(t, h)
		require.True(t, slices.ContainsFunc(fixture.Requests()[before:], func(req eeharness.AWSKMSRequest) bool {
			return req.Operation == "Decrypt" && req.KeyID == nextKey && req.Status == http.StatusOK
		}))
		for _, req := range fixture.Requests()[before:] {
			if req.Operation == "Decrypt" {
				assert.Equal(t, nextKey, req.KeyID)
				assert.Equal(t, http.StatusOK, req.Status)
			}
		}
	}))

	t.Run("RewrappedSecretsMigrateBackToKubernetes", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		fixture.SetEnabled(t, nextKey, false)
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
	})
}

func testSecretStoreAWSKMSKeyMove(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	fixture := awsSecretStore(t, h)
	consumer := newSecretConsumer(t, h)
	ss := h.SetSecretStoreSpec(t, "default", fixture.SecretStoreSpec())
	synchronizeCurrentSecretStore(t, h, ss)
	nextRegion := "eu-west-1"
	nextKey := fixture.CreateKey(t, nextRegion)
	next := fixture.SecretStoreSpec()
	next.GetAwsKeyManagementService().KeyID = nextKey
	next.GetAwsKeyManagementService().Region = nextRegion
	h.SetSecretStoreSpec(t, "default", next)

	require.True(t, t.Run("RestartBeforeSynchronizationUsesOriginalKeyAndRegion", func(t *testing.T) {
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		require.True(t, slices.ContainsFunc(fixture.Requests()[before:], func(req eeharness.AWSKMSRequest) bool {
			return req.Operation == "Decrypt" && req.KeyID == fixture.KeyARN &&
				req.Region == fixture.Region && req.Status == http.StatusOK
		}))
	}))

	require.True(t, t.Run("SynchronizationMovesEveryDataEncryptionKey", func(t *testing.T) {
		synchronizeCurrentSecretStore(t, h, h.SecretStore(t, "default"))
		fixture.SetEnabled(t, fixture.KeyARN, false)
		before := len(fixture.Requests())
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
		newSecretConsumer(t, h)
		require.True(t, slices.ContainsFunc(fixture.Requests()[before:], func(req eeharness.AWSKMSRequest) bool {
			return req.Operation == "Decrypt" && req.KeyID == nextKey && req.Status == http.StatusOK
		}))
		for _, req := range fixture.Requests()[before:] {
			if req.Operation == "Decrypt" {
				assert.Equal(t, nextKey, req.KeyID)
				assert.Equal(t, nextRegion, req.Region)
				assert.Equal(t, http.StatusOK, req.Status)
			}
		}
	}))

	t.Run("MovedSecretsMigrateBackToKubernetes", func(t *testing.T) {
		ss := h.SetSecretStoreSpec(t, "default", kubernetesSecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		fixture.SetUnavailable(true)
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
	})
}

func testSecretStoreAWSKMSFailure(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)
	fixture := awsSecretStore(t, h)
	consumer := newSecretConsumer(t, h)

	for _, name := range []string{
		"UnknownKey", "UnknownRole", "TrustSubjectMismatch", "EncryptPermissionDenied", "DecryptPermissionDenied",
		"DisabledKey", "EmptyCiphertext", "InvalidKeyARN", "EmptyPlaintext", "ProviderUnavailable",
	} {
		require.True(t, t.Run(name, func(t *testing.T) {
			spec := fixture.SecretStoreSpec()
			switch name {
			case "UnknownKey":
				spec.GetAwsKeyManagementService().KeyID = "alias/nonexistent"
			case "UnknownRole":
				spec.GetAwsKeyManagementService().RoleARN = fixture.RoleARN + "-missing"
			case "TrustSubjectMismatch":
				fixture.SetTrustSubject(t, "system:serviceaccount:octelium:other")
			case "EncryptPermissionDenied":
				fixture.SetRoleActions(t, "kms:Decrypt")
			case "DecryptPermissionDenied":
				fixture.SetRoleActions(t, "kms:Encrypt")
			case "DisabledKey":
				fixture.SetEnabled(t, fixture.KeyARN, false)
			case "EmptyCiphertext":
				fixture.SetResponse("empty-ciphertext")
			case "InvalidKeyARN":
				fixture.SetResponse("invalid-key-arn")
			case "EmptyPlaintext":
				fixture.SetResponse("empty-plaintext")
			case "ProviderUnavailable":
				fixture.SetUnavailable(true)
			}
			ss := h.SetSecretStoreSpec(t, "default", spec)
			waitAWSSecretStoreFailure(t, h, ss)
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

	t.Run("ThrottlingAndProviderFailuresAreRetried", func(t *testing.T) {
		before := len(fixture.Requests())
		fixture.SetFailures("ThrottlingException", "KMSInternalException")
		ss := h.SetSecretStoreSpec(t, "default", fixture.SecretStoreSpec())
		synchronizeCurrentSecretStore(t, h, ss)
		requests := slices.DeleteFunc(fixture.Requests()[before:], func(req eeharness.AWSKMSRequest) bool {
			return req.Operation != "Encrypt"
		})
		require.GreaterOrEqual(t, len(requests), 3)
		assert.Equal(t, "ThrottlingException", requests[0].Error)
		assert.Equal(t, "KMSInternalException", requests[1].Error)
		assert.Equal(t, http.StatusOK, requests[2].Status)
		h.RestartEnterprise(t, "secretman")
		probeStoredSecret(t, h, consumer)
	})
}

func waitAWSSecretStoreFailure(t *testing.T, h *eeharness.H, ss *enterprisev1.SecretStore) {
	t.Helper()

	before := ss.GetStatus().GetSynchronization().GetCreatedAt().AsTime()
	h.SynchronizeSecretStore(t, ss)
	h.Eventually(t, "a new AWS KMS synchronization to fail", eeharness.SyncBudget,
		func(ctx context.Context) error {
			cur, err := h.EnterpriseC().GetSecretStore(ctx, &metav1.GetOptions{Uid: ss.Metadata.Uid})
			if err != nil {
				return err
			}
			sync := cur.GetStatus().GetSynchronization()
			if sync == nil || !sync.GetCreatedAt().AsTime().After(before) ||
				sync.State != enterprisev1.SecretStore_Status_Synchronization_FAILED ||
				!sync.CompletedAt.IsValid() {
				return errors.New("The new AWS KMS synchronization has not failed")
			}
			if len(cur.Status.LastSynchronizations) == 0 ||
				cur.Status.LastSynchronizations[0].State != enterprisev1.SecretStore_Status_Synchronization_FAILED ||
				!cur.Status.LastSynchronizations[0].GetCreatedAt().AsTime().Equal(sync.CreatedAt.AsTime()) ||
				!cur.Status.LastSynchronizations[0].GetCompletedAt().AsTime().Equal(sync.CompletedAt.AsTime()) {
				return errors.New("The failed AWS KMS synchronization has no terminal history record")
			}
			return nil
		})
}
