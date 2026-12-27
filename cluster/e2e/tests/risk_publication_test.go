//go:build e2e

package tests

import (
	"context"
	"testing"
	"time"

	eeharness "github.com/octelium/octelium-ee/cluster/e2e/harness"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func testRiskUserAndSessionPolicy(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	svc := h.NewPublicService(t, "default")
	policies := eeharness.ServicePolicy("payroll", svc)
	policies[0].Spec.Rules = append(policies[0].Spec.Rules,
		harness.MatchRule("session-risk", -2, corev1.Policy_Spec_Rule_DENY,
			`has(ctx.session.status.risk) && ctx.session.status.risk.score >= 51`),
		harness.MatchRule("user-risk", -2, corev1.Policy_Spec_Rule_DENY,
			`has(ctx.user.status.risk) && ctx.user.status.risk.level == "CRITICAL"`))
	usr := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{InlinePolicies: policies})
	user := umetav1.GetObjectReference(usr)
	token, session := h.session(t, usr)
	otherToken, other := h.session(t, usr)
	require.NotEqual(t, session.Uid, other.Uid)
	first := h.ServiceClient(svc, token)
	second := h.ServiceClient(svc, otherToken)
	h.WaitAllowed(t, first)
	h.WaitAllowed(t, second)

	medium := h.manual(t, session, riskv1.Severity_MEDIUM, 50, eeharness.Minutes(30))
	require.Equal(t, riskv1.Detection_Status_Triage_VERDICT_UNSET, medium.Status.Triage.Verdict)
	state := h.published(t, session, 50, corev1.RiskState_MEDIUM)
	assert.WithinDuration(t, medium.Status.ExpiresAt.AsTime(), state.ExpiresAt.AsTime(), time.Second)
	h.WaitAllowed(t, first)

	high := h.manual(t, session, riskv1.Severity_HIGH, 51, nil)
	require.Equal(t, riskv1.Detection_Status_Triage_TRUE_POSITIVE, high.Status.Triage.Verdict)
	risk := h.entity(t, session, 51, corev1.RiskState_HIGH)
	require.Equal(t, user.Uid, risk.UserRef.Uid)
	require.Nil(t, risk.ExpiresAt)
	require.Nil(t, risk.ScoreExpiresAt)
	require.Len(t, risk.Contributions, 2)
	assert.Equal(t, high.Metadata.Uid, risk.Contributions[0].DetectionRef.Uid)
	assert.Zero(t, risk.Contributions[1].Points)
	h.published(t, session, 51, corev1.RiskState_HIGH)
	h.WaitDenied(t, first)
	h.WaitAllowed(t, second)
	h.clear(t, user)
	h.clear(t, other)

	critical := h.manual(t, user, riskv1.Severity_CRITICAL, 76, nil)
	h.published(t, user, 76, corev1.RiskState_CRITICAL)
	h.WaitDenied(t, second)
	list, err := h.visibility.ListEntityRisk(t.Context(), &vriskv1.ListEntityRiskOptions{UserRef: user})
	require.Nil(t, err)
	require.Len(t, list.Items, 2)
	assert.Equal(t, user.Uid, list.Items[0].EntityRef.Uid)
	assert.Equal(t, session.Uid, list.Items[1].EntityRef.Uid)
	usr, err = h.CoreC().GetUser(t.Context(), &metav1.GetOptions{Uid: user.Uid})
	require.Nil(t, err)
	require.NotNil(t, usr.Status.Risk)
	usr.Metadata.DisplayName = "Payroll integration"
	usr.Status.Risk = nil
	updated := h.UpdateUser(t, usr)
	require.Equal(t, uint32(76), updated.Status.Risk.GetScore())
	h.closeDetections(t, critical)
	h.clear(t, user)
	h.WaitAllowed(t, second)
	h.WaitDenied(t, first)

	h.closeDetections(t, high)
	h.published(t, session, 50, corev1.RiskState_MEDIUM)
	h.WaitAllowed(t, first)
	h.closeDetections(t, medium)
	h.clear(t, session)
}

func testRiskPublisherRecovery(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	usr := h.CreateWorkloadUser(t, nil)
	user := umetav1.GetObjectReference(usr)
	_, session := h.session(t, usr)
	first := h.manual(t, user, riskv1.Severity_LOW, 25, eeharness.Minutes(20))
	h.published(t, user, 25, corev1.RiskState_LOW)
	restore := h.StopEnterprise(t, "nocturne")
	h.closeDetections(t, first)
	second := h.manual(t, session, riskv1.Severity_MEDIUM, 26, nil)
	h.entity(t, user, 0, corev1.RiskState_LEVEL_UNSET)
	h.entity(t, session, 26, corev1.RiskState_MEDIUM)
	h.published(t, user, 25, corev1.RiskState_LOW)
	h.published(t, session, 0, corev1.RiskState_LEVEL_UNSET)
	restore()
	h.clear(t, user)
	h.published(t, session, 26, corev1.RiskState_MEDIUM)

	cfg := h.config(t)
	cfg.Spec.Publication = &riskv1.ClusterConfig_Spec_Publication{IsDisabled: true}
	disabled := h.updateConfig(t, cfg)
	h.published(t, session, 0, corev1.RiskState_LEVEL_UNSET)
	h.entity(t, session, 26, corev1.RiskState_MEDIUM)
	third := h.manual(t, user, riskv1.Severity_HIGH, 75, nil)
	_, err := h.risk.UpdateClusterConfig(t.Context(), cfg)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	disabled.Spec.Publication.IsDisabled = false
	h.updateConfig(t, disabled)
	h.published(t, session, 26, corev1.RiskState_MEDIUM)
	h.published(t, user, 75, corev1.RiskState_HIGH)
	h.closeDetections(t, second, third)
	h.clear(t, user)
	h.clear(t, session)
}

func testRiskUserReplacement(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	usr := h.CreateWorkloadUser(t, nil)
	original := umetav1.GetObjectReference(usr)
	det := h.manual(t, original, riskv1.Severity_CRITICAL, 100, nil)
	h.published(t, original, 100, corev1.RiskState_CRITICAL)
	_, err := h.CoreC().DeleteUser(t.Context(), &metav1.DeleteOptions{Uid: original.Uid})
	require.Nil(t, err)
	replacement := h.CreateUser(t, &corev1.User{Metadata: &metav1.Metadata{Name: original.Name},
		Spec: &corev1.User_Spec{Type: corev1.User_Spec_WORKLOAD}})
	ref := umetav1.GetObjectReference(replacement)
	require.NotEqual(t, original.Uid, ref.Uid)
	_, err = h.risk.GetEntityRisk(t.Context(), &riskv1.GetEntityRiskRequest{EntityRef: original})
	require.True(t, grpcerr.IsNotFound(err), "%+v", err)
	require.Equal(t, original.Uid, h.detection(t, det).Status.EntityRef.Uid)
	h.clear(t, ref)
	next := h.manual(t, ref, riskv1.Severity_LOW, 1, nil)
	risk := h.entity(t, ref, 1, corev1.RiskState_LOW)
	require.Len(t, risk.Contributions, 1)
	require.Equal(t, next.Metadata.Uid, risk.Contributions[0].DetectionRef.Uid)
	h.published(t, ref, 1, corev1.RiskState_LOW)
	h.closeDetections(t, next)
	h.clear(t, ref)
	h.closeDetections(t, det)
}

func (h *riskCluster) waitRetired(t *testing.T, det *riskv1.Detection, reason riskv1.Detection_Status_Retirement_Reason) {
	t.Helper()
	h.Eventually(t, "the Detection to be retired", eeharness.SyncBudget, func(ctx context.Context) error {
		cur, err := h.risk.GetDetection(ctx, &metav1.GetOptions{Uid: det.Metadata.Uid})
		if err != nil {
			return err
		}
		if cur.Status.State != riskv1.Detection_Status_RETIRED || cur.Status.Retirement.GetReason() != reason || cur.Status.Score != 0 {
			return errors.Errorf("got state %s, retirement %v and score %d", cur.Status.State, cur.Status.Retirement, cur.Status.Score)
		}
		return nil
	})
}
