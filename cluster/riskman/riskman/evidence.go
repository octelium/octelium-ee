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

func (s *Server) setEvents(ctx context.Context, q queryer, spec *riskv1.DetectionRule_Spec,
	mc *matchCtx, detections []*detection) error {
	var items []*detection
	for _, det := range detections {
		if det.lastMatch != nil {
			items = append(items, det)
		}
	}

	fn := s.setEventsByRange
	if spec.GetNewValue() != nil || spec.GetImpossibleTravel() != nil {
		fn = s.setEventsByID
	}

	for batch := range slices.Chunk(items, detectionEventsBatch) {
		if err := fn(ctx, q, spec, mc, batch); err != nil {
			return err
		}
	}

	return nil
}

func (s *Server) setEventsByRange(ctx context.Context, q queryer,
	spec *riskv1.DetectionRule_Spec, mc *matchCtx, detections []*detection) error {
	from := detections[0].lastMatch.firstAt
	to := detections[0].lastMatch.at
	for _, det := range detections[1:] {
		if t := det.lastMatch.firstAt; t.Before(from) {
			from = t
		}
		if t := det.lastMatch.at; t.After(to) {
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
	for i, det := range detections {
		lastID := ""
		if len(det.lastMatch.eventIDs) > 0 {
			lastID = det.lastMatch.eventIDs[0]
		}

		vals := []string{
			fmt.Sprintf("%d", i),
			fmt.Sprintf("CAST(%s AS TIMESTAMP)", rq.p(det.lastMatch.firstAt.UTC())),
			fmt.Sprintf("CAST(%s AS TIMESTAMP)", rq.p(det.lastMatch.at.UTC())),
			fmt.Sprintf("CAST(%s AS VARCHAR)", rq.p(lastID)),
		}
		for _, val := range getGroupValues(det.groupKey) {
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

	for _, det := range detections {
		det.events = nil
	}

	return queryRows(ctx, q, query, rq.args, func(row rowScanner) error {
		var idx int
		ev, err := scanEvent(row, &idx)
		if err != nil {
			return err
		}
		detections[idx].events = append(detections[idx].events, ev)
		return nil
	})
}

func (s *Server) setEventsByID(ctx context.Context, q queryer,
	_ *riskv1.DetectionRule_Spec, _ *matchCtx, detections []*detection) error {
	var ids []string
	for _, det := range detections {
		ids = append(ids, det.eventIDs...)
	}

	events := make(map[string]*riskv1.Event)
	if len(ids) > 0 {
		if err := queryRows(ctx, q, fmt.Sprintf(`SELECT %s FROM event WHERE id IN (SELECT unnest(?))`, eventCols),
			[]any{ids}, func(row rowScanner) error {
				ev, err := scanEvent(row)
				if err != nil {
					return err
				}
				events[ev.Id] = ev
				return nil
			}); err != nil {
			return err
		}
	}

	for _, det := range detections {
		det.events = nil
		for _, id := range det.eventIDs {
			if ev, ok := events[id]; ok && !slices.ContainsFunc(det.events, func(o *riskv1.Event) bool {
				return o.Id == id
			}) {
				det.events = append(det.events, ev)
			}
		}

		slices.SortStableFunc(det.events, func(a, b *riskv1.Event) int {
			return a.CreatedAt.AsTime().Compare(b.CreatedAt.AsTime())
		})
		if len(det.events) > maxDetectionEvents {
			det.events = det.events[:maxDetectionEvents]
		}
	}

	return nil
}
