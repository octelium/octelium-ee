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

type matchEvents struct {
	m      *match
	events []*riskv1.Event
}

func (s *Server) setEvents(ctx context.Context, q queryer, spec *riskv1.DetectionRule_Spec,
	mc *matchCtx, detections []*detection) error {
	var items []*matchEvents
	byMatch := make(map[*match]*matchEvents)
	add := func(m *match) {
		if _, ok := byMatch[m]; m == nil || ok {
			return
		}
		byMatch[m] = &matchEvents{m: m}
		items = append(items, byMatch[m])
	}

	var ids []string
	for _, det := range detections {
		add(det.firstMatch)
		add(det.lastMatch)
		if det.lastMatch != nil {
			ids = append(ids, det.eventIDs...)
		}
	}

	if spec.GetNewValue() != nil {
		events, err := listEventsByID(ctx, q, ids)
		if err != nil {
			return err
		}
		for _, det := range detections {
			if det.lastMatch != nil {
				det.events = getEventsByID(events, det.eventIDs)
			}
		}
		return nil
	}

	fn := s.setEventsByRange
	if spec.GetImpossibleTravel() != nil {
		fn = s.setEventsByID
	}

	for batch := range slices.Chunk(items, detectionEventsBatch) {
		if err := fn(ctx, q, spec, mc, batch); err != nil {
			return err
		}
	}

	for _, det := range detections {
		if det.firstMatch != nil {
			events := byMatch[det.firstMatch].events
			det.firstEvents = events[max(0, len(events)-maxFirstEvents):]
		}
		if det.lastMatch != nil {
			det.events = byMatch[det.lastMatch].events
		}
	}

	return nil
}

func (s *Server) setEventsByRange(ctx context.Context, q queryer,
	spec *riskv1.DetectionRule_Spec, mc *matchCtx, items []*matchEvents) error {
	from := items[0].m.firstAt
	to := items[0].m.at
	for _, item := range items[1:] {
		if t := item.m.firstAt; t.Before(from) {
			from = t
		}
		if t := item.m.at; t.After(to) {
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
		if len(item.m.eventIDs) > 0 {
			lastID = item.m.eventIDs[0]
		}

		vals := []string{
			fmt.Sprintf("%d", i),
			fmt.Sprintf("CAST(%s AS TIMESTAMP)", rq.p(item.m.firstAt.UTC())),
			fmt.Sprintf("CAST(%s AS TIMESTAMP)", rq.p(item.m.at.UTC())),
			fmt.Sprintf("CAST(%s AS VARCHAR)", rq.p(lastID)),
		}
		for _, val := range getGroupValues(item.m.groupKey) {
			vals = append(vals, fmt.Sprintf("CAST(%s AS VARCHAR)", rq.p(val)))
		}
		rows = append(rows, "("+strings.Join(vals, ", ")+")")
	}

	for i, field := range groupBy {
		conds = append(conds, fmt.Sprintf("CAST(e.%s AS VARCHAR) = d.g%d", fieldCols[field].col, i))
	}

	query := fmt.Sprintf(`SELECT %s, idx FROM (
	SELECT e.*, d.idx FROM %s JOIN (VALUES %s) d(%s) ON %s WHERE %s
	QUALIFY row_number() OVER (PARTITION BY d.idx ORDER BY e.ts DESC, e.id DESC) <= %d
) ORDER BY idx, ts, id`, eventCols, rq.from(),
		strings.Join(rows, ", "),
		joinCols([]string{"idx", "first_at", "last_at", "last_id"}, fieldKeys("g", len(groupBy))),
		strings.Join(conds, " AND "), rq.where, maxDetectionEvents)

	return queryRows(ctx, q, query, rq.args, func(row rowScanner) error {
		var idx int
		ev, err := scanEvent(row, &idx)
		if err != nil {
			return err
		}
		items[idx].events = append(items[idx].events, ev)
		return nil
	})
}

func (s *Server) setEventsByID(ctx context.Context, q queryer,
	_ *riskv1.DetectionRule_Spec, _ *matchCtx, items []*matchEvents) error {
	var ids []string
	for _, item := range items {
		ids = append(ids, item.m.eventIDs...)
	}

	events, err := listEventsByID(ctx, q, ids)
	if err != nil {
		return err
	}

	for _, item := range items {
		item.events = getEventsByID(events, item.m.eventIDs)
	}

	return nil
}

func listEventsByID(ctx context.Context, q queryer, ids []string) (map[string]*riskv1.Event, error) {
	ret := make(map[string]*riskv1.Event)
	for batch := range slices.Chunk(ids, maxEventIDs) {
		if err := queryRows(ctx, q, fmt.Sprintf(`SELECT %s FROM event WHERE id IN (SELECT unnest(?))`, eventCols),
			[]any{batch}, func(row rowScanner) error {
				ev, err := scanEvent(row)
				if err != nil {
					return err
				}
				ret[ev.Id] = ev
				return nil
			}); err != nil {
			return nil, err
		}
	}

	return ret, nil
}

func getEventsByID(events map[string]*riskv1.Event, ids []string) []*riskv1.Event {
	var ret []*riskv1.Event
	for _, id := range ids {
		if ev, ok := events[id]; ok {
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
