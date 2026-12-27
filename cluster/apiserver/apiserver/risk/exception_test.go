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
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDetectionRuleExceptions(t *testing.T) {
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
		Spec:   &corev1.User_Spec{Type: corev1.User_Spec_WORKLOAD},
		Status: &corev1.User_Status{},
	})
	require.Nil(t, err)

	newException := func(name string) *riskv1.DetectionRule_Spec_Exception {
		return &riskv1.DetectionRule_Spec_Exception{
			Condition: &riskv1.DetectionRule_Spec_Condition{
				Type: &riskv1.DetectionRule_Spec_Condition_UserRef{UserRef: &metav1.ObjectReference{Name: name}},
			},
			Reason: "The nightly scanner",
		}
	}

	rule, err := srv.CreateDetectionRule(ctx, &riskv1.DetectionRule{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: riskutils.GetTemplates()[0].Spec,
	})
	require.Nil(t, err, "%+v", err)
	assert.True(t, pbutils.IsEqual(rule.Status.RevisedAt, rule.Status.SpecUpdatedAt))

	status := pbutils.Clone(rule.Status).(*riskv1.DetectionRule_Status)
	update := func(fn func(rule *riskv1.DetectionRule)) {
		t.Helper()
		fn(rule)
		rule.Status = nil
		rule, err = srv.UpdateDetectionRule(ctx, rule)
		require.Nil(t, err, "%+v", err)
	}

	update(func(rule *riskv1.DetectionRule) {
		rule.Spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(usr.Metadata.Name)}
	})
	assert.True(t, pbutils.IsEqual(status, rule.Status))
	ref := rule.Spec.Exceptions[0].Condition.GetUserRef()
	assert.Equal(t, usr.Metadata.Uid, ref.Uid)
	assert.Equal(t, ucorev1.KindUser, ref.Kind)

	update(func(rule *riskv1.DetectionRule) {
		rule.Spec.Exceptions[0].ExpiresAt = pbutils.Timestamp(time.Now().Add(-time.Hour))
		rule.Spec.Exceptions[0].Reason = "The weekly scanner"
	})
	assert.True(t, pbutils.IsEqual(status, rule.Status))

	update(func(rule *riskv1.DetectionRule) {
		rule.Metadata.DisplayName = "Renamed"
	})
	assert.Equal(t, "Renamed", rule.Metadata.DisplayName)
	assert.True(t, pbutils.IsEqual(status, rule.Status))

	update(func(rule *riskv1.DetectionRule) {
		rule.Spec.Confidence = 35
	})
	assert.Equal(t, status.Revision, rule.Status.Revision)
	assert.True(t, pbutils.IsEqual(status.RevisedAt, rule.Status.RevisedAt))
	assert.True(t, rule.Status.SpecUpdatedAt.AsTime().After(status.SpecUpdatedAt.AsTime()))
	assert.Len(t, rule.Spec.Exceptions, 1)
	status = pbutils.Clone(rule.Status).(*riskv1.DetectionRule_Status)

	update(func(rule *riskv1.DetectionRule) {
		rule.Spec.Exceptions = nil
	})
	assert.True(t, pbutils.IsEqual(status, rule.Status))

	update(func(rule *riskv1.DetectionRule) {
		rule.Spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(usr.Metadata.Name)}
		rule.Spec.Condition = rule.Spec.Exceptions[0].Condition
	})
	assert.NotEqual(t, status.Revision, rule.Status.Revision)
	assert.True(t, pbutils.IsEqual(rule.Status.RevisedAt, rule.Status.SpecUpdatedAt))

	req := &riskv1.PreviewDetectionRuleRequest{Spec: pbutils.Clone(rule.Spec).(*riskv1.DetectionRule_Spec)}
	req.Spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{newException(usr.Metadata.Name)}
	_, err = srv.PreviewDetectionRule(ctx, req)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, usr.Metadata.Uid, req.Spec.Exceptions[0].Condition.GetUserRef().Uid)

	for _, exception := range []*riskv1.DetectionRule_Spec_Exception{
		newException("missing"),
		{Reason: "No condition"},
		{Condition: newException(usr.Metadata.Name).Condition},
		{
			Condition: &riskv1.DetectionRule_Spec_Condition{
				Type: &riskv1.DetectionRule_Spec_Condition_Match{Match: `ctx.authenticationLog.entry.sessionRef.name == "a"`},
			},
			Reason: "A log expression",
		},
	} {
		invalid := pbutils.Clone(rule).(*riskv1.DetectionRule)
		invalid.Spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{exception}
		_, err = srv.UpdateDetectionRule(ctx, invalid)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
		_, err = srv.PreviewDetectionRule(ctx, &riskv1.PreviewDetectionRuleRequest{Spec: invalid.Spec})
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}
}
