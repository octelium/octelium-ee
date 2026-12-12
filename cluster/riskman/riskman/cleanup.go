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
	"time"

	"go.uber.org/zap"
)

const cleanupInterval = time.Hour

func (s *Server) runCleanup(ctx context.Context) {
	runLoop(ctx, cleanupInterval, func(ctx context.Context) {
		if err := s.cleanup(ctx, time.Now().UTC()); err != nil {
			zap.L().Warn("Could not cleanup", zap.Error(err))
		}
	})
}

func (s *Server) cleanup(ctx context.Context, now time.Time) error {
	eventCutoff := now.Add(-s.eventRetention)
	signalCutoff := now.Add(-s.signalRetention)

	for _, item := range []struct {
		query string
		arg   time.Time
	}{
		{query: `DELETE FROM event WHERE ts < ?`, arg: eventCutoff},
		{query: `DELETE FROM session_location WHERE updated_at < ?`, arg: eventCutoff},
		{query: `DELETE FROM coverage_gap WHERE detected_at < ?`, arg: signalCutoff},
		{query: `DELETE FROM risk_override WHERE expires_at < ?`, arg: now},
		{query: `DELETE FROM response_episode WHERE ended_at < ?`, arg: signalCutoff},
	} {
		if _, err := s.db.ExecContext(ctx, item.query, item.arg); err != nil {
			return err
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM match WHERE signal_uid IN (SELECT uid FROM signal WHERE last_at < ?)`, signalCutoff); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM signal WHERE last_at < ?`, signalCutoff); err != nil {
		return err
	}

	return tx.Commit()
}
