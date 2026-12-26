// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/auditutils"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	auditLogInterval      = 5 * time.Second
	auditLogExportTimeout = 30 * time.Second
	auditLogInsertBatch   = 100
	maxExportAuditLogs    = 500
)

type actor struct {
	sessionRef *metav1.ObjectReference
	userRef    *metav1.ObjectReference
	sess       *corev1.Session
	operation  string
}

func (s *Server) getActor(ctx context.Context, action string) (*actor, error) {
	sess, err := riskutils.GetActorSession(ctx, s.octeliumC.CoreC())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	userRef := sess.GetStatus().GetUserRef()
	if userRef.GetUid() == "" {
		return nil, status.Errorf(codes.PermissionDenied, "%s requires an authenticated User", action)
	}

	return &actor{
		sessionRef: riskutils.GetActorRef(ctx),
		userRef:    getRef(ucorev1.KindUser, userRef.Uid, userRef.Name),
		sess:       sess,
		operation:  riskutils.GetActorOperation(ctx),
	}, nil
}

func (a *actor) newAuditLog(det *detection, changedPaths []string, now time.Time) *enterprisev1.AuditLog {
	return auditutils.NewAuditLog(&auditutils.Opts{
		Resource:     det.item,
		ActorRef:     a.sessionRef,
		Session:      a.sess,
		Operation:    a.operation,
		CreatedAt:    pbutils.Timestamp(now),
		ChangedPaths: changedPaths,
	})
}

func getTriageChangedPaths(newTriage, oldTriage *riskv1.Detection_Status_Triage) []string {
	var ret []string
	if newTriage.Status != oldTriage.Status {
		ret = append(ret, "status.triage.status")
	}
	if newTriage.Verdict != oldTriage.Verdict {
		ret = append(ret, "status.triage.verdict")
	}
	if !isSameRef(newTriage.AssigneeRef, oldTriage.AssigneeRef) {
		ret = append(ret, "status.triage.assigneeRef")
	}
	if newTriage.Reason != oldTriage.Reason {
		ret = append(ret, "status.triage.reason")
	}

	return ret
}

func insertAuditLogs(ctx context.Context, tx *sql.Tx, items ...*enterprisev1.AuditLog) error {
	for batch := range slices.Chunk(items, auditLogInsertBatch) {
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

func (s *Server) runAuditLogs(ctx context.Context) {
	runLoop(ctx, auditLogInterval, func(ctx context.Context) {
		if err := s.exportAuditLogs(ctx); err != nil && ctx.Err() == nil {
			zap.L().Warn("Could not export the AuditLogs", zap.Error(err))
		}
	})
}

func (s *Server) exportAuditLogs(ctx context.Context) error {
	for {
		count, err := s.doExportAuditLogs(ctx)
		if err != nil {
			return err
		}
		if count < maxExportAuditLogs {
			return nil
		}
	}
}

func (s *Server) doExportAuditLogs(ctx context.Context) (int, error) {
	logs := plog.NewLogs()
	records := logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()

	var uids []string
	if err := queryRows(ctx, s.db, fmt.Sprintf(
		`SELECT uid, log FROM pending_audit_log ORDER BY uid LIMIT %d`, maxExportAuditLogs), nil,
		func(row rowScanner) error {
			var uid string
			var logBytes []byte
			if err := row.Scan(&uid, &logBytes); err != nil {
				return err
			}

			item := &enterprisev1.AuditLog{}
			if err := pbutils.Unmarshal(logBytes, item); err != nil {
				return err
			}

			setLogRecord(item, records.AppendEmpty())
			uids = append(uids, uid)
			return nil
		}); err != nil {
		return 0, err
	}

	if len(uids) == 0 {
		return 0, nil
	}

	exportCtx, cancel := context.WithTimeout(ctx, auditLogExportTimeout)
	defer cancel()

	resp, err := s.logC.Export(exportCtx, plogotlp.NewExportRequestFromLogs(logs))
	if err != nil {
		return 0, err
	}
	if rejected := resp.PartialSuccess().RejectedLogRecords(); rejected > 0 {
		zap.L().Warn("LogStore rejected some of the AuditLogs",
			zap.Int64("rejected", rejected), zap.String("message", resp.PartialSuccess().ErrorMessage()))
	}

	return len(uids), s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM pending_audit_log WHERE uid IN (SELECT unnest(?))`, uids)
		return err
	})
}

func setLogRecord(item *enterprisev1.AuditLog, record plog.LogRecord) {
	createdAt := pcommon.NewTimestampFromTime(item.Metadata.CreatedAt.AsTime())
	record.SetTimestamp(createdAt)
	record.SetObservedTimestamp(createdAt)
	record.SetSeverityNumber(plog.SeverityNumberInfo)
	record.SetSeverityText(plog.SeverityNumberInfo.String())
	record.Body().SetEmptyMap().FromRaw(pbutils.MustConvertToMap(item))
}
