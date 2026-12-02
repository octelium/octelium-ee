// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package components

import (
	"path"
	"strings"
	"testing"

	"github.com/octelium/octelium/apis/main/corev1"
	ometav1 "github.com/octelium/octelium/apis/main/metav1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	k8scorev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func tstSecretManOpts() *CommonOpts {
	opts := &CommonOpts{}
	opts.ClusterConfig = &corev1.ClusterConfig{Metadata: &ometav1.Metadata{Name: "default"}, Spec: &corev1.ClusterConfig_Spec{}, Status: &corev1.ClusterConfig_Status{Domain: "example.com"}}
	opts.Region = &corev1.Region{Metadata: &ometav1.Metadata{Name: "default", Uid: "region-uid"}, Spec: &corev1.Region_Spec{}, Status: &corev1.Region_Status{}}
	return opts
}

func assertSecretManAzureToken(t *testing.T, deployment *appsv1.Deployment) {
	t.Helper()

	var projection *k8scorev1.ServiceAccountTokenProjection
	for _, volume := range deployment.Spec.Template.Spec.Volumes {
		if volume.Name == "azure-federated-token" {
			require.NotNil(t, volume.Projected)
			require.Len(t, volume.Projected.Sources, 1)
			projection = volume.Projected.Sources[0].ServiceAccountToken
		}
	}
	require.NotNil(t, projection)
	assert.Equal(t, "api://AzureADTokenExchange", projection.Audience)
	require.NotNil(t, projection.ExpirationSeconds)
	assert.Equal(t, int64(3600), *projection.ExpirationSeconds)

	require.Len(t, deployment.Spec.Template.Spec.Containers, 1)
	container := deployment.Spec.Template.Spec.Containers[0]

	var mount *k8scorev1.VolumeMount
	for i := range container.VolumeMounts {
		if container.VolumeMounts[i].Name == "azure-federated-token" {
			mount = &container.VolumeMounts[i]
		}
	}
	require.NotNil(t, mount)
	assert.True(t, mount.ReadOnly)
	assert.Empty(t, mount.SubPath)

	var tokenFiles []string
	for _, env := range container.Env {
		if env.Name == "AZURE_FEDERATED_TOKEN_FILE" {
			tokenFiles = append(tokenFiles, env.Value)
		}
	}
	assert.Equal(t, []string{path.Join(mount.MountPath, projection.Path)}, tokenFiles)
	assert.Equal(t, "octeliumee-secretman", deployment.Spec.Template.Spec.ServiceAccountName)
}

func TestSecretManDeploymentProjectsAzureToken(t *testing.T) {
	assertSecretManAzureToken(t, getSecretManDeployment(tstSecretManOpts()))
}

func TestCreateSecretManKeepsAzureTokenAcrossUpgrades(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset()
	opts := tstSecretManOpts()
	opts.K8sC = client

	previous := getSecretManDeployment(opts)
	previous.Spec.Template.Labels["azure.workload.identity/use"] = "true"
	previous.Spec.Template.Spec.Volumes = previous.Spec.Template.Spec.Volumes[:1]
	previous.Spec.Template.Spec.Containers[0].VolumeMounts = previous.Spec.Template.Spec.Containers[0].VolumeMounts[:1]
	_, err := client.AppsV1().Deployments(ns).Create(ctx, previous, metav1.CreateOptions{})
	require.NoError(t, err)

	for range 2 {
		require.NoError(t, CreateSecretMan(ctx, opts))

		deployment, err := client.AppsV1().Deployments(ns).Get(ctx, "octeliumee-secretman", metav1.GetOptions{})
		require.NoError(t, err)
		assertSecretManAzureToken(t, deployment)
		assert.NotContains(t, deployment.Spec.Template.Labels, "azure.workload.identity/use")
	}
}

func TestSecretManDeploymentProjectsAWSToken(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset()
	opts := tstSecretManOpts()
	opts.K8sC = client

	for range 2 {
		require.NoError(t, CreateSecretMan(ctx, opts))

		deployment, err := client.AppsV1().Deployments(ns).Get(ctx, "octeliumee-secretman", metav1.GetOptions{})
		require.NoError(t, err)

		var projection *k8scorev1.ServiceAccountTokenProjection
		for _, volume := range deployment.Spec.Template.Spec.Volumes {
			if volume.Name == "aws-web-identity-token" {
				require.NotNil(t, volume.Projected)
				require.Len(t, volume.Projected.Sources, 1)
				projection = volume.Projected.Sources[0].ServiceAccountToken
			}
		}
		require.NotNil(t, projection)
		assert.Equal(t, "sts.amazonaws.com", projection.Audience)
		require.NotNil(t, projection.ExpirationSeconds)
		assert.Equal(t, int64(3600), *projection.ExpirationSeconds)

		require.Len(t, deployment.Spec.Template.Spec.Containers, 1)
		container := deployment.Spec.Template.Spec.Containers[0]

		var mount *k8scorev1.VolumeMount
		for i := range container.VolumeMounts {
			if container.VolumeMounts[i].Name == "aws-web-identity-token" {
				mount = &container.VolumeMounts[i]
			}
		}
		require.NotNil(t, mount)
		assert.True(t, mount.ReadOnly)
		assert.Empty(t, mount.SubPath)
		assert.Equal(t, "/var/run/secrets/octelium/aws/token", path.Join(mount.MountPath, projection.Path))

		for _, env := range container.Env {
			assert.False(t, strings.HasPrefix(env.Name, "AWS_"), env.Name)
		}
	}
}

func TestSecretManDeploymentProjectsVaultToken(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset()
	opts := tstSecretManOpts()
	opts.K8sC = client

	for range 2 {
		require.NoError(t, CreateSecretMan(ctx, opts))

		deployment, err := client.AppsV1().Deployments(ns).Get(ctx, "octeliumee-secretman", metav1.GetOptions{})
		require.NoError(t, err)

		var projection *k8scorev1.ServiceAccountTokenProjection
		for _, volume := range deployment.Spec.Template.Spec.Volumes {
			if volume.Name == "vault-token" {
				require.NotNil(t, volume.Projected)
				require.Len(t, volume.Projected.Sources, 1)
				projection = volume.Projected.Sources[0].ServiceAccountToken
			}
		}
		require.NotNil(t, projection)
		assert.Equal(t, "vault", projection.Audience)
		require.NotNil(t, projection.ExpirationSeconds)
		assert.Equal(t, int64(600), *projection.ExpirationSeconds)

		require.Len(t, deployment.Spec.Template.Spec.Containers, 1)
		container := deployment.Spec.Template.Spec.Containers[0]

		var mount *k8scorev1.VolumeMount
		for i := range container.VolumeMounts {
			if container.VolumeMounts[i].Name == "vault-token" {
				mount = &container.VolumeMounts[i]
			}
		}
		require.NotNil(t, mount)
		assert.True(t, mount.ReadOnly)
		assert.Empty(t, mount.SubPath)
		assert.Equal(t, "/var/run/secrets/octelium/vault/token", path.Join(mount.MountPath, projection.Path))

		for _, env := range container.Env {
			assert.False(t, strings.HasPrefix(env.Name, "VAULT_"), env.Name)
		}
	}
}
