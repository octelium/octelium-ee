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
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
)

const (
	tableLogRetention = "log_retention"
	tableLogMeta      = "log_meta"
	logMetaKeyEpoch   = "epoch"

	defaultTailLimit = 500
	maxTailLimit     = 2000
	maxTailBytes     = 3 << 20
	maxGetLogsSeqs   = 1000
)

type srvLogTail struct {
	criskv1.UnimplementedLogTailServiceServer
	s *Server
}

func (s *srvLogTail) ReadLogs(ctx context.Context, req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
	return s.s.readLogs(ctx, req)
}

func (s *srvLogTail) GetLogs(ctx context.Context, req *criskv1.GetLogsRequest) (*criskv1.GetLogsResponse, error) {
	return s.s.getLogs(ctx, req)
}

func (s *Server) initLogTail(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`CREATE TABLE IF NOT EXISTS %s (table_name VARCHAR PRIMARY KEY, max_deleted_seq UBIGINT, max_deleted_at TIMESTAMP)`,
		tableLogRetention)); err != nil {
		return err
	}

	if _, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`CREATE TABLE IF NOT EXISTS %s (key VARCHAR PRIMARY KEY, value VARCHAR)`, tableLogMeta)); err != nil {
		return err
	}

	if _, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`, tableLogMeta),
		logMetaKeyEpoch, uuid.New().String()); err != nil {
		return err
	}

	return s.db.QueryRowContext(ctx, fmt.Sprintf(
		`SELECT value FROM %s WHERE key = $1`, tableLogMeta), logMetaKeyEpoch).Scan(&s.tailEpoch)
}

func getTailLogTableName(table criskv1.ReadLogsRequest_Table) (string, error) {
	switch table {
	case criskv1.ReadLogsRequest_ACCESS:
		return "access_logs", nil
	case criskv1.ReadLogsRequest_AUTHENTICATION:
		return "authentication_logs", nil
	case criskv1.ReadLogsRequest_AUDIT:
		return "audit_logs", nil
	default:
		return "", grpcutils.InvalidArg("Invalid table: %s", table.String())
	}
}

func (s *Server) deleteLogs(ctx context.Context, table, where string, args ...any) (int64, error) {
	if !isTailLogTable(table) {
		result, err := s.db.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s`, table, where), args...)
		if err != nil {
			return 0, err
		}
		return result.RowsAffected()
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var maxSeq sql.NullInt64
	var maxCreatedAt sql.NullTime
	if err := tx.QueryRowContext(ctx, fmt.Sprintf(`SELECT MAX(%s), MAX(%s) FROM %s WHERE %s`,
		colIngestSeq, colCreatedAt, table, where), args...).Scan(&maxSeq, &maxCreatedAt); err != nil {
		return 0, err
	}

	result, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s`, table, where), args...)
	if err != nil {
		return 0, err
	}

	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}

	if maxSeq.Valid {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`
INSERT INTO %s (table_name, max_deleted_seq, max_deleted_at) VALUES ($1, $2, $3)
ON CONFLICT (table_name) DO UPDATE SET
	max_deleted_seq = greatest(%s.max_deleted_seq, excluded.max_deleted_seq),
	max_deleted_at = greatest(%s.max_deleted_at, excluded.max_deleted_at)`,
			tableLogRetention, tableLogRetention, tableLogRetention),
			table, maxSeq.Int64, maxCreatedAt); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}

	return deleted, nil
}

func (s *Server) readLogs(ctx context.Context, req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
	table, err := getTailLogTableName(req.Table)
	if err != nil {
		return nil, err
	}

	limit := int(req.Limit)
	switch {
	case limit == 0:
		limit = defaultTailLimit
	case limit > maxTailLimit:
		limit = maxTailLimit
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	ret := &criskv1.ReadLogsResponse{
		Epoch:   s.tailEpoch,
		NextSeq: req.AfterSeq,
	}

	if err := tx.QueryRowContext(ctx, fmt.Sprintf(`SELECT COALESCE(MAX(%s), 0) FROM %s`,
		colIngestSeq, table)).Scan(&ret.HeadSeq); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	var maxDeletedSeq sql.NullInt64
	var maxDeletedAt sql.NullTime
	err = tx.QueryRowContext(ctx, fmt.Sprintf(
		`SELECT max_deleted_seq, max_deleted_at FROM %s WHERE table_name = $1`, tableLogRetention),
		table).Scan(&maxDeletedSeq, &maxDeletedAt)
	switch {
	case err == nil:
		if maxDeletedSeq.Valid {
			ret.MaxDeletedSeq = uint64(maxDeletedSeq.Int64)
		}
		if maxDeletedAt.Valid {
			ret.MaxDeletedAt = pbutils.Timestamp(maxDeletedAt.Time)
		}
	case errors.Is(err, sql.ErrNoRows):
	default:
		return nil, grpcutils.InternalWithErr(err)
	}

	rows, err := tx.QueryContext(ctx, fmt.Sprintf(
		`SELECT %s, rsc FROM %s WHERE %s > $1 ORDER BY %s LIMIT %d`,
		colIngestSeq, table, colIngestSeq, colIngestSeq, limit), req.AfterSeq)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer rows.Close()

	size := 0
	for rows.Next() {
		var seq uint64
		rsc := make(map[string]any)

		if err := rows.Scan(&seq, &rsc); err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}

		item, err := getTailLogItem(req.Table, seq, rsc)
		if err != nil {
			zap.L().Warn("Skipping an invalid log while tailing",
				zap.String("table", table), zap.Uint64("seq", seq), zap.Error(err))
			ret.NextSeq = seq
			continue
		}

		if item != nil {
			itemSize := proto.Size(item)
			if len(ret.Items) > 0 && size+itemSize > maxTailBytes {
				break
			}
			size += itemSize
			ret.Items = append(ret.Items, item)
		}

		ret.NextSeq = seq
	}

	if err := rows.Err(); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

func (s *Server) getLogs(ctx context.Context, req *criskv1.GetLogsRequest) (*criskv1.GetLogsResponse, error) {
	table, err := getTailLogTableName(req.Table)
	if err != nil {
		return nil, err
	}

	if len(req.Seqs) > maxGetLogsSeqs {
		return nil, grpcutils.InvalidArg("The seqs must not exceed %d", maxGetLogsSeqs)
	}

	seqs := slices.Clone(req.Seqs)
	slices.Sort(seqs)
	seqs = slices.Compact(seqs)

	ret := &criskv1.GetLogsResponse{
		Epoch: s.tailEpoch,
	}
	if len(seqs) == 0 {
		return ret, nil
	}

	ret.NextSeq = seqs[len(seqs)-1]
	if req.Epoch != s.tailEpoch {
		return ret, nil
	}

	args := []any{seqs[0], seqs[len(seqs)-1]}
	items := make([]string, 0, len(seqs))
	for _, seq := range seqs {
		args = append(args, seq)
		items = append(items, fmt.Sprintf("$%d", len(args)))
	}

	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT %s, rsc FROM %s WHERE %s BETWEEN $1 AND $2 AND %s IN (%s) ORDER BY %s`,
		colIngestSeq, table, colIngestSeq, colIngestSeq, strings.Join(items, ", "), colIngestSeq), args...)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer rows.Close()

	size := 0
	for rows.Next() {
		var seq uint64
		rsc := make(map[string]any)

		if err := rows.Scan(&seq, &rsc); err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}

		item, err := getTailLogItem(req.Table, seq, rsc)
		if err != nil {
			zap.L().Warn("Skipping an invalid log",
				zap.String("table", table), zap.Uint64("seq", seq), zap.Error(err))
			continue
		}
		if item == nil {
			continue
		}

		itemSize := proto.Size(item)
		if len(ret.Items) > 0 && size+itemSize > maxTailBytes {
			ret.NextSeq = ret.Items[len(ret.Items)-1].Seq
			break
		}
		size += itemSize
		ret.Items = append(ret.Items, item)
	}

	if err := rows.Err(); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

func getTailLogItem(table criskv1.ReadLogsRequest_Table, seq uint64, rsc map[string]any) (*criskv1.ReadLogsResponse_Item, error) {
	switch table {
	case criskv1.ReadLogsRequest_ACCESS:
		accessLog := &corev1.AccessLog{}
		if err := pbutils.UnmarshalFromMap(rsc, accessLog); err != nil {
			return nil, err
		}

		if accessLog.GetEntry().GetInfo().GetSsh().GetType() == corev1.AccessLog_Entry_Info_SSH_SESSION_RECORDING {
			return nil, nil
		}

		stripTailAccessLog(accessLog)

		return &criskv1.ReadLogsResponse_Item{
			Seq: seq,
			Type: &criskv1.ReadLogsResponse_Item_AccessLog{
				AccessLog: accessLog,
			},
		}, nil
	case criskv1.ReadLogsRequest_AUTHENTICATION:
		authLog := &enterprisev1.AuthenticationLog{}
		if err := pbutils.UnmarshalFromMap(rsc, authLog); err != nil {
			return nil, err
		}

		if external := authLog.GetEntry().GetAuthentication().GetInfo().GetExternal(); external != nil {
			external.Attrs = nil
		}

		return &criskv1.ReadLogsResponse_Item{
			Seq: seq,
			Type: &criskv1.ReadLogsResponse_Item_AuthenticationLog{
				AuthenticationLog: authLog,
			},
		}, nil
	case criskv1.ReadLogsRequest_AUDIT:
		auditLog := &enterprisev1.AuditLog{}
		if err := pbutils.UnmarshalFromMap(rsc, auditLog); err != nil {
			return nil, err
		}

		return &criskv1.ReadLogsResponse_Item{
			Seq: seq,
			Type: &criskv1.ReadLogsResponse_Item_AuditLog{
				AuditLog: auditLog,
			},
		}, nil
	default:
		return nil, fmt.Errorf("invalid table: %s", table.String())
	}
}

func stripTailAccessLog(accessLog *corev1.AccessLog) {
	info := accessLog.GetEntry().GetInfo()
	if info == nil {
		return
	}

	stripTailHTTP(info.GetHttp())
	stripTailHTTP(info.GetKubernetes().GetHttp())
	stripTailHTTP(info.GetGrpc().GetHttp())
	stripTailHTTP(info.GetMcp().GetHttp())
	stripTailHTTP(info.GetLlm().GetHttp())

	if ssh := info.GetSsh(); ssh.GetSessionRequestExec() != nil {
		ssh.Details = nil
	}

	if pg := info.GetPostgres(); pg.GetQuery() != nil || pg.GetParse() != nil {
		pg.Details = nil
	}

	if mysql := info.GetMysql(); mysql.GetQuery() != nil || mysql.GetPrepareStatement() != nil {
		mysql.Details = nil
	}
}

func stripTailHTTP(info *corev1.AccessLog_Entry_Info_HTTP) {
	if info == nil {
		return
	}

	if req := info.Request; req != nil {
		req.Body = nil
		req.BodyMap = nil
		req.Headers = nil
	}

	if resp := info.Response; resp != nil {
		resp.Body = nil
		resp.BodyMap = nil
		resp.Headers = nil
	}
}
