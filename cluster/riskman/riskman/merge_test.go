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
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (ts *testServer) runUntil(t *testing.T, rule *riskv1.DetectionRule, at time.Time) []*detection {
	t.Helper()

	ts.setWatermarks(t, at)
	for {
		ts.run(t, rule, at)
		if !ts.getRuleState(t, rule.Metadata.Uid).evaluatedThrough.Before(at) {
			return ts.getDetections(t, rule.Metadata.Uid)
		}
	}
}

func checkBuckets(t *testing.T, det *riskv1.Detection) {
	t.Helper()

	status := det.Status
	require.NotEmpty(t, status.MatchBuckets)

	var count uint32
	for i, bucket := range status.MatchBuckets {
		count += bucket.Count
		assert.NotZero(t, bucket.Count)
		assert.Equal(t, bucket.StartAt.AsTime().Truncate(time.Hour), bucket.StartAt.AsTime())
		if i > 0 {
			assert.True(t, status.MatchBuckets[i-1].StartAt.AsTime().Before(bucket.StartAt.AsTime()))
		}
	}

	assert.Equal(t, status.MatchCount, count)
	assert.Equal(t, status.FirstMatchAt.AsTime().Truncate(time.Hour), status.MatchBuckets[0].StartAt.AsTime())
	assert.Equal(t, status.LastMatchAt.AsTime().Truncate(time.Hour),
		status.MatchBuckets[len(status.MatchBuckets)-1].StartAt.AsTime())
}

func TestMergeOngoing(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	ts.activate(t, rule, testBase)

	var records []*eventRecord
	for i := range 25 {
		for j := range 4 {
			records = append(records, newTestAuth(
				testBase.Add(time.Duration(i)*time.Hour+time.Duration(j)*time.Minute), "alice", riskv1.Event_FAILURE, ""))
		}
	}
	ts.insert(t, records...)

	rows := ts.runUntil(t, rule, testBase.Add(25*time.Hour))
	require.Len(t, rows, 2)

	first, second := rows[0].item, rows[1].item
	assert.Equal(t, uint32(48), first.Status.MatchCount)
	assert.Len(t, first.Status.MatchBuckets, 24)
	for _, bucket := range first.Status.MatchBuckets {
		assert.Equal(t, uint32(2), bucket.Count)
	}
	assert.Equal(t, testBase.Add(24*time.Hour+2*time.Minute), first.Status.MergeExpiresAt.AsTime())
	assert.Equal(t, testBase.Add(24*time.Hour+2*time.Minute), second.Status.FirstMatchAt.AsTime())
	checkBuckets(t, first)
	checkBuckets(t, second)

	det, err := ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Uid: first.Metadata.Uid}, testBase.Add(25*time.Hour))
	require.Nil(t, err)
	assert.Len(t, det.Status.MatchBuckets, 24)
}

func TestMergeEvents(t *testing.T) {
	ts := newTestServer(t)

	type event struct {
		at     time.Duration
		record func(at time.Time) *eventRecord
	}

	failure := func(at time.Time) *eventRecord {
		return newTestAuth(at, "alice", riskv1.Event_FAILURE, "")
	}
	success := func(at time.Time) *eventRecord {
		return newTestAuth(at, "alice", riskv1.Event_SUCCESS, "")
	}
	located := func(country string, lat, lon float64) func(at time.Time) *eventRecord {
		return func(at time.Time) *eventRecord {
			return newTestLocatedAuth(at, "alice", country, lat, lon)
		}
	}
	repeat := func(at time.Duration, count int, record func(at time.Time) *eventRecord) []event {
		var ret []event
		for i := range count {
			ret = append(ret, event{at: at + time.Duration(i)*time.Second, record: record})
		}
		return ret
	}
	join := func(args ...[]event) []event {
		var ret []event
		for _, arg := range args {
			ret = append(ret, arg...)
		}
		return ret
	}
	getRange := func(from, to int) []int {
		var ret []int
		for i := from; i < to; i++ {
			ret = append(ret, i)
		}
		return ret
	}

	for i, itm := range []struct {
		name     string
		spec     *riskv1.DetectionRule_Spec
		events   []event
		expected []int
	}{
		{
			name:     "single",
			spec:     newFailureThresholdSpec(3),
			events:   repeat(0, 3, failure),
			expected: getRange(0, 3),
		},
		{
			name: "threshold",
			spec: newFailureThresholdSpec(3),
			events: join(repeat(0, 3, failure), repeat(20*time.Minute, 3, failure),
				repeat(40*time.Minute, 4, failure)),
			expected: append(getRange(0, 3), getRange(6, 10)...),
		},
		{
			name:     "limit",
			spec:     newFailureThresholdSpec(15),
			events:   join(repeat(0, 15, failure), repeat(30*time.Minute, 30, failure)),
			expected: append(getRange(5, 15), getRange(25, 45)...),
		},
		{
			name: "sequence",
			spec: newBruteForceSpec(),
			events: join(repeat(0, 3, failure), repeat(time.Minute, 1, success),
				repeat(40*time.Minute, 3, failure), repeat(41*time.Minute, 1, success)),
			expected: getRange(0, 8),
		},
		{
			name: "travel",
			spec: newTravelSpec(),
			events: join(repeat(0, 1, located("FR", 48.85, 2.35)), repeat(10*time.Minute, 1, located("JP", 35.67, 139.65)),
				repeat(20*time.Minute, 1, located("JP", 35.67, 139.65)), repeat(30*time.Minute, 1, located("BR", -23.55, -46.63))),
			expected: getRange(0, 4),
		},
		{
			name: "newValue",
			spec: newNewCountrySpec(),
			events: join(repeat(0, 1, located("FR", 48.85, 2.35)), repeat(20*time.Minute, 1, located("JP", 35.67, 139.65)),
				repeat(40*time.Minute, 1, located("BR", -23.55, -46.63))),
			expected: getRange(0, 3),
		},
	} {
		t.Run(itm.name, func(t *testing.T) {
			from := testBase.Add(time.Duration(i) * 45 * 24 * time.Hour)
			if nv := itm.spec.GetNewValue(); nv != nil {
				nv.MinActiveDays = 1
				ts.insert(t, newTestLocatedAuth(from.Add(-5*24*time.Hour), "alice", "US", 40.71, -74))
			}
			rule := newTestRule(itm.name, itm.spec)
			ts.activate(t, rule, from)

			var ids []string
			for _, ev := range itm.events {
				at := from.Add(ev.at)
				record := ev.record(at)
				ids = append(ids, record.ev.Id)
				ts.insert(t, record)
				if ev.at > 0 {
					ts.runUntil(t, rule, at.Add(time.Millisecond))
				}
			}

			var expected []string
			for _, idx := range itm.expected {
				expected = append(expected, ids[idx])
			}
			rows := ts.runUntil(t, rule, from.Add(time.Hour))
			require.Len(t, rows, 1)
			assert.Equal(t, expected, getIDs(ts.listEvents(t, rows[0].item.Metadata.Uid)))

			resp, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
				Spec: itm.spec,
				From: pbutils.Timestamp(from),
				To:   pbutils.Timestamp(from.Add(time.Hour)),
			}, from.Add(time.Hour))
			require.Nil(t, err, "%+v", err)
			require.Len(t, resp.Items, 1)
			assert.True(t, pbutils.IsEqual(
				&riskv1.Detection_Status{MatchBuckets: rows[0].item.Status.MatchBuckets},
				&riskv1.Detection_Status{MatchBuckets: resp.Items[0].Status.MatchBuckets}))
			checkBuckets(t, resp.Items[0])
		})
	}
}

func TestMergeSettings(t *testing.T) {
	for i, itm := range []struct {
		update func(rule *riskv1.DetectionRule)
		isSame bool
	}{
		{update: func(rule *riskv1.DetectionRule) {}, isSame: true},
		{update: func(rule *riskv1.DetectionRule) { rule.Spec.MitreTechniqueIDs = []string{"T1078"} }, isSame: true},
		{update: func(rule *riskv1.DetectionRule) { rule.Spec.MergePeriod = minutes(120) }, isSame: true},
		{update: func(rule *riskv1.DetectionRule) { rule.Metadata.DisplayName = "other" }, isSame: true},
		{update: func(rule *riskv1.DetectionRule) { rule.Spec.Risk.BaseScore = 65 }, isSame: true},
		{update: func(rule *riskv1.DetectionRule) { rule.Spec.Risk.Duration = minutes(24 * 60) }, isSame: true},
		{update: func(rule *riskv1.DetectionRule) { rule.Spec.Mode = modeSignal }},
		{update: func(rule *riskv1.DetectionRule) { rule.Spec.Severity = riskv1.Severity_CRITICAL }},
		{update: func(rule *riskv1.DetectionRule) { rule.Spec.Confidence = 20 }},
		{update: func(rule *riskv1.DetectionRule) { rule.Spec.Risk.BaseScore = 55 }},
		{update: func(rule *riskv1.DetectionRule) { rule.Spec.Risk.Target = riskv1.EntityRisk_KIND_UNSET }},
		{update: func(rule *riskv1.DetectionRule) { rule.Spec.Risk.Duration = minutes(120) }},
		{update: func(rule *riskv1.DetectionRule) { rule.Spec.Risk.DecayInterval = minutes(30) }},
	} {
		t.Run(fmt.Sprintf("%d", i), func(t *testing.T) {
			ts := newTestServer(t)
			rule := newModeRule("failures", modeAlert, riskv1.Severity_HIGH)
			rule.Spec.GetThreshold().MinCount = 1
			rule.Spec.Risk = &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER}
			ts.activate(t, rule, testBase)

			raise := func(offset time.Duration, at time.Duration) []*detection {
				ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, ""))
				return ts.runUntil(t, rule, testBase.Add(at*time.Minute))
			}

			raise(1, 2)
			rows := raise(3, 4)
			require.Len(t, rows, 1)

			itm.update(rule)
			raise(5, 6)
			rows = raise(7, 8)
			if itm.isSame {
				require.Len(t, rows, 1)
				assert.Equal(t, uint32(4), rows[0].item.Status.MatchCount)
				return
			}

			require.Len(t, rows, 2)
			assert.Equal(t, uint32(2), rows[0].item.Status.MatchCount)
			assert.Equal(t, uint32(2), rows[1].item.Status.MatchCount)

			rows = raise(2, 9)
			require.Len(t, rows, 2)
			assert.Equal(t, uint32(3), rows[0].item.Status.MatchCount)
			assert.Equal(t, testBase.Add(3*time.Minute), rows[0].item.Status.LastMatchAt.AsTime())
			assert.Equal(t, uint32(2), rows[1].item.Status.MatchCount)
		})
	}
}

func TestMergeLate(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(1))
	ts.activate(t, rule, testBase)

	insert := func(offset time.Duration) {
		ts.insert(t, newTestAuth(testBase.Add(offset*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}
	for i := range 30 {
		insert(time.Duration(i * 10))
	}
	rows := ts.runUntil(t, rule, testBase.Add(295*time.Minute))
	require.Len(t, rows, 1)
	assert.Equal(t, uint32(30), rows[0].item.Status.MatchCount)
	before := rows[0]

	_, err := ts.srv.db.Exec(`DELETE FROM event WHERE ts < ?`, testBase.Add(3*time.Hour))
	require.Nil(t, err)

	insert(275)
	rows = ts.runUntil(t, rule, testBase.Add(296*time.Minute))
	require.Len(t, rows, 1)
	assert.Equal(t, uint32(31), rows[0].item.Status.MatchCount)
	assert.Equal(t, testBase, rows[0].item.Status.FirstMatchAt.AsTime())
	assert.Equal(t, testBase.Add(290*time.Minute), rows[0].item.Status.LastMatchAt.AsTime())
	assert.Equal(t, getIDs(before.firstEvents), getIDs(rows[0].firstEvents))
	assert.Equal(t, uint32(7), rows[0].item.Status.MatchBuckets[4].Count)
	checkBuckets(t, rows[0].item)
	assert.Equal(t, before.item.Metadata.Uid, rows[0].item.Metadata.Uid)

	insert(294)
	insert(296)
	rows = ts.runUntil(t, rule, testBase.Add(300*time.Minute))
	require.Len(t, rows, 1)
	assert.Equal(t, uint32(33), rows[0].item.Status.MatchCount)
	assert.Equal(t, testBase.Add(296*time.Minute), rows[0].item.Status.LastMatchAt.AsTime())
	checkBuckets(t, rows[0].item)
}

func TestGetRebuild(t *testing.T) {
	rule := newTestRule("failures", newFailureThresholdSpec(1))
	sequence := newTestRule("sequence", newBruteForceSpec())
	newValue := newTestRule("newValue", newNewCountrySpec())

	matches := func() []*match {
		var ret []*match
		for _, offset := range []time.Duration{10, 20, 70, 80, 200} {
			ret = append(ret, newTestMatch("alice", offset*time.Minute))
		}
		return ret
	}
	gap := func(from, to time.Duration) []*gapRange {
		return []*gapRange{{from: testBase.Add(from * time.Minute), to: testBase.Add(to * time.Minute)}}
	}

	for i, itm := range []struct {
		rule *riskv1.DetectionRule
		late time.Duration
		gaps []*gapRange
		from time.Duration
		kept int
	}{
		{rule: rule, late: 5, from: 10},
		{rule: rule, late: 75, from: 10},
		{rule: rule, late: 119, from: 10},
		{rule: rule, late: 120, from: 60, kept: 1},
		{rule: rule, late: 210, from: 60, kept: 1},
		{rule: rule, late: 240, from: 180, kept: 2},
		{rule: rule, late: 240, gaps: gap(200, 210), from: 180, kept: 2},
		{rule: sequence, late: 240, from: 180, kept: 2},
		{rule: sequence, late: 240, gaps: gap(160, 165), from: 60, kept: 1},
		{rule: sequence, late: 240, gaps: gap(50, 160), from: 10},
		{rule: newValue, late: 240, from: 10},
	} {
		sw := newSweeper(itm.rule, "rev", testBase, 100, testBase.Add(6*time.Hour))
		sw.run(matches())
		require.Len(t, sw.touched, 1)

		row := sw.touched[0]
		row.rangeEnd = row.item.Status.MergeExpiresAt.AsTime()
		sw = newSweeper(itm.rule, "rev", testBase.Add(6*time.Hour), 100, testBase.Add(6*time.Hour))
		sw.gaps = itm.gaps
		sw.setLate("alice", testBase.Add(itm.late*time.Minute))
		sw.addRows([]*detection{row})
		from, kept := sw.getRebuild(sw.groups["alice"], row)
		assert.Equal(t, testBase.Add(itm.from*time.Minute), from, "%d", i)
		assert.Equal(t, itm.kept, kept, "%d", i)
	}
}

func TestMergeLateRandom(t *testing.T) {
	const span = 6 * 60

	users := []string{"alice", "bob", "carol"}
	places := []struct {
		country string
		lat     float64
		lon     float64
	}{
		{country: "FR", lat: 48.85, lon: 2.35},
		{country: "JP", lat: 35.67, lon: 139.65},
		{country: "BR", lat: -23.55, lon: -46.63},
	}

	for name, spec := range map[string]*riskv1.DetectionRule_Spec{
		"threshold": newFailureThresholdSpec(3),
		"sequence":  newBruteForceSpec(),
		"travel":    newTravelSpec(),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := rand.New(rand.NewSource(7))
			ts, expected := newTestServer(t), newTestServer(t)
			rule := newTestRule(name, spec)
			ts.activate(t, rule, testBase)
			expected.activate(t, rule, testBase)

			arrivals := make(map[int][]*eventRecord)
			var all []*eventRecord
			for i := range 500 {
				at := testBase.Add(time.Duration(r.Intn(span*60)) * time.Second)
				user := users[i%len(users)]
				outcome := riskv1.Event_FAILURE
				if r.Intn(4) == 0 {
					outcome = riskv1.Event_SUCCESS
				}
				record := newTestAuth(at, user, outcome, "")
				if name == "travel" {
					place := places[0]
					if r.Intn(8) == 0 {
						place = places[r.Intn(len(places))]
					}
					record = newTestLocatedAuth(at, user, place.country, place.lat, place.lon)
				}

				arrival := int(at.Sub(testBase) / (15 * time.Minute))
				if r.Intn(10) == 0 {
					arrival += r.Intn(4)
				}
				arrivals[arrival] = append(arrivals[arrival], record)
				all = append(all, record)
			}

			for i := range span/15 + 4 {
				if records := arrivals[i]; len(records) > 0 {
					ts.insert(t, records...)
				}
				ts.runUntil(t, rule, testBase.Add(time.Duration(i+1)*15*time.Minute))
			}

			expected.insert(t, all...)
			end := testBase.Add((span + 60) * time.Minute)
			expectedRows := expected.runUntil(t, rule, end)

			byUser := make(map[string]*detection)
			for _, row := range ts.getDetections(t, rule.Metadata.Uid) {
				if !row.isRetracted {
					assert.Nil(t, byUser[row.item.Status.UserRef.Uid])
					byUser[row.item.Status.UserRef.Uid] = row
				}
			}
			require.Len(t, expectedRows, len(byUser))
			require.NotEmpty(t, byUser)

			for _, row := range expectedRows {
				det := byUser[row.item.Status.UserRef.Uid]
				require.NotNil(t, det)
				checkBuckets(t, det.item)
				assert.Greater(t, len(det.item.Status.MatchBuckets), 2)
				assert.True(t, pbutils.IsEqual(
					&riskv1.Detection_Status{
						FirstMatchAt: row.item.Status.FirstMatchAt,
						LastMatchAt:  row.item.Status.LastMatchAt,
						MatchCount:   row.item.Status.MatchCount,
						MatchBuckets: row.item.Status.MatchBuckets,
						Type:         row.item.Status.Type,
					}, &riskv1.Detection_Status{
						FirstMatchAt: det.item.Status.FirstMatchAt,
						LastMatchAt:  det.item.Status.LastMatchAt,
						MatchCount:   det.item.Status.MatchCount,
						MatchBuckets: det.item.Status.MatchBuckets,
						Type:         det.item.Status.Type,
					}), "%s\n%s", row.item.Status, det.item.Status)
				assert.Equal(t, getIDs(row.getEvents()), getIDs(det.getEvents()))
			}
		})
	}
}

func TestEvaluateGroups(t *testing.T) {
	ts := newTestServer(t)

	var records []*eventRecord
	for _, user := range []string{"alice", "bob"} {
		for i := range 3 {
			for _, ip := range []string{"203.0.113.1", "203.0.113.2"} {
				records = append(records, newTestAuth(testBase.Add(time.Duration(i)*time.Second), user, riskv1.Event_FAILURE, ip))
			}
		}
	}
	ts.insert(t, records...)

	spec := newFailureThresholdSpec(3)
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_USER, riskv1.Event_SOURCE_IP}

	getKeys := func(groups ...string) []string {
		var ret []string
		matches, err := ts.srv.evaluate(ts.ctx, ts.srv.db, spec, nil, nil, testBase, testBase.Add(time.Minute), groups...)
		require.Nil(t, err, "%+v", err)
		for _, m := range matches {
			ret = append(ret, m.groupKey)
		}
		return ret
	}

	assert.Len(t, getKeys(), 4)
	keys := []string{
		getGroupKeyFromValues([]string{"uid-alice", "203.0.113.2"}),
		getGroupKeyFromValues([]string{"uid-bob", "203.0.113.1"}),
	}
	assert.ElementsMatch(t, keys, getKeys(keys...))
	assert.Equal(t, keys[:1], getKeys(keys[0]))
	assert.Len(t, getKeys(getGroupKeyFromValues([]string{"uid-carol", "203.0.113.1"})), 0)
}

func TestDetectionTimeRange(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(1))
	ts.riskC.items = []*riskv1.DetectionRule{rule}
	ts.activate(t, rule, testBase)

	for i := range 11 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(i)*30*time.Minute), "alice", riskv1.Event_FAILURE, ""))
	}
	now := testBase.Add(301 * time.Minute)
	require.Len(t, ts.runUntil(t, rule, now), 1)

	for i, itm := range []struct {
		from     time.Duration
		to       time.Duration
		expected int
	}{
		{from: -60, to: 0},
		{from: -60, to: 1, expected: 1},
		{from: 120, to: 180, expected: 1},
		{from: 240, to: 360, expected: 1},
		{from: 300, to: 360, expected: 1},
		{from: 301, to: 360},
	} {
		from, to := pbutils.Timestamp(testBase.Add(itm.from*time.Minute)), pbutils.Timestamp(testBase.Add(itm.to*time.Minute))

		itemList, err := ts.srv.doListDetection(ts.ctx, &vriskv1.ListDetectionOptions{
			Common: &vmetav1.CommonListOptions{From: from, To: to},
		}, now)
		require.Nil(t, err, "%+v", err)
		assert.Len(t, itemList.Items, itm.expected, "%d", i)

		summary, err := ts.srv.getDetectionSummary(ts.ctx, &vriskv1.GetDetectionSummaryRequest{
			Common: &vmetav1.CommonSummaryOptions{From: from, To: to},
		}, now)
		require.Nil(t, err, "%+v", err)
		assert.Equal(t, uint64(itm.expected), summary.TotalNumber, "%d", i)

		top, err := ts.srv.listDetectionTop(ts.ctx, &vriskv1.ListDetectionTopRequest{
			Dimension: vriskv1.ListDetectionTopRequest_USER, From: from, To: to,
		}, now)
		require.Nil(t, err, "%+v", err)
		assert.Len(t, top.Items, itm.expected, "%d", i)
	}

	res, err := ts.srv.getDetectionDataPoint(ts.ctx, &vriskv1.GetDetectionDataPointRequest{
		From:     pbutils.Timestamp(testBase.Add(-time.Hour)),
		To:       pbutils.Timestamp(testBase.Add(6 * time.Hour)),
		Interval: minutes(60),
	}, now)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, int64(1), getDataPointSum(res.Datapoints))
}
