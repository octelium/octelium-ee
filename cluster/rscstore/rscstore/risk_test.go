// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package rscstore

import (
	"context"
	"sort"
	"testing"
	"time"

	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type tstRisk struct {
	now     time.Time
	alice   *metav1.ObjectReference
	bob     *metav1.ObjectReference
	admin   *metav1.ObjectReference
	sess    *metav1.ObjectReference
	ruleA   *metav1.ObjectReference
	ruleB   *metav1.ObjectReference
	policyA *metav1.ObjectReference
	policyB *metav1.ObjectReference
	detA    *metav1.ObjectReference
	detB    *metav1.ObjectReference
}

func newTstRiskRef(kind, name string) *metav1.ObjectReference {
	apiVersion := uriskv1.APIVersion
	switch kind {
	case ucorev1.KindUser, ucorev1.KindSession:
		apiVersion = ucorev1.APIVersion
	}

	return &metav1.ObjectReference{
		ApiVersion: apiVersion,
		Kind:       kind,
		Name:       name,
		Uid:        vutils.UUIDv4(),
	}
}

func insertTstDetectionRules(t *testing.T, env *rscStoreTestEnv, now time.Time) {
	for _, itm := range []struct {
		name      string
		createdAt time.Time
		spec      *riskv1.DetectionRule_Spec
	}{
		{
			name:      "brute-force",
			createdAt: now.Add(-time.Hour),
			spec: &riskv1.DetectionRule_Spec{
				Severity:          riskv1.Severity_HIGH,
				MitreTechniqueIDs: []string{"T1110.001", "T1078"},
				Risk:              &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER},
				Type:              &riskv1.DetectionRule_Spec_Threshold_{Threshold: &riskv1.DetectionRule_Spec_Threshold{}},
			},
		},
		{
			name:      "new-country",
			createdAt: now.Add(-time.Hour),
			spec: &riskv1.DetectionRule_Spec{
				Severity:          riskv1.Severity_LOW,
				MitreTechniqueIDs: []string{"T1078"},
				Risk:              &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_SESSION},
				Type:              &riskv1.DetectionRule_Spec_NewValue_{NewValue: &riskv1.DetectionRule_Spec_NewValue{}},
			},
		},
		{
			name:      "disabled-sequence",
			createdAt: now.Add(-time.Hour),
			spec: &riskv1.DetectionRule_Spec{
				IsDisabled:        true,
				Severity:          riskv1.Severity_CRITICAL,
				MitreTechniqueIDs: []string{"T1021"},
				Type:              &riskv1.DetectionRule_Spec_Sequence_{Sequence: &riskv1.DetectionRule_Spec_Sequence{}},
			},
		},
		{
			name:      "travel",
			createdAt: now.Add(-48 * time.Hour),
			spec: &riskv1.DetectionRule_Spec{
				Severity: riskv1.Severity_MEDIUM,
				Risk:     &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER},
				Type: &riskv1.DetectionRule_Spec_ImpossibleTravel_{
					ImpossibleTravel: &riskv1.DetectionRule_Spec_ImpossibleTravel{},
				},
			},
		},
	} {
		insertRscStoreObject(t, env, &riskv1.DetectionRule{
			ApiVersion: uriskv1.APIVersion,
			Kind:       uriskv1.KindDetectionRule,
			Metadata:   newRscStoreMetadata(itm.name, itm.createdAt),
			Spec:       itm.spec,
			Status:     &riskv1.DetectionRule_Status{},
		})
	}
}

func newTstResponseEffect(typ vriskv1.EffectType) *riskv1.ResponseAction_Spec_Effect {
	switch typ {
	case vriskv1.EffectType_REVOKE_SESSIONS:
		return &riskv1.ResponseAction_Spec_Effect{
			Type: &riskv1.ResponseAction_Spec_Effect_RevokeSessions_{
				RevokeSessions: &riskv1.ResponseAction_Spec_Effect_RevokeSessions{},
			},
		}
	case vriskv1.EffectType_REQUIRE_REAUTHENTICATION:
		return &riskv1.ResponseAction_Spec_Effect{
			Type: &riskv1.ResponseAction_Spec_Effect_RequireReauthentication_{
				RequireReauthentication: &riskv1.ResponseAction_Spec_Effect_RequireReauthentication{},
			},
		}
	default:
		return &riskv1.ResponseAction_Spec_Effect{
			Type: &riskv1.ResponseAction_Spec_Effect_RestrictAccess_{
				RestrictAccess: &riskv1.ResponseAction_Spec_Effect_RestrictAccess{AllServices: true},
			},
		}
	}
}

func insertTstResponseActions(t *testing.T, env *rscStoreTestEnv) *tstRisk {
	ret := &tstRisk{
		now:     time.Now().UTC().Truncate(time.Second),
		alice:   newTstRiskRef(ucorev1.KindUser, "alice"),
		bob:     newTstRiskRef(ucorev1.KindUser, "bob"),
		admin:   newTstRiskRef(ucorev1.KindUser, "admin"),
		sess:    newTstRiskRef(ucorev1.KindSession, "alice-abcdef"),
		ruleA:   newTstRiskRef(uriskv1.KindDetectionRule, "rule-a"),
		ruleB:   newTstRiskRef(uriskv1.KindDetectionRule, "rule-b"),
		policyA: newTstRiskRef(uriskv1.KindResponsePolicy, "policy-a"),
		policyB: newTstRiskRef(uriskv1.KindResponsePolicy, "policy-b"),
		detA:    newTstRiskRef(uriskv1.KindDetection, "det-a"),
		detB:    newTstRiskRef(uriskv1.KindDetection, "det-b"),
	}

	insertRscStoreObject(t, env, &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata: &metav1.Metadata{
			Name:            ret.alice.Name,
			Uid:             ret.alice.Uid,
			ResourceVersion: vutils.UUIDv7(),
			CreatedAt:       pbutils.Timestamp(ret.now),
			DisplayName:     "Alice Smith",
			PicURL:          "https://example.com/alice.png",
		},
		Spec:   &corev1.User_Spec{},
		Status: &corev1.User_Status{},
	})

	for _, itm := range []struct {
		name      string
		createdAt time.Time
		spec      *riskv1.ResponseAction_Spec
		status    *riskv1.ResponseAction_Status
	}{
		{
			name:      "pending-soon",
			createdAt: ret.now.Add(-30 * time.Minute),
			spec: &riskv1.ResponseAction_Spec{
				EntityRef: ret.alice, Effect: newTstResponseEffect(vriskv1.EffectType_RESTRICT_ACCESS), DetectionRef: ret.detA,
			},
			status: &riskv1.ResponseAction_Status{
				State: riskv1.ResponseAction_Status_PENDING_APPROVAL, UserRef: ret.alice,
				ResponsePolicyRef: ret.policyA, DetectionRuleRef: ret.ruleA, Severity: riskv1.Severity_HIGH,
				ApprovalExpiresAt: pbutils.Timestamp(ret.now.Add(20 * time.Minute)),
			},
		},
		{
			name:      "pending-later",
			createdAt: ret.now.Add(-20 * time.Minute),
			spec: &riskv1.ResponseAction_Spec{
				EntityRef: ret.bob, Effect: newTstResponseEffect(vriskv1.EffectType_REVOKE_SESSIONS), DetectionRef: ret.detB,
			},
			status: &riskv1.ResponseAction_Status{
				State: riskv1.ResponseAction_Status_PENDING_APPROVAL, UserRef: ret.bob,
				ResponsePolicyRef: ret.policyA, DetectionRuleRef: ret.ruleB, Severity: riskv1.Severity_CRITICAL,
				ApprovalExpiresAt: pbutils.Timestamp(ret.now.Add(20 * time.Hour)),
			},
		},
		{
			name:      "applied",
			createdAt: ret.now.Add(-50 * time.Minute),
			spec: &riskv1.ResponseAction_Spec{
				EntityRef: ret.sess, Effect: newTstResponseEffect(vriskv1.EffectType_RESTRICT_ACCESS), DetectionRef: ret.detA,
			},
			status: &riskv1.ResponseAction_Status{
				State: riskv1.ResponseAction_Status_APPLIED, UserRef: ret.alice,
				ResponsePolicyRef: ret.policyB, DetectionRuleRef: ret.ruleA, Severity: riskv1.Severity_HIGH,
				Approval: &riskv1.ResponseAction_Status_Decision{
					UserRef: ret.admin, CreatedAt: pbutils.Timestamp(ret.now.Add(-40 * time.Minute)),
				},
				AppliedAt: pbutils.Timestamp(ret.now.Add(-35 * time.Minute)),
				ExpiresAt: pbutils.Timestamp(ret.now.Add(time.Hour)),
			},
		},
		{
			name:      "rejected",
			createdAt: ret.now.Add(-40 * time.Minute),
			spec: &riskv1.ResponseAction_Spec{
				EntityRef: ret.alice, Effect: newTstResponseEffect(vriskv1.EffectType_REVOKE_SESSIONS), DetectionRef: ret.detA,
			},
			status: &riskv1.ResponseAction_Status{
				State: riskv1.ResponseAction_Status_REJECTED, UserRef: ret.alice,
				ResponsePolicyRef: ret.policyA, DetectionRuleRef: ret.ruleA, Severity: riskv1.Severity_HIGH,
				Approval: &riskv1.ResponseAction_Status_Decision{
					UserRef: ret.admin, CreatedAt: pbutils.Timestamp(ret.now.Add(-20 * time.Minute)),
				},
			},
		},
		{
			name:      "manual-completed",
			createdAt: ret.now.Add(-26 * time.Hour),
			spec: &riskv1.ResponseAction_Spec{
				EntityRef: ret.bob, Effect: newTstResponseEffect(vriskv1.EffectType_REQUIRE_REAUTHENTICATION),
			},
			status: &riskv1.ResponseAction_Status{
				State: riskv1.ResponseAction_Status_COMPLETED, UserRef: ret.bob, CreatorRef: ret.admin,
				AppliedAt: pbutils.Timestamp(ret.now.Add(-26 * time.Hour).Add(5 * time.Second)),
			},
		},
	} {
		insertRscStoreObject(t, env, &riskv1.ResponseAction{
			ApiVersion: uriskv1.APIVersion,
			Kind:       uriskv1.KindResponseAction,
			Metadata:   newRscStoreMetadata(itm.name, itm.createdAt),
			Spec:       itm.spec,
			Status:     itm.status,
		})
	}

	return ret
}

func insertTstResponsePolicies(t *testing.T, env *rscStoreTestEnv, ruleA, ruleB *metav1.ObjectReference) {
	ruleCondition := func(ref *metav1.ObjectReference) *riskv1.ResponsePolicy_Spec_Condition {
		return &riskv1.ResponsePolicy_Spec_Condition{
			Type: &riskv1.ResponsePolicy_Spec_Condition_DetectionRuleRef{DetectionRuleRef: ref},
		}
	}

	for name, spec := range map[string]*riskv1.ResponsePolicy_Spec{
		"report": {
			Mode:   riskv1.ResponsePolicy_Spec_REPORT_ONLY,
			Target: riskv1.EntityRisk_USER,
			Effects: []*riskv1.ResponseAction_Spec_Effect{
				newTstResponseEffect(vriskv1.EffectType_RESTRICT_ACCESS),
				newTstResponseEffect(vriskv1.EffectType_REVOKE_SESSIONS),
			},
		},
		"approval": {
			Mode:      riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
			Target:    riskv1.EntityRisk_SESSION,
			Condition: ruleCondition(ruleA),
			Effects:   []*riskv1.ResponseAction_Spec_Effect{newTstResponseEffect(vriskv1.EffectType_REVOKE_SESSIONS)},
		},
		"automatic-disabled": {
			IsDisabled: true,
			Mode:       riskv1.ResponsePolicy_Spec_AUTOMATIC,
			Target:     riskv1.EntityRisk_USER,
			Condition: &riskv1.ResponsePolicy_Spec_Condition{
				Type: &riskv1.ResponsePolicy_Spec_Condition_All_{
					All: &riskv1.ResponsePolicy_Spec_Condition_All{
						Of: []*riskv1.ResponsePolicy_Spec_Condition{
							{
								Type: &riskv1.ResponsePolicy_Spec_Condition_MinSeverity{MinSeverity: riskv1.Severity_HIGH},
							},
							{
								Type: &riskv1.ResponsePolicy_Spec_Condition_Any_{
									Any: &riskv1.ResponsePolicy_Spec_Condition_Any{
										Of: []*riskv1.ResponsePolicy_Spec_Condition{ruleCondition(ruleA), ruleCondition(ruleB)},
									},
								},
							},
						},
					},
				},
			},
			Effects: []*riskv1.ResponseAction_Spec_Effect{newTstResponseEffect(vriskv1.EffectType_REQUIRE_REAUTHENTICATION)},
		},
	} {
		insertRscStoreObject(t, env, &riskv1.ResponsePolicy{
			ApiVersion: uriskv1.APIVersion,
			Kind:       uriskv1.KindResponsePolicy,
			Metadata:   newRscStoreMetadata(name, time.Time{}),
			Spec:       spec,
			Status:     &riskv1.ResponsePolicy_Status{},
		})
	}
}

func getTstNames[T interface{ GetMetadata() *metav1.Metadata }](items []T) []string {
	ret := []string{}
	for _, itm := range items {
		ret = append(ret, itm.GetMetadata().Name)
	}

	return ret
}

func getTstSortedNames[T interface{ GetMetadata() *metav1.Metadata }](items []T) []string {
	ret := getTstNames(items)
	sort.Strings(ret)

	return ret
}

func TestRiskDetectionRuleSummaryAndList(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	now := time.Now().UTC()
	insertTstDetectionRules(t, env, now)

	srv := &srvRisk{s: env.srv}

	{
		resp, err := srv.GetDetectionRuleSummary(env.ctx, &vriskv1.GetDetectionRuleSummaryRequest{})
		require.Nil(t, err, "%+v", err)
		assert.True(t, pbutils.IsEqual(&vriskv1.GetDetectionRuleSummaryResponse{
			TotalNumber:           4,
			TotalDisabled:         1,
			TotalAlert:            4,
			TotalThreshold:        1,
			TotalNewValue:         1,
			TotalSequence:         1,
			TotalImpossibleTravel: 1,
			TotalSeverityLow:      1,
			TotalSeverityMedium:   1,
			TotalSeverityHigh:     1,
			TotalSeverityCritical: 1,
			TotalTargetUser:       2,
			TotalTargetSession:    1,
			TotalNoTarget:         1,
			TotalMitreTechnique:   2,
			TotalNoMitreTechnique: 1,
		}, resp), "%+v", resp)
	}

	{
		resp, err := srv.GetDetectionRuleSummary(env.ctx, &vriskv1.GetDetectionRuleSummaryRequest{
			Common: &vmetav1.CommonSummaryOptions{
				From:        pbutils.Timestamp(now.Add(-24 * time.Hour)),
				CompareFrom: pbutils.Timestamp(now.Add(-72 * time.Hour)),
				CompareTo:   pbutils.Timestamp(now.Add(-24 * time.Hour)),
			},
		})
		require.Nil(t, err, "%+v", err)
		assert.EqualValues(t, 3, resp.TotalNumber)
		require.NotNil(t, resp.Previous)
		assert.EqualValues(t, 1, resp.Previous.TotalNumber)
		assert.EqualValues(t, 1, resp.Previous.TotalImpossibleTravel)
	}

	for _, tt := range []struct {
		name string
		req  *vriskv1.ListDetectionRuleOptions
		want []string
	}{
		{name: "all", req: &vriskv1.ListDetectionRuleOptions{},
			want: []string{"brute-force", "disabled-sequence", "new-country", "travel"}},
		{name: "disabled", req: &vriskv1.ListDetectionRuleOptions{IsDisabled: true}, want: []string{"disabled-sequence"}},
		{name: "enabled", req: &vriskv1.ListDetectionRuleOptions{IsEnabled: true},
			want: []string{"brute-force", "new-country", "travel"}},
		{name: "type", req: &vriskv1.ListDetectionRuleOptions{Type: vriskv1.ListDetectionRuleOptions_NEW_VALUE},
			want: []string{"new-country"}},
		{name: "severity", req: &vriskv1.ListDetectionRuleOptions{Severity: riskv1.Severity_HIGH}, want: []string{"brute-force"}},
		{name: "target", req: &vriskv1.ListDetectionRuleOptions{Target: riskv1.EntityRisk_USER},
			want: []string{"brute-force", "travel"}},
		{name: "no target", req: &vriskv1.ListDetectionRuleOptions{HasNoTarget: true}, want: []string{"disabled-sequence"}},
		{name: "technique", req: &vriskv1.ListDetectionRuleOptions{MitreTechniqueID: "T1078"},
			want: []string{"brute-force", "new-country"}},
		{name: "sub-technique of a technique", req: &vriskv1.ListDetectionRuleOptions{MitreTechniqueID: "T1110"},
			want: []string{"brute-force"}},
		{name: "another sub-technique", req: &vriskv1.ListDetectionRuleOptions{MitreTechniqueID: "T1110.002"}, want: []string{}},
		{name: "no technique", req: &vriskv1.ListDetectionRuleOptions{HasNoMitreTechnique: true}, want: []string{"travel"}},
		{name: "query", req: &vriskv1.ListDetectionRuleOptions{Common: &vmetav1.CommonListOptions{Query: "country"}},
			want: []string{"new-country"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			itemList, err := srv.ListDetectionRule(env.ctx, tt.req)
			require.Nil(t, err, "%+v", err)
			assert.Equal(t, tt.want, getTstSortedNames(itemList.Items))
		})
	}

	for _, req := range []*vriskv1.ListDetectionRuleOptions{
		{MitreTechniqueID: "invalid"},
		{Type: 100},
	} {
		_, err := srv.ListDetectionRule(env.ctx, req)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}
}

func TestRiskDetectionRuleMode(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	now := time.Now().UTC()
	for name, mode := range map[string]riskv1.DetectionRule_Spec_Mode{
		"unset":  riskv1.DetectionRule_Spec_MODE_UNSET,
		"alert":  riskv1.DetectionRule_Spec_ALERT,
		"signal": riskv1.DetectionRule_Spec_SIGNAL,
		"test":   riskv1.DetectionRule_Spec_TEST,
	} {
		insertRscStoreObject(t, env, &riskv1.DetectionRule{
			ApiVersion: uriskv1.APIVersion,
			Kind:       uriskv1.KindDetectionRule,
			Metadata:   newRscStoreMetadata(name, now),
			Spec: &riskv1.DetectionRule_Spec{
				Mode:     mode,
				Severity: riskv1.Severity_LOW,
				Type:     &riskv1.DetectionRule_Spec_Threshold_{Threshold: &riskv1.DetectionRule_Spec_Threshold{}},
			},
			Status: &riskv1.DetectionRule_Status{},
		})
	}

	srv := &srvRisk{s: env.srv}

	resp, err := srv.GetDetectionRuleSummary(env.ctx, &vriskv1.GetDetectionRuleSummaryRequest{})
	require.Nil(t, err, "%+v", err)
	assert.EqualValues(t, 4, resp.TotalNumber)
	assert.EqualValues(t, 2, resp.TotalAlert)
	assert.EqualValues(t, 1, resp.TotalSignal)
	assert.EqualValues(t, 1, resp.TotalTest)
	assert.EqualValues(t, 4, resp.TotalThreshold)

	for mode, want := range map[riskv1.DetectionRule_Spec_Mode][]string{
		riskv1.DetectionRule_Spec_MODE_UNSET: {"alert", "signal", "test", "unset"},
		riskv1.DetectionRule_Spec_ALERT:      {"alert", "unset"},
		riskv1.DetectionRule_Spec_SIGNAL:     {"signal"},
		riskv1.DetectionRule_Spec_TEST:       {"test"},
	} {
		itemList, err := srv.ListDetectionRule(env.ctx, &vriskv1.ListDetectionRuleOptions{Mode: mode})
		require.Nil(t, err, "%+v", err)
		assert.Equal(t, want, getTstSortedNames(itemList.Items), "%s", mode)
	}
}

func TestRiskResponsePolicySummaryAndList(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	ruleA := newTstRiskRef(uriskv1.KindDetectionRule, "rule-a")
	ruleB := newTstRiskRef(uriskv1.KindDetectionRule, "rule-b")
	insertTstResponsePolicies(t, env, ruleA, ruleB)

	srv := &srvRisk{s: env.srv}

	resp, err := srv.GetResponsePolicySummary(env.ctx, &vriskv1.GetResponsePolicySummaryRequest{})
	require.Nil(t, err, "%+v", err)
	assert.True(t, pbutils.IsEqual(&vriskv1.GetResponsePolicySummaryResponse{
		TotalNumber:                  3,
		TotalDisabled:                1,
		TotalReportOnly:              1,
		TotalRequireApproval:         1,
		TotalAutomatic:               1,
		TotalEnforced:                1,
		TotalTargetUser:              2,
		TotalTargetSession:           1,
		TotalRestrictAccess:          1,
		TotalRevokeSessions:          2,
		TotalRequireReauthentication: 1,
	}, resp), "%+v", resp)

	for _, tt := range []struct {
		name string
		req  *vriskv1.ListResponsePolicyOptions
		want []string
	}{
		{name: "all", req: &vriskv1.ListResponsePolicyOptions{}, want: []string{"approval", "automatic-disabled", "report"}},
		{name: "disabled", req: &vriskv1.ListResponsePolicyOptions{IsDisabled: true}, want: []string{"automatic-disabled"}},
		{name: "enabled", req: &vriskv1.ListResponsePolicyOptions{IsEnabled: true}, want: []string{"approval", "report"}},
		{name: "mode", req: &vriskv1.ListResponsePolicyOptions{Mode: riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL},
			want: []string{"approval"}},
		{name: "target", req: &vriskv1.ListResponsePolicyOptions{Target: riskv1.EntityRisk_USER},
			want: []string{"automatic-disabled", "report"}},
		{name: "effect", req: &vriskv1.ListResponsePolicyOptions{EffectType: vriskv1.EffectType_REVOKE_SESSIONS},
			want: []string{"approval", "report"}},
		{name: "rule", req: &vriskv1.ListResponsePolicyOptions{DetectionRuleRef: ruleA},
			want: []string{"approval", "automatic-disabled"}},
		{name: "nested rule", req: &vriskv1.ListResponsePolicyOptions{
			DetectionRuleRef: &metav1.ObjectReference{Name: ruleB.Name},
		}, want: []string{"automatic-disabled"}},
		{name: "unknown rule", req: &vriskv1.ListResponsePolicyOptions{
			DetectionRuleRef: &metav1.ObjectReference{Uid: vutils.UUIDv4()},
		}, want: []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			itemList, err := srv.ListResponsePolicy(env.ctx, tt.req)
			require.Nil(t, err, "%+v", err)
			assert.Equal(t, tt.want, getTstSortedNames(itemList.Items))
		})
	}

	for _, req := range []*vriskv1.ListResponsePolicyOptions{
		{EffectType: 100},
		{DetectionRuleRef: &metav1.ObjectReference{}},
	} {
		_, err := srv.ListResponsePolicy(env.ctx, req)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}
}

func TestRiskResponseActionSummary(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	r := insertTstResponseActions(t, env)
	srv := &srvRisk{s: env.srv}

	{
		resp, err := srv.GetResponseActionSummary(env.ctx, &vriskv1.GetResponseActionSummaryRequest{})
		require.Nil(t, err, "%+v", err)
		assert.True(t, pbutils.IsEqual(&vriskv1.GetResponseActionSummaryResponse{
			TotalNumber:                  5,
			TotalPendingApproval:         2,
			TotalApplied:                 1,
			TotalCompleted:               1,
			TotalRejected:                1,
			TotalRestrictAccess:          2,
			TotalRevokeSessions:          2,
			TotalRequireReauthentication: 1,
			TotalTargetUser:              4,
			TotalTargetSession:           1,
			TotalFromPolicy:              4,
			TotalFromUser:                1,
			TotalUser:                    2,
			TotalResponsePolicy:          2,
			TotalDetectionRule:           2,
			TotalDetection:               2,
			TotalWasApplied:              2,
			TotalApprovalExpiringSoon:    1,
			OldestPendingApprovalAt:      pbutils.Timestamp(r.now.Add(-30 * time.Minute)),
			ApprovalTime: &vriskv1.TimeDistribution{
				Count:          2,
				AverageSeconds: 900,
				P50Seconds:     900,
				P90Seconds:     1140,
				MaxSeconds:     1200,
			},
			ApplyTime: &vriskv1.TimeDistribution{
				Count:          2,
				AverageSeconds: 452.5,
				P50Seconds:     452.5,
				P90Seconds:     810.5,
				MaxSeconds:     900,
			},
		}, resp), "%+v", resp)
	}

	{
		resp, err := srv.GetResponseActionSummary(env.ctx, &vriskv1.GetResponseActionSummaryRequest{
			ExpiringWithin: &metav1.Duration{Type: &metav1.Duration_Days{Days: 1}},
			Common: &vmetav1.CommonSummaryOptions{
				From:        pbutils.Timestamp(r.now.Add(-24 * time.Hour)),
				CompareFrom: pbutils.Timestamp(r.now.Add(-48 * time.Hour)),
				CompareTo:   pbutils.Timestamp(r.now.Add(-24 * time.Hour)),
			},
		})
		require.Nil(t, err, "%+v", err)
		assert.EqualValues(t, 4, resp.TotalNumber)
		assert.EqualValues(t, 2, resp.TotalApprovalExpiringSoon)
		require.NotNil(t, resp.Previous)
		assert.EqualValues(t, 1, resp.Previous.TotalNumber)
		assert.EqualValues(t, 1, resp.Previous.TotalFromUser)
		assert.Nil(t, resp.Previous.ApprovalTime)
		assert.Nil(t, resp.Previous.OldestPendingApprovalAt)
	}

	for _, tt := range []struct {
		name string
		req  *vriskv1.GetResponseActionSummaryRequest
		want uint64
	}{
		{name: "policy", req: &vriskv1.GetResponseActionSummaryRequest{ResponsePolicyRef: r.policyA}, want: 3},
		{name: "rule", req: &vriskv1.GetResponseActionSummaryRequest{DetectionRuleRef: r.ruleB}, want: 1},
		{name: "user", req: &vriskv1.GetResponseActionSummaryRequest{UserRef: r.alice}, want: 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := srv.GetResponseActionSummary(env.ctx, tt.req)
			require.Nil(t, err, "%+v", err)
			assert.Equal(t, tt.want, resp.TotalNumber)
		})
	}

	_, err := srv.GetResponseActionSummary(env.ctx, &vriskv1.GetResponseActionSummaryRequest{
		UserRef: &metav1.ObjectReference{},
	})
	assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
}

func TestRiskResponseActionList(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	r := insertTstResponseActions(t, env)
	srv := &srvRisk{s: env.srv}

	for _, tt := range []struct {
		name string
		req  *vriskv1.ListResponseActionOptions
		want []string
	}{
		{name: "state", req: &vriskv1.ListResponseActionOptions{State: riskv1.ResponseAction_Status_PENDING_APPROVAL},
			want: []string{"pending-later", "pending-soon"}},
		{name: "user", req: &vriskv1.ListResponseActionOptions{UserRef: r.alice},
			want: []string{"applied", "pending-soon", "rejected"}},
		{name: "session", req: &vriskv1.ListResponseActionOptions{SessionRef: r.sess}, want: []string{"applied"}},
		{name: "session by a user name", req: &vriskv1.ListResponseActionOptions{
			SessionRef: &metav1.ObjectReference{Name: r.alice.Name},
		}, want: []string{}},
		{name: "policy", req: &vriskv1.ListResponseActionOptions{ResponsePolicyRef: r.policyB}, want: []string{"applied"}},
		{name: "detection", req: &vriskv1.ListResponseActionOptions{DetectionRef: r.detB}, want: []string{"pending-later"}},
		{name: "rule", req: &vriskv1.ListResponseActionOptions{DetectionRuleRef: r.ruleA},
			want: []string{"applied", "pending-soon", "rejected"}},
		{name: "creator", req: &vriskv1.ListResponseActionOptions{CreatorRef: r.admin}, want: []string{"manual-completed"}},
		{name: "approver", req: &vriskv1.ListResponseActionOptions{ApproverRef: r.admin}, want: []string{"applied", "rejected"}},
		{name: "effect", req: &vriskv1.ListResponseActionOptions{EffectType: vriskv1.EffectType_REVOKE_SESSIONS},
			want: []string{"pending-later", "rejected"}},
		{name: "target", req: &vriskv1.ListResponseActionOptions{Target: riskv1.EntityRisk_SESSION}, want: []string{"applied"}},
		{name: "from policy", req: &vriskv1.ListResponseActionOptions{Origin: vriskv1.ListResponseActionOptions_RESPONSE_POLICY},
			want: []string{"applied", "pending-later", "pending-soon", "rejected"}},
		{name: "from user", req: &vriskv1.ListResponseActionOptions{Origin: vriskv1.ListResponseActionOptions_USER},
			want: []string{"manual-completed"}},
		{name: "severity", req: &vriskv1.ListResponseActionOptions{Severity: riskv1.Severity_CRITICAL},
			want: []string{"pending-later"}},
		{name: "was applied", req: &vriskv1.ListResponseActionOptions{WasApplied: true},
			want: []string{"applied", "manual-completed"}},
		{name: "expiring soon", req: &vriskv1.ListResponseActionOptions{IsApprovalExpiringSoon: true},
			want: []string{"pending-soon"}},
		{name: "expiring within", req: &vriskv1.ListResponseActionOptions{
			IsApprovalExpiringSoon: true,
			ExpiringWithin:         &metav1.Duration{Type: &metav1.Duration_Days{Days: 1}},
		}, want: []string{"pending-later", "pending-soon"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			itemList, err := srv.ListResponseAction(env.ctx, tt.req)
			require.Nil(t, err, "%+v", err)
			assert.Equal(t, tt.want, getTstSortedNames(itemList.Items))
		})
	}

	for _, tt := range []struct {
		name string
		typ  vriskv1.ListResponseActionOptions_OrderBy_Type
		mode vmetav1.CommonListOptions_OrderBy_Mode
		want string
	}{
		{name: "approval", typ: vriskv1.ListResponseActionOptions_OrderBy_APPROVAL_EXPIRES_AT, want: "pending-soon"},
		{name: "severity", typ: vriskv1.ListResponseActionOptions_OrderBy_SEVERITY,
			mode: vmetav1.CommonListOptions_OrderBy_DESC, want: "pending-later"},
		{name: "applied", typ: vriskv1.ListResponseActionOptions_OrderBy_APPLIED_AT, want: "manual-completed"},
		{name: "expires", typ: vriskv1.ListResponseActionOptions_OrderBy_EXPIRES_AT,
			mode: vmetav1.CommonListOptions_OrderBy_DESC, want: "applied"},
	} {
		t.Run("order by "+tt.name, func(t *testing.T) {
			itemList, err := srv.ListResponseAction(env.ctx, &vriskv1.ListResponseActionOptions{
				OrderBy: &vriskv1.ListResponseActionOptions_OrderBy{Type: tt.typ, Mode: tt.mode},
			})
			require.Nil(t, err, "%+v", err)
			require.Equal(t, 5, len(itemList.Items))
			assert.Equal(t, tt.want, itemList.Items[0].Metadata.Name)
		})
	}

	for _, req := range []*vriskv1.ListResponseActionOptions{
		{Origin: 100},
		{Target: 100},
		{EffectType: 100},
		{UserRef: &metav1.ObjectReference{}},
	} {
		_, err := srv.ListResponseAction(env.ctx, req)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}
}

func TestRiskResponseActionDataPoint(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	r := insertTstResponseActions(t, env)
	srv := &srvRisk{s: env.srv}

	from := pbutils.Timestamp(r.now.Add(-48 * time.Hour))
	to := pbutils.Timestamp(r.now)

	sum := func(dps []*vriskv1.GetDataPointResponse_DataPoint) int64 {
		var ret int64
		for _, dp := range dps {
			ret += dp.Count
		}
		return ret
	}

	{
		resp, err := srv.GetResponseActionDataPoint(env.ctx, &vriskv1.GetResponseActionDataPointRequest{From: from, To: to})
		require.Nil(t, err, "%+v", err)
		assert.EqualValues(t, 5, sum(resp.Datapoints))
		assert.Equal(t, 0, len(resp.Series))
	}

	for _, tt := range []struct {
		name    string
		groupBy vriskv1.GetResponseActionDataPointRequest_GroupBy
		basis   vriskv1.GetResponseActionDataPointRequest_TimeBasis
		total   int64
		want    map[string]int64
	}{
		{name: "state", groupBy: vriskv1.GetResponseActionDataPointRequest_STATE, total: 5,
			want: map[string]int64{"PENDING_APPROVAL": 2, "APPLIED": 1, "REJECTED": 1, "COMPLETED": 1}},
		{name: "effect", groupBy: vriskv1.GetResponseActionDataPointRequest_EFFECT_TYPE, total: 5,
			want: map[string]int64{"RESTRICT_ACCESS": 2, "REVOKE_SESSIONS": 2, "REQUIRE_REAUTHENTICATION": 1}},
		{name: "policy", groupBy: vriskv1.GetResponseActionDataPointRequest_RESPONSE_POLICY, total: 5,
			want: map[string]int64{r.policyA.Uid: 3, r.policyB.Uid: 1}},
		{name: "rule", groupBy: vriskv1.GetResponseActionDataPointRequest_DETECTION_RULE, total: 5,
			want: map[string]int64{r.ruleA.Uid: 3, r.ruleB.Uid: 1}},
		{name: "decided", groupBy: vriskv1.GetResponseActionDataPointRequest_STATE,
			basis: vriskv1.GetResponseActionDataPointRequest_DECIDED_AT, total: 2,
			want: map[string]int64{"APPLIED": 1, "REJECTED": 1}},
		{name: "applied", groupBy: vriskv1.GetResponseActionDataPointRequest_STATE,
			basis: vriskv1.GetResponseActionDataPointRequest_APPLIED_AT, total: 2,
			want: map[string]int64{"APPLIED": 1, "COMPLETED": 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := srv.GetResponseActionDataPoint(env.ctx, &vriskv1.GetResponseActionDataPointRequest{
				From: from, To: to, GroupBy: tt.groupBy, Basis: tt.basis,
			})
			require.Nil(t, err, "%+v", err)
			assert.Equal(t, tt.total, sum(resp.Datapoints))

			totals := make(map[string]int64)
			for _, series := range resp.Series {
				totals[series.Key] = series.Total
				assert.Equal(t, series.Total, sum(series.Datapoints))
				assert.Equal(t, len(resp.Datapoints), len(series.Datapoints))
			}
			assert.Equal(t, tt.want, totals)
		})
	}

	{
		resp, err := srv.GetResponseActionDataPoint(env.ctx, &vriskv1.GetResponseActionDataPointRequest{
			From: from, To: to, LimitSeries: 1, UserRef: r.alice,
			GroupBy: vriskv1.GetResponseActionDataPointRequest_RESPONSE_POLICY,
		})
		require.Nil(t, err, "%+v", err)
		require.Equal(t, 1, len(resp.Series))
		assert.Equal(t, r.policyA.Uid, resp.Series[0].Key)
		assert.Equal(t, r.policyA.Name, resp.Series[0].DisplayName)
		assert.EqualValues(t, 2, resp.Series[0].Total)
	}

	for _, req := range []*vriskv1.GetResponseActionDataPointRequest{
		{GroupBy: 100},
		{Basis: 100},
		{From: to, To: from},
		{UserRef: &metav1.ObjectReference{}},
	} {
		_, err := srv.GetResponseActionDataPoint(env.ctx, req)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}
}

func TestRiskResponseActionTop(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	r := insertTstResponseActions(t, env)
	srv := &srvRisk{s: env.srv}

	{
		resp, err := srv.ListResponseActionTop(env.ctx, &vriskv1.ListResponseActionTopRequest{
			Dimension: vriskv1.ListResponseActionTopRequest_USER,
		})
		require.Nil(t, err, "%+v", err)
		require.Equal(t, 2, len(resp.Items))
		assert.True(t, pbutils.IsEqual(&vriskv1.ListResponseActionTopResponse_Item{
			Ref:         r.alice,
			DisplayName: "Alice Smith",
			PicURL:      "https://example.com/alice.png",
			Count:       3,
		}, resp.Items[0]), "%+v", resp.Items[0])
		assert.EqualValues(t, 2, resp.TotalCount)
		assert.EqualValues(t, 0, resp.TotalOther)
	}

	{
		resp, err := srv.ListResponseActionTop(env.ctx, &vriskv1.ListResponseActionTopRequest{
			Dimension: vriskv1.ListResponseActionTopRequest_DETECTION_RULE,
			Limit:     1,
		})
		require.Nil(t, err, "%+v", err)
		require.Equal(t, 1, len(resp.Items))
		assert.True(t, pbutils.IsEqual(r.ruleA, resp.Items[0].Ref), "%+v", resp.Items[0])
		assert.EqualValues(t, 3, resp.Items[0].Count)
		assert.EqualValues(t, 2, resp.TotalCount)
		assert.EqualValues(t, 1, resp.TotalOther)
	}

	{
		resp, err := srv.ListResponseActionTop(env.ctx, &vriskv1.ListResponseActionTopRequest{
			Dimension: vriskv1.ListResponseActionTopRequest_RESPONSE_POLICY,
			State:     riskv1.ResponseAction_Status_APPLIED,
		})
		require.Nil(t, err, "%+v", err)
		require.Equal(t, 1, len(resp.Items))
		assert.True(t, pbutils.IsEqual(r.policyB, resp.Items[0].Ref), "%+v", resp.Items[0])
	}

	{
		resp, err := srv.ListResponseActionTop(env.ctx, &vriskv1.ListResponseActionTopRequest{
			Dimension: vriskv1.ListResponseActionTopRequest_APPROVER,
		})
		require.Nil(t, err, "%+v", err)
		require.Equal(t, 1, len(resp.Items))
		assert.Equal(t, r.admin.Uid, resp.Items[0].Ref.Uid)
		assert.EqualValues(t, 2, resp.Items[0].Count)
	}

	for _, req := range []*vriskv1.ListResponseActionTopRequest{
		{},
		{Dimension: 100},
	} {
		_, err := srv.ListResponseActionTop(env.ctx, req)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}
}

func TestReconcileRiskResourceKind(t *testing.T) {
	ctx := context.Background()
	tst, err := otests.Initialize(nil)
	require.Nil(t, err, "%+v", err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	fakeC := tst.C

	srv := setupReconcileServer(ctx, t, fakeC.OcteliumC)
	require.Nil(t, srv.validateRiskReconcileKinds())

	rule, err := fakeC.OcteliumC.RiskC().CreateDetectionRule(ctx, &riskv1.DetectionRule{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindDetectionRule,
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   &riskv1.DetectionRule_Spec{},
		Status: &riskv1.DetectionRule_Status{},
	})
	require.Nil(t, err, "%+v", err)
	assert.False(t, localExists(ctx, t, srv, rule.Metadata.Uid))

	require.Nil(t, srv.reconcileAllResources(ctx))
	assert.True(t, localExists(ctx, t, srv, rule.Metadata.Uid))

	_, err = fakeC.OcteliumC.RiskC().DeleteDetectionRule(ctx, &rmetav1.DeleteOptions{Uid: rule.Metadata.Uid})
	require.Nil(t, err, "%+v", err)

	require.Nil(t, srv.reconcileRiskResourceKind(ctx, resourceKind{
		api: uriskv1.API, version: uriskv1.Version, kind: uriskv1.KindDetectionRule,
	}))
	assert.False(t, localExists(ctx, t, srv, rule.Metadata.Uid))
}
