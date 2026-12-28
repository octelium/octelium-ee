package suite

import (
	"context"
	"net/http"
	"testing"
	"time"

	eeharness "github.com/octelium/octelium-ee/cluster/e2e/harness"
	"github.com/octelium/octelium/apis/main/authv1"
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

func riskRestrict(svc *corev1.Service) *riskv1.ResponseAction_Spec_Effect {
	return &riskv1.ResponseAction_Spec_Effect{Type: &riskv1.ResponseAction_Spec_Effect_RestrictAccess_{
		RestrictAccess: &riskv1.ResponseAction_Spec_Effect_RestrictAccess{
			ServiceRefs: []*metav1.ObjectReference{{Name: svc.Metadata.Name}}, Duration: eeharness.Minutes(10),
		},
	}}
}

func riskRevoke() *riskv1.ResponseAction_Spec_Effect {
	return &riskv1.ResponseAction_Spec_Effect{Type: &riskv1.ResponseAction_Spec_Effect_RevokeSessions_{
		RevokeSessions: &riskv1.ResponseAction_Spec_Effect_RevokeSessions{},
	}}
}

func riskRequireStepUp(svc *corev1.Service) *riskv1.ResponseAction_Spec_Effect {
	return &riskv1.ResponseAction_Spec_Effect{Type: &riskv1.ResponseAction_Spec_Effect_RequireStepUp_{
		RequireStepUp: &riskv1.ResponseAction_Spec_Effect_RequireStepUp{
			ServiceRefs: []*metav1.ObjectReference{{Name: svc.Metadata.Name}}, Duration: eeharness.Minutes(30),
		},
	}}
}

func (h *riskCluster) action(t *testing.T, ref *metav1.ObjectReference,
	effect *riskv1.ResponseAction_Spec_Effect, det *riskv1.Detection) *riskv1.ResponseAction {
	t.Helper()
	spec := &riskv1.ResponseAction_Spec{EntityRef: ref, Effect: effect, Reason: "Contain the suspected credential exposure"}
	if det != nil {
		spec.DetectionRef = umetav1.GetObjectReference(det)
	}
	ret, err := h.risk.CreateResponseAction(t.Context(), &riskv1.ResponseAction{
		Metadata: &metav1.Metadata{Name: h.Name()}, Spec: spec,
	})
	require.Nil(t, err)
	require.Equal(t, ref.Uid, ret.Spec.EntityRef.Uid)
	require.NotEmpty(t, ret.Status.CreatorRef.GetUid())
	require.Nil(t, ret.Status.ResponsePolicyRef)
	return ret
}

func (h *riskCluster) waitAction(t *testing.T, uid string, want riskv1.ResponseAction_Status_State) *riskv1.ResponseAction {
	t.Helper()
	var ret *riskv1.ResponseAction
	h.Eventually(t, "the ResponseAction "+uid+" to be "+want.String(), eeharness.SyncBudget, func(ctx context.Context) error {
		item, err := h.risk.GetResponseAction(ctx, &metav1.GetOptions{Uid: uid})
		if err != nil {
			return err
		}
		if item.Status.State != want {
			return errors.Errorf("got %s: %s", item.Status.State, item.Status.Message)
		}
		ret = item
		return nil
	})
	return ret
}

func (h *riskCluster) revert(t *testing.T, item *riskv1.ResponseAction) {
	t.Helper()
	req := &riskv1.RevertResponseActionRequest{
		ResponseActionRef: umetav1.GetObjectReference(item), Reason: "Credential rotated and owner verified",
	}
	_, err := h.risk.RevertResponseAction(t.Context(), req)
	require.Nil(t, err)
	done := h.waitAction(t, item.Metadata.Uid, riskv1.ResponseAction_Status_REVERTED)
	require.Equal(t, req.Reason, done.Status.Reversion.GetReason())
	require.NotEmpty(t, done.Status.Reversion.UserRef.GetUid())
	_, err = h.risk.RevertResponseAction(t.Context(), req)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
}

func testRiskRestrictionLifecycle(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	svc := h.NewPublicService(t, "default")
	other := h.NewPublicService(t, "default")
	usr := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{InlinePolicies: harness.InlineAllowAny("allow")})
	user := umetav1.GetObjectReference(usr)
	token, session := h.session(t, usr)
	first := h.ServiceClient(svc, token)
	second := h.Probe(t, usr, svc)
	control := h.ServiceClient(other, token)
	h.WaitAllowed(t, first)
	second.MustBeAllowed(t)
	h.WaitAllowed(t, control)
	spec := riskThreshold(riskAll(riskService(svc), riskUser(usr),
		&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Flag{Flag: riskv1.Event_RESPONSE_DENIED}}), 1)
	spec.Mode = riskv1.DetectionRule_Spec_TEST
	rule := h.createRule(t, spec)
	h.waitRules(t, time.Time{}, rule)

	det := h.manual(t, session, riskv1.Severity_HIGH, 65, nil)
	restore := h.StopEnterprise(t, "nocturne")
	queued := h.action(t, session, riskRestrict(svc), det)
	require.Equal(t, riskv1.ResponseAction_Status_APPROVED, queued.Status.State)
	require.Equal(t, user.Uid, queued.Status.UserRef.Uid)
	require.Equal(t, svc.Metadata.Uid, queued.Spec.Effect.GetRestrictAccess().ServiceRefs[0].Uid)
	require.Equal(t, det.Status.Severity, queued.Status.Severity)
	h.closeDetections(t, det)
	h.WaitAllowed(t, first)
	restore()
	applied := h.waitAction(t, queued.Metadata.Uid, riskv1.ResponseAction_Status_APPLIED)
	require.NotNil(t, applied.Status.AppliedAt)
	require.WithinDuration(t, applied.Status.StartedAt.AsTime().Add(10*time.Minute), applied.Status.ExpiresAt.AsTime(), time.Second)
	h.WaitDenied(t, first)
	second.MustBeAllowed(t)
	h.WaitAllowed(t, control)
	through := time.Now()

	overlap := h.action(t, user, riskRestrict(svc), nil)
	active := h.waitAction(t, overlap.Metadata.Uid, riskv1.ResponseAction_Status_APPLIED)
	second.MustBeDenied(t)
	h.revert(t, active)
	second.MustBeAllowed(t)
	h.WaitDenied(t, first)
	h.revert(t, applied)
	h.WaitAllowed(t, first)
	h.waitRules(t, through, rule)
	result := h.oneDetection(t, rule)
	var owners []string
	for _, ev := range h.events(t, result) {
		require.Contains(t, ev.Flags, riskv1.Event_RESPONSE_DENIED)
		require.Equal(t, riskv1.Event_DENIED, ev.Outcome)
		ref := ev.GetAccessLog().GetEntry().GetCommon().GetReason().GetDetails().GetPolicyMatch().GetInlinePolicy().GetResourceRef()
		require.Equal(t, "ResponseAction", ref.GetKind())
		owners = append(owners, ref.Uid)
	}
	require.Contains(t, owners, applied.Metadata.Uid)
	h.Eventually(t, "rscstore to retain both reverted restrictions", eeharness.IngestionBudget, func(ctx context.Context) error {
		summary, err := h.visibility.GetResponseActionSummary(ctx, &vriskv1.GetResponseActionSummaryRequest{UserRef: user})
		if err != nil {
			return err
		}
		if summary.TotalReverted != 2 || summary.TotalFromUser != 2 ||
			summary.TotalTargetSession != 1 || summary.TotalTargetUser != 1 || summary.TotalWasApplied != 2 {
			return errors.Errorf("unexpected ResponseAction summary: %v", summary)
		}
		return nil
	})
}

func testRiskRestrictionExpiry(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	svc := h.NewPublicService(t, "default")
	usr := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{InlinePolicies: eeharness.ServicePolicy("allow", svc)})
	probe := h.Probe(t, usr, svc)
	probe.MustBeAllowed(t)
	effect := riskRestrict(svc)
	restrict := effect.GetRestrictAccess()
	restrict.Duration = eeharness.Minutes(2)
	restrict.ServiceRefs = nil
	restrict.NamespaceRefs = []*metav1.ObjectReference{{Name: "default"}}
	action := h.action(t, umetav1.GetObjectReference(usr), effect, nil)
	applied := h.waitAction(t, action.Metadata.Uid, riskv1.ResponseAction_Status_APPLIED)
	probe.MustBeDenied(t)
	restore := h.StopEnterpriseWithin(t, "nocturne", eeharness.PropagationBudget)
	require.True(t, time.Now().Before(applied.Status.ExpiresAt.AsTime()))
	probe.MustBeDenied(t)
	h.Eventually(t, "the namespace restriction to expire without nocturne", eeharness.IngestionBudget, func(ctx context.Context) error {
		if time.Now().Before(applied.Status.ExpiresAt.AsTime()) {
			return errors.Errorf("the restriction is still active")
		}
		got, err := probe.Status(ctx)
		if err != nil {
			return err
		}
		if got != http.StatusOK {
			return errors.Errorf("got %d after the restriction expired", got)
		}
		return nil
	})
	restore()
	done := h.waitAction(t, action.Metadata.Uid, riskv1.ResponseAction_Status_COMPLETED)
	require.Nil(t, done.Status.Reversion)
	probe.MustBeAllowed(t)
}

func (h *riskCluster) revoked(t *testing.T, svc *corev1.Service, token string, ref *metav1.ObjectReference) {
	t.Helper()
	_, err := h.CoreC().GetSession(t.Context(), &metav1.GetOptions{Uid: ref.Uid})
	require.True(t, grpcerr.IsNotFound(err), "%+v", err)
	client := h.ServiceClient(svc, token)
	h.Eventually(t, "the revoked token to stop granting access", eeharness.PropagationBudget, func(ctx context.Context) error {
		got, err := h.StatusOf(ctx, client, "/")
		if err != nil {
			return err
		}
		if got != http.StatusUnauthorized && got != http.StatusForbidden {
			return errors.Errorf("got %d for the revoked Session", got)
		}
		return nil
	})
}

func testRiskRevokeSessions(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	svc := h.NewPublicService(t, "default")
	usr := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{InlinePolicies: eeharness.ServicePolicy("allow", svc)})
	user := umetav1.GetObjectReference(usr)
	first, session := h.session(t, usr)
	second, other := h.session(t, usr)
	h.WaitAllowed(t, h.ServiceClient(svc, first))
	h.WaitAllowed(t, h.ServiceClient(svc, second))

	action := h.action(t, session, riskRevoke(), nil)
	done := h.waitAction(t, action.Metadata.Uid, riskv1.ResponseAction_Status_COMPLETED)
	require.NotNil(t, done.Status.AppliedAt)
	h.revoked(t, svc, first, session)
	h.WaitAllowed(t, h.ServiceClient(svc, second))
	_, err := h.risk.RevertResponseAction(t.Context(), &riskv1.RevertResponseActionRequest{ResponseActionRef: umetav1.GetObjectReference(done)})
	require.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	third, another := h.session(t, usr)
	h.WaitAllowed(t, h.ServiceClient(svc, third))
	action = h.action(t, user, riskRevoke(), nil)
	h.waitAction(t, action.Metadata.Uid, riskv1.ResponseAction_Status_COMPLETED)
	h.revoked(t, svc, second, other)
	h.revoked(t, svc, third, another)
	fresh, _ := h.session(t, usr)
	h.WaitAllowed(t, h.ServiceClient(svc, fresh))

	action = h.action(t, user, riskRequireStepUp(svc), nil)
	failed := h.waitAction(t, action.Metadata.Uid, riskv1.ResponseAction_Status_FAILED)
	assert.Contains(t, failed.Status.Message, "HUMAN")
	require.Nil(t, failed.Status.AppliedAt)
	h.WaitAllowed(t, h.ServiceClient(svc, fresh))
}

func testRiskProtectedIdentities(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	group := h.CreateGroup(t, nil)
	svc := h.NewPublicService(t, "default")
	authz := &corev1.User_Spec_Authorization{InlinePolicies: eeharness.ServicePolicy("allow", svc)}
	emergency := h.CreateWorkloadUser(t, authz)
	member := h.CreateUser(t, &corev1.User{Spec: &corev1.User_Spec{
		Type: corev1.User_Spec_WORKLOAD, Groups: []string{group.Metadata.Name}, Authorization: authz,
	}})
	first := h.Probe(t, emergency, svc)
	token, session := h.session(t, member)
	second := h.ServiceClient(svc, token)
	first.MustBeAllowed(t)
	h.WaitAllowed(t, second)
	cfg := h.config(t)
	restore := h.StopEnterprise(t, "nocturne")
	a := h.action(t, umetav1.GetObjectReference(emergency), riskRestrict(svc), nil)
	b := h.action(t, session, riskRevoke(), nil)
	cfg.Spec.Response = &riskv1.ClusterConfig_Spec_Response{
		ProtectedUserRefs:  []*metav1.ObjectReference{{Name: emergency.Metadata.Name}},
		ProtectedGroupRefs: []*metav1.ObjectReference{{Name: group.Metadata.Name}},
	}
	cfg = h.updateConfig(t, cfg)
	require.Equal(t, group.Metadata.Uid, cfg.Spec.Response.ProtectedGroupRefs[0].Uid)
	require.Equal(t, emergency.Metadata.Uid, cfg.Spec.Response.ProtectedUserRefs[0].Uid)
	restore()
	for _, action := range []*riskv1.ResponseAction{a, b} {
		failed := h.waitAction(t, action.Metadata.Uid, riskv1.ResponseAction_Status_FAILED)
		require.Contains(t, failed.Status.Message, "protected")
		require.Nil(t, failed.Status.AppliedAt)
	}
	first.MustBeAllowed(t)
	h.WaitAllowed(t, second)
}

func testRiskStepUp(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	svc := h.NewPublicService(t, "default")
	first := h.NewAuthSession(t, harness.AuthSessionOpts{
		UserType: corev1.User_Spec_HUMAN, SessionType: corev1.Session_Status_CLIENT,
		Authorization: &corev1.User_Spec_Authorization{InlinePolicies: eeharness.ServicePolicy("allow", svc)},
	})
	second := h.NewAuthSession(t, harness.AuthSessionOpts{User: first.User, SessionType: corev1.Session_Status_CLIENT})
	before := h.ServiceClient(svc, first.Token().AccessToken)
	control := h.ServiceClient(svc, second.Token().AccessToken)
	h.WaitAllowed(t, before)
	h.WaitAllowed(t, control)

	ctx := first.Ctx(t.Context())
	authn, err := first.C().CreateAuthenticator(ctx, &authv1.CreateAuthenticatorRequest{
		Type: authv1.Authenticator_Status_TOTP, DisplayName: "Incident response",
	})
	require.Nil(t, err)
	ref := &metav1.ObjectReference{Uid: authn.Metadata.Uid}
	reg, err := first.C().RegisterAuthenticatorBegin(ctx, &authv1.RegisterAuthenticatorBeginRequest{AuthenticatorRef: ref})
	require.Nil(t, err)
	secret := harness.TOTPSecret(t, reg.ChallengeRequest.GetTotp().Url)
	answer := func(code string) *authv1.ChallengeResponse {
		return &authv1.ChallengeResponse{Type: &authv1.ChallengeResponse_Totp{
			Totp: &authv1.ChallengeResponse_TOTP{Response: code},
		}}
	}
	_, err = first.C().RegisterAuthenticatorFinish(ctx, &authv1.RegisterAuthenticatorFinishRequest{
		AuthenticatorRef: ref, ChallengeResponse: answer(harness.TOTPCode(t, secret, harness.TOTPStep(time.Now()))),
	})
	require.Nil(t, err)
	begin := func() {
		t.Helper()
		res, err := first.C().AuthenticateAuthenticatorBegin(ctx, &authv1.AuthenticateAuthenticatorBeginRequest{
			AuthenticatorRef: ref,
		})
		require.Nil(t, err)
		require.NotNil(t, res.ChallengeRequest.GetTotp())
	}
	finish := func() (*authv1.SessionToken, error) {
		return first.C().AuthenticateWithAuthenticator(ctx, &authv1.AuthenticateWithAuthenticatorRequest{
			AuthenticatorRef: ref, ChallengeResponse: answer(harness.TOTPCode(t, secret, harness.TOTPStep(time.Now())+1)),
		})
	}

	begin()
	session := umetav1.GetObjectReference(first.Session(t))
	_, err = h.risk.CreateResponseAction(t.Context(), &riskv1.ResponseAction{
		Metadata: &metav1.Metadata{Name: h.Name()},
		Spec:     &riskv1.ResponseAction_Spec{EntityRef: session, Effect: riskRequireStepUp(svc)},
	})
	require.True(t, grpcerr.IsInvalidArg(err), "%+v", err)

	user := umetav1.GetObjectReference(first.User)
	det := h.manual(t, user, riskv1.Severity_HIGH, 65, nil)
	action := h.action(t, user, riskRequireStepUp(svc), det)
	applied := h.waitAction(t, action.Metadata.Uid, riskv1.ResponseAction_Status_APPLIED)
	require.NotNil(t, applied.Status.ExpiresAt)
	h.WaitDenied(t, before)
	h.WaitDenied(t, control)
	require.Equal(t, corev1.Session_Status_AUTHENTICATOR_ACTION_UNSET, first.Session(t).Status.AuthenticatorAction)

	token, err := finish()
	require.Nil(t, err)
	require.NotEmpty(t, token.AccessToken)
	first.SetToken(token)
	after := h.ServiceClient(svc, token.AccessToken)
	h.WaitAllowed(t, after)
	h.WaitStatus(t, before, "/", http.StatusUnauthorized)
	h.WaitDenied(t, control)
	third := h.NewAuthSession(t, harness.AuthSessionOpts{User: first.User, SessionType: corev1.Session_Status_CLIENT})
	h.WaitDenied(t, h.ServiceClient(svc, third.Token().AccessToken))
	h.published(t, user, 65, corev1.RiskState_HIGH)

	_, err = h.risk.RevertResponseAction(t.Context(), &riskv1.RevertResponseActionRequest{
		ResponseActionRef: umetav1.GetObjectReference(applied),
	})
	require.Nil(t, err)
	h.waitAction(t, action.Metadata.Uid, riskv1.ResponseAction_Status_REVERTED)
	h.WaitAllowed(t, after)
	h.WaitAllowed(t, control)
	h.closeDetections(t, det)
	h.clear(t, user)
}

func testRiskAutomaticRevocation(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	trigger := h.NewPublicService(t, "default")
	svc := h.NewPublicService(t, "default")
	usr := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{InlinePolicies: eeharness.ServicePolicy("allow", svc)})
	user := umetav1.GetObjectReference(usr)
	token, session := h.session(t, usr)
	control, other := h.session(t, usr)
	first := h.ServiceClient(svc, token)
	second := h.ServiceClient(svc, control)
	h.WaitAllowed(t, first)
	h.WaitAllowed(t, second)
	spec := riskThreshold(riskAll(riskUser(usr), riskService(trigger), riskOutcome(riskv1.Event_DENIED)), 2)
	spec.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SESSION}
	rule := h.createRule(t, spec)
	auto := riskPolicy(rule, riskv1.ResponsePolicy_Spec_AUTOMATIC, riskRevoke())
	auto.Target = riskv1.EntityRisk_SESSION
	policy := h.createPolicy(t, auto)
	h.waitRules(t, time.Time{}, rule)

	restore := h.StopEnterprise(t, "nocturne")
	sensor := h.ServiceClient(trigger, token)
	h.WaitDenied(t, sensor)
	h.WaitDenied(t, sensor)
	h.waitRules(t, time.Now(), rule)
	det := h.oneDetection(t, rule)
	require.Equal(t, user.Uid, det.Status.EntityRef.GetUid())
	require.Equal(t, session.Uid, det.Status.SessionRef.GetUid())
	queued := h.policyAction(t, det, policy, riskv1.ResponseAction_Status_APPROVED)
	require.Equal(t, session.Uid, queued.Spec.EntityRef.Uid)
	h.entity(t, user, 65, corev1.RiskState_HIGH)
	h.published(t, user, 0, corev1.RiskState_LEVEL_UNSET)
	h.WaitAllowed(t, first)
	h.RestartEnterprise(t, "riskman")
	h.waitReady(t)
	saved := h.policyAction(t, det, policy, riskv1.ResponseAction_Status_APPROVED)
	require.Equal(t, queued.Metadata.Uid, saved.Metadata.Uid)
	restore()
	done := h.waitAction(t, queued.Metadata.Uid, riskv1.ResponseAction_Status_COMPLETED)
	require.Nil(t, done.Status.Approval)
	h.revoked(t, svc, token, session)
	h.WaitAllowed(t, second)
	h.clear(t, other)
	h.published(t, user, 65, corev1.RiskState_HIGH)
	current := h.detection(t, det)
	require.Len(t, current.Status.Responses, 1)
	require.Equal(t, riskv1.Detection_Status_ACTIVE, current.Status.State)
	events := h.events(t, current)
	require.GreaterOrEqual(t, len(events), 2)
	for _, ev := range events {
		require.Equal(t, session.Uid, ev.GetAccessLog().GetEntry().GetCommon().GetSessionRef().GetUid())
	}
	h.Eventually(t, "only the offending Session to have a completed revocation", eeharness.IngestionBudget, func(ctx context.Context) error {
		list, err := h.visibility.ListResponseAction(ctx, &vriskv1.ListResponseActionOptions{
			ResponsePolicyRef: umetav1.GetObjectReference(policy),
		})
		if err != nil {
			return err
		}
		if len(list.Items) != 1 || list.Items[0].Metadata.Uid != done.Metadata.Uid ||
			list.Items[0].Status.State != riskv1.ResponseAction_Status_COMPLETED {
			return errors.Errorf("got %d actions for %s", len(list.Items), policy.Metadata.Name)
		}
		return nil
	})
	h.closeDetections(t, current)
	h.clear(t, user)
	h.revoked(t, svc, token, session)
	h.WaitAllowed(t, second)
}
