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

func matchAll(of ...*riskv1.EventFilter) *riskv1.EventFilter {
	return &riskv1.EventFilter{
		Type: &riskv1.EventFilter_All_{
			All: &riskv1.EventFilter_All{
				Of: of,
			},
		},
	}
}

func matchAny(of ...*riskv1.EventFilter) *riskv1.EventFilter {
	return &riskv1.EventFilter{
		Type: &riskv1.EventFilter_Any_{
			Any: &riskv1.EventFilter_Any{
				Of: of,
			},
		},
	}
}

func userRisk() *riskv1.DetectionRule_Spec_Risk {
	return &riskv1.DetectionRule_Spec_Risk{
		Target: riskv1.EntityRisk_USER,
	}
}

var templates = []*riskv1.DetectionRuleTemplate{
	{
		Name:        "brute-force-then-success",
		DisplayName: "Brute force followed by a success",
		Description: "Repeated authentication failures of a User followed by a successful authentication within an hour. A User who mistypes their own password many times before it succeeds also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_HIGH,
			Category: riskv1.DetectionRule_Spec_AUTHENTICATION,
			Risk:     userRisk(),
			Type: &riskv1.DetectionRule_Spec_Sequence_{
				Sequence: &riskv1.DetectionRule_Spec_Sequence{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					First: matchAll(
						&riskv1.EventFilter{Type: &riskv1.EventFilter_Kind{Kind: riskv1.Event_AUTHENTICATION}},
						&riskv1.EventFilter{Type: &riskv1.EventFilter_Outcome{Outcome: riskv1.Event_FAILURE}},
					),
					MinFirstCount: 5,
					Last: matchAll(
						&riskv1.EventFilter{Type: &riskv1.EventFilter_Kind{Kind: riskv1.Event_AUTHENTICATION}},
						&riskv1.EventFilter{Type: &riskv1.EventFilter_Outcome{Outcome: riskv1.Event_SUCCESS}},
					),
					Window: minutes(60),
				},
			},
		},
	},
	{
		Name:        "password-spray",
		DisplayName: "Password spray from a single source",
		Description: "Authentication failures against many distinct Users from the same source IP address. A shared office or VPN egress IP address can also match.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_HIGH,
			Category: riskv1.DetectionRule_Spec_AUTHENTICATION,
			Filter: matchAll(
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Kind{Kind: riskv1.Event_AUTHENTICATION}},
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Outcome{Outcome: riskv1.Event_FAILURE}},
			),
			Type: &riskv1.DetectionRule_Spec_Threshold_{
				Threshold: &riskv1.DetectionRule_Spec_Threshold{
					GroupBy: []riskv1.Event_Field{riskv1.Event_SOURCE_IP},
					Window:  minutes(10),
					DistinctCounts: []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
						{
							Field: riskv1.Event_USER,
							Min:   10,
						},
					},
				},
			},
		},
	},
	{
		Name:        "authentication-failure-burst",
		DisplayName: "Authentication failure burst",
		Description: "A burst of authentication failures for a single User. A client with an expired Credential that keeps retrying also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_MEDIUM,
			Category: riskv1.DetectionRule_Spec_AUTHENTICATION,
			Filter: matchAll(
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Kind{Kind: riskv1.Event_AUTHENTICATION}},
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Outcome{Outcome: riskv1.Event_FAILURE}},
			),
			Risk: userRisk(),
			Type: &riskv1.DetectionRule_Spec_Threshold_{
				Threshold: &riskv1.DetectionRule_Spec_Threshold{
					GroupBy:  []riskv1.Event_Field{riskv1.Event_USER},
					Window:   minutes(15),
					MinCount: 20,
				},
			},
		},
	},
	{
		Name:        "impossible-travel",
		DisplayName: "Impossible travel",
		Description: "Two successful authentications of a User from locations too far apart for the time between them. VPNs, proxies and mobile carriers can also match because the location of an IP address is approximate.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_HIGH,
			Category: riskv1.DetectionRule_Spec_AUTHENTICATION,
			Risk:     userRisk(),
			Type: &riskv1.DetectionRule_Spec_ImpossibleTravel_{
				ImpossibleTravel: &riskv1.DetectionRule_Spec_ImpossibleTravel{},
			},
		},
	},
	{
		Name:        "new-country",
		DisplayName: "Authentication from a new country",
		Description: "A User successfully authenticates from a country not seen for that User during the learning period. The first trip of a User to a country also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_MEDIUM,
			Category: riskv1.DetectionRule_Spec_AUTHENTICATION,
			Filter: matchAll(
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Kind{Kind: riskv1.Event_AUTHENTICATION}},
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Outcome{Outcome: riskv1.Event_SUCCESS}},
			),
			Risk: userRisk(),
			Type: &riskv1.DetectionRule_Spec_NewValue_{
				NewValue: &riskv1.DetectionRule_Spec_NewValue{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Fields:  []riskv1.Event_Field{riskv1.Event_COUNTRY},
				},
			},
		},
	},
	{
		Name:        "denied-access-breadth",
		DisplayName: "Denied access across many Services",
		Description: "A User is denied access to many distinct Services in a short period of time. A new User that explores the Cluster before being granted access also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_MEDIUM,
			Category: riskv1.DetectionRule_Spec_ACCESS,
			Filter: matchAll(
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Kind{Kind: riskv1.Event_ACCESS}},
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Outcome{Outcome: riskv1.Event_DENIED}},
			),
			Risk: userRisk(),
			Type: &riskv1.DetectionRule_Spec_Threshold_{
				Threshold: &riskv1.DetectionRule_Spec_Threshold{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Window:  minutes(15),
					DistinctCounts: []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
						{
							Field: riskv1.Event_SERVICE,
							Min:   5,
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
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_MEDIUM,
			Category: riskv1.DetectionRule_Spec_AI,
			Filter: matchAll(
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Mode{Mode: corev1.Service_Spec_LLM}},
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Flag{Flag: riskv1.Event_GUARDRAIL_DENIED}},
			),
			Risk: userRisk(),
			Type: &riskv1.DetectionRule_Spec_Threshold_{
				Threshold: &riskv1.DetectionRule_Spec_Threshold{
					GroupBy:  []riskv1.Event_Field{riskv1.Event_USER},
					Window:   minutes(60),
					MinCount: 5,
				},
			},
		},
	},
	{
		Name:        "mcp-tool-errors",
		DisplayName: "MCP tool and protocol error burst",
		Description: "A User causes many MCP tool or protocol errors on the same Service. A broken MCP client or tool also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_LOW,
			Category: riskv1.DetectionRule_Spec_AI,
			Filter: matchAll(
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Mode{Mode: corev1.Service_Spec_MCP}},
				matchAny(
					&riskv1.EventFilter{Type: &riskv1.EventFilter_Flag{Flag: riskv1.Event_TOOL_ERROR}},
					&riskv1.EventFilter{Type: &riskv1.EventFilter_Flag{Flag: riskv1.Event_PROTOCOL_ERROR}},
				),
			),
			Type: &riskv1.DetectionRule_Spec_Threshold_{
				Threshold: &riskv1.DetectionRule_Spec_Threshold{
					GroupBy:  []riskv1.Event_Field{riskv1.Event_USER, riskv1.Event_SERVICE},
					Window:   minutes(60),
					MinCount: 20,
				},
			},
		},
	},
	{
		Name:        "bulk-deletions",
		DisplayName: "Bulk resource deletions",
		Description: "A User deletes many distinct Cluster resources in a short period of time. A planned cleanup also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_HIGH,
			Category: riskv1.DetectionRule_Spec_ADMINISTRATION,
			Filter: matchAll(
				&riskv1.EventFilter{Type: &riskv1.EventFilter_Kind{Kind: riskv1.Event_AUDIT}},
				&riskv1.EventFilter{
					Type: &riskv1.EventFilter_Action{
						Action: &riskv1.EventFilter_StringMatch{
							Type: &riskv1.EventFilter_StringMatch_Prefix{Prefix: "Delete"},
						},
					},
				},
			),
			Risk: userRisk(),
			Type: &riskv1.DetectionRule_Spec_Threshold_{
				Threshold: &riskv1.DetectionRule_Spec_Threshold{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Window:  minutes(15),
					DistinctCounts: []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
						{
							Field: riskv1.Event_TARGET,
							Min:   20,
						},
					},
				},
			},
		},
	},
}

func GetTemplates() []*riskv1.DetectionRuleTemplate {
	ret := make([]*riskv1.DetectionRuleTemplate, 0, len(templates))
	for _, tmpl := range templates {
		ret = append(ret, pbutils.Clone(tmpl).(*riskv1.DetectionRuleTemplate))
	}

	return ret
}
