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
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

const (
	DefaultRestrictDuration  = time.Hour
	DefaultStepUpDuration    = 24 * time.Hour
	MaxEffectDuration        = 7 * 24 * time.Hour
	DefaultManualDuration    = 24 * time.Hour
	MaxManualDuration        = 7 * 24 * time.Hour
	DefaultMaxActionsPerHour = 20
	MaxReason                = 1024
	MaxComment               = 4096
	MaxTriageDetections      = 100

	EffectKindRestrictAccess = "restrict-access"
	EffectKindRevokeSessions = "revoke-sessions"
	EffectKindRequireStepUp  = "require-step-up"

	maxPolicyEffects  = 3
	maxActionsPerHour = 10000
	maxRefs           = 64
	maxConditionMatch = 8192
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

type EffectScope interface {
	GetServiceRefs() []*metav1.ObjectReference
	GetNamespaceRefs() []*metav1.ObjectReference
	GetAllServices() bool
}

func GetEffectScope(effect *riskv1.ResponseAction_Spec_Effect) EffectScope {
	switch effect.GetType().(type) {
	case *riskv1.ResponseAction_Spec_Effect_RestrictAccess_:
		return effect.GetRestrictAccess()
	case *riskv1.ResponseAction_Spec_Effect_RequireStepUp_:
		return effect.GetRequireStepUp()
	default:
		return nil
	}
}

func GetEffectDuration(effect *riskv1.ResponseAction_Spec_Effect) time.Duration {
	switch effect.GetType().(type) {
	case *riskv1.ResponseAction_Spec_Effect_RestrictAccess_:
		return toDuration(effect.GetRestrictAccess().GetDuration(), DefaultRestrictDuration)
	case *riskv1.ResponseAction_Spec_Effect_RequireStepUp_:
		return toDuration(effect.GetRequireStepUp().GetDuration(), DefaultStepUpDuration)
	default:
		return 0
	}
}

func GetMaxActionsPerHour(spec *riskv1.ResponsePolicy_Spec) int {
	if spec.MaxActionsPerHour == 0 {
		return DefaultMaxActionsPerHour
	}

	return int(spec.MaxActionsPerHour)
}

func GetManualDuration(req *riskv1.CreateDetectionRequest) time.Duration {
	return toDuration(req.Duration, DefaultManualDuration)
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

func GetEffectKind(effect *riskv1.ResponseAction_Spec_Effect) string {
	switch effect.GetType().(type) {
	case *riskv1.ResponseAction_Spec_Effect_RestrictAccess_:
		return EffectKindRestrictAccess
	case *riskv1.ResponseAction_Spec_Effect_RevokeSessions_:
		return EffectKindRevokeSessions
	case *riskv1.ResponseAction_Spec_Effect_RequireStepUp_:
		return EffectKindRequireStepUp
	default:
		return ""
	}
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

func validateEffectScope(scope EffectScope) error {
	hasRefs := len(scope.GetServiceRefs())+len(scope.GetNamespaceRefs()) > 0
	switch {
	case scope.GetAllServices() && hasRefs:
		return errors.Errorf("allServices cannot be used with serviceRefs or namespaceRefs")
	case !scope.GetAllServices() && !hasRefs:
		return errors.Errorf("Either allServices, serviceRefs or namespaceRefs must be set")
	}
	if err := validateRefs("serviceRefs", scope.GetServiceRefs(), ucorev1.KindService); err != nil {
		return err
	}
	return validateRefs("namespaceRefs", scope.GetNamespaceRefs(), ucorev1.KindNamespace)
}

func validateEffect(effect *riskv1.ResponseAction_Spec_Effect, target riskv1.EntityRisk_Kind) error {
	switch effect.GetType().(type) {
	case *riskv1.ResponseAction_Spec_Effect_RestrictAccess_:
		restrict := effect.GetRestrictAccess()
		if err := validateDuration("duration", restrict.GetDuration(),
			time.Minute, MaxEffectDuration); err != nil {
			return err
		}
		return validateEffectScope(restrict)
	case *riskv1.ResponseAction_Spec_Effect_RevokeSessions_:
		return nil
	case *riskv1.ResponseAction_Spec_Effect_RequireStepUp_:
		requireStepUp := effect.GetRequireStepUp()
		if target != riskv1.EntityRisk_USER {
			return errors.Errorf("requireStepUp can only be applied to a User")
		}
		if err := validateDuration("duration", requireStepUp.GetDuration(),
			time.Minute, MaxEffectDuration); err != nil {
			return err
		}
		if stepUp := requireStepUp.GetStepUp(); stepUp != nil {
			if stepUp.NotBefore != nil {
				return errors.Errorf("The notBefore of the stepUp cannot be set")
			}
			if err := apivalidation.ValidateStepUp(stepUp); err != nil {
				return err
			}
		}
		return validateEffectScope(requireStepUp)
	default:
		return errors.Errorf("The effect type must be set")
	}
}

func ValidateResponseActionSpec(spec *riskv1.ResponseAction_Spec) error {
	if spec == nil {
		return errors.Errorf("Nil spec")
	}

	if err := ValidateEntityRef(spec.EntityRef); err != nil {
		return err
	}
	if err := validateEffect(spec.Effect, GetEntityKind(spec.EntityRef)); err != nil {
		return err
	}
	if spec.DetectionRef != nil {
		if err := ValidateRef("detectionRef", spec.DetectionRef, uriskv1.KindDetection); err != nil {
			return err
		}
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

type conditionValidator struct {
	nodes int
}

func (v *conditionValidator) validate(c *riskv1.ResponsePolicy_Spec_Condition, depth int) error {
	if c == nil {
		return errors.Errorf("The condition must be set")
	}
	if depth > MaxFilterDepth {
		return errors.Errorf("The condition nesting must not exceed %d", MaxFilterDepth)
	}

	v.nodes++
	if v.nodes > MaxFilterNodes {
		return errors.Errorf("The condition must not exceed %d nodes", MaxFilterNodes)
	}

	validateChildren := func(name string, children []*riskv1.ResponsePolicy_Spec_Condition) error {
		if len(children) == 0 {
			return errors.Errorf("Empty %s condition", name)
		}
		for _, child := range children {
			if err := v.validate(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	switch c.Type.(type) {
	case *riskv1.ResponsePolicy_Spec_Condition_All_:
		return validateChildren("all", c.GetAll().GetOf())
	case *riskv1.ResponsePolicy_Spec_Condition_Any_:
		return validateChildren("any", c.GetAny().GetOf())
	case *riskv1.ResponsePolicy_Spec_Condition_Not:
		return v.validate(c.GetNot(), depth+1)
	case *riskv1.ResponsePolicy_Spec_Condition_DetectionRuleRef:
		return ValidateRef("detectionRuleRef", c.GetDetectionRuleRef(), uriskv1.KindDetectionRule)
	case *riskv1.ResponsePolicy_Spec_Condition_MinSeverity:
		return validateSeverity("minSeverity", c.GetMinSeverity())
	case *riskv1.ResponsePolicy_Spec_Condition_MinConfidence:
		if c.GetMinConfidence() == 0 || c.GetMinConfidence() > MaxConfidence {
			return errors.Errorf("The minConfidence must be between 1 and %d", MaxConfidence)
		}
		return nil
	case *riskv1.ResponsePolicy_Spec_Condition_UserRef:
		return ValidateRef("userRef", c.GetUserRef(), ucorev1.KindUser)
	case *riskv1.ResponsePolicy_Spec_Condition_UserType:
		return validateEnum("userType", c.GetUserType(), corev1.User_Spec_Type_name)
	case *riskv1.ResponsePolicy_Spec_Condition_GroupRef:
		return ValidateRef("groupRef", c.GetGroupRef(), ucorev1.KindGroup)
	case *riskv1.ResponsePolicy_Spec_Condition_Match:
		if strings.TrimSpace(c.GetMatch()) == "" {
			return errors.Errorf("The match expression must be set")
		}
		if len(c.GetMatch()) > maxConditionMatch {
			return errors.Errorf("The match expression must not exceed %d bytes", maxConditionMatch)
		}
		return nil
	default:
		return errors.Errorf("The condition type must be set")
	}
}

func IsConditionBound(c *riskv1.ResponsePolicy_Spec_Condition) bool {
	switch c.GetType().(type) {
	case *riskv1.ResponsePolicy_Spec_Condition_DetectionRuleRef:
		return true
	case *riskv1.ResponsePolicy_Spec_Condition_All_:
		return slices.ContainsFunc(c.GetAll().GetOf(), IsConditionBound)
	case *riskv1.ResponsePolicy_Spec_Condition_Any_:
		of := c.GetAny().GetOf()
		return len(of) > 0 && !slices.ContainsFunc(of, func(itm *riskv1.ResponsePolicy_Spec_Condition) bool {
			return !IsConditionBound(itm)
		})
	default:
		return false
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

	if spec.Condition != nil {
		v := &conditionValidator{}
		if err := v.validate(spec.Condition, 1); err != nil {
			return errors.Wrap(err, "condition")
		}
	}

	if spec.Mode == riskv1.ResponsePolicy_Spec_AUTOMATIC && !IsConditionBound(spec.Condition) {
		return errors.Errorf("An AUTOMATIC ResponsePolicy requires a condition that only matches " +
			"the Detections of the DetectionRules that it references")
	}

	if len(spec.Effects) == 0 || len(spec.Effects) > maxPolicyEffects {
		return errors.Errorf("The effects must be between 1 and %d", maxPolicyEffects)
	}
	for i, effect := range spec.Effects {
		if err := validateEffect(effect, spec.Target); err != nil {
			return err
		}
		if slices.ContainsFunc(spec.Effects[:i], func(o *riskv1.ResponseAction_Spec_Effect) bool {
			return GetEffectKind(o) == GetEffectKind(effect)
		}) {
			return errors.Errorf("Duplicate effect types")
		}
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

func ValidateComment(text string) error {
	switch {
	case strings.TrimSpace(text) == "":
		return errors.Errorf("The text must be set")
	case utf8.RuneCountInString(text) > MaxComment:
		return errors.Errorf("The text must not exceed %d characters", MaxComment)
	default:
		return nil
	}
}

func IsClosingVerdict(verdict riskv1.Detection_Status_Triage_Verdict) bool {
	switch verdict {
	case riskv1.Detection_Status_Triage_BENIGN_POSITIVE,
		riskv1.Detection_Status_Triage_FALSE_POSITIVE,
		riskv1.Detection_Status_Triage_UNDETERMINED:
		return true
	default:
		return false
	}
}

func validateOptionalEnum[T ~int32](name string, arg T, names map[int32]string) error {
	if arg == 0 {
		return nil
	}

	return validateEnum(name, arg, names)
}

func ValidateTriageDetection(req *riskv1.TriageDetectionRequest) error {
	if len(req.DetectionRefs) == 0 || len(req.DetectionRefs) > MaxTriageDetections {
		return errors.Errorf("The detectionRefs must be between 1 and %d", MaxTriageDetections)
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

	if err := validateOptionalEnum("status", req.Status, riskv1.Detection_Status_Triage_Status_name); err != nil {
		return err
	}
	if err := validateOptionalEnum("verdict", req.Verdict, riskv1.Detection_Status_Triage_Verdict_name); err != nil {
		return err
	}

	if IsClosingVerdict(req.Verdict) && req.Status != riskv1.Detection_Status_Triage_CLOSED {
		return errors.Errorf("The %s verdict requires the CLOSED status", req.Verdict)
	}

	if req.AssigneeRef != nil {
		if req.Unassign {
			return errors.Errorf("assigneeRef cannot be used with unassign")
		}
		if err := ValidateRef("assigneeRef", req.AssigneeRef, ucorev1.KindUser); err != nil {
			return err
		}
	}

	if req.Status == riskv1.Detection_Status_Triage_STATUS_UNSET &&
		req.Verdict == riskv1.Detection_Status_Triage_VERDICT_UNSET &&
		req.AssigneeRef == nil && !req.Unassign {
		return errors.Errorf("Either the status, the verdict, the assigneeRef or unassign must be set")
	}

	return ValidateReason(req.Reason, false)
}

func ValidateCreateDetection(req *riskv1.CreateDetectionRequest) error {
	if err := ValidateEntityRef(req.EntityRef); err != nil {
		return err
	}
	if req.EntityRef.Kind == "" {
		return errors.Errorf("The kind of the entityRef must be set")
	}
	if err := validateSeverity("severity", req.Severity); err != nil {
		return err
	}
	if err := validateBaseScore(req.Severity, req.BaseScore); err != nil {
		return err
	}
	if err := validateDuration("duration", req.Duration, MinRiskDuration, MaxManualDuration); err != nil {
		return err
	}

	return ValidateReason(req.Reason, true)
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
