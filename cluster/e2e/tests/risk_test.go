//go:build e2e

package tests

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	eeharness "github.com/octelium/octelium-ee/cluster/e2e/harness"
	eesuite "github.com/octelium/octelium-ee/cluster/e2e/suite"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/octelium/octelium/cluster/e2e/suite"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestE2ERisk(t *testing.T) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(eesuite.EnvSuite))) {
	case "", eesuite.SuiteEnterprise, eesuite.SuiteAll:
	default:
		t.Skipf("The enterprise suite is not selected by %s", eesuite.EnvSuite)
	}
	suite.Run(t, []suite.Phase{
		{Name: "UserAndSessionPolicy", Run: testRiskUserAndSessionPolicy},
		{Name: "TriageAndAudit", Run: testRiskTriageAndAudit},
		{Name: "ConcurrentTriage", Run: testRiskConcurrentTriage},
		{Name: "PublisherRecovery", Run: testRiskPublisherRecovery},
		{Name: "UserReplacement", Run: testRiskUserReplacement},
		{Name: "AccessSignals", Run: testRiskAccessSignals},
		{Name: "GroupMembership", Run: testRiskGroupMembership},
		{Name: "AuthenticationSequence", Run: testRiskAuthenticationSequence},
		{Name: "RevokedCredential", Run: testRiskRevokedCredential},
		{Name: "DecayAndConfirmation", Run: testRiskDecayAndConfirmation},
		{Name: "AuditRule", Run: testRiskAuditRule},
		{Name: "RestrictionLifecycle", Run: testRiskRestrictionLifecycle},
		{Name: "RestrictionExpiry", Run: testRiskRestrictionExpiry},
		{Name: "RevokeSessions", Run: testRiskRevokeSessions},
		{Name: "AutomaticRevocation", Run: testRiskAutomaticRevocation},
		{Name: "Reauthentication", Run: testRiskReauthentication},
		{Name: "ProtectedIdentities", Run: testRiskProtectedIdentities},
		{Name: "ResponsePolicies", Run: testRiskResponsePolicies},
		{Name: "ResponseLimits", Run: testRiskResponseLimits},
		{Name: "ResponseCancellation", Run: testRiskResponseCancellation},
	})
}

type riskCluster struct {
	*eeharness.H
	risk       riskv1.MainServiceClient
	visibility vriskv1.ResourceServiceClient
}

func newRiskCluster(t *testing.T, ch *harness.H) *riskCluster {
	t.Helper()
	h := &riskCluster{
		H:          eeharness.Wrap(ch),
		risk:       riskv1.NewMainServiceClient(ch.Conn()),
		visibility: vriskv1.NewResourceServiceClient(ch.Conn()),
	}
	h.waitReady(t)
	return h
}

func (h *riskCluster) waitReady(t *testing.T) {
	t.Helper()
	h.Eventually(t, "riskman to report all log sources", eeharness.SyncBudget, func(ctx context.Context) error {
		res, err := h.risk.GetStatus(ctx, &riskv1.GetStatusRequest{})
		if err != nil {
			return err
		}
		sources := map[riskv1.Event_Kind]bool{}
		for _, src := range res.Sources {
			if src.LastError != "" {
				return errors.Errorf("Reading %s logs failed: %s", src.Kind, src.LastError)
			}
			sources[src.Kind] = src.ReadThrough != nil
		}
		if !sources[riskv1.Event_ACCESS] || !sources[riskv1.Event_AUTHENTICATION] || !sources[riskv1.Event_AUDIT] {
			return errors.Errorf("The log sources are not ready: %v", sources)
		}
		return nil
	})
}

func (h *riskCluster) config(t *testing.T) *riskv1.ClusterConfig {
	t.Helper()
	cfg, err := h.risk.GetClusterConfig(t.Context(), &riskv1.GetClusterConfigRequest{})
	require.Nil(t, err)
	original := proto.CloneOf(cfg.Spec)
	t.Cleanup(func() {
		ctx, cancel := h.Ctx(t)
		defer cancel()
		cur, err := h.risk.GetClusterConfig(ctx, &riskv1.GetClusterConfigRequest{})
		require.Nil(t, err)
		if !proto.Equal(cur.Spec, original) {
			cur.Spec = original
			_, err = h.risk.UpdateClusterConfig(ctx, cur)
			require.Nil(t, err)
		}
	})
	return cfg
}

func (h *riskCluster) updateConfig(t *testing.T, cfg *riskv1.ClusterConfig) *riskv1.ClusterConfig {
	t.Helper()
	ret, err := h.risk.UpdateClusterConfig(t.Context(), cfg)
	require.Nil(t, err)
	return ret
}

func (h *riskCluster) session(t *testing.T, usr *corev1.User) (string, *metav1.ObjectReference) {
	t.Helper()
	token := h.AccessToken(t, usr)
	uid, err := harness.SessionUIDFromToken(token)
	require.Nil(t, err)
	sess, err := h.CoreC().GetSession(t.Context(), &metav1.GetOptions{Uid: uid})
	require.Nil(t, err)
	require.Equal(t, usr.Metadata.Uid, sess.Status.UserRef.GetUid())
	return token, umetav1.GetObjectReference(sess)
}

func (h *riskCluster) manual(t *testing.T, ref *metav1.ObjectReference, severity riskv1.Severity,
	score uint32, duration *metav1.Duration) *riskv1.Detection {
	t.Helper()
	det, err := h.risk.CreateDetection(t.Context(), &riskv1.CreateDetectionRequest{
		EntityRef: ref, Severity: severity, BaseScore: score, Duration: duration,
		Reason: "Unusual credential use reported by the incident responder",
	})
	require.Nil(t, err)
	h.cleanupDetection(t, det)
	require.Equal(t, riskv1.Detection_Status_ACTIVE, det.Status.State)
	require.Equal(t, ref.Uid, det.Status.EntityRef.GetUid())
	require.NotEmpty(t, det.Status.GetManual().GetUserRef().GetUid())
	require.Equal(t, det.Status.GetManual().UserRef.Uid, det.Status.Triage.AssigneeRef.GetUid())
	return det
}

func (h *riskCluster) cleanupDetection(t *testing.T, det *riskv1.Detection) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := h.Ctx(t)
		defer cancel()
		cur, err := h.risk.GetDetection(ctx, &metav1.GetOptions{Uid: det.Metadata.Uid})
		require.Nil(t, err)
		if cur.Status.State == riskv1.Detection_Status_ACTIVE {
			_, err = h.risk.TriageDetection(ctx, closeRiskRequest(cur))
			require.Nil(t, err)
		}
	})
}

func closeRiskRequest(items ...*riskv1.Detection) *riskv1.TriageDetectionRequest {
	req := &riskv1.TriageDetectionRequest{Status: riskv1.Detection_Status_Triage_CLOSED,
		Verdict: riskv1.Detection_Status_Triage_FALSE_POSITIVE, Reason: "The credential use was verified with the owner"}
	for _, item := range items {
		req.DetectionRefs = append(req.DetectionRefs, umetav1.GetObjectReference(item))
	}
	return req
}

func (h *riskCluster) closeDetections(t *testing.T, items ...*riskv1.Detection) {
	t.Helper()
	res, err := h.risk.TriageDetection(t.Context(), closeRiskRequest(items...))
	require.Nil(t, err)
	require.Len(t, res.DetectionRefs, len(items))
	for i, ref := range res.DetectionRefs {
		require.Equal(t, items[i].Metadata.Uid, ref.Uid)
		require.NotEqual(t, items[i].Metadata.ResourceVersion, ref.ResourceVersion)
	}
}

func (h *riskCluster) detection(t *testing.T, det *riskv1.Detection) *riskv1.Detection {
	t.Helper()
	ret, err := h.risk.GetDetection(t.Context(), &metav1.GetOptions{Uid: det.Metadata.Uid})
	require.Nil(t, err)
	return ret
}

func (h *riskCluster) entity(t *testing.T, ref *metav1.ObjectReference, score uint32, level corev1.RiskState_Level) *riskv1.EntityRisk {
	t.Helper()
	res, err := h.risk.GetEntityRisk(t.Context(), &riskv1.GetEntityRiskRequest{EntityRef: ref})
	require.Nil(t, err)
	require.Equal(t, ref.Uid, res.EntityRef.GetUid())
	require.Equal(t, ref.Kind, res.EntityRef.Kind)
	require.Equal(t, score, res.Score)
	require.Equal(t, level, res.Level)
	var points uint32
	for _, item := range res.Contributions {
		points += item.Points
	}
	require.Equal(t, score, points)
	if score == 0 {
		require.Empty(t, res.Contributions)
		require.Zero(t, res.ContributionCount)
		require.Nil(t, res.ExpiresAt)
	}
	return res
}

func (h *riskCluster) published(t *testing.T, ref *metav1.ObjectReference, score uint32, level corev1.RiskState_Level) *corev1.RiskState {
	t.Helper()
	var risk *corev1.RiskState
	h.Eventually(t, "the risk of "+ref.Kind+" "+ref.Name+" to be published", eeharness.PropagationBudget, func(ctx context.Context) error {
		opts := &metav1.GetOptions{Uid: ref.Uid}
		if ref.Kind == "Session" {
			sess, err := h.CoreC().GetSession(ctx, opts)
			if err != nil {
				return err
			}
			risk = sess.Status.Risk
		} else {
			usr, err := h.CoreC().GetUser(ctx, opts)
			if err != nil {
				return err
			}
			risk = usr.Status.Risk
		}
		if risk.GetScore() != score || risk.GetLevel() != level || score == 0 && risk != nil {
			return errors.Errorf("got risk %v, want %s with score %d", risk, level, score)
		}
		return nil
	})
	if risk != nil {
		require.NotNil(t, risk.UpdatedAt)
		require.True(t, risk.ExpiresAt.AsTime().After(time.Now()))
		require.True(t, risk.UpdatedAt.AsTime().Before(risk.ExpiresAt.AsTime()))
	}
	return risk
}

func (h *riskCluster) clear(t *testing.T, ref *metav1.ObjectReference) {
	t.Helper()
	h.entity(t, ref, 0, corev1.RiskState_LEVEL_UNSET)
	h.published(t, ref, 0, corev1.RiskState_LEVEL_UNSET)
}

func (h *riskCluster) createRule(t *testing.T, spec *riskv1.DetectionRule_Spec) *riskv1.DetectionRule {
	t.Helper()
	rule, err := h.risk.CreateDetectionRule(t.Context(), &riskv1.DetectionRule{
		Metadata: &metav1.Metadata{Name: h.Name()}, Spec: spec,
	})
	require.Nil(t, err)
	t.Cleanup(func() {
		ctx, cancel := h.Ctx(t)
		defer cancel()
		_, err := h.risk.DeleteDetectionRule(ctx, &metav1.DeleteOptions{Uid: rule.Metadata.Uid})
		if !grpcerr.IsNotFound(err) {
			require.Nil(t, err)
		}
	})
	require.NotEmpty(t, rule.Status.Revision)
	return rule
}

func (h *riskCluster) waitRules(t *testing.T, through time.Time, rules ...*riskv1.DetectionRule) {
	t.Helper()
	h.Eventually(t, "riskman to evaluate the DetectionRules", eeharness.TimeoutBudget, func(ctx context.Context) error {
		res, err := h.risk.GetStatus(ctx, &riskv1.GetStatusRequest{})
		if err != nil {
			return err
		}
		states := map[string]*riskv1.GetStatusResponse_DetectionRuleState{}
		for _, state := range res.DetectionRules {
			states[state.DetectionRuleRef.Uid] = state
		}
		for _, rule := range rules {
			state := states[rule.Metadata.Uid]
			if state.GetEvaluatedThrough() == nil || state.EvaluatedThrough.AsTime().Before(through) ||
				state.LastError != "" || state.DroppedCount != 0 || len(state.MatchErrors) > 0 {
				return errors.Errorf("waiting for %s through %s, got %v", rule.Metadata.Name, through, state)
			}
		}
		return nil
	})
}

func (h *riskCluster) detections(t *testing.T, rule *riskv1.DetectionRule) []*riskv1.Detection {
	t.Helper()
	res, err := h.visibility.ListDetection(t.Context(), &vriskv1.ListDetectionOptions{
		DetectionRuleRef: umetav1.GetObjectReference(rule), Modes: []riskv1.DetectionRule_Spec_Mode{rule.Spec.Mode},
	})
	require.Nil(t, err)
	return res.Items
}

func (h *riskCluster) oneDetection(t *testing.T, rule *riskv1.DetectionRule) *riskv1.Detection {
	t.Helper()
	items := h.detections(t, rule)
	require.Len(t, items, 1)
	det := items[0]
	require.Equal(t, rule.Metadata.Uid, det.Status.DetectionRuleRef.GetUid())
	require.Equal(t, riskv1.Detection_Status_ACTIVE, det.Status.State)
	require.Equal(t, rule.Spec.Mode, det.Status.Mode)
	return det
}

func (h *riskCluster) events(t *testing.T, det *riskv1.Detection) []*riskv1.Event {
	t.Helper()
	res, err := h.risk.ListDetectionEvent(t.Context(), &riskv1.ListDetectionEventOptions{DetectionRef: umetav1.GetObjectReference(det)})
	require.Nil(t, err)
	require.Equal(t, uint32(len(res.Items)), res.ListResponseMeta.TotalCount)
	return res.Items
}
