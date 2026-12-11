// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package collector

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"

	"github.com/octelium/octelium/cluster/common/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
)

func TestHealthServerReportsLivenessAndReadiness(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	port := tests.GetPort()
	hs, err := runHealthServer(ctx, port)
	require.NoError(t, err)

	conn, err := grpc.NewClient(fmt.Sprintf("127.0.0.1:%d", port),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer conn.Close()
	client := grpc_health_v1.NewHealthClient(conn)

	assertStatus := func(live, ready bool) {
		t.Helper()
		for service, serving := range map[string]bool{"": live, collectorReadinessService: ready} {
			resp, err := client.Check(ctx, &grpc_health_v1.HealthCheckRequest{Service: service})
			require.NoError(t, err)
			assert.Equal(t, toServingStatus(serving), resp.Status, service)
		}
	}

	assertStatus(true, false)

	now := time.Now()
	srv := &Server{health: hs, startedAt: now}

	srv.checkState(now.Add(time.Minute))
	assertStatus(true, false)

	srv.checkState(now.Add(collectorLivenessTimeout + time.Second))
	assertStatus(false, false)

	srv.lastRunningAt.Store(now.UnixNano())
	srv.checkState(now.Add(time.Second))
	assertStatus(true, true)

	srv.checkState(now.Add(collectorReadinessTimeout + time.Second))
	assertStatus(true, false)

	srv.checkState(now.Add(collectorLivenessTimeout + time.Second))
	assertStatus(false, false)

	cancel()
	assert.Eventually(t, func() bool {
		_, err := client.Check(t.Context(), &grpc_health_v1.HealthCheckRequest{})
		return err != nil
	}, 5*time.Second, 50*time.Millisecond)

	_, err = runHealthServer(t.Context(), port)
	require.NoError(t, err)
	_, err = runHealthServer(t.Context(), port)
	assert.Error(t, err)
}

func TestCheckStorageDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "queue", "data")
	require.NoError(t, checkStorageDir(dir))

	db := filepath.Join(dir, "exporter_octelium_otlp_logstore_logs")
	backup := db + ".20261211T120000.000Z.backup"
	require.NoError(t, os.WriteFile(db, []byte("db"), 0o600))
	require.NoError(t, os.WriteFile(backup, []byte("corrupted"), 0o600))

	require.NoError(t, checkStorageDir(dir))
	assert.FileExists(t, db)
	assert.NoFileExists(t, backup)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1)

	assert.Error(t, checkStorageDir(db))
}

func TestGetStorageDir(t *testing.T) {
	t.Setenv(collectorStorageDirEnv, "")
	assert.Empty(t, getStorageDir())

	dir := t.TempDir()
	t.Setenv(collectorStorageDirEnv, " "+dir+" ")
	assert.Equal(t, dir, getStorageDir())

	file := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	t.Setenv(collectorStorageDirEnv, file)
	assert.Empty(t, getStorageDir())
}

func TestSetGoMemoryLimit(t *testing.T) {
	prev := debug.SetMemoryLimit(-1)
	t.Cleanup(func() {
		debug.SetMemoryLimit(prev)
	})

	t.Setenv("GOMEMLIMIT", "")
	setGoMemoryLimit(1000 << 20)
	assert.EqualValues(t, 850<<20, debug.SetMemoryLimit(-1))

	setGoMemoryLimit(0)
	assert.EqualValues(t, 850<<20, debug.SetMemoryLimit(-1))

	t.Setenv("GOMEMLIMIT", "1GiB")
	setGoMemoryLimit(2000 << 20)
	assert.EqualValues(t, 850<<20, debug.SetMemoryLimit(-1))
}
