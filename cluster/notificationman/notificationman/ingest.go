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
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"go.uber.org/zap"
)

const (
	maxBacklog           = 10000
	backlogRefreshPeriod = 10 * time.Second
)

func newDeliveryID() string {
	return "msg_" + uuid.Must(uuid.NewV7()).String()
}

func newDelivery(uid string, info *eventInfo, payload []byte, isTest bool, now time.Time) *delivery {
	return &delivery{
		id:              newDeliveryID(),
		notificationUID: uid,
		eventID:         info.id,
		eventType:       info.typ,
		eventSubject:    info.subject,
		eventTime:       info.time,
		isTest:          isTest,
		state:           enterprisev1.NotificationDelivery_PENDING,
		payload:         payload,
		nextAttemptAt:   now,
		createdAt:       now,
		updatedAt:       now,
	}
}

func (s *Server) processEvent(ctx context.Context, r *sourceReader, ev *rmetav1.WatchEvent) error {
	if ev.Event == nil {
		r.setCursor(ev.Id)
		return nil
	}

	var targets []*notification
	for _, n := range s.getNotifications() {
		if s.isActive(n) && n.hasKind(r.kind.Key()) {
			targets = append(targets, n)
		}
	}

	if len(targets) == 0 {
		r.setCursor(ev.Id)
		return nil
	}

	rev, err := s.newResourceEvent(ctx, r.kind, ev.Event)
	if err != nil {
		zap.L().Warn("Could not build Notification event. Skipping it",
			zap.String("kind", r.kind.Key()), zap.String("id", ev.Id), zap.Error(err))
		addDrops(ctx, metricsee.NotificationDropReasonInvalidEvent, len(targets))
		r.setCursor(ev.Id)
		return nil
	}

	if rev == nil {
		r.setCursor(ev.Id)
		return nil
	}

	in := &filterInput{event: rev}

	var matched []*notification
	for _, n := range targets {
		isMatched, err := s.matchFilter(ctx, n, in)
		if err != nil {
			s.addFilterError(n.uid())
			zap.L().Debug("Could not evaluate Notification filter",
				zap.String("notification", n.n.Metadata.Name), zap.Error(err))
			continue
		}

		if isMatched {
			matched = append(matched, n)
		}
	}

	if len(matched) == 0 {
		r.setCursor(ev.Id)
		return nil
	}

	now := s.now()
	deliveries := make(map[string]*delivery, len(matched))
	for _, n := range matched {
		if n.isSuspended() || s.isBacklogFull(n.uid()) {
			continue
		}

		d, err := s.newResourceDelivery(ctx, n, in, now)
		if err != nil {
			return err
		}

		if d.err != "" {
			zap.L().Debug("Could not evaluate Notification payload",
				zap.String("notification", n.n.Metadata.Name), zap.String("err", d.err))
		}

		deliveries[n.uid()] = d
	}

	var inserted []string
	drops := make(map[string]int)
	failed := int64(0)

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		inserted = nil

		for _, n := range matched {
			d, ok := deliveries[n.uid()]
			if !ok {
				reason := enterprisev1.NotificationEvent_EventsDroppedData_QUEUE_FULL
				if n.isSuspended() {
					reason = enterprisev1.NotificationEvent_EventsDroppedData_SUSPENDED
				}

				st, err := getNotificationState(ctx, tx, n.uid())
				if err != nil {
					return err
				}

				if st.droppedCount > 0 && st.droppedReason != reason {
					if err := s.insertStateEventsDropped(ctx, tx, n, st, now); err != nil {
						return err
					}
				}

				st.addDropped(reason, rev.time)
				if err := saveNotificationState(ctx, tx, st); err != nil {
					return err
				}
				drops[reason.String()]++
				continue
			}

			isInserted, err := insertDelivery(ctx, tx, d)
			if err != nil {
				return err
			}
			if isInserted && d.state == enterprisev1.NotificationDelivery_PENDING {
				inserted = append(inserted, n.uid())
			}
			if isInserted && d.state == enterprisev1.NotificationDelivery_FAILED {
				failed++
			}
		}

		if ev.Id != "" {
			return setCursor(ctx, tx, r.kind.Key(), ev.Id, now)
		}

		return nil
	}); err != nil {
		return err
	}

	for reason, count := range drops {
		addDrops(ctx, reason, count)
	}
	addDeliveries(ctx, enterprisev1.NotificationDelivery_FAILED, failed)

	if ev.Id != "" {
		r.cursor = ev.Id
		r.isDirty = false
		r.flushedAt = time.Now()
	}

	if len(inserted) > 0 {
		s.mu.Lock()
		for _, uid := range inserted {
			s.backlog[uid]++
		}
		s.mu.Unlock()

		s.triggerDispatch()
	}

	return nil
}

func (s *Server) addFilterError(uid string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.filterErrors[uid]++
}

func (s *Server) getFilterErrors(uid string) uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.filterErrors[uid]
}

func (s *Server) isBacklogFull(uid string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.backlog[uid] >= maxBacklog
}

func (s *Server) refreshBacklog(ctx context.Context) error {
	counts, err := countPendingDeliveries(ctx, s.db)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.backlog = maps.Clone(counts)
	s.mu.Unlock()

	for _, n := range s.getNotifications() {
		if counts[n.uid()] >= maxBacklog/2 || n.isSuspended() || !s.isActive(n) {
			continue
		}

		if err := s.flushDropped(ctx, n,
			enterprisev1.NotificationEvent_EventsDroppedData_QUEUE_FULL,
			enterprisev1.NotificationEvent_EventsDroppedData_SUSPENDED); err != nil {
			return err
		}
	}

	return nil
}

func (s *Server) runBacklog(ctx context.Context) {
	runLoop(ctx, backlogRefreshPeriod, func(ctx context.Context) {
		if err := s.refreshBacklog(ctx); err != nil && ctx.Err() == nil {
			zap.L().Warn("Could not refresh Notification backlogs", zap.Error(err))
		}
	})
}

func (s *Server) flushDropped(ctx context.Context, n *notification,
	reasons ...enterprisev1.NotificationEvent_EventsDroppedData_Reason) error {
	now := s.now()
	isInserted := false

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		isInserted = false

		st, err := getNotificationState(ctx, tx, n.uid())
		if err != nil {
			return err
		}

		if st.droppedCount == 0 {
			return nil
		}

		if len(reasons) > 0 && !slices.Contains(reasons, st.droppedReason) {
			return nil
		}

		if err := s.insertStateEventsDropped(ctx, tx, n, st, now); err != nil {
			return err
		}

		isInserted = true

		return saveNotificationState(ctx, tx, st)
	}); err != nil {
		return err
	}

	if isInserted {
		s.triggerDispatch()
	}

	return nil
}

func (s *Server) insertStateEventsDropped(ctx context.Context, tx *sql.Tx,
	n *notification, st *notificationState, now time.Time) error {
	if err := s.insertEventsDropped(ctx, tx, n, &enterprisev1.NotificationEvent_EventsDroppedData{
		Reason:  st.droppedReason,
		Count:   st.droppedCount,
		FirstAt: pbutils.Timestamp(st.droppedFirstAt),
		LastAt:  pbutils.Timestamp(st.droppedLastAt),
	}, now); err != nil {
		return err
	}

	st.totalDropped += st.droppedCount
	st.resetDropped()

	return nil
}

func (s *Server) insertEventsDropped(ctx context.Context, tx *sql.Tx, n *notification,
	data *enterprisev1.NotificationEvent_EventsDroppedData, now time.Time) error {
	data.NotificationRef = getNotificationRef(n.n)

	info := newSystemEventInfo(n.n, notificationutils.ActionEventsDropped, now)
	payload, err := getEventsDroppedPayload(info, getSource(s.getClusterConfig().domain), data)
	if err != nil {
		return err
	}

	d, err := s.newSystemDelivery(ctx, n, info, payload, false, now)
	if err != nil {
		return err
	}

	_, err = insertDelivery(ctx, tx, d)
	return err
}
