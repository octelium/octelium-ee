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

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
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
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (c *fakeMainC) ReviewDetection(ctx context.Context,
	req *riskv1.ReviewDetectionRequest, opts ...grpc.CallOption) (*riskv1.DetectionList, error) {
	c.calls = append(c.calls, "ReviewDetection")
	return &riskv1.DetectionList{}, nil
}

func (c *fakeMainC) SetRiskOverride(ctx context.Context,
	req *riskv1.SetRiskOverrideRequest, opts ...grpc.CallOption) (*riskv1.EntityRisk, error) {
	c.calls = append(c.calls, "SetRiskOverride")
	return &riskv1.EntityRisk{EntityRef: req.EntityRef, Level: req.Level}, nil
}

func newRestrictEffect() *riskv1.ResponseAction_Spec_Effect {
	return &riskv1.ResponseAction_Spec_Effect{
		Type: &riskv1.ResponseAction_Spec_Effect_RestrictAccess_{
			RestrictAccess: &riskv1.ResponseAction_Spec_Effect_RestrictAccess{AllServices: true},
		},
	}
}

func newRevokeEffect() *riskv1.ResponseAction_Spec_Effect {
	return &riskv1.ResponseAction_Spec_Effect{
		Type: &riskv1.ResponseAction_Spec_Effect_RevokeSessions_{
			RevokeSessions: &riskv1.ResponseAction_Spec_Effect_RevokeSessions{},
		},
	}
}

func newTestResponsePolicySpec() *riskv1.ResponsePolicy_Spec {
	return &riskv1.ResponsePolicy_Spec{
		Mode: riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
		Trigger: &riskv1.ResponsePolicy_Spec_Trigger{
			Type: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_{
				RiskLevel: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel{
					Kind:     riskv1.EntityRisk_USER,
					MinLevel: corev1.RiskState_HIGH,
				},
			},
		},
		Target:  riskv1.EntityRisk_USER,
		Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect()},
	}
}

func TestResponsePolicy(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv := &Server{
		octeliumC: tst.C.OcteliumC,
	}

	policy, err := srv.CreateResponsePolicy(ctx, &riskv1.ResponsePolicy{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: newTestResponsePolicySpec(),
	})
	require.Nil(t, err, "%+v", err)

	_, err = srv.CreateResponsePolicy(ctx, &riskv1.ResponsePolicy{
		Metadata: &metav1.Metadata{
			Name: policy.Metadata.Name,
		},
		Spec: newTestResponsePolicySpec(),
	})
	assert.True(t, grpcerr.AlreadyExists(err))

	invalid := newTestResponsePolicySpec()
	invalid.Effects = append(invalid.Effects, newRestrictEffect())
	_, err = srv.CreateResponsePolicy(ctx, &riskv1.ResponsePolicy{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: invalid,
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	policy.Spec.Mode = riskv1.ResponsePolicy_Spec_AUTOMATIC
	policyU, err := srv.UpdateResponsePolicy(ctx, policy)
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponsePolicy_Spec_AUTOMATIC, policyU.Spec.Mode)

	policyList, err := srv.ListResponsePolicy(ctx, &riskv1.ListResponsePolicyOptions{})
	require.Nil(t, err)
	assert.Len(t, policyList.Items, 1)

	_, err = srv.DeleteResponsePolicy(ctx, &metav1.DeleteOptions{Name: policy.Metadata.Name})
	require.Nil(t, err)

	_, err = srv.GetResponsePolicy(ctx, &metav1.GetOptions{Name: policy.Metadata.Name})
	assert.True(t, grpcerr.IsNotFound(err))
}

func TestResponseAction(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv := &Server{
		octeliumC: tst.C.OcteliumC,
	}

	usr, err := tst.C.OcteliumC.CoreC().CreateUser(ctx, &corev1.User{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &corev1.User_Spec{
			Type: corev1.User_Spec_HUMAN,
		},
		Status: &corev1.User_Status{},
	})
	require.Nil(t, err)

	sess, err := tst.C.OcteliumC.CoreC().CreateSession(ctx, &corev1.Session{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &corev1.Session_Spec{
			State: corev1.Session_Spec_ACTIVE,
		},
		Status: &corev1.Session_Status{
			UserRef: umetav1.GetObjectReference(usr),
		},
	})
	require.Nil(t, err)

	restrict, err := srv.CreateResponseAction(ctx, &riskv1.ResponseAction{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &riskv1.ResponseAction_Spec{
			EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: usr.Metadata.Name},
			Effect:    newRestrictEffect(),
		},
	})
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, restrict.Status.State)
	assert.Equal(t, usr.Metadata.Uid, restrict.Status.UserRef.Uid)
	assert.Equal(t, usr.Metadata.Uid, restrict.Spec.EntityRef.Uid)
	assert.Nil(t, restrict.Status.CreatorRef)

	revoke, err := srv.CreateResponseAction(ctx, &riskv1.ResponseAction{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &riskv1.ResponseAction_Spec{
			EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindSession, Name: sess.Metadata.Name},
			Effect:    newRevokeEffect(),
		},
	})
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, sess.Metadata.Uid, revoke.Spec.EntityRef.Uid)
	assert.Equal(t, usr.Metadata.Uid, revoke.Status.UserRef.Uid)

	_, err = srv.CreateResponseAction(ctx, &riskv1.ResponseAction{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &riskv1.ResponseAction_Spec{
			EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindSession, Uid: sess.Metadata.Uid, Name: "other"},
			Effect:    newRevokeEffect(),
		},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = srv.CreateResponseAction(ctx, &riskv1.ResponseAction{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &riskv1.ResponseAction_Spec{
			EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "missing"},
			Effect:    newRestrictEffect(),
		},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	ref := &metav1.ObjectReference{Name: restrict.Metadata.Name}

	_, err = srv.ApproveResponseAction(ctx, &riskv1.ApproveResponseActionRequest{ResponseActionRef: ref})
	assert.True(t, grpcerr.IsInvalidArg(err))
	_, err = srv.RevertResponseAction(ctx, &riskv1.RevertResponseActionRequest{ResponseActionRef: ref})
	assert.True(t, grpcerr.IsInvalidArg(err))

	restrict.Status.State = riskv1.ResponseAction_Status_PENDING_APPROVAL
	restrict.Status.ApprovalExpiresAt = pbutils.Timestamp(time.Now().Add(time.Hour))
	_, err = tst.C.OcteliumC.RiskC().UpdateResponseAction(ctx, restrict)
	require.Nil(t, err)

	action, err := srv.ApproveResponseAction(ctx, &riskv1.ApproveResponseActionRequest{ResponseActionRef: ref})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, action.Status.State)

	action.Status.State = riskv1.ResponseAction_Status_APPLIED
	_, err = tst.C.OcteliumC.RiskC().UpdateResponseAction(ctx, action)
	require.Nil(t, err)

	action, err = srv.RevertResponseAction(ctx, &riskv1.RevertResponseActionRequest{ResponseActionRef: ref, Reason: "false alarm"})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_REVERTING, action.Status.State)
	assert.Equal(t, "false alarm", action.Status.Reversion.Reason)
	assert.NotNil(t, action.Status.Approval)

	revoke.Status.State = riskv1.ResponseAction_Status_PENDING_APPROVAL
	_, err = tst.C.OcteliumC.RiskC().UpdateResponseAction(ctx, revoke)
	require.Nil(t, err)

	action, err = srv.RejectResponseAction(ctx, &riskv1.RejectResponseActionRequest{
		ResponseActionRef: &metav1.ObjectReference{Uid: revoke.Metadata.Uid},
		Reason:            "expected",
	})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_REJECTED, action.Status.State)

	actionList, err := srv.ListResponseAction(ctx, &riskv1.ListResponseActionOptions{})
	require.Nil(t, err)
	assert.Len(t, actionList.Items, 2)

	for _, itm := range []struct {
		req   *riskv1.ListResponseActionOptions
		count int
	}{
		{req: &riskv1.ListResponseActionOptions{State: riskv1.ResponseAction_Status_REJECTED}, count: 1},
		{req: &riskv1.ListResponseActionOptions{State: riskv1.ResponseAction_Status_APPLIED}, count: 0},
		{req: &riskv1.ListResponseActionOptions{UserRef: &metav1.ObjectReference{Uid: usr.Metadata.Uid}}, count: 2},
		{req: &riskv1.ListResponseActionOptions{UserRef: &metav1.ObjectReference{Name: usr.Metadata.Name}}, count: 2},
		{req: &riskv1.ListResponseActionOptions{UserRef: &metav1.ObjectReference{Name: "other"}}, count: 0},
		{req: &riskv1.ListResponseActionOptions{ResponsePolicyRef: &metav1.ObjectReference{Name: "policy"}}, count: 0},
	} {
		actionList, err := srv.ListResponseAction(ctx, itm.req)
		require.Nil(t, err)
		assert.Len(t, actionList.Items, itm.count, "%+v", itm.req)
	}

	for _, req := range []*riskv1.ListResponseActionOptions{
		{State: 100},
		{UserRef: &metav1.ObjectReference{}},
		{UserRef: &metav1.ObjectReference{Kind: ucorev1.KindSession, Name: "x"}},
	} {
		_, err := srv.ListResponseAction(ctx, req)
		assert.True(t, grpcerr.IsInvalidArg(err))
	}
}

func TestRiskClusterConfig(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv := &Server{
		octeliumC: tst.C.OcteliumC,
	}

	cc, err := srv.GetClusterConfig(ctx, &riskv1.GetClusterConfigRequest{})
	require.Nil(t, err)

	group, err := tst.C.OcteliumC.CoreC().CreateGroup(ctx, &corev1.Group{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   &corev1.Group_Spec{},
		Status: &corev1.Group_Status{},
	})
	require.Nil(t, err)

	cc.Spec.Publication = &riskv1.ClusterConfig_Spec_Publication{IsDisabled: true}
	cc.Spec.Response = &riskv1.ClusterConfig_Spec_Response{
		ProtectedGroupRefs: []*metav1.ObjectReference{{Name: group.Metadata.Name}},
	}
	ccU, err := srv.UpdateClusterConfig(ctx, cc)
	require.Nil(t, err)
	assert.True(t, ccU.Spec.Publication.IsDisabled)
	require.Len(t, ccU.Spec.Response.ProtectedGroupRefs, 1)
	ref := ccU.Spec.Response.ProtectedGroupRefs[0]
	assert.Equal(t, group.Metadata.Uid, ref.Uid)
	assert.Equal(t, ucorev1.KindGroup, ref.Kind)
	assert.Equal(t, "", ref.ResourceVersion)

	_, err = tst.C.OcteliumC.CoreC().DeleteGroup(ctx, &rmetav1.DeleteOptions{Uid: group.Metadata.Uid})
	require.Nil(t, err)

	ccU.Spec.Response.ProtectedGroupRefs = []*metav1.ObjectReference{{Uid: group.Metadata.Uid}}
	ccU, err = srv.UpdateClusterConfig(ctx, ccU)
	require.Nil(t, err)
	assert.Equal(t, group.Metadata.Name, ccU.Spec.Response.ProtectedGroupRefs[0].Name)

	for _, ref := range []*metav1.ObjectReference{
		{}, {Name: group.Metadata.Name}, {Uid: "invalid"}, {Kind: ucorev1.KindUser, Uid: group.Metadata.Uid},
	} {
		req := pbutils.Clone(ccU).(*riskv1.ClusterConfig)
		req.Spec.Response.ProtectedGroupRefs = []*metav1.ObjectReference{ref}
		_, err = srv.UpdateClusterConfig(ctx, req)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}
}

func TestResponsePolicyRefs(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv := &Server{
		octeliumC: tst.C.OcteliumC,
	}

	rule, err := srv.CreateDetectionRule(ctx, &riskv1.DetectionRule{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: riskutils.GetTemplates()[0].Spec,
	})
	require.Nil(t, err)

	create := func(fn func(spec *riskv1.ResponsePolicy_Spec)) (*riskv1.ResponsePolicy, error) {
		spec := newTestResponsePolicySpec()
		fn(spec)
		return srv.CreateResponsePolicy(ctx, &riskv1.ResponsePolicy{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: spec,
		})
	}

	setTrigger := func(spec *riskv1.ResponsePolicy_Spec, of ...*riskv1.ResponsePolicy_Spec_Trigger_Filter) {
		spec.Trigger = &riskv1.ResponsePolicy_Spec_Trigger{
			Type: &riskv1.ResponsePolicy_Spec_Trigger_Detection_{
				Detection: &riskv1.ResponsePolicy_Spec_Trigger_Detection{
					Filter: &riskv1.ResponsePolicy_Spec_Trigger_Filter{
						Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_All_{
							All: &riskv1.ResponsePolicy_Spec_Trigger_Filter_All{Of: of},
						},
					},
				},
			},
		}
	}
	ruleFilter := func(ref *metav1.ObjectReference) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
		return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
			Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_DetectionRuleRef{DetectionRuleRef: ref},
		}
	}
	matchFilter := func(match string) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
		return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
			Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_Match{Match: match},
		}
	}
	notFilter := func(f *riskv1.ResponsePolicy_Spec_Trigger_Filter) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
		return &riskv1.ResponsePolicy_Spec_Trigger_Filter{
			Type: &riskv1.ResponsePolicy_Spec_Trigger_Filter_Not{Not: f},
		}
	}
	getRuleRef := func(policy *riskv1.ResponsePolicy) *metav1.ObjectReference {
		return policy.Spec.Trigger.GetDetection().Filter.GetAll().Of[0].GetNot().GetDetectionRuleRef()
	}

	policy, err := create(func(spec *riskv1.ResponsePolicy_Spec) {
		setTrigger(spec, notFilter(ruleFilter(&metav1.ObjectReference{Name: rule.Metadata.Name})),
			matchFilter(`"contractors" in ctx.user.spec.groups`))
		spec.Effects[0].GetRestrictAccess().AllServices = false
		spec.Effects[0].GetRestrictAccess().NamespaceRefs = []*metav1.ObjectReference{{Name: "default"}}
	})
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, rule.Metadata.Uid, getRuleRef(policy).Uid)
	assert.NotEmpty(t, policy.Spec.Effects[0].GetRestrictAccess().NamespaceRefs[0].Uid)

	_, err = srv.DeleteDetectionRule(ctx, &metav1.DeleteOptions{Uid: rule.Metadata.Uid})
	require.Nil(t, err)
	policy.Spec.IsDisabled = true
	policy, err = srv.UpdateResponsePolicy(ctx, policy)
	require.Nil(t, err)
	assert.Equal(t, rule.Metadata.Uid, getRuleRef(policy).Uid)

	for _, fn := range []func(spec *riskv1.ResponsePolicy_Spec){
		func(spec *riskv1.ResponsePolicy_Spec) {
			setTrigger(spec, ruleFilter(&metav1.ObjectReference{Uid: rule.Metadata.Uid}))
		},
		func(spec *riskv1.ResponsePolicy_Spec) {
			spec.Effects[0].GetRestrictAccess().AllServices = false
			spec.Effects[0].GetRestrictAccess().ServiceRefs = []*metav1.ObjectReference{{Name: "missing"}}
		},
		func(spec *riskv1.ResponsePolicy_Spec) {
			setTrigger(spec)
		},
		func(spec *riskv1.ResponsePolicy_Spec) {
			setTrigger(spec, notFilter(matchFilter("ctx.(")))
		},
		func(spec *riskv1.ResponsePolicy_Spec) {
			spec.Trigger.GetRiskLevel().Filter = matchFilter(`"not a boolean"`)
		},
	} {
		_, err = create(fn)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}
}

func TestResponseActionApprovalDeadline(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv := &Server{
		octeliumC: tst.C.OcteliumC,
	}

	create := func(approvalExpiresAt *timestamppb.Timestamp) *riskv1.ResponseAction {
		ret, err := tst.C.OcteliumC.RiskC().CreateResponseAction(ctx, &riskv1.ResponseAction{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: &riskv1.ResponseAction_Spec{
				EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"},
				Effect:    newRestrictEffect(),
			},
			Status: &riskv1.ResponseAction_Status{
				State:             riskv1.ResponseAction_Status_PENDING_APPROVAL,
				ApprovalExpiresAt: approvalExpiresAt,
			},
		})
		require.Nil(t, err)
		return ret
	}

	for _, item := range []*riskv1.ResponseAction{
		create(pbutils.Timestamp(time.Now().Add(-time.Minute))),
		create(nil),
	} {
		_, err = srv.ApproveResponseAction(ctx, &riskv1.ApproveResponseActionRequest{
			ResponseActionRef: &metav1.ObjectReference{Uid: item.Metadata.Uid},
		})
		assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
	}

	item := create(pbutils.Timestamp(time.Now().Add(time.Minute)))
	_, err = srv.ApproveResponseAction(ctx, &riskv1.ApproveResponseActionRequest{
		ResponseActionRef: &metav1.ObjectReference{Uid: item.Metadata.Uid, Name: "other"},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	action, err := srv.ApproveResponseAction(ctx, &riskv1.ApproveResponseActionRequest{
		ResponseActionRef: &metav1.ObjectReference{Uid: item.Metadata.Uid, Name: item.Metadata.Name},
	})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, action.Status.State)
}

func TestUpdateResourceVersion(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv := &Server{
		octeliumC: tst.C.OcteliumC,
	}

	cc, err := srv.GetClusterConfig(ctx, &riskv1.GetClusterConfigRequest{})
	require.Nil(t, err)

	cc.Spec.Response = &riskv1.ClusterConfig_Spec_Response{IsDisabled: true}
	ccU, err := srv.UpdateClusterConfig(ctx, pbutils.Clone(cc).(*riskv1.ClusterConfig))
	require.Nil(t, err)

	cc.Spec.Response = nil
	_, err = srv.UpdateClusterConfig(ctx, cc)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)

	ccU.Metadata.Name = "unrelated"
	_, err = srv.UpdateClusterConfig(ctx, ccU)
	assert.True(t, grpcerr.IsInvalidArg(err))

	ccU.Metadata.Name = "default"
	ccU.Metadata.ResourceVersion = ""
	_, err = srv.UpdateClusterConfig(ctx, ccU)
	require.Nil(t, err)

	policy, err := srv.CreateResponsePolicy(ctx, &riskv1.ResponsePolicy{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: newTestResponsePolicySpec(),
	})
	require.Nil(t, err)

	policyU := pbutils.Clone(policy).(*riskv1.ResponsePolicy)
	policyU.Spec.Mode = riskv1.ResponsePolicy_Spec_AUTOMATIC
	_, err = srv.UpdateResponsePolicy(ctx, policyU)
	require.Nil(t, err)

	policy.Spec.IsDisabled = true
	_, err = srv.UpdateResponsePolicy(ctx, policy)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
}

func TestResponseActionDecisionChecks(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv := &Server{
		octeliumC: tst.C.OcteliumC,
	}

	create := func(policyRef *metav1.ObjectReference) *riskv1.ResponseAction {
		ret, err := tst.C.OcteliumC.RiskC().CreateResponseAction(ctx, &riskv1.ResponseAction{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: &riskv1.ResponseAction_Spec{
				EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"},
				Effect:    newRestrictEffect(),
			},
			Status: &riskv1.ResponseAction_Status{
				State:             riskv1.ResponseAction_Status_PENDING_APPROVAL,
				ApprovalExpiresAt: pbutils.Timestamp(time.Now().Add(time.Hour)),
				ResponsePolicyRef: policyRef,
			},
		})
		require.Nil(t, err)
		return ret
	}
	approve := func(item *riskv1.ResponseAction, version string) (*riskv1.ResponseAction, error) {
		return srv.ApproveResponseAction(ctx, &riskv1.ApproveResponseActionRequest{
			ResponseActionRef: &metav1.ObjectReference{Uid: item.Metadata.Uid, ResourceVersion: version},
		})
	}
	setDisabled := func(isDisabled bool) {
		cc, err := tst.C.OcteliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
		require.Nil(t, err)
		cc.Spec.Response = &riskv1.ClusterConfig_Spec_Response{IsDisabled: isDisabled}
		_, err = tst.C.OcteliumC.RiskC().UpdateClusterConfig(ctx, cc)
		require.Nil(t, err)
	}

	policyRef := &metav1.ObjectReference{Name: "policy"}
	item := create(policyRef)

	setDisabled(true)
	_, err = approve(item, "")
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
	_, err = approve(create(nil), "")
	assert.Nil(t, err)
	_, err = srv.RejectResponseAction(ctx, &riskv1.RejectResponseActionRequest{
		ResponseActionRef: &metav1.ObjectReference{Uid: create(policyRef).Metadata.Uid},
	})
	assert.Nil(t, err)
	setDisabled(false)

	version := item.Metadata.ResourceVersion
	item.Status.Message = "updated"
	item, err = tst.C.OcteliumC.RiskC().UpdateResponseAction(ctx, item)
	require.Nil(t, err)
	_, err = approve(item, version)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
	item, err = approve(item, item.Metadata.ResourceVersion)
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, item.Status.State)
}
