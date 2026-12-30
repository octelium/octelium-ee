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
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/secretman/secretman/stores"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/pkg/grpcerr"
)

type measuredStore struct {
	stores.Store
}

func (s *measuredStore) Encrypt(ctx context.Context, uid string, plaintext []byte) ([]byte, error) {
	startedAt := time.Now()
	ret, err := s.Store.Encrypt(ctx, uid, plaintext)
	metricsee.SecretStoreDuration.RecordSince(ctx, startedAt, metrics.AttrOutcome.String(getOutcome(ctx, err)))

	return ret, err
}

func (s *measuredStore) Decrypt(ctx context.Context, uid string, ciphertext []byte) ([]byte, error) {
	startedAt := time.Now()
	ret, err := s.Store.Decrypt(ctx, uid, ciphertext)
	metricsee.SecretStoreDuration.RecordSince(ctx, startedAt, metrics.AttrOutcome.String(getOutcome(ctx, err)))

	return ret, err
}

func addOperation(ctx context.Context, operation string, err error) {
	metricsee.SecretOperations.Add(ctx, 1,
		metrics.AttrOperation.String(operation), metrics.AttrOutcome.String(getOutcome(ctx, err)))
}

func getOutcome(ctx context.Context, err error) string {
	switch {
	case err == nil:
		return metrics.OutcomeSuccess
	case ctx.Err() == context.Canceled:
		return metrics.OutcomeCancelled
	case grpcerr.IsNotFound(err), grpcerr.IsInvalidArg(err):
		return metrics.OutcomeRejected
	default:
		return metrics.OutcomeFailure
	}
}
