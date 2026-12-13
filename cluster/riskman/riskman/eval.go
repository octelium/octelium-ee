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
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
)

const (
	scheduleInterval = 10 * time.Second
	maxRunRange      = 24 * time.Hour
	maxBackoff       = 10 * time.Minute
	compilerVersion  = "1"
)

type detectionState struct {
	uid                 string
	revision            string
	activeFrom          time.Time
	evaluatedThrough    time.Time
	scannedThrough      time.Time
	lastRunAt           time.Time
	lastRunDurationMs   uint32
	lastError           string
	consecutiveFailures uint32
}

func (s *Server) runScheduler(ctx context.Context) {
	runLoop(ctx, scheduleInterval, func(ctx context.Context) {
		if err := s.schedule(ctx, time.Now().UTC()); err != nil {
			zap.L().Warn("Could not schedule Detections", zap.Error(err))
		}
	})
}

func (s *Server) schedule(ctx context.Context, now time.Time) error {
	detList, err := s.octeliumC.RiskC().ListDetection(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return err
	}

	active := make(map[string]bool)

	for _, det := range detList.Items {
		if det.Spec == nil || det.Spec.IsDisabled {
			continue
		}

		uid := det.Metadata.Uid
		active[uid] = true

		if !s.isDue(uid, now) {
			continue
		}

		if err := s.runDetection(ctx, det, now); err != nil {
			zap.L().Warn("Could not run Detection",
				zap.String("name", det.Metadata.Name), zap.Error(err))
			if err := s.setDetectionFailure(ctx, uid, err, now); err != nil {
				zap.L().Warn("Could not set the Detection failure", zap.Error(err))
			}
		} else {
			s.setDetectionSuccess(uid)
		}
	}

	return s.cleanupDetectionStates(ctx, active)
}

func (s *Server) isDue(uid string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return !now.Before(s.nextAttempts[uid])
}

func (s *Server) setDetectionSuccess(uid string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.nextAttempts, uid)
	delete(s.failures, uid)
}

func (s *Server) setDetectionFailure(ctx context.Context, uid string, runErr error, now time.Time) error {
	s.mu.Lock()
	s.failures[uid]++
	backoff := scheduleInterval << min(s.failures[uid], 6)
	s.nextAttempts[uid] = now.Add(min(backoff, maxBackoff))
	s.mu.Unlock()

	_, err := s.db.ExecContext(ctx, `
INSERT INTO detection_state (uid, last_error, last_run_at, consecutive_failures) VALUES (?, ?, ?, 1)
ON CONFLICT (uid) DO UPDATE SET last_error = excluded.last_error, last_run_at = excluded.last_run_at,
	consecutive_failures = detection_state.consecutive_failures + 1`, uid, runErr.Error(), now)

	return err
}

func getRevision(spec *riskv1.Detection_Spec) string {
	spec = pbutils.Clone(spec).(*riskv1.Detection_Spec)
	spec.IsDisabled = false
	spec.RiskTarget = riskv1.Detection_Spec_RISK_TARGET_UNSET

	specBytes, _ := proto.MarshalOptions{Deterministic: true}.Marshal(spec)

	return vutils.Sha256SumHex(append([]byte(compilerVersion+":"), specBytes...))[:32]
}

func isUserFilter(f *riskv1.EventFilter) bool {
	return len(f.GetGroups()) > 0 || len(f.GetUserTypes()) > 0
}

func usesUsers(spec *riskv1.Detection_Spec) bool {
	if isUserFilter(spec.Filter) {
		return true
	}

	for _, exception := range spec.Exceptions {
		if isUserFilter(exception) {
			return true
		}
	}

	for _, step := range spec.GetSequence().GetSteps() {
		if isUserFilter(step.Filter) {
			return true
		}
	}

	return false
}

func (s *Server) getDetectionState(ctx context.Context, q querier, uid string) (*detectionState, error) {
	ret := &detectionState{
		uid: uid,
	}

	var revision, lastError sql.NullString
	var activeFrom, evaluatedThrough, scannedThrough, lastRunAt sql.NullTime
	var lastRunDurationMs sql.NullInt64

	err := q.QueryRowContext(ctx, `
SELECT revision, active_from, evaluated_through, scanned_through,
	last_run_at, last_run_duration_ms, last_error, consecutive_failures
FROM detection_state WHERE uid = ?`, uid).Scan(
		&revision, &activeFrom, &evaluatedThrough, &scannedThrough,
		&lastRunAt, &lastRunDurationMs, &lastError, &ret.consecutiveFailures)
	switch {
	case err == nil:
		ret.revision = revision.String
		ret.activeFrom = activeFrom.Time
		ret.evaluatedThrough = evaluatedThrough.Time
		ret.scannedThrough = scannedThrough.Time
		ret.lastRunAt = lastRunAt.Time
		ret.lastRunDurationMs = uint32(lastRunDurationMs.Int64)
		ret.lastError = lastError.String
		return ret, nil
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	default:
		return nil, err
	}
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Server) saveDetectionState(ctx context.Context, e execer, state *detectionState) error {
	_, err := e.ExecContext(ctx, `
INSERT OR REPLACE INTO detection_state
	(uid, revision, active_from, evaluated_through, scanned_through,
	last_run_at, last_run_duration_ms, last_error, consecutive_failures)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		state.uid, state.revision, nullTime(state.activeFrom), nullTime(state.evaluatedThrough),
		nullTime(state.scannedThrough), nullTime(state.lastRunAt), state.lastRunDurationMs,
		nullStr(state.lastError), state.consecutiveFailures)

	return err
}

func (s *Server) activateDetection(ctx context.Context, uid, revision string,
	prev *detectionState, interval time.Duration, now time.Time) error {
	activeFrom := alignDown(now.Add(-s.lateness), interval)
	if prev != nil && !prev.evaluatedThrough.IsZero() {
		activeFrom = alignDown(prev.evaluatedThrough, interval)
	}

	var scannedThrough sql.NullTime
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(ingested_at) FROM event`).Scan(&scannedThrough); err != nil {
		return err
	}

	return s.saveDetectionState(ctx, s.db, &detectionState{
		uid:              uid,
		revision:         revision,
		activeFrom:       activeFrom,
		evaluatedThrough: activeFrom,
		scannedThrough:   scannedThrough.Time,
	})
}

func (s *Server) getRewind(ctx context.Context, kinds []riskv1.Event_Kind,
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
	if err := s.db.QueryRowContext(ctx, query, b.args...).Scan(&rewindFrom, &maxIngestedAt); err != nil {
		return time.Time{}, time.Time{}, err
	}

	return rewindFrom.Time, maxIngestedAt.Time, nil
}

func (s *Server) runDetection(ctx context.Context, det *riskv1.Detection, now time.Time) error {
	if err := riskutils.ValidateSpec(det.Spec); err != nil {
		return err
	}

	interval := riskutils.GetInterval(det.Spec)
	kinds := riskutils.GetKinds(det.Spec)
	revision := getRevision(det.Spec)

	state, err := s.getDetectionState(ctx, s.db, det.Metadata.Uid)
	if err != nil {
		return err
	}

	if state == nil || state.revision != revision || state.evaluatedThrough.IsZero() {
		return s.activateDetection(ctx, det.Metadata.Uid, revision, state, interval, now)
	}

	if usesUsers(det.Spec) && !s.isUsersSynced() {
		return nil
	}

	watermark, err := s.getWatermark(ctx, s.db, kinds)
	if err != nil {
		return err
	}
	if watermark.IsZero() {
		return nil
	}

	rewindFrom, scannedThrough, err := s.getRewind(ctx, kinds, state.scannedThrough, now)
	if err != nil {
		return err
	}

	lo := state.evaluatedThrough
	if !rewindFrom.IsZero() {
		if target := alignDown(rewindFrom, interval); target.Before(lo) {
			lo = target
		}
	}
	if lo.Before(state.activeFrom) {
		lo = state.activeFrom
	}

	hi := alignDown(watermark, interval)
	if !lo.Before(hi) {
		return nil
	}

	if limit := lo.Add(maxRunRange / interval * interval); hi.After(limit) {
		hi = limit
	}

	startedAt := time.Now()

	matches, err := s.evaluate(ctx, s.db, det.Spec, lo, hi, 0)
	if err != nil {
		return err
	}

	gaps, err := s.getGaps(ctx, s.db, kinds, now)
	if err != nil {
		return err
	}

	lookback := riskutils.GetLookback(det.Spec)
	for _, m := range matches {
		bucket := alignDown(m.triggerAt, interval)
		m.isPartial = hasGap(gaps, bucket.Add(-lookback), bucket.Add(interval))
	}

	if hi.After(state.evaluatedThrough) {
		state.evaluatedThrough = hi
	}
	if scannedThrough.After(state.scannedThrough) {
		state.scannedThrough = scannedThrough
	}
	state.lastRunAt = now
	state.lastError = ""
	state.consecutiveFailures = 0

	return s.applyMatches(ctx, det, revision, lo, hi, matches, state, startedAt)
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Server) evaluate(ctx context.Context, q queryer, spec *riskv1.Detection_Spec,
	lo, hi time.Time, limit int) ([]*match, error) {
	c, err := compile(spec, lo.UTC(), hi.UTC())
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
		if limit > 0 && len(ret) >= limit {
			return nil, errTooManyMatches
		}

		m, err := c.scan(rows)
		if err != nil {
			return nil, err
		}
		ret = append(ret, m)
	}

	return ret, rows.Err()
}

var errTooManyMatches = errors.New("too many matches")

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

func (s *Server) cleanupDetectionStates(ctx context.Context, active map[string]bool) error {
	rows, err := s.db.QueryContext(ctx, `SELECT uid FROM detection_state`)
	if err != nil {
		return err
	}
	defer rows.Close()

	var stale []string
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return err
		}
		if !active[uid] {
			stale = append(stale, uid)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()

	for _, uid := range stale {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM detection_state WHERE uid = ?`, uid); err != nil {
			return err
		}

		s.setDetectionSuccess(uid)
	}

	return nil
}
