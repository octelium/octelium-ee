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
	"github.com/octelium/octelium/apis/main/enterprisev1"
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

func matchAll(of ...*riskv1.DetectionRule_Spec_Condition) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_All_{
			All: &riskv1.DetectionRule_Spec_Condition_All{
				Of: of,
			},
		},
	}
}

func matchAny(of ...*riskv1.DetectionRule_Spec_Condition) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_Any_{
			Any: &riskv1.DetectionRule_Spec_Condition_Any{
				Of: of,
			},
		},
	}
}

func matchKind(arg riskv1.Event_Kind) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_Kind{
			Kind: arg,
		},
	}
}

func matchOutcome(arg riskv1.Event_Outcome) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_Outcome{
			Outcome: arg,
		},
	}
}

func matchMode(arg corev1.Service_Spec_Mode) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_Mode{
			Mode: arg,
		},
	}
}

func matchServiceCriticality(arg corev1.Service_Spec_Criticality) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_ServiceCriticality{
			ServiceCriticality: arg,
		},
	}
}

func matchFlag(arg riskv1.Event_Flag) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_Flag{
			Flag: arg,
		},
	}
}

func matchUserType(arg corev1.User_Spec_Type) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_UserType{
			UserType: arg,
		},
	}
}

func matchCode(min, max int32) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_Code{
			Code: &riskv1.DetectionRule_Spec_Condition_CodeRange{
				Min: min,
				Max: max,
			},
		},
	}
}

func matchReason[T interface{ String() string }](arg T) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_Reason{
			Reason: &riskv1.DetectionRule_Spec_Condition_StringMatch{
				Type: &riskv1.DetectionRule_Spec_Condition_StringMatch_Exact{
					Exact: arg.String(),
				},
			},
		},
	}
}

func matchCEL(arg string) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_Match{
			Match: arg,
		},
	}
}

func matchNot(arg *riskv1.DetectionRule_Spec_Condition) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_Not{
			Not: arg,
		},
	}
}

func matchDeniedByPolicy() *riskv1.DetectionRule_Spec_Condition {
	return matchAll(
		matchKind(riskv1.Event_ACCESS),
		matchOutcome(riskv1.Event_DENIED),
		matchNot(matchFlag(riskv1.Event_RESPONSE_DENIED)),
		matchAny(
			matchReason(corev1.AccessLog_Entry_Common_Reason_POLICY_MATCH),
			matchReason(corev1.AccessLog_Entry_Common_Reason_NO_POLICY_MATCH),
			matchReason(corev1.AccessLog_Entry_Common_Reason_SCOPE_UNAUTHORIZED),
			matchReason(corev1.AccessLog_Entry_Common_Reason_STEP_UP_UNSUPPORTED),
		),
	)
}

func countEvents(min, window uint32, groupBy ...riskv1.Event_Field) *riskv1.DetectionRule_Spec_Threshold_ {
	return &riskv1.DetectionRule_Spec_Threshold_{
		Threshold: &riskv1.DetectionRule_Spec_Threshold{
			GroupBy:  groupBy,
			Window:   minutes(window),
			MinCount: min,
		},
	}
}

func countDistinct(field riskv1.Event_Field, min, window uint32,
	groupBy ...riskv1.Event_Field) *riskv1.DetectionRule_Spec_Threshold_ {
	return &riskv1.DetectionRule_Spec_Threshold_{
		Threshold: &riskv1.DetectionRule_Spec_Threshold{
			GroupBy: groupBy,
			Window:  minutes(window),
			DistinctCounts: []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
				{
					Field: field,
					Min:   min,
				},
			},
		},
	}
}

func sumMeasure(measure riskv1.Event_Measure, min uint64, window uint32,
	groupBy ...riskv1.Event_Field) *riskv1.DetectionRule_Spec_Threshold_ {
	return &riskv1.DetectionRule_Spec_Threshold_{
		Threshold: &riskv1.DetectionRule_Spec_Threshold{
			GroupBy: groupBy,
			Window:  minutes(window),
			Sums: []*riskv1.DetectionRule_Spec_Threshold_Sum{
				{
					Measure: measure,
					Min:     min,
				},
			},
		},
	}
}

func firstSeen(field riskv1.Event_Field, groupBy ...riskv1.Event_Field) *riskv1.DetectionRule_Spec_NewValue_ {
	return &riskv1.DetectionRule_Spec_NewValue_{
		NewValue: &riskv1.DetectionRule_Spec_NewValue{
			GroupBy: groupBy,
			Fields:  []riskv1.Event_Field{field},
		},
	}
}

func userRisk(behavior string) *riskv1.DetectionRule_Spec_Risk {
	return &riskv1.DetectionRule_Spec_Risk{
		Target:   riskv1.EntityRisk_USER,
		Behavior: behavior,
	}
}

var templates = []*riskv1.DetectionRuleTemplate{
	{
		Name:        "mfa-failures-then-success",
		DisplayName: "Repeated MFA failures followed by a success",
		Category:    riskv1.DetectionRuleTemplate_AUTHENTICATION,
		Description: "An Authenticator of a User (e.g. TOTP, FIDO or TPM) fails at least 5 times, then succeeds within 30 minutes. It can be someone who guesses one-time codes after stealing the first factor. A User who mistypes the code many times also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_HIGH,
			MitreTechniqueIDs: []string{"T1110", "T1078"},
			Condition: matchAll(
				matchKind(riskv1.Event_AUTHENTICATION),
				matchCEL(`ctx.authenticationLog.entry.authentication.info.type == "AUTHENTICATOR"`),
			),
			Risk: userRisk("failed-authentication"),
			Type: &riskv1.DetectionRule_Spec_Sequence_{
				Sequence: &riskv1.DetectionRule_Spec_Sequence{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					First: matchAll(
						matchOutcome(riskv1.Event_FAILURE),
						matchReason(enterprisev1.AuthenticationLog_Entry_Failure_INVALID_CREDENTIAL),
					),
					MinFirstCount: 5,
					Last:          matchOutcome(riskv1.Event_SUCCESS),
					Window:        minutes(30),
				},
			},
		},
	},
	{
		Name:        "many-users-one-ip-failures",
		DisplayName: "Failed authentications of many Users from one IP address",
		Category:    riskv1.DetectionRuleTemplate_AUTHENTICATION,
		Description: "At least 10 distinct Users fail to authenticate from the same IP address within 10 minutes. It can be someone who tries a set of stolen credentials. Only invalid or revoked credentials and deactivated or locked Users are counted, since the expired ones are common. A shared office or VPN egress IP address can also match. It requires ingress.useForwardedForHeader to be enabled in the ClusterConfig.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_HIGH,
			MitreTechniqueIDs: []string{"T1110"},
			Condition: matchAll(
				matchKind(riskv1.Event_AUTHENTICATION),
				matchOutcome(riskv1.Event_FAILURE),
				matchAny(
					matchReason(enterprisev1.AuthenticationLog_Entry_Failure_INVALID_CREDENTIAL),
					matchReason(enterprisev1.AuthenticationLog_Entry_Failure_REVOKED_CREDENTIAL),
					matchReason(enterprisev1.AuthenticationLog_Entry_Failure_USER_DEACTIVATED),
					matchReason(enterprisev1.AuthenticationLog_Entry_Failure_USER_LOCKED),
				),
			),
			Type: countDistinct(riskv1.Event_USER, 10, 10, riskv1.Event_SOURCE_IP),
		},
	},
	{
		Name:        "authentication-failure-burst",
		DisplayName: "Burst of failed authentications of a User",
		Category:    riskv1.DetectionRuleTemplate_AUTHENTICATION,
		Description: "A User fails to authenticate at least 10 times within 15 minutes. It can be someone who guesses one-time codes or forges assertions. The failures of expired and revoked credentials are not counted since the clients that still have them keep retrying. A misconfigured workload also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1110"},
			Condition: matchAll(
				matchKind(riskv1.Event_AUTHENTICATION),
				matchOutcome(riskv1.Event_FAILURE),
				matchNot(matchAny(
					matchReason(enterprisev1.AuthenticationLog_Entry_Failure_EXPIRED_CREDENTIAL),
					matchReason(enterprisev1.AuthenticationLog_Entry_Failure_REVOKED_CREDENTIAL),
				)),
			),
			Risk: userRisk("failed-authentication"),
			Type: countEvents(10, 15, riskv1.Event_USER),
		},
	},
	{
		Name:        "revoked-credential-use",
		DisplayName: "Use of a revoked credential",
		Category:    riskv1.DetectionRuleTemplate_AUTHENTICATION,
		Description: "A Credential or a refresh token is used after it was rotated, disabled or locked, or after its Session was locked or rejected. It can be a stolen token that is used after its owner renewed it. A workload that still has the old token, or a client that did not receive its renewed token, also matches. The tokens of deleted Credentials and Sessions do not match since their Users are not known.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1078", "T1550.001"},
			Condition: matchAll(
				matchKind(riskv1.Event_AUTHENTICATION),
				matchOutcome(riskv1.Event_FAILURE),
				matchReason(enterprisev1.AuthenticationLog_Entry_Failure_REVOKED_CREDENTIAL),
			),
			Risk: userRisk("failed-authentication"),
			Type: countEvents(1, 60, riskv1.Event_USER),
		},
	},
	{
		Name:        "disabled-user-authentication",
		DisplayName: "Authentication of a deactivated or locked User",
		Category:    riskv1.DetectionRuleTemplate_AUTHENTICATION,
		Description: "A deactivated or locked User attempts to authenticate (e.g. a former employee, or a credential that was left in a script). The background refreshes of the Sessions that were already there are not counted.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1078"},
			Condition: matchAll(
				matchKind(riskv1.Event_AUTHENTICATION),
				matchOutcome(riskv1.Event_FAILURE),
				matchAny(
					matchReason(enterprisev1.AuthenticationLog_Entry_Failure_USER_DEACTIVATED),
					matchReason(enterprisev1.AuthenticationLog_Entry_Failure_USER_LOCKED),
				),
				matchNot(matchCEL(`ctx.authenticationLog.entry.authentication.info.type == "REFRESH_TOKEN"`)),
			),
			Risk: userRisk("failed-authentication"),
			Type: countEvents(1, 60, riskv1.Event_USER),
		},
	},
	{
		Name:        "impossible-travel",
		DisplayName: "Impossible travel",
		Category:    riskv1.DetectionRuleTemplate_AUTHENTICATION,
		Description: "A HUMAN User authenticates from two locations that are too far apart for the time between them. VPNs, proxies and mobile carriers can also match because the location of an IP address is approximate. It requires authentication.geolocation to be set in the ClusterConfig with a city or an enterprise database.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_HIGH,
			MitreTechniqueIDs: []string{"T1078"},
			Condition:         matchUserType(corev1.User_Spec_HUMAN),
			Risk:              userRisk("unusual-location"),
			Type: &riskv1.DetectionRule_Spec_ImpossibleTravel_{
				ImpossibleTravel: &riskv1.DetectionRule_Spec_ImpossibleTravel{},
			},
		},
	},
	{
		Name:        "new-country",
		DisplayName: "Authentication from a new country",
		Category:    riskv1.DetectionRuleTemplate_AUTHENTICATION,
		Description: "A User authenticates from a country that they did not authenticate from in the last 14 days. A trip also matches. It requires authentication.geolocation to be set in the ClusterConfig.",
		Spec: &riskv1.DetectionRule_Spec{
			Mode:              riskv1.DetectionRule_Spec_SIGNAL,
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1078"},
			Condition: matchAll(
				matchKind(riskv1.Event_AUTHENTICATION),
				matchOutcome(riskv1.Event_SUCCESS),
			),
			Risk: userRisk("unusual-location"),
			Type: firstSeen(riskv1.Event_COUNTRY, riskv1.Event_USER),
		},
	},
	{
		Name:        "workload-new-network",
		DisplayName: "Workload authentication from a new network",
		Category:    riskv1.DetectionRuleTemplate_AUTHENTICATION,
		Description: "A WORKLOAD User authenticates from a network operator (i.e. ASN) that it did not authenticate from in the last 14 days. Workloads rarely move, so it can be a stolen credential that is used from elsewhere. A migration to another cloud provider or CI runner also matches. It requires authentication.geolocation to be set in the ClusterConfig with an enterprise database, since the other ones do not have the ASN.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_HIGH,
			MitreTechniqueIDs: []string{"T1078", "T1550.001"},
			Condition: matchAll(
				matchKind(riskv1.Event_AUTHENTICATION),
				matchOutcome(riskv1.Event_SUCCESS),
				matchUserType(corev1.User_Spec_WORKLOAD),
			),
			Risk: userRisk("unusual-location"),
			Type: firstSeen(riskv1.Event_ASN, riskv1.Event_USER),
		},
	},
	{
		Name:        "denied-access-breadth",
		DisplayName: "Denied access to many Services",
		Category:    riskv1.DetectionRuleTemplate_ACCESS,
		Description: "The Policies or the scopes deny a User the access to at least 5 distinct Services within 15 minutes. It can be someone who explores the Cluster with a stolen Session. A new User who was not granted access yet also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1046"},
			Condition:         matchDeniedByPolicy(),
			Risk:              userRisk("denied-access"),
			Type:              countDistinct(riskv1.Event_SERVICE, 5, 15, riskv1.Event_USER),
		},
	},
	{
		Name:        "denied-request-burst",
		DisplayName: "Burst of denied requests to a Service",
		Category:    riskv1.DetectionRuleTemplate_ACCESS,
		Description: "The Policies or the scopes deny at least 50 requests of a User to the same Service within 10 minutes. It can be someone who probes what the Policies allow (e.g. the HTTP paths, the Kubernetes resources or the database queries). A client that keeps retrying a denied request also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Mode:              riskv1.DetectionRule_Spec_SIGNAL,
			Severity:          riskv1.Severity_LOW,
			MitreTechniqueIDs: []string{"T1046"},
			Condition:         matchDeniedByPolicy(),
			Risk:              userRisk("denied-access"),
			Type:              countEvents(50, 10, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "critical-service-fan-out",
		DisplayName: "Access to multiple critical Services",
		Category:    riskv1.DetectionRuleTemplate_ACCESS,
		Description: "A User accesses at least 3 distinct CRITICAL Services within 10 minutes. It can be a compromised account moving between Services. An administrator or a deployment job can also match.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_HIGH,
			Condition: matchAll(
				matchOutcome(riskv1.Event_ALLOWED),
				matchServiceCriticality(corev1.Service_Spec_CRITICAL),
			),
			Risk: userRisk("unusual-access"),
			Type: countDistinct(riskv1.Event_SERVICE, 3, 10, riskv1.Event_USER),
		},
	},
	{
		Name:        "critical-service-denied-request-burst",
		DisplayName: "Burst of denied requests to a critical Service",
		Category:    riskv1.DetectionRuleTemplate_ACCESS,
		Description: "The Policies or the scopes deny at least 10 requests of a User to the same CRITICAL Service within 5 minutes. A client that keeps retrying a denied request also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_MEDIUM,
			Condition: matchAll(
				matchDeniedByPolicy(),
				matchServiceCriticality(corev1.Service_Spec_CRITICAL),
			),
			Risk: userRisk("denied-access"),
			Type: countEvents(10, 5, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "workload-new-service",
		DisplayName: "Workload access to a new Service",
		Category:    riskv1.DetectionRuleTemplate_ACCESS,
		Description: "A WORKLOAD User, such as a CI job or an AI agent, accesses a Service that it did not access in the last 14 days. It can be a stolen credential that is used to move to other Services. A new deployment also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Mode:              riskv1.DetectionRule_Spec_SIGNAL,
			Severity:          riskv1.Severity_LOW,
			MitreTechniqueIDs: []string{"T1078", "T1021"},
			Condition: matchAll(
				matchKind(riskv1.Event_ACCESS),
				matchOutcome(riskv1.Event_ALLOWED),
				matchUserType(corev1.User_Spec_WORKLOAD),
			),
			Risk: userRisk("unusual-access"),
			Type: firstSeen(riskv1.Event_SERVICE, riskv1.Event_USER),
		},
	},
	{
		Name:        "remote-access-fan-out",
		DisplayName: "SSH or RDP access to many servers",
		Category:    riskv1.DetectionRuleTemplate_INFRASTRUCTURE,
		Description: "A HUMAN User accesses at least 10 distinct SSH or RDP Services within 10 minutes. It can be someone who moves from a server to another with a stolen Session. An administrator who uses a multi-server SSH tool also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1021"},
			Condition: matchAll(
				matchKind(riskv1.Event_ACCESS),
				matchOutcome(riskv1.Event_ALLOWED),
				matchAny(
					matchMode(corev1.Service_Spec_SSH),
					matchMode(corev1.Service_Spec_RDP),
					matchMode(corev1.Service_Spec_RDP_WEB),
				),
				matchUserType(corev1.User_Spec_HUMAN),
			),
			Risk: userRisk("unusual-access"),
			Type: countDistinct(riskv1.Event_SERVICE, 10, 10, riskv1.Event_USER),
		},
	},
	{
		Name:        "workload-ssh-shell",
		DisplayName: "Interactive SSH shell of a workload",
		Category:    riskv1.DetectionRuleTemplate_INFRASTRUCTURE,
		Description: "A WORKLOAD User opens an interactive shell over SSH. Automation usually executes commands without a shell, so it can be a person who uses the credential of a workload. The tools that drive a shell (e.g. for network devices) also match.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1021.004", "T1059.004"},
			Condition: matchAll(
				matchMode(corev1.Service_Spec_SSH),
				matchUserType(corev1.User_Spec_WORKLOAD),
				matchCEL(`ctx.accessLog.entry.info.ssh.type == "SESSION_REQUEST_SHELL"`),
			),
			Risk: userRisk(""),
			Type: countEvents(1, 60, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "kubernetes-system-pod-exec",
		DisplayName: "Command execution in a kube-system Pod",
		Category:    riskv1.DetectionRuleTemplate_INFRASTRUCTURE,
		Description: "A User executes a command in, attaches to or debugs a Pod of the kube-system namespace. These Pods usually have broad permissions over the Kubernetes cluster. The troubleshooting of an administrator also matches. Change the namespace in the expression to cover your own sensitive Pods.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1609"},
			Condition: matchAll(
				matchMode(corev1.Service_Spec_KUBERNETES),
				matchOutcome(riskv1.Event_ALLOWED),
				matchCEL(`ctx.accessLog.entry.info.kubernetes.resource == "pods" && ctx.accessLog.entry.info.kubernetes.namespace == "kube-system" && ctx.accessLog.entry.info.kubernetes.subresource in ["exec", "attach", "ephemeralcontainers"] && (!has(ctx.accessLog.entry.info.kubernetes.type) || ctx.accessLog.entry.info.kubernetes.type != "STREAM_END")`),
			),
			Risk: userRisk("kubernetes-administration"),
			Type: countEvents(1, 60, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "kubernetes-secrets-listing",
		DisplayName: "Kubernetes Secrets listed across all the namespaces",
		Category:    riskv1.DetectionRuleTemplate_INFRASTRUCTURE,
		Description: "A User successfully lists or watches the Kubernetes Secrets of all the namespaces at once, which returns their contents. The tools that list their releases from the Secrets (e.g. helm list -A) also match.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1552.007"},
			Condition: matchAll(
				matchMode(corev1.Service_Spec_KUBERNETES),
				matchOutcome(riskv1.Event_ALLOWED),
				matchCode(200, 299),
				matchCEL(`ctx.accessLog.entry.info.kubernetes.resource == "secrets" && ctx.accessLog.entry.info.kubernetes.verb in ["list", "watch"] && !has(ctx.accessLog.entry.info.kubernetes.namespace)`),
			),
			Risk: userRisk("kubernetes-administration"),
			Type: countEvents(1, 60, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "kubernetes-privilege-change",
		DisplayName: "Change of the Kubernetes cluster permissions",
		Category:    riskv1.DetectionRuleTemplate_INFRASTRUCTURE,
		Description: "A User successfully creates or changes a ClusterRole or a ClusterRoleBinding, issues a ServiceAccount token or approves a certificate request. These give lasting privileges over the Kubernetes cluster that do not depend on Octelium. The installation of a Kubernetes operator also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1098.006"},
			Condition: matchAll(
				matchMode(corev1.Service_Spec_KUBERNETES),
				matchOutcome(riskv1.Event_ALLOWED),
				matchCode(200, 299),
				matchCEL(`ctx.accessLog.entry.info.kubernetes.verb in ["create", "update", "patch"] && (ctx.accessLog.entry.info.kubernetes.resource in ["clusterroles", "clusterrolebindings"] || (ctx.accessLog.entry.info.kubernetes.resource == "serviceaccounts" && ctx.accessLog.entry.info.kubernetes.subresource == "token") || (ctx.accessLog.entry.info.kubernetes.resource == "certificatesigningrequests" && ctx.accessLog.entry.info.kubernetes.subresource == "approval"))`),
			),
			Risk: userRisk("kubernetes-administration"),
			Type: countEvents(1, 60, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "kubernetes-mass-deletion",
		DisplayName: "Mass deletion of Kubernetes resources",
		Category:    riskv1.DetectionRuleTemplate_INFRASTRUCTURE,
		Description: "A User successfully deletes at least 30 Kubernetes resources within 10 minutes. The removal of a large application also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_HIGH,
			MitreTechniqueIDs: []string{"T1485"},
			Condition: matchAll(
				matchMode(corev1.Service_Spec_KUBERNETES),
				matchOutcome(riskv1.Event_ALLOWED),
				matchCode(200, 299),
				matchCEL(`ctx.accessLog.entry.info.kubernetes.verb in ["delete", "deletecollection"]`),
			),
			Risk: userRisk("kubernetes-administration"),
			Type: countEvents(30, 10, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "postgres-dump",
		DisplayName: "PostgreSQL database dump by a person",
		Category:    riskv1.DetectionRuleTemplate_INFRASTRUCTURE,
		Description: "A HUMAN User connects to a PostgreSQL Service with pg_dump or pg_dumpall, which export entire databases. The name of the application is reported by the client and can be changed. An expected manual backup also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1213.006"},
			Condition: matchAll(
				matchMode(corev1.Service_Spec_POSTGRES),
				matchOutcome(riskv1.Event_ALLOWED),
				matchUserType(corev1.User_Spec_HUMAN),
				matchCEL(`ctx.accessLog.entry.info.postgres.start.applicationName in ["pg_dump", "pg_dumpall"]`),
			),
			Risk: userRisk("data-export"),
			Type: countEvents(1, 60, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "http-scanning",
		DisplayName: "Scanning of an HTTP Service",
		Category:    riskv1.DetectionRuleTemplate_NETWORK,
		Description: "A User receives at least 100 unauthorized, forbidden or not found responses from the same HTTP Service within 5 minutes. It can be a tool that looks for hidden paths or guesses the credentials of the application. A broken client that keeps polling also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Mode:              riskv1.DetectionRule_Spec_SIGNAL,
			Severity:          riskv1.Severity_LOW,
			MitreTechniqueIDs: []string{"T1595.003"},
			Condition: matchAll(
				matchAny(
					matchMode(corev1.Service_Spec_HTTP),
					matchMode(corev1.Service_Spec_WEB),
				),
				matchOutcome(riskv1.Event_ALLOWED),
				matchAny(
					matchCode(401, 401),
					matchCode(403, 404),
				),
			),
			Risk: userRisk("http-probing"),
			Type: countEvents(100, 5, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "http-sensitive-paths",
		DisplayName: "Probing of sensitive HTTP paths",
		Category:    riskv1.DetectionRuleTemplate_NETWORK,
		Description: "A User requests at least 3 paths that vulnerability scanners look for (e.g. /.env, /.git/config or /wp-config.php) from the same HTTP Service within 10 minutes. An authorized security scan also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1595.002"},
			Condition: matchAll(
				matchAny(
					matchMode(corev1.Service_Spec_HTTP),
					matchMode(corev1.Service_Spec_WEB),
				),
				matchCEL(`ctx.accessLog.entry.info.http.request.path.matches("(?i)^/(\\.env|\\.git/|\\.svn/|\\.aws/|\\.ssh/|\\.htpasswd|wp-config\\.php|phpinfo\\.php|cgi-bin/|actuator/heapdump)|/etc/passwd$")`),
			),
			Risk: userRisk("http-probing"),
			Type: countEvents(3, 10, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "large-downloads",
		DisplayName: "Large amount of downloaded data",
		Category:    riskv1.DetectionRuleTemplate_NETWORK,
		Description: "A HUMAN User downloads at least 5 GiB from all the Services together within an hour, no matter how many files it is. It can be an export of data before leaving the company. The Services that serve large files (e.g. artifact registries) also match, exclude them in the Condition. The size of a TCP or SOCKS5 connection is only counted when it ends.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1213"},
			Condition: matchAll(
				matchUserType(corev1.User_Spec_HUMAN),
				matchNot(matchMode(corev1.Service_Spec_RDP)),
			),
			Risk: userRisk("data-export"),
			Type: sumMeasure(riskv1.Event_SENT_BYTES, 5<<30, 60, riskv1.Event_USER),
		},
	},
	{
		Name:        "cloud-metadata-access",
		DisplayName: "Access to the cloud metadata service through a proxy",
		Category:    riskv1.DetectionRuleTemplate_NETWORK,
		Description: "A User connects, through an SSH port forwarding or a SOCKS5 Service, to the instance metadata service of a cloud provider, which gives out the cloud credentials of the server. There is rarely a legitimate reason for it.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_HIGH,
			MitreTechniqueIDs: []string{"T1552.005"},
			Condition: matchAll(
				matchAny(
					matchMode(corev1.Service_Spec_SSH),
					matchMode(corev1.Service_Spec_SOCKS5),
				),
				matchCEL(`ctx.accessLog.entry.info.ssh.directTCPIPStart.host in ["169.254.169.254", "fd00:ec2::254", "100.100.100.200", "metadata.google.internal"] || ctx.accessLog.entry.info.socks5.host in ["169.254.169.254", "fd00:ec2::254", "100.100.100.200", "metadata.google.internal"]`),
			),
			Risk: userRisk(""),
			Type: countEvents(1, 60, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "dns-tunneling",
		DisplayName: "Possible DNS tunneling",
		Category:    riskv1.DetectionRuleTemplate_NETWORK,
		Description: "A User resolves at least 50 names of 100 characters or more through a DNS Service within 5 minutes. It can be a tool that hides data inside DNS queries. Some antivirus and content delivery lookups have long names and also match.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1071.004", "T1572"},
			Condition: matchAll(
				matchMode(corev1.Service_Spec_DNS),
				matchCEL(`size(ctx.accessLog.entry.info.dns.name) >= 100`),
			),
			Risk: userRisk(""),
			Type: countEvents(50, 5, riskv1.Event_USER),
		},
	},
	{
		Name:        "llm-guardrail-violations",
		DisplayName: "Repeated LLM guardrail violations",
		Category:    riskv1.DetectionRuleTemplate_AI,
		Description: "The guardrails of the LLM Services, or the content filters of the LLM providers, stop at least 5 requests or responses of a User within an hour. It can be someone who attempts to bypass the restrictions of a model or an application that leaks sensitive data. A guardrail with a broad pattern also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1699"},
			Condition: matchAll(
				matchMode(corev1.Service_Spec_LLM),
				matchAny(
					matchFlag(riskv1.Event_GUARDRAIL_DENIED),
					matchFlag(riskv1.Event_CONTENT_FILTERED),
				),
			),
			Risk: userRisk(""),
			Type: countEvents(5, 60, riskv1.Event_USER),
		},
	},
	{
		Name:        "llm-token-limit-exceeded",
		DisplayName: "Repeatedly exceeded LLM token limit",
		Category:    riskv1.DetectionRuleTemplate_AI,
		Description: "The token rate limits of the LLM Services deny at least 20 requests of a User within an hour. It can be a stolen credential that is used to consume the model, or an AI agent in a loop. A limit that is too low also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Mode:              riskv1.DetectionRule_Spec_SIGNAL,
			Severity:          riskv1.Severity_LOW,
			MitreTechniqueIDs: []string{"T1496.004"},
			Condition: matchAll(
				matchMode(corev1.Service_Spec_LLM),
				matchFlag(riskv1.Event_TOKEN_RATE_LIMITED),
			),
			Risk: userRisk("ai-agent-loop"),
			Type: countEvents(20, 60, riskv1.Event_USER),
		},
	},
	{
		Name:        "llm-high-token-usage",
		DisplayName: "High LLM token usage",
		Category:    riskv1.DetectionRuleTemplate_AI,
		Description: "A User consumes at least 50 million tokens of the LLM Services within an hour. It can be a stolen credential that is used to consume the model, or an AI agent in a loop. The coding agents send their whole context with every request, so several of them that run at the same time also match.",
		Spec: &riskv1.DetectionRule_Spec{
			Mode:              riskv1.DetectionRule_Spec_SIGNAL,
			Severity:          riskv1.Severity_LOW,
			MitreTechniqueIDs: []string{"T1496.004"},
			Condition:         matchMode(corev1.Service_Spec_LLM),
			Risk:              userRisk("ai-agent-loop"),
			Type:              sumMeasure(riskv1.Event_TOKENS, 50_000_000, 60, riskv1.Event_USER),
		},
	},
	{
		Name:        "mcp-blocked-tool-calls",
		DisplayName: "Repeated blocked MCP tool calls",
		Category:    riskv1.DetectionRuleTemplate_AI,
		Description: "The Policies or the guardrails of the MCP Services block at least 5 tool calls of a User within 30 minutes. It can be an AI agent that was manipulated into calling tools that it must not use. An agent whose tools are not all allowed yet also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_MEDIUM,
			Condition: matchAll(
				matchMode(corev1.Service_Spec_MCP),
				matchAny(
					matchDeniedByPolicy(),
					matchCode(-40005, -40005),
				),
				matchCEL(`ctx.accessLog.entry.info.mcp.method == "tools/call"`),
			),
			Risk: userRisk("denied-access"),
			Type: countEvents(5, 30, riskv1.Event_USER),
		},
	},
	{
		Name:        "mcp-destructive-tool-calls",
		DisplayName: "Burst of destructive MCP tool calls",
		Category:    riskv1.DetectionRuleTemplate_AI,
		Description: "A User calls MCP tools whose names suggest a deletion (e.g. delete_issue or dropTable) at least 10 times within 10 minutes. It can be an AI agent that makes destructive changes at scale. A requested cleanup also matches. Add the names of your own sensitive tools to the expression.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1485"},
			Condition: matchAll(
				matchMode(corev1.Service_Spec_MCP),
				matchOutcome(riskv1.Event_ALLOWED),
				matchCEL(`ctx.accessLog.entry.info.mcp.method == "tools/call" && ctx.accessLog.entry.info.mcp.name.matches("(?i)(delete|destroy|purge|truncate|terminate|wipe|drop[_-]?(table|database|schema|collection|index))")`),
			),
			Risk: userRisk(""),
			Type: countEvents(10, 10, riskv1.Event_USER),
		},
	},
	{
		Name:        "mcp-tool-errors",
		DisplayName: "Burst of MCP errors",
		Category:    riskv1.DetectionRuleTemplate_AI,
		Description: "A User receives at least 20 tool or protocol errors from the same MCP Service within an hour. It can be an AI agent in a loop or someone who probes the tools. The errors of the requests that Octelium itself blocks are not counted. A broken MCP client or tool also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Mode:     riskv1.DetectionRule_Spec_SIGNAL,
			Severity: riskv1.Severity_LOW,
			Condition: matchAll(
				matchMode(corev1.Service_Spec_MCP),
				matchOutcome(riskv1.Event_ALLOWED),
				matchAny(
					matchFlag(riskv1.Event_TOOL_ERROR),
					matchFlag(riskv1.Event_PROTOCOL_ERROR),
				),
				matchNot(matchCode(-40005, -40001)),
			),
			Risk: userRisk("ai-agent-loop"),
			Type: countEvents(20, 60, riskv1.Event_USER, riskv1.Event_SERVICE),
		},
	},
	{
		Name:        "bulk-deletions",
		DisplayName: "Bulk deletion of Cluster resources",
		Category:    riskv1.DetectionRuleTemplate_ADMINISTRATION,
		Description: "A User deletes at least 20 resources of the Cluster (e.g. Users, Services or Policies) within 15 minutes. A planned cleanup also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_HIGH,
			MitreTechniqueIDs: []string{"T1485", "T1531"},
			Condition: matchAll(
				matchKind(riskv1.Event_AUDIT),
				matchCEL(`ctx.auditLog.entry.method.startsWith("Delete")`),
			),
			Risk: userRisk("cluster-administration"),
			Type: countEvents(20, 15, riskv1.Event_USER),
		},
	},
	{
		Name:        "identity-provider-change",
		DisplayName: "Change of an identity provider",
		Category:    riskv1.DetectionRuleTemplate_ADMINISTRATION,
		Description: "A User creates or changes an IdentityProvider or a DirectoryProvider. Whoever controls one of these can authenticate as the Users that it is trusted for. An expected change by an administrator also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1484.002"},
			Condition: matchAll(
				matchKind(riskv1.Event_AUDIT),
				matchCEL(`ctx.auditLog.entry.method in ["CreateIdentityProvider", "UpdateIdentityProvider", "CreateDirectoryProvider", "UpdateDirectoryProvider"]`),
			),
			Risk: userRisk("cluster-administration"),
			Type: countEvents(1, 60, riskv1.Event_USER),
		},
	},
	{
		Name:        "authenticator-removal",
		DisplayName: "Authenticator removed by an administrator",
		Category:    riskv1.DetectionRuleTemplate_ADMINISTRATION,
		Description: "A User deletes an Authenticator through the administration API, which lets its owner register a new one. It is often the result of someone who impersonates an employee to the help desk. The replacement of a lost device also matches. The Detection is about the administrator, not the owner of the Authenticator.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_LOW,
			MitreTechniqueIDs: []string{"T1556.006"},
			Condition: matchAll(
				matchKind(riskv1.Event_AUDIT),
				matchCEL(`ctx.auditLog.entry.method == "DeleteAuthenticator"`),
			),
			Risk: userRisk("cluster-administration"),
			Type: countEvents(1, 60, riskv1.Event_USER),
		},
	},
	{
		Name:        "denied-admin-changes",
		DisplayName: "Repeated denied changes of Cluster resources",
		Category:    riskv1.DetectionRuleTemplate_ADMINISTRATION,
		Description: "The Policies or the scopes deny at least 3 attempts of a User to create, change or delete resources of the Cluster through its API within 15 minutes. It can be someone who looks for more privileges with a stolen Session. An administrator whose permissions are too narrow also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1078", "T1098"},
			Condition: matchAll(
				matchDeniedByPolicy(),
				matchMode(corev1.Service_Spec_GRPC),
				matchCEL(`ctx.accessLog.entry.info.grpc.package.startsWith("octelium.api.main.") && ctx.accessLog.entry.info.grpc.method.matches("^(Create|Update|Delete|Generate)")`),
			),
			Risk: userRisk("denied-access"),
			Type: countEvents(3, 15, riskv1.Event_USER),
		},
	},
	{
		Name:        "detection-settings-change",
		DisplayName: "Change of the detection settings",
		Category:    riskv1.DetectionRuleTemplate_ADMINISTRATION,
		Description: "A User changes or deletes a DetectionRule or a ResponsePolicy, or changes a ClusterConfig (e.g. its geolocation database), through the API of the Cluster. An attacker can do it to stay undetected. The tuning of your own rules also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_LOW,
			MitreTechniqueIDs: []string{"T1685"},
			Condition: matchAll(
				matchKind(riskv1.Event_ACCESS),
				matchOutcome(riskv1.Event_ALLOWED),
				matchMode(corev1.Service_Spec_GRPC),
				matchCode(0, 0),
				matchCEL(`ctx.accessLog.entry.info.grpc.package.startsWith("octelium.api.main.") && ctx.accessLog.entry.info.grpc.method.matches("^((Update|Delete)(DetectionRule|ResponsePolicy)|UpdateClusterConfig)$")`),
			),
			Risk: userRisk("cluster-administration"),
			Type: countEvents(1, 60, riskv1.Event_USER),
		},
	},
	{
		Name:        "log-export-change",
		DisplayName: "Change of the export of the logs",
		Category:    riskv1.DetectionRuleTemplate_ADMINISTRATION,
		Description: "A User changes or deletes a CollectorExporter, which can stop the logs from reaching your SIEM. An expected change by an administrator also matches.",
		Spec: &riskv1.DetectionRule_Spec{
			Severity:          riskv1.Severity_MEDIUM,
			MitreTechniqueIDs: []string{"T1685.002"},
			Condition: matchAll(
				matchKind(riskv1.Event_AUDIT),
				matchCEL(`ctx.auditLog.entry.method in ["UpdateCollectorExporter", "DeleteCollectorExporter"]`),
			),
			Risk: userRisk("cluster-administration"),
			Type: countEvents(1, 60, riskv1.Event_USER),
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
