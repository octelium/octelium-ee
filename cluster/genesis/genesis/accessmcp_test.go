// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package genesis

import (
	"context"
	"testing"

	oc "github.com/octelium/octelium-ee/cluster/common/components"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/cluster/genesis/genesis/genesisutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes/fake"
)

func TestAccessMCPService(t *testing.T) {
	t.Setenv("OCTELIUM_DOMAIN", "example.com")
	ctx := context.Background()
	t.Setenv("OCTELIUM_REGION_NAME", "")

	tst, err := otests.Initialize(nil)
	require.NoError(t, err, "%+v", err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	for _, name := range []string{"octelium", "octelium-api"} {
		require.NoError(t, genesisutils.CreateOrUpdateNamespace(ctx, tst.C.OcteliumC, &corev1.Namespace{
			Metadata: &metav1.Metadata{
				Name:     name,
				IsSystem: true,
			},
		}))
	}

	g := &Genesis{
		k8sC: fake.NewClientset(),
	}

	assertService := func() *corev1.Service {
		svc, err := tst.C.OcteliumC.CoreC().GetService(ctx, &rmetav1.GetOptions{Name: accessMCPServiceName})
		require.NoError(t, err)
		assert.True(t, svc.Metadata.IsSystem)
		assert.False(t, svc.Metadata.IsUserHidden)
		assert.True(t, svc.Spec.IsPublic)
		assert.False(t, svc.Spec.IsAnonymous)
		assert.Equal(t, corev1.Service_Spec_MCP, svc.Spec.Mode)
		assert.EqualValues(t, 8080, svc.Spec.Port)
		assert.Equal(t, "/mcp", svc.Spec.Config.GetMcp().Endpoint)
		assert.Equal(t, "octelium", svc.Status.NamespaceRef.Name)

		require.NotNil(t, svc.Status.ManagedService)
		assert.Equal(t, oc.GetImage(oc.AccessMCP, ""), svc.Status.ManagedService.Image)
		assert.True(t, svc.Status.ManagedService.ReadOnlyFileSystem)
		assert.EqualValues(t, vutils.HealthCheckPortManagedService,
			svc.Status.ManagedService.HealthCheck.GetGrpc().Port)
		return svc
	}

	require.NoError(t, g.RunInit(ctx, nil))
	svc := assertService()

	svc.Spec.Config = nil
	_, err = tst.C.OcteliumC.CoreC().UpdateService(ctx, svc)
	require.NoError(t, err)

	t.Setenv("OCTELIUM_REGION_NAME", "default")
	require.NoError(t, g.RunUpgrade(ctx, nil))
	upgraded := assertService()
	assert.Equal(t, svc.Metadata.Uid, upgraded.Metadata.Uid)
}
