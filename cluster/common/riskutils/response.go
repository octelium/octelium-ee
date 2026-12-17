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
	maxTriggerMatch   = 8192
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

type triggerFilterValidator struct {
	isDetection bool
	nodes       int
}

func (v *triggerFilterValidator) validate(f *riskv1.ResponsePolicy_Spec_Trigger_Filter, depth int) error {
	if f == nil {
		return errors.Errorf("The filter must be set")
	}
	if depth > MaxFilterDepth {
		return errors.Errorf("The filter nesting must not exceed %d", MaxFilterDepth)
	}

	v.nodes++
	if v.nodes > MaxFilterNodes {
		return errors.Errorf("The filter must not exceed %d conditions", MaxFilterNodes)
	}

	validateChildren := func(name string, children []*riskv1.ResponsePolicy_Spec_Trigger_Filter) error {
		if len(children) == 0 {
			return errors.Errorf("Empty %s filter", name)
		}
		for _, child := range children {
			if err := v.validate(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	switch f.Type.(type) {
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_All_:
		return validateChildren("all", f.GetAll().GetOf())
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_Any_:
		return validateChildren("any", f.GetAny().GetOf())
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_Not:
		return v.validate(f.GetNot(), depth+1)
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_DetectionRuleRef:
		if !v.isDetection {
			return errors.Errorf("detectionRuleRef requires a Detection trigger")
		}
		return ValidateRef("detectionRuleRef", f.GetDetectionRuleRef(), uriskv1.KindDetectionRule)
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_MinSeverity:
		if !v.isDetection {
			return errors.Errorf("minSeverity requires a Detection trigger")
		}
		return validateSeverity("minSeverity", f.GetMinSeverity())
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_UserRef:
		return ValidateRef("userRef", f.GetUserRef(), ucorev1.KindUser)
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_UserType:
		return validateEnum("userType", f.GetUserType(), corev1.User_Spec_Type_name)
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_GroupRef:
		return ValidateRef("groupRef", f.GetGroupRef(), ucorev1.KindGroup)
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_Match:
		if strings.TrimSpace(f.GetMatch()) == "" {
			return errors.Errorf("The match expression must be set")
		}
		if len(f.GetMatch()) > maxTriggerMatch {
			return errors.Errorf("The match expression must not exceed %d bytes", maxTriggerMatch)
		}
		return nil
	default:
		return errors.Errorf("The filter type must be set")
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
		if trigger.Filter != nil {
			v := &triggerFilterValidator{}
			if err := v.validate(trigger.Filter, 1); err != nil {
				return errors.Wrap(err, "trigger filter")
			}
		}
	case *riskv1.ResponsePolicy_Spec_Trigger_Detection_:
		v := &triggerFilterValidator{
			isDetection: true,
		}
		if err := v.validate(spec.Trigger.GetDetection().GetFilter(), 1); err != nil {
			return errors.Wrap(err, "trigger filter")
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
