// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package auditutils

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/logutils"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.uber.org/zap"
)

const PendingAuditLogTable = `CREATE TABLE IF NOT EXISTS pending_audit_log (
	uid VARCHAR PRIMARY KEY,
	log BLOB NOT NULL
)`

const (
	exportInterval      = 1 * time.Second
	exportRetryInterval = 5 * time.Second
	exportTimeout       = 30 * time.Second
	insertBatchSize     = 100

	MaxExportAuditLogs = 500
)

type ExportOpts struct {
	DB     *sql.DB
	Client plogotlp.GRPCClient
	WithTx func(ctx context.Context, fn func(tx *sql.Tx) error) error
}

func InsertAuditLogs(ctx context.Context, tx *sql.Tx, items ...*enterprisev1.AuditLog) error {
	for batch := range slices.Chunk(items, insertBatchSize) {
		var args []any
		for _, item := range batch {
			logBytes, err := pbutils.Marshal(item)
			if err != nil {
				return err
			}
			args = append(args, vutils.UUIDv7(), logBytes)
		}

		if _, err := tx.ExecContext(ctx, `INSERT INTO pending_audit_log (uid, log) VALUES `+
			strings.TrimSuffix(strings.Repeat("(?, ?), ", len(batch)), ", "), args...); err != nil {
			return err
		}
	}

	return nil
}

func RunExport(ctx context.Context, o *ExportOpts) {
	var pendingCount atomic.Int64
	metricsee.AuditPendingCount.Observe(func(observe metrics.ObserveFn[int64]) {
		observe(pendingCount.Load())
	})

	for {
		wait := exportInterval
		if err := ExportAuditLogs(ctx, o); err != nil && ctx.Err() == nil {
			zap.L().Warn("Could not export the AuditLogs", zap.Error(err))
			metricsee.AuditExportFailures.Add(ctx, 1)
			wait = exportRetryInterval
		}

		if count, err := countPendingAuditLogs(ctx, o.DB); err == nil {
			pendingCount.Store(count)
		} else if ctx.Err() == nil {
			zap.L().Debug("Could not count the pending AuditLogs", zap.Error(err))
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func ExportAuditLogs(ctx context.Context, o *ExportOpts) error {
	for {
		count, err := doExportAuditLogs(ctx, o)
		if err != nil {
			return err
		}
		if count < MaxExportAuditLogs {
			return nil
		}
	}
}

func doExportAuditLogs(ctx context.Context, o *ExportOpts) (int, error) {
	uids, items, err := listPendingAuditLogs(ctx, o.DB)
	if err != nil {
		return 0, err
	}

	if len(items) == 0 {
		return 0, nil
	}

	exportCtx, cancel := context.WithTimeout(ctx, exportTimeout)
	defer cancel()

	if err := logutils.Export(exportCtx, o.Client, items); err != nil {
		return 0, err
	}

	return len(items), o.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM pending_audit_log WHERE uid IN (SELECT unnest(?))`, uids)
		return err
	})
}

func countPendingAuditLogs(ctx context.Context, db *sql.DB) (int64, error) {
	var ret int64
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pending_audit_log`).Scan(&ret); err != nil {
		return 0, err
	}

	return ret, nil
}

func listPendingAuditLogs(ctx context.Context, db *sql.DB) ([]string, []*enterprisev1.AuditLog, error) {
	rows, err := db.QueryContext(ctx, fmt.Sprintf(
		`SELECT uid, log FROM pending_audit_log ORDER BY uid LIMIT %d`, MaxExportAuditLogs))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var uids []string
	var items []*enterprisev1.AuditLog
	for rows.Next() {
		var uid string
		var logBytes []byte
		if err := rows.Scan(&uid, &logBytes); err != nil {
			return nil, nil, err
		}

		item := &enterprisev1.AuditLog{}
		if err := pbutils.Unmarshal(logBytes, item); err != nil {
			return nil, nil, err
		}

		uids = append(uids, uid)
		items = append(items, item)
	}

	return uids, items, rows.Err()
}
