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

	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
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
	MaxActionDetections      = 20
	MaxReviewDetections      = 100

	maxPolicyEffects  = 3
	maxActionsPerHour = 10000
	maxRefs           = 64
	maxTriggerRules   = 32
)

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

func GetRestrictDuration(spec *riskv1.ResponseAction_Spec_Effect_RestrictAccess) time.Duration {
	return toDuration(spec.GetDuration(), DefaultRestrictDuration)
}

func GetMaxActionsPerHour(spec *riskv1.ResponsePolicy_Spec) int {
	if spec.MaxActionsPerHour == 0 {
		return DefaultMaxActionsPerHour
	}

	return int(spec.MaxActionsPerHour)
}

func GetOverrideDuration(req *riskv1.SetRiskOverrideRequest) time.Duration {
	return toDuration(req.Duration, DefaultOverrideDuration)
}

func GetEntityKind(ref *metav1.ObjectReference) riskv1.EntityRisk_Kind {
	switch ref.GetKind() {
	case ucorev1.KindUser:
		return riskv1.EntityRisk_USER
	case ucorev1.KindSession:
		return riskv1.EntityRisk_SESSION
	default:
		return riskv1.EntityRisk_KIND_UNSET
	}
}

func IsReviewDismissed(state riskv1.Detection_Status_Review_State) bool {
	switch state {
	case riskv1.Detection_Status_Review_BENIGN_POSITIVE, riskv1.Detection_Status_Review_FALSE_POSITIVE:
		return true
	default:
		return false
	}
}

func IsReviewFinal(state riskv1.Detection_Status_Review_State) bool {
	return state == riskv1.Detection_Status_Review_TRUE_POSITIVE || IsReviewDismissed(state)
}

func ValidateEntityRef(ref *metav1.ObjectReference) error {
	return ValidateRef("entityRef", ref, ucorev1.KindUser, ucorev1.KindSession)
}

func validateRefs(name string, refs []*metav1.ObjectReference, kind string) error {
	if len(refs) > maxRefs {
		return errors.Errorf("The %s must not exceed %d", name, maxRefs)
	}

	for _, ref := range refs {
		if err := ValidateRef(name, ref, kind); err != nil {
			return err
		}
	}

	return nil
}

func validateEffect(effect *riskv1.ResponseAction_Spec_Effect) error {
	switch effect.GetType().(type) {
	case *riskv1.ResponseAction_Spec_Effect_RestrictAccess_:
		restrict := effect.GetRestrictAccess()
		if err := validateDuration("duration", restrict.GetDuration(),
			time.Minute, MaxRestrictDuration); err != nil {
			return err
		}
		hasRefs := len(restrict.GetServiceRefs())+len(restrict.GetNamespaceRefs()) > 0
		switch {
		case restrict.GetAllServices() && hasRefs:
			return errors.Errorf("allServices cannot be used with serviceRefs or namespaceRefs")
		case !restrict.GetAllServices() && !hasRefs:
			return errors.Errorf("Either allServices, serviceRefs or namespaceRefs must be set")
		}
		if err := validateRefs("serviceRefs", restrict.GetServiceRefs(), ucorev1.KindService); err != nil {
			return err
		}
		return validateRefs("namespaceRefs", restrict.GetNamespaceRefs(), ucorev1.KindNamespace)
	case *riskv1.ResponseAction_Spec_Effect_RevokeSessions_,
		*riskv1.ResponseAction_Spec_Effect_RequireReauthentication_:
		return nil
	default:
		return errors.Errorf("The effect type must be set")
	}
}

func isSameEffectType(a, b *riskv1.ResponseAction_Spec_Effect) bool {
	return (a.GetRestrictAccess() != nil) == (b.GetRestrictAccess() != nil) &&
		(a.GetRevokeSessions() != nil) == (b.GetRevokeSessions() != nil) &&
		(a.GetRequireReauthentication() != nil) == (b.GetRequireReauthentication() != nil)
}

func ValidateResponseActionSpec(spec *riskv1.ResponseAction_Spec) error {
	if spec == nil {
		return errors.Errorf("Nil spec")
	}

	if err := ValidateEntityRef(spec.EntityRef); err != nil {
		return err
	}
	if err := validateEffect(spec.Effect); err != nil {
		return err
	}
	if len(spec.DetectionRefs) > MaxActionDetections {
		return errors.Errorf("The detectionRefs must not exceed %d", MaxActionDetections)
	}

	return ValidateReason(spec.Reason, false)
}

func validateEntityKind(name string, kind riskv1.EntityRisk_Kind) error {
	switch kind {
	case riskv1.EntityRisk_USER, riskv1.EntityRisk_SESSION:
		return nil
	default:
		return errors.Errorf("Invalid %s: %d", name, kind)
	}
}

func ValidateResponsePolicySpec(spec *riskv1.ResponsePolicy_Spec) error {
	if spec == nil {
		return errors.Errorf("Nil spec")
	}

	if err := validateEnum("mode", spec.Mode, riskv1.ResponsePolicy_Spec_Mode_name); err != nil {
		return err
	}
	if err := validateEntityKind("target", spec.Target); err != nil {
		return err
	}

	switch spec.GetTrigger().GetType().(type) {
	case *riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_:
		trigger := spec.Trigger.GetRiskLevel()
		if err := validateEntityKind("trigger kind", trigger.GetKind()); err != nil {
			return err
		}
		if err := validateEnum("trigger minLevel", trigger.MinLevel, corev1.RiskState_Level_name); err != nil {
			return err
		}
		if trigger.Kind == riskv1.EntityRisk_USER && spec.Target == riskv1.EntityRisk_SESSION {
			return errors.Errorf("A SESSION target requires a trigger that has a Session")
		}
	case *riskv1.ResponsePolicy_Spec_Trigger_Detection_:
		trigger := spec.Trigger.GetDetection()
		hasRefs := len(trigger.GetDetectionRuleRefs()) > 0
		switch {
		case trigger.GetAllDetectionRules() && hasRefs:
			return errors.Errorf("allDetectionRules cannot be used with detectionRuleRefs")
		case !trigger.GetAllDetectionRules() && !hasRefs:
			return errors.Errorf("Either allDetectionRules or detectionRuleRefs must be set")
		}
		if len(trigger.GetDetectionRuleRefs()) > maxTriggerRules {
			return errors.Errorf("The detectionRuleRefs must not exceed %d", maxTriggerRules)
		}
		if err := validateRefs("detectionRuleRefs",
			trigger.GetDetectionRuleRefs(), uriskv1.KindDetectionRule); err != nil {
			return err
		}
		if trigger.GetMinSeverity() != riskv1.Severity_SEVERITY_UNSET {
			if err := validateSeverity("trigger minSeverity", trigger.MinSeverity); err != nil {
				return err
			}
		}
	default:
		return errors.Errorf("The trigger type must be set")
	}

	if len(spec.Effects) == 0 || len(spec.Effects) > maxPolicyEffects {
		return errors.Errorf("The effects must be between 1 and %d", maxPolicyEffects)
	}
	for i, effect := range spec.Effects {
		if err := validateEffect(effect); err != nil {
			return err
		}
		if slices.ContainsFunc(spec.Effects[:i], func(o *riskv1.ResponseAction_Spec_Effect) bool {
			return isSameEffectType(o, effect)
		}) {
			return errors.Errorf("Duplicate effect types")
		}
	}
	if slices.ContainsFunc(spec.Effects, func(o *riskv1.ResponseAction_Spec_Effect) bool {
		return o.GetRevokeSessions() != nil
	}) && slices.ContainsFunc(spec.Effects, func(o *riskv1.ResponseAction_Spec_Effect) bool {
		return o.GetRequireReauthentication() != nil
	}) {
		return errors.Errorf("revokeSessions and requireReauthentication cannot be used together")
	}

	if spec.MaxActionsPerHour > maxActionsPerHour {
		return errors.Errorf("maxActionsPerHour must not exceed %d", maxActionsPerHour)
	}
	if GetMaxActionsPerHour(spec) < len(spec.Effects) {
		return errors.Errorf("maxActionsPerHour must not be lower than the number of the effects")
	}

	return nil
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

func ValidateSetRiskOverride(req *riskv1.SetRiskOverrideRequest) error {
	if err := ValidateEntityRef(req.EntityRef); err != nil {
		return err
	}
	if err := validateEnum("level", req.Level, corev1.RiskState_Level_name); err != nil {
		return err
	}
	if err := ValidateReason(req.Reason, true); err != nil {
		return err
	}

	return validateDuration("duration", req.Duration, time.Minute, MaxOverrideDuration)
}

func ValidateClearRiskOverride(req *riskv1.ClearRiskOverrideRequest) error {
	if err := ValidateEntityRef(req.EntityRef); err != nil {
		return err
	}
	if req.ResourceVersion == "" {
		return errors.Errorf("The resourceVersion must be set")
	}

	return nil
}

func ValidateReviewDetection(req *riskv1.ReviewDetectionRequest) error {
	if len(req.DetectionRefs) == 0 || len(req.DetectionRefs) > MaxReviewDetections {
		return errors.Errorf("The detectionRefs must be between 1 and %d", MaxReviewDetections)
	}

	uids := make(map[string]bool, len(req.DetectionRefs))
	for _, ref := range req.DetectionRefs {
		if err := ValidateRef("detectionRefs", ref, uriskv1.KindDetection); err != nil {
			return err
		}
		if ref.Uid == "" || ref.ResourceVersion == "" {
			return errors.Errorf("The uid and the resourceVersion of every Detection must be set")
		}
		if uids[ref.Uid] {
			return errors.Errorf("Duplicate Detection: %s", ref.Uid)
		}
		uids[ref.Uid] = true
	}

	if err := validateEnum("state", req.State, riskv1.Detection_Status_Review_State_name); err != nil {
		return err
	}

	return ValidateReason(req.Reason, false)
}

func ValidateClusterConfigSpec(spec *riskv1.ClusterConfig_Spec) error {
	if spec == nil {
		return errors.Errorf("Nil spec")
	}

	if err := validateRefs("protectedUserRefs",
		spec.GetResponse().GetProtectedUserRefs(), ucorev1.KindUser); err != nil {
		return err
	}

	return validateRefs("protectedGroupRefs",
		spec.GetResponse().GetProtectedGroupRefs(), ucorev1.KindGroup)
}
