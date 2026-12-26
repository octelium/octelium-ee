// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/octelium/octelium/apis/main/riskv1"
)

type evidence struct {
	byMatch map[*match][]*riskv1.Event
	byID    map[string]*riskv1.Event
}

func newEvidence() *evidence {
	return &evidence{
		byMatch: make(map[*match][]*riskv1.Event),
		byID:    make(map[string]*riskv1.Event),
	}
}

func (e *evidence) getMissingMatches(detections []*detection) []*match {
	var ret []*match
	for _, det := range detections {
		for _, m := range []*match{det.firstMatch, det.lastMatch} {
			if _, ok := e.byMatch[m]; m == nil || ok {
				continue
			}
			e.byMatch[m] = nil
			ret = append(ret, m)
		}
	}

	return ret
}

func (s *Server) setEvents(ctx context.Context, q queryer, spec *riskv1.DetectionRule_Spec,
	mc *matchCtx, detections []*detection, ev *evidence) error {
	if spec.GetNewValue() != nil {
		var ids []string
		for _, det := range detections {
			if det.lastMatch != nil {
				ids = append(ids, det.eventIDs...)
			}
		}
		if err := setEventsByID(ctx, q, ids, ev); err != nil {
			return err
		}

		for _, det := range detections {
			if det.lastMatch != nil {
				det.events = ev.getEvents(det.eventIDs)
			}
		}

		return nil
	}

	for batch := range slices.Chunk(ev.getMissingMatches(detections), detectionEventsBatch) {
		if spec.GetImpossibleTravel() == nil {
			if err := s.setEventsByRange(ctx, q, spec, mc, batch, ev); err != nil {
				return err
			}
			continue
		}

		var ids []string
		for _, m := range batch {
			ids = append(ids, m.eventIDs...)
		}
		if err := setEventsByID(ctx, q, ids, ev); err != nil {
			return err
		}
		for _, m := range batch {
			ev.byMatch[m] = ev.getEvents(m.eventIDs)
		}
	}

	for _, det := range detections {
		if det.firstMatch != nil {
			events := ev.byMatch[det.firstMatch]
			det.firstEvents = events[max(0, len(events)-maxFirstEvents):]
		}
		if det.lastMatch != nil {
			det.events = ev.byMatch[det.lastMatch]
		}
	}

	return nil
}

func (s *Server) setEventsByRange(ctx context.Context, q queryer,
	spec *riskv1.DetectionRule_Spec, mc *matchCtx, items []*match, ev *evidence) error {
	from := items[0].firstAt
	to := items[0].at
	for _, item := range items[1:] {
		if t := item.firstAt; t.Before(from) {
			from = t
		}
		if t := item.at; t.After(to) {
			to = t
		}
	}

	groupBy := getGroupFields(spec)

	rq, err := newRuleQuery(spec, mc, from, to.Add(time.Microsecond), 0, groupBy)
	if err != nil {
		return err
	}

	conds := []string{fmt.Sprintf("e.ts >= %s", rq.lo), "e.ts >= d.first_at", "e.ts <= d.last_at"}
	if seq := spec.GetSequence(); seq != nil {
		first, err := rq.filter(seq.First)
		if err != nil {
			return err
		}
		last, err := rq.filter(seq.Last)
		if err != nil {
			return err
		}
		conds = append(conds, fmt.Sprintf(
			"((COALESCE(%s, false) AND NOT COALESCE(%s, false) AND e.ts < d.last_at) OR e.id = d.last_id)",
			first, last))
	}

	var rows []string
	for i, item := range items {
		lastID := ""
		if len(item.eventIDs) > 0 {
			lastID = item.eventIDs[0]
		}

		vals := []string{
			fmt.Sprintf("%d", i),
			fmt.Sprintf("CAST(%s AS TIMESTAMP)", rq.p(item.firstAt.UTC())),
			fmt.Sprintf("CAST(%s AS TIMESTAMP)", rq.p(item.at.UTC())),
			fmt.Sprintf("CAST(%s AS VARCHAR)", rq.p(lastID)),
		}
		for _, val := range getGroupValues(item.groupKey) {
			vals = append(vals, fmt.Sprintf("CAST(%s AS VARCHAR)", rq.p(val)))
		}
		rows = append(rows, "("+strings.Join(vals, ", ")+")")
	}

	for i, field := range groupBy {
		conds = append(conds, fmt.Sprintf("CAST(e.%s AS VARCHAR) = d.g%d", fieldCols[field].col, i))
	}

	query := fmt.Sprintf(`SELECT %s, idx FROM (
	SELECT e.*, d.idx, row_number() OVER (PARTITION BY d.idx ORDER BY %s) AS rn
	FROM %s JOIN (VALUES %s) d(%s) ON %s WHERE %s
	QUALIFY rn <= %d
) ORDER BY idx, rn DESC`, eventCols, strings.Join(getEvidenceOrder(spec), ", "), rq.from(),
		strings.Join(rows, ", "),
		joinCols([]string{"idx", "first_at", "last_at", "last_id"}, fieldKeys("g", len(groupBy))),
		strings.Join(conds, " AND "), rq.where, maxDetectionEvents)

	return queryRows(ctx, q, query, rq.args, func(row rowScanner) error {
		var idx int
		item, err := scanEvent(row, &idx)
		if err != nil {
			return err
		}
		ev.byMatch[items[idx]] = append(ev.byMatch[items[idx]], item)
		return nil
	})
}

func getEvidenceOrder(spec *riskv1.DetectionRule_Spec) []string {
	var shares []string
	for _, item := range spec.GetThreshold().GetSums() {
		shares = append(shares, fmt.Sprintf("COALESCE(e.%s, 0) / %d", measureCols[item.Measure], item.Min))
	}

	var ret []string
	if len(shares) > 0 {
		ret = append(ret, "e.id = d.last_id DESC", fmt.Sprintf("greatest(%s) DESC", strings.Join(shares, ", ")))
	}

	return append(ret, "e.ts DESC", "e.id DESC")
}

func setEventsByID(ctx context.Context, q queryer, ids []string, ev *evidence) error {
	var missing []string
	for _, id := range ids {
		if _, ok := ev.byID[id]; !ok {
			ev.byID[id] = nil
			missing = append(missing, id)
		}
	}

	for batch := range slices.Chunk(missing, maxEventIDs) {
		if err := queryRows(ctx, q, fmt.Sprintf(`SELECT %s FROM event WHERE id IN (SELECT unnest(?))`, eventCols),
			[]any{batch}, func(row rowScanner) error {
				item, err := scanEvent(row)
				if err != nil {
					return err
				}
				ev.byID[item.Id] = item
				return nil
			}); err != nil {
			return err
		}
	}

	return nil
}

func (e *evidence) getEvents(ids []string) []*riskv1.Event {
	var ret []*riskv1.Event
	for _, id := range ids {
		if ev := e.byID[id]; ev != nil {
			ret = append(ret, ev)
		}
	}
	ret = mergeEvents(ret)

	return ret[:min(len(ret), maxDetectionEvents)]
}

func mergeEvents(events []*riskv1.Event) []*riskv1.Event {
	var ret []*riskv1.Event
	ids := make(map[string]bool)
	for _, ev := range events {
		if !ids[ev.Id] {
			ids[ev.Id] = true
			ret = append(ret, ev)
		}
	}

	slices.SortStableFunc(ret, func(a, b *riskv1.Event) int {
		return a.CreatedAt.AsTime().Compare(b.CreatedAt.AsTime())
	})

	return ret
}

func (d *detection) getEvents() []*riskv1.Event {
	return mergeEvents(slices.Concat(d.firstEvents, d.events))
}
