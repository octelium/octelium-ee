// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package ovutils

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/duckdb/duckdb-go/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStorageUsageGetTrim(t *testing.T) {
	for _, tst := range []struct {
		name  string
		usage StorageUsage
		trim  *StorageTrim
	}{
		{name: "Empty"},
		{
			name:  "EnoughFreeSpace",
			usage: StorageUsage{TotalBytes: 1000, AvailableBytes: 310, DatabaseBytes: 690},
		},
		{
			name:  "History",
			usage: StorageUsage{TotalBytes: 1000, AvailableBytes: 250, DatabaseBytes: 750},
			trim:  &StorageTrim{Bytes: 100},
		},
		{
			name:  "HistoryWithReusableSpace",
			usage: StorageUsage{TotalBytes: 1000, AvailableBytes: 100, ReusableBytes: 250, DatabaseBytes: 900},
		},
		{
			name:  "Full",
			usage: StorageUsage{TotalBytes: 1000, AvailableBytes: 50, DatabaseBytes: 950},
			trim:  &StorageTrim{Bytes: 150, IsFull: true},
		},
		{
			name:  "FullWithoutDatabase",
			usage: StorageUsage{TotalBytes: 1000, AvailableBytes: 50},
		},
		{
			name:  "SharedHistory",
			usage: StorageUsage{TotalBytes: 100000, AvailableBytes: 20000, DatabaseBytes: 1000},
			trim:  &StorageTrim{Bytes: 50},
		},
		{
			name:  "SharedFull",
			usage: StorageUsage{TotalBytes: 100000, AvailableBytes: 1000, DatabaseBytes: 1000},
			trim:  &StorageTrim{Bytes: 50, IsFull: true},
		},
		{
			name:  "SharedFullWithReusableSpace",
			usage: StorageUsage{TotalBytes: 100000, AvailableBytes: 1000, ReusableBytes: 100, DatabaseBytes: 1000},
		},
	} {
		t.Run(tst.name, func(t *testing.T) {
			assert.Equal(t, tst.trim, tst.usage.GetTrim())
		})
	}
}

func TestReadStorageUsageDatabaseBytes(t *testing.T) {
	ctx := context.Background()
	database := filepath.Join(t.TempDir(), "store.db")
	db, err := sql.Open("duckdb", database)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`CREATE TABLE tst AS SELECT i FROM range(100000) tbl(i)`)
	require.NoError(t, err)

	info, err := os.Stat(database)
	require.NoError(t, err)
	wal := uint64(0)
	if walInfo, err := os.Stat(database + ".wal"); err == nil {
		wal = uint64(walInfo.Size())
	}

	usage, err := ReadStorageUsage(ctx, db, database, nil)
	require.NoError(t, err)
	assert.Equal(t, uint64(info.Size())+wal, usage.DatabaseBytes)
	assert.Equal(t, usage.DatabaseBytes-usage.ReusableBytes, usage.DataBytes())

	usage, err = ReadStorageUsage(ctx, db, filepath.Join(t.TempDir(), "other.db"), nil)
	require.NoError(t, err)
	assert.Zero(t, usage.DatabaseBytes)
}

func TestReadStorageTrimCutoff(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("duckdb", "")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`
CREATE TABLE first AS SELECT i AS ts FROM range(0, 200000) tbl(i);
CREATE TABLE second AS SELECT i AS ts FROM range(200000, 2000000) tbl(i);
INSERT INTO first VALUES (NULL)`)
	require.NoError(t, err)

	var cutoff int64
	ok, err := ReadStorageTrimCutoff(ctx, db, "ts", []string{"first", "second"}, 0.2, &cutoff)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.InDelta(t, 400000, cutoff, 20000)

	ok, err = ReadStorageTrimCutoff(ctx, db, "ts", []string{"first", "second"}, 0.01, &cutoff)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.InDelta(t, storageTrimMinRows, cutoff, 20000)

	cutoff = -1
	ok, err = ReadStorageTrimCutoff(ctx, db, "ts", []string{"first"}, 0.5, &cutoff)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Equal(t, int64(-1), cutoff)

	_, err = ReadStorageTrimCutoff(ctx, db, "ts", []string{"third"}, 0.5, &cutoff)
	assert.NotNil(t, err)
}

func TestTrimStorage(t *testing.T) {
	ctx := context.Background()

	type state struct {
		data     uint64
		reusable uint64
		ratios   []float64
		isFull   []bool
		reads    int
		stuck    bool
		held     bool
		err      error
	}

	newOpts := func(s *state, total uint64) *TrimStorageOpts {
		return &TrimStorageOpts{
			ReadUsage: func(ctx context.Context) (*StorageUsage, error) {
				s.reads++
				return &StorageUsage{
					TotalBytes:     total,
					AvailableBytes: total - s.data - s.reusable,
					ReusableBytes:  s.reusable,
					DatabaseBytes:  s.data + s.reusable,
				}, nil
			},
			Trim: func(ctx context.Context, ratio float64, isFull bool) (int64, error) {
				s.ratios = append(s.ratios, ratio)
				s.isFull = append(s.isFull, isFull)
				if s.stuck || s.err != nil {
					return 0, s.err
				}
				if s.held {
					return 1000, nil
				}
				freed := uint64(float64(s.data) * ratio / 2)
				s.data -= freed
				s.reusable += freed
				return int64(freed), nil
			},
			Checkpoint: func(ctx context.Context) error {
				return nil
			},
		}
	}

	s := &state{data: 600000}
	deleted, err := TrimStorage(ctx, newOpts(s, 1000000))
	require.NoError(t, err)
	assert.Zero(t, deleted)
	assert.Empty(t, s.ratios)

	s = &state{data: 950000}
	deleted, err = TrimStorage(ctx, newOpts(s, 1000000))
	require.NoError(t, err)
	assert.Equal(t, int64(s.reusable), deleted)
	assert.InDelta(t, 800000, s.data, 20000)
	assert.InDelta(t, 150.0/950, s.ratios[0], 0.001)
	for i, ratio := range s.ratios {
		assert.GreaterOrEqual(t, ratio, storageTrimMinRatio)
		assert.LessOrEqual(t, ratio, storageTrimMaxRatio)
		assert.True(t, s.isFull[i])
	}
	assert.LessOrEqual(t, len(s.ratios), storageTrimMaxSteps)

	s = &state{data: 750000}
	_, err = TrimStorage(ctx, newOpts(s, 1000000))
	require.NoError(t, err)
	assert.NotContains(t, s.isFull, true)
	assert.Greater(t, s.data, uint64(600000))

	s = &state{data: 950000, stuck: true}
	deleted, err = TrimStorage(ctx, newOpts(s, 1000000))
	require.NoError(t, err)
	assert.Zero(t, deleted)
	assert.Len(t, s.ratios, 1)

	s = &state{data: 950000, held: true}
	deleted, err = TrimStorage(ctx, newOpts(s, 1000000))
	require.NoError(t, err)
	assert.Equal(t, int64(1000), deleted)
	assert.Len(t, s.ratios, 1)

	s = &state{data: 950000, err: errors.New("could not trim")}
	_, err = TrimStorage(ctx, newOpts(s, 1000000))
	assert.Equal(t, s.err, err)
}
