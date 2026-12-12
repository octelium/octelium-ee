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
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"go.uber.org/zap"
)

const (
	scheduleInterval = 10 * time.Second
	maxRunRange      = 24 * time.Hour
	rescanMargin     = 2 * time.Minute
	maxBackoff       = 10 * time.Minute
)

type detectionState struct {
	uid                 string
	evaluatedThrough    time.Time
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

	watermark, err := s.getWatermark(ctx)
	if err != nil {
		return err
	}

	rewindFrom, err := s.getRewindFrom(ctx, now)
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

		if err := s.runDetection(ctx, det, watermark, rewindFrom, now); err != nil {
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
UPDATE detection_state SET last_error = ?, last_run_at = ?, consecutive_failures = consecutive_failures + 1
WHERE uid = ?`, runErr.Error(), now, uid)

	return err
}

func (s *Server) getRewindFrom(ctx context.Context, now time.Time) (time.Time, error) {
	s.mu.Lock()
	lastScan := s.lastScan
	s.mu.Unlock()

	if lastScan.IsZero() {
		lastScan = now.Add(-s.correctionHorizon)
	}

	var ret sql.NullTime
	if err := s.db.QueryRowContext(ctx,
		`SELECT MIN(ts) FROM event WHERE ingested_at >= ?`, lastScan.Add(-rescanMargin)).Scan(&ret); err != nil {
		return time.Time{}, err
	}

	s.mu.Lock()
	s.lastScan = now
	s.mu.Unlock()

	return ret.Time, nil
}

func (s *Server) getDetectionState(ctx context.Context, uid string) (*detectionState, error) {
	ret := &detectionState{
		uid: uid,
	}

	var lastRunAt sql.NullTime
	var lastRunDurationMs sql.NullInt64
	var lastError sql.NullString

	err := s.db.QueryRowContext(ctx, `
SELECT evaluated_through, last_run_at, last_run_duration_ms, last_error, consecutive_failures
FROM detection_state WHERE uid = ?`, uid).Scan(
		&ret.evaluatedThrough, &lastRunAt, &lastRunDurationMs, &lastError, &ret.consecutiveFailures)
	switch {
	case err == nil:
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
	(uid, evaluated_through, last_run_at, last_run_duration_ms, last_error, consecutive_failures)
VALUES (?, ?, ?, ?, ?, ?)`,
		state.uid, state.evaluatedThrough.UTC(), nullTime(state.lastRunAt), state.lastRunDurationMs,
		nullStr(state.lastError), state.consecutiveFailures)

	return err
}

func (s *Server) runDetection(ctx context.Context, det *riskv1.Detection,
	watermark, rewindFrom, now time.Time) error {
	if err := riskutils.ValidateSpec(det.Spec); err != nil {
		return err
	}

	interval := riskutils.GetInterval(det.Spec)

	state, err := s.getDetectionState(ctx, det.Metadata.Uid)
	if err != nil {
		return err
	}

	if state == nil {
		return s.saveDetectionState(ctx, s.db, &detectionState{
			uid:              det.Metadata.Uid,
			evaluatedThrough: alignDown(now.Add(-s.lateness), interval),
		})
	}

	lo := state.evaluatedThrough
	if !rewindFrom.IsZero() && rewindFrom.Before(lo) {
		target := alignDown(rewindFrom, interval)
		if floor := alignDown(now.Add(-s.correctionHorizon), interval); target.Before(floor) {
			target = floor
		}
		if target.Before(lo) {
			lo = target
		}
	}

	if watermark.IsZero() {
		return nil
	}

	hi := alignDown(watermark, interval)
	if !lo.Before(hi) {
		if lo.Before(state.evaluatedThrough) {
			state.evaluatedThrough = lo
			return s.saveDetectionState(ctx, s.db, state)
		}
		return nil
	}

	if limit := lo.Add(maxRunRange / interval * interval); hi.After(limit) {
		hi = limit
	}

	startedAt := time.Now()

	matches, err := s.evaluate(ctx, det.Spec, lo, hi)
	if err != nil {
		return err
	}

	isPartial, err := s.hasGap(ctx, lo.Add(-riskutils.GetLookback(det.Spec)), hi)
	if err != nil {
		return err
	}

	for _, m := range matches {
		m.isPartial = isPartial
	}

	state.evaluatedThrough = hi
	state.lastRunAt = now
	state.lastRunDurationMs = uint32(time.Since(startedAt).Milliseconds())
	state.lastError = ""
	state.consecutiveFailures = 0

	return s.applyMatches(ctx, det, lo, hi, matches, isPartial, state)
}

func (s *Server) evaluate(ctx context.Context, spec *riskv1.Detection_Spec, lo, hi time.Time) ([]*match, error) {
	c, err := compile(spec, lo.UTC(), hi.UTC())
	if err != nil {
		return nil, err
	}

	rows, err := s.db.QueryContext(ctx, c.query, c.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ret []*match
	for rows.Next() {
		m, err := c.scan(rows)
		if err != nil {
			return nil, err
		}
		ret = append(ret, m)
	}

	return ret, rows.Err()
}

func (s *Server) hasGap(ctx context.Context, lo, hi time.Time) (bool, error) {
	var count int64
	if err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM coverage_gap
WHERE (from_ts IS NULL OR from_ts < ?) AND (to_ts IS NULL OR to_ts >= ?)`, hi.UTC(), lo.UTC()).Scan(&count); err != nil {
		return false, err
	}

	return count > 0, nil
}

func (s *Server) cleanupDetectionStates(ctx context.Context, active map[string]bool) error {
	rows, err := s.db.QueryContext(ctx, `SELECT uid FROM detection_state`)
	if err != nil {
		return err
	}

	var stale []string
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			rows.Close()
			return err
		}
		if !active[uid] {
			stale = append(stale, uid)
		}
	}
	rows.Close()

	for _, uid := range stale {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM detection_state WHERE uid = ?`, uid); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM match WHERE detection_uid = ?`, uid); err != nil {
			return err
		}

		s.setDetectionSuccess(uid)
	}

	return nil
}
