// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package requests

import (
	"testing"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
)

func getTransitionCount(m *metricstest.Reader, status, reason string) int {
	return int(m.GetValue(metricsee.AccessRequestTransitions.Definition,
		metricsee.AttrAccessRequestStatus.String(status), metrics.AttrReason.String(reason)))
}

func TestRequestMetrics(t *testing.T) {
	ctx, ctrl, octeliumC := newControllerTest(t)
	m := metricstest.New(t)
	ctrl.ObserveMetrics()
	assert.Equal(t, float64(0), m.GetValue(metricsee.AccessRequestPendingCount.Definition))

	catalog := createCatalog(t, ctx, octeliumC, nil)
	policy := createPolicy(t, ctx, octeliumC, false, &accessv1.Policy_Spec_Rule{
		Name:      utilrand.GetRandomStringCanonical(6),
		Effect:    accessv1.Policy_Spec_Rule_REVIEW,
		Condition: matchAny(),
		Action:    reviewAction(anyStep(userReviewer(createUserRef(t, ctx, octeliumC)))),
	})

	newRequest := func(createdAt time.Time) *accessv1.Request {
		req := baseRequest(createUserRef(t, ctx, octeliumC), catalog)
		req.Status.State = &accessv1.Request_Status_State{
			CreatedAt: pbutils.Timestamp(createdAt),
			Status:    accessv1.Request_Status_State_PENDING,
			Reason:    accessv1.Request_Status_State_SUBMITTED,
		}
		return createRequest(t, ctx, octeliumC, req)
	}

	old := newRequest(ctrl.startedAt.Add(-time.Minute))
	assert.Nil(t, ctrl.OnAdd(ctx, old))
	assert.Equal(t, 0, getTransitionCount(m, "PENDING", "SUBMITTED"))
	assert.Equal(t, float64(1), m.GetValue(metricsee.AccessRequestPendingCount.Definition))

	reviewed := newRequest(time.Now())
	assert.Nil(t, ctrl.OnAdd(ctx, reviewed))
	assert.True(t, grpcerr.IsResourceChanged(ctrl.OnAdd(ctx, reviewed)))
	assert.Equal(t, 1, getTransitionCount(m, "PENDING", "SUBMITTED"))

	next := converge(t, ctx, ctrl, octeliumC, reviewed.Metadata.Uid)
	assert.Equal(t, 1, getTransitionCount(m, "PENDING", "AWAITING_REVIEW"))
	assert.Nil(t, ctrl.OnUpdate(ctx, next, reviewed))
	assert.Equal(t, 1, getTransitionCount(m, "PENDING", "AWAITING_REVIEW"))
	assert.Equal(t, float64(2), m.GetValue(metricsee.AccessRequestPendingCount.Definition))

	assert.Nil(t, ctrl.OnDelete(ctx, old))
	assert.Nil(t, ctrl.OnDelete(ctx, next))
	assert.Equal(t, float64(0), m.GetValue(metricsee.AccessRequestPendingCount.Definition))

	policy.Spec.Rules[0].Effect = accessv1.Policy_Spec_Rule_AUTO_APPROVE
	policy.Spec.Rules[0].Action = nil
	_, err := octeliumC.AccessC().UpdatePolicy(ctx, policy)
	assert.Nil(t, err)

	approved := newRequest(time.Now())
	next = converge(t, ctx, ctrl, octeliumC, approved.Metadata.Uid)
	assert.Equal(t, accessv1.Request_Status_Grant_ACTIVE, next.Status.Grant.State)
	assert.Equal(t, 2, getTransitionCount(m, "PENDING", "SUBMITTED"))
	assert.Equal(t, 1, getTransitionCount(m, "APPROVED", "AUTO_APPROVED"))
	assert.Equal(t, float64(0), m.GetValue(metricsee.AccessRequestPendingCount.Definition))
}

func TestRequestOverdueActivationMetrics(t *testing.T) {
	ctx, ctrl, _ := newControllerTest(t)
	m := metricstest.New(t)
	ctrl.ObserveMetrics()

	getOverdue := func() float64 {
		return m.GetValue(metricsee.AccessRequestGrantOverdueCount.Definition,
			metricsee.AttrAccessRequestPhase.String(metricsee.AccessRequestPhaseActivate))
	}
	assert.Equal(t, float64(0), getOverdue())
	assert.Len(t, m.ListPoints(metricsee.AccessRequestGrantOverdueCount.Definition), 1)

	req := baseRequest(objRef("User"), nil)
	req.Metadata.Uid = utilrand.GetRandomStringCanonical(16)
	req.Status.State = &accessv1.Request_Status_State{
		CreatedAt: pbutils.Now(),
		Status:    accessv1.Request_Status_State_APPROVED,
	}
	req.Status.Grant = &accessv1.Request_Status_Grant{State: accessv1.Request_Status_Grant_PROVISIONING}

	for _, tc := range []struct {
		startsAt time.Time
		expected float64
	}{
		{startsAt: time.Now().Add(time.Hour)},
		{startsAt: time.Now().Add(-activationOverdueAfter + time.Minute)},
		{startsAt: time.Now().Add(-activationOverdueAfter - time.Minute), expected: 1},
	} {
		req.Status.AccessStartsAt = pbutils.Timestamp(tc.startsAt)
		ctrl.trackRequest(ctx, req)
		assert.Equal(t, tc.expected, getOverdue())
	}

	req.Status.Grant.State = accessv1.Request_Status_Grant_ACTIVE
	ctrl.trackRequest(ctx, req)
	assert.Equal(t, float64(0), getOverdue())
}
