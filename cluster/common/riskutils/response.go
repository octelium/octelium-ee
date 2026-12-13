// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskutils

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

const (
	DefaultRestrictDuration  = time.Hour
	MaxRestrictDuration      = 7 * 24 * time.Hour
	DefaultOverrideDuration  = 24 * time.Hour
	MaxOverrideDuration      = 7 * 24 * time.Hour
	DefaultMaxActionsPerHour = 20
	MaxReason                = 1024

	maxPolicyActions    = 8
	maxActionsPerHour   = 10000
	maxPolicyDetections = 32
	maxActionTargetName = 256
)

func GetSignalLifetime(severity riskv1.Severity) time.Duration {
	switch severity {
	case riskv1.Severity_LOW:
		return 4 * time.Hour
	case riskv1.Severity_CRITICAL:
		return 72 * time.Hour
	default:
		return 24 * time.Hour
	}
}

func ToRiskLevel(severity riskv1.Severity) corev1.RiskState_Level {
	switch severity {
	case riskv1.Severity_LOW:
		return corev1.RiskState_LOW
	case riskv1.Severity_MEDIUM:
		return corev1.RiskState_MEDIUM
	case riskv1.Severity_HIGH:
		return corev1.RiskState_HIGH
	case riskv1.Severity_CRITICAL:
		return corev1.RiskState_CRITICAL
	default:
		return corev1.RiskState_LEVEL_UNSET
	}
}

func IsRiskUsable(risk *corev1.RiskState, now time.Time) bool {
	if risk == nil || risk.Level == corev1.RiskState_LEVEL_UNSET || !risk.ExpiresAt.IsValid() {
		return false
	}

	return now.Before(risk.ExpiresAt.AsTime())
}

func GetEffectiveUser(usr *corev1.User, now time.Time) *corev1.User {
	if usr.GetStatus().GetRisk() == nil || IsRiskUsable(usr.Status.Risk, now) {
		return usr
	}

	ret := proto.Clone(usr).(*corev1.User)
	ret.Status.Risk = nil

	return ret
}

func GetRestrictDuration(spec *riskv1.Action_Spec_RestrictAccess) time.Duration {
	return toDuration(spec.GetDuration(), DefaultRestrictDuration)
}

func GetMaxActionsPerHour(spec *riskv1.ResponsePolicy_Spec) int {
	if spec.MaxActionsPerHour == 0 {
		return DefaultMaxActionsPerHour
	}

	return int(spec.MaxActionsPerHour)
}

func ValidateActionSpec(spec *riskv1.Action_Spec, isPolicy bool) error {
	if spec == nil {
		return errors.Errorf("Nil action")
	}

	if isPolicy {
		if spec.User != "" || spec.Session != "" {
			return errors.Errorf("The Actions of a ResponsePolicy must not set a User or a Session")
		}
	} else {
		if spec.User == "" && spec.Session == "" {
			return errors.Errorf("Either a User or a Session must be set")
		}
		if len(spec.User) > maxActionTargetName || len(spec.Session) > maxActionTargetName {
			return errors.Errorf("Invalid target")
		}
	}

	if err := ValidateReason(spec.Reason, false); err != nil {
		return err
	}

	switch spec.Type.(type) {
	case *riskv1.Action_Spec_RestrictAccess_:
		restrict := spec.GetRestrictAccess()
		if err := validateDuration("duration", restrict.GetDuration(),
			time.Minute, MaxRestrictDuration); err != nil {
			return err
		}
		if err := validateStrings("services", restrict.GetServices()); err != nil {
			return err
		}
	case *riskv1.Action_Spec_RevokeSession_, *riskv1.Action_Spec_RequireReauthentication_:
		if !isPolicy && spec.Session == "" {
			return errors.Errorf("The Action requires a Session")
		}
	default:
		return errors.Errorf("Action type must be set")
	}

	return nil
}

func ValidateResponsePolicySpec(spec *riskv1.ResponsePolicy_Spec) error {
	if spec == nil {
		return errors.Errorf("Nil spec")
	}

	if spec.Mode == riskv1.ResponsePolicy_Spec_MODE_UNSET {
		return errors.Errorf("Mode must be set")
	}
	if _, ok := riskv1.ResponsePolicy_Spec_Mode_name[int32(spec.Mode)]; !ok {
		return errors.Errorf("Invalid mode: %d", spec.Mode)
	}

	switch spec.GetTrigger().GetType().(type) {
	case *riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_:
		trigger := spec.Trigger.GetRiskLevel()
		switch trigger.EntityKind {
		case riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_USER,
			riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_SESSION:
		default:
			return errors.Errorf("Invalid trigger entityKind: %d", trigger.EntityKind)
		}
		if err := validateLevel("trigger minLevel", trigger.MinLevel); err != nil {
			return err
		}
	case *riskv1.ResponsePolicy_Spec_Trigger_Signal_:
		trigger := spec.Trigger.GetSignal()
		if len(trigger.Detections) == 0 || len(trigger.Detections) > maxPolicyDetections {
			return errors.Errorf("The trigger detections must be between 1 and %d", maxPolicyDetections)
		}
		if err := validateStrings("detections", trigger.Detections); err != nil {
			return err
		}
		if err := validateLevel("trigger minSeverity", trigger.MinSeverity); err != nil {
			return err
		}
	default:
		return errors.Errorf("Trigger type must be set")
	}

	for name, items := range map[string][]string{
		"users":          spec.Users,
		"groups":         spec.Groups,
		"excludedUsers":  spec.ExcludedUsers,
		"excludedGroups": spec.ExcludedGroups,
	} {
		if err := validateStrings(name, items); err != nil {
			return err
		}
	}

	if len(spec.Actions) == 0 || len(spec.Actions) > maxPolicyActions {
		return errors.Errorf("The actions must be between 1 and %d", maxPolicyActions)
	}
	for _, action := range spec.Actions {
		if err := ValidateActionSpec(action, true); err != nil {
			return err
		}
	}

	if spec.Trigger.GetRiskLevel().GetEntityKind() == riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_USER &&
		!slices.ContainsFunc(spec.Actions, func(action *riskv1.Action_Spec) bool {
			return !IsSessionAction(action)
		}) {
		return errors.Errorf("A USER risk level trigger requires at least one Action that applies to a User")
	}

	if spec.MaxActionsPerHour > maxActionsPerHour {
		return errors.Errorf("maxActionsPerHour must not exceed %d", maxActionsPerHour)
	}

	return nil
}

func IsSessionAction(spec *riskv1.Action_Spec) bool {
	switch spec.Type.(type) {
	case *riskv1.Action_Spec_RevokeSession_, *riskv1.Action_Spec_RequireReauthentication_:
		return true
	default:
		return false
	}
}

func ValidateReason(reason string, isRequired bool) error {
	switch {
	case isRequired && strings.TrimSpace(reason) == "":
		return errors.Errorf("The reason must be set")
	case utf8.RuneCountInString(reason) > MaxReason:
		return errors.Errorf("The reason must not exceed %d characters", MaxReason)
	default:
		return nil
	}
}

func GetOverrideDuration(req *riskv1.SetEntityRiskRequest) time.Duration {
	return toDuration(req.Duration, DefaultOverrideDuration)
}

func ValidateSetEntityRisk(req *riskv1.SetEntityRiskRequest) error {
	if err := validateLevel("level", req.Level); err != nil {
		return err
	}
	if err := ValidateReason(req.Reason, true); err != nil {
		return err
	}

	return validateDuration("duration", req.Duration, time.Minute, MaxOverrideDuration)
}

func ValidateClusterConfigSpec(spec *riskv1.ClusterConfig_Spec) error {
	if spec == nil {
		return errors.Errorf("Nil spec")
	}

	if err := validateStrings("protectedUsers", spec.ProtectedUsers); err != nil {
		return err
	}

	return validateStrings("protectedGroups", spec.ProtectedGroups)
}

func validateLevel(name string, level riskv1.Severity) error {
	if level == riskv1.Severity_SEVERITY_UNSET {
		return errors.Errorf("%s must be set", name)
	}
	if _, ok := riskv1.Severity_name[int32(level)]; !ok {
		return errors.Errorf("Invalid %s: %d", name, level)
	}

	return nil
}
