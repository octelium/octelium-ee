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
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fixedTestStatfs(totalBytes, availableBytes uint64) func(string) (uint64, uint64, error) {
	return func(string) (uint64, uint64, error) {
		return totalBytes, availableBytes, nil
	}
}

func setTestCleanupMaxCounts(t *testing.T, accessLogs, authenticationLogs, auditLogs,
	componentLogs, componentLogsDebug int) {
	t.Helper()

	oldAccessMax := maxDBAccessLogs
	oldAuthenticationMax := maxDBAuthenticationLogs
	oldAuditMax := maxDBAuditLogs
	oldComponentMax := maxDBComponentLogs
	oldComponentDebugMax := maxDBComponentLogsDebug
	t.Cleanup(func() {
		maxDBAccessLogs = oldAccessMax
		maxDBAuthenticationLogs = oldAuthenticationMax
		maxDBAuditLogs = oldAuditMax
		maxDBComponentLogs = oldComponentMax
		maxDBComponentLogsDebug = oldComponentDebugMax
	})

	maxDBAccessLogs = accessLogs
	maxDBAuthenticationLogs = authenticationLogs
	maxDBAuditLogs = auditLogs
	maxDBComponentLogs = componentLogs
	maxDBComponentLogsDebug = componentLogsDebug
}

func insertTestAccessLogs(t *testing.T, srv *Server, count int, now time.Time) {
	t.Helper()

	for idx := range count {
		insertLogJSON(t, srv, "access_logs", marshalLog(t, newAccessLog(&accessLogOptions{
			CreatedAt: now.Add(time.Duration(idx) * time.Second),
		})))
	}
}

func TestReadStorageUsage(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	usage, err := ts.srv.readStorageUsage(ts.ctx)
	assert.Nil(t, err, "%+v", err)
	assert.NotZero(t, usage.TotalBytes)
	assert.LessOrEqual(t, usage.AvailableBytes, usage.TotalBytes)

	ts.srv.statfsFn = fixedTestStatfs(1000, 400)

	usage, err = ts.srv.readStorageUsage(ts.ctx)
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, uint64(1000), usage.TotalBytes)
	assert.Equal(t, uint64(400), usage.AvailableBytes)
	assert.Equal(t, usage.AvailableBytes+usage.ReusableBytes, usage.FreeBytes())
}

func TestReadStorageUsageReportsReusableBytes(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	ts.srv.statfsFn = fixedTestStatfs(1<<30, 1<<29)

	_, err := ts.srv.db.ExecContext(ts.ctx, `
INSERT INTO access_logs (rsc)
SELECT json_object('n', i, 'v', md5((i*7)::VARCHAR), 'w', md5((i*13)::VARCHAR))
FROM range(300000) tbl(i)`)
	assert.Nil(t, err, "%+v", err)
	assert.Nil(t, ts.srv.checkpointStorage(ts.ctx))

	_, err = ts.srv.db.ExecContext(ts.ctx,
		`DELETE FROM access_logs WHERE CAST(rsc->>'n' AS BIGINT) < 240000`)
	assert.Nil(t, err, "%+v", err)
	assert.Nil(t, ts.srv.checkpointStorage(ts.ctx))

	usage, err := ts.srv.readStorageUsage(ts.ctx)
	assert.Nil(t, err, "%+v", err)
	assert.NotZero(t, usage.ReusableBytes)
}

func beginBlockingCatalogTx(t *testing.T, srv *Server) *sql.Conn {
	t.Helper()
	ctx := context.Background()

	conn, err := srv.db.Conn(ctx)
	assert.Nil(t, err, "%+v", err)

	_, err = conn.ExecContext(ctx, `BEGIN TRANSACTION`)
	assert.Nil(t, err, "%+v", err)

	_, err = conn.ExecContext(ctx, `CREATE TABLE blocking_logs (rsc JSON)`)
	assert.Nil(t, err, "%+v", err)

	_, err = conn.ExecContext(ctx, `INSERT INTO access_logs (rsc) VALUES ('{"id": "pending"}')`)
	assert.Nil(t, err, "%+v", err)

	return conn
}

func TestCheckpointStorageWithConcurrentWrites(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	conn, err := ts.srv.db.Conn(ts.ctx)
	assert.Nil(t, err, "%+v", err)
	defer conn.Close()

	_, err = conn.ExecContext(ts.ctx, `BEGIN TRANSACTION`)
	assert.Nil(t, err, "%+v", err)

	_, err = conn.ExecContext(ts.ctx, `INSERT INTO access_logs (rsc) VALUES ('{"id": "pending"}')`)
	assert.Nil(t, err, "%+v", err)

	assert.Nil(t, ts.srv.checkpointStorage(ts.ctx))

	_, err = conn.ExecContext(ts.ctx, `COMMIT`)
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, 1, getTableCount(t, ts.srv, "access_logs"))
}

func TestCheckpointStorageWaitsForBlockingTransaction(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	conn := beginBlockingCatalogTx(t, ts.srv)
	defer conn.Close()

	_, err := ts.srv.db.ExecContext(ts.ctx, `CHECKPOINT`)
	assert.NotNil(t, err)
	assert.True(t, ovutils.IsBlockedCheckpointErr(err))

	committed := make(chan struct{})
	go func() {
		defer close(committed)
		time.Sleep(200 * time.Millisecond)
		_, _ = conn.ExecContext(context.Background(), `COMMIT`)
	}()

	assert.Nil(t, ts.srv.checkpointStorage(ts.ctx))
	<-committed

	assert.Equal(t, 1, getTableCount(t, ts.srv, "access_logs"))
}

func TestCheckpointStorageGivesUpOnContextCancellation(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	conn := beginBlockingCatalogTx(t, ts.srv)
	defer conn.Close()

	ctx, cancel := context.WithTimeout(ts.ctx, time.Second)
	defer cancel()

	assert.NotNil(t, ts.srv.checkpointStorage(ctx))

	_, err := conn.ExecContext(ts.ctx, `COMMIT`)
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, 1, getTableCount(t, ts.srv, "access_logs"))
}

func TestApplyStoragePressureCleanupBelowWatermark(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	setTestCleanupMaxCounts(t, 40, 40, 40, 40, 40)
	insertTestAccessLogs(t, ts.srv, 60, time.Now().UTC().Truncate(time.Second))
	ts.srv.statfsFn = fixedTestStatfs(100<<20, 50<<20)

	assert.Nil(t, ts.srv.applyStoragePressureCleanup(ts.ctx))

	assert.Equal(t, 60, getTableCount(t, ts.srv, "access_logs"))
}

func insertTestLogRows(t *testing.T, srv *Server, table string, count int, from, to time.Time) {
	t.Helper()

	_, err := srv.db.Exec(fmt.Sprintf(`
INSERT INTO %s (rsc, created_at)
SELECT json_object('n', i, 'v', md5((i*7)::VARCHAR), 'w', md5((i*13)::VARCHAR)),
	$1::TIMESTAMP + to_microseconds(CAST(i * $2 AS BIGINT))
FROM range(%d) tbl(i)`, table, count), from.UTC(), float64(to.Sub(from).Microseconds())/float64(count))
	require.NoError(t, err)
	require.NoError(t, srv.checkpointStorage(context.Background()))
}

func setTestVolumeUsage(t *testing.T, srv *Server, ratio float64) {
	t.Helper()

	getSize := func() uint64 {
		ret := uint64(0)
		for _, pth := range []string{srv.dbPath, srv.dbPath + ".wal"} {
			if info, err := os.Stat(pth); err == nil {
				ret += uint64(info.Size())
			}
		}
		return ret
	}

	total := uint64(float64(getSize()) / ratio)
	srv.statfsFn = func(string) (uint64, uint64, error) {
		return total, total - min(getSize(), total), nil
	}
}

func getTestLogRange(t *testing.T, srv *Server, table string) (time.Time, time.Time) {
	t.Helper()

	var oldest, newest time.Time
	require.NoError(t, srv.db.QueryRow(
		fmt.Sprintf(`SELECT min(created_at), max(created_at) FROM %s`, table)).Scan(&oldest, &newest))

	return oldest, newest
}

func TestApplyStoragePressureCleanupTrimsOldestLogs(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	now := time.Now().UTC().Truncate(time.Second)
	from := now.Add(-10 * 24 * time.Hour)
	insertTestLogRows(t, ts.srv, "access_logs", 600000, from, now)
	insertTestLogRows(t, ts.srv, "audit_logs", 1000, from.Add(-24*time.Hour), now)
	insertTestLogRows(t, ts.srv, "authentication_logs", 1000, from.Add(-24*time.Hour), now)
	_, newest := getTestLogRange(t, ts.srv, "access_logs")
	setTestVolumeUsage(t, ts.srv, 0.95)

	require.NoError(t, ts.srv.applyStoragePressureCleanup(ts.ctx))

	usage, err := ts.srv.readStorageUsage(ts.ctx)
	require.NoError(t, err)
	assert.Less(t, usage.UsedRatio(), 0.85)
	assert.Greater(t, usage.UsedRatio(), 0.5)

	oldest, latest := getTestLogRange(t, ts.srv, "access_logs")
	assert.True(t, oldest.After(from.Add(24*time.Hour)))
	assert.Equal(t, newest, latest)
	assert.Greater(t, getTableCount(t, ts.srv, "access_logs"), 350000)
	assert.Equal(t, 1000, getTableCount(t, ts.srv, "audit_logs"))
	assert.Equal(t, 1000, getTableCount(t, ts.srv, "authentication_logs"))

	count := getTableCount(t, ts.srv, "access_logs")
	require.NoError(t, ts.srv.applyStoragePressureCleanup(ts.ctx))
	assert.Equal(t, count, getTableCount(t, ts.srv, "access_logs"))
}

func TestApplyStoragePressureCleanupKeepsTheMinimumRetention(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	now := time.Now().UTC().Truncate(time.Second)
	insertTestLogRows(t, ts.srv, "access_logs", 400000, now.Add(-40*24*time.Hour), now)
	setTestVolumeUsage(t, ts.srv, 0.85)

	for range 3 {
		require.NoError(t, ts.srv.applyStoragePressureCleanup(ts.ctx))
	}

	oldest, _ := getTestLogRange(t, ts.srv, "access_logs")
	assert.WithinDuration(t, now.Add(-minLogRetention), oldest, time.Hour)
	assert.InDelta(t, 300000, getTableCount(t, ts.srv, "access_logs"), 1000)
}

func TestApplyStoragePressureCleanupKeepsTheMinimumCount(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	now := time.Now().UTC().Truncate(time.Second)
	insertTestLogRows(t, ts.srv, "audit_logs", 400000, now.Add(-10*24*time.Hour), now)
	setTestVolumeUsage(t, ts.srv, 0.85)

	for range 4 {
		require.NoError(t, ts.srv.applyStoragePressureCleanup(ts.ctx))
	}

	assert.GreaterOrEqual(t, getTableCount(t, ts.srv, "audit_logs"), minRetentionLogs)
	assert.Less(t, getTableCount(t, ts.srv, "audit_logs"), 400000)
}

func TestApplyStoragePressureCleanupOnASharedDisk(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	now := time.Now().UTC().Truncate(time.Second)
	insertTestLogRows(t, ts.srv, "access_logs", 600000, now.Add(-10*24*time.Hour), now)

	ts.srv.statfsFn = fixedTestStatfs(160<<30, 30<<30)
	require.NoError(t, ts.srv.applyStoragePressureCleanup(ts.ctx))
	assert.Equal(t, 600000, getTableCount(t, ts.srv, "access_logs"))

	ts.srv.statfsFn = fixedTestStatfs(160<<30, 10<<30)
	for range 5 {
		require.NoError(t, ts.srv.applyStoragePressureCleanup(ts.ctx))
	}
	assert.Greater(t, getTableCount(t, ts.srv, "access_logs"), 450000)

	usage, err := ts.srv.readStorageUsage(ts.ctx)
	require.NoError(t, err)
	assert.NotZero(t, usage.ReusableBytes)

	size := usage.DatabaseBytes
	count := getTableCount(t, ts.srv, "access_logs")
	insertTestLogRows(t, ts.srv, "access_logs", 20000, now, now.Add(time.Hour))
	assert.Equal(t, count+20000, getTableCount(t, ts.srv, "access_logs"))

	usage, err = ts.srv.readStorageUsage(ts.ctx)
	require.NoError(t, err)
	assert.Equal(t, size, usage.DatabaseBytes)
}

func TestGetLogRetention(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	now := time.Now().UTC()
	for table, retention := range map[string]time.Duration{
		"access_logs":         180 * 24 * time.Hour,
		"component_logs":      30 * 24 * time.Hour,
		"authentication_logs": 365 * 24 * time.Hour,
		"audit_logs":          365 * 24 * time.Hour,
	} {
		assert.Equal(t, retention, ts.srv.getLogRetention(table), table)
		insertTestLogRows(t, ts.srv, table, 10, now.Add(-retention-2*time.Hour), now.Add(-retention-time.Hour))
		insertTestLogRows(t, ts.srv, table, 5, now.Add(-retention+time.Hour), now.Add(-retention+2*time.Hour))
	}

	require.NoError(t, ts.srv.doCleanup(ts.ctx))

	for _, table := range getLogTables() {
		assert.Equal(t, 5, getTableCount(t, ts.srv, table), table)
	}
}

func TestApplyStoragePressureCleanupWithoutTrimmableLogs(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	setTestCleanupMaxCounts(t, 4000, 4000, 4000, 4000, 4000)
	insertTestAccessLogs(t, ts.srv, 100, time.Now().UTC().Truncate(time.Second))
	ts.srv.statfsFn = fixedTestStatfs(100<<20, 1<<20)

	assert.Nil(t, ts.srv.applyStoragePressureCleanup(ts.ctx))

	assert.Equal(t, 100, getTableCount(t, ts.srv, "access_logs"))
}

func TestGetCleanupMaxCounts(t *testing.T) {
	counts := getCleanupMaxCounts()
	assert.Len(t, counts, 6)

	for _, c := range counts {
		assert.NotEmpty(t, c.table)
		assert.NotZero(t, c.limit)
	}

	assert.Equal(t, "component_logs", counts[2].table)
	assert.Contains(t, counts[2].where, corev1.ComponentLog_Entry_DEBUG.String())
	assert.Equal(t, maxDBComponentLogsDebug, counts[2].limit)

	assert.Equal(t, "authentication_logs", counts[4].table)
	assert.Contains(t, counts[4].where, enterprisev1.AuthenticationLog_Entry_FAILURE.String())
	assert.Equal(t, maxDBAuthenticationLogsFailure, counts[4].limit)

	assert.Equal(t, "authentication_logs", counts[5].table)
	assert.Empty(t, counts[5].where)
	assert.Equal(t, maxDBAuthenticationLogs, counts[5].limit)
}

func TestStartStoragePressureLoopExitsOnContextCancellation(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	ctx, cancel := context.WithCancel(ts.ctx)

	done := make(chan struct{})
	go func() {
		defer close(done)
		ts.srv.startStoragePressureLoop(ctx)
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the LogStore storage pressure loop did not exit")
	}
}
