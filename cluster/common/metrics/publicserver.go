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

var IntegrationCallbacks = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.integration.callbacks",
	Unit: "{callback}",
	Description: "Number of requests that external systems sent to an Integration. " +
		"The type is left out when the request does not belong to an Integration.",
	Components: []string{componentPublicServer},
	Attributes: []attribute.Key{AttrIntegrationType, metrics.AttrOutcome, metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrReason: {IntegrationCallbackReasonUnauthenticated,
			IntegrationCallbackReasonNotAccepted},
	},
})

const (
	IntegrationCallbackReasonUnauthenticated = "UNAUTHENTICATED"
	IntegrationCallbackReasonNotAccepted     = "NOT_ACCEPTED"
)
