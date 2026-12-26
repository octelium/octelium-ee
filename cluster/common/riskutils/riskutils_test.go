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
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
)

func newThresholdSpec() *riskv1.DetectionRule_Spec {
	return &riskv1.DetectionRule_Spec{
		Severity: riskv1.Severity_MEDIUM,
		Type: &riskv1.DetectionRule_Spec_Threshold_{
			Threshold: &riskv1.DetectionRule_Spec_Threshold{
				GroupBy:  []riskv1.Event_Field{riskv1.Event_USER},
				MinCount: 10,
			},
		},
	}
}

func kindFilter(kind riskv1.Event_Kind) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Kind{Kind: kind}}
}

func outcomeFilter(outcome riskv1.Event_Outcome) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Outcome{Outcome: outcome}}
}

func notFilter(f *riskv1.DetectionRule_Spec_Condition) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Not{Not: f}}
}

func TestDefaults(t *testing.T) {
	spec := newThresholdSpec()
	assert.Equal(t, DefaultThresholdWindow, GetWindow(spec))
	assert.Equal(t, DefaultMergePeriod, GetMergePeriod(spec))
	assert.Equal(t, 24*time.Hour, GetRiskDuration(spec))

	spec.GetThreshold().Window = minutes(180)
	assert.Equal(t, 3*time.Hour, GetWindow(spec))
	assert.Equal(t, DefaultMergePeriod, GetMergePeriod(spec))

	spec.MergePeriod = minutes(240)
	assert.Equal(t, 4*time.Hour, GetMergePeriod(spec))

	spec.Severity = riskv1.Severity_LOW
	assert.Equal(t, 4*time.Hour, GetRiskDuration(spec))
	spec.Severity = riskv1.Severity_HIGH
	assert.Equal(t, 24*time.Hour, GetRiskDuration(spec))
	spec.Severity = riskv1.Severity_CRITICAL
	assert.Equal(t, 72*time.Hour, GetRiskDuration(spec))
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{Duration: minutes(10)}
	assert.Equal(t, 10*time.Minute, GetRiskDuration(spec))

	nv := &riskv1.DetectionRule_Spec_NewValue{}
	assert.Equal(t, DefaultLearningPeriod, GetLearningPeriod(nv))
	assert.Equal(t, DefaultMinActiveDays, GetMinActiveDays(nv))

	seq := &riskv1.DetectionRule_Spec_Sequence{}
	assert.Equal(t, DefaultSequenceWindow, GetWindow(&riskv1.DetectionRule_Spec{
		Type: &riskv1.DetectionRule_Spec_Sequence_{Sequence: seq},
	}))
	assert.Equal(t, 1, GetMinFirstCount(seq))
	assert.Equal(t, 5, GetMinFirstCount(&riskv1.DetectionRule_Spec_Sequence{MinFirstCount: 5}))

	travel := &riskv1.DetectionRule_Spec_ImpossibleTravel{}
	assert.Equal(t, DefaultMaxSpeedKmh, GetMaxSpeedKmh(travel))
	assert.Equal(t, DefaultMinDistanceKm, GetMinDistanceKm(travel))
	assert.Equal(t, 72058*time.Second, GetTravelLookback(travel))
	assert.Equal(t, 20016*time.Hour/100, GetTravelLookback(&riskv1.DetectionRule_Spec_ImpossibleTravel{MaxSpeedKmh: 100}))
}

func TestGetKinds(t *testing.T) {
	spec := newThresholdSpec()
	assert.Equal(t, []riskv1.Event_Kind{
		riskv1.Event_ACCESS, riskv1.Event_AUTHENTICATION, riskv1.Event_AUDIT,
	}, GetKinds(spec))

	spec.Condition = matchAny(kindFilter(riskv1.Event_AUDIT), kindFilter(riskv1.Event_ACCESS))
	assert.Equal(t, []riskv1.Event_Kind{riskv1.Event_ACCESS, riskv1.Event_AUDIT}, GetKinds(spec))

	spec.Type = &riskv1.DetectionRule_Spec_ImpossibleTravel_{
		ImpossibleTravel: &riskv1.DetectionRule_Spec_ImpossibleTravel{},
	}
	assert.Empty(t, GetKinds(spec))

	spec.Condition = nil
	assert.Equal(t, []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION}, GetKinds(spec))

	spec.Type = &riskv1.DetectionRule_Spec_Sequence_{
		Sequence: &riskv1.DetectionRule_Spec_Sequence{
			First: kindFilter(riskv1.Event_AUDIT),
			Last:  kindFilter(riskv1.Event_AUTHENTICATION),
		},
	}
	assert.Equal(t, []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION, riskv1.Event_AUDIT}, GetKinds(spec))

	spec = newThresholdSpec()
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SERVICE}
	assert.Equal(t, []riskv1.Event_Kind{riskv1.Event_ACCESS}, GetKinds(spec))
}

func TestGetFilterKinds(t *testing.T) {
	user := &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_UserRef{UserRef: &metav1.ObjectReference{Uid: "alice"}},
	}

	for i, tc := range []struct {
		filter    *riskv1.DetectionRule_Spec_Condition
		may, must kindSet
	}{
		{kindFilter(riskv1.Event_AUDIT), kindSetAudit, kindSetAudit},
		{notFilter(kindFilter(riskv1.Event_AUDIT)), kindSetAccess | kindSetAuthentication, kindSetAccess | kindSetAuthentication},
		{outcomeFilter(riskv1.Event_DENIED), kindSetAccess, 0},
		{matchServiceCriticality(corev1.Service_Spec_HIGH), kindSetAccess, 0},
		{notFilter(outcomeFilter(riskv1.Event_DENIED)), kindSetAll, kindSetAuthentication | kindSetAudit},
		{user, kindSetAll, 0},
		{matchAll(user, kindFilter(riskv1.Event_ACCESS)), kindSetAccess, 0},
		{notFilter(matchAll(user, kindFilter(riskv1.Event_ACCESS))), kindSetAll, kindSetAuthentication | kindSetAudit},
		{matchAny(user, kindFilter(riskv1.Event_ACCESS)), kindSetAll, kindSetAccess},
		{matchAll(kindFilter(riskv1.Event_ACCESS), kindFilter(riskv1.Event_AUDIT)), 0, 0},
		{matchAll(outcomeFilter(riskv1.Event_FAILURE), notFilter(kindFilter(riskv1.Event_AUTHENTICATION))), 0, 0},
	} {
		ret := getFilterKinds(tc.filter)
		assert.Equal(t, tc.may, ret.may, "case %d", i)
		assert.Equal(t, tc.must, ret.must, "case %d", i)
	}
}

func TestValidateDetectionRuleSpec(t *testing.T) {
	assert.Nil(t, ValidateDetectionRuleSpec(newThresholdSpec()))
	assert.NotNil(t, ValidateDetectionRuleSpec(nil))

	invalids := []func(spec *riskv1.DetectionRule_Spec){
		func(spec *riskv1.DetectionRule_Spec) {
			spec.Severity = riskv1.Severity_SEVERITY_UNSET
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.Severity = riskv1.Severity(100)
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.MitreTechniqueIDs = []string{"TA0006"}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.MitreTechniqueIDs = []string{"T1078", "T1078"}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().Window = &metav1.Duration{Type: &metav1.Duration_Seconds{Seconds: 30}}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().Window = &metav1.Duration{Type: &metav1.Duration_Days{Days: 2}}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.MergePeriod = &metav1.Duration{Type: &metav1.Duration_Days{Days: 2}}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().Window = minutes(60)
			spec.MergePeriod = minutes(30)
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.Type = nil
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.Condition = kindFilter(riskv1.Event_KIND_UNSET)
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.Condition = &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Match{}}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			var of []*riskv1.DetectionRule_Spec_Condition
			for i := range maxMatches + 1 {
				of = append(of, &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Match{
					Match: fmt.Sprintf(`ctx.auditLog.entry.method == "Delete%d"`, i),
				}})
			}
			spec.Condition = matchAny(of...)
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().GroupBy = nil
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_USER, riskv1.Event_USER}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().GroupBy = []riskv1.Event_Field{
				riskv1.Event_USER, riskv1.Event_SERVICE, riskv1.Event_COUNTRY, riskv1.Event_ASN,
			}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().MinCount = 0
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
				{Field: riskv1.Event_SERVICE},
			}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
				{Min: 10},
			}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
				{Field: riskv1.Event_USER, Min: 10},
			}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
				{Field: riskv1.Event_SERVICE, Min: 10},
				{Field: riskv1.Event_SERVICE, Min: 20},
			}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.MergePeriod = &metav1.Duration{}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.GetThreshold().Window = &metav1.Duration{Type: &metav1.Duration_Minutes{Minutes: 4294967295}}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.MergePeriod = &metav1.Duration{Type: &metav1.Duration_Months{Months: 4294967295}}
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.Condition = matchAll(kindFilter(riskv1.Event_ACCESS), kindFilter(riskv1.Event_AUDIT))
		},
		func(spec *riskv1.DetectionRule_Spec) {
			spec.Condition = kindFilter(riskv1.Event_AUDIT)
			spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_COUNTRY}
		},
	}

	for i, fn := range invalids {
		spec := newThresholdSpec()
		fn(spec)
		assert.NotNil(t, ValidateDetectionRuleSpec(spec), "case %d", i)
	}

	{
		spec := newThresholdSpec()
		spec.Condition = matchAll(
			&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Country{Country: "US"}},
			&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_SourceNetwork{SourceNetwork: "10.0.0.0/8"}},
			&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Match{
				Match: `ctx.accessLog.entry.info.kubernetes.namespace == "kube-system"`,
			}},
			notFilter(matchAll(
				&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_UserRef{
					UserRef: &metav1.ObjectReference{Name: "root"},
				}},
				&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{
					CreatedAt: &riskv1.DetectionRule_Spec_Condition_TimeRange{To: pbutils.Now()},
				}},
			)),
		)
		spec.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
			{
				Field: riskv1.Event_SERVICE,
				Min:   3,
			},
		}
		assert.Nil(t, ValidateDetectionRuleSpec(spec))

		spec.GetThreshold().MinCount = 0
		assert.Nil(t, ValidateDetectionRuleSpec(spec))
	}
}

func TestValidateFilter(t *testing.T) {
	nested := func(depth int) *riskv1.DetectionRule_Spec_Condition {
		ret := kindFilter(riskv1.Event_ACCESS)
		for range depth - 1 {
			ret = matchAll(ret)
		}
		return ret
	}
	wide := func(count int) *riskv1.DetectionRule_Spec_Condition {
		var of []*riskv1.DetectionRule_Spec_Condition
		for range count - 1 {
			of = append(of, kindFilter(riskv1.Event_ACCESS))
		}
		return matchAny(of...)
	}
	match := func(val string) *riskv1.DetectionRule_Spec_Condition_StringMatch {
		return &riskv1.DetectionRule_Spec_Condition_StringMatch{Type: &riskv1.DetectionRule_Spec_Condition_StringMatch_Exact{Exact: val}}
	}
	ref := func(kind, uid, name string) *metav1.ObjectReference {
		return &metav1.ObjectReference{Kind: kind, Uid: uid, Name: name}
	}
	from := pbutils.Timestamp(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	to := pbutils.Timestamp(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))

	for i, f := range []*riskv1.DetectionRule_Spec_Condition{
		nested(MaxFilterDepth),
		wide(MaxFilterNodes),
		notFilter(outcomeFilter(riskv1.Event_DENIED)),
		{Type: &riskv1.DetectionRule_Spec_Condition_Mode{Mode: corev1.Service_Spec_LLM}},
		matchServiceCriticality(corev1.Service_Spec_LOW),
		{Type: &riskv1.DetectionRule_Spec_Condition_Flag{Flag: riskv1.Event_TOOL_ERROR}},
		{Type: &riskv1.DetectionRule_Spec_Condition_UserType{UserType: corev1.User_Spec_WORKLOAD}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Reason{Reason: match("POLICY_MATCH")}},
		{Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{CreatedAt: &riskv1.DetectionRule_Spec_Condition_TimeRange{From: from}}},
		{Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{CreatedAt: &riskv1.DetectionRule_Spec_Condition_TimeRange{To: to}}},
		{Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{CreatedAt: &riskv1.DetectionRule_Spec_Condition_TimeRange{From: from, To: to}}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Match{Match: `ctx.accessLog.entry.common.status == "DENIED"`}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Code{Code: &riskv1.DetectionRule_Spec_Condition_CodeRange{Min: 400, Max: 499}}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Code{Code: &riskv1.DetectionRule_Spec_Condition_CodeRange{}}},
		{Type: &riskv1.DetectionRule_Spec_Condition_UserRef{UserRef: ref("User", "", "alice")}},
		{Type: &riskv1.DetectionRule_Spec_Condition_GroupRef{GroupRef: ref("", "uid", "")}},
		{Type: &riskv1.DetectionRule_Spec_Condition_SourceNetwork{SourceNetwork: "2001:db8::1"}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Asn{Asn: 64512}},
	} {
		assert.Nil(t, (&filterValidator{}).validate(f, 1), "case %d", i)
	}

	for i, f := range []*riskv1.DetectionRule_Spec_Condition{
		nil,
		{},
		nested(MaxFilterDepth + 1),
		wide(MaxFilterNodes + 1),
		matchAll(),
		matchAny(),
		matchAll(nil),
		notFilter(nil),
		outcomeFilter(100),
		{Type: &riskv1.DetectionRule_Spec_Condition_Mode{}},
		matchServiceCriticality(corev1.Service_Spec_CRITICALITY_UNSET),
		matchServiceCriticality(100),
		{Type: &riskv1.DetectionRule_Spec_Condition_Flag{Flag: 100}},
		{Type: &riskv1.DetectionRule_Spec_Condition_UserType{}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Reason{Reason: match("")}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Reason{Reason: match(strings.Repeat("a", maxFilterString+1))}},
		{Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{}},
		{Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{CreatedAt: &riskv1.DetectionRule_Spec_Condition_TimeRange{}}},
		{Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{CreatedAt: &riskv1.DetectionRule_Spec_Condition_TimeRange{From: to, To: from}}},
		{Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{CreatedAt: &riskv1.DetectionRule_Spec_Condition_TimeRange{From: from, To: from}}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Match{}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Match{Match: " "}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Match{Match: strings.Repeat("a", maxMatch+1)}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Code{Code: &riskv1.DetectionRule_Spec_Condition_CodeRange{Min: 500, Max: 400}}},
		{Type: &riskv1.DetectionRule_Spec_Condition_UserRef{}},
		{Type: &riskv1.DetectionRule_Spec_Condition_UserRef{UserRef: ref("Group", "uid", "")}},
		{Type: &riskv1.DetectionRule_Spec_Condition_SourceNetwork{SourceNetwork: "10.0.0.0/33"}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Country{Country: "usa"}},
		{Type: &riskv1.DetectionRule_Spec_Condition_Asn{}},
	} {
		assert.NotNil(t, (&filterValidator{}).validate(f, 1), "case %d", i)
	}
}

func TestGetMatches(t *testing.T) {
	matchOf := func(exp string) *riskv1.DetectionRule_Spec_Condition {
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Match{Match: exp}}
	}

	spec := newThresholdSpec()
	assert.Nil(t, GetMatches(spec))

	spec.Condition = matchAll(
		kindFilter(riskv1.Event_ACCESS),
		matchAny(matchOf("b"), notFilter(matchOf("a"))),
		matchOf("b"),
	)
	assert.Equal(t, []string{"a", "b"}, GetMatches(spec))

	spec = &riskv1.DetectionRule_Spec{
		Condition: matchOf("c"),
		Type: &riskv1.DetectionRule_Spec_Sequence_{
			Sequence: &riskv1.DetectionRule_Spec_Sequence{
				First: matchOf("b"),
				Last:  matchAll(outcomeFilter(riskv1.Event_SUCCESS), matchOf("a")),
			},
		},
	}
	assert.Equal(t, []string{"a", "b", "c"}, GetMatches(spec))
}

func TestValidateNewValue(t *testing.T) {
	newSpec := func() *riskv1.DetectionRule_Spec {
		return &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_LOW,
			Type: &riskv1.DetectionRule_Spec_NewValue_{
				NewValue: &riskv1.DetectionRule_Spec_NewValue{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Fields:  []riskv1.Event_Field{riskv1.Event_COUNTRY},
				},
			},
		}
	}

	assert.Nil(t, ValidateDetectionRuleSpec(newSpec()))

	for i, fn := range []func(spec *riskv1.DetectionRule_Spec_NewValue){
		func(spec *riskv1.DetectionRule_Spec_NewValue) {
			spec.Fields = nil
		},
		func(spec *riskv1.DetectionRule_Spec_NewValue) {
			spec.Fields = []riskv1.Event_Field{riskv1.Event_USER}
		},
		func(spec *riskv1.DetectionRule_Spec_NewValue) {
			spec.LearningPeriod = &metav1.Duration{Type: &metav1.Duration_Days{Days: 31}}
		},
		func(spec *riskv1.DetectionRule_Spec_NewValue) {
			spec.LearningPeriod = &metav1.Duration{Type: &metav1.Duration_Hours{Hours: 12}}
		},
		func(spec *riskv1.DetectionRule_Spec_NewValue) {
			spec.LearningPeriod = &metav1.Duration{Type: &metav1.Duration_Days{Days: 2}}
			spec.MinActiveDays = 3
		},
	} {
		spec := newSpec()
		fn(spec.GetNewValue())
		assert.NotNil(t, ValidateDetectionRuleSpec(spec), "case %d", i)
	}
}

func TestValidateSequence(t *testing.T) {
	newSpec := func() *riskv1.DetectionRule_Spec {
		return &riskv1.DetectionRule_Spec{
			Severity:  riskv1.Severity_HIGH,
			Condition: kindFilter(riskv1.Event_AUTHENTICATION),
			Type: &riskv1.DetectionRule_Spec_Sequence_{
				Sequence: &riskv1.DetectionRule_Spec_Sequence{
					GroupBy:       []riskv1.Event_Field{riskv1.Event_USER},
					First:         outcomeFilter(riskv1.Event_FAILURE),
					MinFirstCount: 3,
					Last:          outcomeFilter(riskv1.Event_SUCCESS),
				},
			},
		}
	}

	assert.Nil(t, ValidateDetectionRuleSpec(newSpec()))

	for i, fn := range []func(spec *riskv1.DetectionRule_Spec_Sequence){
		func(spec *riskv1.DetectionRule_Spec_Sequence) {
			spec.GroupBy = nil
		},
		func(spec *riskv1.DetectionRule_Spec_Sequence) {
			spec.First = nil
		},
		func(spec *riskv1.DetectionRule_Spec_Sequence) {
			spec.Last = nil
		},
		func(spec *riskv1.DetectionRule_Spec_Sequence) {
			spec.Last = &riskv1.DetectionRule_Spec_Condition{}
		},
		func(spec *riskv1.DetectionRule_Spec_Sequence) {
			spec.MinFirstCount = maxFirstCount + 1
		},
		func(spec *riskv1.DetectionRule_Spec_Sequence) {
			spec.Window = &metav1.Duration{Type: &metav1.Duration_Days{Days: 2}}
		},
		func(spec *riskv1.DetectionRule_Spec_Sequence) {
			spec.Last = kindFilter(riskv1.Event_AUDIT)
		},
		func(spec *riskv1.DetectionRule_Spec_Sequence) {
			spec.First = outcomeFilter(riskv1.Event_DENIED)
		},
	} {
		spec := newSpec()
		fn(spec.GetSequence())
		assert.NotNil(t, ValidateDetectionRuleSpec(spec), "case %d", i)
	}
}

func TestValidateImpossibleTravel(t *testing.T) {
	newSpec := func(travel *riskv1.DetectionRule_Spec_ImpossibleTravel) *riskv1.DetectionRule_Spec {
		return &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_HIGH,
			Type: &riskv1.DetectionRule_Spec_ImpossibleTravel_{
				ImpossibleTravel: travel,
			},
		}
	}

	assert.Nil(t, ValidateDetectionRuleSpec(newSpec(&riskv1.DetectionRule_Spec_ImpossibleTravel{})))
	assert.Nil(t, ValidateDetectionRuleSpec(newSpec(&riskv1.DetectionRule_Spec_ImpossibleTravel{MaxSpeedKmh: 900, MinDistanceKm: 100})))
	assert.NotNil(t, ValidateDetectionRuleSpec(newSpec(&riskv1.DetectionRule_Spec_ImpossibleTravel{MaxSpeedKmh: 50})))
	assert.NotNil(t, ValidateDetectionRuleSpec(newSpec(&riskv1.DetectionRule_Spec_ImpossibleTravel{MinDistanceKm: 30000})))

	{
		spec := newSpec(&riskv1.DetectionRule_Spec_ImpossibleTravel{})
		spec.Condition = kindFilter(riskv1.Event_ACCESS)
		assert.NotNil(t, ValidateDetectionRuleSpec(spec))
	}
}

func TestParseNetwork(t *testing.T) {
	prefix, err := ParseNetwork("10.1.2.3/8")
	assert.Nil(t, err)
	assert.Equal(t, "10.0.0.0/8", prefix.String())

	prefix, err = ParseNetwork("192.168.1.1")
	assert.Nil(t, err)
	assert.Equal(t, "192.168.1.1/32", prefix.String())

	prefix, err = ParseNetwork("2001:db8::1")
	assert.Nil(t, err)
	assert.Equal(t, 128, prefix.Bits())

	_, err = ParseNetwork("example.com")
	assert.NotNil(t, err)
}

func TestMode(t *testing.T) {
	spec := newThresholdSpec()
	hash, err := GetLogicHash(spec)
	assert.Nil(t, err)

	for mode, want := range map[riskv1.DetectionRule_Spec_Mode]riskv1.DetectionRule_Spec_Mode{
		riskv1.DetectionRule_Spec_MODE_UNSET: riskv1.DetectionRule_Spec_ALERT,
		riskv1.DetectionRule_Spec_ALERT:      riskv1.DetectionRule_Spec_ALERT,
		riskv1.DetectionRule_Spec_SIGNAL:     riskv1.DetectionRule_Spec_SIGNAL,
		riskv1.DetectionRule_Spec_TEST:       riskv1.DetectionRule_Spec_TEST,
	} {
		spec.Mode = mode
		assert.Nil(t, ValidateDetectionRuleSpec(spec), "%s", mode)
		assert.Equal(t, want, GetMode(spec), "%s", mode)

		cur, err := GetLogicHash(spec)
		assert.Nil(t, err)
		assert.Equal(t, hash, cur, "%s", mode)
	}

	for _, mode := range []riskv1.DetectionRule_Spec_Mode{-1, 100} {
		spec.Mode = mode
		assert.NotNil(t, ValidateDetectionRuleSpec(spec))
	}
}

func TestTemplateModes(t *testing.T) {
	var signals []string
	for _, tmpl := range GetTemplates() {
		switch GetMode(tmpl.Spec) {
		case riskv1.DetectionRule_Spec_ALERT:
		case riskv1.DetectionRule_Spec_SIGNAL:
			assert.NotEqual(t, riskv1.EntityRisk_KIND_UNSET, tmpl.Spec.GetRisk().GetTarget(), tmpl.Name)
			signals = append(signals, tmpl.Name)
		default:
			assert.Fail(t, "Unexpected mode", tmpl.Name)
		}
	}

	assert.ElementsMatch(t, []string{
		"new-country", "denied-request-burst", "workload-new-service",
		"http-scanning", "llm-token-limit-exceeded", "llm-high-token-usage", "mcp-tool-errors",
	}, signals)
}

func TestTemplates(t *testing.T) {
	tmpls := GetTemplates()
	assert.NotEmpty(t, tmpls)

	names := map[string]bool{}
	for _, tmpl := range tmpls {
		assert.Nil(t, ValidateDetectionRuleSpec(tmpl.Spec), tmpl.Name)
		assert.NotEmpty(t, tmpl.DisplayName)
		assert.NotEmpty(t, tmpl.Description)
		assert.False(t, names[tmpl.Name], tmpl.Name)
		names[tmpl.Name] = true
	}

	tmpls[0].Spec.Severity = riskv1.Severity_LOW
	assert.True(t, pbutils.IsEqual(templates[0], GetTemplates()[0]))
	assert.NotEqual(t, riskv1.Severity_LOW, GetTemplates()[0].Spec.Severity)
}

func TestTemplateMetadata(t *testing.T) {
	for _, tmpl := range GetTemplates() {
		assert.Nil(t, apivalidation.ValidateCommon(&riskv1.DetectionRule{
			Metadata: &metav1.Metadata{
				Name:        tmpl.Name,
				DisplayName: tmpl.DisplayName,
				Description: tmpl.Description,
			},
			Spec: tmpl.Spec,
		}, &apivalidation.ValidateCommonOpts{
			ValidateMetadataOpts: apivalidation.ValidateMetadataOpts{
				RequireName: true,
			},
		}), tmpl.Name)
		assert.NotEqual(t, riskv1.DetectionRuleTemplate_CATEGORY_UNSET, tmpl.Category, tmpl.Name)
	}
}

func TestValidateMitreTechniqueIDs(t *testing.T) {
	var ids []string
	for i := range maxMitreTechniques + 1 {
		ids = append(ids, fmt.Sprintf("T1%03d", i))
	}

	for _, tc := range []struct {
		ids     []string
		isValid bool
	}{
		{nil, true},
		{[]string{"T1078"}, true},
		{[]string{"T1110", "T1110.003"}, true},
		{ids[:maxMitreTechniques], true},
		{ids, false},
		{[]string{""}, false},
		{[]string{"t1078"}, false},
		{[]string{"T107"}, false},
		{[]string{"T10781"}, false},
		{[]string{"T1110.3"}, false},
		{[]string{"T1110.0031"}, false},
		{[]string{" T1078"}, false},
		{[]string{"T1078\n"}, false},
		{[]string{"AML.T0051"}, false},
		{[]string{"T1078", "T1110", "T1078"}, false},
	} {
		spec := newThresholdSpec()
		spec.MitreTechniqueIDs = tc.ids
		assert.Equal(t, tc.isValid, ValidateDetectionRuleSpec(spec) == nil, "%+v", tc.ids)
	}
}

func TestValidateRisk(t *testing.T) {
	spec := newThresholdSpec()
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{}
	assert.Nil(t, ValidateDetectionRuleSpec(spec))

	spec.Risk.Target = 100
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))

	spec.Risk.Target = riskv1.EntityRisk_USER
	assert.Nil(t, ValidateDetectionRuleSpec(spec))

	spec.Risk.Duration = minutes(1)
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))
	spec.Risk.Duration = minutes(14)
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))
	spec.Risk.Duration = minutes(15)
	assert.Nil(t, ValidateDetectionRuleSpec(spec))
	spec.Risk.Duration = &metav1.Duration{Type: &metav1.Duration_Days{Days: 31}}
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))
	spec.Risk.Duration = &metav1.Duration{Type: &metav1.Duration_Days{Days: 30}}
	assert.Nil(t, ValidateDetectionRuleSpec(spec))

	spec.Risk.Target = riskv1.EntityRisk_SESSION
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))

	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SESSION}
	assert.Nil(t, ValidateDetectionRuleSpec(spec))

	spec.Risk.Target = riskv1.EntityRisk_USER
	assert.Nil(t, ValidateDetectionRuleSpec(spec))

	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SOURCE_IP}
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))

	travel := &riskv1.DetectionRule_Spec{
		Severity: riskv1.Severity_HIGH,
		Type: &riskv1.DetectionRule_Spec_ImpossibleTravel_{
			ImpossibleTravel: &riskv1.DetectionRule_Spec_ImpossibleTravel{},
		},
		Risk: &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER},
	}
	assert.Nil(t, ValidateDetectionRuleSpec(travel))
	assert.Equal(t, []riskv1.Event_Field{riskv1.Event_USER}, GetGroupBy(travel))
	travel.Risk.Target = riskv1.EntityRisk_SESSION
	assert.NotNil(t, ValidateDetectionRuleSpec(travel))
	assert.Equal(t, []riskv1.Event_Field{riskv1.Event_USER}, GetGroupBy(travel))
}

func TestValidateBehavior(t *testing.T) {
	spec := newThresholdSpec()
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{}

	for _, behavior := range []string{"", "a", "denied-access", "tier-1-denied", strings.Repeat("a", 64)} {
		spec.Risk.Behavior = behavior
		assert.Nil(t, ValidateDetectionRuleSpec(spec), behavior)
	}

	for _, behavior := range []string{
		"-", "-denied", "denied-", "denied--access", "Denied", "denied access", "denied_access", " denied", "denied\n",
		"d\u00e9nied", strings.Repeat("a", 65),
	} {
		spec.Risk.Behavior = behavior
		assert.NotNil(t, ValidateDetectionRuleSpec(spec), behavior)
	}
}

func TestTemplateBehaviors(t *testing.T) {
	behaviors := make(map[string][]string)
	for _, tmpl := range GetTemplates() {
		if behavior := tmpl.Spec.GetRisk().GetBehavior(); behavior != "" {
			behaviors[behavior] = append(behaviors[behavior], tmpl.Name)
			continue
		}
		behaviors[""] = append(behaviors[""], tmpl.Name)
	}
	for _, names := range behaviors {
		slices.Sort(names)
	}

	assert.Equal(t, map[string][]string{
		"": {
			"cloud-metadata-access", "dns-tunneling", "llm-guardrail-violations", "many-users-one-ip-failures",
			"mcp-destructive-tool-calls", "workload-ssh-shell",
		},
		"ai-agent-loop": {"llm-high-token-usage", "llm-token-limit-exceeded", "mcp-tool-errors"},
		"cluster-administration": {
			"authenticator-removal", "bulk-deletions", "detection-settings-change", "identity-provider-change",
			"log-export-change",
		},
		"data-export": {"large-downloads", "postgres-dump"},
		"denied-access": {
			"critical-service-denied-request-burst", "denied-access-breadth", "denied-admin-changes",
			"denied-request-burst", "mcp-blocked-tool-calls",
		},
		"failed-authentication": {
			"authentication-failure-burst", "disabled-user-authentication", "mfa-failures-then-success",
			"revoked-credential-use",
		},
		"http-probing": {"http-scanning", "http-sensitive-paths"},
		"kubernetes-administration": {
			"kubernetes-mass-deletion", "kubernetes-privilege-change", "kubernetes-secrets-listing",
			"kubernetes-system-pod-exec",
		},
		"unusual-access":   {"critical-service-fan-out", "remote-access-fan-out", "workload-new-service"},
		"unusual-location": {"impossible-travel", "new-country", "workload-new-network"},
	}, behaviors)
}

func TestValidateScore(t *testing.T) {
	spec := newThresholdSpec()
	spec.Severity = riskv1.Severity_HIGH
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER}

	for _, tc := range []struct {
		baseScore uint32
		isValid   bool
	}{
		{0, true}, {51, true}, {75, true}, {50, false}, {76, false}, {101, false},
	} {
		spec.Risk.BaseScore = tc.baseScore
		assert.Equal(t, tc.isValid, ValidateDetectionRuleSpec(spec) == nil, "%d", tc.baseScore)
	}
	spec.Risk.BaseScore = 0

	spec.Risk.Duration = minutes(60)
	for _, tc := range []struct {
		decay   uint32
		isValid bool
	}{
		{4, false}, {5, true}, {59, true}, {60, false},
	} {
		spec.Risk.DecayInterval = minutes(tc.decay)
		assert.Equal(t, tc.isValid, ValidateDetectionRuleSpec(spec) == nil, "%d", tc.decay)
	}

	spec.Risk.Duration = nil
	spec.Risk.DecayInterval = minutes(1440)
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))
	spec.Risk.DecayInterval = minutes(1439)
	assert.Nil(t, ValidateDetectionRuleSpec(spec))

	spec.Confidence = 100
	assert.Nil(t, ValidateDetectionRuleSpec(spec))
	spec.Confidence = 101
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))

	for _, severity := range []riskv1.Severity{
		riskv1.Severity_LOW, riskv1.Severity_MEDIUM, riskv1.Severity_HIGH, riskv1.Severity_CRITICAL,
	} {
		lo, hi := GetScoreBand(severity)
		base := GetDefaultBaseScore(severity)
		assert.True(t, base >= lo && base <= hi)
		assert.Equal(t, ToRiskLevel(severity), GetScoreLevel(lo))
		assert.Equal(t, ToRiskLevel(severity), GetScoreLevel(hi))
		assert.Equal(t, base, GetBaseScore(severity, 0))
		assert.Equal(t, hi, GetBaseScore(severity, hi))
	}
	assert.Equal(t, corev1.RiskState_LEVEL_UNSET, GetScoreLevel(0))
	assert.Equal(t, corev1.RiskState_CRITICAL, GetScoreLevel(1000))
}

func TestGetScore(t *testing.T) {
	last := time.Date(2026, 12, 18, 10, 0, 0, 900000, time.UTC)
	expiresAt := last.Add(2 * time.Hour)

	for _, tc := range []struct {
		now       time.Time
		decay     time.Duration
		score     uint32
		expiresAt time.Time
	}{
		{last.Add(-2 * time.Minute), time.Hour, 65, last.Add(time.Hour)},
		{last, time.Hour, 65, last.Add(time.Hour)},
		{last.Add(time.Hour - time.Microsecond), time.Hour, 65, last.Add(time.Hour)},
		{last.Add(time.Hour), time.Hour, 40, expiresAt},
		{last.Add(time.Minute - time.Microsecond), time.Minute, 65, last.Add(time.Minute)},
		{last.Add(time.Minute), time.Minute, 40, last.Add(2 * time.Minute)},
		{last.Add(2 * time.Minute), time.Minute, 15, last.Add(3 * time.Minute)},
		{last.Add(3 * time.Minute), time.Minute, 1, expiresAt},
		{last.Add(90 * time.Minute), time.Minute, 1, expiresAt},
		{last.Add(90 * time.Minute), 0, 65, expiresAt},
	} {
		assert.Equal(t, tc.score, GetScore(65, last, tc.decay, tc.now), "%s %s", tc.now, tc.decay)
		assert.Equal(t, tc.expiresAt, GetScoreExpiresAt(65, last, tc.decay, expiresAt, tc.now),
			"%s %s", tc.now, tc.decay)
	}

	assert.Equal(t, uint32(1), GetScore(1, last, time.Minute, last))
	assert.Equal(t, expiresAt, GetScoreExpiresAt(1, last, time.Minute, expiresAt, last))
}

func TestGetLogicHash(t *testing.T) {
	getHash := func(spec *riskv1.DetectionRule_Spec) string {
		ret, err := GetLogicHash(spec)
		assert.Nil(t, err)
		return ret
	}

	spec := newThresholdSpec()
	spec.Condition = matchAll(
		matchKind(riskv1.Event_ACCESS),
		&riskv1.DetectionRule_Spec_Condition{
			Type: &riskv1.DetectionRule_Spec_Condition_UserRef{
				UserRef: &metav1.ObjectReference{Uid: "u1", Name: "alice", Kind: "User"},
			},
		},
	)
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_USER, riskv1.Event_SERVICE}
	hash := getHash(spec)

	same := pbutils.Clone(spec).(*riskv1.DetectionRule_Spec)
	same.Severity = riskv1.Severity_CRITICAL
	same.Confidence = 30
	same.MitreTechniqueIDs = []string{"T1078"}
	same.MergePeriod = minutes(120)
	same.Risk = &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER, BaseScore: 80}
	same.IsDisabled = true
	same.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SERVICE, riskv1.Event_USER}
	same.GetThreshold().Window = &metav1.Duration{Type: &metav1.Duration_Seconds{Seconds: 300}}
	same.GetCondition().GetAll().Of[1].GetUserRef().Name = "renamed"
	assert.Equal(t, hash, getHash(same))

	for _, fn := range []func(*riskv1.DetectionRule_Spec){
		func(s *riskv1.DetectionRule_Spec) { s.GetThreshold().MinCount = 11 },
		func(s *riskv1.DetectionRule_Spec) { s.GetThreshold().Window = minutes(6) },
		func(s *riskv1.DetectionRule_Spec) {
			s.GetThreshold().Sums = []*riskv1.DetectionRule_Spec_Threshold_Sum{newSum(riskv1.Event_TOKENS, 1)}
		},
		func(s *riskv1.DetectionRule_Spec) { s.Condition = nil },
		func(s *riskv1.DetectionRule_Spec) { s.GetCondition().GetAll().Of[1].GetUserRef().Uid = "u2" },
		func(s *riskv1.DetectionRule_Spec) { s.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_USER} },
	} {
		cur := pbutils.Clone(spec).(*riskv1.DetectionRule_Spec)
		fn(cur)
		assert.NotEqual(t, hash, getHash(cur))
	}

	for _, tpl := range templates {
		explicit := pbutils.Clone(tpl.Spec).(*riskv1.DetectionRule_Spec)
		switch {
		case explicit.GetThreshold() != nil && explicit.GetThreshold().Window == nil:
			explicit.GetThreshold().Window = minutes(5)
		case explicit.GetSequence() != nil:
			explicit.GetSequence().MinFirstCount = uint32(GetMinFirstCount(explicit.GetSequence()))
			if explicit.GetSequence().Window == nil {
				explicit.GetSequence().Window = minutes(60)
			}
		case explicit.GetNewValue() != nil:
			explicit.GetNewValue().LearningPeriod = minutes(14 * 24 * 60)
			explicit.GetNewValue().MinActiveDays = 3
		case explicit.GetImpossibleTravel() != nil:
			explicit.GetImpossibleTravel().MaxSpeedKmh = DefaultMaxSpeedKmh
			explicit.GetImpossibleTravel().MinDistanceKm = DefaultMinDistanceKm
		}
		assert.Equal(t, getHash(tpl.Spec), getHash(explicit), tpl.Name)
	}
}

func newSum(measure riskv1.Event_Measure, min uint64) *riskv1.DetectionRule_Spec_Threshold_Sum {
	return &riskv1.DetectionRule_Spec_Threshold_Sum{
		Measure: measure,
		Min:     min,
	}
}

func TestValidateSums(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sums    []*riskv1.DetectionRule_Spec_Threshold_Sum
		isValid bool
	}{
		{"none", nil, false},
		{"nil", []*riskv1.DetectionRule_Spec_Threshold_Sum{nil}, false},
		{"no measure", []*riskv1.DetectionRule_Spec_Threshold_Sum{newSum(0, 1)}, false},
		{"unknown measure", []*riskv1.DetectionRule_Spec_Threshold_Sum{newSum(100, 1)}, false},
		{"no min", []*riskv1.DetectionRule_Spec_Threshold_Sum{newSum(riskv1.Event_TOKENS, 0)}, false},
		{"lowest min", []*riskv1.DetectionRule_Spec_Threshold_Sum{newSum(riskv1.Event_TOKENS, 1)}, true},
		{"highest min", []*riskv1.DetectionRule_Spec_Threshold_Sum{newSum(riskv1.Event_TOKENS, MaxMeasure)}, true},
		{"too high min", []*riskv1.DetectionRule_Spec_Threshold_Sum{newSum(riskv1.Event_TOKENS, MaxMeasure+1)}, false},
		{"all measures", []*riskv1.DetectionRule_Spec_Threshold_Sum{
			newSum(riskv1.Event_TOKENS, 1), newSum(riskv1.Event_SENT_BYTES, 2), newSum(riskv1.Event_RECEIVED_BYTES, 3),
		}, true},
		{"duplicate", []*riskv1.DetectionRule_Spec_Threshold_Sum{
			newSum(riskv1.Event_TOKENS, 1), newSum(riskv1.Event_TOKENS, 2),
		}, false},
	} {
		spec := newThresholdSpec()
		spec.Condition = nil
		spec.GetThreshold().MinCount = 0
		spec.GetThreshold().Sums = tc.sums
		assert.Equal(t, tc.isValid, ValidateDetectionRuleSpec(spec) == nil, tc.name)
	}

	spec := newThresholdSpec()
	spec.Condition = matchKind(riskv1.Event_AUTHENTICATION)
	assert.Nil(t, ValidateDetectionRuleSpec(spec))
	spec.GetThreshold().Sums = []*riskv1.DetectionRule_Spec_Threshold_Sum{newSum(riskv1.Event_SENT_BYTES, 1)}
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))
}

func TestSumKinds(t *testing.T) {
	spec := newThresholdSpec()
	spec.Condition = nil
	assert.Equal(t, []riskv1.Event_Kind{
		riskv1.Event_ACCESS, riskv1.Event_AUTHENTICATION, riskv1.Event_AUDIT,
	}, GetKinds(spec))

	spec.GetThreshold().Sums = []*riskv1.DetectionRule_Spec_Threshold_Sum{newSum(riskv1.Event_SENT_BYTES, 1)}
	assert.Equal(t, []riskv1.Event_Kind{riskv1.Event_ACCESS}, GetKinds(spec))
}

func TestSumLogicHash(t *testing.T) {
	getHash := func(sums ...*riskv1.DetectionRule_Spec_Threshold_Sum) string {
		spec := newThresholdSpec()
		spec.GetThreshold().Sums = sums
		ret, err := GetLogicHash(spec)
		assert.Nil(t, err)
		return ret
	}

	sent, tokens := newSum(riskv1.Event_SENT_BYTES, 1), newSum(riskv1.Event_TOKENS, 1)
	assert.Equal(t, getHash(sent, tokens), getHash(tokens, sent))

	hashes := []string{getHash(), getHash(sent), getHash(tokens), getHash(sent, tokens), getHash(newSum(riskv1.Event_SENT_BYTES, 2))}
	slices.Sort(hashes)
	assert.Len(t, slices.Compact(hashes), 5)
}

func TestRejectNow(t *testing.T) {
	spec := newThresholdSpec()
	spec.Condition = matchCEL(`ctx.accessLog.metadata.createdAt > now() - duration("1h")`)
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))

	spec.Condition = matchCEL(`ctx.accessLog.entry.info.http.path == "/now"`)
	assert.Nil(t, ValidateDetectionRuleSpec(spec))
}
