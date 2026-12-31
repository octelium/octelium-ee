// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metrics

import (
	"slices"

	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
)

const (
	AttrAccessRequestStatus   = attribute.Key("octelium.access_request.status")
	AttrAccessRequestPhase    = attribute.Key("octelium.access_request.phase")
	AttrDeviceManagerType     = attribute.Key("octelium.device_manager.type")
	AttrDeviceBindingValidity = attribute.Key("octelium.device.binding.validity")
	AttrIntegrationType       = attribute.Key("octelium.integration.type")
)

var AccessRequestTransitions = metrics.NewCounter(&metrics.Opts{
	Name:        "octelium.access_request.transitions",
	Unit:        "{transition}",
	Description: "Number of times that an access Request reached a status, with the reason.",
	Components:  []string{componentNocturne},
	Attributes:  []attribute.Key{AttrAccessRequestStatus, metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrReason: metrics.EnumValues(accessv1.Request_Status_State_REASON_UNSET),
	},
})

var AccessRequestPendingCount = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name:        "octelium.access_request.pending.count",
	Unit:        "{request}",
	Description: "Number of access Requests that wait for a decision.",
	Components:  []string{componentNocturne},
})

var AccessRequestGrantOverdueCount = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name: "octelium.access_request.grant.overdue.count",
	Unit: "{grant}",
	Description: "Number of approved grants that are not active 10 minutes after their start, " +
		"and of ended grants that could not be removed.",
	Components: []string{componentNocturne},
	Attributes: []attribute.Key{AttrAccessRequestPhase},
})

const (
	AccessRequestPhaseActivate = "ACTIVATE"
	AccessRequestPhaseRemove   = "REMOVE"
)

var RiskActionTransitions = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.risk.action.transitions",
	Unit: "{transition}",
	Description: "Number of times that a ResponseAction reached a state. " +
		"Simulated ResponseActions are left out.",
	Components: []string{componentNocturne},
	Attributes: []attribute.Key{AttrRiskActionEffect, AttrRiskActionState},
	Values: metrics.Values{
		AttrRiskActionState: slices.DeleteFunc(metrics.EnumValues(riskv1.ResponseAction_Status_STATE_UNSET),
			func(state string) bool {
				return state == riskv1.ResponseAction_Status_SIMULATED.String()
			}),
	},
})

var RiskActionOverdueCount = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name: "octelium.risk.action.overdue.count",
	Unit: "{action}",
	Description: "Number of ResponseActions that are still not applied, or not reverted, " +
		"3 minutes after they should have been.",
	Components: []string{componentNocturne},
	Attributes: []attribute.Key{AttrRiskActionPhase},
})

const (
	RiskActionPhaseApply  = "APPLY"
	RiskActionPhaseRevert = "REVERT"
)

var DeviceManagerPolls = metrics.NewCounter(&metrics.Opts{
	Name:        "octelium.device_manager.polls",
	Unit:        "{poll}",
	Description: "Number of times that the inventory of a DeviceManager was read.",
	Components:  []string{componentNocturne},
	Attributes:  []attribute.Key{AttrDeviceManagerType, metrics.AttrOutcome},
	Values: metrics.Values{
		metrics.AttrOutcome: {metrics.OutcomeSuccess, metrics.OutcomeFailure},
	},
})

var DeviceManagerInventoryAge = metrics.NewObservableGauge[float64](&metrics.Opts{
	Name: "octelium.device_manager.inventory.age",
	Unit: "s",
	Description: "Time since the inventory of a DeviceManager was last read, or since the DeviceManager was created " +
		"if it never was. It is the maximum over all enabled DeviceManagers of a type.",
	Components: []string{componentNocturne},
	Attributes: []attribute.Key{AttrDeviceManagerType},
})

var DeviceBindingCount = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name: "octelium.device.binding.count",
	Unit: "{device}",
	Description: "Number of Devices that are linked to an inventory entry of a DeviceManager. " +
		"The posture is only used while the link is VALID.",
	Components: []string{componentNocturne},
	Attributes: []attribute.Key{AttrDeviceBindingValidity},
})

var AuthenticationEventExportFailures = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.authentication.event.export.failures",
	Unit: "{failure}",
	Description: "Number of failures while authentication logs are forwarded. A failed EXPORT is repeated, " +
		"DECODE means a lost log and ACKNOWLEDGE a possible duplicate.",
	Components: []string{componentNocturne},
	Attributes: []attribute.Key{metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrReason: {AuthenticationExportFailureReasonExport,
			AuthenticationExportFailureReasonDecode, AuthenticationExportFailureReasonAcknowledge},
	},
})

const (
	AuthenticationExportFailureReasonExport      = "EXPORT"
	AuthenticationExportFailureReasonDecode      = "DECODE"
	AuthenticationExportFailureReasonAcknowledge = "ACKNOWLEDGE"
)

var IntegrationDeliveries = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.integration.deliveries",
	Unit: "{delivery}",
	Description: "Number of attempts to show an access Request in an Integration. " +
		"A failed delivery is repeated later.",
	Components: []string{componentNocturne},
	Attributes: []attribute.Key{AttrIntegrationType, metrics.AttrOutcome},
	Values: metrics.Values{
		metrics.AttrOutcome: {metrics.OutcomeSuccess, metrics.OutcomeFailure},
	},
})
