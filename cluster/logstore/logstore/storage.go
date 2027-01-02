// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package logstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"go.uber.org/zap"
)

const (
	storagePressureInterval = 2 * time.Minute
	forceCheckpointTimeout  = 2 * time.Minute
)

func (s *Server) readStorageUsage(ctx context.Context) (*ovutils.StorageUsage, error) {
	ret, err := ovutils.ReadStorageUsage(ctx, s.db, s.dbPath, s.statfsFn)
	if err != nil {
		return nil, err
	}
	s.storageUsage.Store(ret)

	return ret, nil
}

func (s *Server) startStoragePressureLoop(ctx context.Context) {
	ticker := time.NewTicker(storagePressureInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.applyStoragePressureCleanup(ctx); err != nil {
				zap.L().Warn("Could not apply the LogStore storage pressure cleanup", zap.Error(err))
			}
		}
	}
}

func (s *Server) applyStoragePressureCleanup(ctx context.Context) error {
	_, err := ovutils.TrimStorage(ctx, &ovutils.TrimStorageOpts{
		ReadUsage:  s.readStorageUsage,
		Trim:       s.trimOldestLogs,
		Checkpoint: s.checkpointStorage,
	})

	return err
}

func (s *Server) trimOldestLogs(ctx context.Context, ratio float64, isFull bool) (int64, error) {
	for _, tables := range [][]string{
		{"access_logs", "component_logs"},
		{"authentication_logs", "audit_logs"},
	} {
		deleted, err := s.trimOldestLogsFromTables(ctx, tables, ratio, isFull)
		if err != nil || deleted > 0 {
			return deleted, err
		}
	}

	return 0, nil
}

func (s *Server) trimOldestLogsFromTables(ctx context.Context,
	tables []string, ratio float64, isFull bool) (int64, error) {
	var cutoff time.Time
	if ok, err := ovutils.ReadStorageTrimCutoff(ctx, s.db, colCreatedAt, tables, ratio, &cutoff); err != nil || !ok {
		return 0, err
	}

	total := int64(0)

	for _, table := range tables {
		tableCutoff := cutoff
		if !isFull {
			minCutoff, err := s.getMinRetentionCutoff(ctx, table)
			if err != nil {
				return total, err
			}
			if minCutoff.Before(tableCutoff) {
				tableCutoff = minCutoff
			}
		}

		deleted, err := s.deleteLogs(ctx, table, fmt.Sprintf(`%s < $1`, colCreatedAt), tableCutoff)
		if err != nil {
			return total, err
		}
		addTrimmedRecords(ctx, table, deleted, metricsee.LogStoreTrimReasonStoragePressure)
		total += deleted
	}

	return total, nil
}

func (s *Server) getMinRetentionCutoff(ctx context.Context, table string) (time.Time, error) {
	ret := time.Now().UTC().Add(-minLogRetention)
	if table == "access_logs" {
		return ret, nil
	}

	var cutoff time.Time
	err := s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT %[1]s FROM %[2]s ORDER BY %[1]s DESC LIMIT 1 OFFSET %[3]d`,
		colCreatedAt, table, minRetentionLogs-1)).Scan(&cutoff)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ret, nil
	case err != nil:
		return time.Time{}, err
	case cutoff.After(ret):
		return cutoff, nil
	default:
		return ret, nil
	}
}

func (s *Server) checkpointStorage(ctx context.Context) error {
	return ovutils.CheckpointDuckDB(ctx, s.db, forceCheckpointTimeout)
}
