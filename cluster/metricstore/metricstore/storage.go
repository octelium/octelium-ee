// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metricstore

import (
	"context"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"go.uber.org/zap"
)

const (
	storagePressureInterval   = 2 * time.Minute
	pressureMetricRetention   = 48*time.Hour + retentionInterval
	minimumRawMetricRetention = time.Hour
	forceCheckpointTimeout    = 2 * time.Minute
)

func (s *Server) readStorageUsage(ctx context.Context) (*ovutils.StorageUsage, error) {
	database := ""
	if s.dbConfig != nil {
		database = s.dbConfig.database
	}

	ret, err := ovutils.ReadStorageUsage(ctx, s.database(), database, s.statfsFn)
	if err != nil {
		return nil, err
	}
	s.storageUsage.Store(ret)

	return ret, nil
}

func (s *Server) runStoragePressureLoop(ctx context.Context) {
	ticker := time.NewTicker(storagePressureInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case <-ticker.C:
			if err := s.applyStoragePressureRetention(ctx); err != nil {
				zap.L().Warn("Could not apply metricstore storage pressure retention", zap.Error(err))
				s.requestDatabaseRecovery(err)
			}
		}
	}
}

func (s *Server) applyStoragePressureRetention(ctx context.Context) error {
	s.retentionMu.Lock()
	defer s.retentionMu.Unlock()

	var cutoff time.Time
	deleted, err := ovutils.TrimStorage(ctx, &ovutils.TrimStorageOpts{
		ReadUsage: s.readStorageUsage,
		Trim: func(ctx context.Context, ratio float64, isFull bool) (int64, error) {
			at, deleted, err := s.trimOldestMetricPoints(ctx, ratio, isFull)
			if deleted > 0 {
				cutoff = at
			}
			return deleted, err
		},
		Checkpoint: s.checkpointStorage,
	})
	if err != nil || deleted == 0 {
		return err
	}

	return s.deleteOrphanedMetricMetadata(ctx, cutoff)
}

func (s *Server) trimOldestMetricPoints(ctx context.Context,
	ratio float64, isFull bool) (time.Time, int64, error) {
	var ingestedAt int64
	if ok, err := ovutils.ReadStorageTrimCutoff(ctx, s.database(),
		"ingested_at", metricPointTables, ratio, &ingestedAt); err != nil || !ok {
		return time.Time{}, 0, err
	}

	retention := pressureMetricRetention
	if isFull {
		retention = minimumRawMetricRetention
	}

	cutoff := time.Now().UTC().Add(-retention)
	if at := metricTimeFromDB(ingestedAt); at.Before(cutoff) {
		cutoff = at
	}

	deleted, err := s.deleteMetricPointsBefore(ctx, cutoff)

	return cutoff, deleted, err
}

func (s *Server) checkpointStorage(ctx context.Context) error {
	return ovutils.CheckpointDuckDB(ctx, s.database(), forceCheckpointTimeout)
}
