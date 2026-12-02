// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package harness

import (
	"context"
	"testing"
	"time"

	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	k8scorev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	k8smetav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestGCPKMSRestoresPodConfiguration(t *testing.T) {
	dep := &appsv1.Deployment{
		ObjectMeta: k8smetav1.ObjectMeta{Name: "octeliumee-secretman", Namespace: vutils.K8sNS},
		Spec: appsv1.DeploymentSpec{Template: k8scorev1.PodTemplateSpec{Spec: k8scorev1.PodSpec{
			Containers: []k8scorev1.Container{
				{Name: "secretman", Env: []k8scorev1.EnvVar{
					{Name: "GOOGLE_APPLICATION_CREDENTIALS", Value: "/original/credentials.json"},
					{Name: "GOOGLE_API_USE_MTLS_ENDPOINT", Value: "always"},
					{Name: "SSL_CERT_FILE", Value: "/original/ca.pem"},
					{Name: "ORIGINAL", Value: "preserved"},
				}, VolumeMounts: []k8scorev1.VolumeMount{{Name: "original", MountPath: "/original"}}},
				{Name: "sidecar", Env: []k8scorev1.EnvVar{{Name: "ORIGINAL", Value: "sidecar"}}},
			},
			Volumes:     []k8scorev1.Volume{{Name: "original"}},
			HostAliases: []k8scorev1.HostAlias{{IP: "192.0.2.1", Hostnames: []string{gcpKMSHost, "original.example"}}},
		}}},
	}
	c := fake.NewClientset(dep)
	var waits int
	wait := func(ctx context.Context, name string) error {
		require.Nil(t, ctx.Err())
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.True(t, time.Until(deadline) <= 3*time.Minute)
		assert.Equal(t, dep.Name, name)
		waits++
		return nil
	}
	t.Run("Configure", func(t *testing.T) {
		configureGCPKMS(t, c, wait, "fixture", "192.0.2.2", []byte("test-ca"), []byte("test-credentials"))
		assert.Equal(t, 1, waits)
		cur, err := c.AppsV1().Deployments(vutils.K8sNS).Get(t.Context(), dep.Name, k8smetav1.GetOptions{})
		require.Nil(t, err)
		assert.Equal(t, []k8scorev1.EnvVar{
			{Name: "ORIGINAL", Value: "preserved"},
			{Name: "GOOGLE_APPLICATION_CREDENTIALS", Value: "/etc/octelium-e2e-gcp/credentials.json"},
			{Name: "SSL_CERT_FILE", Value: "/etc/octelium-e2e-gcp/ca.pem"},
			{Name: "GOOGLE_API_USE_MTLS_ENDPOINT", Value: "never"},
			{Name: "GOOGLE_API_USE_CLIENT_CERTIFICATE", Value: "false"},
		}, cur.Spec.Template.Spec.Containers[0].Env)
		assert.Equal(t, dep.Spec.Template.Spec.Containers[1], cur.Spec.Template.Spec.Containers[1])
		assert.Contains(t, cur.Spec.Template.Spec.Containers[0].VolumeMounts,
			k8scorev1.VolumeMount{Name: "fixture", MountPath: "/etc/octelium-e2e-gcp", ReadOnly: true})
		assert.Equal(t, []k8scorev1.HostAlias{
			{IP: "192.0.2.1", Hostnames: []string{"original.example"}},
			{IP: "192.0.2.2", Hostnames: []string{gcpKMSHost}},
		}, cur.Spec.Template.Spec.HostAliases)
		secret, err := c.CoreV1().Secrets(vutils.K8sNS).Get(t.Context(), "fixture", k8smetav1.GetOptions{})
		require.Nil(t, err)
		assert.Equal(t, map[string][]byte{"ca.pem": []byte("test-ca"), "credentials.json": []byte("test-credentials")}, secret.Data)
		cur.Annotations = map[string]string{"another-test": "preserved"}
		_, err = c.AppsV1().Deployments(vutils.K8sNS).Update(t.Context(), cur, k8smetav1.UpdateOptions{})
		require.Nil(t, err)
		t.Cleanup(func() { require.ErrorIs(t, t.Context().Err(), context.Canceled) })
	})
	assert.Equal(t, 2, waits)
	cur, err := c.AppsV1().Deployments(vutils.K8sNS).Get(t.Context(), dep.Name, k8smetav1.GetOptions{})
	require.Nil(t, err)
	assert.Equal(t, dep.Spec.Template.Spec, cur.Spec.Template.Spec)
	assert.Equal(t, "preserved", cur.Annotations["another-test"])
	_, err = c.CoreV1().Secrets(vutils.K8sNS).Get(t.Context(), "fixture", k8smetav1.GetOptions{})
	assert.True(t, k8serr.IsNotFound(err))
}
