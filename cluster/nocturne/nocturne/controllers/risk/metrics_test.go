// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package risk

import (
	"testing"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
)

func getTransitionCount(m *metricstest.Reader, effect, state string) int {
	return int(m.GetValue(metricsee.RiskActionTransitions.Definition,
		metricsee.AttrRiskActionEffect.String(effect), metricsee.AttrRiskActionState.String(state)))
}

func getOverdueCount(m *metricstest.Reader, phase string) int {
	return int(m.GetValue(metricsee.RiskActionOverdueCount.Definition, metricsee.AttrRiskActionPhase.String(phase)))
}

func TestActionMetrics(t *testing.T) {
	e := newTstEnv(t)
	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	usrRef := umetav1.GetObjectReference(usr)

	old := e.createAction(t, newRevokeSpec(usrRef), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_PENDING_APPROVAL,
		UserRef: usrRef,
	})

	ctl := newActionController(e.octeliumC, nil)
	m := metricstest.New(t)
	ctl.observeMetrics()
	assert.Len(t, m.ListPoints(metricsee.RiskActionOverdueCount.Definition), 2)

	assert.Nil(t, ctl.OnAdd(e.ctx, old))
	assert.Equal(t, 0, getTransitionCount(m, "REVOKE_SESSIONS", "PENDING_APPROVAL"))

	simulated := e.createAction(t, newRevokeSpec(usrRef), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_SIMULATED,
		UserRef: usrRef,
	})
	assert.Nil(t, ctl.OnAdd(e.ctx, simulated))
	assert.Empty(t, m.ListPoints(metricsee.RiskActionTransitions.Definition))

	action := e.createAction(t, newRestrictSpec(usrRef), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: usrRef,
	})
	for range 2 {
		assert.Nil(t, ctl.OnAdd(e.ctx, action))
	}
	assert.Equal(t, 1, getTransitionCount(m, "RESTRICT_ACCESS", "APPROVED"))

	applied := e.reconcile(t, ctl, action, time.Now())
	for range 2 {
		assert.Nil(t, ctl.OnUpdate(e.ctx, applied, action))
	}
	assert.Equal(t, 1, getTransitionCount(m, "RESTRICT_ACCESS", "APPLIED"))
	assert.Equal(t, 0, getOverdueCount(m, metricsee.RiskActionPhaseApply))
	assert.Equal(t, 0, getOverdueCount(m, metricsee.RiskActionPhaseRevert))
}

func TestActionOverdueMetrics(t *testing.T) {
	e := newTstEnv(t)
	usrRef := umetav1.GetObjectReference(e.createUser(t, corev1.User_Spec_HUMAN))

	now := time.Now()
	recent := pbutils.Timestamp(now.Add(-actionOverdueAfter + time.Minute))
	overdue := pbutils.Timestamp(now.Add(-actionOverdueAfter - time.Minute))

	for _, tc := range []struct {
		state  riskv1.ResponseAction_Status_State
		phase  string
		hasEnd bool
	}{
		{state: riskv1.ResponseAction_Status_APPROVED, phase: metricsee.RiskActionPhaseApply},
		{state: riskv1.ResponseAction_Status_APPLYING, phase: metricsee.RiskActionPhaseApply},
		{state: riskv1.ResponseAction_Status_REVERTING, phase: metricsee.RiskActionPhaseRevert},
		{state: riskv1.ResponseAction_Status_APPLIED, phase: metricsee.RiskActionPhaseRevert, hasEnd: true},
	} {
		action := e.createAction(t, newRestrictSpec(usrRef), &riskv1.ResponseAction_Status{
			State:   tc.state,
			UserRef: usrRef,
		})

		for _, isOverdue := range []bool{false, true} {
			ctl := newActionController(e.octeliumC, nil)
			m := metricstest.New(t)
			ctl.observeMetrics()

			since := recent
			expected := 0
			if isOverdue {
				since = overdue
				expected = 1
			}
			action.Metadata.UpdatedAt = since
			if tc.hasEnd {
				action.Metadata.UpdatedAt = overdue
				action.Status.ExpiresAt = since
			}

			ctl.trackAction(e.ctx, action)
			assert.Equal(t, expected, getOverdueCount(m, tc.phase), "%s", tc.state)

			ctl.untrackAction(action)
			assert.Equal(t, 0, getOverdueCount(m, tc.phase), "%s", tc.state)
		}
	}
}
