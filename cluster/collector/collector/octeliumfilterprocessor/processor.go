// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package octeliumfilterprocessor

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"time"

	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/pkg/errors"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/processorhelper"
	"go.uber.org/zap"
)

const warnInterval = 10 * time.Second

type logsProcessor struct {
	logger    *zap.Logger
	id        string
	celEngine *celengine.CELEngine
	condition *corev1.Condition

	failed   atomic.Uint64
	lastWarn atomic.Int64
}

func newLogsProcessor(ctx context.Context, set processor.Settings, cfg *Config) (*logsProcessor, error) {
	condition, err := cfg.getLogCondition(ctx)
	if err != nil {
		return nil, err
	}

	celEngine, err := getCELEngine()
	if err != nil {
		return nil, err
	}

	return &logsProcessor{
		logger:    set.Logger,
		id:        set.ID.String(),
		celEngine: celEngine,
		condition: condition,
	}, nil
}

func (p *logsProcessor) processLogs(ctx context.Context, ld plog.Logs) (plog.Logs, error) {
	ld.ResourceLogs().RemoveIf(func(rl plog.ResourceLogs) bool {
		rl.ScopeLogs().RemoveIf(func(sl plog.ScopeLogs) bool {
			sl.LogRecords().RemoveIf(func(lr plog.LogRecord) bool {
				return !p.isMatched(ctx, lr)
			})
			return sl.LogRecords().Len() == 0
		})
		return rl.ScopeLogs().Len() == 0
	})

	if err := ctx.Err(); err != nil {
		return ld, err
	}

	if ld.ResourceLogs().Len() == 0 {
		return ld, processorhelper.ErrSkipProcessingData
	}

	return ld, nil
}

func (p *logsProcessor) isMatched(ctx context.Context, lr plog.LogRecord) bool {
	if ctx.Err() != nil {
		return false
	}

	input, err := getLogInput(lr)
	if err != nil {
		p.fail(err)
		return false
	}

	ret, err := p.celEngine.EvalCondition(ctx, p.condition, input)
	if err != nil {
		if ctx.Err() == nil {
			p.fail(err)
		}
		return false
	}

	return ret
}

func (p *logsProcessor) fail(err error) {
	failed := p.failed.Add(1)

	now := time.Now().UnixNano()
	last := p.lastWarn.Load()
	if now-last < int64(warnInterval) || !p.lastWarn.CompareAndSwap(last, now) {
		return
	}

	p.logger.Warn("Could not evaluate the LogCondition of a CollectorExporter. Not exporting the log",
		zap.String("id", p.id),
		zap.Uint64("totalFailed", failed),
		zap.Error(err))
}

func getLogInput(lr plog.LogRecord) (map[string]any, error) {
	var log map[string]any

	switch lr.Body().Type() {
	case pcommon.ValueTypeStr:
		if err := json.Unmarshal([]byte(lr.Body().Str()), &log); err != nil {
			return nil, errors.Wrap(err, "Could not unmarshal OTLP log body")
		}
	case pcommon.ValueTypeMap:
		log = lr.Body().Map().AsRaw()
	default:
		return nil, errors.Errorf("Unsupported OTLP log body type: %s", lr.Body().Type())
	}

	var key string

	kind, _ := log["kind"].(string)
	switch kind {
	case ucorev1.KindAccessLog:
		key = "accessLog"
	case ucorev1.KindComponentLog:
		key = "componentLog"
	case uenterprisev1.KindAuthenticationLog:
		key = "authenticationLog"
	case uenterprisev1.KindAuditLog:
		key = "auditLog"
	default:
		return nil, errors.Errorf("Unsupported log kind: %s", kind)
	}

	return map[string]any{
		"ctx": map[string]any{
			key: log,
		},
	}, nil
}
