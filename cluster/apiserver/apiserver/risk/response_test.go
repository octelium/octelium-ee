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

	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (c *fakeMainC) ResolveCase(ctx context.Context,
	req *riskv1.ResolveCaseRequest, opts ...grpc.CallOption) (*riskv1.Case, error) {
	c.calls = append(c.calls, "ResolveCase")
	return &riskv1.Case{Metadata: &metav1.Metadata{Name: req.CaseRef.Name}}, nil
}

func (c *fakeMainC) SetEntityRisk(ctx context.Context,
	req *riskv1.SetEntityRiskRequest, opts ...grpc.CallOption) (*riskv1.EntityRisk, error) {
	c.calls = append(c.calls, "SetEntityRisk")
	return &riskv1.EntityRisk{EntityRef: req.EntityRef, Level: req.Level}, nil
}

func newTestResponsePolicySpec() *riskv1.ResponsePolicy_Spec {
	return &riskv1.ResponsePolicy_Spec{
		Mode: riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
		Trigger: &riskv1.ResponsePolicy_Spec_Trigger{
			Type: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_{
				RiskLevel: &riskv1.ResponsePolicy_Spec_Trigger_RiskLevel{
					EntityKind: riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_USER,
					MinLevel:   riskv1.Severity_HIGH,
				},
			},
		},
		Actions: []*riskv1.Action_Spec{
			{
				Type: &riskv1.Action_Spec_RestrictAccess_{
					RestrictAccess: &riskv1.Action_Spec_RestrictAccess{},
				},
			},
		},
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
	invalid.Actions[0].User = "alice"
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

func TestAction(t *testing.T) {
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

	restrict, err := srv.CreateAction(ctx, &riskv1.Action{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &riskv1.Action_Spec{
			User: usr.Metadata.Name,
			Type: &riskv1.Action_Spec_RestrictAccess_{
				RestrictAccess: &riskv1.Action_Spec_RestrictAccess{},
			},
		},
	})
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, riskv1.Action_Status_APPROVED, restrict.Status.State)
	assert.Equal(t, usr.Metadata.Uid, restrict.Status.UserRef.Uid)
	assert.Nil(t, restrict.Status.SessionRef)

	revoke, err := srv.CreateAction(ctx, &riskv1.Action{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &riskv1.Action_Spec{
			Session: sess.Metadata.Name,
			Type: &riskv1.Action_Spec_RevokeSession_{
				RevokeSession: &riskv1.Action_Spec_RevokeSession{},
			},
		},
	})
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, usr.Metadata.Name, revoke.Spec.User)
	assert.Equal(t, sess.Metadata.Uid, revoke.Status.SessionRef.Uid)
	assert.Equal(t, usr.Metadata.Uid, revoke.Status.UserRef.Uid)

	_, err = srv.CreateAction(ctx, &riskv1.Action{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &riskv1.Action_Spec{
			User:    "other",
			Session: sess.Metadata.Name,
			Type: &riskv1.Action_Spec_RevokeSession_{
				RevokeSession: &riskv1.Action_Spec_RevokeSession{},
			},
		},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = srv.CreateAction(ctx, &riskv1.Action{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &riskv1.Action_Spec{
			User: "missing",
			Type: &riskv1.Action_Spec_RestrictAccess_{
				RestrictAccess: &riskv1.Action_Spec_RestrictAccess{},
			},
		},
	})
	assert.True(t, grpcerr.IsNotFound(err))

	ref := &metav1.ObjectReference{Name: restrict.Metadata.Name}

	_, err = srv.ApproveAction(ctx, &riskv1.ApproveActionRequest{ActionRef: ref})
	assert.True(t, grpcerr.IsInvalidArg(err))
	_, err = srv.RevertAction(ctx, &riskv1.RevertActionRequest{ActionRef: ref})
	assert.True(t, grpcerr.IsInvalidArg(err))

	restrict.Status.State = riskv1.Action_Status_PENDING_APPROVAL
	restrict.Status.ApprovalExpiresAt = pbutils.Timestamp(time.Now().Add(time.Hour))
	_, err = tst.C.OcteliumC.RiskC().UpdateAction(ctx, restrict)
	require.Nil(t, err)

	action, err := srv.ApproveAction(ctx, &riskv1.ApproveActionRequest{ActionRef: ref})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Action_Status_APPROVED, action.Status.State)

	action.Status.State = riskv1.Action_Status_APPLIED
	_, err = tst.C.OcteliumC.RiskC().UpdateAction(ctx, action)
	require.Nil(t, err)

	action, err = srv.RevertAction(ctx, &riskv1.RevertActionRequest{ActionRef: ref, Reason: "false alarm"})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Action_Status_REVERTING, action.Status.State)
	assert.Equal(t, "false alarm", action.Status.Message)

	revoke.Status.State = riskv1.Action_Status_PENDING_APPROVAL
	_, err = tst.C.OcteliumC.RiskC().UpdateAction(ctx, revoke)
	require.Nil(t, err)

	action, err = srv.RejectAction(ctx, &riskv1.RejectActionRequest{
		ActionRef: &metav1.ObjectReference{Uid: revoke.Metadata.Uid},
		Reason:    "expected",
	})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Action_Status_REJECTED, action.Status.State)

	actionList, err := srv.ListAction(ctx, &riskv1.ListActionOptions{})
	require.Nil(t, err)
	assert.Len(t, actionList.Items, 2)
}

func TestRiskClusterConfig(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	fakeC := &fakeMainC{}
	srv := &Server{
		octeliumC: tst.C.OcteliumC,
		c:         fakeC,
	}

	cc, err := srv.GetClusterConfig(ctx, &riskv1.GetClusterConfigRequest{})
	require.Nil(t, err)

	cc.Spec.Publication = &riskv1.ClusterConfig_Spec_Publication{IsEnabled: true}
	cc.Spec.ProtectedGroups = []string{"break-glass"}
	ccU, err := srv.UpdateClusterConfig(ctx, cc)
	require.Nil(t, err)
	assert.True(t, ccU.Spec.Publication.IsEnabled)

	cc.Spec.ProtectedUsers = []string{""}
	_, err = srv.UpdateClusterConfig(ctx, cc)
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = srv.ResolveCase(ctx, &riskv1.ResolveCaseRequest{CaseRef: &metav1.ObjectReference{Name: "case"}})
	require.Nil(t, err)
	_, err = srv.SetEntityRisk(ctx, &riskv1.SetEntityRiskRequest{EntityRef: &metav1.ObjectReference{Name: "alice"}})
	require.Nil(t, err)
	assert.Equal(t, []string{"ResolveCase", "SetEntityRisk"}, fakeC.calls)
}

func TestActionApprovalDeadline(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv := &Server{
		octeliumC: tst.C.OcteliumC,
	}

	create := func(approvalExpiresAt *timestamppb.Timestamp) *riskv1.Action {
		ret, err := tst.C.OcteliumC.RiskC().CreateAction(ctx, &riskv1.Action{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: &riskv1.Action_Spec{
				User: "alice",
				Type: &riskv1.Action_Spec_RestrictAccess_{
					RestrictAccess: &riskv1.Action_Spec_RestrictAccess{},
				},
			},
			Status: &riskv1.Action_Status{
				State:             riskv1.Action_Status_PENDING_APPROVAL,
				ApprovalExpiresAt: approvalExpiresAt,
			},
		})
		require.Nil(t, err)
		return ret
	}

	for _, item := range []*riskv1.Action{
		create(pbutils.Timestamp(time.Now().Add(-time.Minute))),
		create(nil),
	} {
		_, err = srv.ApproveAction(ctx, &riskv1.ApproveActionRequest{
			ActionRef: &metav1.ObjectReference{Uid: item.Metadata.Uid},
		})
		assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)
	}

	item := create(pbutils.Timestamp(time.Now().Add(time.Minute)))
	_, err = srv.ApproveAction(ctx, &riskv1.ApproveActionRequest{
		ActionRef: &metav1.ObjectReference{Uid: item.Metadata.Uid, Name: "other"},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	action, err := srv.ApproveAction(ctx, &riskv1.ApproveActionRequest{
		ActionRef: &metav1.ObjectReference{Uid: item.Metadata.Uid, Name: item.Metadata.Name},
	})
	require.Nil(t, err)
	assert.Equal(t, riskv1.Action_Status_APPROVED, action.Status.State)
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

	cc.Spec.ProtectedGroups = []string{"break-glass"}
	ccU, err := srv.UpdateClusterConfig(ctx, pbutils.Clone(cc).(*riskv1.ClusterConfig))
	require.Nil(t, err)

	cc.Spec.ProtectedGroups = nil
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
