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
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

const (
	scheduleInterval  = 10 * time.Second
	runInterval       = time.Minute
	runIntervalNew    = 5 * time.Minute
	runIntervalFactor = 10
	minRunRange       = time.Minute
	maxRunRange       = 24 * time.Hour
	maxBackoff        = 10 * time.Minute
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
	droppedCount      uint64
	lastDroppedAt     time.Time
}

type ruleRun struct {
	rule           *riskv1.DetectionRule
	state          *ruleState
	mc             *matchCtx
	now            time.Time
	startedAt      time.Time
	frontier       time.Time
	hi             time.Time
	scannedThrough time.Time
	late           map[string]time.Time
	gaps           []*gapRange
	matches        []*match
	evidence       *evidence
	created        []*riskv1.Detection
}

type runResult struct {
	isBehind bool
	duration time.Duration
}

type ruleAttempt struct {
	revision string
	nextAt   time.Time
	failures int
	isBehind bool
}

func (s *Server) runScheduler(ctx context.Context) {
	runLoop(ctx, scheduleInterval, func(ctx context.Context) {
		if err := s.schedule(ctx, time.Now().UTC()); err != nil {
			zap.L().Warn("Could not schedule DetectionRules", zap.Error(err))
		}
	})
}

func getRuleRevision(rule *riskv1.DetectionRule) string {
	if revision := rule.GetStatus().GetRevision(); revision != "" {
		return revision
	}

	return rule.Metadata.Uid
}

func (s *Server) listRules(ctx context.Context) ([]*riskv1.DetectionRule, error) {
	ruleList, err := s.octeliumC.RiskC().ListDetectionRule(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	return ruleList.Items, nil
}

func getActiveRules(rules []*riskv1.DetectionRule) []*riskv1.DetectionRule {
	var ret []*riskv1.DetectionRule
	for _, rule := range rules {
		if rule.Spec != nil && !rule.Spec.IsDisabled {
			ret = append(ret, rule)
		}
	}

	return ret
}

func (s *Server) schedule(ctx context.Context, now time.Time) error {
	allRules, err := s.listRules(ctx)
	if err != nil {
		return err
	}

	if err := s.reconcileRules(ctx, allRules, now); err != nil {
		return err
	}

	rules := getActiveRules(allRules)
	if err := s.cleanupRuleStates(ctx, rules); err != nil {
		return err
	}

	if err := s.syncExprs(ctx, rules, now); err != nil {
		return err
	}

	for _, rule := range rules {
		uid := rule.Metadata.Uid
		revision := getRuleRevision(rule)

		if !s.isDue(uid, revision, now) {
			continue
		}

		startedAt := time.Now()
		res, err := s.prepareAndRunRule(ctx, rule, now)
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		addRuleRun(ctx, startedAt, err)
		if err != nil {

			zap.L().Warn("Could not run DetectionRule",
				zap.String("name", rule.Metadata.Name), zap.Error(err))
			s.setRuleFailure(uid, revision, res.duration, now)
			if err := s.saveRuleError(ctx, uid, err, res.duration, now); err != nil {
				zap.L().Warn("Could not set the DetectionRule error", zap.Error(err))
			}
			continue
		}

		s.setRuleSuccess(uid, revision, now.Add(getRunInterval(rule.Spec, res)), res.isBehind)
	}

	return nil
}

func getRunInterval(spec *riskv1.DetectionRule_Spec, res runResult) time.Duration {
	ret := runInterval
	switch {
	case res.isBehind:
		return 0
	case spec.GetNewValue() != nil:
		ret = runIntervalNew
	}

	return max(ret, runIntervalFactor*res.duration)
}

func (s *Server) isDue(uid, revision string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	attempt, ok := s.attempts[uid]

	return !ok || attempt.revision != revision || !now.Before(attempt.nextAt)
}

func (s *Server) setRuleSuccess(uid, revision string, nextAt time.Time, isBehind bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.attempts[uid] = &ruleAttempt{
		revision: revision,
		nextAt:   nextAt,
		isBehind: isBehind,
	}
}

func (s *Server) setRuleFailure(uid, revision string, duration time.Duration, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	failures := 1
	if attempt, ok := s.attempts[uid]; ok && attempt.revision == revision {
		failures = attempt.failures + 1
	}

	backoff := min(scheduleInterval<<min(failures, 6), maxBackoff)
	s.attempts[uid] = &ruleAttempt{
		revision: revision,
		nextAt:   now.Add(max(backoff, runIntervalFactor*duration)),
		failures: failures,
		isBehind: true,
	}
}

func (s *Server) saveRuleError(ctx context.Context, uid string, runErr error,
	duration time.Duration, now time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO rule_state (uid, last_error, last_run_at, last_run_duration_ms) VALUES (?, ?, ?, ?)
ON CONFLICT (uid) DO UPDATE SET last_error = excluded.last_error, last_run_at = excluded.last_run_at,
	last_run_duration_ms = excluded.last_run_duration_ms`,
			uid, runErr.Error(), now, uint32(duration.Milliseconds()))
		return err
	})
}

func getRuleState(ctx context.Context, q querier, uid string) (*ruleState, error) {
	ret := &ruleState{
		uid: uid,
	}

	var revision, lastError sql.NullString
	var activeFrom, evaluatedThrough, scannedThrough, lastRunAt, matchFrom, lastDroppedAt sql.NullTime
	var lastRunDurationMs, matchID sql.NullInt64

	err := q.QueryRowContext(ctx, `
SELECT revision, active_from, evaluated_through, scanned_through, last_run_at, last_run_duration_ms, last_error,
	match_id, match_from, dropped_count, last_dropped_at
FROM rule_state WHERE uid = ?`, uid).Scan(
		&revision, &activeFrom, &evaluatedThrough, &scannedThrough, &lastRunAt, &lastRunDurationMs, &lastError,
		&matchID, &matchFrom, &ret.droppedCount, &lastDroppedAt)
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
		ret.lastDroppedAt = lastDroppedAt.Time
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
	match_id, match_from, dropped_count, last_dropped_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (uid) DO UPDATE SET revision = excluded.revision, active_from = excluded.active_from,
	evaluated_through = excluded.evaluated_through, scanned_through = excluded.scanned_through,
	last_run_at = excluded.last_run_at, last_run_duration_ms = excluded.last_run_duration_ms,
	last_error = excluded.last_error, match_id = excluded.match_id, match_from = excluded.match_from,
	dropped_count = excluded.dropped_count, last_dropped_at = excluded.last_dropped_at`,
		state.uid, state.revision, nullTime(state.activeFrom), nullTime(state.evaluatedThrough),
		nullTime(state.scannedThrough), nullTime(state.lastRunAt), state.lastRunDurationMs, nullStr(state.lastError),
		state.matchID, nullTime(state.matchFrom), state.droppedCount, nullTime(state.lastDroppedAt))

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

	return saveRuleState(ctx, tx, &ruleState{
		uid:              uid,
		revision:         revision,
		activeFrom:       activeFrom,
		evaluatedThrough: activeFrom,
		scannedThrough:   scannedThrough.Time,
	})
}

func getRequiredConds(spec *riskv1.DetectionRule_Spec) []string {
	var ret []string
	fields := getGroupFields(spec)

	switch spec.Type.(type) {
	case *riskv1.DetectionRule_Spec_NewValue_:
		fields = append(fields, spec.GetNewValue().Fields...)
	case *riskv1.DetectionRule_Spec_ImpossibleTravel_:
		ret = append(ret, getTravelConds()...)
	}

	for _, field := range fields {
		ret = append(ret, fmt.Sprintf("e.%s IS NOT NULL", fieldCols[field].col))
	}

	return append(ret, getMeasureConds(spec)...)
}

func getRelevantConds(b *builder, spec *riskv1.DetectionRule_Spec) ([]string, error) {
	ret := getRequiredConds(spec)

	if seq := spec.GetSequence(); seq != nil {
		first, err := b.filter(seq.First)
		if err != nil {
			return nil, err
		}
		last, err := b.filter(seq.Last)
		if err != nil {
			return nil, err
		}
		ret = append(ret, fmt.Sprintf("(%s OR %s)", first, last))
	}

	return ret, nil
}

func (s *Server) getLateGroups(ctx context.Context, q queryer, spec *riskv1.DetectionRule_Spec, mc *matchCtx,
	scannedThrough, frontier, now time.Time) (map[string]time.Time, time.Time, error) {
	floor := now.Add(-s.correctionHorizon)
	if scannedThrough.IsZero() {
		scannedThrough = floor
	}

	b := &builder{
		mc:   mc,
		tsLo: scannedThrough.Add(-s.correctionHorizon),
		tsHi: frontier,
	}

	conds := []string{
		fmt.Sprintf("e.ingested_at > %s", b.p(scannedThrough.UTC())),
		fmt.Sprintf("e.ts < %s", b.p(frontier.UTC())),
		fmt.Sprintf("(e.ts >= %s OR e.ts >= e.ingested_at - %s)", b.p(floor.UTC()), intervalLiteral(s.correctionHorizon)),
		b.in("e.kind", enumArgs(riskutils.GetKinds(spec))),
	}

	filter, err := b.ruleFilter(spec)
	if err != nil {
		return nil, time.Time{}, err
	}
	conds = append(conds, filter)

	relevant, err := getRelevantConds(b, spec)
	if err != nil {
		return nil, time.Time{}, err
	}
	conds = append(conds, relevant...)

	fields := getGroupFields(spec)
	var cols []string
	for _, field := range fields {
		cols = append(cols, fmt.Sprintf("CAST(e.%s AS VARCHAR)", fieldCols[field].col))
	}

	query := fmt.Sprintf(`SELECT %s FROM %s WHERE %s GROUP BY ALL`,
		joinCols(cols, []string{"MIN(e.ts)"}), b.from(), strings.Join(conds, " AND "))
	if len(cols) == 0 {
		query = fmt.Sprintf(`SELECT MIN(e.ts) FROM %s WHERE %s HAVING COUNT(*) > 0`,
			b.from(), strings.Join(conds, " AND "))
	}

	ret := make(map[string]time.Time)
	if err := queryRows(ctx, q, query, b.args, func(row rowScanner) error {
		vals := make([]sql.NullString, len(fields))
		var minTs time.Time
		dests := make([]any, 0, len(vals)+1)
		for i := range vals {
			dests = append(dests, &vals[i])
		}
		dests = append(dests, &minTs)
		if err := row.Scan(dests...); err != nil {
			return err
		}

		items := make([]string, 0, len(vals))
		for _, val := range vals {
			items = append(items, val.String)
		}
		ret[getGroupKeyFromValues(items)] = minTs
		return nil
	}); err != nil {
		return nil, time.Time{}, err
	}

	var maxIngestedAt sql.NullTime
	b = &builder{}
	if err := queryRows(ctx, q, fmt.Sprintf(`SELECT MAX(ingested_at) FROM event WHERE ingested_at > %s AND %s`,
		b.p(scannedThrough.UTC()), b.in("kind", enumArgs(riskutils.GetKinds(spec)))), b.args,
		func(row rowScanner) error {
			return row.Scan(&maxIngestedAt)
		}); err != nil {
		return nil, time.Time{}, err
	}

	return ret, maxIngestedAt.Time, nil
}

func loadGroupRows(ctx context.Context, q queryer, ruleUID, revision string,
	keys []string, after time.Time) ([]*detection, error) {
	if len(keys) == 0 {
		return nil, nil
	}

	var ret []*detection
	err := queryRows(ctx, q, fmt.Sprintf(`SELECT %s, next_anchor FROM (
	SELECT *, lead(anchor_at) OVER (PARTITION BY group_key ORDER BY anchor_at, created_at, uid) AS next_anchor,
		row_number() OVER (PARTITION BY group_key ORDER BY anchor_at DESC, created_at DESC, uid DESC) AS rn
	FROM detection
	WHERE origin = %d AND rule_uid = ? AND revision = ? AND NOT is_retracted AND group_key IN (SELECT unnest(?))
) WHERE rn = 1 OR least(merge_expires_at, COALESCE(next_anchor, merge_expires_at)) > ?`,
		detectionCols, originRule),
		[]any{ruleUID, revision, keys, after.UTC()}, func(row rowScanner) error {
			var nextAnchor sql.NullTime
			det, err := scanDetection(row, &nextAnchor)
			if err != nil {
				return err
			}
			det.rangeEnd = det.item.Status.MergeExpiresAt.AsTime()
			if nextAnchor.Valid && nextAnchor.Time.Before(det.rangeEnd) {
				det.rangeEnd = nextAnchor.Time
			}
			ret = append(ret, det)
			return nil
		})

	return ret, err
}

func (s *Server) prepareAndRunRule(ctx context.Context, rule *riskv1.DetectionRule, now time.Time) (runResult, error) {
	if err := riskutils.ValidateDetectionRuleSpec(rule.Spec); err != nil {
		return runResult{}, err
	}

	mc, err := s.prepareMatches(ctx, rule, now)
	if err != nil {
		return runResult{}, err
	}

	return s.runRule(ctx, rule, mc, now)
}

func (s *Server) runRule(ctx context.Context, rule *riskv1.DetectionRule,
	mc *matchCtx, now time.Time) (runResult, error) {
	if err := riskutils.ValidateDetectionRuleSpec(rule.Spec); err != nil {
		return runResult{}, err
	}

	uid := rule.Metadata.Uid
	revision := getRuleRevision(rule)

	state, err := getRuleState(ctx, s.db, uid)
	if err != nil {
		return runResult{}, err
	}

	if state == nil || state.revision != revision || state.evaluatedThrough.IsZero() {
		return runResult{isBehind: true}, s.withTx(ctx, func(tx *sql.Tx) error {
			return s.activateRule(ctx, tx, uid, revision, state, now)
		})
	}

	run := newRuleRun(rule, state, mc, now)

	isBehind, err := s.evaluateRule(ctx, run)
	ret := runResult{
		isBehind: isBehind,
		duration: time.Since(run.startedAt),
	}
	if err != nil || run.hi.IsZero() {
		return ret, err
	}

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		return s.saveRun(ctx, tx, run)
	}); err != nil {
		return ret, err
	}

	addDetections(ctx, run.created)

	return ret, nil
}

func newRuleRun(rule *riskv1.DetectionRule, state *ruleState, mc *matchCtx, now time.Time) *ruleRun {
	return &ruleRun{
		rule:      rule,
		state:     state,
		mc:        mc,
		now:       now,
		startedAt: time.Now(),
		late:      make(map[string]time.Time),
		evidence:  newEvidence(),
	}
}

func (s *Server) evaluateRule(ctx context.Context, run *ruleRun) (bool, error) {
	runCtx, cancel := context.WithTimeout(ctx, s.maxRunDuration)
	defer cancel()

	ret, err := s.doEvaluateRule(runCtx, run)
	if err != nil && runCtx.Err() != nil && ctx.Err() == nil {
		return false, errors.Errorf("The evaluation was stopped because it took more than %s. "+
			"Narrow down the Condition of the DetectionRule or shorten its time window", s.maxRunDuration)
	}

	return ret, err
}

func (s *Server) doEvaluateRule(ctx context.Context, run *ruleRun) (bool, error) {
	spec, state := run.rule.Spec, run.state

	if run.mc.hasExprs() {
		if state.matchID != run.mc.maxID {
			return false, nil
		}
		run.mc.from = state.matchFrom
	}

	if usesUsers(spec) && !s.isUsersSynced() {
		return false, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	watermark, err := s.getWatermark(ctx, tx, riskutils.GetKinds(spec))
	if err != nil || watermark.IsZero() {
		return false, err
	}

	frontier := state.evaluatedThrough
	if watermark.Before(frontier) {
		watermark = frontier
	}

	hi, err := s.getRunEnd(ctx, tx, spec, frontier, watermark)
	if err != nil {
		return false, err
	}

	lateGroups, scannedThrough, err := s.getLateGroups(ctx, tx, spec, run.mc, state.scannedThrough, frontier, run.now)
	if err != nil {
		return false, err
	}

	if len(lateGroups) == 0 && !frontier.Before(hi) {
		return false, nil
	}

	for key, at := range lateGroups {
		if at.Before(state.activeFrom) {
			at = state.activeFrom
		}
		if at.Before(frontier) {
			run.late[key] = at
		}
	}

	run.gaps, err = s.getRuleGaps(ctx, tx, spec, run.mc, run.now)
	if err != nil {
		return false, err
	}

	run.frontier, run.scannedThrough = frontier, scannedThrough

	sw, err := s.getRunSweeper(ctx, tx, run)
	if err != nil {
		return false, err
	}

	if lo := sw.getRunFrom(frontier); lo.Before(frontier) {
		run.matches, err = s.evaluate(ctx, tx, spec, run.mc, run.gaps, lo, frontier,
			slices.Collect(maps.Keys(run.late))...)
		if err != nil {
			return false, err
		}
	}
	if frontier.Before(hi) {
		matches, err := s.evaluate(ctx, tx, spec, run.mc, run.gaps, frontier, hi)
		if err != nil {
			return false, err
		}
		run.matches = append(run.matches, matches...)
	}

	if _, err := s.sweepRun(ctx, tx, run, sw); err != nil {
		return false, err
	}

	run.hi = hi

	return hi.Before(watermark), nil
}

func (s *Server) getRunSweeper(ctx context.Context, tx *sql.Tx, run *ruleRun) (*sweeper, error) {
	uid := run.rule.Metadata.Uid

	var recentCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM detection WHERE rule_uid = ? AND created_at > ?`,
		uid, run.now.Add(-ruleDetectionsPeriod)).Scan(&recentCount); err != nil {
		return nil, err
	}

	ret := newSweeper(run.rule, run.state.revision, run.frontier, maxRuleDetections-recentCount, run.now)

	lateFrom := run.frontier
	for key, at := range run.late {
		ret.setLate(key, at)
		if at.Before(lateFrom) {
			lateFrom = at
		}
	}

	rows, err := loadGroupRows(ctx, tx, uid, run.state.revision, slices.Collect(maps.Keys(run.late)), lateFrom)
	if err != nil {
		return nil, err
	}
	ret.addRows(rows)

	return ret, nil
}

func (s *Server) sweepRun(ctx context.Context, tx *sql.Tx, run *ruleRun, sw *sweeper) ([]*detection, error) {
	keys := make(map[string]bool)
	for _, m := range run.matches {
		if _, ok := sw.groups[m.groupKey]; !ok {
			keys[m.groupKey] = true
		}
	}

	rows, err := loadGroupRows(ctx, tx, run.rule.Metadata.Uid, run.state.revision,
		slices.Collect(maps.Keys(keys)), run.hi)
	if err != nil {
		return nil, err
	}
	sw.addRows(rows)

	sw.run(run.matches)

	ret := sw.getChanged()

	return ret, s.setEvents(ctx, tx, run.rule.Spec, run.mc, ret, run.evidence)
}

func (s *Server) saveRun(ctx context.Context, tx *sql.Tx, run *ruleRun) error {
	sw, err := s.getRunSweeper(ctx, tx, run)
	if err != nil {
		return err
	}

	changed, err := s.sweepRun(ctx, tx, run, sw)
	if err != nil {
		return err
	}

	items := make([]*savedDetection, 0, len(changed))
	for _, det := range changed {
		items = append(items, &savedDetection{det: det})
		if det.isNew {
			run.created = append(run.created, det.item)
		}
	}

	if err := s.saveDetections(ctx, tx, items, run.now); err != nil {
		return err
	}

	state := run.state
	if sw.dropped > 0 {
		state.droppedCount += sw.dropped
		state.lastDroppedAt = run.now
	}
	state.evaluatedThrough = run.hi
	if run.scannedThrough.After(state.scannedThrough) {
		state.scannedThrough = run.scannedThrough
	}
	state.lastRunAt = run.now
	state.lastRunDurationMs = uint32(time.Since(run.startedAt).Milliseconds())
	state.lastError = getLimitWarning(sw.dropped, sw.limit)

	return saveRuleState(ctx, tx, state)
}

func (s *Server) getRunEnd(ctx context.Context, q queryer, spec *riskv1.DetectionRule_Spec,
	from, to time.Time) (time.Time, error) {
	if limit := from.Add(maxRunRange); to.After(limit) {
		to = limit
	}

	limit := from.Add(minRunRange)
	if spec.GetNewValue() != nil || !to.After(limit) {
		return to, nil
	}

	b := &builder{}
	ret := to
	if err := queryRows(ctx, q, fmt.Sprintf(`SELECT ts FROM event WHERE %s AND ts >= %s AND ts < %s
ORDER BY ts LIMIT 1 OFFSET %d`,
		b.in("kind", enumArgs(riskutils.GetKinds(spec))), b.p(from.UTC()), b.p(to.UTC()), s.maxRunEvents), b.args,
		func(row rowScanner) error {
			return row.Scan(&ret)
		}); err != nil {
		return time.Time{}, err
	}

	if ret.Before(limit) {
		return limit, nil
	}

	return ret.UTC(), nil
}

func getLimitWarning(dropped uint64, limit int) string {
	switch {
	case dropped > 0:
		return fmt.Sprintf(
			"The DetectionRule created more than %d Detections within an hour. %d matches were ignored",
			maxRuleDetections, dropped)
	case limit <= 0:
		return fmt.Sprintf(
			"The DetectionRule created %d Detections within an hour. It cannot create new Detections for now",
			maxRuleDetections)
	default:
		return ""
	}
}

func (s *Server) evaluate(ctx context.Context, q queryer, spec *riskv1.DetectionRule_Spec,
	mc *matchCtx, gaps []*gapRange, lo, hi time.Time, groups ...string) ([]*match, error) {
	c, err := compile(spec, mc, lo, hi, groups...)
	if err != nil {
		return nil, err
	}

	rows, err := q.QueryContext(ctx, c.query, c.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ret []*match
	for rows.Next() {
		item, err := c.scan(rows)
		if err != nil {
			return nil, err
		}

		if spec.GetNewValue() != nil && !isLearned(gaps, getLookback(spec), item.at) {
			continue
		}

		ret = append(ret, item)
	}

	return ret, rows.Err()
}

type gapRange struct {
	from time.Time
	to   time.Time
}

func (s *Server) getGaps(ctx context.Context, q queryer, kinds []riskv1.Event_Kind, now time.Time) ([]*gapRange, error) {
	trimmedBefore, err := getEventsTrimmedBefore(ctx, q)
	if err != nil {
		return nil, err
	}

	retainedFrom := now.Add(-s.eventRetention)
	if trimmedBefore.After(retainedFrom) {
		retainedFrom = trimmedBefore
	}

	ret := []*gapRange{
		{
			to: retainedFrom,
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

func (s *Server) cleanupRuleStates(ctx context.Context, rules []*riskv1.DetectionRule) error {
	active := make(map[string]bool)
	for _, rule := range rules {
		active[rule.Metadata.Uid] = true
	}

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
		_, err := tx.ExecContext(ctx, `DELETE FROM rule_state WHERE uid IN (SELECT unnest(?))`, stale)
		return err
	})
}

type openRevision struct {
	ruleUID  string
	revision string
}

func getRetirementReason(rules map[string]*riskv1.DetectionRule,
	item *openRevision) riskv1.Detection_Status_Retirement_Reason {
	rule, ok := rules[item.ruleUID]
	switch {
	case !ok:
		return riskv1.Detection_Status_Retirement_DELETED
	case rule.Spec == nil || rule.Spec.IsDisabled:
		return riskv1.Detection_Status_Retirement_DISABLED
	case getRuleRevision(rule) != item.revision:
		return riskv1.Detection_Status_Retirement_REVISED
	default:
		return riskv1.Detection_Status_Retirement_REASON_UNSET
	}
}

func (s *Server) reconcileRules(ctx context.Context, rules []*riskv1.DetectionRule, now time.Time) error {
	byUID := make(map[string]*riskv1.DetectionRule)
	for _, rule := range rules {
		byUID[rule.Metadata.Uid] = rule
	}

	var items []*openRevision
	if err := queryRows(ctx, s.db, fmt.Sprintf(`SELECT DISTINCT rule_uid, revision FROM detection
WHERE origin = %d AND retired_reason IS NULL AND NOT is_retracted AND expires_at > ?`, originRule),
		[]any{now}, func(row rowScanner) error {
			item := &openRevision{}
			if err := row.Scan(&item.ruleUID, &item.revision); err != nil {
				return err
			}
			items = append(items, item)
			return nil
		}); err != nil {
		return err
	}

	for _, item := range items {
		reason := getRetirementReason(byUID, item)
		if reason == riskv1.Detection_Status_Retirement_REASON_UNSET {
			continue
		}

		if err := s.withTx(ctx, func(tx *sql.Tx) error {
			return s.retireDetections(ctx, tx, item, reason, now)
		}); err != nil {
			return err
		}
	}

	return nil
}

func (s *Server) retireDetections(ctx context.Context, tx *sql.Tx, item *openRevision,
	reason riskv1.Detection_Status_Retirement_Reason, now time.Time) error {
	detections, err := listDetections(ctx, tx, fmt.Sprintf(
		`origin = %d AND rule_uid = ? AND revision = ? AND retired_reason IS NULL AND NOT is_retracted AND expires_at > ?`,
		originRule), []any{item.ruleUID, item.revision, now})
	if err != nil || len(detections) == 0 {
		return err
	}

	version := vutils.UUIDv7()
	uids := make([]string, 0, len(detections))
	feed := make([][]byte, 0, len(detections))
	for _, det := range detections {
		oldItem := pbutils.Clone(det.getProto(now)).(*riskv1.Detection)

		md := det.item.Metadata
		md.LastResourceVersion = md.ResourceVersion
		md.ResourceVersion = version
		md.UpdatedAt = pbutils.Timestamp(now)
		md.ActorRef = nil
		md.ActorOperation = ""
		det.item.Status.Retirement = &riskv1.Detection_Status_Retirement{
			Reason:    reason,
			CreatedAt: pbutils.Timestamp(now),
		}

		uids = append(uids, md.Uid)

		if !det.isAlert() {
			continue
		}

		event, err := getFeedUpdate(det.getProto(now), oldItem)
		if err != nil {
			return err
		}
		feed = append(feed, event)
	}

	if _, err := tx.ExecContext(ctx, `UPDATE detection SET retired_reason = ?, retired_at = ?,
	last_resource_version = resource_version, resource_version = ?, updated_at = ?,
	actor_ref = NULL, actor_operation = NULL
WHERE uid IN (SELECT unnest(?))`, int32(reason), now, version, now, uids); err != nil {
		return err
	}

	return insertFeed(ctx, tx, feed, now)
}
