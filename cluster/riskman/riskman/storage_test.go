// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestStorageServer(t *testing.T) *testServer {
	t.Helper()

	ret := newTestServer(t)
	ret.srv.dbPath = filepath.Join(t.TempDir(), "store.db")

	db, err := sql.Open("duckdb", ret.srv.dbPath)
	require.Nil(t, err)
	t.Cleanup(func() {
		db.Close()
	})
	ret.srv.db = db
	require.Nil(t, ret.srv.initDB(ret.ctx))

	return ret
}

func (ts *testServer) insertHistory(t *testing.T, count int, history time.Duration) {
	t.Helper()

	_, err := ts.srv.db.Exec(fmt.Sprintf(`
INSERT INTO event (id, kind, ts, ingested_at, outcome, user_uid, flags)
SELECT md5(i::VARCHAR), 2, ts, ts, 1, 'user-' || i %% 100, 0
FROM (SELECT i, $1::TIMESTAMP + to_microseconds(CAST(i * $2 AS BIGINT)) AS ts FROM range(%d) tbl(i))`, count),
		testBase.Add(-history), float64(history.Microseconds())/float64(count))
	require.Nil(t, err)
	_, err = ts.srv.db.Exec(`INSERT INTO event_match (id, ts, expr) SELECT id, ts, 1 FROM event`)
	require.Nil(t, err)
	require.Nil(t, ovutils.CheckpointDuckDB(ts.ctx, ts.srv.db, 0))
}

func (ts *testServer) setVolumeUsage(t *testing.T, ratio float64) {
	t.Helper()

	getSize := func() uint64 {
		ret := uint64(0)
		for _, pth := range []string{ts.srv.dbPath, ts.srv.dbPath + ".wal"} {
			if info, err := os.Stat(pth); err == nil {
				ret += uint64(info.Size())
			}
		}
		return ret
	}

	total := uint64(float64(getSize()) / ratio)
	ts.srv.statfsFn = func(string) (uint64, uint64, error) {
		return total, total - min(getSize(), total), nil
	}
}

func (ts *testServer) getOldestAt(t *testing.T, table string) time.Time {
	t.Helper()

	var ret time.Time
	require.Nil(t, ts.srv.db.QueryRow(`SELECT MIN(ts) FROM `+table).Scan(&ret))

	return ret
}

func TestApplyStoragePressureKeepsTheLongestLearningPeriod(t *testing.T) {
	ts := newTestStorageServer(t)
	ts.insertHistory(t, 600000, 60*24*time.Hour)

	ts.setVolumeUsage(t, 0.6)
	require.Nil(t, ts.srv.applyStoragePressure(ts.ctx, testBase))
	assert.Equal(t, 600000, ts.countEvents(t))

	ts.setVolumeUsage(t, 0.89)
	for range 5 {
		require.Nil(t, ts.srv.applyStoragePressure(ts.ctx, testBase))
	}

	oldestAt := ts.getOldestAt(t, "event")
	assert.True(t, oldestAt.After(testBase.Add(-55*24*time.Hour)))
	assert.False(t, oldestAt.After(testBase.Add(-minEventRetention).Add(time.Minute)))
	assert.Equal(t, oldestAt, ts.getOldestAt(t, "event_match"))

	gaps, err := ts.srv.getGaps(ts.ctx, ts.srv.db, []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION}, testBase)
	require.Nil(t, err)
	assert.False(t, hasGap(gaps, testBase.Add(-30*24*time.Hour), testBase))
	assert.True(t, hasGap(gaps, testBase.Add(-60*24*time.Hour), testBase))
}

func TestApplyStoragePressureSetsAGapWhenFull(t *testing.T) {
	ts := newTestStorageServer(t)
	ts.insertHistory(t, 600000, 20*24*time.Hour)
	kinds := []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION}

	gaps, err := ts.srv.getGaps(ts.ctx, ts.srv.db, kinds, testBase)
	require.Nil(t, err)
	assert.False(t, hasGap(gaps, testBase.Add(-19*24*time.Hour), testBase))

	ts.setVolumeUsage(t, 0.95)
	require.Nil(t, ts.srv.applyStoragePressure(ts.ctx, testBase))

	count := ts.countEvents(t)
	assert.Less(t, count, 600000)
	assert.Greater(t, count, 250000)

	oldestAt := ts.getOldestAt(t, "event")
	gaps, err = ts.srv.getGaps(ts.ctx, ts.srv.db, kinds, testBase)
	require.Nil(t, err)
	assert.True(t, hasGap(gaps, testBase.Add(-19*24*time.Hour), testBase))
	assert.False(t, hasGap(gaps, oldestAt.Add(time.Minute), testBase))

	trimmedBefore, err := getEventsTrimmedBefore(ts.ctx, ts.srv.db)
	require.Nil(t, err)
	assert.False(t, trimmedBefore.IsZero())

	require.Nil(t, ts.srv.initDB(ts.ctx))
	value, err := getEventsTrimmedBefore(ts.ctx, ts.srv.db)
	require.Nil(t, err)
	assert.Equal(t, trimmedBefore, value)

	require.Nil(t, ts.srv.withTx(ts.ctx, func(tx *sql.Tx) error {
		return setEventsTrimmedBefore(ts.ctx, tx, trimmedBefore.Add(-time.Hour))
	}))
	value, err = getEventsTrimmedBefore(ts.ctx, ts.srv.db)
	require.Nil(t, err)
	assert.Equal(t, trimmedBefore, value)

	_, err = ts.srv.db.Exec(`UPDATE schema_meta SET value = '8' WHERE key = 'version'`)
	require.Nil(t, err)
	require.Nil(t, ts.srv.initDB(ts.ctx))
	value, err = getEventsTrimmedBefore(ts.ctx, ts.srv.db)
	require.Nil(t, err)
	assert.True(t, value.IsZero())
}

func TestApplyStoragePressureKeepsRecentEvents(t *testing.T) {
	ts := newTestStorageServer(t)
	ts.insertHistory(t, 400000, 12*time.Hour)
	ts.setVolumeUsage(t, 0.95)

	require.Nil(t, ts.srv.applyStoragePressure(ts.ctx, testBase))
	assert.Equal(t, 400000, ts.countEvents(t))
}

func TestApplyStoragePressureOnASharedDisk(t *testing.T) {
	ts := newTestStorageServer(t)
	ts.insertHistory(t, 600000, 20*24*time.Hour)
	ts.srv.statfsFn = func(string) (uint64, uint64, error) {
		return 160 << 30, 10 << 30, nil
	}

	for range 5 {
		require.Nil(t, ts.srv.applyStoragePressure(ts.ctx, testBase))
	}
	assert.Less(t, ts.countEvents(t), 600000)
	assert.Greater(t, ts.countEvents(t), 400000)
}
