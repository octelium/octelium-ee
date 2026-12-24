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
			if t := getRowStart(row); t.Before(ret) {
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
			s.reset(cur)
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

		if m.at.Before(threshold) && !m.at.Before(rebuildUntil) &&
			(idx >= len(g.rows) || !s.isAffected(g, g.rows[idx]) || m.at.Before(getRowStart(g.rows[idx]))) {
			continue
		}

		switch {
		case cur != nil && cur.isRebuilt && cur.lastMatch == nil && s.isSameMode(cur, m) &&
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

func (s *sweeper) isSameMode(det *detection, m *match) bool {
	return m.at.Before(s.frontier) || det.item.Status.Mode == riskutils.GetMode(s.rule.Spec)
}

func (s *sweeper) canAbsorb(det *detection, m *match) bool {
	status := det.item.Status
	return s.isSameMode(det, m) && !det.isRetracted && !det.isSealed() && !det.isRetired() && (!det.isRebuilt || det.lastMatch != nil) &&
		m.at.Before(status.ExpiresAt.AsTime()) && m.at.Before(status.MergeExpiresAt.AsTime())
}

func (s *sweeper) isCovered(det *detection, m *match) bool {
	status := det.item.Status
	return (det.isSealed() || det.isRetired()) && m.at.Before(s.frontier) &&
		m.at.Before(status.MergeExpiresAt.AsTime()) && m.at.Before(status.ExpiresAt.AsTime())
}

func (s *sweeper) reset(det *detection) {
	det.snapshot(s.now)
	det.isRebuilt = true
	det.lastMatch = nil
	det.eventIDs = nil
	s.touch(det)
}

func (s *sweeper) finish(det *detection) {
	if det != nil && det.isRebuilt && det.lastMatch == nil {
		det.isRetracted = true
	}
}

func (s *sweeper) start(det *detection, m *match) {
	status := det.item.Status
	status.FirstMatchAt = pbutils.Timestamp(m.at)
	status.MatchCount = 1
	status.IsPartial = m.isPartial
	s.setLastMatch(det, m, true)
}

func (s *sweeper) absorb(det *detection, m *match) {
	det.snapshot(s.now)
	s.touch(det)

	status := det.item.Status
	status.MatchCount = addMatchCount(status.MatchCount)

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
		MatchCount:        1,
		ExpiresAt:         pbutils.Timestamp(m.at.Add(riskutils.GetRiskDuration(spec))),
		MergeExpiresAt:    pbutils.Timestamp(m.at.Add(riskutils.GetMergePeriod(spec))),
		IsPartial:         m.isPartial,
		Triage: &riskv1.Detection_Status_Triage{
			Status: riskv1.Detection_Status_Triage_OPEN,
		},
	}
	if status.Mode != riskv1.DetectionRule_Spec_TEST {
		status.EntityRef = getEntityRef(status, spec.GetRisk().GetTarget())
	}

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
