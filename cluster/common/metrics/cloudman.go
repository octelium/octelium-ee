// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metrics

import (
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
)

var CertificateIssuances = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.certificate.issuances",
	Unit: "{issuance}",
	Description: "Number of attempts to issue or renew a managed Certificate. " +
		"A Certificate that was issued but could not be stored is a failure.",
	Components: []string{componentCloudMan},
	Attributes: []attribute.Key{metrics.AttrOutcome, metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrOutcome: {metrics.OutcomeSuccess, metrics.OutcomeFailure, metrics.OutcomeCancelled},
		metrics.AttrReason: {CertificateIssuanceReasonRateLimited, CertificateIssuanceReasonDNSChallenge,
			CertificateIssuanceReasonStorage, CertificateIssuanceReasonOther},
	},
})

const (
	CertificateIssuanceReasonRateLimited  = "RATE_LIMITED"
	CertificateIssuanceReasonDNSChallenge = "DNS_CHALLENGE"
	CertificateIssuanceReasonStorage      = "STORAGE"
	CertificateIssuanceReasonOther        = "OTHER"
)

var CertificateRenewalOverdueCount = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name: "octelium.certificate.renewal.overdue.count",
	Unit: "{certificate}",
	Description: "Current number of managed Certificates that should have been issued or renewed " +
		"more than a day ago.",
	Components: []string{componentCloudMan},
})
