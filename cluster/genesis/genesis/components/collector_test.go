// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package components

import (
	"testing"

	"github.com/octelium/octelium/apis/main/corev1"
	ometav1 "github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	k8scorev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestCollectorDeploymentQueueStorageAndProbes(t *testing.T) {
	opts := &CommonOpts{}
	opts.ClusterConfig = &corev1.ClusterConfig{Metadata: &ometav1.Metadata{Name: "default"}, Spec: &corev1.ClusterConfig_Spec{}, Status: &corev1.ClusterConfig_Status{Domain: "example.com"}}
	opts.Region = &corev1.Region{Metadata: &ometav1.Metadata{Name: "default", Uid: "region-uid"}, Spec: &corev1.Region_Spec{}, Status: &corev1.Region_Status{}}

	deployment := getCollectorDeployment(opts)
	spec := deployment.Spec.Template.Spec

	var volume *k8scorev1.Volume
	for idx := range spec.Volumes {
		if spec.Volumes[idx].Name == collectorDataVolumeName {
			volume = &spec.Volumes[idx]
		}
	}
	require.NotNil(t, volume)
	require.NotNil(t, volume.EmptyDir)
	require.NotNil(t, volume.EmptyDir.SizeLimit)
	assert.Zero(t, volume.EmptyDir.SizeLimit.Cmp(resource.MustParse("2Gi")))

	var container *k8scorev1.Container
	for idx := range spec.Containers {
		if spec.Containers[idx].Name == componentCollector {
			container = &spec.Containers[idx]
		}
	}
	require.NotNil(t, container)

	assert.Contains(t, container.VolumeMounts, k8scorev1.VolumeMount{
		Name:      collectorDataVolumeName,
		MountPath: collectorDataMountPath,
	})
	assert.Contains(t, container.Env, k8scorev1.EnvVar{
		Name:  "OCTELIUM_COLLECTOR_STORAGE_DIR",
		Value: collectorDataMountPath,
	})

	require.NotNil(t, container.ReadinessProbe)
	require.NotNil(t, container.ReadinessProbe.GRPC)
	assert.EqualValues(t, vutils.HealthCheckPortMain, container.ReadinessProbe.GRPC.Port)
	require.NotNil(t, container.ReadinessProbe.GRPC.Service)
	assert.Equal(t, "readiness", *container.ReadinessProbe.GRPC.Service)

	require.NotNil(t, container.LivenessProbe)
	require.NotNil(t, container.LivenessProbe.GRPC)
	assert.Nil(t, container.LivenessProbe.GRPC.Service)
	assert.True(t, *container.SecurityContext.ReadOnlyRootFilesystem)
}
