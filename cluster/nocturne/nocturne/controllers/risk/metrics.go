// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package risk

import (
	"context"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/common/metrics"
)

const actionOverdueAfter = 3 * actionSweepInterval

type trackedAction struct {
	state riskv1.ResponseAction_Status_State
	phase string
	dueAt time.Time
}

func (c *ActionController) observeMetrics() {
	metricsee.RiskActionOverdueCount.Observe(func(observe metrics.ObserveFn[int64]) {
		counts := c.countOverdueActions(time.Now())

		for _, phase := range []string{
			metricsee.RiskActionPhaseApply,
			metricsee.RiskActionPhaseRevert,
		} {
			observe(counts[phase], metricsee.AttrRiskActionPhase.String(phase))
		}
	})
}

func (c *ActionController) countOverdueActions(now time.Time) map[string]int64 {
	c.trackMu.Lock()
	defer c.trackMu.Unlock()

	ret := map[string]int64{}
	for _, itm := range c.actions {
		if !itm.dueAt.IsZero() && now.Sub(itm.dueAt) > actionOverdueAfter {
			ret[itm.phase]++
		}
	}

	return ret
}

func (c *ActionController) trackAction(ctx context.Context, itm *riskv1.ResponseAction) {
	state := itm.Status.GetState()
	if state == riskv1.ResponseAction_Status_STATE_UNSET || state == riskv1.ResponseAction_Status_SIMULATED {
		return
	}

	updatedAt := getUpdatedAt(itm)

	next := trackedAction{state: state}
	switch state {
	case riskv1.ResponseAction_Status_APPROVED, riskv1.ResponseAction_Status_APPLYING:
		next.phase = metricsee.RiskActionPhaseApply
		next.dueAt = updatedAt
	case riskv1.ResponseAction_Status_REVERTING:
		next.phase = metricsee.RiskActionPhaseRevert
		next.dueAt = updatedAt
	case riskv1.ResponseAction_Status_APPLIED:
		if itm.Status.ExpiresAt != nil {
			next.phase = metricsee.RiskActionPhaseRevert
			next.dueAt = itm.Status.ExpiresAt.AsTime()
		}
	}

	c.trackMu.Lock()
	prev, ok := c.actions[itm.Metadata.Uid]
	isSame := ok && prev.state == state
	if !isSame {
		c.actions[itm.Metadata.Uid] = next
	}
	c.trackMu.Unlock()

	if isSame || !ok && updatedAt.Before(c.startedAt) {
		return
	}

	metricsee.RiskActionTransitions.Add(ctx, 1,
		metricsee.AttrRiskActionEffect.String(getEffectType(itm.Spec.Effect).String()),
		metricsee.AttrRiskActionState.String(state.String()))
}

func (c *ActionController) untrackAction(itm *riskv1.ResponseAction) {
	c.trackMu.Lock()
	defer c.trackMu.Unlock()

	delete(c.actions, itm.Metadata.Uid)
}

func getEffectType(effect *riskv1.ResponseAction_Spec_Effect) vriskv1.EffectType {
	switch effect.GetType().(type) {
	case *riskv1.ResponseAction_Spec_Effect_RestrictAccess_:
		return vriskv1.EffectType_RESTRICT_ACCESS
	case *riskv1.ResponseAction_Spec_Effect_RevokeSessions_:
		return vriskv1.EffectType_REVOKE_SESSIONS
	case *riskv1.ResponseAction_Spec_Effect_RequireStepUp_:
		return vriskv1.EffectType_REQUIRE_STEP_UP
	default:
		return vriskv1.EffectType_EFFECT_TYPE_UNSET
	}
}
