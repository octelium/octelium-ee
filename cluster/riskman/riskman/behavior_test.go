// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"cmp"
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newBehaviorRule(name string, baseScore uint32, behavior string) *riskv1.DetectionRule {
	severity := riskv1.Severity_CRITICAL
	for _, cur := range []riskv1.Severity{riskv1.Severity_HIGH, riskv1.Severity_MEDIUM, riskv1.Severity_LOW} {
		if _, hi := riskutils.GetScoreBand(cur); baseScore <= hi {
			severity = cur
		}
	}

	ret := newEntityRule(name, severity, riskv1.EntityRisk_USER, nil)
	ret.Spec.Risk.BaseScore = baseScore
	ret.Spec.Risk.Behavior = behavior

	return ret
}

func getPoints(item *riskv1.EntityRisk) []uint32 {
	var ret []uint32
	for _, c := range item.Contributions {
		ret = append(ret, c.Points)
	}

	return ret
}

func getPointSum(item *riskv1.EntityRisk) uint32 {
	var ret uint32
	for _, c := range item.Contributions {
		ret += c.Points
	}

	return ret
}

func (ts *testServer) setHighestOnly(arg bool) {
	ts.riskC.cfg = &riskv1.ClusterConfig{
		Spec: &riskv1.ClusterConfig_Spec{
			Scoring: &riskv1.ClusterConfig_Spec_Scoring{
				IsHighestOnly: arg,
			},
		},
	}
}

func TestEntityRiskBehaviors(t *testing.T) {
	type item struct {
		score    uint32
		behavior string
		count    int
	}

	many := func(n int, score uint32) []item {
		ret := make([]item, 0, n)
		for range n {
			ret = append(ret, item{score: score})
		}
		return ret
	}

	for _, tc := range []struct {
		name   string
		items  []item
		score  uint32
		points []uint32
	}{
		{name: "one", items: many(1, 65), score: 65, points: []uint32{65}},
		{name: "one rule many times", items: []item{{score: 40, count: 24}}, score: 40,
			points: append([]uint32{40}, make([]uint32, 23)...)},
		{name: "two medium", items: many(2, 40), score: 46, points: []uint32{40, 6}},
		{name: "three medium", items: many(3, 40), score: 52, points: []uint32{40, 6, 6}},
		{name: "five medium", items: many(5, 40), score: 64, points: []uint32{40, 6, 6, 6, 6}},
		{name: "two high", items: many(2, 65), score: 74, points: []uint32{65, 9}},
		{name: "high and two medium", items: []item{{score: 40}, {score: 65}, {score: 40}}, score: 77,
			points: []uint32{65, 6, 6}},
		{name: "high and low", items: []item{{score: 15}, {score: 65}}, score: 67, points: []uint32{65, 2}},
		{name: "many low", items: many(20, 15), score: 40,
			points: []uint32{15, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 0, 0, 0, 0, 0, 0}},
		{name: "one level", items: append(many(20, 15), item{score: 25}), score: 50},
		{name: "one level from 26", items: append(many(20, 15), item{score: 26}), score: 51},
		{name: "never above 100", items: []item{{score: 90}, {score: 65}, {score: 65}, {score: 40}}, score: 100,
			points: []uint32{90, 9, 1, 0}},
		{name: "too low to add", items: []item{{score: 40}, {score: 6}, {score: 1}}, score: 40, points: []uint32{40, 0, 0}},
		{name: "same behavior", items: []item{{score: 40, behavior: "denied-access"}, {score: 40, behavior: "denied-access"},
			{score: 15, behavior: "denied-access"}}, score: 40, points: []uint32{40, 0, 0}},
		{name: "highest of a behavior", items: []item{{score: 65, behavior: "unusual-location"},
			{score: 15, behavior: "denied-access"}, {score: 40, behavior: "denied-access"}, {score: 40}}, score: 77,
			points: []uint32{65, 6, 6, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServer(t)

			for i, itm := range tc.items {
				rule := newBehaviorRule(fmt.Sprintf("rule-%d", i), itm.score, itm.behavior)
				ts.riskC.items = append(ts.riskC.items, rule)
				for range max(itm.count, 1) {
					ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-alice", userName: "alice", at: testBase})
				}
			}

			risks := ts.listEntityRiskAt(t, testBase.Add(time.Minute))
			require.Len(t, risks, 1)
			assert.Equal(t, tc.score, risks[0].Score)
			assert.Equal(t, riskutils.GetScoreLevel(tc.score), risks[0].Level)
			assert.Equal(t, tc.score, getPointSum(risks[0]))
			if tc.points != nil {
				assert.Equal(t, tc.points, getPoints(risks[0]))
			}

			ts.setHighestOnly(true)
			highest := ts.listEntityRiskAt(t, testBase.Add(time.Minute))
			require.Len(t, highest, 1)
			assert.Equal(t, risks[0].Contributions[0].Score, highest[0].Score)
			assert.Equal(t, highest[0].Score, getPointSum(highest[0]))
			assert.Equal(t, risks[0].ContributionCount, highest[0].ContributionCount)
		})
	}
}

type behaviorDetection struct {
	behavior       string
	score          uint32
	scoreExpiresAt time.Time
}

func getBehaviorScore(items []*behaviorDetection) (uint32, *time.Time) {
	best := make(map[string]*behaviorDetection)
	for _, itm := range items {
		cur := best[itm.behavior]
		if cur == nil || itm.score > cur.score ||
			(itm.score == cur.score && itm.scoreExpiresAt.After(cur.scoreExpiresAt)) {
			best[itm.behavior] = itm
		}
	}

	var all []*behaviorDetection
	for _, itm := range best {
		all = append(all, itm)
	}
	slices.SortFunc(all, func(a, b *behaviorDetection) int {
		return cmp.Or(cmp.Compare(b.score, a.score), b.scoreExpiresAt.Compare(a.scoreExpiresAt))
	})

	var score uint32
	var expiresAt *time.Time
	for i, itm := range all {
		points := itm.score
		if i > 0 {
			points = min(itm.score*15/100, min(all[0].score+25, 100)-score)
		}
		if points == 0 {
			continue
		}
		score += points
		if expiresAt == nil || itm.scoreExpiresAt.Before(*expiresAt) {
			expiresAt = &itm.scoreExpiresAt
		}
	}

	return score, expiresAt
}

func TestEntityRiskBehaviorsRandom(t *testing.T) {
	ts := newTestServer(t)
	rnd := rand.New(rand.NewSource(7))
	unlimited := testBase.Add(10 * 365 * 24 * time.Hour)
	ctx := ts.newActorCtx(t)

	var rules []*riskv1.DetectionRule
	for i := range 24 {
		behavior := ""
		if rnd.Intn(2) == 0 {
			behavior = fmt.Sprintf("behavior-%d", rnd.Intn(5))
		}
		rule := newBehaviorRule(fmt.Sprintf("rule-%d", i), uint32(1+rnd.Intn(100)), behavior)
		if rnd.Intn(2) == 0 {
			rule.Spec.Risk.DecayInterval = minutes(uint32(5 + rnd.Intn(120)))
		}
		rules = append(rules, rule)
	}
	ts.riskC.items = rules[:22]

	const users = 25
	dets := make(map[string][]*detection)
	confirmed := make(map[string]bool)
	var refs []*metav1.ObjectReference
	for i := range users {
		uid := fmt.Sprintf("uid-user-%d", i)
		for range 1 + rnd.Intn(12) {
			det := ts.insertDetection(t, &testDetection{
				rule:     rules[rnd.Intn(len(rules))],
				userUID:  uid,
				userName: fmt.Sprintf("user-%d", i),
				at:       testBase.Add(time.Duration(rnd.Intn(5*3600)) * time.Second),
			})
			dets[uid] = append(dets[uid], det)
			if rnd.Intn(10) == 0 {
				confirmed[det.item.Metadata.Uid] = true
				refs = append(refs, getDetectionRef(det))
			}
		}
	}
	_, err := ts.srv.triageDetection(ctx, &riskv1.TriageDetectionRequest{
		DetectionRefs: refs,
		Status:        riskv1.Detection_Status_Triage_INVESTIGATING,
		Verdict:       riskv1.Detection_Status_Triage_TRUE_POSITIVE,
		Reason:        "confirmed",
	}, testBase.Add(5*time.Hour))
	require.Nil(t, err, "%+v", err)

	behaviors := make(map[string]string)
	for i, rule := range rules {
		behaviors[rule.Metadata.Uid] = rule.Metadata.Uid
		if i < 22 && rule.Spec.Risk.Behavior != "" {
			behaviors[rule.Metadata.Uid] = rule.Spec.Risk.Behavior
		}
	}

	getWant := func(uid string, now time.Time) (uint32, *time.Time) {
		var items []*behaviorDetection
		for _, det := range dets[uid] {
			status := det.item.Status
			itm := &behaviorDetection{
				behavior:       behaviors[status.DetectionRuleRef.Uid],
				score:          status.BaseScore,
				scoreExpiresAt: unlimited,
			}
			if !confirmed[det.item.Metadata.Uid] {
				expiresAt := det.getExpiresAt()
				if !now.Before(expiresAt) {
					continue
				}
				lastMatchAt := status.LastMatchAt.AsTime()
				itm.score = riskutils.GetScore(status.BaseScore, lastMatchAt, det.decayInterval, now)
				itm.scoreExpiresAt = riskutils.GetScoreExpiresAt(status.BaseScore, lastMatchAt,
					det.decayInterval, expiresAt, now)
			}
			items = append(items, itm)
		}

		return getBehaviorScore(items)
	}

	for _, after := range []time.Duration{5, 6, 7, 9, 13, 20, 26, 29, 50, 80} {
		now := testBase.Add(after * time.Hour)
		list, err := ts.srv.doListEntityRisk(ts.ctx, &vriskv1.ListEntityRiskOptions{
			Common: &vmetav1.CommonListOptions{ItemsPerPage: 200},
		}, now)
		require.Nil(t, err, "%+v", err)

		scores := make(map[string]uint32)
		for i, item := range list.Items {
			uid := item.EntityRef.Uid
			scores[uid] = item.Score
			if i > 0 {
				assert.LessOrEqual(t, item.Score, list.Items[i-1].Score)
			}

			score, expiresAt := getWant(uid, now)
			require.NotNil(t, expiresAt, uid)
			assert.Equal(t, score, item.Score, uid)
			assert.Equal(t, score, getPointSum(item), uid)
			assert.Equal(t, int(item.ContributionCount), len(item.Contributions), uid)

			highest := item.Contributions[0]
			assert.Equal(t, highest.Score, highest.Points)
			assert.LessOrEqual(t, item.Score, highest.Score+riskutils.ScoreStep)
			assert.LessOrEqual(t, int(item.Level), int(highest.Level)+1)
			for _, c := range item.Contributions {
				assert.LessOrEqual(t, c.Score, highest.Score)
				if c.Score == highest.Score && highest.ScoreExpiresAt != nil {
					require.NotNil(t, c.ScoreExpiresAt)
					assert.False(t, c.ScoreExpiresAt.AsTime().After(highest.ScoreExpiresAt.AsTime()))
				}
			}

			if expiresAt.Equal(unlimited) {
				assert.Nil(t, item.ScoreExpiresAt, uid)
				continue
			}
			require.NotNil(t, item.ScoreExpiresAt, uid)
			assert.Equal(t, *expiresAt, item.ScoreExpiresAt.AsTime(), uid)

			before, _ := getWant(uid, expiresAt.Add(-time.Microsecond))
			assert.Equal(t, score, before, uid)
			after, _ := getWant(uid, *expiresAt)
			assert.LessOrEqual(t, after, score, uid)
			if score < min(highest.Score+riskutils.ScoreStep, riskutils.MaxScore) {
				assert.Less(t, after, score, uid)
			}
		}

		for uid := range dets {
			score, _ := getWant(uid, now)
			assert.Equal(t, score, scores[uid], uid)
		}
	}
}

func TestEntityRiskBehaviorUpdate(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(time.Minute)

	travel := newBehaviorRule("travel", 65, "unusual-location")
	country := newBehaviorRule("country", 40, "")
	denied := newBehaviorRule("denied", 40, "denied-access")
	ts.riskC.items = []*riskv1.DetectionRule{travel, country, denied}
	for _, rule := range ts.riskC.items {
		ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-alice", userName: "alice", at: testBase})
	}

	get := func() *riskv1.EntityRisk {
		ret := ts.listEntityRiskAt(t, now)
		require.Len(t, ret, 1)
		return ret[0]
	}

	risk := get()
	assert.Equal(t, uint32(77), risk.Score)
	assert.Equal(t, corev1.RiskState_CRITICAL, risk.Level)
	for _, c := range risk.Contributions {
		assert.Equal(t, map[string]string{
			"travel": "unusual-location", "country": "", "denied": "denied-access",
		}[c.DetectionRuleRef.Name], c.Behavior)
	}

	country.Spec.Risk.Behavior = "unusual-location"
	risk = get()
	assert.Equal(t, uint32(71), risk.Score)
	assert.Equal(t, corev1.RiskState_HIGH, risk.Level)
	assert.Equal(t, []uint32{65, 6, 0}, getPoints(risk))
	assert.Equal(t, "country", risk.Contributions[2].DetectionRuleRef.Name)
	assert.Equal(t, uint32(3), risk.ContributionCount)

	ts.riskC.items = []*riskv1.DetectionRule{country, denied}
	risk = get()
	assert.Equal(t, uint32(77), risk.Score)
	assert.Equal(t, "", risk.Contributions[0].Behavior)

	item, err := ts.srv.getEntityRiskSummary(ts.ctx, now)
	require.Nil(t, err)
	assert.Equal(t, uint32(77), item.MaxScore)
	assert.Equal(t, uint64(1), item.TotalLevelCritical)
	assert.Equal(t, uint64(3), item.TotalDetection)

	ts.setHighestOnly(true)
	item, err = ts.srv.getEntityRiskSummary(ts.ctx, now)
	require.Nil(t, err)
	assert.Equal(t, uint32(65), item.MaxScore)
	assert.Equal(t, uint64(1), item.TotalLevelHigh)
	assert.Equal(t, uint64(3), item.TotalDetection)
}

func TestBehaviorUpdateMerge(t *testing.T) {
	ts := newTestServer(t)
	rule := newBehaviorRule("rule", 40, "")

	getStart := func(rule *riskv1.DetectionRule) *detection {
		det := ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-alice", userName: "alice", at: testBase})
		return ts.getRow(t, det.item.Metadata.Uid)
	}
	getSweeper := func(rule *riskv1.DetectionRule, det *detection) *sweeper {
		sw := newSweeper(rule, "rev", testBase, 1, testBase.Add(time.Hour))
		sw.addRows([]*detection{det})
		sw.run([]*match{
			{
				groupKey: det.groupKey,
				at:       testBase.Add(time.Hour),
				firstAt:  testBase.Add(time.Hour),
				refs:     matchRefs{userUID: "uid-alice", userName: "alice"},
				status: &riskv1.Detection_Status{
					Type: &riskv1.Detection_Status_Threshold_{
						Threshold: &riskv1.Detection_Status_Threshold{Count: 1},
					},
				},
			},
		})
		return sw
	}

	det := getStart(rule)
	rule.Spec.Risk.Behavior = "denied-access"
	sw := getSweeper(rule, det)
	require.Len(t, sw.touched, 1)
	assert.False(t, sw.touched[0].isNew)
	assert.Equal(t, uint32(2), sw.touched[0].item.Status.MatchCount)

	det = getStart(rule)
	rule.Spec.Risk.BaseScore = 45
	sw = getSweeper(rule, det)
	require.Len(t, sw.touched, 1)
	assert.True(t, sw.touched[0].isNew)
}

func TestEntityRiskManual(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(time.Minute)

	alice := &corev1.User{Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"}, Spec: &corev1.User_Spec{}}
	ts.coreC.users = []*corev1.User{alice}
	ctx := ts.newActorCtx(t)

	rule := newBehaviorRule("rule", 40, "")
	ts.riskC.items = []*riskv1.DetectionRule{rule}
	ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-alice", userName: "alice", at: testBase})

	for range 5 {
		_, err := ts.srv.createDetection(ctx, &riskv1.CreateDetectionRequest{
			EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: "uid-alice"},
			Severity:  riskv1.Severity_HIGH,
			Reason:    "Reported",
		}, now)
		require.Nil(t, err, "%+v", err)
	}

	risk, err := ts.srv.getEntityRisk(ts.ctx, &riskv1.GetEntityRiskRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: "uid-alice"},
	}, now)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, uint32(71), risk.Score)
	assert.Equal(t, uint32(6), risk.ContributionCount)
	assert.Equal(t, []uint32{65, 6, 0, 0, 0, 0}, getPoints(risk))
	assert.Nil(t, risk.Contributions[0].ScoreExpiresAt)
	assert.Equal(t, testBase.Add(24*time.Hour), risk.ScoreExpiresAt.AsTime())
	assert.Nil(t, risk.ExpiresAt)

	risks := ts.listEntityRiskAt(t, testBase.Add(24*time.Hour))
	require.Len(t, risks, 1)
	assert.Equal(t, uint32(65), risks[0].Score)
	assert.Nil(t, risks[0].ScoreExpiresAt)
}

func TestEntityRiskManyContributions(t *testing.T) {
	ts := newTestServer(t)

	rule := newBehaviorRule("busy", 13, "")
	ts.riskC.items = append(ts.riskC.items, rule)
	for i := range 40 {
		ts.insertDetection(t, &testDetection{
			rule: rule, userUID: "uid-alice", userName: "alice", at: testBase.Add(time.Duration(i) * time.Second),
		})
	}
	for i := range 28 {
		rule := newBehaviorRule(fmt.Sprintf("rule-%d", i), 7, "")
		ts.riskC.items = append(ts.riskC.items, rule)
		ts.insertDetection(t, &testDetection{rule: rule, userUID: "uid-alice", userName: "alice", at: testBase})
	}

	risks := ts.listEntityRiskAt(t, testBase.Add(time.Minute))
	require.Len(t, risks, 1)
	assert.Equal(t, uint32(38), risks[0].Score)
	assert.Equal(t, uint32(38), getPointSum(risks[0]))
	assert.Equal(t, uint32(68), risks[0].ContributionCount)
	require.Len(t, risks[0].Contributions, maxEntityContributions)
	assert.Equal(t, append(append([]uint32{13}, slices.Repeat([]uint32{1}, 25)...), 0, 0, 0, 0), getPoints(risks[0]))
	assert.Equal(t, testBase.Add(39*time.Second+4*time.Hour), risks[0].Contributions[0].ScoreExpiresAt.AsTime())
	assert.Equal(t, testBase.Add(4*time.Hour), risks[0].ScoreExpiresAt.AsTime())
	for _, c := range risks[0].Contributions[26:] {
		assert.Equal(t, uint32(13), c.Score)
	}
}

func (ts *testServer) runTemplates(t *testing.T, names []string, logs []*templateLog) *riskv1.EntityRisk {
	t.Helper()

	now := testBase.Add(23 * time.Hour)
	var items []*riskv1.DetectionRule
	for _, tmpl := range riskutils.GetTemplates() {
		if !slices.Contains(names, tmpl.Name) {
			continue
		}
		rule := newTestRule(tmpl.Name, tmpl.Spec)
		items = append(items, rule)
		ts.activate(t, rule, testBase)
	}
	require.Len(t, items, len(names))
	ts.riskC.items = items

	ts.coreC.users = []*corev1.User{
		{
			Metadata: &metav1.Metadata{Uid: testRef("alice").Uid, Name: "alice"},
			Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN},
		},
	}
	require.Nil(t, ts.srv.syncUsers(ts.ctx))

	var records []*eventRecord
	for i, log := range logs {
		record := getEventRecord(log.toItem(uint64(i + 1)))
		require.NotNil(t, record)
		records = append(records, record)
	}
	ts.insert(t, records...)

	for _, rule := range items {
		require.Len(t, ts.runUntil(t, rule, now), 1, rule.Metadata.Name)
	}

	risks := ts.listEntityRiskAt(t, now)
	require.Len(t, risks, 1)
	assert.Equal(t, uint32(len(names)), risks[0].ContributionCount)

	return risks[0]
}

func TestEntityRiskTemplates(t *testing.T) {
	policyMatch := corev1.AccessLog_Entry_Common_Reason_POLICY_MATCH
	credential := corev1.Session_Status_Authentication_Info_CREDENTIAL

	denied := repeatLog(54, time.Second, func(i int) *templateLog {
		return newAccessLog("alice", fmt.Sprintf("svc-%d", max(0, i-49)), corev1.Service_Spec_HTTP).
			critical().denied(policyMatch).after(20 * time.Hour)
	})
	names := []string{"critical-service-denied-request-burst", "denied-access-breadth", "denied-request-burst"}

	ts := newTestServer(t)
	risk := ts.runTemplates(t, names, denied)
	assert.Equal(t, uint32(40), risk.Score)
	assert.Equal(t, corev1.RiskState_MEDIUM, risk.Level)
	for _, c := range risk.Contributions {
		assert.Equal(t, "denied-access", c.Behavior)
	}

	for _, rule := range ts.riskC.items {
		rule.Spec.Risk.Behavior = ""
	}
	assert.Equal(t, uint32(48), ts.listEntityRiskAt(t, testBase.Add(23*time.Hour))[0].Score)

	risk = newTestServer(t).runTemplates(t, append(names, "impossible-travel"), append(denied,
		newAuthLog("alice", credential).located("FR", 3215, 48.85, 2.35).after(18*time.Hour),
		newAuthLog("alice", credential).located("JP", 2516, 35.68, 139.69).after(19*time.Hour)))
	assert.Equal(t, uint32(71), risk.Score)
	assert.Equal(t, corev1.RiskState_HIGH, risk.Level)
	assert.Equal(t, []uint32{65, 6, 0, 0}, getPoints(risk))
	assert.True(t, pbutils.IsEqual(risk.Contributions[0].ScoreExpiresAt, risk.Contributions[0].ExpiresAt))

	travel := repeatLog(6, 24*time.Hour, func(_ int) *templateLog {
		return newAuthLog("alice", credential).located("FR", 3215, 48.85, 2.35).after(-102 * time.Hour)
	})
	travel = append(travel, newAuthLog("alice", credential).located("JP", 2516, 35.68, 139.69).after(19*time.Hour))

	ts = newTestServer(t)
	risk = ts.runTemplates(t, []string{"impossible-travel", "new-country"}, travel)
	assert.Equal(t, uint32(65), risk.Score)
	assert.Equal(t, []uint32{65, 0}, getPoints(risk))

	for _, rule := range ts.riskC.items {
		rule.Spec.Risk.Behavior = ""
	}
	assert.Equal(t, uint32(71), ts.listEntityRiskAt(t, testBase.Add(23*time.Hour))[0].Score)
}
