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
	"net/netip"
	"slices"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/watchers"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"go.uber.org/zap"
)

const (
	resyncInterval        = 1 * time.Minute
	listPageSize          = 20
	defaultTimeout        = 15 * time.Second
	defaultMaxAttempts    = 10
	defaultMaxConcurrency = 4
	failingThreshold      = 5
	suspendAfter          = 72 * time.Hour
	setStatusMaxAttempts  = 3
)

type notification struct {
	n      *enterprisev1.Notification
	filter *compiledFilter
	kinds  map[string]struct{}
}

type clusterConfig struct {
	isDisabled bool
	domain     string
	allowed    []netip.Prefix
	blocked    []netip.Prefix
}

func newNotification(n *enterprisev1.Notification) *notification {
	ret := &notification{
		n:      n,
		filter: compileFilter(n.GetSpec().GetFilter()),
	}
	ret.kinds = ret.filter.getKinds()

	return ret
}

func (n *notification) uid() string {
	return n.n.Metadata.Uid
}

func (n *notification) isEnabled() bool {
	return !n.n.GetSpec().GetIsDisabled()
}

func (n *notification) isSuspended() bool {
	return n.n.GetStatus().GetState() == enterprisev1.Notification_Status_SUSPENDED
}

func (n *notification) hasKind(key string) bool {
	if n.kinds == nil {
		return true
	}

	_, ok := n.kinds[key]
	return ok
}

func (n *notification) getTimeout() time.Duration {
	if d := n.n.GetSpec().GetDelivery().GetTimeout(); d != nil {
		if ret := umetav1.ToDuration(d).ToGo(); ret > 0 {
			return ret
		}
	}

	return defaultTimeout
}

func (n *notification) getMaxAttempts() uint32 {
	if ret := n.n.GetSpec().GetDelivery().GetRetry().GetMaxAttempts(); ret > 0 {
		return min(ret, uint32(len(retrySchedule)+1))
	}

	return defaultMaxAttempts
}

func (n *notification) getMaxConcurrency() int {
	if ret := n.n.GetSpec().GetDelivery().GetMaxConcurrentRequests(); ret > 0 {
		return int(ret)
	}

	return defaultMaxConcurrency
}

func (n *notification) getRetryWindow() time.Duration {
	var ret time.Duration
	for i := range int(n.getMaxAttempts()) - 1 {
		ret += retrySchedule[i]
	}

	return ret + ret/10 + time.Minute
}

func (s *Server) getNotification(uid string) *notification {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.notifications[uid]
}

func (s *Server) getNotifications() []*notification {
	s.mu.RLock()
	defer s.mu.RUnlock()

	ret := make([]*notification, 0, len(s.notifications))
	for _, n := range s.notifications {
		ret = append(ret, n)
	}

	return ret
}

func (s *Server) getClusterConfig() *clusterConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.cfg
}

func (s *Server) isActive(n *notification) bool {
	return n != nil && n.isEnabled() && !s.getClusterConfig().isDisabled
}

func (s *Server) setNotification(n *enterprisev1.Notification) {
	s.mu.Lock()
	cur, ok := s.notifications[n.Metadata.Uid]
	if ok && cur.n.Metadata.ResourceVersion == n.Metadata.ResourceVersion {
		s.mu.Unlock()
		return
	}
	s.notifications[n.Metadata.Uid] = newNotification(n)
	s.mu.Unlock()

	s.secrets.reset()
	s.clients.delete(n.Metadata.Uid)
	s.sources.trigger()
	s.triggerDispatch()
}

func (s *Server) deleteNotification(ctx context.Context, uid string) {
	s.mu.Lock()
	_, ok := s.notifications[uid]
	delete(s.notifications, uid)
	delete(s.filterErrors, uid)
	s.mu.Unlock()

	if !ok {
		return
	}

	s.clients.delete(uid)
	s.sources.trigger()

	var cancelled int64

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		var err error
		cancelled, err = cancelPendingDeliveries(ctx, tx, uid, s.now())
		if err != nil {
			return err
		}
		return deleteNotificationState(ctx, tx, uid)
	}); err != nil {
		zap.L().Warn("Could not cancel the deliveries of a deleted Notification", zap.String("uid", uid), zap.Error(err))
		return
	}

	addDeliveries(ctx, enterprisev1.NotificationDelivery_CANCELLED, cancelled)
}

func (s *Server) listNotifications(ctx context.Context) ([]*enterprisev1.Notification, error) {
	var ret []*enterprisev1.Notification

	for page := uint32(0); ; page++ {
		itemList, err := s.octeliumC.EnterpriseC().ListNotification(ctx, &rmetav1.ListOptions{
			Paginate:     true,
			Page:         page,
			ItemsPerPage: listPageSize,
		})
		if err != nil {
			if page > 0 && grpcerr.IsNotFound(err) {
				return ret, nil
			}
			return nil, err
		}

		ret = append(ret, itemList.Items...)

		if !itemList.ListResponseMeta.GetHasMore() {
			return ret, nil
		}
	}
}

func (s *Server) loadNotifications(ctx context.Context) error {
	items, err := s.listNotifications(ctx)
	if err != nil {
		return err
	}

	uids := make(map[string]struct{}, len(items))
	for _, item := range items {
		uids[item.Metadata.Uid] = struct{}{}

		if cur := s.getNotification(item.Metadata.Uid); cur != nil &&
			cur.n.Metadata.ResourceVersion != item.Metadata.ResourceVersion {
			item, err = s.octeliumC.EnterpriseC().GetNotification(ctx, &rmetav1.GetOptions{Uid: item.Metadata.Uid})
			if err != nil {
				if grpcerr.IsNotFound(err) {
					s.deleteNotification(ctx, cur.uid())
					continue
				}
				return err
			}
		}

		s.setNotification(item)
	}

	for _, n := range s.getNotifications() {
		if _, ok := uids[n.uid()]; ok {
			continue
		}

		_, err := s.octeliumC.EnterpriseC().GetNotification(ctx, &rmetav1.GetOptions{Uid: n.uid()})
		if err == nil {
			continue
		}

		if !grpcerr.IsNotFound(err) {
			return err
		}

		s.deleteNotification(ctx, n.uid())
	}

	return nil
}

func (s *Server) runNotificationWatcher(ctx context.Context) {
	if err := watchers.NewEnterpriseV1(s.octeliumC).Notification(ctx, nil,
		func(ctx context.Context, item *enterprisev1.Notification) error {
			s.setNotification(item)
			return nil
		},
		func(ctx context.Context, new, old *enterprisev1.Notification) error {
			s.setNotification(new)
			return nil
		},
		func(ctx context.Context, item *enterprisev1.Notification) error {
			s.deleteNotification(ctx, item.Metadata.Uid)
			return nil
		}); err != nil {
		zap.L().Warn("Could not run the Notification watcher", zap.Error(err))
	}

	runLoop(ctx, resyncInterval, func(ctx context.Context) {
		if err := s.loadNotifications(ctx); err != nil && ctx.Err() == nil {
			zap.L().Warn("Could not resync Notifications", zap.Error(err))
		}
	})
}

func (s *Server) loadClusterConfig(ctx context.Context) error {
	cc, err := s.octeliumC.EnterpriseC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return err
	}

	coreCC, err := s.octeliumC.CoreC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return err
	}

	s.setClusterConfig(cc, coreCC)

	return nil
}

func (s *Server) setClusterConfig(cc *enterprisev1.ClusterConfig, coreCC *corev1.ClusterConfig) {
	cfg := &clusterConfig{
		isDisabled: cc.GetSpec().GetNotification().GetIsDisabled(),
		domain:     coreCC.GetStatus().GetDomain(),
	}

	for _, arg := range cc.GetSpec().GetNotification().GetAllowedPrivateNetworks() {
		prefix, err := netip.ParsePrefix(arg)
		if err != nil {
			zap.L().Warn("Invalid allowedPrivateNetworks entry", zap.String("cidr", arg))
			continue
		}
		cfg.allowed = append(cfg.allowed, prefix.Masked())
	}

	if network := coreCC.GetStatus().GetNetwork().GetClusterNetwork(); network != nil {
		for _, arg := range []string{network.V4, network.V6} {
			if prefix, err := netip.ParsePrefix(arg); err == nil {
				cfg.blocked = append(cfg.blocked, prefix.Masked())
			}
		}
	}

	s.mu.Lock()
	changed := cfg.isDisabled != s.cfg.isDisabled || cfg.domain != s.cfg.domain ||
		!slices.Equal(cfg.allowed, s.cfg.allowed) || !slices.Equal(cfg.blocked, s.cfg.blocked)
	s.cfg = cfg
	s.mu.Unlock()

	if changed {
		s.clients.reset()
		s.sources.trigger()
		s.triggerDispatch()
	}
}

func (s *Server) runClusterConfig(ctx context.Context) {
	runLoop(ctx, resyncInterval, func(ctx context.Context) {
		if err := s.loadClusterConfig(ctx); err != nil && ctx.Err() == nil {
			zap.L().Warn("Could not load ClusterConfig", zap.Error(err))
		}
	})
}

func (s *Server) setStatus(ctx context.Context, uid string,
	state enterprisev1.Notification_Status_State, msg string, from ...enterprisev1.Notification_Status_State) error {
	var err error
	for range setStatusMaxAttempts {
		err = s.doSetStatus(ctx, uid, state, msg, from...)
		if err == nil || !grpcerr.IsResourceChanged(err) {
			return err
		}
	}

	return err
}

func (s *Server) doSetStatus(ctx context.Context, uid string,
	state enterprisev1.Notification_Status_State, msg string, from ...enterprisev1.Notification_Status_State) error {
	n, err := s.octeliumC.EnterpriseC().GetNotification(ctx, &rmetav1.GetOptions{Uid: uid})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return nil
		}
		return err
	}

	if n.Status == nil {
		n.Status = &enterprisev1.Notification_Status{}
	}

	if (len(from) > 0 && !slices.Contains(from, n.Status.State)) || n.Status.State == state {
		s.setNotification(n)
		return nil
	}

	zap.L().Info("Setting Notification state",
		zap.String("name", n.Metadata.Name),
		zap.String("from", n.Status.State.String()),
		zap.String("to", state.String()),
		zap.String("message", msg))

	n.Status.State = state
	n.Status.Message = msg
	n.Status.StateUpdatedAt = pbutils.Timestamp(s.now())

	n, err = s.octeliumC.EnterpriseC().UpdateNotification(ctx, n)
	if err != nil {
		return err
	}

	s.setNotification(n)

	return nil
}
