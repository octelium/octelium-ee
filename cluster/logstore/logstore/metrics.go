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

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/pkg/errors"
	"go.opentelemetry.io/otel/attribute"
)

type rejectedLogError struct {
	table  logTable
	reason string
	err    error
}

func (e *rejectedLogError) Error() string {
	return e.err.Error()
}

func (e *rejectedLogError) Unwrap() error {
	return e.err
}

func getLogType(table logTable) string {
	switch table {
	case logTableAccess:
		return metrics.LogTypeAccess
	case logTableComponent:
		return metrics.LogTypeComponent
	case logTableAuthentication:
		return metricsee.LogTypeAuthentication
	case logTableAudit:
		return metricsee.LogTypeAudit
	default:
		return ""
	}
}

func getLogTypeByTableName(table string) string {
	switch table {
	case "access_logs":
		return getLogType(logTableAccess)
	case "component_logs":
		return getLogType(logTableComponent)
	case "authentication_logs":
		return getLogType(logTableAuthentication)
	case "audit_logs":
		return getLogType(logTableAudit)
	default:
		return ""
	}
}

func addRecords(table logTable, count int64, outcome, reason string) {
	attrs := []attribute.KeyValue{metrics.AttrOutcome.String(outcome)}
	if logType := getLogType(table); logType != "" {
		attrs = append(attrs, metrics.AttrLogType.String(logType))
	}
	if reason != "" {
		attrs = append(attrs, metrics.AttrReason.String(reason))
	}

	metricsee.LogStoreRecords.Add(context.Background(), count, attrs...)
}

func addRejectedRecord(err error) {
	reason := metricsee.LogStoreRecordReasonInvalid
	table := logTableUnknown

	rejectedErr := &rejectedLogError{}
	if errors.As(err, &rejectedErr) {
		table = rejectedErr.table
		reason = rejectedErr.reason
	}

	addRecords(table, 1, metrics.OutcomeRejected, reason)
}

func (b *pendingLogBatch) addRecords(outcome, reason string) {
	counts := make(map[logTable]int64)
	for _, item := range b.items {
		counts[item.table]++
	}

	for table, count := range counts {
		addRecords(table, count, outcome, reason)
	}
}

func (b *pendingLogBatch) onEnqueueError(err error) {
	if errors.Is(err, errLogQueueFull) {
		b.addRecords(metrics.OutcomeRejected, metricsee.LogStoreRecordReasonQueueFull)
		return
	}

	b.addRecords(metrics.OutcomeCancelled, "")
}

func (b *pendingLogBatch) finish(err error) {
	switch {
	case err == nil:
		b.addRecords(metrics.OutcomeSuccess, "")
	case b.ctx != nil && b.ctx.Err() != nil:
		b.addRecords(metrics.OutcomeCancelled, "")
	default:
		b.addRecords(metrics.OutcomeFailure, metricsee.LogStoreRecordReasonStorage)
	}

	b.done <- err
}

func addTrimmedRecords(ctx context.Context, table string, count int64, reason string) {
	if count <= 0 {
		return
	}

	metricsee.LogStoreTrimmedRecords.Add(ctx, count,
		metrics.AttrLogType.String(getLogTypeByTableName(table)),
		metrics.AttrReason.String(reason))
}

func (s *Server) observeMetrics() {
	metricsee.LogStoreStorageUsage.Observe(func(observe metrics.ObserveFn[int64]) {
		if usage := s.storageUsage.Load(); usage != nil && usage.TotalBytes > 0 {
			observe(usage.UsedBytes())
		}
	})

	metricsee.LogStoreStorageLimit.Observe(func(observe metrics.ObserveFn[int64]) {
		if usage := s.storageUsage.Load(); usage != nil && usage.TotalBytes > 0 {
			observe(int64(usage.TotalBytes))
		}
	})
}
