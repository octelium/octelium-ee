// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
)

type sweepGroup struct {
	rows   []*detection
	lateAt time.Time
}

type sweeper struct {
	rule     *riskv1.DetectionRule
	revision string
	frontier time.Time
	now      time.Time
	gaps     []*gapRange
	limit    int
	dropped  uint64
	groups   map[string]*sweepGroup
	touched  []*detection
	seen     map[*detection]bool
}

func newSweeper(rule *riskv1.DetectionRule, revision string, frontier time.Time, limit int, now time.Time) *sweeper {
	return &sweeper{
		rule:     rule,
		revision: revision,
		frontier: frontier,
		now:      now,
		limit:    limit,
		groups:   make(map[string]*sweepGroup),
		seen:     make(map[*detection]bool),
	}
}

func (s *sweeper) getGroup(key string) *sweepGroup {
	ret, ok := s.groups[key]
	if !ok {
		ret = &sweepGroup{}
		s.groups[key] = ret
	}

	return ret
}

func (s *sweeper) addRows(rows []*detection) {
	for _, row := range rows {
		g := s.getGroup(row.groupKey)
		if slices.ContainsFunc(g.rows, func(o *detection) bool {
			return o.item.Metadata.Uid == row.item.Metadata.Uid
		}) {
			continue
		}
		g.rows = append(g.rows, row)
	}

	for _, g := range s.groups {
		slices.SortStableFunc(g.rows, compareAnchors)
	}
}

func compareAnchors(a, b *detection) int {
	if ret := a.anchorAt.Compare(b.anchorAt); ret != 0 {
		return ret
	}
	if ret := a.item.Metadata.CreatedAt.AsTime().Compare(b.item.Metadata.CreatedAt.AsTime()); ret != 0 {
		return ret
	}
	if a.item.Metadata.Uid < b.item.Metadata.Uid {
		return -1
	}
	if a.item.Metadata.Uid > b.item.Metadata.Uid {
		return 1
	}

	return 0
}

func (s *sweeper) setLate(key string, at time.Time) {
	g := s.getGroup(key)
	if g.lateAt.IsZero() || at.Before(g.lateAt) {
		g.lateAt = at
	}
}

func (s *sweeper) getThreshold(g *sweepGroup) time.Time {
	if !g.lateAt.IsZero() && g.lateAt.Before(s.frontier) {
		return g.lateAt
	}

	return s.frontier
}

func (s *sweeper) isAffected(g *sweepGroup, row *detection) bool {
	return !g.lateAt.IsZero() && row.rangeEnd.After(s.getThreshold(g)) && !row.isSealed() && !row.isRetired()
}

func (s *sweeper) getRunFrom(lo time.Time) time.Time {
	ret := lo
	for _, g := range s.groups {
		if g.lateAt.IsZero() {
			continue
		}
		if t := s.getThreshold(g); t.Before(ret) {
			ret = t
		}
		for _, row := range g.rows {
			if !s.isAffected(g, row) {
				continue
			}
			if t, _ := s.getRebuild(g, row); t.Before(ret) {
				ret = t
			}
		}
	}

	return ret
}

func getRowStart(det *detection) time.Time {
	if t := det.item.Status.FirstMatchAt.AsTime(); t.Before(det.anchorAt) {
		return t
	}

	return det.anchorAt
}

func (s *sweeper) getRebuild(g *sweepGroup, row *detection) (time.Time, int) {
	spec := s.rule.Spec
	if spec.GetNewValue() != nil {
		return getRowStart(row), 0
	}

	buckets := row.item.Status.MatchBuckets
	for i := len(buckets) - 1; i > 0; i-- {
		startAt := buckets[i].StartAt.AsTime()
		endAt := startAt.Add(matchBucketInterval)
		if endAt.After(s.getThreshold(g)) ||
			(needsFullHistory(spec) && hasGap(s.gaps, startAt.Add(-getLookback(spec)), endAt)) {
			continue
		}

		return startAt, i
	}

	return getRowStart(row), 0
}

func (s *sweeper) getNext(g *sweepGroup, idx int, m *match) *detection {
	if idx >= len(g.rows) || g.rows[idx].isRetracted {
		return nil
	}

	next := g.rows[idx]
	mergePeriod := next.item.Status.MergeExpiresAt.AsTime().Sub(next.anchorAt)
	if !m.at.Before(getRowStart(next)) || next.anchorAt.Sub(m.at) < mergePeriod {
		return next
	}

	return nil
}

func (s *sweeper) touch(det *detection) {
	if s.seen[det] {
		return
	}

	s.seen[det] = true
	s.touched = append(s.touched, det)
}

func (s *sweeper) run(matches []*match) {
	byGroup := make(map[string][]*match)
	var keys []string
	for _, m := range matches {
		if _, ok := byGroup[m.groupKey]; !ok {
			keys = append(keys, m.groupKey)
		}
		byGroup[m.groupKey] = append(byGroup[m.groupKey], m)
	}

	for key, g := range s.groups {
		if !g.lateAt.IsZero() {
			if _, ok := byGroup[key]; !ok {
				keys = append(keys, key)
			}
		}
	}

	for _, key := range keys {
		s.sweepGroup(s.getGroup(key), byGroup[key])
	}

	for _, det := range s.touched {
		det.setActive(s.now)
	}
}

func (s *sweeper) sweepGroup(g *sweepGroup, matches []*match) {
	threshold := s.getThreshold(g)

	idx := 0
	var cur *detection
	var rebuildUntil time.Time

	enter := func() {
		s.finish(cur)
		cur = g.rows[idx]
		idx++
		if s.isAffected(g, cur) {
			s.reset(g, cur)
			rebuildUntil = cur.rangeEnd
		}
	}

	advance := func(at time.Time, isAll bool) {
		for idx < len(g.rows) && (isAll || !g.rows[idx].anchorAt.After(at)) {
			enter()
		}
	}

	for _, m := range matches {
		advance(m.at, false)

		if cur != nil && cur.keptBuckets > 0 && m.at.Before(cur.rebuildFrom) {
			continue
		}

		if m.at.Before(threshold) && !m.at.Before(rebuildUntil) && !s.isRebuildable(g, idx, m) {
			continue
		}

		switch {
		case cur != nil && cur.isRebuilt && cur.lastMatch == nil && s.isSameSettings(cur, m) &&
			m.at.Before(cur.item.Status.MergeExpiresAt.AsTime()):
			s.start(cur, m)
		case cur != nil && s.canAbsorb(cur, m):
			s.absorb(cur, m)
		case cur != nil && s.isCovered(cur, m):
		case s.getNext(g, idx, m) != nil && s.isAffected(g, g.rows[idx]):
			enter()
			s.start(cur, m)
		case s.getNext(g, idx, m) != nil && (g.rows[idx].isSealed() || g.rows[idx].isRetired()) &&
			m.at.Before(s.frontier):
		default:
			s.finish(cur)
			if det := s.create(m); det != nil {
				cur = det
			}
		}
	}

	advance(time.Time{}, true)
	s.finish(cur)
}

func (s *sweeper) isRebuildable(g *sweepGroup, idx int, m *match) bool {
	if idx >= len(g.rows) || !s.isAffected(g, g.rows[idx]) {
		return false
	}
	from, _ := s.getRebuild(g, g.rows[idx])

	return !m.at.Before(from)
}

func (s *sweeper) isSameSettings(det *detection, m *match) bool {
	if m.at.Before(s.frontier) {
		return true
	}

	spec := s.rule.Spec
	status := det.item.Status
	return status.Mode == riskutils.GetMode(spec) && status.Severity == spec.Severity &&
		status.Confidence == spec.Confidence &&
		status.BaseScore == riskutils.GetBaseScore(spec.Severity, spec.GetRisk().GetBaseScore()) &&
		isSameRef(status.EntityRef, getTargetRef(status, spec)) &&
		det.duration == riskutils.GetRiskDuration(spec) && det.decayInterval == riskutils.GetDecayInterval(spec)
}

func (s *sweeper) canAbsorb(det *detection, m *match) bool {
	status := det.item.Status
	return s.isSameSettings(det, m) && !det.isRetracted && !det.isSealed() && !det.isRetired() &&
		(!det.isRebuilt || det.lastMatch != nil) && m.at.Before(det.getExpiresAt()) && m.at.Before(status.MergeExpiresAt.AsTime())
}

func (s *sweeper) isCovered(det *detection, m *match) bool {
	return (det.isSealed() || det.isRetired()) && m.at.Before(s.frontier) &&
		m.at.Before(det.item.Status.MergeExpiresAt.AsTime()) && m.at.Before(det.getExpiresAt())
}

func (s *sweeper) reset(g *sweepGroup, det *detection) {
	det.snapshot(s.now)
	det.isRebuilt = true
	det.rebuildFrom, det.keptBuckets = s.getRebuild(g, det)
	det.firstMatch = nil
	det.lastMatch = nil
	det.eventIDs = nil
	s.touch(det)
}

func (s *sweeper) finish(det *detection) {
	if det != nil && det.isRebuilt && det.lastMatch == nil && det.keptBuckets == 0 && !det.isConfirmed() {
		det.isRetracted = true
	}
}

func (s *sweeper) start(det *detection, m *match) {
	status := det.item.Status
	status.MatchCount = 0
	status.MatchBuckets = status.MatchBuckets[:det.keptBuckets]
	if det.keptBuckets > 0 {
		for _, bucket := range status.MatchBuckets {
			status.MatchCount += bucket.Count
		}
		det.isRebuilt = false
		s.absorb(det, m)
		return
	}

	addMatch(status, m)
	status.FirstMatchAt = pbutils.Timestamp(m.at)
	status.IsPartial = m.isPartial
	det.firstMatch = m
	s.setLastMatch(det, m, true)
}

func (s *sweeper) absorb(det *detection, m *match) {
	det.snapshot(s.now)
	s.touch(det)

	status := det.item.Status
	addMatch(status, m)

	if m.isPartial && !status.IsPartial {
		return
	}

	status.IsPartial = m.isPartial
	s.setLastMatch(det, m, false)
}

func (s *sweeper) setLastMatch(det *detection, m *match, isFirst bool) {
	status := det.item.Status
	status.LastMatchAt = pbutils.Timestamp(m.at)
	status.ExpiresAt = pbutils.Timestamp(m.at.Add(det.duration))
	det.lastMatch = m

	if newValue := m.status.GetNewValue(); newValue != nil && status.GetNewValue() != nil && !isFirst {
		cur := status.GetNewValue()
		for _, item := range newValue.Values {
			if len(cur.Values) >= maxDetectionValues || slices.ContainsFunc(cur.Values,
				func(o *riskv1.Detection_Status_NewValue_Value) bool {
					return pbutils.IsEqual(&riskv1.Detection_Status_NewValue_Value{Fields: o.Fields},
						&riskv1.Detection_Status_NewValue_Value{Fields: item.Fields})
				}) {
				continue
			}
			cur.Values = append(cur.Values, pbutils.Clone(item).(*riskv1.Detection_Status_NewValue_Value))
		}
		for _, id := range m.eventIDs {
			if len(det.eventIDs) < maxDetectionEvents && !slices.Contains(det.eventIDs, id) {
				det.eventIDs = append(det.eventIDs, id)
			}
		}
		return
	}

	status.Type = pbutils.Clone(m.status).(*riskv1.Detection_Status).Type
	det.eventIDs = slices.Clone(m.eventIDs)
}

func (s *sweeper) create(m *match) *detection {
	if s.limit <= 0 {
		s.dropped++
		return nil
	}
	s.limit--

	spec := s.rule.Spec
	status := &riskv1.Detection_Status{
		DetectionRuleRef: &metav1.ObjectReference{
			ApiVersion:      uriskv1.APIVersion,
			Kind:            uriskv1.KindDetectionRule,
			Uid:             s.rule.Metadata.Uid,
			Name:            s.rule.Metadata.Name,
			ResourceVersion: s.rule.Metadata.ResourceVersion,
		},
		Mode:              riskutils.GetMode(spec),
		Severity:          spec.Severity,
		Confidence:        spec.Confidence,
		MitreTechniqueIDs: slices.Clone(spec.MitreTechniqueIDs),
		BaseScore:         riskutils.GetBaseScore(spec.Severity, spec.GetRisk().GetBaseScore()),
		GroupBy:           m.status.GroupBy,
		UserRef:           getRef(ucorev1.KindUser, m.refs.userUID, m.refs.userName),
		SessionRef:        getRef(ucorev1.KindSession, m.refs.sessionUID, m.refs.sessionName),
		FirstMatchAt:      pbutils.Timestamp(m.at),
		LastMatchAt:       pbutils.Timestamp(m.at),
		ExpiresAt:         pbutils.Timestamp(m.at.Add(riskutils.GetRiskDuration(spec))),
		MergeExpiresAt:    pbutils.Timestamp(m.at.Add(riskutils.GetMergePeriod(spec))),
		IsPartial:         m.isPartial,
		Triage: &riskv1.Detection_Status_Triage{
			Status: riskv1.Detection_Status_Triage_OPEN,
		},
	}
	status.EntityRef = getTargetRef(status, spec)
	addMatch(status, m)

	det := &detection{
		item: &riskv1.Detection{
			ApiVersion: uriskv1.APIVersion,
			Kind:       uriskv1.KindDetection,
			Metadata: &metav1.Metadata{
				Uid:  uuid.New().String(),
				Name: getDetectionName(s.rule.Metadata.Name),
			},
			Spec:   &riskv1.Detection_Spec{},
			Status: status,
		},
		revision:      s.revision,
		groupKey:      m.groupKey,
		anchorAt:      m.at,
		decayInterval: riskutils.GetDecayInterval(spec),
		duration:      riskutils.GetRiskDuration(spec),
		isNew:         true,
	}

	status.Type = pbutils.Clone(m.status).(*riskv1.Detection_Status).Type
	det.firstMatch = m
	det.lastMatch = m
	det.eventIDs = slices.Clone(m.eventIDs)

	s.touch(det)

	return det
}

func (s *sweeper) getChanged() []*detection {
	var ret []*detection
	for _, det := range s.touched {
		if det.isNew || det.oldItem == nil || !pbutils.IsEqual(det.oldItem, det.getProto(s.now)) {
			ret = append(ret, det)
		}
	}

	return ret
}
