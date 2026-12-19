// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"testing"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func policyAll(of ...*riskv1.ResponsePolicy_Spec_Condition) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_All_{
			All: &riskv1.ResponsePolicy_Spec_Condition_All{Of: of},
		},
	}
}

func policyAny(of ...*riskv1.ResponsePolicy_Spec_Condition) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_Any_{
			Any: &riskv1.ResponsePolicy_Spec_Condition_Any{Of: of},
		},
	}
}

func policyNot(c *riskv1.ResponsePolicy_Spec_Condition) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_Not{Not: c},
	}
}

func policyRule(uid string) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_DetectionRuleRef{
			DetectionRuleRef: &metav1.ObjectReference{Uid: uid},
		},
	}
}

func policySeverity(severity riskv1.Severity) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_MinSeverity{MinSeverity: severity},
	}
}

func policyConfidence(confidence uint32) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_MinConfidence{MinConfidence: confidence},
	}
}

func policyUser(uid string) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_UserRef{UserRef: &metav1.ObjectReference{Uid: uid}},
	}
}

func policyUserType(typ corev1.User_Spec_Type) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_UserType{UserType: typ},
	}
}

func policyGroup(name string) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_GroupRef{GroupRef: &metav1.ObjectReference{Name: name}},
	}
}

func policyMatch(exp string) *riskv1.ResponsePolicy_Spec_Condition {
	return &riskv1.ResponsePolicy_Spec_Condition{
		Type: &riskv1.ResponsePolicy_Spec_Condition_Match{Match: exp},
	}
}

func TestEvalCondition(t *testing.T) {
	leaf := func(ret condResult) *riskv1.ResponsePolicy_Spec_Condition {
		return policyRule(map[condResult]string{
			condUnknown: "unknown",
			condFalse:   "false",
			condTrue:    "true",
		}[ret])
	}
	evalFn := func(c *riskv1.ResponsePolicy_Spec_Condition) condResult {
		return map[string]condResult{
			"unknown": condUnknown,
			"false":   condFalse,
			"true":    condTrue,
		}[c.GetDetectionRuleRef().GetUid()]
	}

	for i, itm := range []struct {
		c   *riskv1.ResponsePolicy_Spec_Condition
		ret condResult
	}{
		{c: leaf(condTrue), ret: condTrue},
		{c: policyNot(leaf(condTrue)), ret: condFalse},
		{c: policyNot(leaf(condUnknown)), ret: condUnknown},
		{c: policyAll(leaf(condTrue), leaf(condTrue)), ret: condTrue},
		{c: policyAll(leaf(condTrue), leaf(condUnknown)), ret: condUnknown},
		{c: policyAll(leaf(condUnknown), leaf(condFalse)), ret: condFalse},
		{c: policyAll(), ret: condTrue},
		{c: policyAny(leaf(condFalse), leaf(condUnknown)), ret: condUnknown},
		{c: policyAny(leaf(condUnknown), leaf(condTrue)), ret: condTrue},
		{c: policyAny(), ret: condFalse},
		{c: policyNot(policyAll(leaf(condTrue), leaf(condUnknown))), ret: condUnknown},
		{c: policyNot(policyAny(leaf(condFalse), leaf(condFalse))), ret: condTrue},
	} {
		assert.Equal(t, itm.ret, evalCondition(itm.c, evalFn), "%d", i)
	}
}

func TestMatchCondition(t *testing.T) {
	ts := newTestServer(t)
	now := testBase

	in := &condInput{
		det: &riskv1.Detection{
			Metadata: &metav1.Metadata{Name: "det"},
			Status: &riskv1.Detection_Status{
				DetectionRuleRef: &metav1.ObjectReference{Uid: "uid-rule", Name: "rule"},
				Severity:         riskv1.Severity_HIGH,
				UserRef:          &metav1.ObjectReference{Uid: "uid-alice", Name: "alice"},
				Score:            65,
				Triage: &riskv1.Detection_Status_Triage{
					Status: riskv1.Detection_Status_Triage_INVESTIGATING,
				},
				Responses: []*riskv1.Detection_Status_Response{
					{SkipReason: riskv1.Detection_Status_Response_PROTECTED},
				},
			},
		},
		usr: &corev1.User{
			Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"},
			Spec: &corev1.User_Spec{
				Type:   corev1.User_Spec_HUMAN,
				Groups: []string{"admins"},
			},
			Status: &corev1.User_Status{},
		},
		now: now,
	}

	for i, itm := range []struct {
		c         *riskv1.ResponsePolicy_Spec_Condition
		isMatched bool
		hasErr    bool
	}{
		{c: nil, isMatched: true},
		{c: policyRule("uid-rule"), isMatched: true},
		{c: policyRule("uid-other"), isMatched: false},
		{c: policySeverity(riskv1.Severity_HIGH), isMatched: true},
		{c: policySeverity(riskv1.Severity_CRITICAL), isMatched: false},
		{c: policyConfidence(50), isMatched: false},
		{c: policyNot(policyConfidence(50)), isMatched: false},
		{c: policyAny(policyConfidence(50), policyUser("uid-alice")), isMatched: true},
		{c: policyUser("uid-alice"), isMatched: true},
		{c: policyNot(policyUser("uid-bob")), isMatched: true},
		{c: policyUserType(corev1.User_Spec_HUMAN), isMatched: true},
		{c: policyUserType(corev1.User_Spec_WORKLOAD), isMatched: false},
		{c: policyGroup("admins"), isMatched: true},
		{c: policyGroup("devs"), isMatched: false},
		{c: policyMatch(`ctx.detection.status.score >= 60`), isMatched: true},
		{c: policyMatch(`ctx.user.spec.groups.exists(g, g == "admins")`), isMatched: true},
		{c: policyMatch(`!has(ctx.detection.status.triage)`), isMatched: true},
		{c: policyMatch(`size(ctx.detection.status.responses) == 0`), isMatched: false},
		{c: policyNot(policyMatch(`ctx.session.metadata.name == "x"`)), isMatched: false},
		{c: policyMatch(`ctx.detection.status.score`), isMatched: false, hasErr: true},
		{c: policyMatch(`ctx.detection.status.`), isMatched: false, hasErr: true},
		{c: policyMatch(`ctx.detection.status.severity == "LOW"`), isMatched: false},
		{c: policyAll(policyUser("uid-alice"), policyMatch(`ctx.detection.metadata.name == "det"`)), isMatched: true},
	} {
		isMatched, err := ts.srv.matchCondition(ts.ctx, itm.c, in)
		assert.Equal(t, itm.isMatched, isMatched, "%d", i)
		assert.Equal(t, itm.hasErr, err != nil, "%d: %+v", i, err)
	}

	require.NotNil(t, in.det.Status.Triage)
	require.Len(t, in.det.Status.Responses, 1)

	in.det.Status.Confidence = 70
	isMatched, err := ts.srv.matchCondition(ts.ctx, policyConfidence(50), in)
	require.Nil(t, err)
	assert.True(t, isMatched)

	in = &condInput{det: in.det, now: now}
	for _, c := range []*riskv1.ResponsePolicy_Spec_Condition{
		policyUserType(corev1.User_Spec_HUMAN),
		policyGroup("admins"),
		policyNot(policyGroup("admins")),
	} {
		isMatched, err := ts.srv.matchCondition(ts.ctx, c, in)
		require.Nil(t, err)
		assert.False(t, isMatched)
	}
}
