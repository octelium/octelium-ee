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

func (c *fakeMainC) ListSignal(ctx context.Context,
	req *riskv1.ListSignalOptions, opts ...grpc.CallOption) (*riskv1.SignalList, error) {
	c.calls = append(c.calls, "ListSignal")
	return &riskv1.SignalList{
		Items: []*riskv1.Signal{{Metadata: &metav1.Metadata{Name: "sig"}}},
	}, nil
}

func (c *fakeMainC) GetSignal(ctx context.Context,
	req *metav1.GetOptions, opts ...grpc.CallOption) (*riskv1.Signal, error) {
	c.calls = append(c.calls, "GetSignal")
	return &riskv1.Signal{Metadata: &metav1.Metadata{Name: req.Name}}, nil
}

func (c *fakeMainC) GetSignalSummary(ctx context.Context,
	req *riskv1.GetSignalSummaryRequest, opts ...grpc.CallOption) (*riskv1.GetSignalSummaryResponse, error) {
	c.calls = append(c.calls, "GetSignalSummary")
	return &riskv1.GetSignalSummaryResponse{TotalCount: 3}, nil
}

func (c *fakeMainC) GetStatus(ctx context.Context,
	req *riskv1.GetStatusRequest, opts ...grpc.CallOption) (*riskv1.GetStatusResponse, error) {
	c.calls = append(c.calls, "GetStatus")
	return &riskv1.GetStatusResponse{}, nil
}

func (c *fakeMainC) PreviewDetection(ctx context.Context,
	req *riskv1.PreviewDetectionRequest, opts ...grpc.CallOption) (*riskv1.PreviewDetectionResponse, error) {
	c.calls = append(c.calls, "PreviewDetection")
	return &riskv1.PreviewDetectionResponse{TotalCount: 1}, nil
}

func TestDetection(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv := &Server{
		octeliumC: tst.C.OcteliumC,
	}

	tmpl := riskutils.GetTemplates()[0]

	det, err := srv.CreateDetection(ctx, &riskv1.Detection{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: tmpl.Spec,
	})
	require.Nil(t, err, "%+v", err)
	assert.NotEmpty(t, det.Metadata.Uid)
	assert.True(t, proto.Equal(tmpl.Spec, det.Spec))

	_, err = srv.CreateDetection(ctx, &riskv1.Detection{
		Metadata: &metav1.Metadata{
			Name: det.Metadata.Name,
		},
		Spec: tmpl.Spec,
	})
	assert.True(t, grpcerr.AlreadyExists(err))

	_, err = srv.CreateDetection(ctx, &riskv1.Detection{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &riskv1.Detection_Spec{
			Severity: riskv1.Severity_HIGH,
		},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = srv.CreateDetection(ctx, &riskv1.Detection{
		Metadata: &metav1.Metadata{},
		Spec:     tmpl.Spec,
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	detG, err := srv.GetDetection(ctx, &metav1.GetOptions{Uid: det.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, det.Metadata.Name, detG.Metadata.Name)

	detList, err := srv.ListDetection(ctx, &riskv1.ListDetectionOptions{})
	require.Nil(t, err)
	found := false
	for _, item := range detList.Items {
		if item.Metadata.Uid == det.Metadata.Uid {
			found = true
		}
	}
	assert.True(t, found)

	invalid := proto.Clone(det).(*riskv1.Detection)
	invalid.Spec.Type = nil
	_, err = srv.UpdateDetection(ctx, invalid)
	assert.True(t, grpcerr.IsInvalidArg(err))

	det.Spec.IsDisabled = true
	det.Spec.Severity = riskv1.Severity_CRITICAL
	detU, err := srv.UpdateDetection(ctx, det)
	require.Nil(t, err, "%+v", err)
	assert.True(t, detU.Spec.IsDisabled)
	assert.Equal(t, riskv1.Severity_CRITICAL, detU.Spec.Severity)

	_, err = srv.DeleteDetection(ctx, &metav1.DeleteOptions{})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = srv.DeleteDetection(ctx, &metav1.DeleteOptions{Uid: "not-a-uid"})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = srv.DeleteDetection(ctx, &metav1.DeleteOptions{Name: "Invalid Name"})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = srv.DeleteDetection(ctx, &metav1.DeleteOptions{Uid: det.Metadata.Uid})
	require.Nil(t, err)

	_, err = srv.GetDetection(ctx, &metav1.GetOptions{Uid: det.Metadata.Uid})
	assert.True(t, grpcerr.IsNotFound(err))

	_, err = srv.DeleteDetection(ctx, &metav1.DeleteOptions{Uid: det.Metadata.Uid})
	assert.True(t, grpcerr.IsNotFound(err))
}

func TestListDetectionTemplate(t *testing.T) {
	srv := &Server{}

	resp, err := srv.ListDetectionTemplate(context.Background(), &riskv1.ListDetectionTemplateOptions{})
	require.Nil(t, err)
	assert.Equal(t, len(riskutils.GetTemplates()), len(resp.Items))
	assert.Equal(t, uint32(len(resp.Items)), resp.ListResponseMeta.TotalCount)
	for _, item := range resp.Items {
		assert.Nil(t, riskutils.ValidateSpec(item.Spec), item.Name)
	}
}

func TestProxy(t *testing.T) {
	ctx := context.Background()
	c := &fakeMainC{}
	srv := &Server{
		c: c,
	}

	list, err := srv.ListSignal(ctx, &riskv1.ListSignalOptions{})
	require.Nil(t, err)
	assert.Len(t, list.Items, 1)

	sig, err := srv.GetSignal(ctx, &metav1.GetOptions{Name: "sig-1"})
	require.Nil(t, err)
	assert.Equal(t, "sig-1", sig.Metadata.Name)

	summary, err := srv.GetSignalSummary(ctx, &riskv1.GetSignalSummaryRequest{})
	require.Nil(t, err)
	assert.Equal(t, uint32(3), summary.TotalCount)

	_, err = srv.GetStatus(ctx, &riskv1.GetStatusRequest{})
	require.Nil(t, err)

	_, err = srv.PreviewDetection(ctx, &riskv1.PreviewDetectionRequest{
		Spec: &riskv1.Detection_Spec{},
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	resp, err := srv.PreviewDetection(ctx, &riskv1.PreviewDetectionRequest{
		Spec: riskutils.GetTemplates()[0].Spec,
	})
	require.Nil(t, err)
	assert.Equal(t, uint32(1), resp.TotalCount)

	assert.Equal(t, []string{"ListSignal", "GetSignal", "GetSignalSummary", "GetStatus", "PreviewDetection"}, c.calls)
}
