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

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/attribute"
)

func getRecordCount(m *metricstest.Reader, logType, outcome, reason string) int {
	attrs := []attribute.KeyValue{metrics.AttrOutcome.String(outcome)}
	if logType != "" {
		attrs = append(attrs, metrics.AttrLogType.String(logType))
	}
	if reason != "" {
		attrs = append(attrs, metrics.AttrReason.String(reason))
	}

	return int(m.GetValue(metricsee.LogStoreRecords.Definition, attrs...))
}

func getTrimmedCount(m *metricstest.Reader, logType, reason string) int {
	return int(m.GetValue(metricsee.LogStoreTrimmedRecords.Definition,
		metrics.AttrLogType.String(logType), metrics.AttrReason.String(reason)))
}

func TestRecordMetrics(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	m := metricstest.New(t)
	srvLog, _ := startTestLogProcessor(t, ts.ctx, ts.srv)
	now := time.Now().UTC()

	oversized := newAccessLog(&accessLogOptions{CreatedAt: now})
	oversized.Entry.Info = &corev1.AccessLog_Entry_Info{
		Type: &corev1.AccessLog_Entry_Info_Http{
			Http: &corev1.AccessLog_Entry_Info_HTTP{
				Request: &corev1.AccessLog_Entry_Info_HTTP_Request{
					Body: make([]byte, maxAccessLogSize),
				},
			},
		},
	}

	_, err := srvLog.Export(ts.ctx, newExportRequest(
		marshalLog(t, newAccessLog(&accessLogOptions{CreatedAt: now})),
		marshalLog(t, newAccessLog(&accessLogOptions{CreatedAt: now})),
		marshalLog(t, newAuthenticationLog(&authenticationLogOptions{CreatedAt: now})),
		marshalLog(t, newAuditLog(&auditLogOptions{CreatedAt: now})),
		marshalLog(t, newComponentLog(now, corev1.ComponentLog_Entry_INFO, "test")),
		marshalLog(t, newComponentLog(now, corev1.ComponentLog_Entry_DEBUG, "test")),
		marshalLog(t, oversized),
		make([]byte, maxLogRecordSize+1),
		[]byte("{invalid"),
	))
	assert.Nil(t, err, "%+v", err)

	assert.Equal(t, 2, getRecordCount(m, "ACCESS", metrics.OutcomeSuccess, ""))
	assert.Equal(t, 1, getRecordCount(m, "AUTHENTICATION", metrics.OutcomeSuccess, ""))
	assert.Equal(t, 1, getRecordCount(m, "AUDIT", metrics.OutcomeSuccess, ""))
	assert.Equal(t, 1, getRecordCount(m, "COMPONENT", metrics.OutcomeSuccess, ""))
	assert.Equal(t, 1, getRecordCount(m, "ACCESS", metrics.OutcomeRejected, "TOO_LARGE"))
	assert.Equal(t, 2, getRecordCount(m, "", metrics.OutcomeRejected, "TOO_LARGE"))
	assert.Equal(t, 1, getRecordCount(m, "", metrics.OutcomeRejected, "INVALID"))

	_, err = ts.srv.db.Exec("DROP TABLE audit_logs")
	assert.Nil(t, err, "%+v", err)

	_, err = srvLog.Export(ts.ctx, newExportRequest(
		marshalLog(t, newAccessLog(&accessLogOptions{CreatedAt: now})),
		marshalLog(t, newAuditLog(&auditLogOptions{CreatedAt: now})),
	))
	assert.NotNil(t, err)
	assert.Equal(t, 2, getRecordCount(m, "ACCESS", metrics.OutcomeSuccess, ""))
	assert.Equal(t, 1, getRecordCount(m, "ACCESS", metrics.OutcomeFailure, "STORAGE"))
	assert.Equal(t, 1, getRecordCount(m, "AUDIT", metrics.OutcomeFailure, "STORAGE"))
}

func TestRecordMetricsEnqueue(t *testing.T) {
	m := metricstest.New(t)
	body := marshalLog(t, newComponentLog(time.Now(), corev1.ComponentLog_Entry_INFO, "queue"))

	full := (&Server{}).newSrvLog()
	full.batchCh = make(chan *pendingLogBatch)
	_, err := full.Export(context.Background(), newExportRequest(body))
	assert.ErrorIs(t, err, errLogQueueFull)
	assert.Equal(t, 1, getRecordCount(m, "COMPONENT", metrics.OutcomeRejected, "QUEUE_FULL"))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = full.Export(ctx, newExportRequest(body))
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, getRecordCount(m, "COMPONENT", metrics.OutcomeCancelled, ""))

	close(full.stopping)
	_, err = full.Export(context.Background(), newExportRequest(body, body))
	assert.NotNil(t, err)
	assert.Equal(t, 3, getRecordCount(m, "COMPONENT", metrics.OutcomeCancelled, ""))
	assert.Equal(t, 1, getRecordCount(m, "COMPONENT", metrics.OutcomeRejected, ""))
}

func TestTrimMetrics(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	m := metricstest.New(t)
	setTestCleanupMaxCounts(t, 10, 100, 100, 100, 100)

	now := time.Now().UTC()
	insertTestAccessLogs(t, ts.srv, 12, now)
	for range 3 {
		insertLogJSON(t, ts.srv, "audit_logs", marshalLog(t, newAuditLog(&auditLogOptions{
			CreatedAt: now.Add(-2 * ts.srv.cleanupDuration),
		})))
	}
	insertLogJSON(t, ts.srv, "authentication_logs", marshalLog(t, newAuthenticationLog(&authenticationLogOptions{
		CreatedAt: now,
		Status:    enterprisev1.AuthenticationLog_Entry_SUCCESS,
	})))

	assert.Nil(t, ts.srv.doCleanup(ts.ctx))
	assert.Equal(t, 10, getTableCount(t, ts.srv, "access_logs"))
	assert.Equal(t, 2, getTrimmedCount(m, "ACCESS", "COUNT_LIMIT"))
	assert.Equal(t, 3, getTrimmedCount(m, "AUDIT", "RETENTION"))

	assert.Nil(t, ts.srv.doCleanup(ts.ctx))
	assert.Len(t, m.ListPoints(metricsee.LogStoreTrimmedRecords.Definition), 2)
}

func TestTrimMetricsStoragePressure(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	m := metricstest.New(t)
	setTestCleanupMaxCounts(t, 2*minimumCleanupLimit, 100, 100, 100, 100)
	ts.srv.observeMetrics()
	assert.Empty(t, m.ListPoints(metricsee.LogStoreStorageUsage.Definition))

	_, err := ts.srv.db.ExecContext(ts.ctx, `
INSERT INTO access_logs (rsc, created_at)
SELECT json_object('n', i), TIMESTAMP '2026-01-01' + INTERVAL (i) SECOND
FROM range(1100) tbl(i)`)
	assert.Nil(t, err, "%+v", err)

	ts.srv.statfsFn = fixedTestStatfs(1<<40, 1<<34)
	assert.Nil(t, ts.srv.applyStoragePressureCleanup(ts.ctx))
	assert.Equal(t, minimumCleanupLimit, getTableCount(t, ts.srv, "access_logs"))
	assert.Equal(t, 100, getTrimmedCount(m, "ACCESS", "STORAGE_PRESSURE"))

	assert.EqualValues(t, 1<<40, m.GetValue(metricsee.LogStoreStorageLimit.Definition))
	usage := m.GetValue(metricsee.LogStoreStorageUsage.Definition)
	assert.LessOrEqual(t, usage, float64(1<<40-1<<34))
	assert.Greater(t, usage, 0.9*(1<<40))
}
