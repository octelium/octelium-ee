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
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func newTestPendingLogBatch(t *testing.T, ctx context.Context, bodies ...[]byte) *pendingLogBatch {
	t.Helper()

	ret := &pendingLogBatch{
		ctx:  ctx,
		done: make(chan error, 1),
	}

	for _, body := range bodies {
		lr := plog.NewLogRecord()
		lr.Body().SetStr(string(body))
		item, err := parseLogRecord(lr)
		require.NoError(t, err)
		require.NotNil(t, item)
		ret.items = append(ret.items, *item)
	}

	return ret
}

func runTestLogProcessor(t *testing.T, ctx context.Context, srv *srvLog) {
	t.Helper()

	processCtx, cancel := context.WithCancel(ctx)
	doneCh := make(chan struct{})

	go func() {
		defer close(doneCh)
		srv.startProcessLoop(processCtx)
	}()

	t.Cleanup(func() {
		cancel()
		select {
		case <-doneCh:
		case <-time.After(5 * time.Second):
			assert.Fail(t, "Log processor did not stop")
		}
	})
}

func waitTestLogBatch(t *testing.T, batch *pendingLogBatch) error {
	t.Helper()

	select {
	case err := <-batch.done:
		return err
	case <-time.After(10 * time.Second):
		require.Fail(t, "Batch was not processed")
		return nil
	}
}

func TestOTLPPartialSuccessKeepsValidRecords(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	srvLog, _ := startTestLogProcessor(t, ts.ctx, ts.srv)
	now := time.Now().UTC()

	resp, err := srvLog.Export(ts.ctx, newExportRequest(
		marshalLog(t, newAccessLog(&accessLogOptions{CreatedAt: now})),
		[]byte("{invalid"),
		marshalLog(t, &enterprisev1.AuditLog{ApiVersion: "enterprise/v1", Kind: "UnknownLog"}),
		marshalLog(t, newComponentLog(now, corev1.ComponentLog_Entry_INFO, "partial")),
	))
	require.NoError(t, err)
	assert.EqualValues(t, 2, resp.PartialSuccess().RejectedLogRecords())
	assert.NotEmpty(t, resp.PartialSuccess().ErrorMessage())
	assert.Equal(t, 1, getTableCount(t, ts.srv, "access_logs"))
	assert.Equal(t, 1, getTableCount(t, ts.srv, "component_logs"))

	resp, err = srvLog.Export(ts.ctx, newExportRequest(
		marshalLog(t, newComponentLog(now, corev1.ComponentLog_Entry_INFO, "clean")),
	))
	require.NoError(t, err)
	assert.Zero(t, resp.PartialSuccess().RejectedLogRecords())
	assert.Empty(t, resp.PartialSuccess().ErrorMessage())
	assert.Equal(t, 2, getTableCount(t, ts.srv, "component_logs"))
}

func TestOTLPFlushIsolatesFailingRequests(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	_, err := ts.srv.db.Exec("DROP TABLE audit_logs")
	require.NoError(t, err)

	now := time.Now().UTC()
	srv := ts.srv.newSrvLog()

	failing := newTestPendingLogBatch(t, ts.ctx,
		marshalLog(t, newComponentLog(now, corev1.ComponentLog_Entry_INFO, "with-audit")),
		marshalLog(t, newAuditLog(&auditLogOptions{CreatedAt: now})))
	healthy := newTestPendingLogBatch(t, ts.ctx,
		marshalLog(t, newAccessLog(&accessLogOptions{CreatedAt: now})))

	srv.batchCh <- failing
	srv.batchCh <- healthy

	runTestLogProcessor(t, ts.ctx, srv)

	err = waitTestLogBatch(t, failing)
	require.Error(t, err)
	assert.Equal(t, codes.Unavailable, status.Code(err))

	require.NoError(t, waitTestLogBatch(t, healthy))
	assert.Equal(t, 1, getTableCount(t, ts.srv, "access_logs"))
	assert.Equal(t, 0, getTableCount(t, ts.srv, "component_logs"))
}

func TestOTLPFlushSkipsAbandonedRequests(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	now := time.Now().UTC()
	srv := ts.srv.newSrvLog()

	abandonedCtx, cancel := context.WithCancel(ts.ctx)
	cancel()

	abandoned := newTestPendingLogBatch(t, abandonedCtx,
		marshalLog(t, newComponentLog(now, corev1.ComponentLog_Entry_INFO, "abandoned")))
	live := newTestPendingLogBatch(t, ts.ctx,
		marshalLog(t, newAccessLog(&accessLogOptions{CreatedAt: now})))

	srv.batchCh <- abandoned
	srv.batchCh <- live

	runTestLogProcessor(t, ts.ctx, srv)

	assert.ErrorIs(t, waitTestLogBatch(t, abandoned), context.Canceled)
	require.NoError(t, waitTestLogBatch(t, live))
	assert.Equal(t, 0, getTableCount(t, ts.srv, "component_logs"))
	assert.Equal(t, 1, getTableCount(t, ts.srv, "access_logs"))
}

func TestOTLPRetryableErrors(t *testing.T) {
	body := marshalLog(t, newComponentLog(time.Now(), corev1.ComponentLog_Entry_INFO, "queue"))

	t.Run("QueueFull", func(t *testing.T) {
		srv := &srvLog{batchCh: make(chan *pendingLogBatch, 1)}
		srv.batchCh <- &pendingLogBatch{}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_, err := srv.Export(ctx, newExportRequest(body))
		require.Error(t, err)
		assert.Equal(t, codes.Unavailable, status.Code(err))
	})

	t.Run("ShuttingDown", func(t *testing.T) {
		srv := &srvLog{batchCh: make(chan *pendingLogBatch, 1), stopping: make(chan struct{})}
		close(srv.stopping)
		_, err := srv.Export(context.Background(), newExportRequest(body))
		require.Error(t, err)
		assert.Equal(t, codes.Unavailable, status.Code(err))
	})

	t.Run("InsertFailure", func(t *testing.T) {
		assert.NoError(t, toInsertStatusError(nil))
		err := toInsertStatusError(context.DeadlineExceeded)
		require.Error(t, err)
		assert.Equal(t, codes.Unavailable, status.Code(err))
		assert.ErrorIs(t, err, context.DeadlineExceeded)
	})
}
