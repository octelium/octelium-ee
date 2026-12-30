// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package ingress

import (
	"context"

	"github.com/octelium/octelium-ee/cluster/common/accessintg"
	"github.com/octelium/octelium-ee/cluster/common/accessintg/registry"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
)

func addCallback(ctx context.Context,
	integration *accessv1.Integration, res *accessintg.ActionResult, err error) {
	var attrs []attribute.KeyValue
	if integration != nil {
		attrs = append(attrs, metricsee.AttrIntegrationType.String(registry.TypeOf(integration).String()))
	}

	outcome, reason := getCallbackOutcome(ctx, res, err)
	attrs = append(attrs, metrics.AttrOutcome.String(outcome))
	if reason != "" {
		attrs = append(attrs, metrics.AttrReason.String(reason))
	}

	metricsee.IntegrationCallbacks.Add(ctx, 1, attrs...)
}

func getCallbackOutcome(ctx context.Context, res *accessintg.ActionResult, err error) (string, string) {
	switch {
	case err == nil && res != nil && !res.IsAccepted:
		return metrics.OutcomeRejected, metricsee.IntegrationCallbackReasonNotAccepted
	case err == nil:
		return metrics.OutcomeSuccess, ""
	case IsAuthError(err):
		return metrics.OutcomeRejected, metricsee.IntegrationCallbackReasonUnauthenticated
	case ctx.Err() == context.Canceled:
		return metrics.OutcomeCancelled, ""
	default:
		return metrics.OutcomeFailure, ""
	}
}
