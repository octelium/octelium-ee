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

	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
)

const (
	AttrRiskSeverity     = attribute.Key("octelium.risk.severity")
	AttrRiskActionEffect = attribute.Key("octelium.risk.action.effect")
	AttrRiskActionState  = attribute.Key("octelium.risk.action.state")
	AttrRiskActionPhase  = attribute.Key("octelium.risk.action.phase")
)

var RiskSourceLag = metrics.NewObservableGauge[float64](&metrics.Opts{
	Name: "octelium.risk.source.lag",
	Unit: "s",
	Description: "How far the risk engine is behind the logs. It evaluates logs about one minute late by design, " +
		"no detections mean no threats only while this stays small.",
	Components: []string{componentRiskMan},
	Attributes: []attribute.Key{metrics.AttrLogType},
	Values: metrics.Values{
		metrics.AttrLogType: metrics.EnumValues(riskv1.Event_KIND_UNSET),
	},
})

var RiskSourceGaps = metrics.NewCounter(&metrics.Opts{
	Name:        "octelium.risk.source.gaps",
	Unit:        "{gap}",
	Description: "Number of times that logs were gone before the risk engine could read them.",
	Components:  []string{componentRiskMan},
	Attributes:  []attribute.Key{metrics.AttrLogType, metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrLogType: metrics.EnumValues(riskv1.Event_KIND_UNSET),
		metrics.AttrReason:  metrics.EnumValues(riskv1.GetStatusResponse_Source_Gap_REASON_UNSET),
	},
})

var RiskDetections = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.risk.detections",
	Unit: "{detection}",
	Description: "Number of new Detections by severity. " +
		"Detections of DetectionRules in the SIGNAL and TEST modes are left out.",
	Components: []string{componentRiskMan},
	Attributes: []attribute.Key{AttrRiskSeverity},
})

var RiskResponseDecisions = metrics.NewCounter(&metrics.Opts{
	Name:        "octelium.risk.response.decisions",
	Unit:        "{decision}",
	Description: "Number of ResponsePolicy matches by what the risk engine decided to do.",
	Components:  []string{componentRiskMan},
	Attributes:  []attribute.Key{metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrReason: slices.Concat(
			metrics.EnumValues(riskv1.Detection_Status_Response_SKIP_REASON_UNSET),
			[]string{
				riskv1.ResponseAction_Status_SIMULATED.String(),
				riskv1.ResponseAction_Status_APPROVED.String(),
				riskv1.ResponseAction_Status_PENDING_APPROVAL.String(),
			}),
	},
})

var RiskRuleRuns = metrics.NewCounter(&metrics.Opts{
	Name:        "octelium.risk.rule.runs",
	Unit:        "{run}",
	Description: "Number of DetectionRule evaluations by their result.",
	Components:  []string{componentRiskMan},
	Attributes:  []attribute.Key{metrics.AttrOutcome},
	Values: metrics.Values{
		metrics.AttrOutcome: {metrics.OutcomeSuccess, metrics.OutcomeFailure},
	},
})

var RiskRuleDuration = metrics.NewHistogram(&metrics.Opts{
	Name:        "octelium.risk.rule.duration",
	Unit:        "s",
	Description: "Duration of the DetectionRule evaluations. An evaluation is stopped after 30 seconds.",
	Components:  []string{componentRiskMan},
})

var RiskRuleBehindCount = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name: "octelium.risk.rule.behind.count",
	Unit: "{rule}",
	Description: "Number of DetectionRules that have not evaluated all available logs, " +
		"because their last run failed or could not catch up.",
	Components: []string{componentRiskMan},
})
