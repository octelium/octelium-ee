// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package octeliumotlpreceiver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
)

func TestReceiverShutdownDrainsActiveRPC(t *testing.T) {
	r := newReceiverTest(t)
	started, release := make(chan struct{}), make(chan struct{})
	logs, err := consumer.NewLogs(func(context.Context, plog.Logs) error {
		close(started)
		<-release
		return nil
	})
	require.NoError(t, err)
	r.registerLogsConsumer(logs)
	require.NoError(t, r.Start(t.Context(), nil))
	conn := receiverTestConn(t, r)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := plogotlp.NewGRPCClient(conn).Export(ctx, plogotlp.NewExportRequestFromLogs(receiverTestLogs()))
		done <- err
	}()
	<-started

	stopped := make(chan error, 1)
	go func() {
		stopped <- r.Shutdown(ctx)
	}()

	select {
	case <-stopped:
		t.Fatal("receiver stopped before draining the active RPC")
	case <-time.After(200 * time.Millisecond):
	}

	close(release)
	require.NoError(t, <-done)
	require.NoError(t, <-stopped)
}
