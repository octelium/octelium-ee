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

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

type fakeMainC struct {
	riskv1.MainServiceClient
	calls []string
}

func (c *fakeMainC) ListDetection(ctx context.Context,
	req *riskv1.ListDetectionOptions, opts ...grpc.CallOption) (*riskv1.DetectionList, error) {
	c.calls = append(c.calls, "ListDetection")
	return &riskv1.DetectionList{
		Items: []*riskv1.Detection{{Metadata: &metav1.Metadata{Name: "det"}}},
	}, nil
}

func (c *fakeMainC) GetDetection(ctx context.Context,
	req *metav1.GetOptions, opts ...grpc.CallOption) (*riskv1.Detection, error) {
	c.calls = append(c.calls, "GetDetection")
	return &riskv1.Detection{Metadata: &metav1.Metadata{Name: req.Name}}, nil
}

func (c *fakeMainC) GetStatus(ctx context.Context,
	req *riskv1.GetStatusRequest, opts ...grpc.CallOption) (*riskv1.GetStatusResponse, error) {
	c.calls = append(c.calls, "GetStatus")
	return &riskv1.GetStatusResponse{}, nil
}

func (c *fakeMainC) PreviewDetectionRule(ctx context.Context,
	req *riskv1.PreviewDetectionRuleRequest, opts ...grpc.CallOption) (*riskv1.PreviewDetectionRuleResponse, error) {
	c.calls = append(c.calls, "PreviewDetectionRule")
	return &riskv1.PreviewDetectionRuleResponse{TotalCount: 1}, nil
}

func TestDetectionRule(t *testing.T) {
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

	tmpl := riskutils.GetTemplates()[0]

	det, err := srv.CreateDetectionRule(ctx, &riskv1.DetectionRule{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: tmpl.Spec,
	})
	require.Nil(t, err, "%+v", err)
	assert.NotEmpty(t, det.Metadata.Uid)
	assert.True(t, proto.Equal(tmpl.Spec, det.Spec))
	assert.NotEmpty(t, det.Status.Revision)
	assert.NotNil(t, det.Status.RevisedAt)

	_, err = srv.CreateDetectionRule(ctx, &riskv1.DetectionRule{
		Metadata: &metav1.Metadata{
			Name: det.Metadata.Name,
		},
		Spec: tmpl.Spec,
	})
	assert.True(t, grpcerr.AlreadyExists(err))

	_, err = srv.CreateDetectionRule(ctx, &riskv1.DetectionRule{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &riskv1.DetectionRule_Spec{
			Severity: riskv1.Severity_HIGH,
		},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = srv.CreateDetectionRule(ctx, &riskv1.DetectionRule{
		Metadata: &metav1.Metadata{},
		Spec:     tmpl.Spec,
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	for _, match := range []string{"ctx.(", `"not a boolean"`} {
		spec := proto.Clone(tmpl.Spec).(*riskv1.DetectionRule_Spec)
		spec.Condition = &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Match{Match: match}}
		_, err = srv.CreateDetectionRule(ctx, &riskv1.DetectionRule{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: spec,
		})
		assert.True(t, grpcerr.IsInvalidArg(err), match)

		_, err = srv.PreviewDetectionRule(ctx, &riskv1.PreviewDetectionRuleRequest{Spec: spec})
		assert.True(t, grpcerr.IsInvalidArg(err), match)
	}

	detG, err := srv.GetDetectionRule(ctx, &metav1.GetOptions{Uid: det.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, det.Metadata.Name, detG.Metadata.Name)

	detList, err := srv.ListDetectionRule(ctx, &riskv1.ListDetectionRuleOptions{})
	require.Nil(t, err)
	found := false
	for _, item := range detList.Items {
		if item.Metadata.Uid == det.Metadata.Uid {
			found = true
		}
	}
	assert.True(t, found)

	invalid := proto.Clone(det).(*riskv1.DetectionRule)
	invalid.Spec.Type = nil
	_, err = srv.UpdateDetectionRule(ctx, invalid)
	assert.True(t, grpcerr.IsInvalidArg(err))

	invalid = proto.Clone(det).(*riskv1.DetectionRule)
	invalid.Spec.Condition = &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Match{Match: "ctx.("}}
	_, err = srv.UpdateDetectionRule(ctx, invalid)
	assert.True(t, grpcerr.IsInvalidArg(err))

	det.Spec.Condition = &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Match{
		Match: `ctx.authenticationLog.entry.authentication.info.downstream.ipAddress != "10.0.0.1"`,
	}}

	det.Spec.IsDisabled = true
	det.Spec.Severity = riskv1.Severity_CRITICAL
	detU, err := srv.UpdateDetectionRule(ctx, det)
	require.Nil(t, err, "%+v", err)
	assert.True(t, detU.Spec.IsDisabled)
	assert.Equal(t, riskv1.Severity_CRITICAL, detU.Spec.Severity)
	assert.NotEqual(t, det.Status.Revision, detU.Status.Revision)

	revision := detU.Status.Revision
	update := func(fn func(spec *riskv1.DetectionRule_Spec)) *riskv1.DetectionRule {
		fn(detU.Spec)
		detU, err = srv.UpdateDetectionRule(ctx, detU)
		require.Nil(t, err, "%+v", err)
		return detU
	}

	assert.Equal(t, revision, update(func(spec *riskv1.DetectionRule_Spec) {
		spec.Severity = riskv1.Severity_MEDIUM
		spec.Confidence = 40
		spec.MitreTechniqueIDs = []string{"T1110"}
		spec.MergePeriod = &metav1.Duration{Type: &metav1.Duration_Hours{Hours: 2}}
		spec.Risk = &riskv1.DetectionRule_Spec_Risk{BaseScore: 45}
		spec.GetSequence().Window = &metav1.Duration{Type: &metav1.Duration_Minutes{Minutes: 30}}
	}).Status.Revision)

	assert.Equal(t, revision, update(func(spec *riskv1.DetectionRule_Spec) {
		spec.Mode = riskv1.DetectionRule_Spec_SIGNAL
	}).Status.Revision)
	assert.Equal(t, riskv1.DetectionRule_Spec_SIGNAL, detU.Spec.Mode)

	invalid = proto.Clone(detU).(*riskv1.DetectionRule)
	invalid.Spec.Mode = 100
	_, err = srv.UpdateDetectionRule(ctx, invalid)
	assert.True(t, grpcerr.IsInvalidArg(err))

	assert.Equal(t, revision, update(func(spec *riskv1.DetectionRule_Spec) {
		spec.IsDisabled = true
	}).Status.Revision)

	enabled := update(func(spec *riskv1.DetectionRule_Spec) {
		spec.IsDisabled = false
	}).Status.Revision
	assert.NotEqual(t, revision, enabled)

	assert.NotEqual(t, enabled, update(func(spec *riskv1.DetectionRule_Spec) {
		spec.GetSequence().MinFirstCount = 6
	}).Status.Revision)

	_, err = srv.DeleteDetectionRule(ctx, &metav1.DeleteOptions{})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = srv.DeleteDetectionRule(ctx, &metav1.DeleteOptions{Uid: "not-a-uid"})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = srv.DeleteDetectionRule(ctx, &metav1.DeleteOptions{Name: "Invalid Name"})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = srv.DeleteDetectionRule(ctx, &metav1.DeleteOptions{Uid: det.Metadata.Uid})
	require.Nil(t, err)

	_, err = srv.GetDetectionRule(ctx, &metav1.GetOptions{Uid: det.Metadata.Uid})
	assert.True(t, grpcerr.IsNotFound(err))

	_, err = srv.DeleteDetectionRule(ctx, &metav1.DeleteOptions{Uid: det.Metadata.Uid})
	assert.True(t, grpcerr.IsNotFound(err))
}

func TestDetectionRuleBehavior(t *testing.T) {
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

	spec := riskutils.GetTemplates()[0].Spec
	assert.Equal(t, "failed-authentication", spec.Risk.Behavior)

	create := func() (*riskv1.DetectionRule, error) {
		return srv.CreateDetectionRule(ctx, &riskv1.DetectionRule{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: spec,
		})
	}

	spec.Risk.Behavior = "Failed Authentication"
	_, err = create()
	assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)

	spec.Risk.Behavior = ""
	rule, err := create()
	require.Nil(t, err, "%+v", err)
	revision := rule.Status.Revision

	rule.Spec.Risk.Behavior = "failed-authentication"
	rule, err = srv.UpdateDetectionRule(ctx, rule)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, "failed-authentication", rule.Spec.Risk.Behavior)
	assert.Equal(t, revision, rule.Status.Revision)

	rule.Spec.Risk.Behavior = "failed_authentication"
	_, err = srv.UpdateDetectionRule(ctx, rule)
	assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)

	cc, err := srv.GetClusterConfig(ctx, &riskv1.GetClusterConfigRequest{})
	require.Nil(t, err)
	assert.False(t, cc.Spec.GetScoring().GetIsHighestOnly())

	cc.Spec.Scoring = &riskv1.ClusterConfig_Spec_Scoring{IsHighestOnly: true}
	_, err = srv.UpdateClusterConfig(ctx, cc)
	require.Nil(t, err, "%+v", err)

	cc, err = srv.GetClusterConfig(ctx, &riskv1.GetClusterConfigRequest{})
	require.Nil(t, err)
	assert.True(t, cc.Spec.Scoring.IsHighestOnly)
}

func TestListDetectionRuleTemplate(t *testing.T) {
	srv := &Server{}

	resp, err := srv.ListDetectionRuleTemplate(context.Background(), &riskv1.ListDetectionRuleTemplateOptions{})
	require.Nil(t, err)
	assert.Equal(t, len(riskutils.GetTemplates()), len(resp.Items))
	assert.Equal(t, uint32(len(resp.Items)), resp.ListResponseMeta.TotalCount)
	for _, item := range resp.Items {
		assert.Nil(t, riskutils.ValidateDetectionRuleSpec(item.Spec), item.Name)
	}
}

func TestProxy(t *testing.T) {
	ctx := context.Background()
	c := &fakeMainC{}
	srv := &Server{
		c:         c,
		celEngine: newTstCELEngine(t),
	}

	list, err := srv.ListDetection(ctx, &riskv1.ListDetectionOptions{})
	require.Nil(t, err)
	assert.Len(t, list.Items, 1)

	det, err := srv.GetDetection(ctx, &metav1.GetOptions{Name: "det-1"})
	require.Nil(t, err)
	assert.Equal(t, "det-1", det.Metadata.Name)

	_, err = srv.GetStatus(ctx, &riskv1.GetStatusRequest{})
	require.Nil(t, err)

	_, err = srv.PreviewDetectionRule(ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: &riskv1.DetectionRule_Spec{},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	resp, err := srv.PreviewDetectionRule(ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: riskutils.GetTemplates()[0].Spec,
	})
	require.Nil(t, err)
	assert.Equal(t, uint32(1), resp.TotalCount)

	_, err = srv.TriageDetection(ctx, &riskv1.TriageDetectionRequest{})
	require.Nil(t, err)
	_, err = srv.CreateDetection(ctx, &riskv1.CreateDetectionRequest{EntityRef: &metav1.ObjectReference{Name: "alice"}})
	require.Nil(t, err)
	_, err = srv.ListDetectionEvent(ctx, &riskv1.ListDetectionEventOptions{})
	require.Nil(t, err)

	assert.Equal(t, []string{"ListDetection", "GetDetection", "GetStatus", "PreviewDetectionRule",
		"TriageDetection", "CreateDetection", "ListDetectionEvent"}, c.calls)
}
