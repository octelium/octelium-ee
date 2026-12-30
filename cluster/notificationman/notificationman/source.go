// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uaccessv1"
	"github.com/octelium/octelium-ee/pkg/apiutils/ucordiumv1"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	watchAfterIDLast       = "$"
	sourceReconcileEvery   = 30 * time.Second
	sourceCursorFlushEvery = 1 * time.Second
	sourceBackoff          = 1 * time.Second
	sourceMaxBackoff       = 30 * time.Second
	sourceHealthyDuration  = 1 * time.Minute
)

type sourceController struct {
	s         *Server
	mu        sync.Mutex
	readers   map[string]*sourceReader
	triggerCh chan struct{}
	isInit    bool
}

type sourceReader struct {
	s      *Server
	kind   *notificationutils.Kind
	cancel context.CancelFunc
	done   chan struct{}

	isLoaded    bool
	cursor      string
	isDirty     bool
	flushedAt   time.Time
	interrupted bool
}

func newSourceController(s *Server) *sourceController {
	return &sourceController{
		s:         s,
		readers:   make(map[string]*sourceReader),
		triggerCh: make(chan struct{}, 1),
	}
}

func (c *sourceController) trigger() {
	select {
	case c.triggerCh <- struct{}{}:
	default:
	}
}

func (c *sourceController) run(ctx context.Context) {
	ticker := time.NewTicker(sourceReconcileEvery)
	defer ticker.Stop()

	for {
		if err := c.reconcile(ctx); err != nil && ctx.Err() == nil {
			zap.L().Warn("Could not reconcile Notification sources", zap.Error(err))
		}

		select {
		case <-ctx.Done():
			c.stopAll()
			return
		case <-ticker.C:
		case <-c.triggerCh:
		}
	}
}

func (c *sourceController) getWantedKinds() map[string]*notificationutils.Kind {
	ret := make(map[string]*notificationutils.Kind)

	for _, n := range c.s.getNotifications() {
		if !c.s.isActive(n) {
			continue
		}
		for _, k := range notificationutils.GetKinds() {
			if n.hasKind(k.Key()) {
				ret[k.Key()] = k
			}
		}
	}

	return ret
}

func (c *sourceController) reconcile(ctx context.Context) error {
	wanted := c.getWantedKinds()

	c.mu.Lock()
	defer c.mu.Unlock()

	for key, r := range c.readers {
		if _, ok := wanted[key]; ok {
			continue
		}

		zap.L().Debug("Stopping Notification source", zap.String("kind", key))
		r.stop()
		delete(c.readers, key)

		if err := c.s.withTx(ctx, func(tx *sql.Tx) error {
			return deleteCursor(ctx, tx, key)
		}); err != nil {
			return err
		}
	}

	if !c.isInit {
		streams, err := listCursorStreams(ctx, c.s.db)
		if err != nil {
			return err
		}

		for _, stream := range streams {
			if _, ok := wanted[stream]; ok {
				continue
			}
			if err := c.s.withTx(ctx, func(tx *sql.Tx) error {
				return deleteCursor(ctx, tx, stream)
			}); err != nil {
				return err
			}
		}

		c.isInit = true
	}

	for key, k := range wanted {
		if _, ok := c.readers[key]; ok {
			continue
		}

		zap.L().Debug("Starting Notification source", zap.String("kind", key))

		readerCtx, cancel := context.WithCancel(ctx)
		r := &sourceReader{
			s:      c.s,
			kind:   k,
			cancel: cancel,
			done:   make(chan struct{}),
		}
		c.readers[key] = r

		go r.run(readerCtx)
	}

	return nil
}

func (c *sourceController) stopAll() {
	c.mu.Lock()
	defer c.mu.Unlock()

	for key, r := range c.readers {
		r.stop()
		delete(c.readers, key)
	}
}

func (r *sourceReader) stop() {
	r.cancel()
	<-r.done
}

func (r *sourceReader) run(ctx context.Context) {
	defer close(r.done)

	failN := 0

	for ctx.Err() == nil {
		startedAt := time.Now()

		err := r.doRun(ctx)
		r.flushCursor(context.WithoutCancel(ctx))

		if ctx.Err() != nil {
			return
		}

		if time.Since(startedAt) > sourceHealthyDuration {
			failN = 0
		}
		failN++

		zap.L().Warn("Notification source stopped. Reconnecting...",
			zap.String("kind", r.kind.Key()), zap.Int("attempt", failN), zap.Error(err))

		sleepCtx(ctx, getSourceBackoff(failN))
	}
}

func getSourceBackoff(attempt int) time.Duration {
	ret := sourceBackoff
	for i := 1; i < attempt && ret < sourceMaxBackoff; i++ {
		ret = ret * 2
	}

	ret = min(ret, sourceMaxBackoff)

	return ret + time.Duration(utilrand.GetRandomRangeMath(0, int(ret/2)))
}

func (r *sourceReader) doRun(ctx context.Context) error {
	if !r.isLoaded {
		cursor, err := getCursor(ctx, r.s.db, r.kind.Key())
		if err != nil {
			return err
		}
		r.cursor = cursor
		r.isLoaded = true
	}

	afterID := r.cursor
	if afterID == "" {
		afterID = watchAfterIDLast
	}

	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	stream, err := r.s.openWatch(streamCtx, r.kind, &rmetav1.WatchOptions{
		SkipInitial:    true,
		SkipSecretData: true,
		AfterID:        afterID,
	})
	if err != nil {
		return err
	}

	isFirst := true

	for {
		ev := &rmetav1.WatchEvent{}
		if err := stream.RecvMsg(ev); err != nil {
			if ctx.Err() != nil {
				return nil
			}

			if status.Code(err) == codes.OutOfRange {
				return r.handleOutOfRange(ctx, err)
			}

			return errors.Errorf("Watch stream of %s terminated: %+v", r.kind.Key(), err)
		}

		if isFirst {
			isFirst = false

			if r.interrupted {
				if err := r.resetWithGap(ctx, enterprisev1.NotificationEvent_EventsDroppedData_SOURCE_INTERRUPTED); err != nil {
					return err
				}
				r.interrupted = false
			}

			if ev.Id == "" {
				r.interrupted = true
				if r.cursor != "" {
					zap.L().Warn("The watch stream is not resumable. Events might have been missed",
						zap.String("kind", r.kind.Key()))
					if err := r.resetWithGap(ctx, enterprisev1.NotificationEvent_EventsDroppedData_SOURCE_INTERRUPTED); err != nil {
						return err
					}
				}
			}
		}

		if err := r.s.processEvent(ctx, r, ev); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}

		if r.isDirty && time.Since(r.flushedAt) >= sourceCursorFlushEvery {
			r.flushCursor(ctx)
		}
	}
}

func (r *sourceReader) handleOutOfRange(ctx context.Context, err error) error {
	zap.L().Error("The watch stream no longer has the cursor of the Notification source. Events were missed",
		zap.String("kind", r.kind.Key()), zap.String("cursor", r.cursor), zap.Error(err))

	if err := r.resetWithGap(ctx, enterprisev1.NotificationEvent_EventsDroppedData_SOURCE_TRIMMED); err != nil {
		return err
	}

	return errors.Errorf("Watch stream of %s is out of range", r.kind.Key())
}

func (r *sourceReader) resetWithGap(ctx context.Context,
	reason enterprisev1.NotificationEvent_EventsDroppedData_Reason) error {
	now := r.s.now()
	drops := 0

	if err := r.s.withTx(ctx, func(tx *sql.Tx) error {
		for _, n := range r.s.getNotifications() {
			if !r.s.isActive(n) || !n.hasKind(r.kind.Key()) {
				continue
			}

			if err := r.s.insertEventsDropped(ctx, tx, n, &enterprisev1.NotificationEvent_EventsDroppedData{
				Reason: reason,
				SourceRef: &metav1.ObjectReference{
					ApiVersion: r.kind.APIVersion(),
					Kind:       r.kind.Kind,
				},
			}, now); err != nil {
				return err
			}
			drops++
		}

		return deleteCursor(ctx, tx, r.kind.Key())
	}); err != nil {
		return errors.Errorf("Could not record the gap of the Notification source %s: %+v", r.kind.Key(), err)
	}

	addDrops(ctx, reason.String(), drops)

	r.cursor = ""
	r.isDirty = false
	r.s.triggerDispatch()

	return nil
}

func (r *sourceReader) setCursor(id string) {
	if id == "" {
		return
	}

	r.cursor = id
	r.isDirty = true
}

func (r *sourceReader) flushCursor(ctx context.Context) {
	if !r.isDirty {
		return
	}

	if err := r.s.withTx(ctx, func(tx *sql.Tx) error {
		return setCursor(ctx, tx, r.kind.Key(), r.cursor, r.s.now())
	}); err != nil {
		zap.L().Warn("Could not save Notification source cursor", zap.Error(err))
		return
	}

	r.isDirty = false
	r.flushedAt = time.Now()
}

func (s *Server) getResourceClient(kind *notificationutils.Kind) (any, error) {
	switch kind.API {
	case ucorev1.API:
		return s.octeliumC.CoreC(), nil
	case uenterprisev1.API:
		return s.octeliumC.EnterpriseC(), nil
	case uaccessv1.API:
		return s.octeliumC.AccessC(), nil
	case uriskv1.API:
		if kind.Kind == uriskv1.KindDetection {
			return s.detectionC, nil
		}
		return s.octeliumC.RiskC(), nil
	case ucordiumv1.API:
		return s.octeliumC.CordiumC(), nil
	default:
		return nil, errors.Errorf("Unknown API: %s", kind.API)
	}
}

func (s *Server) openWatch(ctx context.Context,
	kind *notificationutils.Kind, opts *rmetav1.WatchOptions) (grpc.ClientStream, error) {
	client, err := s.getResourceClient(kind)
	if err != nil {
		return nil, err
	}

	method := reflect.ValueOf(client).MethodByName(fmt.Sprintf("Watch%s", kind.Kind))
	if !method.IsValid() {
		return nil, errors.Errorf("Could not find Watch method for kind: %s", kind.Key())
	}

	res := method.Call([]reflect.Value{
		reflect.ValueOf(ctx),
		reflect.ValueOf(opts),
	})

	if len(res) != 2 {
		return nil, errors.Errorf("Invalid reflect ret len")
	}

	if res[1].Interface() != nil {
		return nil, res[1].Interface().(error)
	}

	ret, ok := res[0].Interface().(grpc.ClientStream)
	if !ok || ret == nil {
		return nil, errors.Errorf("Could not cast the watch stream of kind: %s", kind.Key())
	}

	return ret, nil
}
