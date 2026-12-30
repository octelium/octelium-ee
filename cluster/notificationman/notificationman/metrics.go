// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"context"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/metrics"
)

func addDeliveries(ctx context.Context, state enterprisev1.NotificationDelivery_State, count int64) {
	if count < 1 {
		return
	}

	var outcome string
	switch state {
	case enterprisev1.NotificationDelivery_SUCCEEDED:
		outcome = metrics.OutcomeSuccess
	case enterprisev1.NotificationDelivery_FAILED:
		outcome = metrics.OutcomeFailure
	case enterprisev1.NotificationDelivery_CANCELLED:
		outcome = metrics.OutcomeCancelled
	default:
		return
	}

	metricsee.NotificationDeliveries.Add(ctx, count, metrics.AttrOutcome.String(outcome))
}

func addDrops(ctx context.Context, reason string, count int) {
	if count < 1 {
		return
	}

	metricsee.NotificationDrops.Add(ctx, int64(count), metrics.AttrReason.String(reason))
}
