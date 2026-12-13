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
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type tstEnv struct {
	ctx       context.Context
	octeliumC octeliumc.ClientInterface
}

func newTstEnv(t *testing.T) *tstEnv {
	t.Helper()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	return &tstEnv{
		ctx:       context.Background(),
		octeliumC: tst.C.OcteliumC,
	}
}

func (e *tstEnv) createUser(t *testing.T, typ corev1.User_Spec_Type, groups ...string) *corev1.User {
	t.Helper()

	ret, err := e.octeliumC.CoreC().CreateUser(e.ctx, &corev1.User{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &corev1.User_Spec{
			Type:   typ,
			Groups: groups,
		},
		Status: &corev1.User_Status{},
	})
	require.Nil(t, err)

	return ret
}

func (e *tstEnv) createSession(t *testing.T, usr *corev1.User) *corev1.Session {
	t.Helper()

	ret, err := e.octeliumC.CoreC().CreateSession(e.ctx, &corev1.Session{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &corev1.Session_Spec{
			State: corev1.Session_Spec_ACTIVE,
		},
		Status: &corev1.Session_Status{
			Type:    corev1.Session_Status_CLIENT,
			UserRef: umetav1.GetObjectReference(usr),
		},
	})
	require.Nil(t, err)

	return ret
}

func (e *tstEnv) createAction(t *testing.T, spec *riskv1.Action_Spec, status *riskv1.Action_Status) *riskv1.Action {
	t.Helper()

	ret, err := e.octeliumC.RiskC().CreateAction(e.ctx, &riskv1.Action{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   spec,
		Status: status,
	})
	require.Nil(t, err)

	return ret
}

func (e *tstEnv) reconcile(t *testing.T, ctl *ActionController, itm *riskv1.Action, now time.Time) *riskv1.Action {
	t.Helper()

	itm, err := e.octeliumC.RiskC().GetAction(e.ctx, &rmetav1.GetOptions{Uid: itm.Metadata.Uid})
	require.Nil(t, err)
	require.Nil(t, ctl.Reconcile(e.ctx, itm, now))

	ret, err := e.octeliumC.RiskC().GetAction(e.ctx, &rmetav1.GetOptions{Uid: itm.Metadata.Uid})
	require.Nil(t, err)

	return ret
}

func TestActionRestrictAccess(t *testing.T) {
	e := newTstEnv(t)
	ctl := NewActionController(e.octeliumC)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	sess := e.createSession(t, usr)

	svc, err := e.octeliumC.CoreC().CreateService(e.ctx, &corev1.Service{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8) + ".default",
		},
		Spec:   &corev1.Service_Spec{},
		Status: &corev1.Service_Status{},
	})
	require.Nil(t, err)

	action := e.createAction(t, &riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RestrictAccess_{
			RestrictAccess: &riskv1.Action_Spec_RestrictAccess{
				Services: []string{svc.Metadata.Name},
			},
		},
	}, &riskv1.Action_Status{
		State:      riskv1.Action_Status_APPROVED,
		UserRef:    umetav1.GetObjectReference(usr),
		SessionRef: umetav1.GetObjectReference(sess),
	})

	action = e.reconcile(t, ctl, action, now)
	require.Equal(t, riskv1.Action_Status_APPLIED, action.Status.State, action.Status.Message)
	assert.Equal(t, now.Add(time.Hour).Unix(), action.Status.ExpiresAt.AsTime().Unix())

	pt, err := e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: action.Status.PolicyTriggerRef.Name})
	require.Nil(t, err)
	assert.True(t, pt.Metadata.IsSystemHidden)
	assert.Equal(t, action.Metadata.Uid, pt.Status.OwnerRef.Uid)
	of := pt.Status.PreCondition.GetAll().Of
	require.Len(t, of, 3)
	assert.Equal(t, sess.Metadata.Uid, of[0].GetSessionRef().Uid)
	assert.Equal(t, action.Status.ExpiresAt.AsTime(), of[1].GetNotAfter().AsTime())
	assert.Equal(t, svc.Metadata.Uid, of[2].GetAny().Of[0].GetServiceRef().Uid)
	rule := pt.Status.InlinePolicies[0].Spec.Rules[0]
	assert.Equal(t, corev1.Policy_Spec_Rule_DENY, rule.Effect)
	assert.Equal(t, int32(-4), rule.Priority)

	assert.Equal(t, riskv1.Action_Status_APPLIED, e.reconcile(t, ctl, action, now.Add(time.Minute)).Status.State)

	action = e.reconcile(t, ctl, action, now.Add(time.Hour))
	assert.Equal(t, riskv1.Action_Status_EXPIRED, action.Status.State)
	_, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: pt.Metadata.Name})
	assert.True(t, grpcerr.IsNotFound(err))

	reverted := e.createAction(t, &riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RestrictAccess_{
			RestrictAccess: &riskv1.Action_Spec_RestrictAccess{},
		},
	}, &riskv1.Action_Status{
		State:   riskv1.Action_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	reverted = e.reconcile(t, ctl, reverted, now)
	require.Equal(t, riskv1.Action_Status_APPLIED, reverted.Status.State)

	pt, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: reverted.Status.PolicyTriggerRef.Name})
	require.Nil(t, err)
	assert.Equal(t, usr.Metadata.Uid, pt.Status.PreCondition.GetAll().Of[0].GetUserRef().Uid)
	assert.Len(t, pt.Status.PreCondition.GetAll().Of, 2)

	reverted.Status.State = riskv1.Action_Status_REVERTING
	_, err = e.octeliumC.RiskC().UpdateAction(e.ctx, reverted)
	require.Nil(t, err)
	reverted = e.reconcile(t, ctl, reverted, now)
	assert.Equal(t, riskv1.Action_Status_REVERTED, reverted.Status.State)
	_, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: pt.Metadata.Name})
	assert.True(t, grpcerr.IsNotFound(err))

	missing := e.createAction(t, &riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RestrictAccess_{
			RestrictAccess: &riskv1.Action_Spec_RestrictAccess{
				Services: []string{"missing.default"},
			},
		},
	}, &riskv1.Action_Status{
		State:   riskv1.Action_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	missing = e.reconcile(t, ctl, missing, now)
	assert.Equal(t, riskv1.Action_Status_FAILED, missing.Status.State)
}

func TestActionSessionActions(t *testing.T) {
	e := newTstEnv(t)
	ctl := NewActionController(e.octeliumC)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	sess := e.createSession(t, usr)

	reauth := e.createAction(t, &riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RequireReauthentication_{
			RequireReauthentication: &riskv1.Action_Spec_RequireReauthentication{},
		},
	}, &riskv1.Action_Status{
		State:      riskv1.Action_Status_APPROVED,
		UserRef:    umetav1.GetObjectReference(usr),
		SessionRef: umetav1.GetObjectReference(sess),
	})
	reauth = e.reconcile(t, ctl, reauth, now)
	assert.Equal(t, riskv1.Action_Status_FAILED, reauth.Status.State)
	assert.Equal(t, "The User has no registered Authenticator", reauth.Status.Message)

	_, err := e.octeliumC.CoreC().CreateAuthenticator(e.ctx, &corev1.Authenticator{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &corev1.Authenticator_Spec{},
		Status: &corev1.Authenticator_Status{
			UserRef:      umetav1.GetObjectReference(usr),
			IsRegistered: true,
		},
	})
	require.Nil(t, err)

	reauth = e.createAction(t, reauth.Spec, &riskv1.Action_Status{
		State:      riskv1.Action_Status_APPROVED,
		UserRef:    umetav1.GetObjectReference(usr),
		SessionRef: umetav1.GetObjectReference(sess),
	})
	reauth = e.reconcile(t, ctl, reauth, now)
	assert.Equal(t, riskv1.Action_Status_COMPLETED, reauth.Status.State)

	sessG, err := e.octeliumC.CoreC().GetSession(e.ctx, &rmetav1.GetOptions{Uid: sess.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, corev1.Session_Status_AUTHENTICATION_REQUIRED, sessG.Status.AuthenticatorAction)

	revoke := e.createAction(t, &riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RevokeSession_{
			RevokeSession: &riskv1.Action_Spec_RevokeSession{},
		},
	}, &riskv1.Action_Status{
		State:      riskv1.Action_Status_APPROVED,
		UserRef:    umetav1.GetObjectReference(usr),
		SessionRef: umetav1.GetObjectReference(sess),
	})
	revoke = e.reconcile(t, ctl, revoke, now)
	assert.Equal(t, riskv1.Action_Status_COMPLETED, revoke.Status.State)

	_, err = e.octeliumC.CoreC().GetSession(e.ctx, &rmetav1.GetOptions{Uid: sess.Metadata.Uid})
	assert.True(t, grpcerr.IsNotFound(err))

	wl := e.createUser(t, corev1.User_Spec_WORKLOAD)
	wlReauth := e.createAction(t, reauth.Spec, &riskv1.Action_Status{
		State:      riskv1.Action_Status_APPROVED,
		UserRef:    umetav1.GetObjectReference(wl),
		SessionRef: umetav1.GetObjectReference(e.createSession(t, wl)),
	})
	assert.Equal(t, riskv1.Action_Status_FAILED, e.reconcile(t, ctl, wlReauth, now).Status.State)
}

func TestActionProtectionAndApproval(t *testing.T) {
	e := newTstEnv(t)
	ctl := NewActionController(e.octeliumC)
	now := time.Now()

	cc, err := e.octeliumC.RiskC().GetClusterConfig(e.ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)
	cc.Spec.ProtectedGroups = []string{"break-glass"}
	_, err = e.octeliumC.RiskC().UpdateClusterConfig(e.ctx, cc)
	require.Nil(t, err)

	usr := e.createUser(t, corev1.User_Spec_HUMAN, "break-glass")
	spec := &riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RestrictAccess_{
			RestrictAccess: &riskv1.Action_Spec_RestrictAccess{},
		},
	}

	automatic := e.createAction(t, spec, &riskv1.Action_Status{
		State:             riskv1.Action_Status_APPROVED,
		UserRef:           umetav1.GetObjectReference(usr),
		ResponsePolicyRef: &metav1.ObjectReference{Name: "policy"},
	})
	automatic = e.reconcile(t, ctl, automatic, now)
	assert.Equal(t, riskv1.Action_Status_FAILED, automatic.Status.State)
	assert.Equal(t, "The User is protected", automatic.Status.Message)

	manual := e.createAction(t, spec, &riskv1.Action_Status{
		State:   riskv1.Action_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	manual = e.reconcile(t, ctl, manual, now)
	assert.Equal(t, riskv1.Action_Status_FAILED, manual.Status.State)
	assert.Equal(t, "The User is protected", manual.Status.Message)

	pending := e.createAction(t, spec, &riskv1.Action_Status{
		State:             riskv1.Action_Status_PENDING_APPROVAL,
		UserRef:           umetav1.GetObjectReference(usr),
		ApprovalExpiresAt: pbutils.Timestamp(now.Add(time.Hour)),
	})
	assert.Equal(t, riskv1.Action_Status_PENDING_APPROVAL, e.reconcile(t, ctl, pending, now).Status.State)
	assert.Equal(t, riskv1.Action_Status_EXPIRED, e.reconcile(t, ctl, pending, now.Add(time.Hour)).Status.State)

	require.Nil(t, ctl.OnDelete(e.ctx, manual))
	_, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(manual)})
	assert.True(t, grpcerr.IsNotFound(err))
}

type fakeMainC struct {
	riskv1.MainServiceClient
	items []*riskv1.EntityRisk
	extra []*riskv1.EntityRisk
}

func (c *fakeMainC) GetEntityRisk(ctx context.Context,
	req *riskv1.GetEntityRiskRequest, opts ...grpc.CallOption) (*riskv1.EntityRisk, error) {
	for _, itm := range append(c.items, c.extra...) {
		if itm.EntityRef.Kind == req.EntityRef.Kind && itm.EntityRef.Uid == req.EntityRef.Uid {
			return itm, nil
		}
	}

	return nil, status.Error(codes.NotFound, "not found")
}

func (c *fakeMainC) ListEntityRisk(ctx context.Context,
	req *riskv1.ListEntityRiskOptions, opts ...grpc.CallOption) (*riskv1.EntityRiskList, error) {
	return &riskv1.EntityRiskList{
		Items:            c.items,
		ListResponseMeta: &metav1.ListResponseMeta{},
	}, nil
}

func TestPublisher(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	sess := e.createSession(t, usr)

	fakeC := &fakeMainC{
		items: []*riskv1.EntityRisk{
			{
				EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid},
				Level:     riskv1.Severity_HIGH,
				ExpiresAt: pbutils.Timestamp(now.Add(time.Hour)),
			},
			{
				EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindSession, Uid: sess.Metadata.Uid},
				Level:     riskv1.Severity_CRITICAL,
				ExpiresAt: pbutils.Timestamp(now.Add(time.Minute)),
			},
			{
				EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: "missing"},
				Level:     riskv1.Severity_LOW,
			},
		},
	}
	p := newPublisher(e.octeliumC, fakeC)

	getRisks := func() (*corev1.RiskState, *corev1.RiskState) {
		usrG, err := e.octeliumC.CoreC().GetUser(e.ctx, &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
		require.Nil(t, err)
		sessG, err := e.octeliumC.CoreC().GetSession(e.ctx, &rmetav1.GetOptions{Uid: sess.Metadata.Uid})
		require.Nil(t, err)
		return usrG.Status.Risk, sessG.Status.Risk
	}

	require.Nil(t, p.publish(e.ctx, now))
	usrRisk, sessRisk := getRisks()
	assert.Nil(t, usrRisk)
	assert.Nil(t, sessRisk)

	cc, err := e.octeliumC.RiskC().GetClusterConfig(e.ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)
	cc.Spec.Publication = &riskv1.ClusterConfig_Spec_Publication{IsEnabled: true}
	_, err = e.octeliumC.RiskC().UpdateClusterConfig(e.ctx, cc)
	require.Nil(t, err)

	require.Nil(t, p.publish(e.ctx, now))
	usrRisk, sessRisk = getRisks()
	require.NotNil(t, usrRisk)
	assert.Equal(t, corev1.RiskState_HIGH, usrRisk.Level)
	assert.Equal(t, now.Add(publishLease).Unix(), usrRisk.ExpiresAt.AsTime().Unix())
	require.NotNil(t, sessRisk)
	assert.Equal(t, corev1.RiskState_CRITICAL, sessRisk.Level)
	assert.Equal(t, now.Add(time.Minute).Unix(), sessRisk.ExpiresAt.AsTime().Unix())

	require.Nil(t, p.publish(e.ctx, now.Add(time.Minute)))
	usrRisk2, _ := getRisks()
	assert.Equal(t, usrRisk.UpdatedAt.AsTime(), usrRisk2.UpdatedAt.AsTime())

	require.Nil(t, p.publish(e.ctx, now.Add(4*time.Minute)))
	usrRisk2, _ = getRisks()
	assert.Equal(t, now.Add(4*time.Minute+publishLease).Unix(), usrRisk2.ExpiresAt.AsTime().Unix())

	fakeC.items = fakeC.items[:1]
	require.Nil(t, p.publish(e.ctx, now.Add(5*time.Minute)))
	usrRisk, sessRisk = getRisks()
	assert.NotNil(t, usrRisk)
	assert.Nil(t, sessRisk)

	cc, err = e.octeliumC.RiskC().GetClusterConfig(e.ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)
	cc.Spec.Publication.IsEnabled = false
	_, err = e.octeliumC.RiskC().UpdateClusterConfig(e.ctx, cc)
	require.Nil(t, err)

	require.Nil(t, p.publish(e.ctx, now.Add(6*time.Minute)))
	usrRisk, _ = getRisks()
	assert.Nil(t, usrRisk)
	assert.Len(t, p.published, 0)
}

func TestNeedsRiskUpdate(t *testing.T) {
	now := time.Now()

	getRisk := func(level corev1.RiskState_Level, expiresAt time.Time) *corev1.RiskState {
		return &corev1.RiskState{
			Level:     level,
			ExpiresAt: pbutils.Timestamp(expiresAt),
		}
	}

	cur := getRisk(corev1.RiskState_HIGH, now.Add(time.Minute))

	assert.False(t, needsRiskUpdate(nil, nil, now))
	assert.True(t, needsRiskUpdate(cur, nil, now))
	assert.True(t, needsRiskUpdate(nil, cur, now))
	assert.True(t, needsRiskUpdate(cur, getRisk(corev1.RiskState_LOW, now.Add(time.Minute)), now))
	assert.False(t, needsRiskUpdate(cur, getRisk(corev1.RiskState_HIGH, now.Add(time.Minute)), now))
	assert.True(t, needsRiskUpdate(cur, getRisk(corev1.RiskState_HIGH, now.Add(30*time.Second)), now))
	assert.True(t, needsRiskUpdate(cur, getRisk(corev1.RiskState_HIGH, now.Add(5*time.Minute)), now))
	assert.False(t, needsRiskUpdate(getRisk(corev1.RiskState_HIGH, now.Add(4*time.Minute)),
		getRisk(corev1.RiskState_HIGH, now.Add(5*time.Minute)), now))
}

func newRestrictAction(e *tstEnv, t *testing.T, usr *corev1.User) *riskv1.Action {
	return e.createAction(t, &riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RestrictAccess_{
			RestrictAccess: &riskv1.Action_Spec_RestrictAccess{},
		},
	}, &riskv1.Action_Status{
		State:   riskv1.Action_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
}

func TestActionStaleSnapshot(t *testing.T) {
	e := newTstEnv(t)
	ctl := NewActionController(e.octeliumC)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	original := newRestrictAction(e, t, usr)

	action := e.reconcile(t, ctl, original, now)
	require.Equal(t, riskv1.Action_Status_APPLIED, action.Status.State)

	action.Status.State = riskv1.Action_Status_REVERTING
	_, err := e.octeliumC.RiskC().UpdateAction(e.ctx, action)
	require.Nil(t, err)
	require.Equal(t, riskv1.Action_Status_REVERTED, e.reconcile(t, ctl, action, now).Status.State)

	require.Nil(t, ctl.Reconcile(e.ctx, original, now))
	_, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(original)})
	assert.True(t, grpcerr.IsNotFound(err))

	action, err = e.octeliumC.RiskC().GetAction(e.ctx, &rmetav1.GetOptions{Uid: original.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Action_Status_REVERTED, action.Status.State)

	require.Nil(t, ctl.Reconcile(e.ctx, &riskv1.Action{
		Metadata: &metav1.Metadata{Uid: "5f9b2c57-3a46-4f43-9a37-4a3a8f6c1c11"},
		Status:   &riskv1.Action_Status{State: riskv1.Action_Status_APPROVED},
	}, now))
}

func TestActionRetryExistingTrigger(t *testing.T) {
	e := newTstEnv(t)
	ctl := NewActionController(e.octeliumC)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	action := newRestrictAction(e, t, usr)

	pt, err := ctl.buildPolicyTrigger(e.ctx, action, now.Add(time.Hour))
	require.Nil(t, err)
	pt, err = e.octeliumC.CoreC().CreatePolicyTrigger(e.ctx, pt)
	require.Nil(t, err)

	action = e.reconcile(t, ctl, action, now.Add(5*time.Minute))
	require.Equal(t, riskv1.Action_Status_APPLIED, action.Status.State)
	assert.Equal(t, now.Add(time.Hour).UnixMicro(), action.Status.ExpiresAt.AsTime().UnixMicro())
	assert.Equal(t, pt.Metadata.Uid, action.Status.PolicyTriggerRef.Uid)
	assert.Equal(t, pt.Metadata.CreatedAt.AsTime(), action.Status.AppliedAt.AsTime())
}

func TestActionSweep(t *testing.T) {
	e := newTstEnv(t)
	ctl := NewActionController(e.octeliumC)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	pending := e.createAction(t, &riskv1.Action_Spec{
		Type: &riskv1.Action_Spec_RestrictAccess_{
			RestrictAccess: &riskv1.Action_Spec_RestrictAccess{},
		},
	}, &riskv1.Action_Status{
		State:             riskv1.Action_Status_PENDING_APPROVAL,
		UserRef:           umetav1.GetObjectReference(usr),
		ApprovalExpiresAt: pbutils.Timestamp(now),
	})
	approved := newRestrictAction(e, t, usr)

	require.Nil(t, ctl.sweep(e.ctx, now))

	pending, err := e.octeliumC.RiskC().GetAction(e.ctx, &rmetav1.GetOptions{Uid: pending.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Action_Status_EXPIRED, pending.Status.State)

	approved, err = e.octeliumC.RiskC().GetAction(e.ctx, &rmetav1.GetOptions{Uid: approved.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Action_Status_APPLIED, approved.Status.State)
}

func TestPublisherRecheck(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	item := &riskv1.EntityRisk{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid},
		Level:     riskv1.Severity_HIGH,
		ExpiresAt: pbutils.Timestamp(now.Add(time.Hour)),
	}
	fakeC := &fakeMainC{items: []*riskv1.EntityRisk{item}}
	p := newPublisher(e.octeliumC, fakeC)

	cc, err := e.octeliumC.RiskC().GetClusterConfig(e.ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)
	cc.Spec.Publication = &riskv1.ClusterConfig_Spec_Publication{IsEnabled: true}
	_, err = e.octeliumC.RiskC().UpdateClusterConfig(e.ctx, cc)
	require.Nil(t, err)

	getRisk := func() *corev1.RiskState {
		usrG, err := e.octeliumC.CoreC().GetUser(e.ctx, &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
		require.Nil(t, err)
		return usrG.Status.Risk
	}

	require.Nil(t, p.publish(e.ctx, now))
	require.NotNil(t, getRisk())

	fakeC.items, fakeC.extra = nil, []*riskv1.EntityRisk{item}
	require.Nil(t, p.publish(e.ctx, now.Add(time.Second)))
	assert.NotNil(t, getRisk())
	assert.Len(t, p.published, 1)

	fakeC.extra = nil
	require.Nil(t, p.publish(e.ctx, now.Add(2*time.Second)))
	assert.Nil(t, getRisk())
	assert.Len(t, p.published, 0)
}
