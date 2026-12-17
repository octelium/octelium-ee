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
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
)

const (
	scheduleInterval = 10 * time.Second
	runInterval      = time.Minute
	runIntervalNew   = 5 * time.Minute
	maxRunRange      = 24 * time.Hour
	maxBackoff       = 10 * time.Minute
	compilerVersion  = "2"
)

type ruleState struct {
	uid               string
	revision          string
	activeFrom        time.Time
	evaluatedThrough  time.Time
	scannedThrough    time.Time
	lastRunAt         time.Time
	lastRunDurationMs uint32
	lastError         string
	matchID           uint32
	matchFrom         time.Time
}

type ruleAttempt struct {
	revision string
	nextAt   time.Time
	failures int
}

func (s *Server) runScheduler(ctx context.Context) {
	runLoop(ctx, scheduleInterval, func(ctx context.Context) {
		if err := s.schedule(ctx, time.Now().UTC()); err != nil {
			zap.L().Warn("Could not schedule DetectionRules", zap.Error(err))
		}
	})
}

func (s *Server) listActiveRules(ctx context.Context, now time.Time) ([]*riskv1.DetectionRule, error) {
	ruleList, err := s.octeliumC.RiskC().ListDetectionRule(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	var ret []*riskv1.DetectionRule
	active := make(map[string]bool)
	for _, rule := range ruleList.Items {
		if rule.Spec == nil || rule.Spec.IsDisabled {
			continue
		}
		ret = append(ret, rule)
		active[rule.Metadata.Uid] = true
	}

	return ret, s.cleanupRuleStates(ctx, active, now)
}

func (s *Server) schedule(ctx context.Context, now time.Time) error {
	rules, err := s.listActiveRules(ctx, now)
	if err != nil {
		return err
	}

	if err := s.syncExprs(ctx, rules, now); err != nil {
		return err
	}

	for _, rule := range rules {
		uid := rule.Metadata.Uid
		revision := getRevision(rule.Spec)

		if !s.isDue(uid, revision, now) {
			continue
		}

		isBehind, err := s.prepareAndRunRule(ctx, rule, now)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}

			zap.L().Warn("Could not run DetectionRule",
				zap.String("name", rule.Metadata.Name), zap.Error(err))
			s.setRuleFailure(uid, revision, now)
			if err := s.saveRuleError(ctx, uid, err, now); err != nil {
				zap.L().Warn("Could not set the DetectionRule error", zap.Error(err))
			}
			continue
		}

		interval := runInterval
		switch {
		case isBehind:
			interval = 0
		case rule.Spec.GetNewValue() != nil:
			interval = runIntervalNew
		}
		s.setRuleSuccess(uid, revision, now.Add(interval))
	}

	return nil
}

func (s *Server) isDue(uid, revision string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	attempt, ok := s.attempts[uid]

	return !ok || attempt.revision != revision || !now.Before(attempt.nextAt)
}

func (s *Server) setRuleSuccess(uid, revision string, nextAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.attempts[uid] = &ruleAttempt{
		revision: revision,
		nextAt:   nextAt,
	}
}

func (s *Server) setRuleFailure(uid, revision string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	failures := 1
	if attempt, ok := s.attempts[uid]; ok && attempt.revision == revision {
		failures = attempt.failures + 1
	}

	s.attempts[uid] = &ruleAttempt{
		revision: revision,
		nextAt:   now.Add(min(scheduleInterval<<min(failures, 6), maxBackoff)),
		failures: failures,
	}
}

func (s *Server) saveRuleError(ctx context.Context, uid string, runErr error, now time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO rule_state (uid, last_error, last_run_at) VALUES (?, ?, ?)
ON CONFLICT (uid) DO UPDATE SET last_error = excluded.last_error, last_run_at = excluded.last_run_at`,
			uid, runErr.Error(), now)
		return err
	})
}

func getRevision(spec *riskv1.DetectionRule_Spec) string {
	item := &riskv1.DetectionRule_Spec{
		Filter: spec.Filter,
		Type:   spec.Type,
	}

	itemBytes, _ := proto.MarshalOptions{Deterministic: true}.Marshal(item)

	return vutils.Sha256SumHex(append(
		fmt.Appendf(nil, "%s:%v:", compilerVersion, riskutils.GetGroupBy(spec)), itemBytes...))[:32]
}

func getRuleState(ctx context.Context, q querier, uid string) (*ruleState, error) {
	ret := &ruleState{
		uid: uid,
	}

	var revision, lastError sql.NullString
	var activeFrom, evaluatedThrough, scannedThrough, lastRunAt, matchFrom sql.NullTime
	var lastRunDurationMs, matchID sql.NullInt64

	err := q.QueryRowContext(ctx, `
SELECT revision, active_from, evaluated_through, scanned_through, last_run_at, last_run_duration_ms, last_error,
	match_id, match_from
FROM rule_state WHERE uid = ?`, uid).Scan(
		&revision, &activeFrom, &evaluatedThrough, &scannedThrough, &lastRunAt, &lastRunDurationMs, &lastError,
		&matchID, &matchFrom)
	switch {
	case err == nil:
		ret.revision = revision.String
		ret.activeFrom = activeFrom.Time
		ret.evaluatedThrough = evaluatedThrough.Time
		ret.scannedThrough = scannedThrough.Time
		ret.lastRunAt = lastRunAt.Time
		ret.lastRunDurationMs = uint32(lastRunDurationMs.Int64)
		ret.lastError = lastError.String
		ret.matchID = uint32(matchID.Int64)
		ret.matchFrom = matchFrom.Time
		return ret, nil
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	default:
		return nil, err
	}
}

func saveRuleState(ctx context.Context, tx *sql.Tx, state *ruleState) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO rule_state
	(uid, revision, active_from, evaluated_through, scanned_through, last_run_at, last_run_duration_ms, last_error,
	match_id, match_from)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (uid) DO UPDATE SET revision = excluded.revision, active_from = excluded.active_from,
	evaluated_through = excluded.evaluated_through, scanned_through = excluded.scanned_through,
	last_run_at = excluded.last_run_at, last_run_duration_ms = excluded.last_run_duration_ms,
	last_error = excluded.last_error, match_id = excluded.match_id, match_from = excluded.match_from`,
		state.uid, state.revision, nullTime(state.activeFrom), nullTime(state.evaluatedThrough),
		nullTime(state.scannedThrough), nullTime(state.lastRunAt), state.lastRunDurationMs, nullStr(state.lastError),
		state.matchID, nullTime(state.matchFrom))

	return err
}

func (s *Server) activateRule(ctx context.Context, tx *sql.Tx, uid, revision string, prev *ruleState, now time.Time) error {
	activeFrom := now.Add(-s.lateness)
	if prev != nil && !prev.evaluatedThrough.IsZero() {
		activeFrom = prev.evaluatedThrough
	}

	var scannedThrough sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT MAX(ingested_at) FROM event`).Scan(&scannedThrough); err != nil {
		return err
	}

	if err := saveRuleState(ctx, tx, &ruleState{
		uid:              uid,
		revision:         revision,
		activeFrom:       activeFrom,
		evaluatedThrough: activeFrom,
		scannedThrough:   scannedThrough.Time,
	}); err != nil {
		return err
	}

	return s.refreshEntityRisks(ctx, tx, now)
}

func (s *Server) getRewind(ctx context.Context, q querier, kinds []riskv1.Event_Kind,
	scannedThrough, now time.Time) (time.Time, time.Time, error) {
	floor := now.Add(-s.correctionHorizon)
	if scannedThrough.IsZero() {
		scannedThrough = floor
	}

	b := &builder{}
	query := fmt.Sprintf(`SELECT MIN(ts) FILTER (WHERE ts >= %s OR ts >= ingested_at - %s), MAX(ingested_at) FROM event
WHERE ingested_at > %s AND %s`, b.p(floor.UTC()), intervalLiteral(s.correctionHorizon), b.p(scannedThrough.UTC()),
		b.in("kind", enumArgs(kinds)))

	var rewindFrom, maxIngestedAt sql.NullTime
	if err := q.QueryRowContext(ctx, query, b.args...).Scan(&rewindFrom, &maxIngestedAt); err != nil {
		return time.Time{}, time.Time{}, err
	}

	return rewindFrom.Time, maxIngestedAt.Time, nil
}

func (s *Server) prepareAndRunRule(ctx context.Context, rule *riskv1.DetectionRule, now time.Time) (bool, error) {
	if err := riskutils.ValidateDetectionRuleSpec(rule.Spec); err != nil {
		return false, err
	}

	mc, err := s.prepareMatches(ctx, rule, now)
	if err != nil {
		return false, err
	}

	return s.runRule(ctx, rule, mc, now)
}

func (s *Server) runRule(ctx context.Context, rule *riskv1.DetectionRule, mc *matchCtx, now time.Time) (bool, error) {
	if err := riskutils.ValidateDetectionRuleSpec(rule.Spec); err != nil {
		return false, err
	}

	isBehind := false
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var err error
		isBehind, err = s.doRunRule(ctx, tx, rule, mc, now)
		return err
	})

	return isBehind, err
}

func (s *Server) doRunRule(ctx context.Context, tx *sql.Tx, rule *riskv1.DetectionRule,
	mc *matchCtx, now time.Time) (bool, error) {
	uid := rule.Metadata.Uid
	kinds := riskutils.GetKinds(rule.Spec)
	revision := getRevision(rule.Spec)

	state, err := getRuleState(ctx, tx, uid)
	if err != nil {
		return false, err
	}

	if state == nil || state.revision != revision || state.evaluatedThrough.IsZero() {
		return true, s.activateRule(ctx, tx, uid, revision, state, now)
	}

	if mc.hasExprs() {
		if state.matchID != mc.maxID {
			return false, nil
		}
		mc.from = state.matchFrom
	}

	if usesUsers(rule.Spec) && !s.isUsersSynced() {
		return false, nil
	}

	hi, err := s.getWatermark(ctx, tx, kinds)
	if err != nil {
		return false, err
	}
	if hi.IsZero() {
		return false, nil
	}

	rewindFrom, scannedThrough, err := s.getRewind(ctx, tx, kinds, state.scannedThrough, now)
	if err != nil {
		return false, err
	}

	lo := state.evaluatedThrough
	if !rewindFrom.IsZero() && rewindFrom.Before(lo) {
		lo = rewindFrom
	}
	if lo.Before(state.activeFrom) {
		lo = state.activeFrom
	}
	if !lo.Before(hi) {
		return false, nil
	}

	isBehind := false
	if limit := lo.Add(maxRunRange); hi.After(limit) {
		hi = limit
		isBehind = true
	}

	startedAt := time.Now()

	warning, err := s.evaluateRule(ctx, tx, rule, state, mc, lo, hi, now)
	if err != nil {
		return false, err
	}

	if hi.After(state.evaluatedThrough) {
		state.evaluatedThrough = hi
	}
	if scannedThrough.After(state.scannedThrough) {
		state.scannedThrough = scannedThrough
	}
	state.lastRunAt = now
	state.lastRunDurationMs = uint32(time.Since(startedAt).Milliseconds())
	state.lastError = warning

	return isBehind, saveRuleState(ctx, tx, state)
}

func getLimitWarning(m *merger) string {
	switch {
	case m.dropped > 0:
		return fmt.Sprintf(
			"The DetectionRule raised more than %d Detections within an hour. %d matches were ignored",
			maxRuleDetections, m.dropped)
	case m.limit <= 0:
		return fmt.Sprintf(
			"The DetectionRule raised %d Detections within an hour. It cannot raise new Detections for now",
			maxRuleDetections)
	default:
		return ""
	}
}

func (s *Server) evaluateRule(ctx context.Context, tx *sql.Tx, rule *riskv1.DetectionRule, state *ruleState,
	mc *matchCtx, lo, hi, now time.Time) (string, error) {
	uid := rule.Metadata.Uid

	var recentCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM detection WHERE rule_uid = ? AND created_at > ?`,
		uid, now.Add(-ruleDetectionsPeriod)).Scan(&recentCount); err != nil {
		return "", err
	}

	mergePeriod := riskutils.GetMergePeriod(rule.Spec)
	detections, err := listDetections(ctx, tx,
		`rule_uid = ? AND revision = ? AND last_match_at > ? AND first_match_at < ? AND NOT is_retracted`,
		[]any{uid, state.revision, lo.Add(-mergePeriod).UTC(), hi.Add(mergePeriod).UTC()})
	if err != nil {
		return "", err
	}

	gaps, err := s.getGaps(ctx, tx, riskutils.GetKinds(rule.Spec), now)
	if err != nil {
		return "", err
	}

	if gap := mc.getGap(); gap != nil {
		gaps = append(gaps, gap)
	}

	m := newMerger(rule, state.revision, maxRuleDetections-recentCount, detections)
	if err := s.evaluate(ctx, tx, rule.Spec, mc, gaps, lo, hi, m); err != nil {
		return "", err
	}

	if err := retractDetections(ctx, tx, rule.Spec, mc, m, state.scannedThrough, lo, hi); err != nil {
		return "", err
	}

	if err := s.setEvents(ctx, tx, rule.Spec, mc, m.changed); err != nil {
		return "", err
	}

	hasRisk := false
	for _, det := range m.changed {
		det.touch(now, nil, "")
		hasRisk = hasRisk || det.item.Status.Risk != nil
	}

	if err := s.saveDetections(ctx, tx, m.changed); err != nil {
		return "", err
	}

	for _, det := range m.changed {
		switch {
		case det.isNew:
			if err := s.addFeedCreate(ctx, tx, det.item, now); err != nil {
				return "", err
			}
		case det.item.Status.IsRetracted:
			if err := s.addFeedUpdate(ctx, tx, det.item, det.oldItem, now); err != nil {
				return "", err
			}
		}
	}

	if hasRisk {
		if err := s.refreshEntityRisks(ctx, tx, now); err != nil {
			return "", err
		}
	}

	return getLimitWarning(m), nil
}

func retractDetections(ctx context.Context, q querier, spec *riskv1.DetectionRule_Spec,
	mc *matchCtx, m *merger, scannedThrough, lo, hi time.Time) error {
	if spec.GetSequence() == nil {
		return nil
	}

	for _, det := range m.getUnmatched(lo, hi) {
		hasLate, err := hasLateLastEvent(ctx, q, spec, mc, det, scannedThrough)
		if err != nil {
			return err
		}
		if hasLate {
			m.retract(det)
		}
	}

	return nil
}

func hasLateLastEvent(ctx context.Context, q querier, spec *riskv1.DetectionRule_Spec,
	mc *matchCtx, det *detection, scannedThrough time.Time) (bool, error) {
	seq := spec.GetSequence()

	b := &builder{
		mc:   mc,
		tsLo: det.item.Status.FirstEventAt.AsTime(),
		tsHi: det.lastMatchAt,
	}
	filter, err := b.ruleFilter(spec)
	if err != nil {
		return false, err
	}
	last, err := b.filter(seq.Last)
	if err != nil {
		return false, err
	}

	conds := []string{
		filter, last,
		fmt.Sprintf("e.ts >= %s", b.p(det.item.Status.FirstEventAt.AsTime())),
		fmt.Sprintf("e.ts < %s", b.p(det.lastMatchAt.UTC())),
		fmt.Sprintf("e.ingested_at > %s", b.p(scannedThrough.UTC())),
	}
	for i, val := range getGroupValues(det.groupKey) {
		conds = append(conds, fmt.Sprintf("CAST(e.%s AS VARCHAR) = %s", fieldCols[seq.GroupBy[i]].col, b.p(val)))
	}

	var ret bool
	err = q.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) > 0 FROM %s WHERE %s`,
		b.from(), strings.Join(conds, " AND ")), b.args...).Scan(&ret)

	return ret, err
}

func (s *Server) evaluate(ctx context.Context, q queryer, spec *riskv1.DetectionRule_Spec,
	mc *matchCtx, gaps []*gapRange, lo, hi time.Time, m *merger) error {
	c, err := compile(spec, mc, lo, hi)
	if err != nil {
		return err
	}

	rows, err := q.QueryContext(ctx, c.query, c.args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	lookback := getLookback(spec)
	for rows.Next() {
		item, err := c.scan(rows)
		if err != nil {
			return err
		}

		item.isPartial = needsFullHistory(spec) && hasGap(gaps, item.at.Add(-lookback), item.at)
		m.add(item)
	}

	return rows.Err()
}

type gapRange struct {
	from time.Time
	to   time.Time
}

func (s *Server) getGaps(ctx context.Context, q queryer, kinds []riskv1.Event_Kind, now time.Time) ([]*gapRange, error) {
	ret := []*gapRange{
		{
			to: now.Add(-s.eventRetention),
		},
	}

	b := &builder{}
	rows, err := q.QueryContext(ctx,
		`SELECT from_ts, to_ts FROM coverage_gap WHERE `+b.in("kind", enumArgs(kinds)), b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var from, to sql.NullTime
		if err := rows.Scan(&from, &to); err != nil {
			return nil, err
		}
		ret = append(ret, &gapRange{
			from: from.Time,
			to:   to.Time,
		})
	}

	return ret, rows.Err()
}

func hasGap(gaps []*gapRange, lo, hi time.Time) bool {
	for _, gap := range gaps {
		if (gap.from.IsZero() || gap.from.Before(hi)) && (gap.to.IsZero() || !gap.to.Before(lo)) {
			return true
		}
	}

	return false
}

func (s *Server) cleanupRuleStates(ctx context.Context, active map[string]bool, now time.Time) error {
	var stale []string
	if err := queryRows(ctx, s.db, `SELECT uid FROM rule_state`, nil, func(row rowScanner) error {
		var uid string
		if err := row.Scan(&uid); err != nil {
			return err
		}
		if !active[uid] {
			stale = append(stale, uid)
		}
		return nil
	}); err != nil {
		return err
	}

	if len(stale) == 0 {
		return nil
	}

	s.mu.Lock()
	for _, uid := range stale {
		delete(s.attempts, uid)
	}
	s.mu.Unlock()

	return s.withTx(ctx, func(tx *sql.Tx) error {
		for _, uid := range stale {
			if _, err := tx.ExecContext(ctx, `DELETE FROM rule_state WHERE uid = ?`, uid); err != nil {
				return err
			}
		}

		return s.refreshEntityRisks(ctx, tx, now)
	})
}
