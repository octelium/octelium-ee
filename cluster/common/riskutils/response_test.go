// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskutils

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestToRiskLevel(t *testing.T) {
	for sev, name := range riskv1.Severity_name {
		if sev == 0 {
			continue
		}
		assert.Equal(t, name, ToRiskLevel(riskv1.Severity(sev)).String())
	}
	assert.Equal(t, corev1.RiskState_LEVEL_UNSET, ToRiskLevel(riskv1.Severity_SEVERITY_UNSET))
	assert.Equal(t, corev1.RiskState_LEVEL_UNSET, ToRiskLevel(100))
}

func TestGetEffectiveUser(t *testing.T) {
	now := time.Now()

	usr := &corev1.User{
		Status: &corev1.User_Status{
			Risk: &corev1.RiskState{
				Level:     corev1.RiskState_HIGH,
				ExpiresAt: timestamppb.New(now.Add(time.Minute)),
			},
		},
	}

	assert.True(t, GetEffectiveUser(usr, now) == usr)
	assert.Nil(t, GetEffectiveUser(nil, now))

	ret := GetEffectiveUser(usr, now.Add(time.Minute))
	assert.Nil(t, ret.Status.Risk)
	assert.NotNil(t, usr.Status.Risk)

	usr.Status.Risk.Level = corev1.RiskState_LEVEL_UNSET
	assert.Nil(t, GetEffectiveUser(usr, now).Status.Risk)
}

func condAll(of ...*riskv1.ResponsePolicy_Spec_Condition) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_All_{
			All: &riskv1.ResponsePolicy_Spec_Condition_All{Of: of},
		},
	}
}

func condAny(of ...*riskv1.ResponsePolicy_Spec_Condition) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_Any_{
			Any: &riskv1.ResponsePolicy_Spec_Condition_Any{Of: of},
		},
	}
}

func condNot(c *riskv1.ResponsePolicy_Spec_Condition) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_Not{Not: c},
	}
}

func condRule(ref *metav1.ObjectReference) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_DetectionRuleRef{DetectionRuleRef: ref},
	}
}

func condSeverity(severity riskv1.Severity) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_MinSeverity{MinSeverity: severity},
	}
}

func condConfidence(confidence uint32) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_MinConfidence{MinConfidence: confidence},
	}
}

func condUser(ref *metav1.ObjectReference) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_UserRef{UserRef: ref},
	}
}

func condUserType(typ corev1.User_Spec_Type) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_UserType{UserType: typ},
	}
}

func condGroup(ref *metav1.ObjectReference) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_GroupRef{GroupRef: ref},
	}
}

func condMatch(match string) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_Match{Match: match},
	}
}

func newResponsePolicySpec() *riskv1.ResponsePolicy_Spec {
	return &riskv1.ResponsePolicy_Spec{
		Mode:      riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Condition: condRule(&metav1.ObjectReference{Name: "impossible-travel"}),
		Target:    riskv1.EntityRisk_SESSION,
		Effects: []*riskv1.ResponseAction_Spec_Effect{
			{
				Type: &riskv1.ResponseAction_Spec_Effect_RestrictAccess_{
					RestrictAccess: &riskv1.ResponseAction_Spec_Effect_RestrictAccess{
						Duration:      &metav1.Duration{Type: &metav1.Duration_Hours{Hours: 2}},
						ServiceRefs:   []*metav1.ObjectReference{{Name: "db.default"}},
						NamespaceRefs: []*metav1.ObjectReference{{Name: "prod"}},
					},
				},
			},
			{
				Type: &riskv1.ResponseAction_Spec_Effect_RevokeSessions_{
					RevokeSessions: &riskv1.ResponseAction_Spec_Effect_RevokeSessions{},
				},
			},
		},
	}
}

func newStepUpEffect(stepUp *corev1.Policy_Spec_Rule_Requirement_StepUp) *riskv1.ResponseAction_Spec_Effect {
	return &riskv1.ResponseAction_Spec_Effect{
		Type: &riskv1.ResponseAction_Spec_Effect_RequireStepUp_{
			RequireStepUp: &riskv1.ResponseAction_Spec_Effect_RequireStepUp{
				AllServices: true,
				StepUp:      stepUp,
			},
		},
	}
}

func TestValidateResponsePolicySpec(t *testing.T) {
	valid := newResponsePolicySpec()
	assert.Nil(t, ValidateResponsePolicySpec(valid))

	stepUp := pbutils.Clone(valid).(*riskv1.ResponsePolicy_Spec)
	stepUp.Target = riskv1.EntityRisk_USER
	stepUp.Effects[0] = newStepUpEffect(nil)
	assert.Nil(t, ValidateResponsePolicySpec(stepUp))

	approval := pbutils.Clone(valid).(*riskv1.ResponsePolicy_Spec)
	approval.Mode = riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL
	approval.Condition = nil
	assert.Nil(t, ValidateResponsePolicySpec(approval))

	for _, tc := range []struct {
		name   string
		update func(*riskv1.ResponsePolicy_Spec)
	}{
		{"nil", nil},
		{"mode", func(s *riskv1.ResponsePolicy_Spec) { s.Mode = riskv1.ResponsePolicy_Spec_MODE_UNSET }},
		{"unknown mode", func(s *riskv1.ResponsePolicy_Spec) { s.Mode = 100 }},
		{"automatic without a condition", func(s *riskv1.ResponsePolicy_Spec) { s.Condition = nil }},
		{"automatic with an unbound condition", func(s *riskv1.ResponsePolicy_Spec) {
			s.Condition = condSeverity(riskv1.Severity_HIGH)
		}},
		{"target", func(s *riskv1.ResponsePolicy_Spec) { s.Target = riskv1.EntityRisk_KIND_UNSET }},
		{"min severity", func(s *riskv1.ResponsePolicy_Spec) {
			s.Condition = condAll(s.Condition, condSeverity(100))
		}},
		{"detection rule", func(s *riskv1.ResponsePolicy_Spec) {
			s.Condition = condRule(&metav1.ObjectReference{})
		}},
		{"no effects", func(s *riskv1.ResponsePolicy_Spec) { s.Effects = nil }},
		{"effect type", func(s *riskv1.ResponsePolicy_Spec) { s.Effects[1].Type = nil }},
		{"duplicate effect type", func(s *riskv1.ResponsePolicy_Spec) {
			s.Effects[1] = &riskv1.ResponseAction_Spec_Effect{
				Type: &riskv1.ResponseAction_Spec_Effect_RestrictAccess_{
					RestrictAccess: &riskv1.ResponseAction_Spec_Effect_RestrictAccess{AllServices: true},
				},
			}
		}},
		{"step-up of a Session", func(s *riskv1.ResponsePolicy_Spec) {
			s.Effects[0] = newStepUpEffect(nil)
		}},
		{"service", func(s *riskv1.ResponsePolicy_Spec) {
			s.Effects[0].GetRestrictAccess().ServiceRefs[0].Name = ""
		}},
		{"long duration", func(s *riskv1.ResponsePolicy_Spec) {
			s.Effects[0].GetRestrictAccess().Duration = &metav1.Duration{Type: &metav1.Duration_Days{Days: 8}}
		}},
		{"max actions per hour", func(s *riskv1.ResponsePolicy_Spec) { s.MaxActionsPerHour = 100000 }},
		{"max actions per hour below the effects", func(s *riskv1.ResponsePolicy_Spec) { s.MaxActionsPerHour = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.update == nil {
				assert.NotNil(t, ValidateResponsePolicySpec(nil))
				return
			}
			spec := pbutils.Clone(valid).(*riskv1.ResponsePolicy_Spec)
			tc.update(spec)
			assert.NotNil(t, ValidateResponsePolicySpec(spec))
		})
	}
}

func TestIsConditionBound(t *testing.T) {
	rule := condRule(&metav1.ObjectReference{Name: "a"})
	severity := condSeverity(riskv1.Severity_HIGH)

	for _, tc := range []struct {
		name    string
		cond    *riskv1.ResponsePolicy_Spec_Condition
		isBound bool
	}{
		{name: "unset"},
		{name: "rule", cond: rule, isBound: true},
		{name: "severity", cond: severity},
		{name: "all of a rule and a severity", cond: condAll(rule, severity), isBound: true},
		{name: "all of severities", cond: condAll(severity, severity)},
		{name: "any of rules", cond: condAny(rule, condRule(&metav1.ObjectReference{Name: "b"})), isBound: true},
		{name: "any of a rule and a severity", cond: condAny(rule, severity)},
		{name: "empty any", cond: condAny()},
		{name: "not of a rule", cond: condNot(rule)},
		{name: "nested", cond: condAll(severity, condAny(rule, condAll(rule, severity))), isBound: true},
		{name: "nested unbound", cond: condAll(severity, condAny(rule, condNot(rule)))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.isBound, IsConditionBound(tc.cond))
		})
	}
}

func TestValidateResponseActionSpec(t *testing.T) {
	restrict := &riskv1.ResponseAction_Spec_Effect{
		Type: &riskv1.ResponseAction_Spec_Effect_RestrictAccess_{
			RestrictAccess: &riskv1.ResponseAction_Spec_Effect_RestrictAccess{AllServices: true},
		},
	}

	assert.Nil(t, ValidateResponseActionSpec(&riskv1.ResponseAction_Spec{
		EntityRef: &metav1.ObjectReference{Kind: "User", Name: "alice"},
		Effect:    restrict,
	}))
	assert.Nil(t, ValidateResponseActionSpec(&riskv1.ResponseAction_Spec{
		EntityRef: &metav1.ObjectReference{Kind: "Session", Name: "alice-abc"},
		Effect: &riskv1.ResponseAction_Spec_Effect{
			Type: &riskv1.ResponseAction_Spec_Effect_RevokeSessions_{
				RevokeSessions: &riskv1.ResponseAction_Spec_Effect_RevokeSessions{},
			},
		},
		DetectionRef: &metav1.ObjectReference{Name: "brute-force-0123456789ab"},
	}))

	assert.NotNil(t, ValidateResponseActionSpec(nil))
	assert.NotNil(t, ValidateResponseActionSpec(&riskv1.ResponseAction_Spec{
		Effect: restrict,
	}))
	assert.NotNil(t, ValidateResponseActionSpec(&riskv1.ResponseAction_Spec{
		EntityRef: &metav1.ObjectReference{Name: "alice"},
		Effect:    restrict,
	}))
	assert.NotNil(t, ValidateResponseActionSpec(&riskv1.ResponseAction_Spec{
		EntityRef: &metav1.ObjectReference{Kind: "Device", Name: "alice"},
		Effect:    restrict,
	}))
	assert.NotNil(t, ValidateResponseActionSpec(&riskv1.ResponseAction_Spec{
		EntityRef: &metav1.ObjectReference{Kind: "User", Name: "alice"},
	}))
	assert.NotNil(t, ValidateResponseActionSpec(&riskv1.ResponseAction_Spec{
		EntityRef: &metav1.ObjectReference{Kind: "User", Name: "alice"},
		Effect:    restrict,
		Reason:    string(make([]byte, MaxReason+1)),
	}))
	assert.NotNil(t, ValidateResponseActionSpec(&riskv1.ResponseAction_Spec{
		EntityRef:    &metav1.ObjectReference{Kind: "User", Name: "alice"},
		Effect:       restrict,
		DetectionRef: &metav1.ObjectReference{Kind: "User", Name: "alice"},
	}))

	assert.Equal(t, DefaultMaxActionsPerHour, GetMaxActionsPerHour(&riskv1.ResponsePolicy_Spec{}))
	assert.Equal(t, EffectKindRestrictAccess, GetEffectKind(restrict))
	assert.Equal(t, "", GetEffectKind(nil))
}

func TestValidateRequireStepUp(t *testing.T) {
	validate := func(kind string, effect *riskv1.ResponseAction_Spec_Effect) error {
		return ValidateResponseActionSpec(&riskv1.ResponseAction_Spec{
			EntityRef: &metav1.ObjectReference{Kind: kind, Name: "alice"},
			Effect:    effect,
		})
	}

	assert.Nil(t, validate("User", newStepUpEffect(nil)))
	assert.ErrorContains(t, validate("Session", newStepUpEffect(nil)), "can only be applied to a User")
	assert.Nil(t, validate("User", newStepUpEffect(&corev1.Policy_Spec_Rule_Requirement_StepUp{
		AuthenticatorTypes:      []corev1.Authenticator_Status_Type{corev1.Authenticator_Status_FIDO},
		MaxAge:                  &metav1.Duration{Type: &metav1.Duration_Hours{Hours: 1}},
		RequireUserVerification: true,
	})))
	assert.ErrorContains(t, validate("User", newStepUpEffect(&corev1.Policy_Spec_Rule_Requirement_StepUp{
		NotBefore: pbutils.Now(),
	})), "notBefore")
	assert.NotNil(t, validate("User", newStepUpEffect(&corev1.Policy_Spec_Rule_Requirement_StepUp{
		AuthenticatorTypes: []corev1.Authenticator_Status_Type{corev1.Authenticator_Status_TPM},
	})))

	for name, update := range map[string]func(*riskv1.ResponseAction_Spec_Effect_RequireStepUp){
		"no scope": func(s *riskv1.ResponseAction_Spec_Effect_RequireStepUp) { s.AllServices = false },
		"two scopes": func(s *riskv1.ResponseAction_Spec_Effect_RequireStepUp) {
			s.ServiceRefs = []*metav1.ObjectReference{{Name: "db.default"}}
		},
		"invalid Service": func(s *riskv1.ResponseAction_Spec_Effect_RequireStepUp) {
			s.AllServices = false
			s.ServiceRefs = []*metav1.ObjectReference{{}}
		},
		"invalid Namespace": func(s *riskv1.ResponseAction_Spec_Effect_RequireStepUp) {
			s.AllServices = false
			s.NamespaceRefs = []*metav1.ObjectReference{{}}
		},
		"long duration": func(s *riskv1.ResponseAction_Spec_Effect_RequireStepUp) {
			s.Duration = &metav1.Duration{Type: &metav1.Duration_Days{Days: 8}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			effect := newStepUpEffect(nil)
			update(effect.GetRequireStepUp())
			assert.NotNil(t, validate("User", effect))
		})
	}
}

func TestGetEffect(t *testing.T) {
	restrict := &riskv1.ResponseAction_Spec_Effect{
		Type: &riskv1.ResponseAction_Spec_Effect_RestrictAccess_{
			RestrictAccess: &riskv1.ResponseAction_Spec_Effect_RestrictAccess{AllServices: true},
		},
	}
	revoke := &riskv1.ResponseAction_Spec_Effect{
		Type: &riskv1.ResponseAction_Spec_Effect_RevokeSessions_{
			RevokeSessions: &riskv1.ResponseAction_Spec_Effect_RevokeSessions{},
		},
	}

	for _, tc := range []struct {
		effect   *riskv1.ResponseAction_Spec_Effect
		kind     string
		duration time.Duration
		hasScope bool
	}{
		{nil, "", 0, false},
		{restrict, EffectKindRestrictAccess, time.Hour, true},
		{revoke, EffectKindRevokeSessions, 0, false},
		{newStepUpEffect(nil), EffectKindRequireStepUp, 24 * time.Hour, true},
	} {
		assert.Equal(t, tc.kind, GetEffectKind(tc.effect))
		assert.Equal(t, tc.duration, GetEffectDuration(tc.effect))
		scope := GetEffectScope(tc.effect)
		assert.Equal(t, tc.hasScope, scope != nil)
		if tc.hasScope {
			assert.True(t, scope.GetAllServices())
		}
	}
}

func TestValidateReason(t *testing.T) {
	assert.Nil(t, ValidateReason("", false))
	assert.NotNil(t, ValidateReason("", true))
	assert.NotNil(t, ValidateReason(" \t\n", true))
	assert.Nil(t, ValidateReason(strings.Repeat("é", MaxReason), true))
	assert.NotNil(t, ValidateReason(strings.Repeat("é", MaxReason+1), false))
}

func TestValidateComment(t *testing.T) {
	assert.Nil(t, ValidateComment("a"))
	assert.NotNil(t, ValidateComment(""))
	assert.NotNil(t, ValidateComment(" \t\n"))
	assert.Nil(t, ValidateComment(strings.Repeat("é", MaxComment)))
	assert.NotNil(t, ValidateComment(strings.Repeat("é", MaxComment+1)))
}

func TestValidateCreateDetection(t *testing.T) {
	req := &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: "User", Name: "alice"},
		Severity:  riskv1.Severity_HIGH,
		Reason:    "Compromised laptop",
	}
	assert.Nil(t, ValidateCreateDetection(req))
	assert.Equal(t, DefaultManualDuration, GetManualDuration(req))

	req.BaseScore = 74
	assert.Nil(t, ValidateCreateDetection(req))

	for _, tc := range []struct {
		name   string
		update func(*riskv1.CreateDetectionRequest)
	}{
		{"blank reason", func(r *riskv1.CreateDetectionRequest) { r.Reason = "  " }},
		{"severity", func(r *riskv1.CreateDetectionRequest) { r.Severity = riskv1.Severity_SEVERITY_UNSET }},
		{"base score below the band", func(r *riskv1.CreateDetectionRequest) { r.BaseScore = 50 }},
		{"base score above the band", func(r *riskv1.CreateDetectionRequest) { r.BaseScore = 76 }},
		{"long duration", func(r *riskv1.CreateDetectionRequest) {
			r.Duration = &metav1.Duration{Type: &metav1.Duration_Days{Days: 8}}
		}},
		{"short duration", func(r *riskv1.CreateDetectionRequest) {
			r.Duration = &metav1.Duration{Type: &metav1.Duration_Minutes{Minutes: 14}}
		}},
		{"no kind", func(r *riskv1.CreateDetectionRequest) { r.EntityRef.Kind = "" }},
		{"device", func(r *riskv1.CreateDetectionRequest) { r.EntityRef.Kind = "Device" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cur := pbutils.Clone(req).(*riskv1.CreateDetectionRequest)
			tc.update(cur)
			assert.NotNil(t, ValidateCreateDetection(cur))
		})
	}
}

func TestValidateTriageDetection(t *testing.T) {
	newReq := func() *riskv1.TriageDetectionRequest {
		return &riskv1.TriageDetectionRequest{
			DetectionRefs: []*metav1.ObjectReference{{Uid: "a", ResourceVersion: "1"}, {Uid: "b", ResourceVersion: "1"}},
			Status:        riskv1.Detection_Status_Triage_CLOSED,
			Verdict:       riskv1.Detection_Status_Triage_FALSE_POSITIVE,
			Reason:        "Known scanner",
		}
	}
	assert.Nil(t, ValidateTriageDetection(newReq()))

	for _, tc := range []struct {
		name    string
		update  func(*riskv1.TriageDetectionRequest)
		isValid bool
	}{
		{"assignment only", func(r *riskv1.TriageDetectionRequest) {
			r.Status, r.Verdict, r.Reason = 0, 0, ""
			r.AssigneeRef = &metav1.ObjectReference{Name: "bob"}
		}, true},
		{"unassign only", func(r *riskv1.TriageDetectionRequest) {
			r.Status, r.Verdict = 0, 0
			r.Unassign = true
		}, true},
		{"true positive while investigating", func(r *riskv1.TriageDetectionRequest) {
			r.Status = riskv1.Detection_Status_Triage_INVESTIGATING
			r.Verdict = riskv1.Detection_Status_Triage_TRUE_POSITIVE
		}, true},
		{"closed without a verdict", func(r *riskv1.TriageDetectionRequest) {
			r.Verdict = 0
		}, true},
		{"nothing", func(r *riskv1.TriageDetectionRequest) { r.Status, r.Verdict = 0, 0 }, false},
		{"benign positive while open", func(r *riskv1.TriageDetectionRequest) {
			r.Status = riskv1.Detection_Status_Triage_OPEN
			r.Verdict = riskv1.Detection_Status_Triage_BENIGN_POSITIVE
		}, false},
		{"undetermined without status", func(r *riskv1.TriageDetectionRequest) {
			r.Status = 0
			r.Verdict = riskv1.Detection_Status_Triage_UNDETERMINED
		}, false},
		{"unknown status", func(r *riskv1.TriageDetectionRequest) { r.Status = 100 }, false},
		{"unknown verdict", func(r *riskv1.TriageDetectionRequest) { r.Verdict = 100 }, false},
		{"assignee and unassign", func(r *riskv1.TriageDetectionRequest) {
			r.AssigneeRef = &metav1.ObjectReference{Name: "bob"}
			r.Unassign = true
		}, false},
		{"assignee kind", func(r *riskv1.TriageDetectionRequest) {
			r.AssigneeRef = &metav1.ObjectReference{Kind: "Group", Name: "bob"}
		}, false},
		{"long reason", func(r *riskv1.TriageDetectionRequest) {
			r.Reason = strings.Repeat("a", MaxReason+1)
		}, false},
		{"duplicate", func(r *riskv1.TriageDetectionRequest) { r.DetectionRefs[1].Uid = "a" }, false},
		{"no uid", func(r *riskv1.TriageDetectionRequest) { r.DetectionRefs[1].Uid = "" }, false},
		{"no version", func(r *riskv1.TriageDetectionRequest) { r.DetectionRefs[1].ResourceVersion = "" }, false},
		{"kind", func(r *riskv1.TriageDetectionRequest) { r.DetectionRefs[1].Kind = "User" }, false},
		{"nil ref", func(r *riskv1.TriageDetectionRequest) { r.DetectionRefs[1] = nil }, false},
		{"no refs", func(r *riskv1.TriageDetectionRequest) { r.DetectionRefs = nil }, false},
		{"too many refs", func(r *riskv1.TriageDetectionRequest) {
			r.DetectionRefs = nil
			for i := range MaxTriageDetections + 1 {
				r.DetectionRefs = append(r.DetectionRefs, &metav1.ObjectReference{
					Uid:             fmt.Sprintf("%d", i),
					ResourceVersion: "1",
				})
			}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := newReq()
			tc.update(req)
			err := ValidateTriageDetection(req)
			assert.Equal(t, tc.isValid, err == nil, "%+v", err)
		})
	}
}

func TestValidateClusterConfigSpec(t *testing.T) {
	assert.Nil(t, ValidateClusterConfigSpec(&riskv1.ClusterConfig_Spec{}))
	assert.Nil(t, ValidateClusterConfigSpec(&riskv1.ClusterConfig_Spec{
		Response: &riskv1.ClusterConfig_Spec_Response{
			ProtectedUserRefs:  []*metav1.ObjectReference{{Name: "root"}},
			ProtectedGroupRefs: []*metav1.ObjectReference{{Name: "break-glass"}},
		},
	}))

	assert.NotNil(t, ValidateClusterConfigSpec(nil))
	assert.NotNil(t, ValidateClusterConfigSpec(&riskv1.ClusterConfig_Spec{
		Response: &riskv1.ClusterConfig_Spec_Response{
			ProtectedGroupRefs: []*metav1.ObjectReference{{}},
		},
	}))
}

func TestValidateScope(t *testing.T) {
	refs := []*metav1.ObjectReference{{Name: "db.default"}}

	for _, tc := range []struct {
		restrict *riskv1.ResponseAction_Spec_Effect_RestrictAccess
		isValid  bool
	}{
		{&riskv1.ResponseAction_Spec_Effect_RestrictAccess{}, false},
		{&riskv1.ResponseAction_Spec_Effect_RestrictAccess{AllServices: true}, true},
		{&riskv1.ResponseAction_Spec_Effect_RestrictAccess{ServiceRefs: refs}, true},
		{&riskv1.ResponseAction_Spec_Effect_RestrictAccess{NamespaceRefs: refs}, true},
		{&riskv1.ResponseAction_Spec_Effect_RestrictAccess{AllServices: true, ServiceRefs: refs}, false},
		{&riskv1.ResponseAction_Spec_Effect_RestrictAccess{AllServices: true, NamespaceRefs: refs}, false},
	} {
		err := ValidateResponseActionSpec(&riskv1.ResponseAction_Spec{
			EntityRef: &metav1.ObjectReference{Kind: "User", Name: "alice"},
			Effect: &riskv1.ResponseAction_Spec_Effect{
				Type: &riskv1.ResponseAction_Spec_Effect_RestrictAccess_{RestrictAccess: tc.restrict},
			},
		})
		assert.Equal(t, tc.isValid, err == nil, "%+v", tc.restrict)
	}
}

func TestValidateCondition(t *testing.T) {
	ref := &metav1.ObjectReference{Name: "a"}
	rule := condRule(ref)

	nest := func(depth int) *riskv1.ResponsePolicy_Spec_Condition {
		ret := condUser(ref)
		for range depth - 1 {
			ret = condNot(ret)
		}
		return ret
	}
	repeat := func(count int) []*riskv1.ResponsePolicy_Spec_Condition {
		return slices.Repeat([]*riskv1.ResponsePolicy_Spec_Condition{condUser(ref)}, count)
	}

	for _, tc := range []struct {
		name    string
		cond    *riskv1.ResponsePolicy_Spec_Condition
		isValid bool
	}{
		{name: "unset type", cond: &riskv1.ResponsePolicy_Spec_Condition{}},
		{name: "rule", cond: rule, isValid: true},
		{name: "rule without a name", cond: condRule(&metav1.ObjectReference{})},
		{name: "rule kind", cond: condRule(&metav1.ObjectReference{Kind: "User", Name: "a"})},
		{name: "severity", cond: condSeverity(riskv1.Severity_LOW), isValid: true},
		{name: "unset severity", cond: condSeverity(riskv1.Severity_SEVERITY_UNSET)},
		{name: "unknown severity", cond: condSeverity(100)},
		{name: "confidence", cond: condConfidence(30), isValid: true},
		{name: "unset confidence", cond: condConfidence(0)},
		{name: "large confidence", cond: condConfidence(101)},
		{name: "user", cond: condUser(ref), isValid: true},
		{name: "user kind", cond: condUser(&metav1.ObjectReference{Kind: "Group", Name: "a"})},
		{name: "user type", cond: condUserType(corev1.User_Spec_WORKLOAD), isValid: true},
		{name: "unset user type", cond: condUserType(corev1.User_Spec_TYPE_UNKNOWN)},
		{name: "group", cond: condGroup(ref), isValid: true},
		{name: "unset group", cond: condGroup(nil)},
		{name: "match", cond: condMatch("ctx.user.spec.isDisabled"), isValid: true},
		{name: "empty match", cond: condMatch("")},
		{name: "blank match", cond: condMatch(" \n\t")},
		{name: "long match", cond: condMatch(strings.Repeat("a", maxConditionMatch+1))},
		{
			name: "nested",
			cond: condAll(condAny(condUser(ref), condGroup(ref)),
				condNot(condAny(condUserType(corev1.User_Spec_WORKLOAD), condMatch("true")))),
			isValid: true,
		},
		{name: "empty all", cond: condAll()},
		{name: "empty any", cond: condAny()},
		{name: "unset all", cond: &riskv1.ResponsePolicy_Spec_Condition{
			Type: &riskv1.ResponsePolicy_Spec_Condition_All_{},
		}},
		{name: "unset not", cond: condNot(nil)},
		{name: "nested unset", cond: condAll(condUser(ref), condAny(condUser(ref), nil))},
		{name: "max depth", cond: nest(MaxFilterDepth - 1), isValid: true},
		{name: "too deep", cond: nest(MaxFilterDepth)},
		{name: "max conditions", cond: condAny(repeat(MaxFilterNodes - 3)...), isValid: true},
		{name: "too many conditions", cond: condAny(repeat(MaxFilterNodes - 2)...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := newResponsePolicySpec()
			spec.Condition = condAll(rule, tc.cond)
			err := ValidateResponsePolicySpec(spec)
			assert.Equal(t, tc.isValid, err == nil, "%+v", err)
		})
	}
}
