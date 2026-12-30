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
	"testing"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/cluster/csecretmanv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOperationMetrics(t *testing.T) {
	srv := newSecretManDataTestServer(t)
	m := metricstest.New(t)

	getOperations := func(operation, outcome string) int {
		return int(m.GetValue(metricsee.SecretOperations.Definition,
			metrics.AttrOperation.String(operation), metrics.AttrOutcome.String(outcome)))
	}

	ref := &metav1.ObjectReference{
		Uid:             vutils.UUIDv4(),
		ResourceVersion: vutils.UUIDv7(),
	}

	_, err := srv.GetSecret(t.Context(), &csecretmanv1.GetSecretRequest{SecretRef: ref})
	require.Error(t, err)
	_, err = srv.SetSecret(t.Context(), &csecretmanv1.SetSecretRequest{SecretRef: ref})
	require.Error(t, err)
	assert.Equal(t, 1, getOperations("GET", metrics.OutcomeRejected))
	assert.Equal(t, 1, getOperations("SET", metrics.OutcomeRejected))

	_, err = srv.SetSecret(t.Context(), &csecretmanv1.SetSecretRequest{
		SecretRef: ref, Data: utilrand.GetRandomBytesMust(32),
	})
	require.NoError(t, err)
	_, err = srv.GetSecret(t.Context(), &csecretmanv1.GetSecretRequest{SecretRef: ref})
	require.NoError(t, err)
	_, err = srv.ListSecret(t.Context(), &csecretmanv1.ListSecretRequest{SecretRefs: []*metav1.ObjectReference{ref}})
	require.NoError(t, err)

	{
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err = srv.GetSecret(ctx, &csecretmanv1.GetSecretRequest{SecretRef: ref})
		require.Error(t, err)
		assert.Equal(t, 1, getOperations("GET", metrics.OutcomeCancelled))
	}

	srv.doSetDEKMap(nil)
	_, err = srv.GetSecret(t.Context(), &csecretmanv1.GetSecretRequest{SecretRef: ref})
	require.Error(t, err)
	_, err = srv.ListSecret(t.Context(), &csecretmanv1.ListSecretRequest{SecretRefs: []*metav1.ObjectReference{ref}})
	require.Error(t, err)

	_, err = srv.DeleteSecret(t.Context(), &csecretmanv1.DeleteSecretRequest{SecretRef: ref})
	require.NoError(t, err)

	for _, operation := range []string{"GET", "SET", "LIST", "DELETE"} {
		assert.Equal(t, 1, getOperations(operation, metrics.OutcomeSuccess), operation)
	}
	assert.Equal(t, 1, getOperations("GET", metrics.OutcomeFailure))
	assert.Equal(t, 1, getOperations("LIST", metrics.OutcomeFailure))
	assert.Equal(t, float64(9), m.GetValue(metricsee.SecretOperations.Definition))
}
