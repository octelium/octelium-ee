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
	"database/sql"
	"database/sql/driver"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/pkg/errors"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
)

const (
	metaLastExprID     = "last_expr_id"
	matchPreviewTTL    = time.Hour
	matchErrorTTL      = 24 * time.Hour
	maxMatchBackfill   = 50000
	maxPreviewBackfill = 20000
	getLogsBatch       = 500
	eventLogsTimeout   = 5 * time.Second
	maxEventLogBytes   = 3 << 20
)

type matchExpr struct {
	id     uint32
	usedAt time.Time
}

type matchCtx struct {
	ids   map[string]uint32
	maxID uint32
	from  time.Time
}

func (c *matchCtx) getID(exp string) (uint32, bool) {
	if c == nil {
		return 0, false
	}

	id, ok := c.ids[exp]
	return id, ok
}

func (c *matchCtx) hasExprs() bool {
	return c != nil && len(c.ids) > 0
}

func (c *matchCtx) getGap() *gapRange {
	if !c.hasExprs() || c.from.IsZero() {
		return nil
	}

	return &gapRange{
		to: c.from.Add(-time.Microsecond),
	}
}

type matchHit struct {
	id   string
	ts   time.Time
	expr uint32
}

func listExprs(ctx context.Context, q queryer) (map[string]*matchExpr, error) {
	ret := make(map[string]*matchExpr)
	err := queryRows(ctx, q, `SELECT id, expression, used_at FROM match_expr`, nil,
		func(row rowScanner) error {
			var exp string
			item := &matchExpr{}
			if err := row.Scan(&item.id, &exp, &item.usedAt); err != nil {
				return err
			}
			ret[exp] = item
			return nil
		})

	return ret, err
}

func (s *Server) loadExprs(ctx context.Context) error {
	lastID, err := getSchemaMeta(ctx, s.db, metaLastExprID)
	if err != nil {
		return err
	}

	exprs, err := listExprs(ctx, s.db)
	if err != nil {
		return err
	}

	s.exprMu.Lock()
	defer s.exprMu.Unlock()

	s.exprs = exprs
	s.lastExprID = 0
	if lastID != "" {
		id, err := strconv.ParseUint(lastID, 10, 32)
		if err != nil {
			return err
		}
		s.lastExprID = uint32(id)
	}

	return nil
}

func (s *Server) getMatchCtxLocked(exprs []string) *matchCtx {
	return newMatchCtx(exprs, s.exprs)
}

func newMatchCtx(exprs []string, items map[string]*matchExpr) *matchCtx {
	if len(exprs) == 0 {
		return nil
	}

	ret := &matchCtx{
		ids: make(map[string]uint32),
	}
	for _, exp := range exprs {
		if item, ok := items[exp]; ok {
			ret.ids[exp] = item.id
			ret.maxID = max(ret.maxID, item.id)
		}
	}

	return ret
}

func (s *Server) getActiveExprsLocked() map[uint32]string {
	ret := make(map[uint32]string, len(s.exprs))
	for exp, item := range s.exprs {
		ret[item.id] = exp
	}

	return ret
}

func (s *Server) registerExprs(ctx context.Context,
	exprs []string, now time.Time, isPreview bool) (*matchCtx, error) {
	for _, exp := range exprs {
		if err := s.celEngine.AddPolicy(ctx, exp); err != nil {
			return nil, err
		}
	}

	s.exprMu.Lock()
	defer s.exprMu.Unlock()

	var added []string
	for _, exp := range exprs {
		if _, ok := s.exprs[exp]; !ok {
			added = append(added, exp)
		}
	}

	if len(added) == 0 && (!isPreview || len(exprs) == 0) {
		return s.getMatchCtxLocked(exprs), nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	lastID := s.lastExprID
	ids := make(map[string]uint32)
	for _, exp := range added {
		lastID++
		ids[exp] = lastID
		if _, err := tx.ExecContext(ctx, `INSERT INTO match_expr (id, expression, used_at) VALUES (?, ?, ?)`,
			lastID, exp, now); err != nil {
			return nil, err
		}
	}

	if isPreview {
		for _, exp := range exprs {
			if item, ok := s.exprs[exp]; ok {
				if _, err := tx.ExecContext(ctx, `UPDATE match_expr SET used_at = ? WHERE id = ?`,
					now, item.id); err != nil {
					return nil, err
				}
			}
		}
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		metaLastExprID, strconv.FormatUint(uint64(lastID), 10)); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	s.lastExprID = lastID
	for exp, id := range ids {
		s.exprs[exp] = &matchExpr{
			id:     id,
			usedAt: now,
		}
	}
	if isPreview {
		for _, exp := range exprs {
			s.exprs[exp].usedAt = now
		}
	}

	return s.getMatchCtxLocked(exprs), nil
}

func (s *Server) syncExprs(ctx context.Context, rules []*riskv1.DetectionRule, now time.Time) error {
	used := make(map[string]bool)
	var exprs []string
	for _, rule := range rules {
		for _, exp := range riskutils.GetMatches(rule.Spec) {
			if used[exp] {
				continue
			}
			used[exp] = true
			if err := s.celEngine.AddPolicy(ctx, exp); err != nil {
				continue
			}
			exprs = append(exprs, exp)
		}
	}

	if _, err := s.registerExprs(ctx, exprs, now, false); err != nil {
		return err
	}

	s.exprMu.Lock()
	defer s.exprMu.Unlock()

	var stale []string
	var ids []any
	for exp, item := range s.exprs {
		if !used[exp] && item.usedAt.Before(now.Add(-matchPreviewTTL)) {
			stale = append(stale, exp)
			ids = append(ids, item.id)
		}
	}

	if len(stale) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, table := range []string{"match_expr WHERE id", "event_match WHERE expr"} {
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf(`DELETE FROM %s IN (%s)`, table, placeholders(len(ids))), ids...); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	for _, exp := range stale {
		delete(s.exprs, exp)
	}
	s.deleteMatchErrors(stale)

	return nil
}

func getMatchInput(item *criskv1.ReadLogsResponse_Item) map[string]any {
	var key string
	var log proto.Message

	switch item.GetType().(type) {
	case *criskv1.ReadLogsResponse_Item_AccessLog:
		key, log = "accessLog", item.GetAccessLog()
	case *criskv1.ReadLogsResponse_Item_AuthenticationLog:
		key, log = "authenticationLog", item.GetAuthenticationLog()
	case *criskv1.ReadLogsResponse_Item_AuditLog:
		key, log = "auditLog", item.GetAuditLog()
	default:
		return nil
	}

	logMap, err := pbutils.ConvertToMap(log)
	if err != nil {
		return nil
	}

	return map[string]any{
		"ctx": map[string]any{
			key: logMap,
		},
	}
}

func getItemID(item *criskv1.ReadLogsResponse_Item) string {
	switch item.GetType().(type) {
	case *criskv1.ReadLogsResponse_Item_AccessLog:
		return item.GetAccessLog().GetMetadata().GetId()
	case *criskv1.ReadLogsResponse_Item_AuthenticationLog:
		return item.GetAuthenticationLog().GetMetadata().GetId()
	case *criskv1.ReadLogsResponse_Item_AuditLog:
		return item.GetAuditLog().GetMetadata().GetId()
	default:
		return ""
	}
}

func setEventLog(ev *riskv1.Event, item *criskv1.ReadLogsResponse_Item) {
	switch item.GetType().(type) {
	case *criskv1.ReadLogsResponse_Item_AccessLog:
		ev.Log = &riskv1.Event_AccessLog{AccessLog: item.GetAccessLog()}
	case *criskv1.ReadLogsResponse_Item_AuthenticationLog:
		ev.Log = &riskv1.Event_AuthenticationLog{AuthenticationLog: item.GetAuthenticationLog()}
	case *criskv1.ReadLogsResponse_Item_AuditLog:
		ev.Log = &riskv1.Event_AuditLog{AuditLog: item.GetAuditLog()}
	}
}

func (s *Server) isMatched(ctx context.Context, exp string, input map[string]any) bool {
	ret, err := s.celEngine.EvalPolicy(ctx, exp, input)
	if err != nil {
		zap.L().Debug("Could not evaluate a match expression", zap.String("expression", exp), zap.Error(err))
		if ctx.Err() == nil {
			s.setMatchError(exp, err)
		}
		return false
	}

	return ret
}

func (s *Server) setMatchError(exp string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.matchErrors[exp] = &riskv1.MatchError{
		Match:     exp,
		Error:     err.Error(),
		CreatedAt: pbutils.Now(),
	}
}

func (s *Server) getMatchErrors(exprs []string) []*riskv1.MatchError {
	s.mu.Lock()
	defer s.mu.Unlock()

	var ret []*riskv1.MatchError
	for _, exp := range exprs {
		if item, ok := s.matchErrors[exp]; ok && time.Since(item.CreatedAt.AsTime()) < matchErrorTTL {
			ret = append(ret, item)
		}
	}

	return ret
}

func (s *Server) deleteMatchErrors(exprs []string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, exp := range exprs {
		delete(s.matchErrors, exp)
	}
}

func (s *Server) evalMatches(ctx context.Context, records []*eventRecord, exprs map[uint32]string) []*matchHit {
	if len(exprs) == 0 {
		return nil
	}

	var ret []*matchHit
	for _, record := range records {
		input := getMatchInput(record.item)
		if input == nil {
			continue
		}

		for id, exp := range exprs {
			if s.isMatched(ctx, exp, input) {
				ret = append(ret, &matchHit{
					id:   record.ev.Id,
					ts:   record.ev.CreatedAt.AsTime().UTC(),
					expr: id,
				})
			}
		}
	}

	return ret
}

func (s *Server) insertMatchHits(ctx context.Context, conn *sql.Conn, hits []*matchHit) error {
	if len(hits) == 0 {
		return nil
	}

	return conn.Raw(func(driverConn any) error {
		appender, err := duckdb.NewAppenderFromConn(driverConn.(driver.Conn), "", "event_match")
		if err != nil {
			return err
		}

		for _, hit := range hits {
			if err := appender.AppendRow(hit.id, hit.ts, hit.expr); err != nil {
				appender.Close()
				return err
			}
		}

		return appender.Close()
	})
}

func (s *Server) saveMatchHits(ctx context.Context, hits []*matchHit) error {
	if len(hits) == 0 {
		return nil
	}

	minTs, maxTs := hits[0].ts, hits[0].ts
	args := make([]any, 2, len(hits)+2)
	for _, hit := range hits {
		if hit.ts.Before(minTs) {
			minTs = hit.ts
		}
		if hit.ts.After(maxTs) {
			maxTs = hit.ts
		}
		args = append(args, hit.id)
	}
	args[0], args[1] = minTs, maxTs

	type hitKey struct {
		id   string
		expr uint32
	}

	seen := make(map[hitKey]bool)
	if err := queryRows(ctx, s.db, `SELECT id, expr FROM event_match WHERE ts >= ? AND ts <= ? AND id IN (`+
		placeholders(len(hits))+`)`, args, func(row rowScanner) error {
		var key hitKey
		if err := row.Scan(&key.id, &key.expr); err != nil {
			return err
		}
		seen[key] = true
		return nil
	}); err != nil {
		return err
	}

	hits = slices.DeleteFunc(hits, func(hit *matchHit) bool {
		return seen[hitKey{id: hit.id, expr: hit.expr}]
	})

	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := s.insertMatchHits(ctx, conn, hits); err != nil {
		return err
	}

	return tx.Commit()
}

func getSourceTable(kind riskv1.Event_Kind) criskv1.ReadLogsRequest_Table {
	for _, src := range sources {
		if src.kind == kind {
			return src.table
		}
	}

	return criskv1.ReadLogsRequest_TABLE_UNSET
}

func (s *Server) readLogsBySeq(ctx context.Context, kind riskv1.Event_Kind, epoch string, seqs []uint64,
	fn func(logs []*criskv1.ReadLogsResponse_Item) error) error {
	seqs = slices.Clone(seqs)
	slices.Sort(seqs)
	seqs = slices.Compact(seqs)

	for len(seqs) > 0 {
		chunk := seqs[:min(len(seqs), getLogsBatch)]

		readCtx, cancel := context.WithTimeout(ctx, readTimeout)
		resp, err := s.tailC.GetLogs(readCtx, &criskv1.GetLogsRequest{
			Table: getSourceTable(kind),
			Seqs:  chunk,
		})
		cancel()
		if err != nil {
			return err
		}
		if resp.Epoch != epoch {
			return nil
		}

		if err := fn(resp.Items); err != nil {
			return err
		}

		done := 0
		for done < len(chunk) && chunk[done] <= resp.NextSeq {
			done++
		}
		seqs = seqs[max(done, 1):]
	}

	return nil
}

func (s *Server) backfillMatches(ctx context.Context, spec *riskv1.DetectionRule_Spec,
	mc *matchCtx, from, to time.Time, limit int) (time.Time, error) {
	type candidate struct {
		kind riskv1.Event_Kind
		seq  sql.NullInt64
		id   string
		ts   time.Time
	}

	b := &builder{}
	nec, err := b.ruleNecessary(spec)
	if err != nil {
		return time.Time{}, err
	}

	conds := []string{
		fmt.Sprintf("e.ts >= %s", b.p(from.UTC())),
		fmt.Sprintf("COALESCE(e.expr_through, 0) < %s", b.p(mc.maxID)),
		b.in("e.kind", enumArgs(riskutils.GetKinds(spec))),
		nec,
	}
	conds = append(conds, getRequiredConds(spec)...)
	if !to.IsZero() {
		conds = append(conds, fmt.Sprintf("e.ts < %s", b.p(to.UTC())))
	}

	var items []*candidate
	if err := queryRows(ctx, s.db, fmt.Sprintf(`SELECT e.kind, e.seq, e.id, e.ts FROM %s WHERE %s
ORDER BY e.ts DESC LIMIT %d`, b.from(), strings.Join(conds, " AND "), limit+1), b.args, func(row rowScanner) error {
		item := &candidate{}
		if err := row.Scan(&item.kind, &item.seq, &item.id, &item.ts); err != nil {
			return err
		}
		items = append(items, item)
		return nil
	}); err != nil {
		return time.Time{}, err
	}

	ret := from
	setFrom := func(ts time.Time) {
		if ts = ts.Add(time.Microsecond); ts.After(ret) {
			ret = ts
		}
	}

	if len(items) > limit {
		items = items[:limit]
		setFrom(items[limit-1].ts)
	}

	byKind := make(map[riskv1.Event_Kind]map[string]*candidate)
	for _, item := range items {
		if !item.seq.Valid {
			setFrom(item.ts)
			continue
		}
		if byKind[item.kind] == nil {
			byKind[item.kind] = make(map[string]*candidate)
		}
		byKind[item.kind][item.id] = item
	}

	for kind, cands := range byKind {
		state, err := s.getSourceState(ctx, s.db, kind)
		if err != nil {
			return time.Time{}, err
		}

		seqs := make([]uint64, 0, len(cands))
		for _, cand := range cands {
			seqs = append(seqs, uint64(cand.seq.Int64))
		}

		if err := s.readLogsBySeq(ctx, kind, state.epoch, seqs, func(logs []*criskv1.ReadLogsResponse_Item) error {
			var hits []*matchHit
			for _, item := range logs {
				cand, ok := cands[getItemID(item)]
				if !ok {
					continue
				}
				delete(cands, cand.id)

				input := getMatchInput(item)
				for exp, id := range mc.ids {
					if input != nil && s.isMatched(ctx, exp, input) {
						hits = append(hits, &matchHit{
							id:   cand.id,
							ts:   cand.ts,
							expr: id,
						})
					}
				}
			}

			return s.saveMatchHits(ctx, hits)
		}); err != nil {
			return time.Time{}, err
		}

		for _, cand := range cands {
			setFrom(cand.ts)
		}
	}

	return ret, nil
}

func (s *Server) prepareMatches(ctx context.Context, rule *riskv1.DetectionRule, now time.Time) (*matchCtx, error) {
	exprs := riskutils.GetMatches(rule.Spec)
	if len(exprs) == 0 {
		return nil, nil
	}

	s.exprMu.Lock()
	mc := s.getMatchCtxLocked(exprs)
	s.exprMu.Unlock()

	if len(mc.ids) != len(exprs) {
		return nil, errors.Errorf("Some match expressions of the DetectionRule are invalid")
	}

	state, err := getRuleState(ctx, s.db, rule.Metadata.Uid)
	if err != nil {
		return nil, err
	}

	if state == nil || state.revision != getRuleRevision(rule) || state.evaluatedThrough.IsZero() ||
		state.matchID == mc.maxID {
		return mc, nil
	}

	from := state.evaluatedThrough
	if floor := now.Add(-s.correctionHorizon); floor.Before(from) {
		from = floor
	}
	if from.Before(state.activeFrom) {
		from = state.activeFrom
	}

	matchFrom, err := s.backfillMatches(ctx, rule.Spec, mc, from.Add(-getLookback(rule.Spec)), time.Time{},
		maxMatchBackfill)
	if err != nil {
		return nil, err
	}

	return mc, s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE rule_state SET match_id = ?, match_from = ? WHERE uid = ? AND revision = ?`,
			mc.maxID, matchFrom, rule.Metadata.Uid, state.revision)
		return err
	})
}

func (s *Server) setEventLogs(ctx context.Context, events []*riskv1.Event) {
	if len(events) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, eventLogsTimeout)
	defer cancel()

	minTs := events[0].CreatedAt.AsTime()
	maxTs := minTs
	byID := make(map[string]*riskv1.Event)
	args := make([]any, 2, len(events)+2)
	for _, ev := range events {
		ts := ev.CreatedAt.AsTime()
		if ts.Before(minTs) {
			minTs = ts
		}
		if ts.After(maxTs) {
			maxTs = ts
		}
		byID[ev.Id] = ev
		args = append(args, ev.Id)
	}
	args[0], args[1] = minTs, maxTs

	seqs := make(map[riskv1.Event_Kind][]uint64)
	if err := queryRows(ctx, s.db, `SELECT kind, seq FROM event WHERE ts >= ? AND ts <= ? AND seq IS NOT NULL AND id IN (`+
		placeholders(len(events))+`)`, args, func(row rowScanner) error {
		var kind riskv1.Event_Kind
		var seq uint64
		if err := row.Scan(&kind, &seq); err != nil {
			return err
		}
		seqs[kind] = append(seqs[kind], seq)
		return nil
	}); err != nil {
		zap.L().Warn("Could not get the seqs of the Events", zap.Error(err))
		return
	}

	size := 0
	for kind, kindSeqs := range seqs {
		state, err := s.getSourceState(ctx, s.db, kind)
		if err != nil {
			zap.L().Warn("Could not get the source state", zap.Error(err))
			continue
		}

		if err := s.readLogsBySeq(ctx, kind, state.epoch, kindSeqs, func(logs []*criskv1.ReadLogsResponse_Item) error {
			for _, item := range logs {
				ev, ok := byID[getItemID(item)]
				itemSize := proto.Size(item)
				if !ok || size+itemSize > maxEventLogBytes {
					continue
				}
				size += itemSize
				setEventLog(ev, item)
			}
			return nil
		}); err != nil {
			zap.L().Warn("Could not get the logs of the Events", zap.Error(err))
		}
	}
}
