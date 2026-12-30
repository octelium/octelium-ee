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
	"encoding/json"
	"sync"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"github.com/pkg/errors"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	logQueueSize       = 256
	logBatchSize       = 500
	logBatchWait       = 100 * time.Millisecond
	logEnqueueTimeout  = 2 * time.Second
	logShutdownTimeout = 10 * time.Second
	maxLogsPerExport   = 100000
	maxLogRecordSize   = 256 * 1024
	maxAccessLogSize   = 25000
)

var errLogQueueFull = status.Error(codes.Unavailable, "LogStore queue is full")

type logTable uint8

const (
	logTableUnknown logTable = iota
	logTableAccess
	logTableComponent
	logTableAuthentication
	logTableAudit
)

type pendingLog struct {
	table logTable
	data  []byte
}

type pendingLogBatch struct {
	ctx   context.Context
	items []pendingLog
	done  chan error
}

type srvLog struct {
	plogotlp.UnimplementedGRPCServer
	s       *Server
	batchCh chan *pendingLogBatch

	enqueueMu sync.RWMutex
	stopping  chan struct{}
}

func parseLogRecord(lr plog.LogRecord) (*pendingLog, error) {
	var body []byte

	switch lr.Body().Type() {
	case pcommon.ValueTypeStr:
		body = []byte(lr.Body().AsString())

	case pcommon.ValueTypeMap:
		var err error
		body, err = json.Marshal(lr.Body().Map().AsRaw())
		if err != nil {
			return nil, errors.Wrap(err, "Could not marshal OTLP map log body")
		}

	default:
		return nil, errors.Errorf("Unsupported OTLP log body type: %s", lr.Body().Type())
	}

	if len(body) == 0 {
		return nil, errors.Errorf("Empty OTLP log body")
	}

	if len(body) > maxLogRecordSize {
		return nil, &rejectedLogError{
			reason: metricsee.LogStoreRecordReasonTooLarge,
			err:    errors.Errorf("OTLP log body is too large: %d", len(body)),
		}
	}

	var envelope struct {
		Kind  string `json:"kind"`
		Entry struct {
			Level string `json:"level"`
		} `json:"entry"`
	}

	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, errors.Wrap(
			err,
			"Could not unmarshal OTLP log body",
		)
	}

	var table logTable

	switch envelope.Kind {
	case ucorev1.KindAccessLog:
		if len(body) > maxAccessLogSize {
			return nil, &rejectedLogError{
				table:  logTableAccess,
				reason: metricsee.LogStoreRecordReasonTooLarge,
				err:    errors.Errorf("AccessLog is too large: %d", len(body)),
			}
		}
		table = logTableAccess

	case ucorev1.KindComponentLog:
		if ldflags.IsProduction() &&
			envelope.Entry.Level == corev1.ComponentLog_Entry_DEBUG.String() {
			return nil, nil
		}
		table = logTableComponent

	case uenterprisev1.KindAuthenticationLog:
		table = logTableAuthentication

	case uenterprisev1.KindAuditLog:
		table = logTableAudit

	default:
		return nil, errors.Errorf("Unsupported log kind: %s", envelope.Kind)
	}

	return &pendingLog{
		table: table,
		data:  append([]byte(nil), body...),
	}, nil
}

func (s *srvLog) Export(ctx context.Context, req plogotlp.ExportRequest) (plogotlp.ExportResponse, error) {
	var items []pendingLog
	var rejected int64
	var rejectErr error

	for i := range req.Logs().ResourceLogs().Len() {
		scopeLogs := req.Logs().ResourceLogs().At(i).ScopeLogs()
		for j := range scopeLogs.Len() {
			logRecords := scopeLogs.At(j).LogRecords()
			for k := range logRecords.Len() {
				if len(items) >= maxLogsPerExport {
					rejected++
					err := &rejectedLogError{
						reason: metricsee.LogStoreRecordReasonTooLarge,
						err:    errors.Errorf("Too many logs in one export request"),
					}
					addRejectedRecord(err)
					if rejectErr == nil {
						rejectErr = err
					}
					continue
				}

				item, err := parseLogRecord(logRecords.At(k))
				if err != nil {
					rejected++
					addRejectedRecord(err)
					if rejectErr == nil {
						rejectErr = err
					}
					continue
				}

				if item == nil {
					continue
				}

				items = append(items, *item)
			}
		}
	}

	resp := plogotlp.NewExportResponse()
	if rejected > 0 {
		zap.L().Debug("Rejecting invalid OTLP log records",
			zap.Int64("rejected", rejected), zap.Error(rejectErr))
		resp.PartialSuccess().SetRejectedLogRecords(rejected)
		resp.PartialSuccess().SetErrorMessage(rejectErr.Error())
	}

	if len(items) == 0 {
		return resp, nil
	}

	batch := &pendingLogBatch{
		ctx:   ctx,
		items: items,
		done:  make(chan error, 1),
	}

	if err := s.enqueue(ctx, batch); err != nil {
		batch.onEnqueueError(err)
		return plogotlp.NewExportResponse(), err
	}

	select {
	case err := <-batch.done:
		if err != nil {
			return plogotlp.NewExportResponse(), err
		}
		return resp, nil

	case <-ctx.Done():
		return plogotlp.NewExportResponse(), ctx.Err()
	}
}

func (s *srvLog) enqueue(ctx context.Context, batch *pendingLogBatch) error {
	s.enqueueMu.RLock()
	defer s.enqueueMu.RUnlock()

	select {
	case <-s.stopping:
		return status.Error(codes.Unavailable, "LogStore is shutting down")
	default:
	}

	timer := time.NewTimer(logEnqueueTimeout)
	defer timer.Stop()

	select {
	case s.batchCh <- batch:
		return nil
	case <-s.stopping:
		return status.Error(codes.Unavailable, "LogStore is shutting down")
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errLogQueueFull
	}
}

/*
func (s *srvLog) processLogRecord(lr plog.LogRecord) {

	bodyJSONMap := make(map[string]any)
	var bodyStr string

	switch lr.Body().Type() {
	case pcommon.ValueTypeStr:
		bodyStr = lr.Body().AsString()
		if err := json.Unmarshal([]byte(bodyStr), &bodyJSONMap); err != nil {
			zap.L().Debug("Could not unmarshal JSON log body", zap.Error(err), zap.Any("map", bodyJSONMap))
			return
		}

	case pcommon.ValueTypeMap:
		raw := lr.Body().Map().AsRaw()
		var err error
		bodyJSON, err := json.Marshal(raw)
		if err != nil {
			zap.L().Debug("Could not marshal OTLP map log body", zap.Error(err))
			return
		}

		bodyStr = string(bodyJSON)

		if err := json.Unmarshal(bodyJSON, &bodyJSONMap); err != nil {
			zap.L().Debug("Could not unmarshal JSON log body", zap.Error(err), zap.Any("map", bodyJSONMap))
			return
		}

	default:
		zap.L().Debug("Unknown log body type", zap.Any("type", lr.Body().Type()))
		return
	}

	kind, _ := bodyJSONMap["kind"].(string)

	switch kind {
	case ucorev1.KindAccessLog:
		// zap.L().Debug("Inserting accessLog", zap.String("log", string(bodyStr)))
		if err := s.s.insertAccessLog([]byte(bodyStr)); err != nil {
			zap.L().Warn("Could not insertAccessLog", zap.Error(err))
		}
	case ucorev1.KindComponentLog:
		// zap.L().Debug("Inserting componentLog", zap.String("log", string(bodyStr)))
		if err := s.s.insertComponentLog([]byte(bodyStr)); err != nil {
			zap.L().Warn("Could not insertComponentLog", zap.Error(err))
		}
	case uenterprisev1.KindAuthenticationLog:
		// zap.L().Debug("Inserting authenticationLog", zap.String("log", string(bodyStr)))
		if err := s.s.insertAuthenticationLog([]byte(bodyStr)); err != nil {
			zap.L().Warn("Could not insertAuthenticationLog", zap.Error(err))
		}
	case uenterprisev1.KindAuditLog:
		// zap.L().Debug("Inserting auditLog", zap.String("log", string(bodyStr)))
		if err := s.s.insertAuditLog([]byte(bodyStr)); err != nil {
			zap.L().Warn("Could not insertAuditLog", zap.Error(err))
		}
	default:
		zap.L().Debug("Unknown log type. Skipping inserting....",
			zap.String("kind", kind))
	}

}
*/

func (s *srvLog) startProcessLoop(ctx context.Context) {
	defer zap.L().Debug("Exiting LogStore process loop")

	ticker := time.NewTicker(logBatchWait)
	defer ticker.Stop()

	var pending []*pendingLogBatch
	var itemCount int

	flush := func(flushCtx context.Context) {
		if len(pending) == 0 {
			return
		}

		batches := make([]*pendingLogBatch, 0, len(pending))
		for _, batch := range pending {
			if batch.ctx != nil && batch.ctx.Err() != nil {
				batch.finish(batch.ctx.Err())
				continue
			}
			batches = append(batches, batch)
		}
		pending = nil
		itemCount = 0

		if len(batches) == 0 {
			return
		}

		err := s.s.insertLogBatches(flushCtx, batches)
		if err != nil && len(batches) > 1 && flushCtx.Err() == nil {
			zap.L().Warn("Could not insert LogStore batches. Inserting them separately", zap.Error(err))
			for _, batch := range batches {
				batch.finish(toInsertStatusError(s.s.insertLogBatches(flushCtx, []*pendingLogBatch{batch})))
			}
			return
		}

		err = toInsertStatusError(err)
		for _, batch := range batches {
			batch.finish(err)
		}
	}

	for ctx.Err() == nil {
		select {
		case <-ctx.Done():

		case batch := <-s.batchCh:
			pending = append(pending, batch)
			itemCount += len(batch.items)

			if itemCount >= logBatchSize && ctx.Err() == nil {
				flush(ctx)
			}

		case <-ticker.C:
			if ctx.Err() == nil {
				flush(ctx)
			}
		}
	}

	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), logShutdownTimeout)
	defer cancel()

	if s.stopping != nil {
		close(s.stopping)
	}
	s.enqueueMu.Lock()
	s.enqueueMu.Unlock()

	for {
		select {
		case batch := <-s.batchCh:
			pending = append(pending, batch)
			itemCount += len(batch.items)
			if itemCount >= logBatchSize {
				flush(flushCtx)
			}
		default:
			flush(flushCtx)
			return
		}
	}
}

type insertError struct {
	err error
}

func (e *insertError) Error() string {
	return e.err.Error()
}

func (e *insertError) Unwrap() error {
	return e.err
}

func (e *insertError) GRPCStatus() *status.Status {
	return status.Newf(codes.Unavailable, "Could not insert logs: %s", e.err)
}

func toInsertStatusError(err error) error {
	if err == nil {
		return nil
	}

	zap.L().Warn("Could not insert LogStore batch", zap.Error(err))

	return &insertError{
		err: err,
	}
}

func (s *Server) newSrvLog() *srvLog {
	return &srvLog{
		s:        s,
		batchCh:  make(chan *pendingLogBatch, logQueueSize),
		stopping: make(chan struct{}),
	}
}
