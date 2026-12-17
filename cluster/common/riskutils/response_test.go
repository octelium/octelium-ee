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

func triggerAll(of ...*riskv1.ResponsePolicy_Spec_Trigger_Filter) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_All_{
			All: &riskv1.ResponsePolicy_Spec_Trigger_Filter_All{Of: of},
		},
	}
}

func triggerAny(of ...*riskv1.ResponsePolicy_Spec_Trigger_Filter) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_Any_{
			Any: &riskv1.ResponsePolicy_Spec_Trigger_Filter_Any{Of: of},
		},
	}
}

func triggerNot(f *riskv1.ResponsePolicy_Spec_Trigger_Filter) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_Not{Not: f},
	}
}

func triggerRule(ref *metav1.ObjectReference) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_DetectionRuleRef{DetectionRuleRef: ref},
	}
}

func triggerSeverity(severity riskv1.Severity) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_MinSeverity{MinSeverity: severity},
	}
}

func triggerUser(ref *metav1.ObjectReference) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_UserRef{UserRef: ref},
	}
}

func triggerUserType(typ corev1.User_Spec_Type) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_UserType{UserType: typ},
	}
}

func triggerGroup(ref *metav1.ObjectReference) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_GroupRef{GroupRef: ref},
	}
}

func triggerMatch(match string) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
		Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_Match{Match: match},
	}
}

func newResponsePolicySpec() *riskv1.ResponsePolicy_Spec {
	return &riskv1.ResponsePolicy_Spec{
		Mode: riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Trigger: &riskv1.ResponsePolicy_Spec_Trigger{
			Type: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_{
				RiskLevel: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel{
					Kind:     riskv1.EntityRisk_SESSION,
					MinLevel: corev1.RiskState_HIGH,
				},
			},
		},
		Target: riskv1.EntityRisk_SESSION,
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

func TestValidateResponsePolicySpec(t *testing.T) {
	valid := newResponsePolicySpec()
	assert.Nil(t, ValidateResponsePolicySpec(valid))

	detection := pbutils.Clone(valid).(*riskv1.ResponsePolicy_Spec)
	detection.Trigger.Type = &riskv1.ResponsePolicy_Spec_Trigger_Detection_{
		Detection: &riskv1.ResponsePolicy_Spec_Trigger_Detection{
			Filter: triggerRule(&metav1.ObjectReference{Name: "impossible-travel"}),
		},
	}
	assert.Nil(t, ValidateResponsePolicySpec(detection))

	for _, tc := range []struct {
		name   string
		update func(*riskv1.ResponsePolicy_Spec)
	}{
		{"nil", nil},
		{"mode", func(s *riskv1.ResponsePolicy_Spec) { s.Mode = riskv1.ResponsePolicy_Spec_MODE_UNSET }},
		{"unknown mode", func(s *riskv1.ResponsePolicy_Spec) { s.Mode = 100 }},
		{"no trigger", func(s *riskv1.ResponsePolicy_Spec) { s.Trigger = nil }},
		{"target", func(s *riskv1.ResponsePolicy_Spec) { s.Target = riskv1.EntityRisk_KIND_UNSET }},
		{"session target of a user trigger", func(s *riskv1.ResponsePolicy_Spec) {
			s.Trigger.GetRiskLevel().Kind = riskv1.EntityRisk_USER
		}},
		{"trigger kind", func(s *riskv1.ResponsePolicy_Spec) {
			s.Trigger.GetRiskLevel().Kind = riskv1.EntityRisk_KIND_UNSET
		}},
		{"min level", func(s *riskv1.ResponsePolicy_Spec) {
			s.Trigger.GetRiskLevel().MinLevel = corev1.RiskState_LEVEL_UNSET
		}},
		{"min severity", func(s *riskv1.ResponsePolicy_Spec) {
			s.Trigger.Type = &riskv1.ResponsePolicy_Spec_Trigger_Detection_{
				Detection: &riskv1.ResponsePolicy_Spec_Trigger_Detection{Filter: triggerSeverity(100)},
			}
		}},
		{"detection rule", func(s *riskv1.ResponsePolicy_Spec) {
			s.Trigger.Type = &riskv1.ResponsePolicy_Spec_Trigger_Detection_{
				Detection: &riskv1.ResponsePolicy_Spec_Trigger_Detection{
					Filter: triggerRule(&metav1.ObjectReference{}),
				},
			}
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
		{"revocation and reauthentication", func(s *riskv1.ResponsePolicy_Spec) {
			s.Effects[0] = &riskv1.ResponseAction_Spec_Effect{
				Type: &riskv1.ResponseAction_Spec_Effect_RequireReauthentication_{
					RequireReauthentication: &riskv1.ResponseAction_Spec_Effect_RequireReauthentication{},
				},
			}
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
			Type: &riskv1.ResponseAction_Spec_Effect_RequireReauthentication_{
				RequireReauthentication: &riskv1.ResponseAction_Spec_Effect_RequireReauthentication{},
			},
		},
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
		EntityRef:     &metav1.ObjectReference{Kind: "User", Name: "alice"},
		Effect:        restrict,
		DetectionRefs: make([]*metav1.ObjectReference, MaxActionDetections+1),
	}))

	assert.Equal(t, DefaultRestrictDuration, GetRestrictDuration(nil))
	assert.Equal(t, DefaultMaxActionsPerHour, GetMaxActionsPerHour(&riskv1.ResponsePolicy_Spec{}))
}

func TestValidateReason(t *testing.T) {
	assert.Nil(t, ValidateReason("", false))
	assert.NotNil(t, ValidateReason("", true))
	assert.NotNil(t, ValidateReason(" \t\n", true))
	assert.Nil(t, ValidateReason(strings.Repeat("é", MaxReason), true))
	assert.NotNil(t, ValidateReason(strings.Repeat("é", MaxReason+1), false))
}

func TestValidateSetRiskOverride(t *testing.T) {
	req := &riskv1.SetRiskOverrideRequest{
		EntityRef: &metav1.ObjectReference{Kind: "User", Name: "alice"},
		Level:     corev1.RiskState_HIGH,
		Reason:    "Investigation",
	}
	assert.Nil(t, ValidateSetRiskOverride(req))
	assert.Equal(t, DefaultOverrideDuration, GetOverrideDuration(req))

	req.Reason = "  "
	assert.NotNil(t, ValidateSetRiskOverride(req))
	req.Reason = "Investigation"

	req.Level = corev1.RiskState_LEVEL_UNSET
	assert.NotNil(t, ValidateSetRiskOverride(req))
	req.Level = corev1.RiskState_LOW

	req.Duration = &metav1.Duration{Type: &metav1.Duration_Days{Days: 8}}
	assert.NotNil(t, ValidateSetRiskOverride(req))
	req.Duration = nil

	req.EntityRef.Kind = ""
	assert.NotNil(t, ValidateSetRiskOverride(req))
}

func TestValidateReviewDetection(t *testing.T) {
	req := &riskv1.ReviewDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{{Uid: "a", ResourceVersion: "1"}, {Uid: "b", ResourceVersion: "1"}},
		State:         riskv1.Detection_Status_Review_FALSE_POSITIVE,
	}
	assert.Nil(t, ValidateReviewDetection(req))

	req.State = riskv1.Detection_Status_Review_STATE_UNSET
	assert.NotNil(t, ValidateReviewDetection(req))
	req.State = riskv1.Detection_Status_Review_OPEN
	assert.Nil(t, ValidateReviewDetection(req))

	req.DetectionRefs[1].Uid = "a"
	assert.NotNil(t, ValidateReviewDetection(req))
	req.DetectionRefs[1].Uid = ""
	assert.NotNil(t, ValidateReviewDetection(req))
	req.DetectionRefs = nil
	assert.NotNil(t, ValidateReviewDetection(req))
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

func TestValidateTriggerFilter(t *testing.T) {
	ref := &metav1.ObjectReference{Name: "a"}

	nest := func(depth int) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
		ret := triggerUser(ref)
		for range depth - 1 {
			ret = triggerNot(ret)
		}
		return ret
	}
	repeat := func(count int) []*riskv1.ResponsePolicy_Spec_Trigger_Filter {
		return slices.Repeat([]*riskv1.ResponsePolicy_Spec_Trigger_Filter{triggerUser(ref)}, count)
	}

	for _, tc := range []struct {
		name        string
		filter      *riskv1.ResponsePolicy_Spec_Trigger_Filter
		isDetection bool
		isRisk      bool
	}{
		{name: "unset", isRisk: true},
		{name: "unset type", filter: &riskv1.ResponsePolicy_Spec_Trigger_Filter{}},
		{name: "rule", filter: triggerRule(ref), isDetection: true},
		{name: "rule without a name", filter: triggerRule(&metav1.ObjectReference{})},
		{name: "rule kind", filter: triggerRule(&metav1.ObjectReference{Kind: "User", Name: "a"})},
		{name: "severity", filter: triggerSeverity(riskv1.Severity_LOW), isDetection: true},
		{name: "unset severity", filter: triggerSeverity(riskv1.Severity_SEVERITY_UNSET)},
		{name: "unknown severity", filter: triggerSeverity(100)},
		{name: "user", filter: triggerUser(ref), isDetection: true, isRisk: true},
		{name: "user kind", filter: triggerUser(&metav1.ObjectReference{Kind: "Group", Name: "a"})},
		{name: "user type", filter: triggerUserType(corev1.User_Spec_WORKLOAD), isDetection: true, isRisk: true},
		{name: "unset user type", filter: triggerUserType(corev1.User_Spec_TYPE_UNKNOWN)},
		{name: "group", filter: triggerGroup(ref), isDetection: true, isRisk: true},
		{name: "unset group", filter: triggerGroup(nil)},
		{name: "match", filter: triggerMatch("ctx.user.spec.isDisabled"), isDetection: true, isRisk: true},
		{name: "empty match", filter: triggerMatch("")},
		{name: "blank match", filter: triggerMatch(" \n\t")},
		{name: "long match", filter: triggerMatch(strings.Repeat("a", maxTriggerMatch+1))},
		{
			name: "nested",
			filter: triggerAll(triggerAny(triggerUser(ref), triggerGroup(ref)),
				triggerNot(triggerAny(triggerUserType(corev1.User_Spec_WORKLOAD), triggerMatch("true")))),
			isDetection: true, isRisk: true,
		},
		{
			name:        "nested rule",
			filter:      triggerAll(triggerUser(ref), triggerNot(triggerAny(triggerGroup(ref), triggerRule(ref)))),
			isDetection: true,
		},
		{name: "empty all", filter: triggerAll()},
		{name: "empty any", filter: triggerAny()},
		{name: "unset all", filter: &riskv1.ResponsePolicy_Spec_Trigger_Filter{
			Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_All_{},
		}},
		{name: "unset not", filter: triggerNot(nil)},
		{name: "nested unset", filter: triggerAll(triggerUser(ref), triggerAny(triggerUser(ref), nil))},
		{name: "max depth", filter: nest(MaxFilterDepth), isDetection: true, isRisk: true},
		{name: "too deep", filter: nest(MaxFilterDepth + 1)},
		{name: "max conditions", filter: triggerAny(repeat(MaxFilterNodes - 1)...), isDetection: true, isRisk: true},
		{name: "too many conditions", filter: triggerAny(repeat(MaxFilterNodes)...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := newResponsePolicySpec()
			spec.Trigger.GetRiskLevel().Filter = tc.filter
			err := ValidateResponsePolicySpec(spec)
			assert.Equal(t, tc.isRisk, err == nil, "%+v", err)

			spec.Trigger.Type = &riskv1.ResponsePolicy_Spec_Trigger_Detection_{
				Detection: &riskv1.ResponsePolicy_Spec_Trigger_Detection{Filter: tc.filter},
			}
			err = ValidateResponsePolicySpec(spec)
			assert.Equal(t, tc.isDetection, err == nil, "%+v", err)
		})
	}
}

func TestValidateReviewDetectionRefs(t *testing.T) {
	for _, tc := range []struct {
		ref     *metav1.ObjectReference
		isValid bool
	}{
		{&metav1.ObjectReference{Uid: "a", ResourceVersion: "1"}, true},
		{&metav1.ObjectReference{Uid: "a", ResourceVersion: "1", Name: "x", Kind: "Detection"}, true},
		{&metav1.ObjectReference{Uid: "a"}, false},
		{&metav1.ObjectReference{Name: "a", ResourceVersion: "1"}, false},
		{&metav1.ObjectReference{Uid: "a", ResourceVersion: "1", Kind: "User"}, false},
		{nil, false},
	} {
		assert.Equal(t, tc.isValid, ValidateReviewDetection(&riskv1.ReviewDetectionRequest{
			DetectionRefs: []*metav1.ObjectReference{tc.ref},
			State:         riskv1.Detection_Status_Review_OPEN,
		}) == nil, "%+v", tc.ref)
	}
}

func TestValidateClearRiskOverride(t *testing.T) {
	ref := &metav1.ObjectReference{Kind: "User", Name: "alice"}

	assert.Nil(t, ValidateClearRiskOverride(&riskv1.ClearRiskOverrideRequest{EntityRef: ref, ResourceVersion: "1"}))
	assert.NotNil(t, ValidateClearRiskOverride(&riskv1.ClearRiskOverrideRequest{EntityRef: ref}))
	assert.NotNil(t, ValidateClearRiskOverride(&riskv1.ClearRiskOverrideRequest{ResourceVersion: "1"}))
}
