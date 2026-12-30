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
	"time"

	"github.com/octelium/octelium/apis/main/enterprisev1"
	"go.uber.org/zap"
)

const (
	cleanupInterval = 10 * time.Minute
	retention       = 7 * 24 * time.Hour
)

func (s *Server) runCleanup(ctx context.Context) {
	runLoop(ctx, cleanupInterval, func(ctx context.Context) {
		if err := s.cleanup(ctx); err != nil && ctx.Err() == nil {
			zap.L().Warn("Could not clean up Notification deliveries", zap.Error(err))
		}
	})
}

func (s *Server) cleanup(ctx context.Context) error {
	now := s.now()
	notifications := s.getNotifications()

	uids := make([]string, 0, len(notifications))
	for _, n := range notifications {
		uids = append(uids, n.uid())
	}

	cancelled := int64(0)

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		for _, n := range notifications {
			if s.isActive(n) && !n.isSuspended() {
				continue
			}
			count, err := expirePendingDeliveries(ctx, tx, n.uid(), now.Add(-n.getRetryWindow()), now)
			if err != nil {
				return err
			}
			cancelled += count
		}

		count, err := cancelOrphanDeliveries(ctx, tx, uids, now)
		if err != nil {
			return err
		}
		cancelled += count

		if err := deleteOrphanNotificationStates(ctx, tx, uids); err != nil {
			return err
		}

		return deleteOldDeliveries(ctx, tx, now.Add(-retention))
	}); err != nil {
		return err
	}

	addDeliveries(ctx, enterprisev1.NotificationDelivery_CANCELLED, cancelled)

	return nil
}
