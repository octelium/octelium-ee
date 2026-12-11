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
	"net"
	"os"
	"testing"
	"time"

	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/cluster/common/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/otelcol"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"google.golang.org/grpc"
)

func TestServerPersistentQueueSurvivesRestartWhileLogstoreIsDown(t *testing.T) {
	tst, err := otests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })

	storageDir := t.TempDir()
	logs := &otlpGRPCSink{port: tests.GetPort()}
	t.Cleanup(logs.close)
	metrics := newOTLPGRPCSink(t)
	t.Cleanup(metrics.close)

	startServer := func() (*Server, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		srv := &Server{
			octeliumC:                   tst.C.OcteliumC,
			receiverPort:                tests.GetPort(),
			internalLogstoreEndpoint:    logs.endpoint(),
			internalMetricstoreEndpoint: metrics.endpoint(),
			storageDir:                  storageDir,
		}
		require.NoError(t, srv.Run(ctx))
		require.Eventually(t, func() bool {
			return srv.getCollector().GetState() == otelcol.StateRunning
		}, 10*time.Second, 10*time.Millisecond)
		_, level := srv.p.getServed()
		require.Equal(t, collectorLevelFull, level)
		return srv, cancel
	}

	srv, cancel := startServer()
	for range 5 {
		ctx, done := context.WithTimeout(t.Context(), 5*time.Second)
		require.NoError(t, exportTestLog(ctx, srv.receiverPort))
		done()
	}

	time.Sleep(500 * time.Millisecond)
	cancel()
	srv.waitCollector(collectorStopTimeout)
	assert.Zero(t, logs.logRecordCount())

	entries, err := os.ReadDir(storageDir)
	require.NoError(t, err)
	assert.NotEmpty(t, entries)

	listener, err := net.Listen("tcp", logs.endpoint())
	require.NoError(t, err)
	logs.lis = listener
	logs.srv = grpc.NewServer()
	plogotlp.RegisterGRPCServer(logs.srv, &otlpGRPCLogsSink{sink: logs})
	go logs.srv.Serve(listener)

	srv, cancel = startServer()
	t.Cleanup(func() {
		cancel()
		srv.waitCollector(collectorStopTimeout)
	})

	require.Eventually(t, func() bool {
		return logs.logRecordCount() >= 5
	}, 30*time.Second, 50*time.Millisecond)
}
