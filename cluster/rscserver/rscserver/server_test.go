// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package rscserver

import (
	"context"
	"testing"

	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	otests "github.com/octelium/octelium/cluster/common/tests"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestInitResourcesRecoverPartialInitialization(t *testing.T) {
	for _, keep := range []string{"neither", "enterprise", "access"} {
		t.Run(keep, func(t *testing.T) {
			tst, err := otests.Initialize(nil)
			require.NoError(t, err)
			t.Cleanup(func() { tst.Destroy() })
			srv, err := NewServer(t.Context())
			require.NoError(t, err)
			t.Cleanup(srv.inner.Stop)
			var existing umetav1.ResourceObjectI
			if keep == "enterprise" {
				existing, err = srv.CreateResource(t.Context(), &enterprisev1.ClusterConfig{Metadata: &metav1.Metadata{Name: "default", Description: "preserve-enterprise"}}, "enterprise", "v1", "ClusterConfig")
				require.NoError(t, err)
			} else if keep == "access" {
				existing, err = srv.CreateResource(t.Context(), &accessv1.ClusterConfig{Metadata: &metav1.Metadata{Name: "default", Description: "preserve-access"}}, "access", "v1", "ClusterConfig")
				require.NoError(t, err)
			}
			require.NoError(t, srv.setInitResources(t.Context()))
			for _, api := range []string{"enterprise", "access"} {
				first, err := srv.GetResource(t.Context(), &rmetav1.GetOptions{Name: "default"}, api, "v1", "ClusterConfig")
				require.NoError(t, err)
				assert.Equal(t, api+"/v1", first.GetApiVersion())
				if api == keep {
					assert.True(t, proto.Equal(existing, first))
				}
				assert.Equal(t, "ClusterConfig", first.GetKind())
				require.NotEmpty(t, first.GetMetadata().Uid)
				require.NoError(t, srv.setInitResources(t.Context()))
				second, err := srv.GetResource(t.Context(), &rmetav1.GetOptions{Name: "default"}, api, "v1", "ClusterConfig")
				require.NoError(t, err)
				assert.True(t, proto.Equal(first, second))
			}
		})
	}
}

func TestNewServerHonorsCanceledStartup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	srv, err := NewServer(ctx)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, srv)
}
