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

func TestSignalLifetime(t *testing.T) {
	assert.Equal(t, 4*time.Hour, GetSignalLifetime(riskv1.Severity_LOW))
	assert.Equal(t, 24*time.Hour, GetSignalLifetime(riskv1.Severity_MEDIUM))
	assert.Equal(t, 24*time.Hour, GetSignalLifetime(riskv1.Severity_HIGH))
	assert.Equal(t, 72*time.Hour, GetSignalLifetime(riskv1.Severity_CRITICAL))
}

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

func TestValidateResponsePolicySpec(t *testing.T) {
	valid := &riskv1.ResponsePolicy_Spec{
		Mode: riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Trigger: &riskv1.ResponsePolicy_Spec_Trigger{
			Type: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_{
				RiskLevel: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel{
					EntityKind: riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_SESSION,
					MinLevel:   riskv1.Severity_HIGH,
				},
			},
		},
		ExcludedGroups: []string{"break-glass"},
		Actions: []*riskv1.Action_Spec{
			{
				Type: &riskv1.Action_Spec_RestrictAccess_{
					RestrictAccess: &riskv1.Action_Spec_RestrictAccess{
						Duration: &metav1.Duration{Type: &metav1.Duration_Hours{Hours: 2}},
						Services: []string{"db.default"},
					},
				},
			},
			{
				Type: &riskv1.Action_Spec_RevokeSession_{
					RevokeSession: &riskv1.Action_Spec_RevokeSession{},
				},
			},
		},
	}
	assert.Nil(t, ValidateResponsePolicySpec(valid))

	signal := pbutils.Clone(valid).(*riskv1.ResponsePolicy_Spec)
	signal.Trigger.Type = &riskv1.ResponsePolicy_Spec_Trigger_Signal_{
		Signal: &riskv1.ResponsePolicy_Spec_Trigger_Signal{
			Detections:  []string{"impossible-travel"},
			MinSeverity: riskv1.Severity_MEDIUM,
		},
	}
	assert.Nil(t, ValidateResponsePolicySpec(signal))

	for _, tc := range []struct {
		name   string
		update func(*riskv1.ResponsePolicy_Spec)
	}{
		{"nil", nil},
		{"mode", func(s *riskv1.ResponsePolicy_Spec) { s.Mode = riskv1.ResponsePolicy_Spec_MODE_UNSET }},
		{"unknown mode", func(s *riskv1.ResponsePolicy_Spec) { s.Mode = 100 }},
		{"no trigger", func(s *riskv1.ResponsePolicy_Spec) { s.Trigger = nil }},
		{"entity kind", func(s *riskv1.ResponsePolicy_Spec) {
			s.Trigger.GetRiskLevel().EntityKind = riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_ENTITY_KIND_UNSET
		}},
		{"min level", func(s *riskv1.ResponsePolicy_Spec) {
			s.Trigger.GetRiskLevel().MinLevel = riskv1.Severity_SEVERITY_UNSET
		}},
		{"no detections", func(s *riskv1.ResponsePolicy_Spec) {
			s.Trigger.Type = &riskv1.ResponsePolicy_Spec_Trigger_Signal_{
				Signal: &riskv1.ResponsePolicy_Spec_Trigger_Signal{MinSeverity: riskv1.Severity_LOW},
			}
		}},
		{"empty user", func(s *riskv1.ResponsePolicy_Spec) { s.Users = []string{""} }},
		{"no actions", func(s *riskv1.ResponsePolicy_Spec) { s.Actions = nil }},
		{"action target", func(s *riskv1.ResponsePolicy_Spec) { s.Actions[0].User = "alice" }},
		{"action type", func(s *riskv1.ResponsePolicy_Spec) { s.Actions[1].Type = nil }},
		{"long duration", func(s *riskv1.ResponsePolicy_Spec) {
			s.Actions[0].GetRestrictAccess().Duration = &metav1.Duration{Type: &metav1.Duration_Days{Days: 8}}
		}},
		{"max actions per hour", func(s *riskv1.ResponsePolicy_Spec) { s.MaxActionsPerHour = 100000 }},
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

func TestValidateActionSpec(t *testing.T) {
	assert.Nil(t, ValidateActionSpec(&riskv1.Action_Spec{
		User: "alice",
		Type: &riskv1.Action_Spec_RestrictAccess_{RestrictAccess: &riskv1.Action_Spec_RestrictAccess{}},
	}, false))
	assert.Nil(t, ValidateActionSpec(&riskv1.Action_Spec{
		Session: "alice-abc",
		Type:    &riskv1.Action_Spec_RequireReauthentication_{RequireReauthentication: &riskv1.Action_Spec_RequireReauthentication{}},
	}, false))

	assert.NotNil(t, ValidateActionSpec(&riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RestrictAccess_{RestrictAccess: &riskv1.Action_Spec_RestrictAccess{}},
	}, false))
	assert.NotNil(t, ValidateActionSpec(&riskv1.Action_Spec{
		User: "alice",
		Type: &riskv1.Action_Spec_RevokeSession_{RevokeSession: &riskv1.Action_Spec_RevokeSession{}},
	}, false))
	assert.NotNil(t, ValidateActionSpec(&riskv1.Action_Spec{
		User:   "alice",
		Reason: string(make([]byte, MaxReason+1)),
		Type:   &riskv1.Action_Spec_RestrictAccess_{RestrictAccess: &riskv1.Action_Spec_RestrictAccess{}},
	}, false))

	assert.Equal(t, DefaultRestrictDuration, GetRestrictDuration(nil))
	assert.Equal(t, DefaultMaxActionsPerHour, GetMaxActionsPerHour(&riskv1.ResponsePolicy_Spec{}))
}

func TestValidateReason(t *testing.T) {
	assert.Nil(t, ValidateReason("", false))
	assert.NotNil(t, ValidateReason("", true))
	assert.NotNil(t, ValidateReason(" \t\n", true))
	assert.Nil(t, ValidateReason(strings.Repeat("é", MaxReason), true))
	assert.NotNil(t, ValidateReason(strings.Repeat("é", MaxReason+1), false))

	assert.NotNil(t, ValidateSetEntityRisk(&riskv1.SetEntityRiskRequest{
		Level:  riskv1.Severity_HIGH,
		Reason: "  ",
	}))
}

func TestValidateResponsePolicySessionActions(t *testing.T) {
	spec := &riskv1.ResponsePolicy_Spec{
		Mode: riskv1.ResponsePolicy_Spec_AUTOMATIC,
		Trigger: &riskv1.ResponsePolicy_Spec_Trigger{
			Type: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_{
				RiskLevel: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel{
					EntityKind: riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_USER,
					MinLevel:   riskv1.Severity_HIGH,
				},
			},
		},
		Actions: []*riskv1.Action_Spec{
			{
				Type: &riskv1.Action_Spec_RevokeSession_{
					RevokeSession: &riskv1.Action_Spec_RevokeSession{},
				},
			},
		},
	}
	assert.NotNil(t, ValidateResponsePolicySpec(spec))

	spec.Actions = append(spec.Actions, &riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RestrictAccess_{
			RestrictAccess: &riskv1.Action_Spec_RestrictAccess{},
		},
	})
	assert.Nil(t, ValidateResponsePolicySpec(spec))

	spec.Actions = spec.Actions[:1]
	spec.Trigger.GetRiskLevel().EntityKind = riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_SESSION
	assert.Nil(t, ValidateResponsePolicySpec(spec))
}
