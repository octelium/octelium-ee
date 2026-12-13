// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"fmt"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func getMeasure(m *match, name string) float64 {
	for _, measure := range m.measures {
		if measure.Name == name {
			return measure.Value
		}
	}

	return -1
}

func getLabel(m *match, name string) string {
	for _, label := range m.labels {
		if label.Name == name {
			return label.Value
		}
	}

	return ""
}

func TestThreshold(t *testing.T) {
	ts := newTestServer(t)

	var aliceIDs []string
	for i := range 5 {
		record := newTestAuth(testBase.Add(time.Duration(i)*time.Second), "alice", riskv1.Event_FAILURE, "203.0.113.7")
		aliceIDs = append(aliceIDs, record.ev.Id)
		ts.insert(t, record)
	}
	ts.insert(t,
		newTestAuth(testBase.Add(10*time.Second), "bob", riskv1.Event_FAILURE, "203.0.113.7"),
		newTestAuth(testBase.Add(11*time.Second), "bob", riskv1.Event_FAILURE, "198.51.100.1"),
		newTestAuth(testBase.Add(12*time.Second), "alice", riskv1.Event_SUCCESS, "203.0.113.7"),
		newTestAuth(testBase.Add(6*time.Minute), "alice", riskv1.Event_FAILURE, "203.0.113.7"),
		newTestAuth(testBase.Add(7*time.Minute), "alice", riskv1.Event_FAILURE, "203.0.113.7"),
		newTestAuth(testBase.Add(-time.Second), "alice", riskv1.Event_FAILURE, "203.0.113.7"),
	)

	spec := newFailureThresholdSpec(3)

	matches := ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, matches, 1)
	m := matches[0]
	assert.Equal(t, testBase, m.triggerAt)
	assert.Equal(t, testBase, m.firstAt)
	assert.Equal(t, testBase.Add(4*time.Second), m.lastAt)
	assert.Equal(t, float64(5), getMeasure(m, "count"))
	assert.Equal(t, "alice", getLabel(m, "user"))
	assert.Equal(t, "uid-alice", m.refs.userUID)
	assert.Equal(t, "alice", m.refs.userName)
	assert.Equal(t, `["uid-alice"]`, m.groupKey)
	assert.Equal(t, aliceIDs, m.evidence)

	matches = ts.evaluate(t, newFailureThresholdSpec(2), testBase, testBase.Add(10*time.Minute))
	assert.Len(t, matches, 3)

	{
		spec := newFailureThresholdSpec(3)
		spec.Exceptions = []*riskv1.EventFilter{{Users: []string{"alice"}}}
		assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)), 0)

		spec.Exceptions = []*riskv1.EventFilter{{Countries: []string{"FR"}}}
		assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)), 1)
	}

	{
		spec := newFailureThresholdSpec(3)
		spec.Filter.SourceNetworks = []string{"198.51.100.0/24"}
		assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)), 0)

		spec.Filter.SourceNetworks = []string{"203.0.113.0/24"}
		assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)), 1)
	}

	{
		spec := newFailureThresholdSpec(2)
		spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SOURCE_IP}
		spec.GetThreshold().Conditions = []*riskv1.Detection_Spec_Threshold_Condition{
			{
				Aggregation: riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT,
				Field:       riskv1.Event_USER,
				Min:         2,
			},
		}

		matches := ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
		require.Len(t, matches, 1)
		assert.Equal(t, "203.0.113.7", matches[0].refs.sourceIP)
		assert.Equal(t, "", matches[0].refs.userUID)
		assert.Equal(t, float64(2), getMeasure(matches[0], "distinct_user"))
		assert.Equal(t, "203.0.113.7", getLabel(matches[0], "sourceIP"))
	}
}

func TestFilters(t *testing.T) {
	ts := newTestServer(t)

	_, err := ts.srv.db.Exec(`INSERT INTO dim_user (uid, name, type, groups) VALUES
	('uid-alice', 'alice', $1, ['admins', 'dev']), ('uid-bob', 'bob', $2, [])`,
		int32(corev1.User_Spec_HUMAN), int32(corev1.User_Spec_WORKLOAD))
	require.Nil(t, err)

	deleteUser := newTestEvent(riskv1.Event_AUDIT, testBase, "alice", riskv1.Event_SUCCESS)
	deleteUser.ev.Action = "DeleteUser"
	createUser := newTestEvent(riskv1.Event_AUDIT, testBase, "bob", riskv1.Event_SUCCESS)
	createUser.ev.Action = "CreateUser"

	llm := newTestEvent(riskv1.Event_ACCESS, testBase, "bob", riskv1.Event_ALLOWED)
	llm.ev.Mode = corev1.Service_Spec_LLM
	llm.ev.Flags = []riskv1.Event_Flag{riskv1.Event_GUARDRAIL_DENIED, riskv1.Event_CONTENT_FILTERED}
	llm.ev.ServiceRef = testRef("llm.default")
	llm.ev.NamespaceRef = testRef("default")
	llm.ev.Target = "gpt-x"

	ts.insert(t, deleteUser, createUser, llm)

	newSpec := func(filter *riskv1.EventFilter) *riskv1.Detection_Spec {
		spec := newFailureThresholdSpec(1)
		spec.Filter = filter
		return spec
	}

	count := func(filter *riskv1.EventFilter) int {
		return len(ts.evaluate(t, newSpec(filter), testBase, testBase.Add(5*time.Minute)))
	}

	assert.Equal(t, 2, count(nil))
	assert.Equal(t, 1, count(&riskv1.EventFilter{Actions: []string{"Delete*"}}))
	assert.Equal(t, 1, count(&riskv1.EventFilter{Actions: []string{"Create?ser"}}))
	assert.Equal(t, 1, count(&riskv1.EventFilter{Groups: []string{"admins"}}))
	assert.Equal(t, 0, count(&riskv1.EventFilter{Groups: []string{"ops"}}))
	assert.Equal(t, 1, count(&riskv1.EventFilter{UserTypes: []corev1.User_Spec_Type{corev1.User_Spec_WORKLOAD}}))
	assert.Equal(t, 1, count(&riskv1.EventFilter{Modes: []corev1.Service_Spec_Mode{corev1.Service_Spec_LLM}}))
	assert.Equal(t, 1, count(&riskv1.EventFilter{Flags: []riskv1.Event_Flag{riskv1.Event_TOOL_ERROR, riskv1.Event_CONTENT_FILTERED}}))
	assert.Equal(t, 0, count(&riskv1.EventFilter{Flags: []riskv1.Event_Flag{riskv1.Event_TOOL_ERROR}}))
	assert.Equal(t, 1, count(&riskv1.EventFilter{Services: []string{"llm.default"}}))
	assert.Equal(t, 1, count(&riskv1.EventFilter{Namespaces: []string{"default"}}))
	assert.Equal(t, 1, count(&riskv1.EventFilter{Targets: []string{"gpt-*"}}))
	assert.Equal(t, 1, count(&riskv1.EventFilter{Users: []string{"alice"}, Kinds: []riskv1.Event_Kind{riskv1.Event_AUDIT}}))
	assert.Equal(t, 0, count(&riskv1.EventFilter{Users: []string{"alice"}, Kinds: []riskv1.Event_Kind{riskv1.Event_ACCESS}}))
}

func newNewCountrySpec() *riskv1.Detection_Spec {
	return &riskv1.Detection_Spec{
		Severity: riskv1.Severity_MEDIUM,
		Interval: minutes(10),
		Filter: &riskv1.EventFilter{
			Kinds:    []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION},
			Outcomes: []riskv1.Event_Outcome{riskv1.Event_SUCCESS},
		},
		Type: &riskv1.Detection_Spec_NewValue_{
			NewValue: &riskv1.Detection_Spec_NewValue{
				GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
				Fields:  []riskv1.Event_Field{riskv1.Event_COUNTRY},
			},
		},
	}
}

func TestNewValue(t *testing.T) {
	ts := newTestServer(t)

	for _, day := range []int{5, 4, 3} {
		ts.insert(t, newTestLocatedAuth(testBase.Add(-time.Duration(day)*24*time.Hour), "alice", "FR", 48.85, 2.35))
	}
	ts.insert(t,
		newTestLocatedAuth(testBase.Add(-2*24*time.Hour), "bob", "FR", 48.85, 2.35),
		newTestLocatedAuth(testBase.Add(-20*24*time.Hour), "alice", "DE", 52.5, 13.4),
		newTestLocatedAuth(testBase.Add(time.Minute), "alice", "FR", 48.85, 2.35),
		newTestLocatedAuth(testBase.Add(5*time.Minute), "bob", "US", 40.7, -74),
	)

	firstUS := newTestLocatedAuth(testBase.Add(2*time.Minute), "alice", "US", 40.7, -74)
	ts.insert(t, firstUS, newTestLocatedAuth(testBase.Add(3*time.Minute), "alice", "US", 40.7, -74))

	spec := newNewCountrySpec()

	matches := ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, matches, 1)
	m := matches[0]
	assert.Equal(t, firstUS.ev.Id, m.evidence[0])
	assert.Equal(t, testBase.Add(2*time.Minute), m.triggerAt)
	assert.Equal(t, "US", getLabel(m, "country"))
	assert.Equal(t, "alice", getLabel(m, "user"))
	assert.Equal(t, "uid-alice", m.refs.userUID)
	assert.Equal(t, "203.0.113.1", m.refs.sourceIP)
	assert.Equal(t, float64(2), getMeasure(m, "count"))

	ts.insert(t, newTestLocatedAuth(testBase.Add(11*time.Minute), "alice", "US", 40.7, -74))
	assert.Len(t, ts.evaluate(t, spec, testBase.Add(10*time.Minute), testBase.Add(20*time.Minute)), 0)

	ts.insert(t, newTestLocatedAuth(testBase.Add(12*time.Minute), "alice", "DE", 52.5, 13.4))
	assert.Len(t, ts.evaluate(t, spec, testBase.Add(10*time.Minute), testBase.Add(20*time.Minute)), 1)

	spec.GetNewValue().LearningPeriod = &metav1.Duration{Type: &metav1.Duration_Days{Days: 30}}
	assert.Len(t, ts.evaluate(t, spec, testBase.Add(10*time.Minute), testBase.Add(20*time.Minute)), 0)

	spec = newNewCountrySpec()
	spec.GetNewValue().GroupBy = nil
	matches = ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, matches, 1)
	assert.Equal(t, "US", getLabel(matches[0], "country"))
}

func newBruteForceSpec() *riskv1.Detection_Spec {
	return &riskv1.Detection_Spec{
		Severity: riskv1.Severity_HIGH,
		Interval: minutes(5),
		Type: &riskv1.Detection_Spec_Sequence_{
			Sequence: &riskv1.Detection_Spec_Sequence{
				GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
				Steps: []*riskv1.Detection_Spec_Sequence_Step{
					{
						Filter: &riskv1.EventFilter{
							Kinds:    []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION},
							Outcomes: []riskv1.Event_Outcome{riskv1.Event_FAILURE},
						},
						MinCount: 3,
					},
					{
						Filter: &riskv1.EventFilter{
							Kinds:    []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION},
							Outcomes: []riskv1.Event_Outcome{riskv1.Event_SUCCESS},
						},
					},
				},
				MaxSpan: minutes(30),
			},
		},
	}
}

func TestSequence(t *testing.T) {
	ts := newTestServer(t)

	var aliceFailures []string
	for _, offset := range []time.Duration{-20, -15, -10} {
		record := newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, "203.0.113.7")
		aliceFailures = append(aliceFailures, record.ev.Id)
		ts.insert(t, record)
	}
	aliceSuccess := newTestAuth(testBase.Add(2*time.Minute), "alice", riskv1.Event_SUCCESS, "203.0.113.8")
	ts.insert(t, aliceSuccess)

	for _, offset := range []time.Duration{-20, -15} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "bob", riskv1.Event_FAILURE, ""))
	}
	ts.insert(t, newTestAuth(testBase.Add(time.Minute), "bob", riskv1.Event_SUCCESS, ""))

	ts.insert(t, newTestAuth(testBase.Add(time.Minute), "carol", riskv1.Event_SUCCESS, ""))
	for _, offset := range []time.Duration{2, 3, 4} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "carol", riskv1.Event_FAILURE, ""))
	}

	for _, offset := range []time.Duration{-90, -80, -70} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "dave", riskv1.Event_FAILURE, ""))
	}
	ts.insert(t, newTestAuth(testBase.Add(time.Minute), "dave", riskv1.Event_SUCCESS, ""))

	spec := newBruteForceSpec()

	matches := ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute))
	require.Len(t, matches, 1)
	m := matches[0]
	assert.Equal(t, aliceSuccess.ev.Id, m.occurrence)
	assert.Equal(t, testBase.Add(2*time.Minute), m.triggerAt)
	assert.Equal(t, testBase.Add(-20*time.Minute), m.firstAt)
	assert.Equal(t, "uid-alice", m.refs.userUID)
	assert.Equal(t, "203.0.113.8", m.refs.sourceIP)
	assert.Equal(t, float64(3), getMeasure(m, "first_step_count"))
	assert.Equal(t, aliceSuccess.ev.Id, m.evidence[0])
	assert.Equal(t, aliceFailures, m.evidence[1:])

	assert.Len(t, ts.evaluate(t, spec, testBase.Add(5*time.Minute), testBase.Add(10*time.Minute)), 0)

	spec.GetSequence().Steps[0].MinCount = 4
	assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute)), 0)
}

func TestImpossibleTravel(t *testing.T) {
	ts := newTestServer(t)

	paris := func(ts time.Time, user string) *eventRecord {
		return newTestLocatedAuth(ts, user, "FR", 48.8566, 2.3522)
	}

	aliceTokyo := newTestLocatedAuth(testBase.Add(time.Hour), "alice", "JP", 35.6762, 139.6503)
	alicePrev := paris(testBase.Add(-time.Hour), "alice")

	ts.insert(t,
		alicePrev, aliceTokyo,
		paris(testBase.Add(-time.Hour), "bob"),
		newTestLocatedAuth(testBase.Add(4*time.Hour), "bob", "GB", 51.5074, -0.1278),
		paris(testBase.Add(-5*time.Hour), "carol"),
		newTestLocatedAuth(testBase.Add(5*time.Hour), "carol", "US", 40.7128, -74.006),
		paris(testBase.Add(-30*time.Hour), "dave"),
		newTestLocatedAuth(testBase.Add(time.Hour), "dave", "JP", 35.6762, 139.6503),
	)

	spec := &riskv1.Detection_Spec{
		Severity: riskv1.Severity_HIGH,
		Interval: minutes(60),
		Type: &riskv1.Detection_Spec_ImpossibleTravel_{
			ImpossibleTravel: &riskv1.Detection_Spec_ImpossibleTravel{},
		},
	}

	matches := ts.evaluate(t, spec, testBase, testBase.Add(6*time.Hour))
	require.Len(t, matches, 1)
	m := matches[0]
	assert.Equal(t, aliceTokyo.ev.Id, m.occurrence)
	assert.Equal(t, []string{aliceTokyo.ev.Id, alicePrev.ev.Id}, m.evidence)
	assert.Equal(t, "FR", getLabel(m, "fromCountry"))
	assert.Equal(t, "JP", getLabel(m, "toCountry"))
	assert.InDelta(t, 9700, getMeasure(m, "distance_km"), 100)
	assert.Equal(t, float64(7200), getMeasure(m, "elapsed_seconds"))
	assert.InDelta(t, 4850, getMeasure(m, "speed_kmh"), 100)

	spec.GetImpossibleTravel().MaxSpeedKmh = 5000
	assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(6*time.Hour)), 0)

	spec.GetImpossibleTravel().MaxSpeedKmh = 500
	assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(6*time.Hour)), 2)

	spec.GetImpossibleTravel().MinDistanceKm = 9000
	assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(6*time.Hour)), 1)

	erinTokyo := newTestLocatedAuth(testBase.Add(time.Hour), "erin", "JP", 35.6762, 139.6503)
	erinTokyo.coordinates.AccuracyRadius = 9500
	ts.insert(t, paris(testBase, "erin"), erinTokyo)

	spec.GetImpossibleTravel().MinDistanceKm = 0
	spec.GetImpossibleTravel().MaxSpeedKmh = 0
	matches = ts.evaluate(t, spec, testBase, testBase.Add(6*time.Hour))
	require.Len(t, matches, 1)
	assert.Equal(t, aliceTokyo.ev.Id, matches[0].occurrence)
}

func TestNewValueCatchUpMatchesSplitRuns(t *testing.T) {
	ts := newTestServer(t)
	lo := testBase
	mid := lo.Add(10 * time.Minute)
	hi := mid.Add(10 * time.Minute)
	ts.insert(t,
		newTestLocatedAuth(lo.Add(-48*time.Hour), "alice", "US", 40, -74),
		newTestLocatedAuth(lo.Add(-24*time.Hour), "alice", "US", 40, -74),
		newTestLocatedAuth(lo.Add(time.Minute), "alice", "US", 40, -74),
		newTestLocatedAuth(mid.Add(time.Minute), "alice", "DE", 52, 13),
	)

	spec := newNewCountrySpec()
	whole := ts.evaluate(t, spec, lo, hi)
	split := append(ts.evaluate(t, spec, lo, mid), ts.evaluate(t, spec, mid, hi)...)
	require.Len(t, split, 1)
	require.Equal(t, split, whole)
	assert.Equal(t, "DE", getLabel(whole[0], "country"))

	ts.insert(t,
		newTestLocatedAuth(lo.Add(-72*time.Hour), "bob", "US", 40, -74),
		newTestLocatedAuth(lo.Add(-48*time.Hour), "bob", "US", 40, -74),
		newTestLocatedAuth(lo.Add(-24*time.Hour), "bob", "US", 40, -74),
		newTestLocatedAuth(lo.Add(2*time.Minute), "bob", "CA", 45, -75),
		newTestLocatedAuth(mid.Add(2*time.Minute), "bob", "CA", 45, -75),
	)

	whole = ts.evaluate(t, spec, lo, hi)
	split = append(ts.evaluate(t, spec, lo, mid), ts.evaluate(t, spec, mid, hi)...)
	require.Len(t, whole, 2)
	require.Equal(t, split, whole)

	for _, m := range whole {
		if m.refs.userName == "bob" {
			assert.Equal(t, float64(1), getMeasure(m, "count"))
			assert.Equal(t, lo.Add(2*time.Minute), m.lastAt)
		}
	}
}

func TestSequenceReset(t *testing.T) {
	ts := newTestServer(t)

	for _, offset := range []time.Duration{1, 2, 3} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}
	first := newTestAuth(testBase.Add(4*time.Minute), "alice", riskv1.Event_SUCCESS, "")
	ts.insert(t, first, newTestAuth(testBase.Add(5*time.Minute), "alice", riskv1.Event_SUCCESS, ""))

	ts.insert(t, newTestAuth(testBase.Add(-time.Minute), "bob", riskv1.Event_SUCCESS, ""))
	for _, offset := range []time.Duration{1, 2} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "bob", riskv1.Event_FAILURE, ""))
	}
	ts.insert(t, newTestAuth(testBase.Add(3*time.Minute), "bob", riskv1.Event_SUCCESS, ""))

	spec := newBruteForceSpec()

	matches := ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, matches, 1)
	assert.Equal(t, first.ev.Id, matches[0].occurrence)
	assert.Equal(t, float64(3), getMeasure(matches[0], "first_step_count"))

	assert.Len(t, ts.evaluate(t, spec, testBase.Add(5*time.Minute), testBase.Add(10*time.Minute)), 0)

	spec.GetSequence().Steps[0].MinCount = 2
	matches = ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, matches, 2)
	assert.Equal(t, "uid-bob", matches[0].refs.userUID)
	assert.Equal(t, float64(2), getMeasure(matches[0], "first_step_count"))
}

func TestDeterministicRefs(t *testing.T) {
	ts := newTestServer(t)

	for _, day := range []int{3, 2, 1} {
		ts.insert(t, newTestLocatedAuth(testBase.Add(-time.Duration(day)*24*time.Hour), "alice", "US", 40, -74))
	}

	first := newTestLocatedAuth(testBase.Add(2*time.Minute), "alice", "CA", 45, -75)
	later := newTestLocatedAuth(testBase.Add(4*time.Minute), "alice", "CA", 45, -75)
	later.ev.SessionRef = testRef("later")
	ts.insert(t, later, first)

	matches := ts.evaluate(t, newNewCountrySpec(), testBase, testBase.Add(10*time.Minute))
	require.Len(t, matches, 1)
	assert.Equal(t, []string{first.ev.Id}, matches[0].evidence)
	assert.Equal(t, "", matches[0].refs.sessionUID)

	spec := newFailureThresholdSpec(2)
	spec.Filter.Outcomes = nil
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_COUNTRY}
	matches = ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, matches, 1)
	assert.Equal(t, []string{first.ev.Id, later.ev.Id}, matches[0].evidence)
	assert.Equal(t, "", matches[0].refs.sessionUID)
}

func TestImpossibleTravelSpeed(t *testing.T) {
	ts := newTestServer(t)

	from := newTestLocatedAuth(testBase.Add(-30*time.Hour), "alice", "US", 40, -74)
	to := newTestLocatedAuth(testBase.Add(time.Minute), "alice", "FR", 49, 2)
	same := newTestLocatedAuth(testBase.Add(time.Minute), "bob", "US", 40, -74)
	sameTo := newTestLocatedAuth(testBase.Add(time.Minute), "bob", "FR", 49, 2)
	ts.insert(t, from, to, same, sameTo)

	spec := &riskv1.Detection_Spec{
		Severity: riskv1.Severity_HIGH,
		Interval: minutes(60),
		Type: &riskv1.Detection_Spec_ImpossibleTravel_{
			ImpossibleTravel: &riskv1.Detection_Spec_ImpossibleTravel{
				MaxSpeedKmh: 100,
			},
		},
	}

	matches := ts.evaluate(t, spec, testBase, testBase.Add(time.Hour))
	require.Len(t, matches, 2)

	byUser := make(map[string]*match)
	for _, m := range matches {
		byUser[m.refs.userName] = m
	}

	assert.Equal(t, to.ev.Id, byUser["alice"].occurrence)
	assert.InDelta(t, 5854, getMeasure(byUser["alice"], "distance_km"), 50)
	assert.InDelta(t, 195, getMeasure(byUser["alice"], "speed_kmh"), 5)

	assert.Equal(t, float64(0), getMeasure(byUser["bob"], "elapsed_seconds"))
	assert.Equal(t, float64(-1), getMeasure(byUser["bob"], "speed_kmh"))

	spec.GetImpossibleTravel().MaxSpeedKmh = 0
	matches = ts.evaluate(t, spec, testBase, testBase.Add(time.Hour))
	require.Len(t, matches, 1)
	assert.Equal(t, "bob", matches[0].refs.userName)

	ts.insert(t,
		newTestLocatedAuth(testBase.Add(2*time.Minute), "carol", "XX", 0, 0),
		newTestLocatedAuth(testBase.Add(3*time.Minute), "carol", "YY", 0, 180),
	)
	matches = ts.evaluate(t, spec, testBase, testBase.Add(time.Hour))
	require.Len(t, matches, 2)
}

func TestSourceNetworkFamilies(t *testing.T) {
	ts := newTestServer(t)

	ts.insert(t,
		newTestAuth(testBase, "alice", riskv1.Event_FAILURE, "192.0.2.1"),
		newTestAuth(testBase.Add(5*time.Minute), "alice", riskv1.Event_FAILURE, "192.0.2.1"),
		newTestAuth(testBase.Add(time.Minute), "bob", riskv1.Event_FAILURE, "2001:db8::1"),
	)

	count := func(networks ...string) int {
		spec := newFailureThresholdSpec(1)
		spec.Filter.SourceNetworks = networks
		return len(ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)))
	}

	assert.Equal(t, 1, count("::/0"))
	assert.Equal(t, 2, count("0.0.0.0/0"))
	assert.Equal(t, 2, count("::ffff:192.0.2.0/120"))
	assert.Equal(t, 3, count("::/0", "0.0.0.0/0"))
}

func TestDistinctCountEvidence(t *testing.T) {
	ts := newTestServer(t)

	var first []string
	for i := range 3 {
		service := fmt.Sprintf("svc-%d.default", i)
		for j := range 25 {
			record := newTestEvent(riskv1.Event_ACCESS, testBase.Add(time.Duration(i*25+j)*time.Second), "alice", riskv1.Event_DENIED)
			record.ev.ServiceRef = testRef(service)
			if j == 0 {
				first = append(first, record.ev.Id)
			}
			ts.insert(t, record)
		}
	}

	spec := &riskv1.Detection_Spec{
		Severity: riskv1.Severity_MEDIUM,
		Interval: minutes(5),
		Filter: &riskv1.EventFilter{
			Kinds: []riskv1.Event_Kind{riskv1.Event_ACCESS},
		},
		Type: &riskv1.Detection_Spec_Threshold_{
			Threshold: &riskv1.Detection_Spec_Threshold{
				GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
				Conditions: []*riskv1.Detection_Spec_Threshold_Condition{
					{
						Aggregation: riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT,
						Field:       riskv1.Event_SERVICE,
						Min:         3,
					},
				},
			},
		},
	}

	matches := ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute))
	require.Len(t, matches, 1)
	assert.Len(t, matches[0].evidence, maxEvidence)
	assert.Equal(t, first, matches[0].evidence[:3])
	assert.Equal(t, float64(3), getMeasure(matches[0], "distinct_service"))
}

func TestThresholdSessionOwner(t *testing.T) {
	ts := newTestServer(t)

	for i := range 3 {
		record := newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, "")
		record.ev.SessionRef = testRef("sess-1")
		ts.insert(t, record)
	}

	spec := newFailureThresholdSpec(3)
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SESSION}

	matches := ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute))
	require.Len(t, matches, 1)
	assert.Equal(t, "uid-sess-1", matches[0].refs.sessionUID)
	assert.Equal(t, "uid-alice", matches[0].refs.userUID)
	assert.Equal(t, "alice", matches[0].refs.userName)

	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SOURCE_IP}
	ts.insert(t, newTestAuth(testBase, "bob", riskv1.Event_FAILURE, "198.51.100.1"))
	for _, m := range ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute)) {
		assert.Equal(t, "", m.refs.userUID)
	}
}

func TestDistinctCountNullEvidence(t *testing.T) {
	ts := newTestServer(t)

	ts.insert(t, newTestAuth(testBase, "alice", riskv1.Event_FAILURE, ""))
	ips := make(map[string]string)
	for i := range 20 {
		record := newTestAuth(testBase.Add(time.Duration(i+1)*time.Second), "alice", riskv1.Event_FAILURE,
			fmt.Sprintf("198.51.100.%d", i+1))
		ips[record.ev.Id] = record.ev.SourceIP
		ts.insert(t, record)
	}

	spec := newFailureThresholdSpec(1)
	spec.GetThreshold().Conditions = []*riskv1.Detection_Spec_Threshold_Condition{
		{
			Aggregation: riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT,
			Field:       riskv1.Event_SOURCE_IP,
			Min:         20,
		},
	}

	matches := ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute))
	require.Len(t, matches, 1)
	assert.Equal(t, float64(20), getMeasure(matches[0], "distinct_sourceIP"))
	require.Len(t, matches[0].evidence, maxEvidence)

	seen := make(map[string]bool)
	for _, id := range matches[0].evidence {
		require.Contains(t, ips, id)
		seen[ips[id]] = true
	}
	assert.Len(t, seen, 20)
}
