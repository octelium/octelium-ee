// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func newTestMatch(groupKey string, offset time.Duration) *match {
	return &match{
		groupKey: groupKey,
		at:       testBase.Add(offset),
		firstAt:  testBase.Add(offset),
		refs:     matchRefs{userUID: "uid-" + groupKey, userName: groupKey},
		eventIDs: []string{fmt.Sprintf("%s-%d", groupKey, offset)},
		status: &riskv1.Detection_Status{
			Type: &riskv1.Detection_Status_Threshold_{
				Threshold: &riskv1.Detection_Status_Threshold{Count: 3},
			},
		},
	}
}

func newPartialMatch(groupKey string, offset time.Duration) *match {
	ret := newTestMatch(groupKey, offset)
	ret.isPartial = true
	return ret
}

func (ts *testServer) saveRows(t *testing.T, rows []*detection, now time.Time) {
	t.Helper()

	var items []*savedDetection
	for _, row := range rows {
		items = append(items, &savedDetection{det: row})
	}

	require.Nil(t, ts.srv.withTx(ts.ctx, func(tx *sql.Tx) error {
		return ts.srv.saveDetections(ts.ctx, tx, items, now)
	}))
}

func (ts *testServer) loadRows(t *testing.T, ruleUID string, keys []string, after time.Time) []*detection {
	t.Helper()

	ret, err := loadGroupRows(ts.ctx, ts.srv.db, ruleUID, "rev", keys, after)
	require.Nil(t, err)
	return ret
}

func TestSweeper(t *testing.T) {
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	rule.Spec.MergePeriod = minutes(60)
	now := testBase.Add(2 * time.Hour)

	t.Run("merge", func(t *testing.T) {
		sw := newSweeper(rule, "rev", testBase, 100, now)
		sw.run([]*match{
			newTestMatch("alice", 0),
			newTestMatch("bob", time.Minute),
			newTestMatch("alice", 59*time.Minute),
			newTestMatch("alice", time.Hour),
		})

		require.Len(t, sw.touched, 3)
		alice := sw.touched[0]
		assert.Equal(t, testBase, alice.item.Status.FirstMatchAt.AsTime())
		assert.Equal(t, testBase.Add(59*time.Minute), alice.item.Status.LastMatchAt.AsTime())
		assert.Equal(t, uint32(2), alice.item.Status.MatchCount)
		assert.Equal(t, testBase.Add(time.Hour), alice.item.Status.MergeExpiresAt.AsTime())
		assert.Equal(t, testBase.Add(59*time.Minute+24*time.Hour), alice.item.Status.ExpiresAt.AsTime())
		assert.Equal(t, []string{"alice-3540000000000"}, alice.eventIDs)
		assert.Equal(t, now, alice.item.Status.ActiveAt.AsTime())
		assert.Equal(t, riskv1.Detection_Status_Triage_OPEN, alice.item.Status.Triage.Status)
		assert.Equal(t, "uid-alice", alice.item.Status.UserRef.Uid)
		assert.Equal(t, uint32(65), alice.item.Status.BaseScore)
		assert.Equal(t, testBase.Add(time.Hour), sw.touched[1].item.Status.FirstMatchAt.AsTime())
		assert.Equal(t, "uid-bob", sw.touched[2].item.Status.UserRef.Uid)
		assert.Equal(t, rule.Metadata.Uid, alice.item.Status.DetectionRuleRef.Uid)
	})

	t.Run("expired", func(t *testing.T) {
		spec := newFailureThresholdSpec(3)
		spec.Risk = &riskv1.DetectionRule_Spec_Risk{Duration: minutes(5)}
		sw := newSweeper(newTestRule("failures", spec), "rev", testBase, 100, now)
		sw.run([]*match{
			newTestMatch("alice", 0),
			newTestMatch("alice", 4*time.Minute),
			newTestMatch("alice", 10*time.Minute),
		})

		require.Len(t, sw.touched, 2)
		assert.Equal(t, uint32(2), sw.touched[0].item.Status.MatchCount)
		assert.Equal(t, riskv1.Detection_Status_EXPIRED, sw.touched[0].getState(now))
		assert.Nil(t, sw.touched[0].item.Status.ActiveAt)
		assert.Nil(t, sw.touched[1].item.Status.ActiveAt)
	})

	t.Run("partial", func(t *testing.T) {
		sw := newSweeper(rule, "rev", testBase, 100, now)
		sw.run([]*match{
			newPartialMatch("alice", 0),
			newTestMatch("alice", time.Minute),
			newPartialMatch("alice", 2*time.Minute),
		})

		require.Len(t, sw.touched, 1)
		det := sw.touched[0]
		assert.False(t, det.item.Status.IsPartial)
		assert.Equal(t, uint32(3), det.item.Status.MatchCount)
		assert.Equal(t, testBase.Add(time.Minute), det.item.Status.LastMatchAt.AsTime())
		assert.Equal(t, riskv1.Detection_Status_ACTIVE, det.getState(now))

		sw = newSweeper(rule, "rev", testBase, 100, now)
		sw.run([]*match{newPartialMatch("bob", 0)})
		require.Len(t, sw.touched, 1)
		assert.Equal(t, riskv1.Detection_Status_PARTIAL, sw.touched[0].getState(now))
		assert.Nil(t, sw.touched[0].item.Status.ActiveAt)
	})

	t.Run("limit", func(t *testing.T) {
		sw := newSweeper(rule, "rev", testBase, 2, now)
		sw.run([]*match{
			newTestMatch("alice", 0),
			newTestMatch("bob", 0),
			newTestMatch("carol", 0),
			newTestMatch("alice", time.Minute),
			newTestMatch("dave", 0),
		})

		assert.Len(t, sw.touched, 2)
		assert.Equal(t, uint64(2), sw.dropped)
		assert.Equal(t, uint32(2), sw.touched[0].item.Status.MatchCount)
	})

	t.Run("newValue", func(t *testing.T) {
		newValue := func(offset time.Duration, country string) *match {
			ret := newTestMatch("alice", offset)
			ret.status = &riskv1.Detection_Status{
				Type: &riskv1.Detection_Status_NewValue_{
					NewValue: &riskv1.Detection_Status_NewValue{
						Values: []*riskv1.Detection_Status_NewValue_Value{
							{
								Fields: []*riskv1.Detection_Status_FieldValue{
									{Field: riskv1.Event_COUNTRY, Value: country},
								},
								SeenAt: pbutils.Timestamp(testBase.Add(offset)),
							},
						},
					},
				},
			}
			return ret
		}

		sw := newSweeper(newTestRule("countries", newNewCountrySpec()), "rev", testBase, 100, now)
		sw.run([]*match{
			newValue(0, "FR"),
			newValue(time.Minute, "DE"),
			newValue(2*time.Minute, "FR"),
		})

		require.Len(t, sw.touched, 1)
		det := sw.touched[0]
		assert.Equal(t, []string{"FR", "DE"}, getNewValues(det.item))
		assert.Len(t, det.eventIDs, 3)
		assert.Equal(t, uint32(3), det.item.Status.MatchCount)
	})

	t.Run("manyGroups", func(t *testing.T) {
		sw := newSweeper(rule, "rev", testBase, maxPreviewDetections, now)

		var matches []*match
		for i := range 20000 {
			matches = append(matches, newTestMatch(fmt.Sprintf("g-%d", i), 0))
		}

		startedAt := time.Now()
		sw.run(matches)
		assert.Len(t, sw.touched, 20000)
		assert.Less(t, time.Since(startedAt), 5*time.Second)
	})
}

func TestSweeperRows(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(3))
	rule.Spec.MergePeriod = minutes(60)
	uid := rule.Metadata.Uid
	now := testBase.Add(2 * time.Hour)

	sw := newSweeper(rule, "rev", testBase, 100, now)
	sw.run([]*match{
		newTestMatch("alice", 0),
		newTestMatch("alice", 10*time.Minute),
		newTestMatch("alice", 70*time.Minute),
		newTestMatch("bob", 0),
	})
	require.Len(t, sw.touched, 3)
	ts.saveRows(t, sw.getChanged(), now)

	frontier := testBase.Add(80 * time.Minute)

	t.Run("covered", func(t *testing.T) {
		rows := ts.loadRows(t, uid, []string{"alice", "bob"}, frontier)
		require.Len(t, rows, 2)

		sw := newSweeper(rule, "rev", frontier, 100, now)
		sw.addRows(rows)
		sw.run([]*match{
			newTestMatch("alice", 75*time.Minute),
			newTestMatch("alice", 85*time.Minute),
			newTestMatch("bob", 90*time.Minute),
		})

		changed := sw.getChanged()
		require.Len(t, changed, 2)
		assert.Equal(t, uint32(2), changed[0].item.Status.MatchCount)
		assert.Equal(t, testBase.Add(85*time.Minute), changed[0].item.Status.LastMatchAt.AsTime())
		assert.True(t, changed[1].isNew)
		assert.Equal(t, testBase.Add(90*time.Minute), changed[1].item.Status.FirstMatchAt.AsTime())
	})

	t.Run("rebuild", func(t *testing.T) {
		sw := newSweeper(rule, "rev", frontier, 100, now)
		sw.setLate("alice", testBase.Add(5*time.Minute))
		sw.addRows(ts.loadRows(t, uid, []string{"alice"}, testBase.Add(5*time.Minute)))

		require.Len(t, sw.groups["alice"].rows, 2)
		assert.Equal(t, testBase, sw.getRunFrom(frontier))

		sw.run([]*match{
			newTestMatch("alice", 0),
			newTestMatch("alice", 5*time.Minute),
		})

		changed := sw.getChanged()
		require.Len(t, changed, 2)
		first, second := changed[0], changed[1]
		assert.False(t, first.isRetracted)
		assert.Equal(t, uint32(2), first.item.Status.MatchCount)
		assert.Equal(t, testBase.Add(5*time.Minute), first.item.Status.LastMatchAt.AsTime())
		assert.NotNil(t, first.oldItem)

		assert.True(t, second.isRetracted)
		assert.Equal(t, riskv1.Detection_Status_RETRACTED, second.getState(now))
		assert.Equal(t, testBase.Add(70*time.Minute), second.item.Status.FirstMatchAt.AsTime())
	})

	t.Run("rebuildOutside", func(t *testing.T) {
		sw := newSweeper(rule, "rev", frontier, 100, now)
		sw.setLate("alice", testBase.Add(65*time.Minute))
		sw.addRows(ts.loadRows(t, uid, []string{"alice"}, testBase.Add(65*time.Minute)))

		sw.run([]*match{
			newTestMatch("alice", 131*time.Minute),
		})

		changed := sw.getChanged()
		require.Len(t, changed, 2)
		assert.True(t, changed[0].isRetracted)
		assert.Equal(t, testBase.Add(70*time.Minute), changed[0].anchorAt)
		assert.True(t, changed[1].isNew)
		assert.Equal(t, testBase.Add(131*time.Minute), changed[1].item.Status.FirstMatchAt.AsTime())
	})

	t.Run("pull", func(t *testing.T) {
		sw := newSweeper(rule, "rev", frontier, 100, now)
		sw.setLate("alice", testBase.Add(-5*time.Minute))
		sw.addRows(ts.loadRows(t, uid, []string{"alice"}, testBase.Add(-5*time.Minute)))
		assert.Equal(t, testBase.Add(-5*time.Minute), sw.getRunFrom(frontier))

		sw.run([]*match{
			newTestMatch("alice", -5*time.Minute),
			newTestMatch("alice", 0),
			newTestMatch("alice", 10*time.Minute),
			newTestMatch("alice", 70*time.Minute),
		})

		changed := sw.getChanged()
		require.Len(t, changed, 1)
		assert.False(t, changed[0].isNew)
		assert.Equal(t, testBase, changed[0].anchorAt)
		assert.Equal(t, testBase.Add(-5*time.Minute), changed[0].item.Status.FirstMatchAt.AsTime())
		assert.Equal(t, testBase.Add(10*time.Minute), changed[0].item.Status.LastMatchAt.AsTime())
		assert.Equal(t, uint32(3), changed[0].item.Status.MatchCount)
	})

	t.Run("sealed", func(t *testing.T) {
		rows := ts.loadRows(t, uid, []string{"bob"}, testBase)
		require.Len(t, rows, 1)
		rows[0].item.Status.ClosedAt = pbutils.Timestamp(testBase.Add(time.Minute))
		rows[0].item.Status.Triage.Status = riskv1.Detection_Status_Triage_CLOSED

		sw := newSweeper(rule, "rev", frontier, 100, now)
		sw.setLate("bob", testBase)
		sw.addRows(rows)
		sw.run([]*match{
			newTestMatch("bob", 30*time.Minute),
			newTestMatch("bob", 40*time.Minute),
		})

		assert.Len(t, sw.getChanged(), 0)

		sw = newSweeper(rule, "rev", testBase.Add(20*time.Minute), 100, now)
		sw.addRows(rows)
		sw.run([]*match{
			newTestMatch("bob", 30*time.Minute),
		})

		changed := sw.getChanged()
		require.Len(t, changed, 1)
		assert.True(t, changed[0].isNew)

		sw = newSweeper(rule, "rev", frontier, 100, now)
		sw.setLate("bob", testBase.Add(-10*time.Minute))
		sw.addRows(rows)
		sw.run([]*match{
			newTestMatch("bob", -10*time.Minute),
		})
		assert.Len(t, sw.getChanged(), 0)

		sw = newSweeper(rule, "rev", frontier, 100, now)
		sw.setLate("bob", testBase.Add(-61*time.Minute))
		sw.addRows(rows)
		sw.run([]*match{
			newTestMatch("bob", -61*time.Minute),
		})
		changed = sw.getChanged()
		require.Len(t, changed, 1)
		assert.True(t, changed[0].isNew)
	})
}

func TestDetectionState(t *testing.T) {
	now := testBase.Add(time.Hour)
	newDet := func() *detection {
		return &detection{
			item: &riskv1.Detection{
				Status: &riskv1.Detection_Status{
					LastMatchAt: pbutils.Timestamp(testBase),
					Triage:      &riskv1.Detection_Status_Triage{Status: riskv1.Detection_Status_Triage_OPEN},
				},
			},
			duration: 2 * time.Hour,
		}
	}

	det := newDet()
	assert.Equal(t, riskv1.Detection_Status_ACTIVE, det.getState(now))
	det.item.Status.IsPartial = true
	assert.Equal(t, riskv1.Detection_Status_PARTIAL, det.getState(now))
	assert.Equal(t, riskv1.Detection_Status_EXPIRED, det.getState(testBase.Add(2*time.Hour)))
	det.item.Status.Retirement = &riskv1.Detection_Status_Retirement{
		Reason: riskv1.Detection_Status_Retirement_REVISED,
	}
	assert.Equal(t, riskv1.Detection_Status_RETIRED, det.getState(now))
	det.item.Status.Triage.Status = riskv1.Detection_Status_Triage_CLOSED
	assert.Equal(t, riskv1.Detection_Status_CLOSED, det.getState(now))
	det.isRetracted = true
	assert.Equal(t, riskv1.Detection_Status_RETRACTED, det.getState(now))

	det = newDet()
	det.item.Status.BaseScore = 65
	det.decayInterval = 20 * time.Minute

	status := det.getProto(now).Status
	assert.Equal(t, uint32(1), status.Score)
	assert.Equal(t, corev1.RiskState_LOW, status.Level)
	assert.Equal(t, testBase.Add(2*time.Hour), status.ScoreExpiresAt.AsTime())

	status = det.getProto(testBase.Add(30 * time.Minute)).Status
	assert.Equal(t, uint32(40), status.Score)
	assert.Equal(t, corev1.RiskState_MEDIUM, status.Level)
	assert.Equal(t, testBase.Add(40*time.Minute), status.ScoreExpiresAt.AsTime())

	det.item.Status.IsPartial = true
	status = det.getProto(testBase.Add(30 * time.Minute)).Status
	assert.Equal(t, uint32(0), status.Score)
	assert.Nil(t, status.ScoreExpiresAt)
}

func TestGetDetectionName(t *testing.T) {
	name := getDetectionName("rule")
	assert.True(t, strings.HasPrefix(name, "rule-"))
	assert.Len(t, name, len("rule-")+detectionNameRandom)

	name = getDetectionName(strings.Repeat("a", 26) + "-" + strings.Repeat("b", 9))
	assert.Equal(t, strings.Repeat("a", 26)+"-", name[:27])
	assert.Len(t, name, 26+1+detectionNameRandom)

	name = getDetectionName(strings.Repeat("c", 40))
	assert.Len(t, name, maxDetectionNamePrefix+1+detectionNameRandom)

	name = getRandomName(manualDetectionPrefix, maxDetectionNamePrefix)
	assert.True(t, strings.HasPrefix(name, "manual-"))
	assert.Len(t, name, len("manual-")+detectionNameRandom)
}

func TestSaveDetections(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(time.Hour)

	get := func(uid string) *riskv1.Detection {
		ret, err := ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Uid: uid}, now)
		require.Nil(t, err)
		return ret
	}

	for i, status := range []*riskv1.Detection_Status{
		{
			Type: &riskv1.Detection_Status_Threshold_{
				Threshold: &riskv1.Detection_Status_Threshold{
					Count: 10,
					DistinctCounts: []*riskv1.Detection_Status_Threshold_DistinctCount{
						{Field: riskv1.Event_SERVICE, Count: 4},
					},
					WindowStartAt: pbutils.Timestamp(testBase),
				},
			},
		},
		{
			Type: &riskv1.Detection_Status_Sequence_{
				Sequence: &riskv1.Detection_Status_Sequence{FirstCount: 10, FirstAt: pbutils.Timestamp(testBase)},
			},
		},
		{
			Type: &riskv1.Detection_Status_NewValue_{
				NewValue: &riskv1.Detection_Status_NewValue{
					Values: []*riskv1.Detection_Status_NewValue_Value{
						{
							Fields: []*riskv1.Detection_Status_FieldValue{{Field: riskv1.Event_COUNTRY, Value: "FR"}},
							SeenAt: pbutils.Timestamp(testBase),
						},
					},
				},
			},
		},
		{
			Type: &riskv1.Detection_Status_ImpossibleTravel_{
				ImpossibleTravel: &riskv1.Detection_Status_ImpossibleTravel{
					From: &riskv1.Detection_Status_ImpossibleTravel_Location{
						CreatedAt:   pbutils.Timestamp(testBase),
						SourceIP:    "203.0.113.7",
						Country:     "FR",
						Coordinates: &corev1.GeoIP_Coordinates{Latitude: 1.5, Longitude: 2.5},
					},
					DistanceKm: 5000,
					SpeedKmh:   proto.Uint32(3000),
				},
			},
		},
	} {
		spec := newFailureThresholdSpec(3)
		spec.Risk = &riskv1.DetectionRule_Spec_Risk{
			Target:        riskv1.EntityRisk_SESSION,
			DecayInterval: minutes(30),
		}
		spec.Confidence = 80

		status.GroupBy = []*riskv1.Detection_Status_FieldValue{
			{Field: riskv1.Event_USER, Value: "alice", Ref: getRef("User", "uid-alice", "alice")},
		}

		sw := newSweeper(newTestRule("rule", spec), "rev", testBase, 1, now)
		sw.run([]*match{
			{
				groupKey: `["uid-alice"]`,
				at:       testBase.Add(time.Minute),
				firstAt:  testBase,
				refs: matchRefs{
					userUID: "uid-alice", userName: "alice", sessionUID: "uid-sess", sessionName: "sess",
				},
				status:    status,
				isPartial: i%2 == 1,
			},
		})
		require.Len(t, sw.touched, 1)

		det := sw.touched[0]
		det.events = []*riskv1.Event{
			{
				Id:        "ev-1",
				Kind:      riskv1.Event_ACCESS,
				CreatedAt: pbutils.Timestamp(testBase),
				Flags:     []riskv1.Event_Flag{riskv1.Event_TOOL_ERROR},
			},
		}
		ts.saveRows(t, []*detection{det}, now)

		uid := det.item.Metadata.Uid
		saved := get(uid)
		assert.True(t, pbutils.IsEqual(det.getProto(now), saved), "%+v", saved)
		assert.Equal(t, "uid-sess", saved.Status.EntityRef.Uid)
		assert.Equal(t, now, saved.Metadata.CreatedAt.AsTime())
		assert.Equal(t, []string{"ev-1"}, getIDs(ts.listEvents(t, uid)))

		version := saved.Metadata.ResourceVersion
		det.snapshot(now)
		det.item.Status.Triage = &riskv1.Detection_Status_Triage{
			Status:    riskv1.Detection_Status_Triage_CLOSED,
			Verdict:   riskv1.Detection_Status_Triage_TRUE_POSITIVE,
			Reason:    "confirmed",
			UserRef:   getRef("User", "uid-admin", "admin"),
			UpdatedAt: pbutils.Timestamp(now),
		}
		det.item.Status.ClosedAt = pbutils.Timestamp(now)
		det.item.Status.Responses = []*riskv1.Detection_Status_Response{
			{
				ResponsePolicyRef: getRiskRef("ResponsePolicy", "uid-policy", "policy"),
				SkipReason:        riskv1.Detection_Status_Response_PROTECTED,
				CreatedAt:         pbutils.Timestamp(now),
			},
		}
		ts.saveRows(t, []*detection{det}, now.Add(time.Minute))

		saved = get(uid)
		assert.True(t, pbutils.IsEqual(det.getProto(now), saved), "%+v", saved)
		assert.Equal(t, version, saved.Metadata.LastResourceVersion)
		assert.Equal(t, riskv1.Detection_Status_CLOSED, saved.Status.State)
		assert.Equal(t, uint32(0), saved.Status.Score)
	}
}
