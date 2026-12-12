// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskutils

import (
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
)

func minutes(arg uint32) *metav1.Duration {
	return &metav1.Duration{
		Type: &metav1.Duration_Minutes{
			Minutes: arg,
		},
	}
}

var templates = []*riskv1.DetectionTemplate{
	{
		Name:        "brute-force-then-success",
		DisplayName: "Brute force followed by a success",
		Description: "Repeated authentication failures of a User followed by a successful authentication within an hour.",
		Spec: &riskv1.Detection_Spec{
			Severity: riskv1.Severity_HIGH,
			Category: riskv1.Detection_Spec_AUTHENTICATION,
			Interval: minutes(5),
			Type: &riskv1.Detection_Spec_Sequence_{
				Sequence: &riskv1.Detection_Spec_Sequence{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Steps: []*riskv1.Detection_Spec_Sequence_Step{
						{
							Filter: &riskv1.EventFilter{
								Kinds:    []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION},
								Outcomes: []riskv1.Event_Outcome{riskv1.Event_FAILURE},
							},
							MinCount: 5,
						},
						{
							Filter: &riskv1.EventFilter{
								Kinds:    []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION},
								Outcomes: []riskv1.Event_Outcome{riskv1.Event_SUCCESS},
							},
						},
					},
					MaxSpan: minutes(60),
				},
			},
		},
	},
	{
		Name:        "password-spray",
		DisplayName: "Password spray from a single source",
		Description: "Authentication failures against many distinct Users from the same source IP address.",
		Spec: &riskv1.Detection_Spec{
			Severity: riskv1.Severity_HIGH,
			Category: riskv1.Detection_Spec_AUTHENTICATION,
			Interval: minutes(10),
			Filter: &riskv1.EventFilter{
				Kinds:    []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION},
				Outcomes: []riskv1.Event_Outcome{riskv1.Event_FAILURE},
			},
			Type: &riskv1.Detection_Spec_Threshold_{
				Threshold: &riskv1.Detection_Spec_Threshold{
					GroupBy: []riskv1.Event_Field{riskv1.Event_SOURCE_IP},
					Conditions: []*riskv1.Detection_Spec_Threshold_Condition{
						{
							Aggregation: riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT,
							Field:       riskv1.Event_USER,
							Min:         10,
						},
					},
				},
			},
		},
	},
	{
		Name:        "authentication-failure-burst",
		DisplayName: "Authentication failure burst",
		Description: "A burst of authentication failures for a single User.",
		Spec: &riskv1.Detection_Spec{
			Severity: riskv1.Severity_MEDIUM,
			Category: riskv1.Detection_Spec_AUTHENTICATION,
			Interval: minutes(15),
			Filter: &riskv1.EventFilter{
				Kinds:    []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION},
				Outcomes: []riskv1.Event_Outcome{riskv1.Event_FAILURE},
			},
			Type: &riskv1.Detection_Spec_Threshold_{
				Threshold: &riskv1.Detection_Spec_Threshold{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Conditions: []*riskv1.Detection_Spec_Threshold_Condition{
						{
							Aggregation: riskv1.Detection_Spec_Threshold_Condition_COUNT,
							Min:         20,
						},
					},
				},
			},
		},
	},
	{
		Name:        "impossible-travel",
		DisplayName: "Impossible travel",
		Description: "Two successful authentications of a User from locations too far apart for the time between them.",
		Spec: &riskv1.Detection_Spec{
			Severity: riskv1.Severity_HIGH,
			Category: riskv1.Detection_Spec_AUTHENTICATION,
			Interval: minutes(5),
			Type: &riskv1.Detection_Spec_ImpossibleTravel_{
				ImpossibleTravel: &riskv1.Detection_Spec_ImpossibleTravel{},
			},
		},
	},
	{
		Name:        "new-country",
		DisplayName: "Authentication from a new country",
		Description: "A User successfully authenticates from a country not seen for that User during the learning period.",
		Spec: &riskv1.Detection_Spec{
			Severity: riskv1.Severity_MEDIUM,
			Category: riskv1.Detection_Spec_AUTHENTICATION,
			Interval: minutes(10),
			Filter: &riskv1.EventFilter{
				Kinds:    []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION},
				Outcomes: []riskv1.Event_Outcome{riskv1.Event_SUCCESS},
			},
			Type: &riskv1.Detection_Spec_NewValue_{
				NewValue: &riskv1.Detection_Spec_NewValue{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Fields:  []riskv1.Event_Field{riskv1.Event_COUNTRY},
				},
			},
		},
	},
	{
		Name:        "denied-access-breadth",
		DisplayName: "Denied access across many Services",
		Description: "A User is denied access to many distinct Services in a short period of time.",
		Spec: &riskv1.Detection_Spec{
			Severity: riskv1.Severity_MEDIUM,
			Category: riskv1.Detection_Spec_ACCESS,
			Interval: minutes(15),
			Filter: &riskv1.EventFilter{
				Kinds:    []riskv1.Event_Kind{riskv1.Event_ACCESS},
				Outcomes: []riskv1.Event_Outcome{riskv1.Event_DENIED},
			},
			Type: &riskv1.Detection_Spec_Threshold_{
				Threshold: &riskv1.Detection_Spec_Threshold{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Conditions: []*riskv1.Detection_Spec_Threshold_Condition{
						{
							Aggregation: riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT,
							Field:       riskv1.Event_SERVICE,
							Min:         5,
						},
					},
				},
			},
		},
	},
	{
		Name:        "llm-guardrail-violations",
		DisplayName: "Repeated LLM guardrail violations",
		Description: "A User repeatedly triggers denying guardrails of LLM Services, on either the request or the response.",
		Spec: &riskv1.Detection_Spec{
			Severity: riskv1.Severity_MEDIUM,
			Category: riskv1.Detection_Spec_AI,
			Interval: minutes(60),
			Filter: &riskv1.EventFilter{
				Kinds: []riskv1.Event_Kind{riskv1.Event_ACCESS},
				Modes: []corev1.Service_Spec_Mode{corev1.Service_Spec_LLM},
				Flags: []riskv1.Event_Flag{riskv1.Event_GUARDRAIL_DENIED},
			},
			Type: &riskv1.Detection_Spec_Threshold_{
				Threshold: &riskv1.Detection_Spec_Threshold{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Conditions: []*riskv1.Detection_Spec_Threshold_Condition{
						{
							Aggregation: riskv1.Detection_Spec_Threshold_Condition_COUNT,
							Min:         5,
						},
					},
				},
			},
		},
	},
	{
		Name:        "mcp-tool-errors",
		DisplayName: "MCP tool and protocol error burst",
		Description: "A User causes many MCP tool or protocol errors on the same Service.",
		Spec: &riskv1.Detection_Spec{
			Severity: riskv1.Severity_LOW,
			Category: riskv1.Detection_Spec_AI,
			Interval: minutes(60),
			Filter: &riskv1.EventFilter{
				Kinds: []riskv1.Event_Kind{riskv1.Event_ACCESS},
				Modes: []corev1.Service_Spec_Mode{corev1.Service_Spec_MCP},
				Flags: []riskv1.Event_Flag{riskv1.Event_TOOL_ERROR, riskv1.Event_PROTOCOL_ERROR},
			},
			Type: &riskv1.Detection_Spec_Threshold_{
				Threshold: &riskv1.Detection_Spec_Threshold{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER, riskv1.Event_SERVICE},
					Conditions: []*riskv1.Detection_Spec_Threshold_Condition{
						{
							Aggregation: riskv1.Detection_Spec_Threshold_Condition_COUNT,
							Min:         20,
						},
					},
				},
			},
		},
	},
	{
		Name:        "bulk-deletions",
		DisplayName: "Bulk resource deletions",
		Description: "A User deletes many distinct Cluster resources in a short period of time.",
		Spec: &riskv1.Detection_Spec{
			Severity: riskv1.Severity_HIGH,
			Category: riskv1.Detection_Spec_ADMINISTRATION,
			Interval: minutes(15),
			Filter: &riskv1.EventFilter{
				Kinds:   []riskv1.Event_Kind{riskv1.Event_AUDIT},
				Actions: []string{"Delete*"},
			},
			Type: &riskv1.Detection_Spec_Threshold_{
				Threshold: &riskv1.Detection_Spec_Threshold{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Conditions: []*riskv1.Detection_Spec_Threshold_Condition{
						{
							Aggregation: riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT,
							Field:       riskv1.Event_TARGET,
							Min:         20,
						},
					},
				},
			},
		},
	},
}

func GetTemplates() []*riskv1.DetectionTemplate {
	ret := make([]*riskv1.DetectionTemplate, 0, len(templates))
	for _, tmpl := range templates {
		ret = append(ret, pbutils.Clone(tmpl).(*riskv1.DetectionTemplate))
	}

	return ret
}
