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
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (c *fakeMainC) TriageDetection(ctx context.Context,
	req *riskv1.TriageDetectionRequest, opts ...grpc.CallOption) (*riskv1.TriageDetectionResponse, error) {
	c.calls = append(c.calls, "TriageDetection")
	return &riskv1.TriageDetectionResponse{}, nil
}

func (c *fakeMainC) CreateDetection(ctx context.Context,
	req *riskv1.CreateDetectionRequest, opts ...grpc.CallOption) (*riskv1.Detection, error) {
	c.calls = append(c.calls, "CreateDetection")
	return &riskv1.Detection{}, nil
}

func (c *fakeMainC) ListDetectionEvent(ctx context.Context,
	req *riskv1.ListDetectionEventOptions, opts ...grpc.CallOption) (*riskv1.EventList, error) {
	c.calls = append(c.calls, "ListDetectionEvent")
	return &riskv1.EventList{}, nil
}

func (c *fakeMainC) CreateDetectionComment(ctx context.Context,
	req *riskv1.CreateDetectionCommentRequest, opts ...grpc.CallOption) (*riskv1.DetectionActivity, error) {
	c.calls = append(c.calls, "CreateDetectionComment")
	return &riskv1.DetectionActivity{}, nil
}

func (c *fakeMainC) ListDetectionActivity(ctx context.Context,
	req *riskv1.ListDetectionActivityOptions, opts ...grpc.CallOption) (*riskv1.DetectionActivityList, error) {
	c.calls = append(c.calls, "ListDetectionActivity")
	return &riskv1.DetectionActivityList{}, nil
}

func newActorCtx(t *testing.T, tst *tests.T) context.Context {
	ctx := context.Background()

	usr, err := tst.C.OcteliumC.CoreC().CreateUser(ctx, &corev1.User{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   &corev1.User_Spec{Type: corev1.User_Spec_HUMAN},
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

	refBytes, err := pbutils.MarshalJSON(umetav1.GetObjectReference(sess), false)
	require.Nil(t, err)

	return metadata.NewIncomingContext(ctx, metadata.Pairs("x-octelium-session-ref", string(refBytes)))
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
		Condition: &riskv1.ResponsePolicy_Spec_Condition{
			Type: &riskv1.ResponsePolicy_Spec_Condition_MinSeverity{MinSeverity: riskv1.Severity_HIGH},
		},
		Target:  riskv1.EntityRisk_USER,
		Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect()},
	}
}

func TestDetectionActivity(t *testing.T) {
	c := &fakeMainC{}
	srv := &Server{c: c}

	_, err := srv.CreateDetectionComment(context.Background(), &riskv1.CreateDetectionCommentRequest{})
	require.Nil(t, err)
	_, err = srv.ListDetectionActivity(context.Background(), &riskv1.ListDetectionActivityOptions{})
	require.Nil(t, err)

	assert.Equal(t, []string{"CreateDetectionComment", "ListDetectionActivity"}, c.calls)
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
		celEngine: newTstCELEngine(t),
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
	_, err = srv.UpdateResponsePolicy(ctx, policy)
	assert.True(t, grpcerr.IsInvalidArg(err))

	policy.Spec.Mode = riskv1.ResponsePolicy_Spec_REPORT_ONLY
	policyU, err := srv.UpdateResponsePolicy(ctx, policy)
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponsePolicy_Spec_REPORT_ONLY, policyU.Spec.Mode)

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
		celEngine: newTstCELEngine(t),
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

	actorCtx := newActorCtx(t, tst)
	getRef := func(itm *riskv1.ResponseAction) *metav1.ObjectReference {
		return &metav1.ObjectReference{Uid: itm.Metadata.Uid, ResourceVersion: itm.Metadata.ResourceVersion}
	}

	_, err = srv.ApproveResponseAction(actorCtx, &riskv1.ApproveResponseActionRequest{ResponseActionRef: getRef(restrict)})
	assert.True(t, grpcerr.IsInvalidArg(err))
	_, err = srv.RevertResponseAction(actorCtx, &riskv1.RevertResponseActionRequest{ResponseActionRef: getRef(restrict)})
	assert.True(t, grpcerr.IsInvalidArg(err))

	restrict.Status.State = riskv1.ResponseAction_Status_PENDING_APPROVAL
	restrict.Status.ApprovalExpiresAt = pbutils.Timestamp(time.Now().Add(time.Hour))
	restrict, err = tst.C.OcteliumC.RiskC().UpdateResponseAction(ctx, restrict)
	require.Nil(t, err)

	for _, ref := range []*metav1.ObjectReference{
		{Name: restrict.Metadata.Name},
		{Uid: restrict.Metadata.Uid},
		{Name: restrict.Metadata.Name, ResourceVersion: restrict.Metadata.ResourceVersion},
	} {
		_, err = srv.ApproveResponseAction(actorCtx, &riskv1.ApproveResponseActionRequest{ResponseActionRef: ref})
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", ref)
	}

	_, err = srv.ApproveResponseAction(ctx, &riskv1.ApproveResponseActionRequest{ResponseActionRef: getRef(restrict)})
	assert.True(t, grpcerr.IsPermissionDenied(err), "%+v", err)

	action, err := srv.ApproveResponseAction(actorCtx, &riskv1.ApproveResponseActionRequest{ResponseActionRef: getRef(restrict)})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, action.Status.State)
	assert.NotEmpty(t, action.Status.Approval.UserRef.Uid)

	action.Status.State = riskv1.ResponseAction_Status_APPLIED
	action, err = tst.C.OcteliumC.RiskC().UpdateResponseAction(ctx, action)
	require.Nil(t, err)

	action, err = srv.RevertResponseAction(actorCtx, &riskv1.RevertResponseActionRequest{
		ResponseActionRef: getRef(action),
		Reason:            "false alarm",
	})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_REVERTING, action.Status.State)
	assert.Equal(t, "false alarm", action.Status.Reversion.Reason)
	assert.NotNil(t, action.Status.Approval)

	revoke.Status.State = riskv1.ResponseAction_Status_PENDING_APPROVAL
	revoke, err = tst.C.OcteliumC.RiskC().UpdateResponseAction(ctx, revoke)
	require.Nil(t, err)

	action, err = srv.RejectResponseAction(actorCtx, &riskv1.RejectResponseActionRequest{
		ResponseActionRef: getRef(revoke),
		Reason:            "expected",
	})
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_REJECTED, action.Status.State)

	actionList, err := srv.ListResponseAction(ctx, &riskv1.ListResponseActionOptions{})
	require.Nil(t, err)
	assert.Len(t, actionList.Items, 2)

	actionList, err = srv.ListResponseAction(ctx, &riskv1.ListResponseActionOptions{
		Common: &metav1.CommonListOptions{
			ItemsPerPage: 1,
			Page:         1,
		},
	})
	require.Nil(t, err)
	assert.Len(t, actionList.Items, 1)
	assert.Equal(t, uint32(2), actionList.ListResponseMeta.TotalCount)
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
		celEngine: newTstCELEngine(t),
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
		celEngine: newTstCELEngine(t),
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

	setCondition := func(spec *riskv1.ResponsePolicy_Spec, of ...*riskv1.ResponsePolicy_Spec_Condition) {
		spec.Condition = &riskv1.ResponsePolicy_Spec_Condition{
			Type: &riskv1.ResponsePolicy_Spec_Condition_All_{
				All: &riskv1.ResponsePolicy_Spec_Condition_All{Of: of},
			},
		}
	}
	ruleCond := func(ref *metav1.ObjectReference) *riskv1.ResponsePolicy_Spec_Condition {
		return &riskv1.ResponsePolicy_Spec_Condition{
			Type: &riskv1.ResponsePolicy_Spec_Condition_DetectionRuleRef{DetectionRuleRef: ref},
		}
	}
	matchCond := func(match string) *riskv1.ResponsePolicy_Spec_Condition {
		return &riskv1.ResponsePolicy_Spec_Condition{
			Type: &riskv1.ResponsePolicy_Spec_Condition_Match{Match: match},
		}
	}
	notCond := func(c *riskv1.ResponsePolicy_Spec_Condition) *riskv1.ResponsePolicy_Spec_Condition {
		return &riskv1.ResponsePolicy_Spec_Condition{
			Type: &riskv1.ResponsePolicy_Spec_Condition_Not{Not: c},
		}
	}
	getRuleRef := func(policy *riskv1.ResponsePolicy) *metav1.ObjectReference {
		return policy.Spec.Condition.GetAll().Of[0].GetNot().GetDetectionRuleRef()
	}

	policy, err := create(func(spec *riskv1.ResponsePolicy_Spec) {
		setCondition(spec, notCond(ruleCond(&metav1.ObjectReference{Name: rule.Metadata.Name})),
			matchCond(`"contractors" in ctx.user.spec.groups`))
		spec.Effects[0].GetRestrictAccess().AllServices = false
		spec.Effects[0].GetRestrictAccess().NamespaceRefs = []*metav1.ObjectReference{{Name: "default"}}
	})
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, rule.Metadata.Uid, getRuleRef(policy).Uid)
	assert.NotEmpty(t, policy.Spec.Effects[0].GetRestrictAccess().NamespaceRefs[0].Uid)

	automatic, err := create(func(spec *riskv1.ResponsePolicy_Spec) {
		spec.Mode = riskv1.ResponsePolicy_Spec_AUTOMATIC
		setCondition(spec, ruleCond(&metav1.ObjectReference{Name: rule.Metadata.Name}),
			matchCond(`ctx.detection.status.score > 70`))
	})
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, rule.Metadata.Uid, automatic.Spec.Condition.GetAll().Of[0].GetDetectionRuleRef().Uid)

	_, err = srv.DeleteDetectionRule(ctx, &metav1.DeleteOptions{Uid: rule.Metadata.Uid})
	require.Nil(t, err)
	policy.Spec.IsDisabled = true
	policy, err = srv.UpdateResponsePolicy(ctx, policy)
	require.Nil(t, err)
	assert.Equal(t, rule.Metadata.Uid, getRuleRef(policy).Uid)

	for _, fn := range []func(spec *riskv1.ResponsePolicy_Spec){
		func(spec *riskv1.ResponsePolicy_Spec) {
			setCondition(spec, ruleCond(&metav1.ObjectReference{Uid: rule.Metadata.Uid}))
		},
		func(spec *riskv1.ResponsePolicy_Spec) {
			spec.Effects[0].GetRestrictAccess().AllServices = false
			spec.Effects[0].GetRestrictAccess().ServiceRefs = []*metav1.ObjectReference{{Name: "missing"}}
		},
		func(spec *riskv1.ResponsePolicy_Spec) {
			setCondition(spec)
		},
		func(spec *riskv1.ResponsePolicy_Spec) {
			setCondition(spec, notCond(matchCond("ctx.(")))
		},
		func(spec *riskv1.ResponsePolicy_Spec) {
			spec.Condition = matchCond(`"not a boolean"`)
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
		celEngine: newTstCELEngine(t),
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

	actorCtx := newActorCtx(t, tst)

	for _, item := range []*riskv1.ResponseAction{
		create(pbutils.Timestamp(time.Now().Add(-time.Minute))),
		create(nil),
	} {
		_, err = srv.ApproveResponseAction(actorCtx, &riskv1.ApproveResponseActionRequest{
			ResponseActionRef: &metav1.ObjectReference{
				Uid:             item.Metadata.Uid,
				ResourceVersion: item.Metadata.ResourceVersion,
			},
		})
		assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
	}

	item := create(pbutils.Timestamp(time.Now().Add(time.Minute)))
	_, err = srv.ApproveResponseAction(actorCtx, &riskv1.ApproveResponseActionRequest{
		ResponseActionRef: &metav1.ObjectReference{
			Uid:             item.Metadata.Uid,
			Name:            "other",
			ResourceVersion: item.Metadata.ResourceVersion,
		},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	action, err := srv.ApproveResponseAction(actorCtx, &riskv1.ApproveResponseActionRequest{
		ResponseActionRef: &metav1.ObjectReference{
			Uid:             item.Metadata.Uid,
			Name:            item.Metadata.Name,
			ResourceVersion: item.Metadata.ResourceVersion,
		},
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
		celEngine: newTstCELEngine(t),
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
	policyU.Spec.Mode = riskv1.ResponsePolicy_Spec_REPORT_ONLY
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

	c := &fakeDetectionC{
		state: riskv1.Detection_Status_ACTIVE,
	}
	srv := &Server{
		octeliumC: tst.C.OcteliumC,
		celEngine: newTstCELEngine(t),
		c:         c,
	}
	actorCtx := newActorCtx(t, tst)

	policy, err := srv.CreateResponsePolicy(ctx, &riskv1.ResponsePolicy{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: newTestResponsePolicySpec(),
	})
	require.Nil(t, err)

	create := func(policyRef *metav1.ObjectReference, detectionRef *metav1.ObjectReference) *riskv1.ResponseAction {
		ret, err := tst.C.OcteliumC.RiskC().CreateResponseAction(ctx, &riskv1.ResponseAction{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: &riskv1.ResponseAction_Spec{
				EntityRef:    &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"},
				Effect:       newRestrictEffect(),
				DetectionRef: detectionRef,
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
		return srv.ApproveResponseAction(actorCtx, &riskv1.ApproveResponseActionRequest{
			ResponseActionRef: &metav1.ObjectReference{Uid: item.Metadata.Uid, ResourceVersion: version},
		})
	}
	setDisabled := func(isDisabled bool) {
		cc, err := srv.GetClusterConfig(ctx, &riskv1.GetClusterConfigRequest{})
		require.Nil(t, err)
		cc.Spec.Response = &riskv1.ClusterConfig_Spec_Response{IsDisabled: isDisabled}
		_, err = srv.UpdateClusterConfig(ctx, cc)
		require.Nil(t, err)
	}

	policyRef := umetav1.GetObjectReference(policy)
	detectionRef := &metav1.ObjectReference{Uid: "det-uid", Name: "det"}

	item := create(policyRef, detectionRef)

	setDisabled(true)
	_, err = approve(item, item.Metadata.ResourceVersion)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
	manual := create(nil, nil)
	_, err = approve(manual, manual.Metadata.ResourceVersion)
	assert.Nil(t, err)
	rejected := create(policyRef, detectionRef)
	_, err = srv.RejectResponseAction(actorCtx, &riskv1.RejectResponseActionRequest{
		ResponseActionRef: &metav1.ObjectReference{
			Uid:             rejected.Metadata.Uid,
			ResourceVersion: rejected.Metadata.ResourceVersion,
		},
	})
	assert.Nil(t, err)
	setDisabled(false)

	cc, err := srv.GetClusterConfig(ctx, &riskv1.GetClusterConfigRequest{})
	require.Nil(t, err)
	require.NotNil(t, cc.Status.ResponseEnabledAt)
	assert.False(t, cc.Status.ResponseEnabledAt.AsTime().Before(item.Metadata.CreatedAt.AsTime()))

	_, err = approve(item, item.Metadata.ResourceVersion)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)

	item = create(policyRef, detectionRef)

	version := item.Metadata.ResourceVersion
	item.Status.Message = "updated"
	item, err = tst.C.OcteliumC.RiskC().UpdateResponseAction(ctx, item)
	require.Nil(t, err)
	_, err = approve(item, version)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)

	c.state = riskv1.Detection_Status_CLOSED
	_, err = approve(item, item.Metadata.ResourceVersion)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)

	c.state = riskv1.Detection_Status_ACTIVE
	c.closedAt = pbutils.Now()
	_, err = approve(item, item.Metadata.ResourceVersion)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
	c.closedAt = nil

	c.isNotFound = true
	_, err = approve(item, item.Metadata.ResourceVersion)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
	c.isNotFound = false

	stale := create(&metav1.ObjectReference{Uid: policy.Metadata.Uid, ResourceVersion: "stale"}, detectionRef)
	_, err = approve(stale, stale.Metadata.ResourceVersion)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)

	item, err = approve(item, item.Metadata.ResourceVersion)
	require.Nil(t, err)
	assert.Equal(t, riskv1.ResponseAction_Status_APPROVED, item.Status.State)

	policy.Spec.IsDisabled = true
	policy, err = srv.UpdateResponsePolicy(ctx, policy)
	require.Nil(t, err)
	disabled := create(umetav1.GetObjectReference(policy), detectionRef)
	_, err = approve(disabled, disabled.Metadata.ResourceVersion)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
}

type fakeDetectionC struct {
	riskv1.MainServiceClient
	state      riskv1.Detection_Status_State
	closedAt   *timestamppb.Timestamp
	isNotFound bool
}

func (c *fakeDetectionC) GetDetection(ctx context.Context,
	req *metav1.GetOptions, opts ...grpc.CallOption) (*riskv1.Detection, error) {
	if c.isNotFound {
		return nil, grpcutils.NotFound("Not found")
	}

	return &riskv1.Detection{
		Metadata: &metav1.Metadata{Uid: req.Uid},
		Status: &riskv1.Detection_Status{
			State:    c.state,
			ClosedAt: c.closedAt,
		},
	}, nil
}

type fakeDetectionItemsC struct {
	riskv1.MainServiceClient
	items []*riskv1.Detection
}

func (c *fakeDetectionItemsC) GetDetection(ctx context.Context,
	req *metav1.GetOptions, opts ...grpc.CallOption) (*riskv1.Detection, error) {
	for _, item := range c.items {
		if item.Metadata.Uid == req.Uid || (req.Uid == "" && item.Metadata.Name == req.Name) {
			return item, nil
		}
	}

	return nil, grpcutils.NotFound("Not found")
}

func TestCreateResponseActionDetection(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	ruleRef := &metav1.ObjectReference{
		ApiVersion: uriskv1.APIVersion, Kind: uriskv1.KindDetectionRule, Uid: "uid-rule", Name: "rule", ResourceVersion: "v1",
	}
	srv := &Server{
		octeliumC: tst.C.OcteliumC,
		celEngine: newTstCELEngine(t),
		c: &fakeDetectionItemsC{
			items: []*riskv1.Detection{
				{
					ApiVersion: uriskv1.APIVersion,
					Kind:       uriskv1.KindDetection,
					Metadata:   &metav1.Metadata{Uid: "uid-det", Name: "det"},
					Status:     &riskv1.Detection_Status{DetectionRuleRef: ruleRef, Severity: riskv1.Severity_HIGH},
				},
				{
					ApiVersion: uriskv1.APIVersion,
					Kind:       uriskv1.KindDetection,
					Metadata:   &metav1.Metadata{Uid: "uid-manual", Name: "manual"},
					Status:     &riskv1.Detection_Status{Severity: riskv1.Severity_LOW},
				},
			},
		},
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

	create := func(detectionRef *metav1.ObjectReference) (*riskv1.ResponseAction, error) {
		return srv.CreateResponseAction(ctx, &riskv1.ResponseAction{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: &riskv1.ResponseAction_Spec{
				EntityRef:    &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: usr.Metadata.Name},
				DetectionRef: detectionRef,
				Effect:       newRestrictEffect(),
			},
		})
	}

	item, err := create(&metav1.ObjectReference{Name: "det"})
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, "uid-det", item.Spec.DetectionRef.Uid)
	assert.Equal(t, "uid-rule", item.Status.DetectionRuleRef.Uid)
	assert.Empty(t, item.Status.DetectionRuleRef.ResourceVersion)
	assert.Equal(t, riskv1.Severity_HIGH, item.Status.Severity)
	assert.Equal(t, "v1", ruleRef.ResourceVersion)

	item, err = create(&metav1.ObjectReference{Name: "manual"})
	require.Nil(t, err, "%+v", err)
	assert.Nil(t, item.Status.DetectionRuleRef)
	assert.Equal(t, riskv1.Severity_LOW, item.Status.Severity)

	item, err = create(nil)
	require.Nil(t, err, "%+v", err)
	assert.Nil(t, item.Status.DetectionRuleRef)
	assert.Equal(t, riskv1.Severity_SEVERITY_UNSET, item.Status.Severity)

	_, err = create(&metav1.ObjectReference{Name: "missing"})
	assert.True(t, grpcerr.IsInvalidArg(err))
}
