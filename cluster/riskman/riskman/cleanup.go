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
	detectionCutoff := now.Add(-s.detectionRetention)

	for _, item := range []struct {
		query string
		arg   time.Time
	}{
		{query: `DELETE FROM event WHERE ts < ?`, arg: eventCutoff},
		{query: `DELETE FROM event_match WHERE ts < ?`, arg: eventCutoff},
		{query: `DELETE FROM session_location WHERE updated_at < ?`, arg: eventCutoff},
		{query: `DELETE FROM connection_size WHERE updated_at < ?`, arg: eventCutoff},
		{query: `DELETE FROM coverage_gap WHERE detected_at < ?`, arg: detectionCutoff},
	} {
		if _, err := s.db.ExecContext(ctx, item.query, item.arg); err != nil {
			return err
		}
	}

	return s.withTx(ctx, func(tx *sql.Tx) error {
		for _, item := range []struct {
			query string
			arg   time.Time
		}{
			{
				query: `DELETE FROM detection WHERE expires_at < $1 AND NOT ` + confirmedExpr + `
	AND uid NOT IN (SELECT detection_uid FROM detection_activity WHERE created_at >= $1)`,
				arg: detectionCutoff,
			},
			{
				query: `DELETE FROM detection_activity WHERE created_at < ? AND detection_uid NOT IN (SELECT uid FROM detection)`,
				arg:   detectionCutoff,
			},
			{
				query: `DELETE FROM detection_feed WHERE created_at < ? AND seq < (SELECT MAX(seq) FROM detection_feed)`,
				arg:   now.Add(-feedRetention),
			},
		} {
			if _, err := tx.ExecContext(ctx, item.query, item.arg); err != nil {
				return err
			}
		}

		return nil
	})
}
