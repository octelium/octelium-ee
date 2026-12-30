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
	"testing"
	"time"

	"github.com/go-acme/lego/v5/acme"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
)

func TestGetIssuanceFailureReason(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&storageError{err: errors.New("unavailable")}, "STORAGE"},
		{errors.Wrap(&storageError{err: errors.New("too many requests")}, "wrapped"), "STORAGE"},
		{&acme.ProblemDetails{Type: acme.RateLimitedErrorType}, "RATE_LIMITED"},
		{&acme.ProblemDetails{Type: "urn:ietf:params:acme:error:dns"}, "DNS_CHALLENGE"},
		{errors.New("time limit exceeded: propagation"), "DNS_CHALLENGE"},
		{&permanentError{err: errors.New("The issued Certificate is already expired")}, "OTHER"},
		{errors.New("connection refused"), "OTHER"},
	} {
		assert.Equal(t, tc.want, getIssuanceFailureReason(tc.err), tc.err.Error())
	}
}

func TestAddIssuance(t *testing.T) {
	m := metricstest.New(t)

	addIssuance(t.Context(), nil)
	addIssuance(t.Context(), errors.New("connection refused"))
	addIssuance(t.Context(), context.DeadlineExceeded)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	addIssuance(ctx, errors.New("connection refused"))

	assert.Equal(t, float64(1), m.GetValue(metricsee.CertificateIssuances.Definition,
		metrics.AttrOutcome.String(metrics.OutcomeSuccess)))
	assert.Equal(t, float64(2), m.GetValue(metricsee.CertificateIssuances.Definition,
		metrics.AttrOutcome.String(metrics.OutcomeFailure), metrics.AttrReason.String("OTHER")))
	assert.Equal(t, float64(1), m.GetValue(metricsee.CertificateIssuances.Definition,
		metrics.AttrOutcome.String(metrics.OutcomeCancelled)))
}

func TestIsRenewalOverdue(t *testing.T) {
	now := time.Now()
	day := 24 * time.Hour

	newCrt := func(createdAt time.Duration, info *enterprisev1.Certificate_Status_Info) *enterprisev1.Certificate {
		return &enterprisev1.Certificate{
			Metadata: &metav1.Metadata{CreatedAt: pbutils.Timestamp(now.Add(createdAt))},
			Spec:     &enterprisev1.Certificate_Spec{Mode: enterprisev1.Certificate_Spec_MANAGED},
			Status: &enterprisev1.Certificate_Status{
				CertificateIssuerRef: &metav1.ObjectReference{},
				Info:                 info,
			},
		}
	}
	newInfo := func(notBefore, notAfter time.Duration) *enterprisev1.Certificate_Status_Info {
		return &enterprisev1.Certificate_Status_Info{
			NotBefore: pbutils.Timestamp(now.Add(notBefore)),
			NotAfter:  pbutils.Timestamp(now.Add(notAfter)),
		}
	}
	manual := newCrt(-200*day, newInfo(-90*day, -day))
	manual.Spec.Mode = enterprisev1.Certificate_Spec_MANUAL

	for _, tc := range []struct {
		name string
		crt  *enterprisev1.Certificate
		want bool
	}{
		{"new", newCrt(-time.Hour, nil), false},
		{"never issued", newCrt(-2*day, nil), true},
		{"valid", newCrt(-200*day, newInfo(-10*day, 80*day)), false},
		{"due", newCrt(-200*day, newInfo(-70*day, renewBefore-time.Hour)), false},
		{"overdue", newCrt(-200*day, newInfo(-70*day, renewBefore-25*time.Hour)), true},
		{"expired", newCrt(-200*day, newInfo(-90*day, -time.Hour)), true},
		{"short lifetime", newCrt(-200*day, newInfo(-time.Hour, 6*day)), false},
		{"short lifetime not renewed", newCrt(-200*day, newInfo(-2*day, 4*day)), true},
		{"manual", manual, false},
	} {
		assert.Equal(t, tc.want, isRenewalOverdue(tc.crt, now), tc.name)
	}
}
