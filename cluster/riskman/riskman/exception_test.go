// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"math/rand"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newException(cond *riskv1.DetectionRule_Spec_Condition, expiresAt time.Time) *riskv1.DetectionRule_Spec_Exception {
	ret := &riskv1.DetectionRule_Spec_Exception{
		Condition: cond,
		Reason:    "Known",
	}
	if !expiresAt.IsZero() {
		ret.ExpiresAt = pbutils.Timestamp(expiresAt)
	}

	return ret
}

func (ts *testServer) scheduleAt(t *testing.T, now time.Time) {
	t.Helper()

	ts.setWatermarks(t, now)
	require.Nil(t, ts.srv.schedule(ts.ctx, now))
}

func TestExceptionSchedule(t *testing.T) {
	ts := newTestServer(t)

	spec := newFailureThresholdSpec(3)
	spec.Severity = riskv1.Severity_HIGH
	spec.Risk = &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER}
	rule := newTestRule("failures", spec)
	ts.riskC.items = []*riskv1.DetectionRule{rule}
	ts.activate(t, rule, testBase)

	for i := range 90 {
		at := testBase.Add(time.Duration(i) * time.Minute)
		ts.insert(t, newTestAuth(at, "scanner", riskv1.Event_FAILURE, ""))
		if i < 5 {
			ts.insert(t, newTestAuth(at, "mallory", riskv1.Event_FAILURE, ""))
		}
	}

	check := func(now time.Time, matchCount uint32, lastMatchAt time.Time) {
		t.Helper()

		scores := make(map[string]uint32)
		itemList, err := ts.srv.listEntityRisk(ts.ctx, &riskv1.ListEntityRiskOptions{}, now)
		require.Nil(t, err)
		for _, item := range itemList.Items {
			scores[item.EntityRef.Name] = item.Score
		}
		assert.Equal(t, map[string]uint32{"scanner": 65, "mallory": 65}, scores)

		rows := ts.getDetections(t, rule.Metadata.Uid)
		require.Len(t, rows, 2)
		for _, row := range rows {
			det := row.getProto(now)
			assert.Equal(t, riskv1.Detection_Status_ACTIVE, det.Status.State)
			assert.Nil(t, det.Status.Retirement)
			if det.Status.UserRef.Name == "scanner" {
				assert.Equal(t, matchCount, det.Status.MatchCount)
				assert.Equal(t, lastMatchAt, det.Status.LastMatchAt.AsTime())
			} else {
				assert.Equal(t, uint32(3), det.Status.MatchCount)
			}
		}
	}

	now := testBase.Add(20 * time.Minute)
	ts.scheduleAt(t, now)
	check(now, 18, testBase.Add(19*time.Minute))
	activeFrom := ts.getRuleState(t, rule.Metadata.Uid).activeFrom

	expiresAt := testBase.Add(60 * time.Minute)
	spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(userOf("scanner"), expiresAt)}

	now = testBase.Add(40 * time.Minute)
	ts.scheduleAt(t, now)
	check(now, 18, testBase.Add(19*time.Minute))
	assert.Equal(t, now, ts.getRuleState(t, rule.Metadata.Uid).evaluatedThrough)

	now = testBase.Add(62 * time.Minute)
	ts.scheduleAt(t, now)
	check(now, 18, testBase.Add(19*time.Minute))

	now = testBase.Add(65 * time.Minute)
	ts.scheduleAt(t, now)
	check(now, 21, testBase.Add(64*time.Minute))

	spec.Exceptions = nil
	now = testBase.Add(75 * time.Minute)
	ts.scheduleAt(t, now)
	check(now, 31, testBase.Add(74*time.Minute))
	assert.Equal(t, activeFrom, ts.getRuleState(t, rule.Metadata.Uid).activeFrom)
}

func TestExceptionLateEvent(t *testing.T) {
	ts := newTestServer(t)

	rule := newTestRule("failures", newFailureThresholdSpec(3))
	uid := rule.Metadata.Uid
	ts.activate(t, rule, testBase)

	for i := range 4 {
		at := testBase.Add(time.Duration(i) * time.Minute)
		ts.insert(t,
			newTestAuth(at, "scanner", riskv1.Event_FAILURE, ""),
			newTestAuth(at, "mallory", riskv1.Event_FAILURE, ""))
	}

	now := testBase.Add(10 * time.Minute)
	ts.setWatermarks(t, now)
	ts.run(t, rule, now)

	getCounts := func() map[string]uint32 {
		ret := make(map[string]uint32)
		for _, row := range ts.getDetections(t, uid) {
			assert.False(t, row.isRetracted)
			ret[row.item.Status.UserRef.Name] = row.item.Status.MatchCount
		}
		return ret
	}
	assert.Equal(t, map[string]uint32{"scanner": 2, "mallory": 2}, getCounts())

	rule.Spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(userOf("scanner"), time.Time{})}
	late := testBase.Add(4 * time.Minute)
	ts.insert(t,
		newTestAuth(late, "scanner", riskv1.Event_FAILURE, ""),
		newTestAuth(late, "mallory", riskv1.Event_FAILURE, ""))
	ts.run(t, rule, now.Add(time.Minute))
	assert.Equal(t, map[string]uint32{"scanner": 2, "mallory": 3}, getCounts())
}

func TestExceptionThreshold(t *testing.T) {
	ts := newTestServer(t)

	const scannerIP = "203.0.113.7"

	var ids []string
	for i := range 4 {
		at := testBase.Add(time.Duration(i) * time.Second)
		record := newTestAuth(at, "bob", riskv1.Event_FAILURE, "198.51.100.1")
		ids = append(ids, record.ev.Id)
		ts.insert(t, record,
			newTestAuth(at, "scanner", riskv1.Event_FAILURE, scannerIP),
			newTestAuth(at, "nowhere", riskv1.Event_FAILURE, ""))
	}
	ts.insert(t, newTestAuth(testBase.Add(4*time.Second), "bob", riskv1.Event_FAILURE, scannerIP))

	getUsers := func(spec *riskv1.DetectionRule_Spec) map[string]uint32 {
		ret := make(map[string]uint32)
		for _, det := range ts.evaluate(t, spec, testBase, testBase.Add(time.Minute)) {
			ret[det.Status.UserRef.Name] = det.Status.GetThreshold().Count
		}
		return ret
	}

	spec := newFailureThresholdSpec(3)
	assert.Equal(t, map[string]uint32{"bob": 5, "scanner": 4, "nowhere": 4}, getUsers(spec))

	spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(networkOf(scannerIP), time.Time{})}
	assert.Equal(t, map[string]uint32{"bob": 4, "nowhere": 4}, getUsers(spec))

	spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{
		newException(allOf(userOf("bob"), networkOf(scannerIP)), time.Time{}),
		newException(userOf("nowhere"), time.Time{}),
	}
	assert.Equal(t, map[string]uint32{"bob": 4, "scanner": 4}, getUsers(spec))
	for _, det := range ts.evaluate(t, spec, testBase, testBase.Add(time.Minute)) {
		if det.Status.UserRef.Name == "bob" {
			assert.Equal(t, ids, ts.getEventIDs(det))
		}
	}

	spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(userOf("scanner"), testBase.Add(time.Second))}
	assert.Equal(t, map[string]uint32{"bob": 5, "scanner": 3, "nowhere": 4}, getUsers(spec))
	spec.Exceptions[0].ExpiresAt = pbutils.Timestamp(testBase.Add(time.Second + time.Microsecond))
	assert.Equal(t, map[string]uint32{"bob": 5, "nowhere": 4}, getUsers(spec))

	spec = newFailureThresholdSpec(0)
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SOURCE_IP}
	spec.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
		{Field: riskv1.Event_USER, Min: 2},
	}
	detections := ts.evaluate(t, spec, testBase, testBase.Add(time.Minute))
	require.Len(t, detections, 1)
	assert.Equal(t, scannerIP, getGroupBy(detections[0], riskv1.Event_SOURCE_IP))
	spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(userOf("scanner"), time.Time{})}
	assert.Len(t, ts.evaluate(t, spec, testBase, testBase.Add(time.Minute)), 0)
}

func TestExceptionSequence(t *testing.T) {
	ts := newTestServer(t)

	const trustedIP = "203.0.113.7"
	const otherIP = "198.51.100.1"

	for i, item := range []struct {
		outcome riskv1.Event_Outcome
		ip      string
	}{
		{riskv1.Event_FAILURE, otherIP},
		{riskv1.Event_FAILURE, otherIP},
		{riskv1.Event_SUCCESS, trustedIP},
		{riskv1.Event_FAILURE, otherIP},
		{riskv1.Event_SUCCESS, otherIP},
	} {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "alice", item.outcome, item.ip))
	}
	for i := range 3 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), "bob", riskv1.Event_FAILURE, trustedIP))
	}
	ts.insert(t, newTestAuth(testBase.Add(4*time.Minute), "bob", riskv1.Event_SUCCESS, trustedIP))

	getUsers := func(spec *riskv1.DetectionRule_Spec) map[string]uint32 {
		ret := make(map[string]uint32)
		for _, det := range ts.evaluate(t, spec, testBase, testBase.Add(10*time.Minute)) {
			ret[det.Status.UserRef.Name] = det.Status.GetSequence().FirstCount
		}
		return ret
	}

	spec := newBruteForceSpec()
	assert.Equal(t, map[string]uint32{"bob": 3}, getUsers(spec))

	spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(networkOf(trustedIP), time.Time{})}
	assert.Equal(t, map[string]uint32{"alice": 3}, getUsers(spec))
}

func TestExceptionImpossibleTravel(t *testing.T) {
	ts := newTestServer(t)

	const vpnIP = "192.0.2.10"

	paris := func(offset time.Duration, user string) *eventRecord {
		return newTestLocatedAuth(testBase.Add(offset*time.Minute), user, "FR", 48.8566, 2.3522)
	}
	vpn := func(offset time.Duration, user string) *eventRecord {
		ret := newTestLocatedAuth(testBase.Add(offset*time.Minute), user, "US", 40.7128, -74.006)
		ret.ev.SourceIP = vpnIP
		return ret
	}

	ts.insert(t,
		paris(1, "alice"), vpn(10, "alice"), paris(20, "alice"),
		paris(1, "bob"), vpn(10, "bob"),
		newTestLocatedAuth(testBase.Add(20*time.Minute), "bob", "JP", 35.6762, 139.6503))

	getTravels := func(spec *riskv1.DetectionRule_Spec) []string {
		var ret []string
		for _, m := range ts.getMatches(t, spec, testBase, testBase.Add(time.Hour)) {
			travel := m.status.GetImpossibleTravel()
			ret = append(ret, m.refs.userName+" "+travel.From.Country+" "+travel.To.Country)
		}
		return ret
	}

	spec := newTravelSpec()
	assert.ElementsMatch(t, []string{"alice FR US", "alice US FR", "bob FR US", "bob US JP"}, getTravels(spec))

	spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(networkOf(vpnIP), time.Time{})}
	assert.Equal(t, []string{"bob FR JP"}, getTravels(spec))
}

func TestExceptionNewValue(t *testing.T) {
	ts := newTestServer(t)

	const day = 24 * time.Hour
	const vpnIP = "192.0.2.10"

	login := func(offset time.Duration, user, country, ip string) *eventRecord {
		ret := newTestLocatedAuth(testBase.Add(offset), user, country, 48.85, 2.35)
		ret.ev.SourceIP = ip
		return ret
	}

	for _, offset := range []time.Duration{-5 * day, -4 * day, -3 * day} {
		ts.insert(t,
			login(offset, "alice", "FR", "198.51.100.1"),
			login(offset, "bob", "FR", "198.51.100.1"),
			login(offset, "bob", "US", vpnIP),
			login(offset, "carol", "FR", vpnIP))
	}
	ts.insert(t,
		login(time.Minute, "alice", "US", vpnIP),
		login(6*time.Minute, "alice", "US", "198.51.100.1"),
		login(2*time.Minute, "bob", "US", "198.51.100.1"),
		login(3*time.Minute, "carol", "DE", "198.51.100.1"))

	getCountries := func(spec *riskv1.DetectionRule_Spec, bounds ...time.Duration) []string {
		var ret []string
		for i := range len(bounds) - 1 {
			for _, m := range ts.getMatches(t, spec, testBase.Add(bounds[i]), testBase.Add(bounds[i+1])) {
				value := m.status.GetNewValue().Values[0]
				ret = append(ret, m.refs.userName+" "+value.Fields[0].Value)
			}
		}
		return ret
	}

	spec := newNewCountrySpec()
	assert.Equal(t, []string{"alice US", "carol DE"}, getCountries(spec, 0, 10*time.Minute))

	for _, expiresAt := range []time.Time{{}, testBase.Add(5 * time.Minute)} {
		spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(networkOf(vpnIP), expiresAt)}
		assert.Equal(t, []string{"carol DE"}, getCountries(spec, 0, 10*time.Minute))
		assert.Equal(t, []string{"carol DE"}, getCountries(spec, 0, 5*time.Minute, 10*time.Minute))
	}

	spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(networkOf(vpnIP), testBase.Add(time.Minute))}
	assert.Equal(t, []string{"alice US", "carol DE"}, getCountries(spec, 0, 10*time.Minute))
}

func TestExceptionUsers(t *testing.T) {
	ts := newTestServer(t)

	ts.coreC.users = []*corev1.User{
		{
			Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"},
			Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN, Groups: []string{"red-team"}},
		},
		{
			Metadata: &metav1.Metadata{Uid: "uid-bob", Name: "bob"},
			Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN},
		},
	}
	for i := range 3 {
		for _, user := range []string{"alice", "bob", "removed"} {
			ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*time.Minute), user, riskv1.Event_FAILURE, ""))
		}
	}

	rule := newTestRule("failures", newFailureThresholdSpec(3))
	assert.False(t, usesUsers(rule.Spec))
	rule.Spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(groupOf("red-team"), time.Time{})}
	assert.True(t, usesUsers(rule.Spec))

	ts.activate(t, rule, testBase)
	now := testBase.Add(10 * time.Minute)
	ts.setWatermarks(t, now)
	ts.run(t, rule, now)
	assert.Equal(t, testBase, ts.getRuleState(t, rule.Metadata.Uid).evaluatedThrough)

	require.Nil(t, ts.srv.syncUsers(ts.ctx))
	ts.run(t, rule, now)

	var users []string
	for _, row := range ts.getDetections(t, rule.Metadata.Uid) {
		users = append(users, row.item.Status.UserRef.Name)
	}
	assert.ElementsMatch(t, []string{"bob", "removed"}, users)

	spec := newNewCountrySpec()
	spec.Exceptions = rule.Spec.Exceptions
	for _, days := range []time.Duration{-5, -4, -3} {
		ts.insert(t,
			newTestLocatedAuth(testBase.Add(days*24*time.Hour), "alice", "FR", 48.85, 2.35),
			newTestLocatedAuth(testBase.Add(days*24*time.Hour), "bob", "FR", 48.85, 2.35))
	}
	ts.insert(t,
		newTestLocatedAuth(testBase.Add(time.Minute), "alice", "US", 40.7, -74),
		newTestLocatedAuth(testBase.Add(time.Minute), "bob", "US", 40.7, -74))
	matches := ts.getMatches(t, spec, testBase, testBase.Add(10*time.Minute))
	require.Len(t, matches, 1)
	assert.Equal(t, "bob", matches[0].refs.userName)
}

func TestExceptionPreview(t *testing.T) {
	ts := newTestServer(t)

	now := time.Now().UTC().Truncate(time.Microsecond)
	ts.setWatermarks(t, now)
	for i := range 3 {
		at := now.Add(-time.Hour + time.Duration(i)*time.Minute)
		ts.insert(t,
			newTestAuth(at, "alice", riskv1.Event_FAILURE, ""),
			newTestAuth(at, "scanner", riskv1.Event_FAILURE, ""))
	}

	spec := newFailureThresholdSpec(3)
	resp, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{Spec: spec}, now)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, uint32(2), resp.TotalCount)

	spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(userOf("scanner"), now.Add(24*time.Hour))}
	resp, err = ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{Spec: spec}, now)
	require.Nil(t, err, "%+v", err)
	require.Len(t, resp.Items, 1)
	assert.Equal(t, "alice", resp.Items[0].Status.UserRef.Name)
}

func TestExceptionRandom(t *testing.T) {
	ts := newTestServer(t)
	r := &randomFilter{Rand: rand.New(rand.NewSource(11))}

	ts.coreC.users = []*corev1.User{
		{
			Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"},
			Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN, Groups: []string{"admins", "dev"}},
		},
		{
			Metadata: &metav1.Metadata{Uid: "uid-bob", Name: "bob"},
			Spec:     &corev1.User_Spec{Type: corev1.User_Spec_WORKLOAD},
		},
	}
	require.Nil(t, ts.srv.syncUsers(ts.ctx))

	var records []*eventRecord
	for i := range 400 {
		records = append(records, r.event(i))
	}
	ts.insert(t, records...)

	getIDs := func(spec *riskv1.DetectionRule_Spec) []string {
		var ret []string
		for _, m := range ts.getMatches(t, spec, testBase, testBase.Add(time.Hour)) {
			ret = append(ret, m.eventIDs[0])
		}
		return ret
	}

	valid, ignored := 0, 0
	for range 300 {
		conds := []*riskv1.DetectionRule_Spec_Condition{r.tree(2)}
		spec := newFailureThresholdSpec(1)
		spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_USER}
		spec.Condition = conds[0]

		for range 1 + r.Intn(3) {
			cond := r.tree(2)
			exception := newException(cond, time.Time{})
			if r.Intn(2) == 0 {
				expiresAt := records[r.Intn(len(records))].ev.CreatedAt
				exception.ExpiresAt = expiresAt
				cond = allOf(cond, &riskv1.DetectionRule_Spec_Condition{
					Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{
						CreatedAt: &riskv1.DetectionRule_Spec_Condition_TimeRange{To: expiresAt},
					},
				})
			}
			spec.Exceptions = append(spec.Exceptions, exception)
			conds = append(conds, notOf(cond))
		}

		negated := newFailureThresholdSpec(1)
		negated.Condition = allOf(conds...)
		if riskutils.ValidateDetectionRuleSpec(spec) != nil || len(riskutils.GetMatches(negated)) > 0 ||
			riskutils.ValidateDetectionRuleSpec(negated) != nil {
			continue
		}
		valid++

		all := newFailureThresholdSpec(1)
		all.Condition = spec.Condition

		ids := getIDs(spec)
		require.Equal(t, getIDs(negated), ids, "%+v", spec)
		if len(ids) < len(getIDs(all)) {
			ignored++
		}
	}
	assert.Greater(t, valid, 80)
	assert.Greater(t, ignored, 20)
}

func TestExceptionRespond(t *testing.T) {
	ts := newRiskTestServer(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	rule.Status.SpecUpdatedAt = pbutils.Now()
	rule, err := ts.srv.octeliumC.RiskC().UpdateDetectionRule(ts.ctx, rule)
	require.Nil(t, err)
	policy := ts.createPolicy(t, newRepeatPolicySpec(rule, riskv1.ResponsePolicy_Spec_AUTOMATIC, newRevokeEffect()))

	getState := func() riskv1.ResponseAction_Status_State {
		now := getTestNow()
		usr := ts.createUser(t)
		ts.insertActive(t, rule, usr, nil, now)
		ts.respond(t, now)
		for _, action := range ts.listActions(t, policy) {
			if action.Status.UserRef.Uid == usr.Metadata.Uid {
				return action.Status.State
			}
		}
		return riskv1.ResponseAction_Status_STATE_UNSET
	}
	assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, getState())

	rule.Spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(userOf("scanner"), time.Time{})}
	rule, err = ts.srv.octeliumC.RiskC().UpdateDetectionRule(ts.ctx, rule)
	require.Nil(t, err)
	assert.True(t, rule.Metadata.UpdatedAt.AsTime().After(policy.Metadata.CreatedAt.AsTime()))
	assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, getState())

	rule.Status.SpecUpdatedAt = pbutils.Now()
	rule, err = ts.srv.octeliumC.RiskC().UpdateDetectionRule(ts.ctx, rule)
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_PENDING_APPROVAL, getState())

	rule.Status.SpecUpdatedAt = nil
	rule, err = ts.srv.octeliumC.RiskC().UpdateDetectionRule(ts.ctx, rule)
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_PENDING_APPROVAL, getState())
}
