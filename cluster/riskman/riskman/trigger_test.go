// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

func TestEvalTriggerFilter(t *testing.T) {
	yes, no, unknown := triggerMatch("yes"), triggerMatch("no"), triggerMatch("unknown")
	results := map[string]triggerResult{
		"yes":     triggerMatched,
		"no":      triggerUnmatched,
		"unknown": triggerUnknown,
	}

	for i, tc := range []struct {
		filter *riskv1.ResponsePolicy_Spec_Trigger_Filter
		result triggerResult
	}{
		{yes, triggerMatched},
		{no, triggerUnmatched},
		{unknown, triggerUnknown},
		{triggerNot(yes), triggerUnmatched},
		{triggerNot(no), triggerMatched},
		{triggerNot(unknown), triggerUnknown},
		{triggerNot(triggerNot(unknown)), triggerUnknown},
		{triggerAll(yes, yes), triggerMatched},
		{triggerAll(yes, no), triggerUnmatched},
		{triggerAll(yes, unknown), triggerUnknown},
		{triggerAll(unknown, yes), triggerUnknown},
		{triggerAll(unknown, no), triggerUnmatched},
		{triggerAll(no, unknown), triggerUnmatched},
		{triggerAny(no, no), triggerUnmatched},
		{triggerAny(no, yes), triggerMatched},
		{triggerAny(no, unknown), triggerUnknown},
		{triggerAny(unknown, no), triggerUnknown},
		{triggerAny(unknown, yes), triggerMatched},
		{triggerNot(triggerAll(unknown, no)), triggerMatched},
		{triggerNot(triggerAny(unknown, no)), triggerUnknown},
		{triggerAll(triggerAny(no, yes), triggerNot(triggerAny(no, triggerAll(yes, no)))), triggerMatched},
	} {
		assert.Equal(t, tc.result, evalTriggerFilter(tc.filter,
			func(f *riskv1.ResponsePolicy_Spec_Trigger_Filter) triggerResult {
				return results[f.GetMatch()]
			}), "case %d", i)
	}
}

func TestResponseFilter(t *testing.T) {
	ts := newRiskTestServer(t)
	ctx := ts.ctx

	rule, otherRule := ts.createRule(t, riskv1.EntityRisk_USER), ts.createRule(t, riskv1.EntityRisk_USER)

	contractor, employee := ts.createUser(t, "contractors", "staff"), ts.createUser(t, "staff")
	workload := ts.createUser(t)
	workload.Spec.Type = corev1.User_Spec_WORKLOAD
	workload, err := ts.srv.octeliumC.CoreC().UpdateUser(ctx, workload)
	require.Nil(t, err)
	require.Nil(t, ts.srv.syncUsers(ctx))

	names := map[string]string{
		contractor.Metadata.Uid: "contractor",
		employee.Metadata.Uid:   "employee",
		workload.Metadata.Uid:   "workload",
	}

	type testCase struct {
		name       string
		filter     *riskv1.ResponsePolicy_Spec_Trigger_Filter
		detections []string
		risks      []string
		episodes   int
	}

	unset := `ctx.user.status.risk.isUnset == "a"`
	tests := []testCase{
		{
			name:       "no filter",
			risks:      []string{"contractor", "employee", "workload"},
			detections: nil,
		},
		{
			name:       "lowest severity",
			filter:     triggerSeverity(riskv1.Severity_LOW),
			detections: []string{"contractor-HIGH", "contractor-LOW", "employee-HIGH", "workload-HIGH"},
			episodes:   4,
		},
		{
			name:       "severity",
			filter:     triggerSeverity(riskv1.Severity_HIGH),
			detections: []string{"contractor-HIGH", "employee-HIGH", "workload-HIGH"},
			episodes:   3,
		},
		{
			name:       "rule",
			filter:     triggerRule(otherRule),
			detections: []string{"contractor-LOW", "workload-HIGH"},
			episodes:   2,
		},
		{
			name: "severity per rule",
			filter: triggerAny(
				triggerAll(triggerRule(rule), triggerSeverity(riskv1.Severity_CRITICAL)),
				triggerAll(triggerRule(otherRule), triggerSeverity(riskv1.Severity_HIGH))),
			detections: []string{"workload-HIGH"},
			episodes:   1,
		},
		{
			name:       "not a rule",
			filter:     triggerNot(triggerRule(rule)),
			detections: []string{"contractor-LOW", "workload-HIGH"},
			episodes:   2,
		},
		{
			name:       "user",
			filter:     triggerUser(contractor),
			detections: []string{"contractor-HIGH", "contractor-LOW"},
			risks:      []string{"contractor"},
			episodes:   2,
		},
		{
			name:       "user type",
			filter:     triggerUserType(corev1.User_Spec_WORKLOAD),
			detections: []string{"workload-HIGH"},
			risks:      []string{"workload"},
			episodes:   4,
		},
		{
			name:       "group",
			filter:     triggerGroup("staff"),
			detections: []string{"contractor-HIGH", "contractor-LOW", "employee-HIGH"},
			risks:      []string{"contractor", "employee"},
			episodes:   4,
		},
		{
			name:       "nested",
			filter:     triggerAll(triggerGroup("staff"), triggerNot(triggerAny(triggerGroup("contractors"), triggerUser(workload)))),
			detections: []string{"employee-HIGH"},
			risks:      []string{"employee"},
			episodes:   3,
		},
		{
			name:       "match and typed",
			filter:     triggerAll(triggerGroup("staff"), triggerMatch(`"contractors" in ctx.user.spec.groups`)),
			detections: []string{"contractor-HIGH", "contractor-LOW"},
			risks:      []string{"contractor"},
			episodes:   4,
		},
		{
			name:     "unset field",
			filter:   triggerMatch(unset),
			episodes: 4,
		},
		{
			name:     "not an unset field",
			filter:   triggerNot(triggerMatch(unset)),
			episodes: 4,
		},
		{
			name:       "unset field or typed",
			filter:     triggerAny(triggerMatch(unset), triggerGroup("contractors")),
			detections: []string{"contractor-HIGH", "contractor-LOW"},
			risks:      []string{"contractor"},
			episodes:   4,
		},
	}

	type testPolicy struct {
		testCase
		policy  *riskv1.ResponsePolicy
		actions []string
	}

	create := func(trigger *riskv1.ResponsePolicy_Spec_Trigger) *riskv1.ResponsePolicy {
		return ts.createPolicy(t, &riskv1.ResponsePolicy_Spec{
			Mode:              riskv1.ResponsePolicy_Spec_REPORT_ONLY,
			Trigger:           trigger,
			Target:            riskv1.EntityRisk_USER,
			Effects:           []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect()},
			MaxActionsPerHour: 100,
		})
	}

	var detectionPolicies, riskPolicies []*testPolicy
	for _, tc := range tests {
		if tc.filter != nil {
			detectionPolicies = append(detectionPolicies, &testPolicy{
				testCase: tc, policy: create(newFilterTrigger(tc.filter)), actions: tc.detections,
			})
		}
		if tc.filter == nil || tc.risks != nil {
			trigger := newRiskLevelTrigger(riskv1.EntityRisk_USER, corev1.RiskState_HIGH)
			trigger.GetRiskLevel().Filter = tc.filter
			riskPolicies = append(riskPolicies, &testPolicy{
				testCase: tc, policy: create(trigger), actions: tc.risks,
			})
		}
	}

	now := time.Now().UTC()
	dets := make(map[string]string)
	for _, arg := range []*testDetection{
		{rule: rule, severity: riskv1.Severity_HIGH, usr: contractor, at: now},
		{rule: otherRule, severity: riskv1.Severity_LOW, usr: contractor, at: now},
		{rule: rule, severity: riskv1.Severity_HIGH, usr: employee, at: now},
		{rule: otherRule, severity: riskv1.Severity_HIGH, usr: workload, at: now},
	} {
		ref := ts.insertDetection(t, arg)
		dets[ref.Uid] = fmt.Sprintf("%s-%s", names[arg.usr.Metadata.Uid], arg.severity)
	}

	for i := range 2 {
		require.Nil(t, ts.srv.syncResponses(ctx, now.Add(time.Duration(i)*time.Second)))
	}

	for _, tc := range detectionPolicies {
		var actions []string
		for _, action := range ts.listActions(t, tc.policy) {
			actions = append(actions, dets[action.Status.TriggerRef.Uid])
		}
		assert.ElementsMatch(t, tc.actions, actions, tc.name)
		assert.Empty(t, ts.srv.getPolicyError(tc.policy.Metadata.Uid), tc.name)

		var episodes int
		require.Nil(t, ts.srv.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM response_episode WHERE policy_uid = ?`, tc.policy.Metadata.Uid).Scan(&episodes))
		assert.Equal(t, tc.episodes, episodes, tc.name)
	}

	for _, tc := range riskPolicies {
		var actions []string
		for _, action := range ts.listActions(t, tc.policy) {
			actions = append(actions, names[action.Status.UserRef.Uid])
		}
		assert.ElementsMatch(t, tc.actions, actions, tc.name)
		assert.Empty(t, ts.srv.getPolicyError(tc.policy.Metadata.Uid), tc.name)
	}
}

type failGetUserCoreC struct {
	rcorev1.ResourceServiceClient
	count int
	err   error
}

func (c *failGetUserCoreC) GetUser(ctx context.Context,
	in *rmetav1.GetOptions, opts ...grpc.CallOption) (*corev1.User, error) {
	c.count++
	if c.err != nil {
		return nil, c.err
	}
	return c.ResourceServiceClient.GetUser(ctx, in, opts...)
}

type failGetUserOcteliumC struct {
	octeliumc.ClientInterface
	coreC *failGetUserCoreC
}

func (c *failGetUserOcteliumC) CoreC() rcorev1.ResourceServiceClient {
	return c.coreC
}

func TestMatchesTrigger(t *testing.T) {
	ts := newRiskTestServer(t)
	now := time.Now().UTC()

	usr := ts.createUser(t, "contractors")
	coreC := &failGetUserCoreC{ResourceServiceClient: ts.srv.octeliumC.CoreC()}
	ts.srv.octeliumC = &failGetUserOcteliumC{ClientInterface: ts.srv.octeliumC, coreC: coreC}

	ent := &responseEntity{
		usr:     &dimUser{name: usr.Metadata.Name, typ: corev1.User_Spec_HUMAN, groups: usr.Spec.Groups},
		userRef: umetav1.GetObjectReference(usr),
		detection: &riskv1.Detection{
			Metadata: &metav1.Metadata{Uid: "det"},
			Status: &riskv1.Detection_Status{
				Severity:         riskv1.Severity_HIGH,
				DetectionRuleRef: &metav1.ObjectReference{Uid: "rule"},
			},
		},
	}

	isUser := triggerMatch(fmt.Sprintf(`ctx.user.metadata.name == "%s"`, usr.Metadata.Name))
	noSession := triggerMatch(`ctx.session.status.type == "CLIENT"`)
	invalid := triggerMatch(`ctx.user.metadata.name + 1 == 2`)
	notBool := triggerMatch(`ctx.user.metadata.name`)

	for i, tc := range []struct {
		filter    *riskv1.ResponsePolicy_Spec_Trigger_Filter
		getErr    error
		isMatched bool
		isErr     bool
		count     int
	}{
		{filter: triggerGroup("contractors"), isMatched: true},
		{filter: triggerAll(triggerGroup("other"), isUser)},
		{filter: triggerAny(triggerGroup("contractors"), isUser), isMatched: true},
		{filter: isUser, isMatched: true, count: 1},
		{filter: triggerAll(isUser, isUser, triggerNot(triggerNot(isUser))), isMatched: true, count: 1},
		{filter: triggerNot(isUser), count: 1},
		{filter: noSession, count: 1},
		{filter: triggerNot(noSession), count: 1},
		{filter: triggerNot(triggerMatch(`has(ctx.session)`)), isMatched: true, count: 1},
		{filter: triggerNot(triggerMatch(`"a" in ctx.user.spec.unset`)), count: 1},
		{filter: invalid, isErr: true, count: 1},
		{filter: triggerNot(invalid), isErr: true, count: 1},
		{filter: triggerAny(invalid, triggerGroup("contractors")), isMatched: true, count: 1},
		{filter: triggerAll(invalid, triggerGroup("other")), count: 1},
		{filter: notBool, isErr: true, count: 1},
		{filter: isUser, getErr: errors.New("unavailable"), isErr: true, count: 1},
		{filter: triggerAll(isUser, isUser), getErr: errors.New("unavailable"), isErr: true, count: 1},
		{filter: triggerGroup("contractors"), getErr: errors.New("unavailable"), isMatched: true},
	} {
		coreC.count, coreC.err = 0, tc.getErr

		isMatched, err := ts.srv.matchesTrigger(ts.ctx, &riskv1.ResponsePolicy{
			Spec: &riskv1.ResponsePolicy_Spec{Trigger: newFilterTrigger(tc.filter)},
		}, ent, now)
		assert.Equal(t, tc.isMatched, isMatched, "case %d", i)
		assert.Equal(t, tc.isErr, err != nil, "case %d: %+v", i, err)
		assert.Equal(t, tc.count, coreC.count, "case %d", i)
	}
}
