// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskutils

import (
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
			DetectionRuleRefs: []*metav1.ObjectReference{{Name: "impossible-travel"}},
			MinSeverity:       riskv1.Severity_MEDIUM,
		},
	}
	assert.Nil(t, ValidateResponsePolicySpec(detection))
	detection.Trigger.Type = &riskv1.ResponsePolicy_Spec_Trigger_Detection_{
		Detection: &riskv1.ResponsePolicy_Spec_Trigger_Detection{AllDetectionRules: true},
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
				Detection: &riskv1.ResponsePolicy_Spec_Trigger_Detection{MinSeverity: 100, AllDetectionRules: true},
			}
		}},
		{"detection rule", func(s *riskv1.ResponsePolicy_Spec) {
			s.Trigger.Type = &riskv1.ResponsePolicy_Spec_Trigger_Detection_{
				Detection: &riskv1.ResponsePolicy_Spec_Trigger_Detection{
					DetectionRuleRefs: []*metav1.ObjectReference{{}},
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

	for _, tc := range []struct {
		detection *riskv1.ResponsePolicy_Spec_Trigger_Detection
		isValid   bool
	}{
		{&riskv1.ResponsePolicy_Spec_Trigger_Detection{}, false},
		{&riskv1.ResponsePolicy_Spec_Trigger_Detection{AllDetectionRules: true}, true},
		{&riskv1.ResponsePolicy_Spec_Trigger_Detection{DetectionRuleRefs: refs}, true},
		{&riskv1.ResponsePolicy_Spec_Trigger_Detection{AllDetectionRules: true, DetectionRuleRefs: refs}, false},
	} {
		spec := newResponsePolicySpec()
		spec.Trigger.Type = &riskv1.ResponsePolicy_Spec_Trigger_Detection_{Detection: tc.detection}
		assert.Equal(t, tc.isValid, ValidateResponsePolicySpec(spec) == nil, "%+v", tc.detection)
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
