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

	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	k8scorev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	k8smetav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestSetVolumes(t *testing.T) {
	ctx := context.Background()
	g := &Genesis{
		k8sC: fake.NewClientset(),
	}

	getSizes := func() map[string]string {
		pvcList, err := g.k8sC.CoreV1().PersistentVolumeClaims(vutils.K8sNS).List(ctx, k8smetav1.ListOptions{})
		require.NoError(t, err)
		ret := make(map[string]string)
		for _, item := range pvcList.Items {
			size := item.Spec.Resources.Requests[k8scorev1.ResourceStorage]
			ret[item.Name] = size.String()
		}
		return ret
	}

	require.NoError(t, g.setVolumes(ctx))
	assert.Equal(t, map[string]string{
		"octelium-logstore":        "50000Mi",
		"octelium-metricstore":     "20000Mi",
		"octelium-riskman":         "20000Mi",
		"octelium-rscstore":        "10000Mi",
		"octelium-notificationman": "5000Mi",
	}, getSizes())
}

func TestSetVolumesKeepsExistingVolumes(t *testing.T) {
	ctx := context.Background()
	g := &Genesis{
		k8sC: fake.NewClientset(),
	}

	for name, size := range map[string]string{
		"octelium-logstore":    "5000Mi",
		"octelium-metricstore": "200Gi",
		"octelium-rscstore":    "5000Mi",
	} {
		pvc := g.getPVC(name, 5000, "custom")
		pvc.Spec.Resources.Requests[k8scorev1.ResourceStorage] = resource.MustParse(size)
		_, err := g.k8sC.CoreV1().PersistentVolumeClaims(vutils.K8sNS).Create(ctx, pvc, k8smetav1.CreateOptions{})
		require.NoError(t, err)
	}

	before, err := g.k8sC.CoreV1().PersistentVolumeClaims(vutils.K8sNS).List(ctx, k8smetav1.ListOptions{})
	require.NoError(t, err)

	require.NoError(t, g.setVolumes(ctx))

	for _, item := range before.Items {
		pvc, err := g.k8sC.CoreV1().PersistentVolumeClaims(vutils.K8sNS).Get(ctx, item.Name, k8smetav1.GetOptions{})
		require.NoError(t, err)
		assert.Equal(t, item.Spec, pvc.Spec, item.Name)
	}

	after, err := g.k8sC.CoreV1().PersistentVolumeClaims(vutils.K8sNS).List(ctx, k8smetav1.ListOptions{})
	require.NoError(t, err)
	assert.Len(t, after.Items, 5)
}
