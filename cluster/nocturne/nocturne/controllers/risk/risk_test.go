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
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/apis/rsc/rriskv1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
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

func newRestrictSpec(ref *metav1.ObjectReference, services ...*metav1.ObjectReference) *riskv1.ResponseAction_Spec {
	return &riskv1.ResponseAction_Spec{
		EntityRef: ref,
		Effect: &riskv1.ResponseAction_Spec_Effect{
			Type: &riskv1.ResponseAction_Spec_Effect_RestrictAccess_{
				RestrictAccess: &riskv1.ResponseAction_Spec_Effect_RestrictAccess{
					ServiceRefs: services,
					AllServices: len(services) == 0,
				},
			},
		},
	}
}

func newRevokeSpec(ref *metav1.ObjectReference) *riskv1.ResponseAction_Spec {
	return &riskv1.ResponseAction_Spec{
		EntityRef: ref,
		Effect: &riskv1.ResponseAction_Spec_Effect{
			Type: &riskv1.ResponseAction_Spec_Effect_RevokeSessions_{
				RevokeSessions: &riskv1.ResponseAction_Spec_Effect_RevokeSessions{},
			},
		},
	}
}

func newReauthSpec(ref *metav1.ObjectReference) *riskv1.ResponseAction_Spec {
	return &riskv1.ResponseAction_Spec{
		EntityRef: ref,
		Effect: &riskv1.ResponseAction_Spec_Effect{
			Type: &riskv1.ResponseAction_Spec_Effect_RequireReauthentication_{
				RequireReauthentication: &riskv1.ResponseAction_Spec_Effect_RequireReauthentication{},
			},
		},
	}
}

func (e *tstEnv) createAction(t *testing.T, spec *riskv1.ResponseAction_Spec, status *riskv1.ResponseAction_Status) *riskv1.ResponseAction {
	t.Helper()

	ret, err := e.octeliumC.RiskC().CreateResponseAction(e.ctx, &riskv1.ResponseAction{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   spec,
		Status: status,
	})
	require.Nil(t, err)

	return ret
}

func (e *tstEnv) reconcile(t *testing.T, ctl *ActionController, itm *riskv1.ResponseAction, now time.Time) *riskv1.ResponseAction {
	t.Helper()

	itm, err := e.octeliumC.RiskC().GetResponseAction(e.ctx, &rmetav1.GetOptions{Uid: itm.Metadata.Uid})
	require.Nil(t, err)
	require.Nil(t, ctl.Reconcile(e.ctx, itm, now))

	ret, err := e.octeliumC.RiskC().GetResponseAction(e.ctx, &rmetav1.GetOptions{Uid: itm.Metadata.Uid})
	require.Nil(t, err)

	return ret
}

func TestActionRestrictAccess(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)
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

	action := e.createAction(t, newRestrictSpec(umetav1.GetObjectReference(sess), umetav1.GetObjectReference(svc)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})

	action = e.reconcile(t, ctl, action, now)
	require.Equal(t, riskv1.ResponseAction_Status_APPLIED, action.Status.State, action.Status.Message)
	assert.Equal(t, now.Add(time.Hour).Unix(), action.Status.ExpiresAt.AsTime().Unix())

	pt, err := e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(action)})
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

	assert.Equal(t, riskv1.ResponseAction_Status_APPLIED, e.reconcile(t, ctl, action, now.Add(time.Minute)).Status.State)

	action = e.reconcile(t, ctl, action, now.Add(time.Hour))
	assert.Equal(t, riskv1.ResponseAction_Status_COMPLETED, action.Status.State)
	_, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: pt.Metadata.Name})
	assert.True(t, grpcerr.IsNotFound(err))

	reverted := e.createAction(t, newRestrictSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	reverted = e.reconcile(t, ctl, reverted, now)
	require.Equal(t, riskv1.ResponseAction_Status_APPLIED, reverted.Status.State)

	pt, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(reverted)})
	require.Nil(t, err)
	assert.Equal(t, usr.Metadata.Uid, pt.Status.PreCondition.GetAll().Of[0].GetUserRef().Uid)
	assert.Len(t, pt.Status.PreCondition.GetAll().Of, 2)

	reverted.Status.State = riskv1.ResponseAction_Status_REVERTING
	_, err = e.octeliumC.RiskC().UpdateResponseAction(e.ctx, reverted)
	require.Nil(t, err)
	reverted = e.reconcile(t, ctl, reverted, now)
	assert.Equal(t, riskv1.ResponseAction_Status_REVERTED, reverted.Status.State)
	_, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: pt.Metadata.Name})
	assert.True(t, grpcerr.IsNotFound(err))

	missing := e.createAction(t, newRestrictSpec(umetav1.GetObjectReference(usr),
		&metav1.ObjectReference{Uid: "5f9b2c57-3a46-4f43-9a37-4a3a8f6c1c11"}), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	missing = e.reconcile(t, ctl, missing, now)
	assert.Equal(t, riskv1.ResponseAction_Status_FAILED, missing.Status.State)
}

func TestActionSessionActions(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	sess := e.createSession(t, usr)

	reauth := e.createAction(t, newReauthSpec(umetav1.GetObjectReference(sess)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	reauth = e.reconcile(t, ctl, reauth, now)
	assert.Equal(t, riskv1.ResponseAction_Status_FAILED, reauth.Status.State)
	assert.Equal(t, "The User has no registered Authenticator", reauth.Status.Message)

	_, err := e.octeliumC.CoreC().CreateAuthenticator(e.ctx, &corev1.Authenticator{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &corev1.Authenticator_Spec{
			State: corev1.Authenticator_Spec_ACTIVE,
		},
		Status: &corev1.Authenticator_Status{
			Type:         corev1.Authenticator_Status_TOTP,
			UserRef:      umetav1.GetObjectReference(usr),
			IsRegistered: true,
		},
	})
	require.Nil(t, err)

	reauth = e.createAction(t, reauth.Spec, &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	reauth = e.reconcile(t, ctl, reauth, now)
	assert.Equal(t, riskv1.ResponseAction_Status_COMPLETED, reauth.Status.State)

	sessG, err := e.octeliumC.CoreC().GetSession(e.ctx, &rmetav1.GetOptions{Uid: sess.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, corev1.Session_Status_AUTHENTICATION_REQUIRED, sessG.Status.AuthenticatorAction)
	assert.Equal(t, reauth.Metadata.Uid, sessG.Status.AuthenticatorRequirement.OwnerRef.Uid)
	assert.Equal(t, uriskv1.KindResponseAction, sessG.Status.AuthenticatorRequirement.OwnerRef.Kind)
	assert.True(t, sessG.Status.AuthenticatorRequirement.CreatedAt.IsValid())

	revoke := e.createAction(t, newRevokeSpec(umetav1.GetObjectReference(sess)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	revoke = e.reconcile(t, ctl, revoke, now)
	assert.Equal(t, riskv1.ResponseAction_Status_COMPLETED, revoke.Status.State)

	_, err = e.octeliumC.CoreC().GetSession(e.ctx, &rmetav1.GetOptions{Uid: sess.Metadata.Uid})
	assert.True(t, grpcerr.IsNotFound(err))

	wl := e.createUser(t, corev1.User_Spec_WORKLOAD)
	wlReauth := e.createAction(t, newReauthSpec(umetav1.GetObjectReference(e.createSession(t, wl))), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(wl),
	})
	assert.Equal(t, riskv1.ResponseAction_Status_FAILED, e.reconcile(t, ctl, wlReauth, now).Status.State)
}

func TestActionProtectionAndApproval(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)
	now := time.Now()

	cc, err := e.octeliumC.RiskC().GetClusterConfig(e.ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)
	cc.Spec.Response = &riskv1.ClusterConfig_Spec_Response{
		ProtectedGroupRefs: []*metav1.ObjectReference{{Name: "break-glass"}},
	}
	_, err = e.octeliumC.RiskC().UpdateClusterConfig(e.ctx, cc)
	require.Nil(t, err)

	usr := e.createUser(t, corev1.User_Spec_HUMAN, "break-glass")
	spec := newRestrictSpec(umetav1.GetObjectReference(usr))

	automatic := e.createAction(t, spec, &riskv1.ResponseAction_Status{
		State:             riskv1.ResponseAction_Status_APPROVED,
		UserRef:           umetav1.GetObjectReference(usr),
		ResponsePolicyRef: umetav1.GetObjectReference(e.createPolicy(t)),
	})
	automatic = e.reconcile(t, ctl, automatic, now)
	assert.Equal(t, riskv1.ResponseAction_Status_FAILED, automatic.Status.State)
	assert.Equal(t, "The User is protected", automatic.Status.Message)

	manual := e.createAction(t, spec, &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	manual = e.reconcile(t, ctl, manual, now)
	assert.Equal(t, riskv1.ResponseAction_Status_FAILED, manual.Status.State)
	assert.Equal(t, "The User is protected", manual.Status.Message)

	pending := e.createAction(t, spec, &riskv1.ResponseAction_Status{
		State:             riskv1.ResponseAction_Status_PENDING_APPROVAL,
		UserRef:           umetav1.GetObjectReference(usr),
		ApprovalExpiresAt: pbutils.Timestamp(now.Add(time.Hour)),
	})
	assert.Equal(t, riskv1.ResponseAction_Status_PENDING_APPROVAL, e.reconcile(t, ctl, pending, now).Status.State)
	assert.Equal(t, riskv1.ResponseAction_Status_EXPIRED, e.reconcile(t, ctl, pending, now.Add(time.Hour)).Status.State)

	require.Nil(t, ctl.OnDelete(e.ctx, manual))
	_, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(manual)})
	assert.True(t, grpcerr.IsNotFound(err))
}

type fakeMainC struct {
	riskv1.MainServiceClient
	items      []*riskv1.EntityRisk
	extra      []*riskv1.EntityRisk
	detections []*riskv1.Detection
	err        error
	onGet      func()
}

func (c *fakeMainC) GetDetection(ctx context.Context,
	req *metav1.GetOptions, opts ...grpc.CallOption) (*riskv1.Detection, error) {
	if c.onGet != nil {
		c.onGet()
	}
	if c.err != nil {
		return nil, c.err
	}
	for _, itm := range c.detections {
		if itm.Metadata.Uid == req.Uid {
			return itm, nil
		}
	}

	return nil, grpcutils.NotFound("not found")
}

func (c *fakeMainC) GetEntityRisk(ctx context.Context,
	req *riskv1.GetEntityRiskRequest, opts ...grpc.CallOption) (*riskv1.EntityRisk, error) {
	if c.err != nil {
		return nil, c.err
	}
	for _, itm := range append(c.items, c.extra...) {
		if itm.EntityRef.Kind == req.EntityRef.Kind && itm.EntityRef.Uid == req.EntityRef.Uid {
			return itm, nil
		}
	}

	return &riskv1.EntityRisk{EntityRef: req.EntityRef}, nil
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
				Level:     corev1.RiskState_HIGH,
				Score:     65,
				ExpiresAt: pbutils.Timestamp(now.Add(time.Hour)),
			},
			{
				EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindSession, Uid: sess.Metadata.Uid},
				Level:     corev1.RiskState_CRITICAL,
				Score:     90,
				ExpiresAt: pbutils.Timestamp(now.Add(time.Minute)),
			},
			{
				EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: "5f9b2c57-3a46-4f43-9a37-4a3a8f6c1c11"},
				Level:     corev1.RiskState_LOW,
				Score:     15,
				ExpiresAt: pbutils.Timestamp(now.Add(time.Hour)),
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

	setPublication := func(isDisabled bool) {
		cc, err := e.octeliumC.RiskC().GetClusterConfig(e.ctx, &rmetav1.GetOptions{Name: "default"})
		require.Nil(t, err)
		cc.Spec.Publication = &riskv1.ClusterConfig_Spec_Publication{IsDisabled: isDisabled}
		_, err = e.octeliumC.RiskC().UpdateClusterConfig(e.ctx, cc)
		require.Nil(t, err)
	}

	require.Nil(t, p.publish(e.ctx, now))
	usrRisk, sessRisk := getRisks()
	require.NotNil(t, usrRisk)
	assert.Equal(t, corev1.RiskState_HIGH, usrRisk.Level)
	assert.Equal(t, uint32(65), usrRisk.Score)
	assert.Equal(t, now.Add(time.Hour).Unix(), usrRisk.ExpiresAt.AsTime().Unix())
	require.NotNil(t, sessRisk)
	assert.Equal(t, corev1.RiskState_CRITICAL, sessRisk.Level)
	assert.Equal(t, now.Add(time.Minute).Unix(), sessRisk.ExpiresAt.AsTime().Unix())

	require.Nil(t, p.publish(e.ctx, now.Add(20*time.Minute)))
	usrRisk2, _ := getRisks()
	assert.Equal(t, usrRisk.UpdatedAt.AsTime(), usrRisk2.UpdatedAt.AsTime())

	fakeC.items = fakeC.items[:1]
	require.Nil(t, p.publish(e.ctx, now.Add(25*time.Minute)))
	usrRisk, sessRisk = getRisks()
	assert.NotNil(t, usrRisk)
	assert.Nil(t, sessRisk)

	setPublication(true)
	require.Nil(t, p.publish(e.ctx, now.Add(26*time.Minute)))
	usrRisk, _ = getRisks()
	assert.Nil(t, usrRisk)
	assert.Len(t, p.published, 0)

	setPublication(false)
	require.Nil(t, p.publish(e.ctx, now.Add(27*time.Minute)))
	usrRisk, _ = getRisks()
	assert.NotNil(t, usrRisk)

	fakeC.items = nil
	require.Nil(t, newPublisher(e.octeliumC, fakeC).publish(e.ctx, now.Add(28*time.Minute)))
	usrRisk, _ = getRisks()
	assert.Nil(t, usrRisk)
}

func TestPublisherWrites(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	item := &riskv1.EntityRisk{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid},
		Level:     corev1.RiskState_HIGH,
		Score:     65,
	}
	p := newPublisher(e.octeliumC, &fakeMainC{items: []*riskv1.EntityRisk{item}})

	writes := 0
	resourceVersion := usr.Metadata.ResourceVersion
	for at := now; at.Before(now.Add(24 * time.Hour)); at = at.Add(5 * time.Minute) {
		item.ExpiresAt = pbutils.Timestamp(at.Add(24 * time.Hour))
		require.Nil(t, p.publish(e.ctx, at))

		usrG, err := e.octeliumC.CoreC().GetUser(e.ctx, &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
		require.Nil(t, err)
		require.True(t, usrG.Status.Risk.ExpiresAt.AsTime().After(at.Add(11*time.Hour)))
		if usrG.Metadata.ResourceVersion != resourceVersion {
			writes++
			resourceVersion = usrG.Metadata.ResourceVersion
		}
	}

	assert.Equal(t, 2, writes)
}

func setScoreExpiresAt(item *riskv1.EntityRisk, at time.Time) {
	item.ScoreExpiresAt = pbutils.Timestamp(at)
	item.Contributions = []*riskv1.EntityRisk_Contribution{
		{
			Score:          item.Score,
			Points:         item.Score,
			Level:          item.Level,
			ScoreExpiresAt: item.ScoreExpiresAt,
		},
	}
}

func TestPublisherConfirmed(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	item := &riskv1.EntityRisk{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid},
		Level:     corev1.RiskState_HIGH,
		Score:     65,
		ExpiresAt: pbutils.Timestamp(now.Add(2 * time.Hour)),
	}
	setScoreExpiresAt(item, now.Add(2*time.Hour))
	fakeC := &fakeMainC{items: []*riskv1.EntityRisk{item}}
	p := newPublisher(e.octeliumC, fakeC)

	publish := func(at time.Time) *corev1.User {
		require.Nil(t, p.publish(e.ctx, at))
		ret, err := e.octeliumC.CoreC().GetUser(e.ctx, &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
		require.Nil(t, err)
		return ret
	}

	assert.Equal(t, now.Add(2*time.Hour).Unix(), publish(now).Status.Risk.ExpiresAt.AsTime().Unix())

	item.ScoreExpiresAt, item.ExpiresAt, item.Contributions[0].ScoreExpiresAt = nil, nil, nil
	usrG := publish(now)
	assert.Equal(t, now.Add(30*24*time.Hour).Unix(), usrG.Status.Risk.ExpiresAt.AsTime().Unix())

	writes := 0
	resourceVersion := usrG.Metadata.ResourceVersion
	for at := now; at.Before(now.Add(60 * 24 * time.Hour)); at = at.Add(6 * time.Hour) {
		usrG = publish(at)
		require.True(t, usrG.Status.Risk.ExpiresAt.AsTime().After(at.Add(14*24*time.Hour)))
		if usrG.Metadata.ResourceVersion != resourceVersion {
			writes++
			resourceVersion = usrG.Metadata.ResourceVersion
		}
	}
	assert.Equal(t, 3, writes)

	now = now.Add(60 * 24 * time.Hour)
	setScoreExpiresAt(item, now.Add(time.Hour))
	assert.Equal(t, now.Add(time.Hour+publishScoreGrace).Unix(), publish(now).Status.Risk.ExpiresAt.AsTime().Unix())

	fakeC.items = nil
	assert.Nil(t, publish(now.Add(publishInterval)).Status.Risk)
}

func TestNeedsRiskUpdate(t *testing.T) {
	now := time.Now()

	getRisk := func(level corev1.RiskState_Level, expiresAt time.Time) *corev1.RiskState {
		return &corev1.RiskState{
			Level:     level,
			Score:     65,
			ExpiresAt: pbutils.Timestamp(expiresAt),
		}
	}

	cur := getRisk(corev1.RiskState_HIGH, now.Add(time.Hour))
	lower := getRisk(corev1.RiskState_HIGH, now.Add(time.Hour))
	lower.Score = 51
	assert.True(t, needsRiskUpdate(cur, lower, now))

	assert.False(t, needsRiskUpdate(nil, nil, now))
	assert.True(t, needsRiskUpdate(cur, nil, now))
	assert.True(t, needsRiskUpdate(nil, cur, now))
	assert.True(t, needsRiskUpdate(cur, getRisk(corev1.RiskState_LOW, now.Add(time.Hour)), now))
	assert.False(t, needsRiskUpdate(cur, getRisk(corev1.RiskState_HIGH, now.Add(time.Hour)), now))
	assert.False(t, needsRiskUpdate(cur, getRisk(corev1.RiskState_HIGH, now.Add(59*time.Minute+30*time.Second)), now))
	assert.True(t, needsRiskUpdate(cur, getRisk(corev1.RiskState_HIGH, now.Add(50*time.Minute)), now))
	assert.False(t, needsRiskUpdate(cur, getRisk(corev1.RiskState_HIGH, now.Add(110*time.Minute)), now))
	assert.True(t, needsRiskUpdate(cur, getRisk(corev1.RiskState_HIGH, now.Add(130*time.Minute)), now))
	assert.True(t, needsRiskUpdate(cur, getRisk(corev1.RiskState_HIGH, now.Add(3*time.Hour)), now.Add(2*time.Hour)))
}

func newRestrictAction(e *tstEnv, t *testing.T, usr *corev1.User) *riskv1.ResponseAction {
	return e.createAction(t, newRestrictSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
}

func TestActionStaleSnapshot(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	original := newRestrictAction(e, t, usr)

	action := e.reconcile(t, ctl, original, now)
	require.Equal(t, riskv1.ResponseAction_Status_APPLIED, action.Status.State)

	action.Status.State = riskv1.ResponseAction_Status_REVERTING
	_, err := e.octeliumC.RiskC().UpdateResponseAction(e.ctx, action)
	require.Nil(t, err)
	require.Equal(t, riskv1.ResponseAction_Status_REVERTED, e.reconcile(t, ctl, action, now).Status.State)

	require.Nil(t, ctl.Reconcile(e.ctx, original, now))
	_, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(original)})
	assert.True(t, grpcerr.IsNotFound(err))

	action, err = e.octeliumC.RiskC().GetResponseAction(e.ctx, &rmetav1.GetOptions{Uid: original.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_REVERTED, action.Status.State)

	require.Nil(t, ctl.Reconcile(e.ctx, &riskv1.ResponseAction{
		Metadata: &metav1.Metadata{Uid: "5f9b2c57-3a46-4f43-9a37-4a3a8f6c1c11"},
		Status:   &riskv1.ResponseAction_Status{State: riskv1.ResponseAction_Status_APPROVED},
	}, now))
}

func TestActionRetryExistingTrigger(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	action := e.createAction(t, newRestrictSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:     riskv1.ResponseAction_Status_APPLYING,
		UserRef:   umetav1.GetObjectReference(usr),
		StartedAt: pbutils.Timestamp(now),
	})

	pt, err := ctl.buildPolicyTrigger(e.ctx, action, now.Add(time.Hour))
	require.Nil(t, err)
	_, err = e.octeliumC.CoreC().CreatePolicyTrigger(e.ctx, pt)
	require.Nil(t, err)

	action = e.reconcile(t, ctl, action, now.Add(5*time.Minute))
	require.Equal(t, riskv1.ResponseAction_Status_APPLIED, action.Status.State)
	assert.Equal(t, now.Add(time.Hour).UnixMicro(), action.Status.ExpiresAt.AsTime().UnixMicro())
	assert.Equal(t, now.UnixMicro(), action.Status.AppliedAt.AsTime().UnixMicro())
	assert.Equal(t, now.UnixMicro(), action.Status.StartedAt.AsTime().UnixMicro())
}

func TestActionSweep(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	pending := e.createAction(t, newRestrictSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:             riskv1.ResponseAction_Status_PENDING_APPROVAL,
		UserRef:           umetav1.GetObjectReference(usr),
		ApprovalExpiresAt: pbutils.Timestamp(now),
	})
	approved := newRestrictAction(e, t, usr)

	require.Nil(t, ctl.sweep(e.ctx, now))

	pending, err := e.octeliumC.RiskC().GetResponseAction(e.ctx, &rmetav1.GetOptions{Uid: pending.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_EXPIRED, pending.Status.State)

	approved, err = e.octeliumC.RiskC().GetResponseAction(e.ctx, &rmetav1.GetOptions{Uid: approved.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_APPLIED, approved.Status.State)
}

func TestPublisherRecheck(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	item := &riskv1.EntityRisk{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid},
		Level:     corev1.RiskState_HIGH,
		Score:     65,
		ExpiresAt: pbutils.Timestamp(now.Add(time.Hour)),
	}
	fakeC := &fakeMainC{items: []*riskv1.EntityRisk{item}}
	p := newPublisher(e.octeliumC, fakeC)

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

func TestActionUserSessions(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	other := e.createSession(t, e.createUser(t, corev1.User_Spec_HUMAN))
	var sessions []*corev1.Session
	for range 3 {
		sessions = append(sessions, e.createSession(t, usr))
	}
	now := time.Now()

	_, err := e.octeliumC.CoreC().CreateAuthenticator(e.ctx, &corev1.Authenticator{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &corev1.Authenticator_Spec{
			State: corev1.Authenticator_Spec_ACTIVE,
		},
		Status: &corev1.Authenticator_Status{
			Type:         corev1.Authenticator_Status_TOTP,
			UserRef:      umetav1.GetObjectReference(usr),
			IsRegistered: true,
		},
	})
	require.Nil(t, err)

	reauth := e.createAction(t, newReauthSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	assert.Equal(t, riskv1.ResponseAction_Status_COMPLETED, e.reconcile(t, ctl, reauth, now).Status.State)
	for _, sess := range sessions {
		sess, err := e.octeliumC.CoreC().GetSession(e.ctx, &rmetav1.GetOptions{Uid: sess.Metadata.Uid})
		require.Nil(t, err)
		assert.Equal(t, corev1.Session_Status_AUTHENTICATION_REQUIRED, sess.Status.AuthenticatorAction)
	}

	revoke := e.createAction(t, newRevokeSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	assert.Equal(t, riskv1.ResponseAction_Status_COMPLETED, e.reconcile(t, ctl, revoke, now).Status.State)
	for _, sess := range sessions {
		_, err := e.octeliumC.CoreC().GetSession(e.ctx, &rmetav1.GetOptions{Uid: sess.Metadata.Uid})
		assert.True(t, grpcerr.IsNotFound(err))
	}

	other, err = e.octeliumC.CoreC().GetSession(e.ctx, &rmetav1.GetOptions{Uid: other.Metadata.Uid})
	require.Nil(t, err)
	assert.NotEqual(t, corev1.Session_Status_AUTHENTICATION_REQUIRED, other.Status.AuthenticatorAction)
}

func TestActionRestrictTargets(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	ns, err := e.octeliumC.CoreC().GetNamespace(e.ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)

	spec := newRestrictSpec(umetav1.GetObjectReference(usr),
		&metav1.ObjectReference{Uid: "5f9b2c57-3a46-4f43-9a37-4a3a8f6c1c11"})
	spec.Effect.GetRestrictAccess().NamespaceRefs = []*metav1.ObjectReference{umetav1.GetObjectReference(ns)}
	action := e.createAction(t, spec, &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	action = e.reconcile(t, ctl, action, time.Now())
	require.Equal(t, riskv1.ResponseAction_Status_APPLIED, action.Status.State, action.Status.Message)

	pt, err := e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(action)})
	require.Nil(t, err)
	targets := pt.Status.PreCondition.GetAll().Of[2].GetAny().Of
	require.Len(t, targets, 1)
	assert.Equal(t, ns.Metadata.Uid, targets[0].GetNamespaceRef().Uid)
}

func TestActionCleanup(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	create := func(state riskv1.ResponseAction_Status_State) *riskv1.ResponseAction {
		return e.createAction(t, newRestrictSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
			State:   state,
			UserRef: umetav1.GetObjectReference(usr),
		})
	}

	ended := create(riskv1.ResponseAction_Status_COMPLETED)
	applied := create(riskv1.ResponseAction_Status_APPLIED)

	getCount := func() int {
		itemList, err := e.octeliumC.RiskC().ListResponseAction(e.ctx, &rmetav1.ListOptions{})
		require.Nil(t, err)
		return len(itemList.Items)
	}

	require.Nil(t, ctl.cleanup(e.ctx, now.Add(actionRetention-time.Hour)))
	assert.Equal(t, 2, getCount())

	require.Nil(t, ctl.cleanup(e.ctx, now.Add(actionRetention+time.Hour)))
	assert.Equal(t, 1, getCount())

	_, err := e.octeliumC.RiskC().GetResponseAction(e.ctx, &rmetav1.GetOptions{Uid: ended.Metadata.Uid})
	assert.True(t, grpcerr.IsNotFound(err))
	_, err = e.octeliumC.RiskC().GetResponseAction(e.ctx, &rmetav1.GetOptions{Uid: applied.Metadata.Uid})
	assert.Nil(t, err)
}

func (e *tstEnv) createAuthenticator(t *testing.T, usr *corev1.User) *corev1.Authenticator {
	t.Helper()

	ret, err := e.octeliumC.CoreC().CreateAuthenticator(e.ctx, &corev1.Authenticator{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &corev1.Authenticator_Spec{
			State: corev1.Authenticator_Spec_ACTIVE,
		},
		Status: &corev1.Authenticator_Status{
			Type:         corev1.Authenticator_Status_TOTP,
			UserRef:      umetav1.GetObjectReference(usr),
			IsRegistered: true,
		},
	})
	require.Nil(t, err)

	return ret
}

func TestActionRetryRevokeSessions(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)

	usr := e.createUser(t, corev1.User_Spec_HUMAN)

	hasSession := func(sess *corev1.Session) bool {
		_, err := e.octeliumC.CoreC().GetSession(e.ctx, &rmetav1.GetOptions{Uid: sess.Metadata.Uid})
		if err != nil {
			require.True(t, grpcerr.IsNotFound(err))
		}
		return err == nil
	}

	old := e.createSession(t, usr)
	startedAt := time.Now()
	fresh := e.createSession(t, usr)

	action := e.createAction(t, newRevokeSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:     riskv1.ResponseAction_Status_APPLYING,
		UserRef:   umetav1.GetObjectReference(usr),
		StartedAt: pbutils.Timestamp(startedAt),
	})
	action = e.reconcile(t, ctl, action, time.Now())
	assert.Equal(t, riskv1.ResponseAction_Status_COMPLETED, action.Status.State)
	assert.Equal(t, startedAt.UnixMicro(), action.Status.StartedAt.AsTime().UnixMicro())
	assert.False(t, hasSession(old))
	assert.True(t, hasSession(fresh))

	action = e.createAction(t, newRevokeSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	now := time.Now()
	afterStart := e.createSession(t, usr)

	action = e.reconcile(t, ctl, action, now)
	assert.Equal(t, riskv1.ResponseAction_Status_COMPLETED, action.Status.State)
	assert.Equal(t, now.UnixMicro(), action.Status.StartedAt.AsTime().UnixMicro())
	assert.False(t, hasSession(fresh))
	assert.True(t, hasSession(afterStart))
}

func TestActionRetryReauthentication(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	authn := e.createAuthenticator(t, usr)
	completed, outstanding := e.createSession(t, usr), e.createSession(t, usr)

	getSession := func(sess *corev1.Session) *corev1.Session {
		ret, err := e.octeliumC.CoreC().GetSession(e.ctx, &rmetav1.GetOptions{Uid: sess.Metadata.Uid})
		require.Nil(t, err)
		return ret
	}

	action := e.createAction(t, newReauthSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:     riskv1.ResponseAction_Status_APPLYING,
		UserRef:   umetav1.GetObjectReference(usr),
		StartedAt: pbutils.Now(),
	})
	require.Nil(t, ctl.apply(e.ctx, action, nil, true))

	completed = getSession(completed)
	require.Equal(t, corev1.Session_Status_AUTHENTICATION_REQUIRED, completed.Status.AuthenticatorAction)
	completed.Status.AuthenticatorAction = corev1.Session_Status_AUTHENTICATOR_ACTION_UNSET
	completed.Status.AuthenticatorRequirement = nil
	completed.Status.LastAuthentications = []*corev1.Session_Status_Authentication{
		{
			SetAt: pbutils.Now(),
			Info: &corev1.Session_Status_Authentication_Info{
				Type: corev1.Session_Status_Authentication_Info_AUTHENTICATOR,
				Details: &corev1.Session_Status_Authentication_Info_Authenticator_{
					Authenticator: &corev1.Session_Status_Authentication_Info_Authenticator{
						AuthenticatorRef: umetav1.GetObjectReference(authn),
					},
				},
			},
		},
	}
	completed.Status.Authentication = &corev1.Session_Status_Authentication{
		SetAt: pbutils.Now(),
		Info: &corev1.Session_Status_Authentication_Info{
			Type: corev1.Session_Status_Authentication_Info_REFRESH_TOKEN,
		},
	}
	_, err := e.octeliumC.CoreC().UpdateSession(e.ctx, completed)
	require.Nil(t, err)
	fresh := e.createSession(t, usr)

	assert.Equal(t, riskv1.ResponseAction_Status_COMPLETED, e.reconcile(t, ctl, action, time.Now()).Status.State)
	assert.Equal(t, corev1.Session_Status_AUTHENTICATOR_ACTION_UNSET, getSession(completed).Status.AuthenticatorAction)
	assert.Equal(t, corev1.Session_Status_AUTHENTICATOR_ACTION_UNSET, getSession(fresh).Status.AuthenticatorAction)
	assert.Equal(t, corev1.Session_Status_AUTHENTICATION_REQUIRED, getSession(outstanding).Status.AuthenticatorAction)

	action = e.createAction(t, newReauthSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	assert.Equal(t, riskv1.ResponseAction_Status_COMPLETED, e.reconcile(t, ctl, action, time.Now()).Status.State)
	assert.Equal(t, corev1.Session_Status_AUTHENTICATION_REQUIRED, getSession(completed).Status.AuthenticatorAction)
	assert.Equal(t, corev1.Session_Status_AUTHENTICATION_REQUIRED, getSession(fresh).Status.AuthenticatorAction)
}

func TestCanReauthenticate(t *testing.T) {
	const fido = corev1.Authenticator_Status_FIDO
	const totp = corev1.Authenticator_Status_TOTP
	const tpm = corev1.Authenticator_Status_TPM

	device := &metav1.ObjectReference{Uid: "device"}
	newAuthenticator := func(typ corev1.Authenticator_Status_Type) *corev1.Authenticator {
		ret := &corev1.Authenticator{
			Metadata: &metav1.Metadata{Uid: typ.String()},
			Spec:     &corev1.Authenticator_Spec{State: corev1.Authenticator_Spec_ACTIVE},
			Status:   &corev1.Authenticator_Status{Type: typ, IsRegistered: true},
		}
		if typ == tpm {
			ret.Status.DeviceRef = device
		}
		return ret
	}

	for _, tc := range []struct {
		name   string
		status *corev1.Session_Status
		types  []corev1.Authenticator_Status_Type
	}{
		{"browser", &corev1.Session_Status{Type: corev1.Session_Status_CLIENTLESS, IsBrowser: true},
			[]corev1.Authenticator_Status_Type{fido, totp}},
		{"bound browser", &corev1.Session_Status{Type: corev1.Session_Status_CLIENTLESS, IsBrowser: true,
			RequiredAuthenticatorRef: &metav1.ObjectReference{Uid: fido.String()}},
			[]corev1.Authenticator_Status_Type{fido}},
		{"passkey browser", &corev1.Session_Status{Type: corev1.Session_Status_CLIENTLESS, IsBrowser: true,
			InitialAuthentication: &corev1.Session_Status_Authentication{
				Info: &corev1.Session_Status_Authentication_Info{
					Type: corev1.Session_Status_Authentication_Info_AUTHENTICATOR,
					Details: &corev1.Session_Status_Authentication_Info_Authenticator_{
						Authenticator: &corev1.Session_Status_Authentication_Info_Authenticator{
							AuthenticatorRef: &metav1.ObjectReference{Uid: fido.String()},
							Type:             fido,
						},
					},
				},
			}}, []corev1.Authenticator_Status_Type{fido}},
		{"clientless", &corev1.Session_Status{Type: corev1.Session_Status_CLIENTLESS}, nil},
		{"client", &corev1.Session_Status{Type: corev1.Session_Status_CLIENT},
			[]corev1.Authenticator_Status_Type{totp}},
		{"client with a Device", &corev1.Session_Status{Type: corev1.Session_Status_CLIENT, DeviceRef: device},
			[]corev1.Authenticator_Status_Type{totp, tpm}},
		{"client with another Device", &corev1.Session_Status{Type: corev1.Session_Status_CLIENT,
			DeviceRef: &metav1.ObjectReference{Uid: "other"}},
			[]corev1.Authenticator_Status_Type{totp}},
		{"bound client", &corev1.Session_Status{Type: corev1.Session_Status_CLIENT, DeviceRef: device,
			RequiredAuthenticatorRef: &metav1.ObjectReference{Uid: tpm.String()}},
			[]corev1.Authenticator_Status_Type{tpm}},
		{"internal client", &corev1.Session_Status{Type: corev1.Session_Status_CLIENT, DeviceRef: device,
			InitialAuthentication: &corev1.Session_Status_Authentication{
				Info: &corev1.Session_Status_Authentication_Info{
					Type: corev1.Session_Status_Authentication_Info_INTERNAL,
				},
			}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var types []corev1.Authenticator_Status_Type
			for _, typ := range []corev1.Authenticator_Status_Type{fido, totp, tpm} {
				authn := newAuthenticator(typ)
				if canReauthenticate(&corev1.Session{Status: tc.status}, []*corev1.Authenticator{authn}) {
					types = append(types, typ)
				}

				authn.Spec.State = corev1.Authenticator_Spec_REJECTED
				assert.False(t, canReauthenticate(&corev1.Session{Status: tc.status}, []*corev1.Authenticator{authn}))

				authn = newAuthenticator(typ)
				authn.Status.IsRegistered = false
				assert.False(t, canReauthenticate(&corev1.Session{Status: tc.status}, []*corev1.Authenticator{authn}))
			}
			assert.Equal(t, tc.types, types)
		})
	}
}

func TestActionReauthenticationUnusable(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	e.createAuthenticator(t, usr)
	usable, enforced, internal := e.createSession(t, usr), e.createSession(t, usr), e.createSession(t, usr)

	getSession := func(sess *corev1.Session) *corev1.Session {
		ret, err := e.octeliumC.CoreC().GetSession(e.ctx, &rmetav1.GetOptions{Uid: sess.Metadata.Uid})
		require.Nil(t, err)
		return ret
	}

	enforced.Status.AuthenticatorAction = corev1.Session_Status_AUTHENTICATION_REQUIRED
	_, err := e.octeliumC.CoreC().UpdateSession(e.ctx, enforced)
	require.Nil(t, err)

	internal.Status.InitialAuthentication = &corev1.Session_Status_Authentication{
		SetAt: pbutils.Now(),
		Info: &corev1.Session_Status_Authentication_Info{
			Type: corev1.Session_Status_Authentication_Info_INTERNAL,
		},
	}
	_, err = e.octeliumC.CoreC().UpdateSession(e.ctx, internal)
	require.Nil(t, err)

	action := e.createAction(t, newReauthSpec(umetav1.GetObjectReference(internal)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	action = e.reconcile(t, ctl, action, time.Now())
	assert.Equal(t, riskv1.ResponseAction_Status_FAILED, action.Status.State)
	assert.Equal(t, "The Session cannot use any of the Authenticators of the User", action.Status.Message)

	action = e.createAction(t, newReauthSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	action = e.reconcile(t, ctl, action, time.Now())
	assert.Equal(t, riskv1.ResponseAction_Status_FAILED, action.Status.State)
	assert.Contains(t, action.Status.Message, "1 of 3 Sessions were not changed")

	for _, sess := range []*corev1.Session{usable, enforced} {
		sess = getSession(sess)
		assert.Equal(t, corev1.Session_Status_AUTHENTICATION_REQUIRED, sess.Status.AuthenticatorAction)
		assert.Equal(t, action.Metadata.Uid, sess.Status.AuthenticatorRequirement.GetOwnerRef().GetUid())
	}
	assert.Equal(t, corev1.Session_Status_AUTHENTICATOR_ACTION_UNSET, getSession(internal).Status.AuthenticatorAction)
	assert.Nil(t, getSession(internal).Status.AuthenticatorRequirement)
}

func TestActionResumeProtected(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	action := e.createAction(t, newRestrictSpec(umetav1.GetObjectReference(usr)), &riskv1.ResponseAction_Status{
		State:     riskv1.ResponseAction_Status_APPLYING,
		UserRef:   umetav1.GetObjectReference(usr),
		StartedAt: pbutils.Timestamp(now),
	})
	require.Nil(t, ctl.apply(e.ctx, action, nil, true))

	_, err := e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(action)})
	require.Nil(t, err)

	cc, err := e.octeliumC.RiskC().GetClusterConfig(e.ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)
	cc.Spec.Response = &riskv1.ClusterConfig_Spec_Response{
		ProtectedUserRefs: []*metav1.ObjectReference{umetav1.GetObjectReference(usr)},
	}
	_, err = e.octeliumC.RiskC().UpdateClusterConfig(e.ctx, cc)
	require.Nil(t, err)

	action = e.reconcile(t, ctl, action, now.Add(time.Minute))
	assert.Equal(t, riskv1.ResponseAction_Status_FAILED, action.Status.State)
	assert.Equal(t,
		"The User became protected while the ResponseAction was applied, it might be partially applied",
		action.Status.Message)
	_, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(action)})
	assert.True(t, grpcerr.IsNotFound(err))
}

func TestActionSessionOwner(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	sess := e.createSession(t, e.createUser(t, corev1.User_Spec_HUMAN))

	action := e.createAction(t, newRestrictSpec(umetav1.GetObjectReference(sess)), &riskv1.ResponseAction_Status{
		State:   riskv1.ResponseAction_Status_APPROVED,
		UserRef: umetav1.GetObjectReference(usr),
	})
	action = e.reconcile(t, ctl, action, now)
	assert.Equal(t, riskv1.ResponseAction_Status_FAILED, action.Status.State)
	assert.Equal(t, "The owner of the Session is not the User of the ResponseAction", action.Status.Message)

	det := &riskv1.Detection{
		Metadata: &metav1.Metadata{Uid: "det-1"},
		Status: &riskv1.Detection_Status{
			State:      riskv1.Detection_Status_ACTIVE,
			SessionRef: umetav1.GetObjectReference(sess),
		},
	}
	assert.NotNil(t, ctl.apply(e.ctx, &riskv1.ResponseAction{
		Metadata: action.Metadata,
		Spec:     newRestrictSpec(umetav1.GetObjectReference(usr)),
		Status: &riskv1.ResponseAction_Status{
			UserRef:   umetav1.GetObjectReference(usr),
			StartedAt: pbutils.Timestamp(now),
		},
	}, det, false))
}

type failListRiskC struct {
	rriskv1.ResourceServiceClient
	state riskv1.ResponseAction_Status_State
}

func (c *failListRiskC) ListResponseAction(ctx context.Context,
	req *rmetav1.ListOptions, opts ...grpc.CallOption) (*riskv1.ResponseActionList, error) {
	if len(req.Filters) == 1 && req.Filters[0].GetValue().GetStringValue() == c.state.String() {
		return nil, grpcutils.Internal("failed")
	}

	return c.ResourceServiceClient.ListResponseAction(ctx, req, opts...)
}

type failListOcteliumC struct {
	octeliumc.ClientInterface
	riskC *failListRiskC
}

func (c *failListOcteliumC) RiskC() rriskv1.ResourceServiceClient {
	return c.riskC
}

func TestActionSweepListError(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	approved := newRestrictAction(e, t, usr)

	ctl := newActionController(&failListOcteliumC{
		ClientInterface: e.octeliumC,
		riskC: &failListRiskC{
			ResourceServiceClient: e.octeliumC.RiskC(),
			state:                 riskv1.ResponseAction_Status_PENDING_APPROVAL,
		},
	}, nil)
	assert.NotNil(t, ctl.sweep(e.ctx, now))

	approved, err := e.octeliumC.RiskC().GetResponseAction(e.ctx, &rmetav1.GetOptions{Uid: approved.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_APPLIED, approved.Status.State)
}

type pagedCoreC struct {
	rcorev1.ResourceServiceClient
	maxItems int
}

func (c *pagedCoreC) ListUser(ctx context.Context,
	req *rmetav1.ListOptions, opts ...grpc.CallOption) (*corev1.UserList, error) {
	ret, err := c.ResourceServiceClient.ListUser(ctx, req, opts...)
	if err == nil && len(ret.Items) > c.maxItems {
		return nil, status.Error(codes.ResourceExhausted, "received message larger than max")
	}
	return ret, err
}

func (c *pagedCoreC) ListSession(ctx context.Context,
	req *rmetav1.ListOptions, opts ...grpc.CallOption) (*corev1.SessionList, error) {
	ret, err := c.ResourceServiceClient.ListSession(ctx, req, opts...)
	if err == nil && len(ret.Items) > c.maxItems {
		return nil, status.Error(codes.ResourceExhausted, "received message larger than max")
	}
	return ret, err
}

type pagedOcteliumC struct {
	octeliumc.ClientInterface
	coreC *pagedCoreC
}

func (c *pagedOcteliumC) CoreC() rcorev1.ResourceServiceClient {
	return c.coreC
}

func TestPublisherSyncMany(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	const count = publishPageSize + 5
	risk := &corev1.RiskState{
		Level:     corev1.RiskState_HIGH,
		ExpiresAt: pbutils.Timestamp(now.Add(time.Hour)),
	}
	for range count {
		usr := e.createUser(t, corev1.User_Spec_HUMAN)
		usr.Status.Risk = risk
		_, err := e.octeliumC.CoreC().UpdateUser(e.ctx, usr)
		require.Nil(t, err)
	}
	sess := e.createSession(t, e.createUser(t, corev1.User_Spec_HUMAN))
	sess.Status.Risk = risk
	_, err := e.octeliumC.CoreC().UpdateSession(e.ctx, sess)
	require.Nil(t, err)

	p := newPublisher(&pagedOcteliumC{
		ClientInterface: e.octeliumC,
		coreC: &pagedCoreC{
			ResourceServiceClient: e.octeliumC.CoreC(),
			maxItems:              publishPageSize,
		},
	}, &fakeMainC{})
	require.Nil(t, p.syncPublished(e.ctx, now))
	assert.Len(t, p.published, count+1)
	assert.NotNil(t, p.published[getKey(umetav1.GetObjectReference(sess))])
}

func (e *tstEnv) createPolicy(t *testing.T) *riskv1.ResponsePolicy {
	t.Helper()

	ret, err := e.octeliumC.RiskC().CreateResponsePolicy(e.ctx, &riskv1.ResponsePolicy{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &riskv1.ResponsePolicy_Spec{
			Mode: riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
			Condition: &riskv1.ResponsePolicy_Spec_Condition{
				Type: &riskv1.ResponsePolicy_Spec_Condition_MinSeverity{MinSeverity: riskv1.Severity_LOW},
			},
			Target: riskv1.EntityRisk_USER,
		},
		Status: &riskv1.ResponsePolicy_Status{},
	})
	require.Nil(t, err)

	return ret
}

func (e *tstEnv) setResponseDisabled(t *testing.T, isDisabled bool) {
	t.Helper()

	cc, err := e.octeliumC.RiskC().GetClusterConfig(e.ctx, &rmetav1.GetOptions{Name: "default"})
	require.Nil(t, err)
	cc.Spec.Response = &riskv1.ClusterConfig_Spec_Response{IsDisabled: isDisabled}
	_, err = e.octeliumC.RiskC().UpdateClusterConfig(e.ctx, cc)
	require.Nil(t, err)
}

func (e *tstEnv) createPolicyAction(t *testing.T, usr *corev1.User, policy *riskv1.ResponsePolicy,
	state riskv1.ResponseAction_Status_State, now time.Time) *riskv1.ResponseAction {
	t.Helper()

	spec := newRestrictSpec(umetav1.GetObjectReference(usr))
	spec.DetectionRef = &metav1.ObjectReference{Kind: uriskv1.KindDetection, Uid: "det-1"}

	return e.createAction(t, spec, &riskv1.ResponseAction_Status{
		State:             state,
		UserRef:           umetav1.GetObjectReference(usr),
		ResponsePolicyRef: umetav1.GetObjectReference(policy),
		ApprovalExpiresAt: pbutils.Timestamp(now.Add(time.Hour)),
	})
}

func TestActionCheckDetection(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	det := &riskv1.Detection{
		Metadata: &metav1.Metadata{Uid: "det-1"},
		Status:   &riskv1.Detection_Status{},
	}
	mainC := &fakeMainC{
		detections: []*riskv1.Detection{det},
	}
	ctl := newActionController(e.octeliumC, mainC)

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	policy := e.createPolicy(t)

	for _, tc := range []struct {
		name     string
		state    riskv1.Detection_Status_State
		isClosed bool
		uid      string
		isManual bool
		message  string
	}{
		{name: "active", state: riskv1.Detection_Status_ACTIVE},
		{name: "deleted", state: riskv1.Detection_Status_ACTIVE, uid: "det-2", message: "The Detection no longer exists"},
		{name: "partial", state: riskv1.Detection_Status_PARTIAL, message: "The Detection is PARTIAL"},
		{name: "expired", state: riskv1.Detection_Status_EXPIRED, message: "The Detection is EXPIRED"},
		{name: "retracted", state: riskv1.Detection_Status_RETRACTED, message: "The Detection is RETRACTED"},
		{name: "closed", state: riskv1.Detection_Status_CLOSED, isClosed: true, message: "The Detection has been closed"},
		{name: "reopened", state: riskv1.Detection_Status_ACTIVE, isClosed: true, message: "The Detection has been closed"},
		{name: "manual", state: riskv1.Detection_Status_RETRACTED, isManual: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			det.Status.State = tc.state
			det.Status.ClosedAt = nil
			if tc.isClosed {
				det.Status.ClosedAt = pbutils.Timestamp(now)
			}

			for _, state := range []riskv1.ResponseAction_Status_State{
				riskv1.ResponseAction_Status_PENDING_APPROVAL,
				riskv1.ResponseAction_Status_APPROVED,
			} {
				action := e.createPolicyAction(t, usr, policy, state, now)
				if tc.uid != "" {
					action.Spec.DetectionRef.Uid = tc.uid
				}
				if tc.isManual {
					action.Status.ResponsePolicyRef = nil
				}
				action, err := e.octeliumC.RiskC().UpdateResponseAction(e.ctx, action)
				require.Nil(t, err)

				action = e.reconcile(t, ctl, action, now)
				assert.Equal(t, tc.message, action.Status.Message)

				_, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx,
					&rmetav1.GetOptions{Name: getPolicyTriggerName(action)})
				switch {
				case tc.message != "":
					assert.Equal(t, riskv1.ResponseAction_Status_CANCELLED, action.Status.State)
					assert.True(t, grpcerr.IsNotFound(err))
				case state == riskv1.ResponseAction_Status_APPROVED:
					assert.Equal(t, riskv1.ResponseAction_Status_APPLIED, action.Status.State)
					assert.Equal(t, now.UnixMicro(), action.Status.StartedAt.AsTime().UnixMicro())
					assert.Nil(t, err)
				default:
					assert.Equal(t, riskv1.ResponseAction_Status_PENDING_APPROVAL, action.Status.State)
					assert.True(t, grpcerr.IsNotFound(err))
				}
			}
		})
	}
}

func TestActionCheckDetectionAfterClaim(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	det := &riskv1.Detection{
		Metadata: &metav1.Metadata{Uid: "det-1"},
		Status: &riskv1.Detection_Status{
			State: riskv1.Detection_Status_ACTIVE,
		},
	}
	calls := 0
	mainC := &fakeMainC{
		detections: []*riskv1.Detection{det},
	}
	mainC.onGet = func() {
		calls++
		if calls == 2 {
			det.Status.State = riskv1.Detection_Status_CLOSED
			det.Status.ClosedAt = pbutils.Timestamp(now)
		}
	}
	ctl := newActionController(e.octeliumC, mainC)

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	action := e.createPolicyAction(t, usr, e.createPolicy(t), riskv1.ResponseAction_Status_APPROVED, now)
	action = e.reconcile(t, ctl, action, now)
	assert.Equal(t, 2, calls)
	assert.Equal(t, riskv1.ResponseAction_Status_CANCELLED, action.Status.State)
	assert.Equal(t, "The Detection has been closed", action.Status.Message)
	assert.NotNil(t, action.Status.StartedAt)
	_, err := e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(action)})
	assert.True(t, grpcerr.IsNotFound(err))

	det.Status.State = riskv1.Detection_Status_ACTIVE
	det.Status.ClosedAt = nil
	mainC.onGet = nil
	mainC.err = grpcutils.Internal("unavailable")

	pending := e.createPolicyAction(t, usr, e.createPolicy(t), riskv1.ResponseAction_Status_PENDING_APPROVAL, now)
	approved := e.createPolicyAction(t, usr, e.createPolicy(t), riskv1.ResponseAction_Status_APPROVED, now)
	assert.NotNil(t, ctl.Reconcile(e.ctx, pending, now))
	assert.NotNil(t, ctl.Reconcile(e.ctx, approved, now))
	approved, err = e.octeliumC.RiskC().GetResponseAction(e.ctx, &rmetav1.GetOptions{Uid: approved.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, approved.Status.State)
	assert.Equal(t, riskv1.ResponseAction_Status_EXPIRED, e.reconcile(t, ctl, pending, now.Add(time.Hour)).Status.State)
}

func TestActionCheckPolicy(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	mainC := &fakeMainC{
		detections: []*riskv1.Detection{
			{
				Metadata: &metav1.Metadata{Uid: "det-1"},
				Status:   &riskv1.Detection_Status{State: riskv1.Detection_Status_ACTIVE},
			},
		},
	}
	ctl := newActionController(e.octeliumC, mainC)
	usr := e.createUser(t, corev1.User_Spec_HUMAN)

	check := func(action *riskv1.ResponseAction, message string) {
		t.Helper()
		action = e.reconcile(t, ctl, action, now)
		assert.Equal(t, riskv1.ResponseAction_Status_CANCELLED, action.Status.State)
		assert.Equal(t, message, action.Status.Message)
		assert.True(t, isEnded(action))
	}

	{
		policy := e.createPolicy(t)
		action := e.createPolicyAction(t, usr, policy, riskv1.ResponseAction_Status_APPROVED, now)
		policy.Spec.Mode = riskv1.ResponsePolicy_Spec_AUTOMATIC
		_, err := e.octeliumC.RiskC().UpdateResponsePolicy(e.ctx, policy)
		require.Nil(t, err)
		check(action, "The ResponsePolicy has been updated")
	}

	{
		policy := e.createPolicy(t)
		policy.Spec.IsDisabled = true
		policy, err := e.octeliumC.RiskC().UpdateResponsePolicy(e.ctx, policy)
		require.Nil(t, err)
		check(e.createPolicyAction(t, usr, policy, riskv1.ResponseAction_Status_PENDING_APPROVAL, now),
			"The ResponsePolicy is disabled")
	}

	{
		policy := e.createPolicy(t)
		action := e.createPolicyAction(t, usr, policy, riskv1.ResponseAction_Status_APPROVED, now)
		_, err := e.octeliumC.RiskC().DeleteResponsePolicy(e.ctx, &rmetav1.DeleteOptions{Uid: policy.Metadata.Uid})
		require.Nil(t, err)
		check(action, "The ResponsePolicy no longer exists")
	}

	{
		policy := e.createPolicy(t)
		action := e.createPolicyAction(t, usr, policy, riskv1.ResponseAction_Status_APPROVED, now)
		cc, err := e.octeliumC.RiskC().GetClusterConfig(e.ctx, &rmetav1.GetOptions{Name: "default"})
		require.Nil(t, err)
		cc.Status.ResponseEnabledAt = pbutils.Timestamp(action.Metadata.CreatedAt.AsTime().Add(time.Second))
		_, err = e.octeliumC.RiskC().UpdateClusterConfig(e.ctx, cc)
		require.Nil(t, err)
		check(action, "The ResponseAction was created before the ResponsePolicies were last enabled")

		cc, err = e.octeliumC.RiskC().GetClusterConfig(e.ctx, &rmetav1.GetOptions{Name: "default"})
		require.Nil(t, err)
		cc.Status.ResponseEnabledAt = nil
		_, err = e.octeliumC.RiskC().UpdateClusterConfig(e.ctx, cc)
		require.Nil(t, err)
	}

	assert.Equal(t, riskv1.ResponseAction_Status_APPLIED,
		e.reconcile(t, ctl, e.createPolicyAction(t, usr, e.createPolicy(t),
			riskv1.ResponseAction_Status_APPROVED, now), now).Status.State)
}

func TestActionResponseDisabled(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	mainC := &fakeMainC{
		detections: []*riskv1.Detection{
			{
				Metadata: &metav1.Metadata{Uid: "det-1"},
				Status:   &riskv1.Detection_Status{State: riskv1.Detection_Status_ACTIVE},
			},
		},
	}
	ctl := newActionController(e.octeliumC, mainC)

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	policy := e.createPolicy(t)
	approved := e.createPolicyAction(t, usr, policy, riskv1.ResponseAction_Status_APPROVED, now)
	pending := e.createPolicyAction(t, usr, policy, riskv1.ResponseAction_Status_PENDING_APPROVAL, now)
	e.setResponseDisabled(t, true)

	for _, action := range []*riskv1.ResponseAction{approved, pending} {
		action = e.reconcile(t, ctl, action, now)
		assert.Equal(t, riskv1.ResponseAction_Status_CANCELLED, action.Status.State)
		assert.Equal(t, "The ResponsePolicies are disabled in the ClusterConfig", action.Status.Message)
		_, err := e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(action)})
		assert.True(t, grpcerr.IsNotFound(err))
	}

	assert.Equal(t, riskv1.ResponseAction_Status_APPLIED,
		e.reconcile(t, ctl, newRestrictAction(e, t, usr), now).Status.State)
}

func TestActionRestrictScope(t *testing.T) {
	e := newTstEnv(t)
	ctl := newActionController(e.octeliumC, nil)

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	action := newRestrictAction(e, t, usr)
	action.Spec.Effect.GetRestrictAccess().AllServices = false
	action, err := e.octeliumC.RiskC().UpdateResponseAction(e.ctx, action)
	require.Nil(t, err)

	action = e.reconcile(t, ctl, action, time.Now())
	assert.Equal(t, riskv1.ResponseAction_Status_FAILED, action.Status.State)
	_, err = e.octeliumC.CoreC().GetPolicyTrigger(e.ctx, &rmetav1.GetOptions{Name: getPolicyTriggerName(action)})
	assert.True(t, grpcerr.IsNotFound(err))
}

func TestPublisherScore(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	item := &riskv1.EntityRisk{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid},
		Level:     corev1.RiskState_HIGH,
		Score:     65,
		ExpiresAt: pbutils.Timestamp(now.Add(24 * time.Hour)),
	}
	setScoreExpiresAt(item, now.Add(5*time.Minute))
	p := newPublisher(e.octeliumC, &fakeMainC{items: []*riskv1.EntityRisk{item}})

	getUser := func() *corev1.User {
		usrG, err := e.octeliumC.CoreC().GetUser(e.ctx, &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
		require.Nil(t, err)
		return usrG
	}

	require.Nil(t, p.publish(e.ctx, now))
	usrG := getUser()
	require.NotNil(t, usrG.Status.Risk)
	assert.Equal(t, uint32(65), usrG.Status.Risk.Score)
	assert.Equal(t, corev1.RiskState_HIGH, usrG.Status.Risk.Level)
	assert.Equal(t, now.Add(15*time.Minute).UnixMicro(), usrG.Status.Risk.ExpiresAt.AsTime().UnixMicro())

	require.Nil(t, p.publish(e.ctx, now.Add(time.Minute)))
	assert.Equal(t, usrG.Metadata.ResourceVersion, getUser().Metadata.ResourceVersion)

	item.Level, item.Score = corev1.RiskState_MEDIUM, 40
	setScoreExpiresAt(item, now.Add(65*time.Minute))
	require.Nil(t, p.publish(e.ctx, now.Add(5*time.Minute)))
	usrG = getUser()
	assert.Equal(t, uint32(40), usrG.Status.Risk.Score)
	assert.Equal(t, corev1.RiskState_MEDIUM, usrG.Status.Risk.Level)
	assert.Equal(t, now.Add(75*time.Minute).UnixMicro(), usrG.Status.Risk.ExpiresAt.AsTime().UnixMicro())

	item.Score = 26
	require.Nil(t, p.publish(e.ctx, now.Add(6*time.Minute)))
	assert.Equal(t, uint32(26), getUser().Status.Risk.Score)

	low := &riskv1.EntityRisk{
		Level:     corev1.RiskState_LOW,
		Score:     1,
		ExpiresAt: pbutils.Timestamp(now.Add(time.Hour)),
	}
	setScoreExpiresAt(low, now.Add(2*time.Hour))
	assert.Equal(t, now.Add(time.Hour).UnixMicro(), getRiskState(low, now).ExpiresAt.AsTime().UnixMicro())
	assert.Equal(t, now.Add(time.Hour).UnixMicro(), getRiskState(&riskv1.EntityRisk{
		Level:     corev1.RiskState_LOW,
		Score:     1,
		ExpiresAt: pbutils.Timestamp(now.Add(time.Hour)),
	}, now).ExpiresAt.AsTime().UnixMicro())
}

func TestPublisherBehaviors(t *testing.T) {
	e := newTstEnv(t)
	now := time.Now()

	usr := e.createUser(t, corev1.User_Spec_HUMAN)
	soon := pbutils.Timestamp(now.Add(2 * time.Minute))
	later := pbutils.Timestamp(now.Add(20 * time.Hour))
	item := &riskv1.EntityRisk{
		EntityRef:      &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: usr.Metadata.Uid},
		Level:          corev1.RiskState_HIGH,
		Score:          71,
		ScoreExpiresAt: soon,
		Contributions: []*riskv1.EntityRisk_Contribution{
			{Score: 65, Points: 65},
			{Score: 40, Points: 6, ScoreExpiresAt: soon, ExpiresAt: soon},
		},
	}
	p := newPublisher(e.octeliumC, &fakeMainC{items: []*riskv1.EntityRisk{item}})

	publish := func(at time.Time) *corev1.RiskState {
		require.Nil(t, p.publish(e.ctx, at))
		ret, err := e.octeliumC.CoreC().GetUser(e.ctx, &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
		require.Nil(t, err)
		return ret.Status.Risk
	}

	risk := publish(now)
	assert.Equal(t, uint32(71), risk.Score)
	assert.Equal(t, now.Add(publishConfirmedPeriod).Unix(), risk.ExpiresAt.AsTime().Unix())

	item.Contributions[0].ScoreExpiresAt, item.Contributions[0].ExpiresAt, item.ExpiresAt = later, later, later
	risk = publish(now)
	assert.Equal(t, uint32(71), risk.Score)
	assert.Equal(t, later.AsTime().Unix(), risk.ExpiresAt.AsTime().Unix())

	item.Score, item.ScoreExpiresAt, item.Contributions = 65, later, item.Contributions[:1]
	risk = publish(now.Add(2 * time.Minute))
	assert.Equal(t, uint32(65), risk.Score)
	assert.Equal(t, later.AsTime().Unix(), risk.ExpiresAt.AsTime().Unix())
}
