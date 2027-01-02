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

	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"go.uber.org/zap"
)

const (
	storagePressureInterval   = 2 * time.Minute
	minEventRetention         = riskutils.MaxLearningPeriod + 24*time.Hour
	minPressureEventRetention = 24 * time.Hour
	metaEventsTrimmedBefore   = "events_trimmed_before"
)

func (s *Server) runStoragePressure(ctx context.Context) {
	runLoop(ctx, storagePressureInterval, func(ctx context.Context) {
		if err := s.applyStoragePressure(ctx, time.Now().UTC()); err != nil {
			zap.L().Warn("Could not apply the storage pressure cleanup", zap.Error(err))
		}
	})
}

func (s *Server) applyStoragePressure(ctx context.Context, now time.Time) error {
	_, err := ovutils.TrimStorage(ctx, &ovutils.TrimStorageOpts{
		ReadUsage: func(ctx context.Context) (*ovutils.StorageUsage, error) {
			return ovutils.ReadStorageUsage(ctx, s.db, s.dbPath, s.statfsFn)
		},
		Trim: func(ctx context.Context, ratio float64, isFull bool) (int64, error) {
			return s.trimOldestEvents(ctx, now, ratio, isFull)
		},
		Checkpoint: func(ctx context.Context) error {
			return ovutils.CheckpointDuckDB(ctx, s.db, 0)
		},
	})

	return err
}

func (s *Server) trimOldestEvents(ctx context.Context, now time.Time, ratio float64, isFull bool) (int64, error) {
	var cutoff time.Time
	if ok, err := ovutils.ReadStorageTrimCutoff(ctx, s.db, "ts", []string{"event"}, ratio, &cutoff); err != nil || !ok {
		return 0, err
	}

	retention := minEventRetention
	if isFull {
		retention = minPressureEventRetention
	}
	if limit := now.Add(-retention); cutoff.After(limit) {
		cutoff = limit
	}

	var deleted int64
	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `DELETE FROM event WHERE ts < ?`, cutoff)
		if err != nil {
			return err
		}
		deleted, err = result.RowsAffected()
		if err != nil || deleted == 0 {
			return err
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM event_match WHERE ts < ?`, cutoff); err != nil {
			return err
		}

		return setEventsTrimmedBefore(ctx, tx, cutoff)
	}); err != nil {
		return 0, err
	}

	if deleted > 0 && cutoff.After(now.Add(-minEventRetention)) {
		zap.L().Warn("The storage is nearly full. The stored events no longer cover the longest learning period",
			zap.Time("oldestEventAt", cutoff), zap.Int64("deletedEvents", deleted))
	}

	return deleted, nil
}

func setEventsTrimmedBefore(ctx context.Context, tx *sql.Tx, cutoff time.Time) error {
	previous, err := getEventsTrimmedBefore(ctx, tx)
	if err != nil || !cutoff.After(previous) {
		return err
	}

	_, err = tx.ExecContext(ctx,
		`INSERT INTO schema_meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		metaEventsTrimmedBefore, cutoff.UTC().Format(time.RFC3339Nano))

	return err
}

func getEventsTrimmedBefore(ctx context.Context, q queryer) (time.Time, error) {
	var ret time.Time
	err := queryRows(ctx, q, `SELECT value FROM schema_meta WHERE key = ?`,
		[]any{metaEventsTrimmedBefore}, func(row rowScanner) error {
			var value string
			if err := row.Scan(&value); err != nil {
				return err
			}

			var err error
			ret, err = time.Parse(time.RFC3339Nano, value)
			return err
		})

	return ret, err
}
