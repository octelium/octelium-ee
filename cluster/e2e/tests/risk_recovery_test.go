//go:build e2e

package tests

import (
	"context"
	"testing"
	"time"

	eeharness "github.com/octelium/octelium-ee/cluster/e2e/harness"
	"github.com/octelium/octelium/apis/main/authv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testRiskRevokedCredential(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	usr := h.CreateWorkloadUser(t, nil)
	user := umetav1.GetObjectReference(usr)
	cred := h.CreateCredential(t, harness.CredentialOpts{
		User: usr.Metadata.Name, Type: corev1.Credential_Spec_AUTH_TOKEN, SessionType: corev1.Session_Status_CLIENTLESS,
	})
	token := h.CredentialToken(t, cred).GetAuthenticationToken()
	require.NotNil(t, token)
	cur, err := h.CoreC().GetCredential(t.Context(), &metav1.GetOptions{Uid: cred.Metadata.Uid})
	require.Nil(t, err)
	cur.Spec.IsDisabled = true
	_, err = h.CoreC().UpdateCredential(t.Context(), cur)
	require.Nil(t, err)
	templates, err := h.risk.ListDetectionRuleTemplate(t.Context(), &riskv1.ListDetectionRuleTemplateOptions{})
	require.Nil(t, err)
	specs := map[string]*riskv1.DetectionRule_Spec{}
	for _, tmpl := range templates.Items {
		if tmpl.Category == riskv1.DetectionRuleTemplate_AUTHENTICATION {
			tmpl.Spec.Condition = riskAll(riskUser(usr), tmpl.Spec.Condition)
			tmpl.Spec.Mode = riskv1.DetectionRule_Spec_ALERT
			specs[tmpl.Name] = tmpl.Spec
		}
	}
	require.Contains(t, specs, "revoked-credential-use")
	require.Contains(t, specs, "authentication-failure-burst")
	rule := h.createRule(t, specs["revoked-credential-use"])
	burst := specs["authentication-failure-burst"]
	burst.GetThreshold().MinCount = 1
	ignored := h.createRule(t, burst)
	h.waitRules(t, time.Time{}, rule, ignored)
	from := time.Now().Add(-time.Second)
	auth := h.AuthC(t)
	attempt := func() {
		t.Helper()
		_, err := auth.AuthenticateWithAuthenticationToken(t.Context(), &authv1.AuthenticateWithAuthenticationTokenRequest{
			AuthenticationToken: token.AuthenticationToken,
		})
		require.Error(t, err)
	}
	attempt()
	h.waitRules(t, time.Now(), rule, ignored)
	det := h.oneDetection(t, rule)
	require.Nil(t, det.Status.SessionRef)
	require.Equal(t, user.Uid, det.Status.UserRef.Uid)
	require.Empty(t, h.detections(t, ignored))
	h.published(t, user, 40, corev1.RiskState_MEDIUM)
	events := h.events(t, det)
	require.Len(t, events, 1)
	ev := events[0]
	require.Equal(t, riskv1.Event_FAILURE, ev.Outcome)
	require.Equal(t, "REVOKED_CREDENTIAL", ev.Reason)
	require.Equal(t, cred.Metadata.Uid, ev.GetAuthenticationLog().GetEntry().GetAuthentication().GetInfo().GetCredential().GetCredentialRef().GetUid())

	restore := h.StopEnterprise(t, "logstore")
	offline := h.events(t, det)
	require.Len(t, offline, 1)
	require.Equal(t, ev.Id, offline[0].Id)
	require.Equal(t, ev.Reason, offline[0].Reason)
	require.Nil(t, offline[0].GetAuthenticationLog())
	comment, err := h.risk.CreateDetectionComment(t.Context(), &riskv1.CreateDetectionCommentRequest{
		DetectionRef: umetav1.GetObjectReference(det), Text: "The old deployment is still using the revoked credential",
	})
	require.Nil(t, err)
	attempt()
	through := time.Now()
	restore()
	h.waitReady(t)
	h.waitRules(t, through, rule, ignored)
	h.Eventually(t, "both failed authentications to be linked after logstore recovery", eeharness.IngestionBudget, func(ctx context.Context) error {
		res, err := h.risk.ListDetectionEvent(ctx, &riskv1.ListDetectionEventOptions{DetectionRef: umetav1.GetObjectReference(det)})
		if err != nil {
			return err
		}
		if len(res.Items) != 2 {
			return errors.Errorf("got %d Events", len(res.Items))
		}
		for _, item := range res.Items {
			log := item.GetAuthenticationLog()
			if item.Id != log.GetMetadata().GetId() ||
				log.GetEntry().GetFailure().GetReason() != enterprisev1.AuthenticationLog_Entry_Failure_REVOKED_CREDENTIAL {
				return errors.Errorf("missing authentication failure for %s", item.Id)
			}
		}
		return nil
	})
	merged := h.oneDetection(t, rule)
	require.Equal(t, det.Metadata.Uid, merged.Metadata.Uid)
	require.Equal(t, uint32(2), merged.Status.MatchCount)
	require.Equal(t, det.Status.MergeExpiresAt.AsTime(), merged.Status.MergeExpiresAt.AsTime())
	require.True(t, merged.Status.LastMatchAt.AsTime().After(det.Status.LastMatchAt.AsTime()))
	require.Empty(t, h.detections(t, ignored))
	require.Len(t, h.preview(t, rule.Spec, from).Items, 1)
	h.Eventually(t, "the comment written during the outage to reach the audit log", eeharness.IngestionBudget, func(ctx context.Context) error {
		list, err := h.AuditLogC().ListAuditLog(ctx, &visibilityv1.ListAuditLogRequest{
			ResourceRef: umetav1.GetObjectReference(det), From: pbutils.Timestamp(from),
		})
		if err != nil {
			return err
		}
		for _, item := range list.Items {
			if item.Entry.Method == "CreateDetectionComment" && item.Entry.UserRef.GetUid() == comment.UserRef.Uid {
				return nil
			}
		}
		return errors.Errorf("the comment has no audit entry")
	})
	h.closeDetections(t, det)
	h.clear(t, user)
}

func testRiskDecayAndConfirmation(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	trigger := h.NewPublicService(t, "default")
	svc := h.NewPublicService(t, "default")
	policies := eeharness.ServicePolicy("reports", svc)
	policies[0].Spec.Rules = append(policies[0].Spec.Rules, harness.MatchRule("risk", -2, corev1.Policy_Spec_Rule_DENY,
		`has(ctx.user.status.risk) && ctx.user.status.risk.score >= 70`))
	usr := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{InlinePolicies: policies})
	user := umetav1.GetObjectReference(usr)
	probe := h.Probe(t, usr, svc)
	probe.MustBeAllowed(t)
	spec := riskThreshold(riskAll(riskService(trigger), riskUser(usr), riskOutcome(riskv1.Event_DENIED)), 1)
	spec.Risk.BaseScore = 70
	spec.Risk.DecayInterval = eeharness.Minutes(5)
	rule := h.createRule(t, spec)
	h.waitRules(t, time.Time{}, rule)
	h.Probe(t, usr, trigger).MustBeDenied(t)
	h.waitRules(t, time.Now(), rule)
	det := h.oneDetection(t, rule)
	h.cleanupDetection(t, det)
	require.WithinDuration(t, det.Status.LastMatchAt.AsTime().Add(5*time.Minute), det.Status.ScoreExpiresAt.AsTime(), time.Second)
	initial := h.published(t, user, 70, corev1.RiskState_HIGH)
	probe.MustBeDenied(t)
	h.Eventually(t, "the risk to decay without a new match", eeharness.TimeoutBudget, func(ctx context.Context) error {
		item, err := h.risk.GetEntityRisk(ctx, &riskv1.GetEntityRiskRequest{EntityRef: user})
		if err != nil {
			return err
		}
		if item.Score != 45 {
			return errors.Errorf("got score %d, want 45 after %s", item.Score, det.Status.ScoreExpiresAt.AsTime())
		}
		return nil
	})
	decayed := h.published(t, user, 45, corev1.RiskState_MEDIUM)
	require.True(t, decayed.UpdatedAt.AsTime().After(initial.UpdatedAt.AsTime()))
	probe.MustBeAllowed(t)
	_, err := h.risk.TriageDetection(t.Context(), &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{umetav1.GetObjectReference(det)},
		Status:        riskv1.Detection_Status_Triage_INVESTIGATING, Verdict: riskv1.Detection_Status_Triage_TRUE_POSITIVE,
		Reason: "The service owner confirmed the unexpected access",
	})
	require.Nil(t, err)
	confirmed := h.entity(t, user, 70, corev1.RiskState_HIGH)
	require.Nil(t, confirmed.ScoreExpiresAt)
	require.Nil(t, confirmed.ExpiresAt)
	h.published(t, user, 70, corev1.RiskState_HIGH)
	probe.MustBeDenied(t)
	_, err = h.risk.DeleteDetectionRule(t.Context(), &metav1.DeleteOptions{Uid: rule.Metadata.Uid})
	require.Nil(t, err)
	h.Eventually(t, "a confirmed Detection to survive retirement", eeharness.SyncBudget, func(ctx context.Context) error {
		cur, err := h.risk.GetDetection(ctx, &metav1.GetOptions{Uid: det.Metadata.Uid})
		if err != nil {
			return err
		}
		if cur.Status.Retirement.GetReason() != riskv1.Detection_Status_Retirement_DELETED || cur.Status.State != riskv1.Detection_Status_ACTIVE {
			return errors.Errorf("got state %s and retirement %v", cur.Status.State, cur.Status.Retirement)
		}
		return nil
	})
	risk := h.entity(t, user, 70, corev1.RiskState_HIGH)
	require.Equal(t, uint32(1), risk.ContributionCount)
	probe.MustBeDenied(t)
	current := h.detection(t, det)
	_, err = h.risk.TriageDetection(t.Context(), &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{umetav1.GetObjectReference(current)},
		Status:        riskv1.Detection_Status_Triage_CLOSED, Verdict: riskv1.Detection_Status_Triage_TRUE_POSITIVE,
		Reason: "The compromised credential was replaced",
	})
	require.Nil(t, err)
	h.clear(t, user)
	probe.MustBeAllowed(t)
	list, err := h.visibility.ListDetection(t.Context(), &vriskv1.ListDetectionOptions{
		UserRef: user, States: []riskv1.Detection_Status_State{riskv1.Detection_Status_CLOSED},
		Verdicts: []riskv1.Detection_Status_Triage_Verdict{riskv1.Detection_Status_Triage_TRUE_POSITIVE},
	})
	require.Nil(t, err)
	require.Len(t, list.Items, 1)
	assert.Equal(t, det.Metadata.Uid, list.Items[0].Metadata.Uid)
}
