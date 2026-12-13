// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskutils

import (
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
)

func newThresholdSpec() *riskv1.Detection_Spec {
	return &riskv1.Detection_Spec{
		Severity: riskv1.Severity_MEDIUM,
		Type: &riskv1.Detection_Spec_Threshold_{
			Threshold: &riskv1.Detection_Spec_Threshold{
				GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
				Conditions: []*riskv1.Detection_Spec_Threshold_Condition{
					{
						Aggregation: riskv1.Detection_Spec_Threshold_Condition_COUNT,
						Min:         10,
					},
				},
			},
		},
	}
}

func TestDefaults(t *testing.T) {
	spec := newThresholdSpec()
	assert.Equal(t, DefaultInterval, GetInterval(spec))
	assert.Equal(t, DefaultSuppression, GetSuppression(spec))
	assert.Equal(t, time.Duration(0), GetLookback(spec))

	spec.Interval = minutes(10)
	spec.Suppression = &metav1.Duration{Type: &metav1.Duration_Seconds{Seconds: 0}}
	assert.Equal(t, 10*time.Minute, GetInterval(spec))
	assert.Equal(t, time.Duration(0), GetSuppression(spec))

	nv := &riskv1.Detection_Spec_NewValue{}
	assert.Equal(t, DefaultLearningPeriod, GetLearningPeriod(nv))
	assert.Equal(t, DefaultMinActiveDays, GetMinActiveDays(nv))
	assert.Equal(t, DefaultLearningPeriod, GetLookback(&riskv1.Detection_Spec{
		Type: &riskv1.Detection_Spec_NewValue_{NewValue: nv},
	}))

	seq := &riskv1.Detection_Spec_Sequence{}
	assert.Equal(t, DefaultMaxSpan, GetMaxSpan(seq))
	assert.Equal(t, 1, GetStepMinCount(&riskv1.Detection_Spec_Sequence_Step{}))
	assert.Equal(t, 5, GetStepMinCount(&riskv1.Detection_Spec_Sequence_Step{MinCount: 5}))

	seq.MaxSpan = minutes(30)
	assert.Equal(t, 30*time.Minute, GetLookback(&riskv1.Detection_Spec{
		Type: &riskv1.Detection_Spec_Sequence_{Sequence: seq},
	}))

	travel := &riskv1.Detection_Spec_ImpossibleTravel{}
	assert.Equal(t, DefaultMaxSpeedKmh, GetMaxSpeedKmh(travel))
	assert.Equal(t, DefaultMinDistanceKm, GetMinDistanceKm(travel))
	assert.Equal(t, 72058*time.Second, GetTravelLookback(travel))
	assert.Equal(t, 20016*time.Hour/100, GetLookback(&riskv1.Detection_Spec{
		Type: &riskv1.Detection_Spec_ImpossibleTravel_{
			ImpossibleTravel: &riskv1.Detection_Spec_ImpossibleTravel{MaxSpeedKmh: 100},
		},
	}))
}

func TestGetKinds(t *testing.T) {
	spec := newThresholdSpec()
	assert.Equal(t, []riskv1.Event_Kind{
		riskv1.Event_ACCESS, riskv1.Event_AUTHENTICATION, riskv1.Event_AUDIT,
	}, GetKinds(spec))

	spec.Filter = &riskv1.EventFilter{Kinds: []riskv1.Event_Kind{riskv1.Event_AUDIT, riskv1.Event_ACCESS}}
	assert.Equal(t, []riskv1.Event_Kind{riskv1.Event_ACCESS, riskv1.Event_AUDIT}, GetKinds(spec))

	spec.Type = &riskv1.Detection_Spec_ImpossibleTravel_{
		ImpossibleTravel: &riskv1.Detection_Spec_ImpossibleTravel{},
	}
	assert.Empty(t, GetKinds(spec))

	spec.Filter = nil
	assert.Equal(t, []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION}, GetKinds(spec))

	spec.Type = &riskv1.Detection_Spec_Sequence_{
		Sequence: &riskv1.Detection_Spec_Sequence{
			Steps: []*riskv1.Detection_Spec_Sequence_Step{
				{Filter: &riskv1.EventFilter{Kinds: []riskv1.Event_Kind{riskv1.Event_AUDIT}}},
				{Filter: &riskv1.EventFilter{Kinds: []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION}}},
			},
		},
	}
	assert.Equal(t, []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION, riskv1.Event_AUDIT}, GetKinds(spec))
}

func TestValidateSpec(t *testing.T) {
	assert.Nil(t, ValidateSpec(newThresholdSpec()))

	invalids := []func(spec *riskv1.Detection_Spec){
		func(spec *riskv1.Detection_Spec) {
			spec.Severity = riskv1.Severity_SEVERITY_UNSET
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Severity = riskv1.Severity(100)
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Category = riskv1.Detection_Spec_Category(100)
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Interval = &metav1.Duration{Type: &metav1.Duration_Seconds{Seconds: 30}}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Interval = &metav1.Duration{Type: &metav1.Duration_Days{Days: 2}}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Suppression = &metav1.Duration{Type: &metav1.Duration_Days{Days: 8}}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Type = nil
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Filter = &riskv1.EventFilter{Kinds: []riskv1.Event_Kind{riskv1.Event_KIND_UNSET}}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Filter = &riskv1.EventFilter{Countries: []string{"usa"}}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Filter = &riskv1.EventFilter{SourceNetworks: []string{"10.0.0.0/33"}}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Filter = &riskv1.EventFilter{Actions: []string{""}}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Exceptions = []*riskv1.EventFilter{{}}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_USER, riskv1.Event_USER}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.GetThreshold().GroupBy = []riskv1.Event_Field{
				riskv1.Event_USER, riskv1.Event_SERVICE, riskv1.Event_COUNTRY, riskv1.Event_ASN,
			}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.GetThreshold().Conditions = nil
		},
		func(spec *riskv1.Detection_Spec) {
			spec.GetThreshold().Conditions[0].Min = 0
		},
		func(spec *riskv1.Detection_Spec) {
			spec.GetThreshold().Conditions[0].Field = riskv1.Event_SERVICE
		},
		func(spec *riskv1.Detection_Spec) {
			spec.GetThreshold().Conditions[0].Aggregation = riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT
		},
		func(spec *riskv1.Detection_Spec) {
			spec.GetThreshold().Conditions[0].Aggregation = riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT
			spec.GetThreshold().Conditions[0].Field = riskv1.Event_USER
		},
		func(spec *riskv1.Detection_Spec) {
			spec.GetThreshold().Conditions = append(spec.GetThreshold().Conditions,
				&riskv1.Detection_Spec_Threshold_Condition{
					Aggregation: riskv1.Detection_Spec_Threshold_Condition_COUNT,
					Min:         20,
				})
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Suppression = &metav1.Duration{}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Interval = &metav1.Duration{Type: &metav1.Duration_Minutes{Minutes: 4294967295}}
		},
		func(spec *riskv1.Detection_Spec) {
			spec.Suppression = &metav1.Duration{Type: &metav1.Duration_Months{Months: 4294967295}}
		},
	}

	for i, fn := range invalids {
		spec := newThresholdSpec()
		fn(spec)
		assert.NotNil(t, ValidateSpec(spec), "case %d", i)
	}

	{
		spec := newThresholdSpec()
		spec.Filter = &riskv1.EventFilter{
			Countries:      []string{"US"},
			SourceNetworks: []string{"10.0.0.0/8", "2001:db8::1"},
			Actions:        []string{"Delete*"},
		}
		spec.Exceptions = []*riskv1.EventFilter{{Users: []string{"root"}}}
		spec.GetThreshold().Conditions = append(spec.GetThreshold().Conditions,
			&riskv1.Detection_Spec_Threshold_Condition{
				Aggregation: riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT,
				Field:       riskv1.Event_SERVICE,
				Min:         3,
			})
		assert.Nil(t, ValidateSpec(spec))
	}
}

func TestValidateNewValue(t *testing.T) {
	newSpec := func() *riskv1.Detection_Spec {
		return &riskv1.Detection_Spec{
			Severity: riskv1.Severity_LOW,
			Type: &riskv1.Detection_Spec_NewValue_{
				NewValue: &riskv1.Detection_Spec_NewValue{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Fields:  []riskv1.Event_Field{riskv1.Event_COUNTRY},
				},
			},
		}
	}

	assert.Nil(t, ValidateSpec(newSpec()))

	for i, fn := range []func(spec *riskv1.Detection_Spec_NewValue){
		func(spec *riskv1.Detection_Spec_NewValue) {
			spec.Fields = nil
		},
		func(spec *riskv1.Detection_Spec_NewValue) {
			spec.Fields = []riskv1.Event_Field{riskv1.Event_USER}
		},
		func(spec *riskv1.Detection_Spec_NewValue) {
			spec.LearningPeriod = &metav1.Duration{Type: &metav1.Duration_Days{Days: 31}}
		},
		func(spec *riskv1.Detection_Spec_NewValue) {
			spec.LearningPeriod = &metav1.Duration{Type: &metav1.Duration_Hours{Hours: 12}}
		},
		func(spec *riskv1.Detection_Spec_NewValue) {
			spec.LearningPeriod = &metav1.Duration{Type: &metav1.Duration_Days{Days: 2}}
		},
	} {
		spec := newSpec()
		fn(spec.GetNewValue())
		assert.NotNil(t, ValidateSpec(spec), "case %d", i)
	}
}

func TestValidateSequence(t *testing.T) {
	newSpec := func() *riskv1.Detection_Spec {
		return &riskv1.Detection_Spec{
			Severity: riskv1.Severity_HIGH,
			Type: &riskv1.Detection_Spec_Sequence_{
				Sequence: &riskv1.Detection_Spec_Sequence{
					GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
					Steps: []*riskv1.Detection_Spec_Sequence_Step{
						{
							Filter:   &riskv1.EventFilter{Outcomes: []riskv1.Event_Outcome{riskv1.Event_FAILURE}},
							MinCount: 3,
						},
						{
							Filter: &riskv1.EventFilter{Outcomes: []riskv1.Event_Outcome{riskv1.Event_SUCCESS}},
						},
					},
				},
			},
		}
	}

	assert.Nil(t, ValidateSpec(newSpec()))

	for i, fn := range []func(spec *riskv1.Detection_Spec_Sequence){
		func(spec *riskv1.Detection_Spec_Sequence) {
			spec.GroupBy = nil
		},
		func(spec *riskv1.Detection_Spec_Sequence) {
			spec.Steps = spec.Steps[:1]
		},
		func(spec *riskv1.Detection_Spec_Sequence) {
			spec.Steps[1].Filter = nil
		},
		func(spec *riskv1.Detection_Spec_Sequence) {
			spec.Steps[1].Filter = &riskv1.EventFilter{}
		},
		func(spec *riskv1.Detection_Spec_Sequence) {
			spec.Steps[0].MinCount = maxStepMinCount + 1
		},
		func(spec *riskv1.Detection_Spec_Sequence) {
			spec.MaxSpan = &metav1.Duration{Type: &metav1.Duration_Days{Days: 2}}
		},
		func(spec *riskv1.Detection_Spec_Sequence) {
			spec.Steps[1].MinCount = 2
		},
		func(spec *riskv1.Detection_Spec_Sequence) {
			spec.Steps[1].Filter.Kinds = []riskv1.Event_Kind{riskv1.Event_AUDIT}
		},
	} {
		spec := newSpec()
		spec.Filter = &riskv1.EventFilter{Kinds: []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION}}
		fn(spec.GetSequence())
		assert.NotNil(t, ValidateSpec(spec), "case %d", i)
	}

	{
		spec := newSpec()
		spec.GetSequence().Steps[1].MinCount = 1
		assert.Nil(t, ValidateSpec(spec))
	}
}

func TestValidateImpossibleTravel(t *testing.T) {
	newSpec := func(travel *riskv1.Detection_Spec_ImpossibleTravel) *riskv1.Detection_Spec {
		return &riskv1.Detection_Spec{
			Severity: riskv1.Severity_HIGH,
			Type: &riskv1.Detection_Spec_ImpossibleTravel_{
				ImpossibleTravel: travel,
			},
		}
	}

	assert.Nil(t, ValidateSpec(newSpec(&riskv1.Detection_Spec_ImpossibleTravel{})))
	assert.Nil(t, ValidateSpec(newSpec(&riskv1.Detection_Spec_ImpossibleTravel{MaxSpeedKmh: 900, MinDistanceKm: 100})))
	assert.NotNil(t, ValidateSpec(newSpec(&riskv1.Detection_Spec_ImpossibleTravel{MaxSpeedKmh: 50})))
	assert.NotNil(t, ValidateSpec(newSpec(&riskv1.Detection_Spec_ImpossibleTravel{MinDistanceKm: 30000})))

	{
		spec := newSpec(&riskv1.Detection_Spec_ImpossibleTravel{})
		spec.Filter = &riskv1.EventFilter{Kinds: []riskv1.Event_Kind{riskv1.Event_ACCESS}}
		assert.NotNil(t, ValidateSpec(spec))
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

func TestTemplates(t *testing.T) {
	tmpls := GetTemplates()
	assert.NotEmpty(t, tmpls)

	names := map[string]bool{}
	for _, tmpl := range tmpls {
		assert.Nil(t, ValidateSpec(tmpl.Spec), tmpl.Name)
		assert.NotEmpty(t, tmpl.DisplayName)
		assert.NotEmpty(t, tmpl.Description)
		assert.False(t, names[tmpl.Name], tmpl.Name)
		names[tmpl.Name] = true
	}

	tmpls[0].Spec.Severity = riskv1.Severity_LOW
	assert.True(t, pbutils.IsEqual(templates[0], GetTemplates()[0]))
	assert.NotEqual(t, riskv1.Severity_LOW, GetTemplates()[0].Spec.Severity)
}

func TestValidateRiskTarget(t *testing.T) {
	spec := newThresholdSpec()
	spec.RiskTarget = riskv1.Detection_Spec_USER
	assert.Nil(t, ValidateSpec(spec))

	spec.RiskTarget = riskv1.Detection_Spec_SESSION
	assert.NotNil(t, ValidateSpec(spec))

	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SESSION}
	assert.Nil(t, ValidateSpec(spec))

	spec.RiskTarget = riskv1.Detection_Spec_USER
	assert.Nil(t, ValidateSpec(spec))

	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SOURCE_IP}
	assert.NotNil(t, ValidateSpec(spec))

	travel := &riskv1.Detection_Spec{
		Severity: riskv1.Severity_HIGH,
		Type: &riskv1.Detection_Spec_ImpossibleTravel_{
			ImpossibleTravel: &riskv1.Detection_Spec_ImpossibleTravel{},
		},
		RiskTarget: riskv1.Detection_Spec_USER,
	}
	assert.Nil(t, ValidateSpec(travel))
	travel.RiskTarget = riskv1.Detection_Spec_SESSION
	assert.NotNil(t, ValidateSpec(travel))
}
