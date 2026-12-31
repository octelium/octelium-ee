// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package requests

import (
	"context"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/accesscmd"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/cluster/common/metrics"
)

const activationOverdueAfter = 10 * time.Minute

type trackedRequest struct {
	stateAt    time.Time
	isPending  bool
	activateAt time.Time
}

func (c *Controller) ObserveMetrics() {
	metricsee.AccessRequestPendingCount.Observe(func(observe metrics.ObserveFn[int64]) {
		pending, _ := c.countRequests(time.Now())
		observe(pending)
	})

	metricsee.AccessRequestGrantOverdueCount.Observe(func(observe metrics.ObserveFn[int64]) {
		_, overdue := c.countRequests(time.Now())
		observe(overdue, metricsee.AttrAccessRequestPhase.String(metricsee.AccessRequestPhaseActivate))
	})
}

func (c *Controller) countRequests(now time.Time) (int64, int64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var pending, overdue int64
	for _, itm := range c.requests {
		if itm.isPending {
			pending++
		}
		if !itm.activateAt.IsZero() && now.Sub(itm.activateAt) > activationOverdueAfter {
			overdue++
		}
	}

	return pending, overdue
}

func (c *Controller) trackRequest(ctx context.Context, itm *accessv1.Request) {
	state := itm.GetStatus().GetState()
	if state == nil {
		return
	}

	next := trackedRequest{
		stateAt:   state.CreatedAt.AsTime(),
		isPending: accesscmd.IsPending(itm),
	}
	if accesscmd.IsApproved(itm) && itm.Status.AccessStartsAt != nil &&
		itm.Status.Grant.GetState() != accessv1.Request_Status_Grant_ACTIVE {
		next.activateAt = itm.Status.AccessStartsAt.AsTime()
	}

	c.mu.Lock()
	prev, ok := c.requests[itm.Metadata.Uid]
	c.requests[itm.Metadata.Uid] = next
	c.mu.Unlock()

	if ok && next.stateAt.Equal(prev.stateAt) || !ok && next.stateAt.Before(c.startedAt) {
		return
	}

	statusAttr := metricsee.AttrAccessRequestStatus.String(state.Status.String())
	if state.Reason == accessv1.Request_Status_State_REASON_UNSET {
		metricsee.AccessRequestTransitions.Add(ctx, 1, statusAttr)
		return
	}

	metricsee.AccessRequestTransitions.Add(ctx, 1, statusAttr, metrics.AttrReason.String(state.Reason.String()))
}

func (c *Controller) untrackRequest(itm *accessv1.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.requests, itm.Metadata.Uid)
}
