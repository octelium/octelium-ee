// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package octeliumdecoupleprocessor

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/processor"
	"go.uber.org/zap"
)

const (
	warnInterval       = 10 * time.Second
	abandonWaitTimeout = time.Second

	memoryLimiterErrorMessage = "data refused due to high memory usage"
)

type Stats struct {
	Accepted uint64
	Dropped  uint64
	Failed   uint64
}

type stats struct {
	accepted atomic.Uint64
	dropped  atomic.Uint64
	failed   atomic.Uint64
}

var statsRegistry sync.Map

func getStats(id string) *stats {
	if val, ok := statsRegistry.Load(id); ok {
		return val.(*stats)
	}

	val, _ := statsRegistry.LoadOrStore(id, &stats{})
	return val.(*stats)
}

func GetStats() map[string]Stats {
	ret := make(map[string]Stats)
	statsRegistry.Range(func(key, val any) bool {
		s := val.(*stats)
		ret[key.(string)] = Stats{
			Accepted: s.accepted.Load(),
			Dropped:  s.dropped.Load(),
			Failed:   s.failed.Load(),
		}
		return true
	})

	return ret
}

type queuedItem[T any] struct {
	data  T
	items int
	bytes int64
}

type decoupler[T any] struct {
	cfg    *Config
	logger *zap.Logger
	id     string
	signal string
	count  func(T) (int, int)
	next   func(context.Context, T) error
	stats  *stats

	ch          chan queuedItem[T]
	queuedBytes atomic.Int64

	mu      sync.RWMutex
	started bool
	stopped bool

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	lastWarn atomic.Int64
}

func newDecoupler[T any](
	set processor.Settings,
	cfg *Config,
	signal string,
	count func(T) (int, int),
	next func(context.Context, T) error,
) *decoupler[T] {
	ctx, cancel := context.WithCancel(context.Background())

	return &decoupler[T]{
		cfg:    cfg,
		logger: set.Logger,
		id:     set.ID.String(),
		signal: signal,
		count:  count,
		next:   next,
		stats:  getStats(set.ID.String()),
		ch:     make(chan queuedItem[T], cfg.QueueSize),
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
	}
}

func (d *decoupler[T]) Start(_ context.Context, _ component.Host) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.started || d.stopped {
		return nil
	}

	d.started = true
	go d.run()

	return nil
}

func (d *decoupler[T]) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{
		MutatesData: true,
	}
}

func (d *decoupler[T]) consume(data T) error {
	items, size := d.count(data)
	if items == 0 {
		return nil
	}

	d.mu.RLock()
	defer d.mu.RUnlock()

	if !d.started || d.stopped {
		d.drop(items, metricsee.TelemetryPipelineReasonShutdown, "The processor is not running")
		return nil
	}

	bytes := int64(size)
	if d.queuedBytes.Add(bytes) > d.cfg.MaxQueuedBytes {
		d.queuedBytes.Add(-bytes)
		d.drop(items, metricsee.TelemetryPipelineReasonQueueFull, "The processor queue is full")
		return nil
	}

	select {
	case d.ch <- queuedItem[T]{data: data, items: items, bytes: bytes}:
		d.stats.accepted.Add(uint64(items))
	default:
		d.queuedBytes.Add(-bytes)
		d.drop(items, metricsee.TelemetryPipelineReasonQueueFull, "The processor queue is full")
	}

	return nil
}

func (d *decoupler[T]) addLost(items int, reason string) {
	for _, destination := range d.cfg.Destinations {
		metricsee.AddTelemetryPipelineRecords(context.Background(), items, d.signal, destination,
			metrics.OutcomeFailure, reason)
	}
}

func (d *decoupler[T]) drop(items int, reason, msg string) {
	d.stats.dropped.Add(uint64(items))
	d.addLost(items, reason)
	d.warn("Dropping telemetry of a CollectorExporter pipeline",
		zap.String("reason", msg),
		zap.Int("items", items),
		zap.Uint64("totalDropped", d.stats.dropped.Load()))
}

func (d *decoupler[T]) warn(msg string, fields ...zap.Field) {
	now := time.Now().UnixNano()
	last := d.lastWarn.Load()
	if now-last < int64(warnInterval) || !d.lastWarn.CompareAndSwap(last, now) {
		return
	}

	d.logger.Warn(msg, append(fields, zap.String("id", d.id))...)
}

func (d *decoupler[T]) run() {
	defer close(d.done)

	for item := range d.ch {
		d.queuedBytes.Add(-item.bytes)

		if d.ctx.Err() != nil {
			d.drop(item.items, metricsee.TelemetryPipelineReasonShutdown, "The processor is shutting down")
			continue
		}

		if err := d.next(d.ctx, item.data); err != nil {
			d.stats.failed.Add(uint64(item.items))
			switch {
			case strings.Contains(err.Error(), memoryLimiterErrorMessage):
				d.addLost(item.items, metricsee.TelemetryPipelineReasonMemoryLimit)
			case d.ctx.Err() != nil:
				d.addLost(item.items, metricsee.TelemetryPipelineReasonShutdown)
			}
			d.warn("Could not forward telemetry to a CollectorExporter pipeline",
				zap.Int("items", item.items),
				zap.Uint64("totalFailed", d.stats.failed.Load()),
				zap.Error(err))
		}
	}
}

func (d *decoupler[T]) Shutdown(ctx context.Context) error {
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return nil
	}

	d.stopped = true
	started := d.started
	close(d.ch)
	d.mu.Unlock()

	if !started {
		d.cancel()
		return nil
	}

	timer := time.NewTimer(d.cfg.ShutdownTimeout)
	defer timer.Stop()

	select {
	case <-d.done:
		d.cancel()
		return nil
	case <-timer.C:
	case <-ctx.Done():
	}

	d.cancel()

	select {
	case <-d.done:
	case <-time.After(abandonWaitTimeout):
		d.logger.Warn("A CollectorExporter pipeline did not stop in time", zap.String("id", d.id))
	}

	return nil
}

type logsProcessor struct {
	*decoupler[plog.Logs]
}

func (p *logsProcessor) ConsumeLogs(_ context.Context, ld plog.Logs) error {
	return p.consume(ld)
}

type metricsProcessor struct {
	*decoupler[pmetric.Metrics]
}

func (p *metricsProcessor) ConsumeMetrics(_ context.Context, md pmetric.Metrics) error {
	return p.consume(md)
}
