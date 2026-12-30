// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package acmec

import (
	"context"
	stderrors "errors"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
)

const renewalOverdueAfter = 24 * time.Hour

type storageError struct {
	err error
}

func (e *storageError) Error() string {
	return e.err.Error()
}

func (e *storageError) Unwrap() error {
	return e.err
}

func (c *Controller) observeMetrics() {
	metricsee.CertificateRenewalOverdueCount.Observe(func(observe metrics.ObserveFn[int64]) {
		if val := c.overdueRenewals.Load(); val != nil {
			observe(*val)
		}
	})
}

func isRenewalOverdue(crt *enterprisev1.Certificate, now time.Time) bool {
	if !isACMECertificate(crt) {
		return false
	}

	dueAt := crt.Metadata.CreatedAt.AsTime()
	if info := crt.Status.Info; info.GetNotAfter() != nil {
		dueAt = info.NotAfter.AsTime().Add(-renewBefore)
		if notBefore := info.NotBefore.AsTime(); dueAt.Before(notBefore) {
			dueAt = notBefore
		}
	}

	return now.After(dueAt.Add(renewalOverdueAfter))
}

func addIssuance(ctx context.Context, err error) {
	var attrs []attribute.KeyValue
	switch {
	case err == nil:
		attrs = append(attrs, metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	case ctx.Err() == context.Canceled:
		attrs = append(attrs, metrics.AttrOutcome.String(metrics.OutcomeCancelled))
	default:
		attrs = append(attrs, metrics.AttrOutcome.String(metrics.OutcomeFailure),
			metrics.AttrReason.String(getIssuanceFailureReason(err)))
	}

	metricsee.CertificateIssuances.Add(ctx, 1, attrs...)
}

func getIssuanceFailureReason(err error) string {
	var storage *storageError

	switch {
	case stderrors.As(err, &storage):
		return metricsee.CertificateIssuanceReasonStorage
	case isRateLimited(err):
		return metricsee.CertificateIssuanceReasonRateLimited
	case isDNSChallengeError(err):
		return metricsee.CertificateIssuanceReasonDNSChallenge
	default:
		return metricsee.CertificateIssuanceReasonOther
	}
}
