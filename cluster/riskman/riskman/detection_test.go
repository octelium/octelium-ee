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
)

func newTestMatch(groupKey string, offset time.Duration) *match {
	return &match{
		groupKey: groupKey,
		at:       testBase.Add(offset),
		firstAt:  testBase.Add(offset),
		refs:     matchRefs{userUID: "uid-" + groupKey, userName: groupKey},
		status: &riskv1.Detection_Status{
			Type: &riskv1.Detection_Status_Threshold_{
				Threshold: &riskv1.Detection_Status_Threshold{Count: 3},
			},
		},
	}
}

func TestMerger(t *testing.T) {
	rule := newTestRule("failures", newFailureThresholdSpec(3))

	newTestMerger := func(detections ...*detection) *merger {
		return newMerger(rule, "rev", 100, detections)
	}

	t.Run("period", func(t *testing.T) {
		m := newTestMerger()
		m.add(newTestMatch("alice", 0))
		m.add(newTestMatch("bob", time.Minute))
		m.add(newTestMatch("alice", 59*time.Minute))
		require.Len(t, m.changed, 2)
		assert.Equal(t, testBase.Add(59*time.Minute), m.changed[0].lastMatchAt)

		m.add(newTestMatch("alice", time.Hour))
		require.Len(t, m.changed, 3)
		assert.Equal(t, testBase.Add(time.Hour), m.changed[2].firstMatchAt)

		m.add(newTestMatch("alice", 30*time.Minute))
		m.add(newTestMatch("alice", -30*time.Minute))
		require.Len(t, m.changed, 3)
		assert.Equal(t, testBase.Add(-30*time.Minute), m.changed[0].item.Status.FirstEventAt.AsTime())
		assert.Equal(t, testBase, m.changed[0].firstMatchAt)

		m.add(newTestMatch("alice", -2*time.Hour))
		require.Len(t, m.changed, 4)
	})

	t.Run("review", func(t *testing.T) {
		for _, state := range []riskv1.Detection_Status_Review_State{
			riskv1.Detection_Status_Review_OPEN,
			riskv1.Detection_Status_Review_ACKNOWLEDGED,
			riskv1.Detection_Status_Review_TRUE_POSITIVE,
			riskv1.Detection_Status_Review_BENIGN_POSITIVE,
			riskv1.Detection_Status_Review_FALSE_POSITIVE,
		} {
			m := newTestMerger()
			m.add(newTestMatch("alice", 0))
			m.add(newTestMatch("alice", 10*time.Minute))
			det := m.changed[0]
			det.isNew, det.isChanged = false, false
			det.item.Status.Review.State = state
			isFinal := det.isFinal()

			m = newTestMerger(det)
			m.add(newTestMatch("alice", 5*time.Minute))
			assert.Len(t, m.changed, 0)

			m.add(newTestMatch("alice", -5*time.Minute))
			m.add(newTestMatch("alice", 20*time.Minute))
			require.Len(t, m.changed, 1)
			assert.Equal(t, isFinal, m.changed[0].isNew)
			assert.Equal(t, testBase.Add(20*time.Minute), m.changed[0].lastMatchAt)
		}
	})

	t.Run("severity", func(t *testing.T) {
		m := newTestMerger()
		m.add(newTestMatch("alice", 0))
		det := m.changed[0]
		det.isNew, det.isChanged = false, false
		det.item.Status.Severity = riskv1.Severity_LOW

		m = newTestMerger(det)
		m.add(newTestMatch("alice", 0))
		assert.Len(t, m.changed, 0)
		m.add(newTestMatch("alice", time.Minute))
		require.Len(t, m.changed, 1)
		assert.True(t, m.changed[0].isNew)
		assert.Equal(t, riskv1.Severity_HIGH, m.changed[0].item.Status.Severity)
	})

	t.Run("limit", func(t *testing.T) {
		m := newMerger(rule, "rev", 2, nil)
		for _, user := range []string{"alice", "bob", "carol", "alice", "dave"} {
			m.add(newTestMatch(user, 0))
		}
		assert.Len(t, m.changed, 2)
		assert.Equal(t, 2, m.dropped)
	})

	t.Run("partial", func(t *testing.T) {
		m := newTestMerger()
		partial := newTestMatch("alice", 0)
		partial.isPartial = true
		m.add(partial)
		assert.True(t, m.changed[0].item.Status.IsPartial)
		m.add(newTestMatch("alice", time.Minute))
		assert.False(t, m.changed[0].item.Status.IsPartial)
		m.add(partial)
		assert.False(t, m.changed[0].item.Status.IsPartial)
	})

	newRiskRule := func(duration uint32) *riskv1.DetectionRule {
		ret := newTestRule("failures", newFailureThresholdSpec(3))
		ret.Spec.Risk = &riskv1.DetectionRule_Spec_Risk{
			Target:   riskv1.EntityRisk_USER,
			Duration: minutes(duration),
		}
		return ret
	}
	newPartialMatch := func(offset time.Duration) *match {
		ret := newTestMatch("alice", offset)
		ret.isPartial = true
		return ret
	}

	t.Run("partial risk", func(t *testing.T) {
		m := newMerger(newRiskRule(5), "rev", 100, nil)
		m.add(newTestMatch("alice", 0))
		m.add(newPartialMatch(30 * time.Minute))
		require.Len(t, m.changed, 1)
		status := m.changed[0].item.Status
		assert.False(t, status.IsPartial)
		assert.Equal(t, testBase.Add(30*time.Minute), status.LastEventAt.AsTime())
		assert.Equal(t, testBase.Add(5*time.Minute), status.Risk.ExpiresAt.AsTime())

		m.add(newTestMatch("alice", 31*time.Minute))
		assert.Equal(t, testBase.Add(36*time.Minute), status.Risk.ExpiresAt.AsTime())

		m = newMerger(newRiskRule(5), "rev", 100, nil)
		m.add(newPartialMatch(0))
		m.add(newPartialMatch(20 * time.Minute))
		m.add(newTestMatch("alice", 10*time.Minute))
		require.Len(t, m.changed, 1)
		status = m.changed[0].item.Status
		assert.False(t, status.IsPartial)
		assert.Equal(t, testBase.Add(15*time.Minute), status.Risk.ExpiresAt.AsTime())
	})

	t.Run("risk edited", func(t *testing.T) {
		removed := newRiskRule(5)
		removed.Spec.Risk = nil

		for _, rule := range []*riskv1.DetectionRule{removed, newRiskRule(60)} {
			m := newMerger(newRiskRule(5), "rev", 100, nil)
			m.add(newTestMatch("alice", 0))
			det := m.changed[0]
			det.isNew, det.isChanged = false, false

			m = newMerger(rule, "rev", 100, []*detection{det})
			m.add(newTestMatch("alice", 0))
			assert.Len(t, m.changed, 0)
			assert.Equal(t, testBase.Add(5*time.Minute), det.item.Status.Risk.ExpiresAt.AsTime())

			m.add(newTestMatch("alice", 2*time.Minute))
			require.Len(t, m.changed, 1)
			assert.Equal(t, testBase.Add(7*time.Minute), det.item.Status.Risk.ExpiresAt.AsTime())
		}
	})

	t.Run("events", func(t *testing.T) {
		m := newTestMerger()
		for i := range 10 * maxDetectionEvents {
			arg := newTestMatch("alice", time.Duration(i)*time.Second)
			arg.eventIDs = []string{fmt.Sprintf("ev-%d", i), fmt.Sprintf("ev-%d", i+1)}
			m.add(arg)
		}
		require.Len(t, m.changed, 1)
		require.Len(t, m.changed[0].eventIDs, maxDetectionEvents)
		assert.Equal(t, "ev-0", m.changed[0].eventIDs[0])
		assert.Equal(t, fmt.Sprintf("ev-%d", maxDetectionEvents-1), m.changed[0].eventIDs[maxDetectionEvents-1])
	})
}

func TestMergerManyGroups(t *testing.T) {
	m := newMerger(newTestRule("failures", newFailureThresholdSpec(3)), "rev", maxPreviewDetections, nil)

	startedAt := time.Now()
	for i := range 20000 {
		m.add(newTestMatch(fmt.Sprintf("g-%d", i), 0))
	}
	assert.Len(t, m.changed, 20000)
	assert.Less(t, time.Since(startedAt), 5*time.Second)
}

func TestGetDetectionName(t *testing.T) {
	name := getDetectionName("rule")
	assert.True(t, strings.HasPrefix(name, "rule-"))
	assert.Len(t, name, len("rule-")+detectionNameRandom)

	name = getDetectionName(strings.Repeat("a", 30) + "-" + strings.Repeat("b", 9))
	assert.True(t, strings.HasPrefix(name, strings.Repeat("a", 30)+"-"))
	assert.Len(t, name, 30+1+detectionNameRandom)

	name = getDetectionName(strings.Repeat("c", 40))
	assert.LessOrEqual(t, len(name), 40)
}

func TestSaveDetections(t *testing.T) {
	ts := newTestServer(t)

	save := func(det *detection) {
		require.Nil(t, ts.srv.withTx(ts.ctx, func(tx *sql.Tx) error {
			return ts.srv.saveDetections(ts.ctx, tx, []*detection{det})
		}))
	}
	get := func(uid string) *riskv1.Detection {
		ret, err := ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Uid: uid})
		require.Nil(t, err)
		return ret
	}

	code := int32(403)
	for i, status := range []*riskv1.Detection_Status{
		{
			Type: &riskv1.Detection_Status_Threshold_{
				Threshold: &riskv1.Detection_Status_Threshold{
					Count: 10,
					DistinctCounts: []*riskv1.Detection_Status_Threshold_DistinctCount{
						{Field: riskv1.Event_SERVICE, Count: 4},
					},
				},
			},
		},
		{
			Type: &riskv1.Detection_Status_Sequence_{
				Sequence: &riskv1.Detection_Status_Sequence{FirstCount: 10},
			},
		},
		{
			Type: &riskv1.Detection_Status_NewValue_{
				NewValue: &riskv1.Detection_Status_NewValue{
					Values: []*riskv1.Detection_Status_NewValue_Value{
						{Fields: []*riskv1.Detection_Status_FieldValue{{Field: riskv1.Event_COUNTRY, Value: "FR"}}},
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
					SpeedKmh:   3000,
				},
			},
		},
	} {
		spec := newFailureThresholdSpec(3)
		spec.Risk = &riskv1.DetectionRule_Spec_Risk{}

		status.GroupBy = []*riskv1.Detection_Status_FieldValue{{Field: riskv1.Event_USER, Value: "alice"}}

		m := newMerger(newTestRule("rule", spec), "rev", 1, nil)
		m.add(&match{
			groupKey: `["uid-alice"]`,
			at:       testBase.Add(time.Minute),
			firstAt:  testBase,
			refs: matchRefs{
				userUID: "uid-alice", userName: "alice", sessionUID: "uid-sess", sessionName: "sess",
				deviceUID: "uid-dev", deviceName: "dev", serviceUID: "uid-svc", serviceName: "svc.default",
				sourceIP: "203.0.113.7",
			},
			status:    status,
			isPartial: i%2 == 0,
		})
		require.Len(t, m.changed, 1)

		det := m.changed[0]
		det.item.Status.Events = []*riskv1.Event{
			{
				Id:        "ev-1",
				Kind:      riskv1.Event_ACCESS,
				CreatedAt: pbutils.Timestamp(testBase),
				Code:      &code,
				Flags:     []riskv1.Event_Flag{riskv1.Event_TOOL_ERROR},
			},
		}
		det.touch(testBase.Add(time.Hour), nil, "")
		save(det)

		uid := det.item.Metadata.Uid
		assert.True(t, pbutils.IsEqual(det.item, get(uid)), "%+v", get(uid))

		det.isNew = false
		version := det.item.Metadata.ResourceVersion
		det.item.Status.Events = nil
		det.item.Status.LastEventAt = pbutils.Timestamp(testBase.Add(2 * time.Minute))
		det.item.Status.Review = &riskv1.Detection_Status_Review{
			State:     riskv1.Detection_Status_Review_TRUE_POSITIVE,
			Reason:    "confirmed",
			UserRef:   getRef("User", "uid-admin", "admin"),
			UpdatedAt: pbutils.Timestamp(testBase.Add(2 * time.Hour)),
		}
		det.touch(testBase.Add(2*time.Hour), getRef("Session", "uid-admin-sess", "admin-sess"), "/svc/method")
		save(det)

		cur := get(uid)
		assert.Len(t, cur.Status.Events, 1)
		assert.Equal(t, version, cur.Metadata.LastResourceVersion)
		assert.NotEqual(t, version, cur.Metadata.ResourceVersion)
		cur.Status.Events = nil
		assert.True(t, pbutils.IsEqual(det.item, cur), "%+v", cur)
	}
}
