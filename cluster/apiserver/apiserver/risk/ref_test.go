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

	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestRefKinds(t *testing.T) {
	seen := make(map[protoreflect.FullName]bool)

	var check func(md protoreflect.MessageDescriptor)
	check = func(md protoreflect.MessageDescriptor) {
		if seen[md.FullName()] {
			return
		}
		seen[md.FullName()] = true

		for i := range md.Fields().Len() {
			fd := md.Fields().Get(i)
			if fd.Kind() != protoreflect.MessageKind {
				continue
			}
			if fd.Message().FullName() != (&metav1.ObjectReference{}).ProtoReflect().Descriptor().FullName() {
				check(fd.Message())
				continue
			}
			if fd.Name() != "entityRef" {
				assert.Contains(t, refKinds, string(fd.Name()), fd.FullName())
			}
		}
	}

	for _, spec := range []protoreflect.ProtoMessage{
		&riskv1.DetectionRule_Spec{}, &riskv1.ResponsePolicy_Spec{},
		&riskv1.ResponseAction_Spec{}, &riskv1.ClusterConfig_Spec{},
	} {
		check(spec.ProtoReflect().Descriptor())
	}
}

func TestDetectionRuleRefs(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv := &Server{
		octeliumC: tst.C.OcteliumC,
		celEngine: newTstCELEngine(t),
		c:         &fakeMainC{},
	}

	usr, err := tst.C.OcteliumC.CoreC().CreateUser(ctx, &corev1.User{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   &corev1.User_Spec{Type: corev1.User_Spec_HUMAN},
		Status: &corev1.User_Status{},
	})
	require.Nil(t, err)

	userOf := func(ref *metav1.ObjectReference) *riskv1.DetectionRule_Spec_Condition {
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_UserRef{UserRef: ref}}
	}

	newSpec := func(ref *metav1.ObjectReference) *riskv1.DetectionRule_Spec {
		return &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_HIGH,
			Condition: &riskv1.DetectionRule_Spec_Condition{
				Type: &riskv1.DetectionRule_Spec_Condition_All_{
					All: &riskv1.DetectionRule_Spec_Condition_All{
						Of: []*riskv1.DetectionRule_Spec_Condition{
							{
								Type: &riskv1.DetectionRule_Spec_Condition_Not{
									Not: &riskv1.DetectionRule_Spec_Condition{
										Type: &riskv1.DetectionRule_Spec_Condition_Any_{
											Any: &riskv1.DetectionRule_Spec_Condition_Any{
												Of: []*riskv1.DetectionRule_Spec_Condition{userOf(ref)},
											},
										},
									},
								},
							},
							{
								Type: &riskv1.DetectionRule_Spec_Condition_Not{
									Not: userOf(pbutils.Clone(ref).(*metav1.ObjectReference)),
								},
							},
						},
					},
				},
			},
			Type: &riskv1.DetectionRule_Spec_Threshold_{
				Threshold: &riskv1.DetectionRule_Spec_Threshold{
					GroupBy:  []riskv1.Event_Field{riskv1.Event_USER},
					MinCount: 1,
				},
			},
		}
	}

	rule, err := srv.CreateDetectionRule(ctx, &riskv1.DetectionRule{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: newSpec(&metav1.ObjectReference{Name: usr.Metadata.Name}),
	})
	require.Nil(t, err, "%+v", err)
	for _, ref := range []*metav1.ObjectReference{
		rule.Spec.Condition.GetAll().Of[0].GetNot().GetAny().Of[0].GetUserRef(),
		rule.Spec.Condition.GetAll().Of[1].GetNot().GetUserRef(),
	} {
		assert.Equal(t, usr.Metadata.Uid, ref.Uid)
		assert.Equal(t, usr.Metadata.Name, ref.Name)
		assert.Equal(t, ucorev1.KindUser, ref.Kind)
	}

	for _, ref := range []*metav1.ObjectReference{
		{Name: "missing"},
		{Uid: usr.Metadata.Uid, Name: "other"},
		{Kind: ucorev1.KindSession, Uid: usr.Metadata.Uid},
	} {
		_, err = srv.PreviewDetectionRule(ctx, &riskv1.PreviewDetectionRuleRequest{Spec: newSpec(ref)})
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)

		rule := pbutils.Clone(rule).(*riskv1.DetectionRule)
		rule.Spec = newSpec(ref)
		_, err = srv.UpdateDetectionRule(ctx, rule)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}

	req := &riskv1.PreviewDetectionRuleRequest{Spec: newSpec(&metav1.ObjectReference{Name: usr.Metadata.Name})}
	_, err = srv.PreviewDetectionRule(ctx, req)
	require.Nil(t, err)
	assert.Equal(t, usr.Metadata.Uid, req.Spec.Condition.GetAll().Of[1].GetNot().GetUserRef().Uid)
}
