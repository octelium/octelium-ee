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

var NotificationDeliveries = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.notification.deliveries",
	Unit: "{delivery}",
	Description: "Number of final results of notification deliveries. Retries and test deliveries are left out. " +
		"CANCELLED means that a Notification was deleted, or was disabled or suspended for too long.",
	Components: []string{componentNotificationMan},
	Attributes: []attribute.Key{metrics.AttrOutcome},
	Values: metrics.Values{
		metrics.AttrOutcome: {metrics.OutcomeSuccess, metrics.OutcomeFailure, metrics.OutcomeCancelled},
	},
})

var NotificationDrops = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.notification.drops",
	Unit: "{event}",
	Description: "Number of events that a Notification did not get. An interruption of the event source " +
		"counts as one for each Notification, because the number of missed events is not known.",
	Components: []string{componentNotificationMan},
	Attributes: []attribute.Key{metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrReason: {NotificationDropReasonSourceTrimmed,
			NotificationDropReasonSourceInterrupted, NotificationDropReasonQueueFull,
			NotificationDropReasonSuspended, NotificationDropReasonInvalidEvent},
	},
})

const (
	NotificationDropReasonSourceTrimmed     = "SOURCE_TRIMMED"
	NotificationDropReasonSourceInterrupted = "SOURCE_INTERRUPTED"
	NotificationDropReasonQueueFull         = "QUEUE_FULL"
	NotificationDropReasonSuspended         = "SUSPENDED"
	NotificationDropReasonInvalidEvent      = "INVALID_EVENT"
)
