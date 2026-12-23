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
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
		newTestAuth(testBase.Add(-time.Hour), "alice", riskv1.Event_FAILURE, "203.0.113.7"),
	)

	spec := newFailureThresholdSpec(3)

	detections := ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, detections, 1)
	det := detections[0]
	assert.Equal(t, testBase.Add(2*time.Second), det.Status.FirstMatchAt.AsTime())
	assert.Equal(t, testBase.Add(4*time.Second), det.Status.LastMatchAt.AsTime())
	assert.Equal(t, testBase, det.Status.GetThreshold().WindowStartAt.AsTime())
	assert.Equal(t, uint32(3), det.Status.MatchCount)
	assert.Equal(t, uint32(5), det.Status.GetThreshold().Count)
	assert.Equal(t, "alice", getGroupBy(det, riskv1.Event_USER))
	assert.Equal(t, "uid-alice", det.Status.UserRef.Uid)
	assert.Equal(t, "alice", det.Status.UserRef.Name)
	assert.Equal(t, aliceIDs, ts.getEventIDs(det))

	matches := ts.getMatches(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, matches, 3)
	assert.Equal(t, testBase.Add(2*time.Second), matches[0].at)
	assert.Equal(t, `["uid-alice"]`, matches[0].groupKey)

	detections = ts.evaluate(t, newFailureThresholdSpec(2), testBase, testBase.Add(10*time.Minute))
	assert.Len(t, detections, 2)

	{
		spec := newFailureThresholdSpec(2)
		spec.MergePeriod = minutes(5)
		assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)), 3)
	}

	{
		spec := newFailureThresholdSpec(3)
		filter := spec.Condition
		spec.Condition = allOf(filter, notOf(userOf("alice")))
		assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)), 0)

		spec.Condition = allOf(filter, notOf(allOf(userOf("alice"), &riskv1.DetectionRule_Spec_Condition{
			Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{
				CreatedAt: &riskv1.DetectionRule_Spec_Condition_TimeRange{To: pbutils.Timestamp(testBase.Add(2 * time.Second))},
			},
		})))
		detections := ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
		require.Len(t, detections, 1)
		assert.Equal(t, aliceIDs[2:], ts.getEventIDs(detections[0]))

		spec.Condition = allOf(filter, notOf(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Country{Country: "FR"}}))
		assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)), 1)
	}

	{
		spec := newFailureThresholdSpec(3)
		spec.Condition = allOf(newAuthFilter(riskv1.Event_FAILURE), networkOf("198.51.100.0/24"))
		assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)), 0)

		spec.Condition = allOf(newAuthFilter(riskv1.Event_FAILURE), networkOf("203.0.113.0/24"))
		assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)), 1)
	}

	{
		spec := newFailureThresholdSpec(2)
		spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SOURCE_IP}
		spec.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
			{
				Field: riskv1.Event_USER,
				Min:   2,
			},
		}

		detections := ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
		require.Len(t, detections, 1)
		assert.Equal(t, "203.0.113.7", getGroupBy(detections[0], riskv1.Event_SOURCE_IP))
		assert.Nil(t, detections[0].Status.UserRef)
		require.Len(t, detections[0].Status.GetThreshold().DistinctCounts, 1)
		assert.Equal(t, uint32(2), detections[0].Status.GetThreshold().DistinctCounts[0].Count)
		assert.Equal(t, riskv1.Event_USER, detections[0].Status.GetThreshold().DistinctCounts[0].Field)
		assert.Equal(t, "203.0.113.7", getGroupBy(detections[0], riskv1.Event_SOURCE_IP))
	}
}

func TestThresholdSlidingWindow(t *testing.T) {
	ts := newTestServer(t)

	boundary := testBase.Add(5 * time.Minute)
	for i := range 10 {
		ts.insert(t, newTestAuth(boundary.Add(time.Duration(i-5)*time.Second), "alice", riskv1.Event_FAILURE, ""))
	}
	ts.insert(t,
		newTestAuth(testBase, "bob", riskv1.Event_FAILURE, ""),
		newTestAuth(testBase.Add(5*time.Minute), "bob", riskv1.Event_FAILURE, ""),
		newTestAuth(testBase, "carol", riskv1.Event_FAILURE, ""),
		newTestAuth(testBase.Add(5*time.Minute-time.Microsecond), "carol", riskv1.Event_FAILURE, ""),
	)

	detections := ts.evaluate(t, newFailureThresholdSpec(10), testBase, testBase.Add(10*time.Minute))
	require.Len(t, detections, 1)
	assert.Equal(t, uint32(10), detections[0].Status.GetThreshold().Count)

	var users []string
	for _, det := range ts.evaluate(t, newFailureThresholdSpec(2), testBase, testBase.Add(10*time.Minute)) {
		users = append(users, det.Status.UserRef.Name)
	}
	assert.ElementsMatch(t, []string{"alice", "carol"}, users)
}

func TestFilters(t *testing.T) {
	ts := newTestServer(t)

	_, err := ts.srv.db.Exec(`INSERT INTO dim_user (uid, name, type, groups) VALUES
	('uid-alice', 'alice', $1, ['admins', 'dev']), ('uid-bob', 'bob', $2, [])`,
		int32(corev1.User_Spec_HUMAN), int32(corev1.User_Spec_WORKLOAD))
	require.Nil(t, err)

	deleteUser := newTestEvent(riskv1.Event_AUDIT, testBase, "alice", riskv1.Event_SUCCESS)
	deleteUser.ev.Reason = "octelium.api.main.core.v1.MainService/DeleteUser"
	createUser := newTestEvent(riskv1.Event_AUDIT, testBase.Add(time.Minute), "bob", riskv1.Event_SUCCESS)
	createUser.ev.Reason = "octelium.api.main.core.v1.MainService/CreateUser"

	code := int32(503)
	llm := newTestEvent(riskv1.Event_ACCESS, testBase, "bob", riskv1.Event_ALLOWED)
	llm.ev.Mode = corev1.Service_Spec_LLM
	llm.ev.Flags = []riskv1.Event_Flag{riskv1.Event_GUARDRAIL_DENIED, riskv1.Event_CONTENT_FILTERED}
	llm.ev.ServiceRef = testRef("llm.default")
	llm.ev.NamespaceRef = testRef("default")
	llm.ev.Reason = "gpt-x"
	llm.ev.Code = &code

	ts.insert(t, deleteUser, createUser, llm)

	count := func(filter *riskv1.DetectionRule_Spec_Condition) int {
		spec := newFailureThresholdSpec(1)
		spec.Condition = filter
		return len(ts.getMatches(t, spec, testBase, testBase.Add(5*time.Minute)))
	}

	access := func(filter *riskv1.DetectionRule_Spec_Condition) int {
		return count(allOf(kindOf(riskv1.Event_ACCESS), filter))
	}

	exact := func(arg string) *riskv1.DetectionRule_Spec_Condition_StringMatch {
		return &riskv1.DetectionRule_Spec_Condition_StringMatch{Type: &riskv1.DetectionRule_Spec_Condition_StringMatch_Exact{Exact: arg}}
	}

	assert.Equal(t, 3, count(nil))
	assert.Equal(t, 2, count(kindOf(riskv1.Event_AUDIT)))
	assert.Equal(t, 1, count(notOf(kindOf(riskv1.Event_AUDIT))))
	assert.Equal(t, 1, count(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Reason{
		Reason: &riskv1.DetectionRule_Spec_Condition_StringMatch{Type: &riskv1.DetectionRule_Spec_Condition_StringMatch_Suffix{Suffix: "/DeleteUser"}},
	}}))
	assert.Equal(t, 2, count(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Reason{
		Reason: &riskv1.DetectionRule_Spec_Condition_StringMatch{Type: &riskv1.DetectionRule_Spec_Condition_StringMatch_Contains{Contains: ".core.v1."}},
	}}))
	assert.Equal(t, 0, count(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Reason{
		Reason: &riskv1.DetectionRule_Spec_Condition_StringMatch{Type: &riskv1.DetectionRule_Spec_Condition_StringMatch_Contains{Contains: "%"}},
	}}))
	createdAt := func(from, to time.Time) *riskv1.DetectionRule_Spec_Condition {
		ret := &riskv1.DetectionRule_Spec_Condition_TimeRange{}
		if !from.IsZero() {
			ret.From = pbutils.Timestamp(from)
		}
		if !to.IsZero() {
			ret.To = pbutils.Timestamp(to)
		}
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{CreatedAt: ret}}
	}
	assert.Equal(t, 3, count(createdAt(testBase, time.Time{})))
	assert.Equal(t, 1, count(createdAt(testBase.Add(time.Second), time.Time{})))
	assert.Equal(t, 2, count(createdAt(time.Time{}, testBase.Add(time.Minute))))
	assert.Equal(t, 0, count(createdAt(time.Time{}, testBase)))
	assert.Equal(t, 1, count(createdAt(testBase.Add(time.Minute), testBase.Add(2*time.Minute))))
	assert.Equal(t, 2, count(notOf(createdAt(testBase.Add(time.Minute), time.Time{}))))
	assert.Equal(t, 1, count(groupOf("admins")))
	assert.Equal(t, 0, count(groupOf("ops")))
	assert.Equal(t, 2, count(notOf(groupOf("admins"))))
	assert.Equal(t, 2, count(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_UserType{UserType: corev1.User_Spec_WORKLOAD}}))
	assert.Equal(t, 1, access(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Mode{Mode: corev1.Service_Spec_LLM}}))
	assert.Equal(t, 1, access(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Flag{Flag: riskv1.Event_CONTENT_FILTERED}}))
	assert.Equal(t, 0, access(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Flag{Flag: riskv1.Event_TOOL_ERROR}}))
	assert.Equal(t, 1, access(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_ServiceRef{ServiceRef: testRef("llm.default")}}))
	assert.Equal(t, 1, access(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_NamespaceRef{NamespaceRef: testRef("default")}}))
	assert.Equal(t, 1, access(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Reason{Reason: exact("gpt-x")}}))
	assert.Equal(t, 1, access(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Code{
		Code: &riskv1.DetectionRule_Spec_Condition_CodeRange{Min: 500, Max: 599},
	}}))
	assert.Equal(t, 0, access(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Code{
		Code: &riskv1.DetectionRule_Spec_Condition_CodeRange{Min: 200, Max: 299},
	}}))
	assert.Equal(t, 1, count(allOf(userOf("alice"), kindOf(riskv1.Event_AUDIT))))
	assert.Equal(t, 3, count(anyOf(userOf("alice"), userOf("bob"))))

	{
		b := &builder{}
		cond, err := b.filter(anyOf(userOf("alice"), userOf("bob"), groupOf("admins")))
		require.Nil(t, err)
		assert.Equal(t, "(u.p0 OR e.user_uid IN ($2, $3))", cond)

		_, err = b.filter(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_UserRef{
			UserRef: &metav1.ObjectReference{Name: "alice"},
		}})
		assert.NotNil(t, err)
		_, err = b.filter(anyOf(&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_UserRef{
			UserRef: &metav1.ObjectReference{Name: "alice"},
		}}))
		assert.NotNil(t, err)
		_, err = b.filter(&riskv1.DetectionRule_Spec_Condition{})
		assert.NotNil(t, err)
	}
}

func newNewCountrySpec() *riskv1.DetectionRule_Spec {
	return &riskv1.DetectionRule_Spec{
		Severity:  riskv1.Severity_MEDIUM,
		Condition: newAuthFilter(riskv1.Event_SUCCESS),
		Type: &riskv1.DetectionRule_Spec_NewValue_{
			NewValue: &riskv1.DetectionRule_Spec_NewValue{
				GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
				Fields:  []riskv1.Event_Field{riskv1.Event_COUNTRY},
			},
		},
	}
}

func getNewValues(det *riskv1.Detection) []string {
	var ret []string
	for _, item := range det.Status.GetNewValue().GetValues() {
		for _, field := range item.Fields {
			ret = append(ret, field.Value)
		}
	}

	return ret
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

	detections := ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, detections, 1)
	det := detections[0]
	assert.Equal(t, []string{firstUS.ev.Id}, ts.getEventIDs(det))
	assert.Equal(t, testBase.Add(2*time.Minute), det.Status.FirstMatchAt.AsTime())
	assert.Equal(t, []string{"US"}, getNewValues(det))
	assert.Equal(t, "alice", getGroupBy(det, riskv1.Event_USER))
	assert.Equal(t, "uid-alice", det.Status.UserRef.Uid)

	ts.insert(t, newTestLocatedAuth(testBase.Add(11*time.Minute), "alice", "US", 40.7, -74))
	assert.Len(t, ts.evaluate(t, spec, testBase.Add(10*time.Minute), testBase.Add(20*time.Minute)), 0)

	ts.insert(t, newTestLocatedAuth(testBase.Add(12*time.Minute), "alice", "DE", 52.5, 13.4))
	assert.Len(t, ts.evaluate(t, spec, testBase.Add(10*time.Minute), testBase.Add(20*time.Minute)), 1)

	detections = ts.evaluate(t, spec, testBase, testBase.Add(20*time.Minute))
	require.Len(t, detections, 1)
	assert.Equal(t, []string{"US", "DE"}, getNewValues(detections[0]))
	assert.Len(t, ts.getEventIDs(detections[0]), 2)

	spec.GetNewValue().LearningPeriod = &metav1.Duration{Type: &metav1.Duration_Days{Days: 30}}
	assert.Len(t, ts.evaluate(t, spec, testBase.Add(10*time.Minute), testBase.Add(20*time.Minute)), 0)

	spec = newNewCountrySpec()
	spec.GetNewValue().GroupBy = []riskv1.Event_Field{riskv1.Event_SOURCE_IP}
	detections = ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, detections, 1)
	assert.Equal(t, []string{"US"}, getNewValues(detections[0]))
	assert.Nil(t, detections[0].Status.UserRef)

	spec = newNewCountrySpec()
	spec.GetNewValue().GroupBy = append(spec.GetNewValue().GroupBy, riskv1.Event_SOURCE_IP)
	spec.GetNewValue().Fields = append(spec.GetNewValue().Fields, riskv1.Event_REASON)
	assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)), 0)
}

func TestNewValueMinActiveDays(t *testing.T) {
	ts := newTestServer(t)
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	ts.insert(t,
		newTestLocatedAuth(day.Add(9*time.Hour), "alice", "FR", 48.85, 2.35),
		newTestLocatedAuth(day.Add(10*time.Hour), "alice", "US", 40.7, -74),
		newTestLocatedAuth(day.Add(34*time.Hour), "alice", "DE", 52.5, 13.4),
		newTestLocatedAuth(day.Add(35*time.Hour), "alice", "GB", 51.5, -0.12),
		newTestLocatedAuth(day.Add(58*time.Hour), "alice", "ES", 40.4, -3.7),
	)

	for _, tst := range []struct {
		minActiveDays uint32
		values        []string
	}{
		{minActiveDays: 1, values: []string{"DE", "GB", "ES"}},
		{minActiveDays: 2, values: []string{"ES"}},
		{minActiveDays: 3},
	} {
		spec := newNewCountrySpec()
		spec.GetNewValue().MinActiveDays = tst.minActiveDays

		var values []string
		for i := range 3 {
			lo := day.Add(time.Duration(i) * 24 * time.Hour)
			for _, m := range ts.getMatches(t, spec, lo, lo.Add(24*time.Hour)) {
				values = append(values, getNewValues(&riskv1.Detection{Status: m.status})...)
			}
		}
		assert.Equal(t, tst.values, values)
	}
}

func newBruteForceSpec() *riskv1.DetectionRule_Spec {
	return &riskv1.DetectionRule_Spec{
		Severity: riskv1.Severity_HIGH,
		Type: &riskv1.DetectionRule_Spec_Sequence_{
			Sequence: &riskv1.DetectionRule_Spec_Sequence{
				GroupBy:       []riskv1.Event_Field{riskv1.Event_USER},
				First:         newAuthFilter(riskv1.Event_FAILURE),
				MinFirstCount: 3,
				Last:          newAuthFilter(riskv1.Event_SUCCESS),
				Window:        minutes(30),
			},
		},
	}
}

func TestSequence(t *testing.T) {
	ts := newTestServer(t)

	var ids []string
	for _, offset := range []time.Duration{-20, -15, -10} {
		record := newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, "203.0.113.7")
		ids = append(ids, record.ev.Id)
		ts.insert(t, record)
	}
	aliceSuccess := newTestAuth(testBase.Add(2*time.Minute), "alice", riskv1.Event_SUCCESS, "203.0.113.8")
	ids = append(ids, aliceSuccess.ev.Id)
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

	detections := ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute))
	require.Len(t, detections, 1)
	det := detections[0]
	assert.Equal(t, testBase.Add(2*time.Minute), det.Status.LastMatchAt.AsTime())
	assert.Equal(t, testBase.Add(2*time.Minute), det.Status.FirstMatchAt.AsTime())
	assert.Equal(t, "uid-alice", det.Status.UserRef.Uid)
	assert.Equal(t, uint32(3), det.Status.GetSequence().FirstCount)
	assert.Equal(t, testBase.Add(-20*time.Minute), det.Status.GetSequence().FirstAt.AsTime())
	assert.Equal(t, ids, ts.getEventIDs(det))

	assert.Len(t, ts.evaluate(t, spec, testBase.Add(5*time.Minute), testBase.Add(10*time.Minute)), 0)

	spec.GetSequence().MinFirstCount = 4
	assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute)), 0)
}

func newTravelSpec() *riskv1.DetectionRule_Spec {
	return &riskv1.DetectionRule_Spec{
		Severity: riskv1.Severity_HIGH,
		Type: &riskv1.DetectionRule_Spec_ImpossibleTravel_{
			ImpossibleTravel: &riskv1.DetectionRule_Spec_ImpossibleTravel{},
		},
	}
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

	spec := newTravelSpec()

	detections := ts.evaluate(t, spec, testBase, testBase.Add(6*time.Hour))
	require.Len(t, detections, 1)
	det := detections[0]
	travel := det.Status.GetImpossibleTravel()
	assert.Equal(t, []string{alicePrev.ev.Id, aliceTokyo.ev.Id}, ts.getEventIDs(det))
	assert.Equal(t, "FR", travel.From.Country)
	assert.Equal(t, "JP", travel.To.Country)
	assert.Equal(t, testBase.Add(-time.Hour), travel.From.CreatedAt.AsTime())
	assert.Equal(t, 139.6503, travel.To.Coordinates.Longitude)
	assert.InDelta(t, 9700, float64(travel.DistanceKm), 100)
	assert.InDelta(t, 4850, float64(travel.GetSpeedKmh()), 100)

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
	detections = ts.evaluate(t, spec, testBase, testBase.Add(6*time.Hour))
	require.Len(t, detections, 1)
	assert.Equal(t, "alice", detections[0].Status.UserRef.Name)
}

func TestNewValueCatchUpMatchesSplitRuns(t *testing.T) {
	ts := newTestServer(t)
	lo := testBase
	mid := lo.Add(10 * time.Minute)
	hi := mid.Add(10 * time.Minute)
	ts.insert(t,
		newTestLocatedAuth(lo.Add(-72*time.Hour), "alice", "US", 40, -74),
		newTestLocatedAuth(lo.Add(-48*time.Hour), "alice", "US", 40, -74),
		newTestLocatedAuth(lo.Add(-24*time.Hour), "alice", "US", 40, -74),
		newTestLocatedAuth(lo.Add(time.Minute), "alice", "US", 40, -74),
		newTestLocatedAuth(mid.Add(time.Minute), "alice", "DE", 52, 13),
		newTestLocatedAuth(lo.Add(-72*time.Hour), "bob", "US", 40, -74),
		newTestLocatedAuth(lo.Add(-48*time.Hour), "bob", "US", 40, -74),
		newTestLocatedAuth(lo.Add(-24*time.Hour), "bob", "US", 40, -74),
		newTestLocatedAuth(lo.Add(2*time.Minute), "bob", "CA", 45, -75),
		newTestLocatedAuth(mid.Add(2*time.Minute), "bob", "CA", 45, -75),
	)

	spec := newNewCountrySpec()
	whole := ts.getMatches(t, spec, lo, hi)
	split := append(ts.getMatches(t, spec, lo, mid), ts.getMatches(t, spec, mid, hi)...)
	require.Len(t, whole, 2)
	require.Equal(t, split, whole)
	assert.Equal(t, "bob", whole[0].refs.userName)
	assert.Equal(t, "alice", whole[1].refs.userName)
}

func TestSequenceReset(t *testing.T) {
	ts := newTestServer(t)

	for _, offset := range []time.Duration{1, 2, 3} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}
	ts.insert(t,
		newTestAuth(testBase.Add(4*time.Minute), "alice", riskv1.Event_SUCCESS, ""),
		newTestAuth(testBase.Add(5*time.Minute), "alice", riskv1.Event_SUCCESS, ""))

	ts.insert(t, newTestAuth(testBase.Add(-time.Minute), "bob", riskv1.Event_SUCCESS, ""))
	for _, offset := range []time.Duration{1, 2} {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "bob", riskv1.Event_FAILURE, ""))
	}
	ts.insert(t, newTestAuth(testBase.Add(3*time.Minute), "bob", riskv1.Event_SUCCESS, ""))

	spec := newBruteForceSpec()

	matches := ts.getMatches(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, matches, 1)
	assert.Equal(t, testBase.Add(4*time.Minute), matches[0].at)
	assert.Equal(t, uint32(3), matches[0].status.GetSequence().FirstCount)

	assert.Len(t, ts.getMatches(t, spec, testBase.Add(5*time.Minute), testBase.Add(10*time.Minute)), 0)

	spec.GetSequence().MinFirstCount = 2
	matches = ts.getMatches(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, matches, 2)
	assert.Equal(t, "uid-bob", matches[0].refs.userUID)
	assert.Equal(t, uint32(2), matches[0].status.GetSequence().FirstCount)
}

func TestImpossibleTravelSpeed(t *testing.T) {
	ts := newTestServer(t)

	from := newTestLocatedAuth(testBase.Add(-20*time.Hour), "alice", "US", 40, -74)
	to := newTestLocatedAuth(testBase.Add(time.Minute), "alice", "FR", 49, 2)
	same := newTestLocatedAuth(testBase.Add(time.Minute), "bob", "US", 40, -74)
	sameTo := newTestLocatedAuth(testBase.Add(time.Minute), "bob", "FR", 49, 2)
	ts.insert(t, from, to, same, sameTo)

	spec := newTravelSpec()
	spec.GetImpossibleTravel().MaxSpeedKmh = 100

	detections := ts.evaluate(t, spec, testBase, testBase.Add(time.Hour))
	require.Len(t, detections, 2)

	byUser := make(map[string]*riskv1.Detection_Status_ImpossibleTravel)
	for _, det := range detections {
		byUser[det.Status.UserRef.Name] = det.Status.GetImpossibleTravel()
	}

	assert.InDelta(t, 5854, float64(byUser["alice"].DistanceKm), 50)
	assert.InDelta(t, 292, float64(byUser["alice"].GetSpeedKmh()), 5)
	assert.Nil(t, byUser["bob"].SpeedKmh)

	spec.GetImpossibleTravel().MaxSpeedKmh = 0
	detections = ts.evaluate(t, spec, testBase, testBase.Add(time.Hour))
	require.Len(t, detections, 1)
	assert.Equal(t, "bob", detections[0].Status.UserRef.Name)

	ts.insert(t,
		newTestLocatedAuth(testBase.Add(2*time.Minute), "carol", "XX", 0, 0),
		newTestLocatedAuth(testBase.Add(3*time.Minute), "carol", "YY", 0, 180),
	)
	assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(time.Hour)), 2)
}

func TestSourceNetworkFamilies(t *testing.T) {
	ts := newTestServer(t)

	ts.insert(t,
		newTestAuth(testBase, "alice", riskv1.Event_FAILURE, "192.0.2.1"),
		newTestAuth(testBase.Add(5*time.Minute), "alice", riskv1.Event_FAILURE, "192.0.2.1"),
		newTestAuth(testBase.Add(time.Minute), "bob", riskv1.Event_FAILURE, "2001:db8::1"),
	)

	count := func(networks ...string) int {
		var items []*riskv1.DetectionRule_Spec_Condition
		for _, network := range networks {
			items = append(items, networkOf(network))
		}
		spec := newFailureThresholdSpec(1)
		spec.Condition = allOf(newAuthFilter(riskv1.Event_FAILURE), anyOf(items...))
		return len(ts.getMatches(t, spec, testBase, testBase.Add(10*time.Minute)))
	}

	assert.Equal(t, 1, count("::/0"))
	assert.Equal(t, 2, count("0.0.0.0/0"))
	assert.Equal(t, 3, count("::/0", "0.0.0.0/0"))
	assert.Equal(t, 2, count("192.0.2.1"))
}

func TestThresholdEvents(t *testing.T) {
	ts := newTestServer(t)

	for i := range 3 {
		for j := range 25 {
			record := newTestEvent(riskv1.Event_ACCESS, testBase.Add(time.Duration(i*25+j)*time.Second), "alice", riskv1.Event_DENIED)
			record.ev.ServiceRef = testRef(fmt.Sprintf("svc-%d.default", i))
			ts.insert(t, record)
		}
	}

	spec := newFailureThresholdSpec(0)
	spec.Condition = kindOf(riskv1.Event_ACCESS)
	spec.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
		{
			Field: riskv1.Event_SERVICE,
			Min:   3,
		},
	}

	detections := ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute))
	require.Len(t, detections, 1)
	assert.Len(t, ts.getEventIDs(detections[0]), maxDetectionEvents)
	assert.Equal(t, uint32(75), detections[0].Status.GetThreshold().Count)
	assert.Equal(t, uint32(3), detections[0].Status.GetThreshold().DistinctCounts[0].Count)
	assert.Equal(t, testBase.Add(74*time.Second), detections[0].Status.LastMatchAt.AsTime())
}

func TestThresholdGroupTotals(t *testing.T) {
	ts := newTestServer(t)

	insert := func(user string, asn int64, offsets ...int) {
		for _, offset := range offsets {
			record := newTestAuth(testBase.Add(time.Duration(offset)*time.Minute), user, riskv1.Event_FAILURE, "")
			record.ev.Asn = asn
			ts.insert(t, record)
		}
	}
	insert("alice", 64500, 1, 2, 3)
	insert("bob", 64501, 1, 7, 13)
	insert("carol", 64502, -4, -3, -2)
	insert("dave", 64503, -3, -2, 1)
	insert("erin", 0, 1, 2, 3)

	spec := newFailureThresholdSpec(3)
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_ASN, riskv1.Event_USER}

	var actual []string
	for _, m := range ts.getMatches(t, spec, testBase, testBase.Add(20*time.Minute)) {
		actual = append(actual, fmt.Sprintf("%s:%s:%d", m.refs.userName, m.at.Format(time.TimeOnly), m.status.GetThreshold().Count))
	}
	assert.Equal(t, []string{"dave:12:01:00:3", "alice:12:03:00:3"}, actual)
}

func TestThresholdSessionOwner(t *testing.T) {
	ts := newTestServer(t)

	for i := range 3 {
		record := newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "alice", riskv1.Event_FAILURE, "203.0.113.1")
		record.ev.SessionRef = testRef("sess-1")
		ts.insert(t, record)
	}

	spec := newFailureThresholdSpec(3)
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SESSION}
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_SESSION}

	detections := ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute))
	require.Len(t, detections, 1)
	assert.Equal(t, "uid-sess-1", detections[0].Status.SessionRef.Uid)
	assert.Equal(t, "uid-alice", detections[0].Status.UserRef.Uid)
	assert.Equal(t, "alice", detections[0].Status.UserRef.Name)
	assert.Equal(t, "uid-sess-1", detections[0].Status.EntityRef.Uid)
	assert.Equal(t, testBase.Add(2*time.Minute+24*time.Hour), detections[0].Status.ExpiresAt.AsTime())

	spec.Risk = nil
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SOURCE_IP}
	detections = ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute))
	require.Len(t, detections, 1)
	assert.Nil(t, detections[0].Status.UserRef)
	assert.Nil(t, detections[0].Status.EntityRef)
}

func TestRandomThresholds(t *testing.T) {
	ts := newTestServer(t)
	r := rand.New(rand.NewSource(1))

	type item struct {
		at      time.Time
		ip      string
		isFirst bool
	}

	events := make(map[string][]*item)
	var records []*eventRecord
	for range 600 {
		user := fmt.Sprintf("user-%d", r.Intn(4))
		ev := &item{
			at:      testBase.Add(time.Duration(r.Intn(7200)) * time.Second),
			ip:      fmt.Sprintf("203.0.113.%d", r.Intn(6)),
			isFirst: r.Intn(5) != 0,
		}
		outcome := riskv1.Event_SUCCESS
		if ev.isFirst {
			outcome = riskv1.Event_FAILURE
		}
		record := newTestAuth(ev.at, user, outcome, ev.ip)
		record.ev.Id = fmt.Sprintf("%05d", len(records))
		records = append(records, record)
		events[user] = append(events[user], ev)
	}
	ts.insert(t, records...)
	for _, items := range events {
		slices.SortStableFunc(items, func(a, b *item) int {
			return a.at.Compare(b.at)
		})
	}

	lo, hi := testBase.Add(time.Hour), testBase.Add(2*time.Hour)

	for _, window := range []uint32{1, 5, 30} {
		spec := newFailureThresholdSpec(3)
		spec.GetThreshold().Window = minutes(window)
		spec.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
			{
				Field: riskv1.Event_SOURCE_IP,
				Min:   2,
			},
		}

		var expected, actual []string
		for user, items := range events {
			for _, ev := range items {
				if !ev.isFirst || ev.at.Before(lo) {
					continue
				}
				count := 0
				ips := make(map[string]bool)
				for _, other := range items {
					if other.isFirst && !other.at.After(ev.at) &&
						other.at.After(ev.at.Add(-time.Duration(window)*time.Minute)) {
						count++
						ips[other.ip] = true
					}
				}
				if count >= 3 && len(ips) >= 2 {
					expected = append(expected, fmt.Sprintf("%s:%s:%d:%d", user, ev.at, count, len(ips)))
				}
			}
		}
		for _, m := range ts.getMatches(t, spec, lo, hi) {
			res := m.status.GetThreshold()
			actual = append(actual, fmt.Sprintf("%s:%s:%d:%d", m.refs.userName, m.at, res.Count, res.DistinctCounts[0].Count))
		}
		assert.NotEmpty(t, expected)
		assert.ElementsMatch(t, expected, actual)

		spec = newBruteForceSpec()
		spec.GetSequence().Window = minutes(window)
		spec.GetSequence().MinFirstCount = 2
		expected, actual = nil, nil
		for user, items := range events {
			for i, ev := range items {
				if ev.isFirst || ev.at.Before(lo) {
					continue
				}
				count := 0
				for j := i - 1; j >= 0 && items[j].isFirst; j-- {
					if !items[j].at.Before(ev.at.Add(-time.Duration(window) * time.Minute)) {
						count++
					}
				}
				if count >= 2 {
					expected = append(expected, fmt.Sprintf("%s:%s:%d", user, ev.at, count))
				}
			}
		}
		for _, m := range ts.getMatches(t, spec, lo, hi) {
			actual = append(actual, fmt.Sprintf("%s:%s:%d", m.refs.userName, m.at, m.status.GetSequence().FirstCount))
		}
		assert.NotEmpty(t, expected)
		assert.ElementsMatch(t, expected, actual)
	}
}
