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
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	k8scorev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	k8smetav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestAzureKeyVaultValidatesProjectedToken(t *testing.T) {
	for _, tc := range []struct {
		name          string
		authenticated bool
		username      string
		audiences     []string
		err           error
	}{
		{name: "Valid", authenticated: true, username: "system:serviceaccount:octelium:octeliumee-secretman", audiences: []string{azureAudience}},
		{name: "Unauthenticated", username: "system:serviceaccount:octelium:octeliumee-secretman", audiences: []string{azureAudience}},
		{name: "WrongServiceAccount", authenticated: true, username: "system:serviceaccount:octelium:other", audiences: []string{azureAudience}},
		{name: "WrongAudience", authenticated: true, username: "system:serviceaccount:octelium:octeliumee-secretman", audiences: []string{"vault"}},
		{name: "MissingAudience", authenticated: true, username: "system:serviceaccount:octelium:octeliumee-secretman"},
		{name: "ReviewFailure", err: errors.New("TokenReview unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := fake.NewClientset()
			c.PrependReactor("create", "tokenreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
				review := action.(k8stesting.CreateAction).GetObject().(*authenticationv1.TokenReview)
				assert.Equal(t, "projected-token", review.Spec.Token)
				assert.Equal(t, []string{azureAudience}, review.Spec.Audiences)
				return true, &authenticationv1.TokenReview{Status: authenticationv1.TokenReviewStatus{
					Authenticated: tc.authenticated, User: authenticationv1.UserInfo{Username: tc.username},
					Audiences: tc.audiences,
				}}, tc.err
			})
			err := verifyAzureKeyVaultAssertion(t.Context(), c, "projected-token")
			if tc.name == "Valid" {
				require.Nil(t, err)
			} else {
				require.NotNil(t, err)
				assert.NotContains(t, err.Error(), "projected-token")
			}
		})
	}
}

func TestAzureKeyVaultRestoresPodConfiguration(t *testing.T) {
	for _, existingCA := range []bool{false, true} {
		name := "DefaultCA"
		if existingCA {
			name = "ExistingCA"
		}
		t.Run(name, func(t *testing.T) {
			dep := &appsv1.Deployment{
				ObjectMeta: k8smetav1.ObjectMeta{Name: "octeliumee-secretman", Namespace: vutils.K8sNS},
				Spec: appsv1.DeploymentSpec{Template: k8scorev1.PodTemplateSpec{Spec: k8scorev1.PodSpec{
					Containers: []k8scorev1.Container{
						{Name: "secretman", Env: []k8scorev1.EnvVar{{Name: "AZURE_FEDERATED_TOKEN_FILE", Value: "/projected/token"}},
							VolumeMounts: []k8scorev1.VolumeMount{{Name: "original", MountPath: "/original"}}},
						{Name: "sidecar", Env: []k8scorev1.EnvVar{{Name: "ORIGINAL", Value: "value"}}},
					},
					Volumes:     []k8scorev1.Volume{{Name: "original"}},
					HostAliases: []k8scorev1.HostAlias{{IP: "192.0.2.1", Hostnames: []string{"original.example"}}},
				}}},
			}
			if existingCA {
				dep.Spec.Template.Spec.Containers[0].Env = append(dep.Spec.Template.Spec.Containers[0].Env,
					k8scorev1.EnvVar{Name: "SSL_CERT_FILE", Value: "/original/ca.pem"})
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
				configureAzureKeyVault(t, c, wait, "fixture", "192.0.2.2", []byte("test-ca"))
				cur, err := c.AppsV1().Deployments(vutils.K8sNS).Get(t.Context(), dep.Name, k8smetav1.GetOptions{})
				require.Nil(t, err)
				assert.Equal(t, 1, waits)
				assert.Contains(t, cur.Spec.Template.Spec.Containers[0].Env,
					k8scorev1.EnvVar{Name: "SSL_CERT_FILE", Value: "/etc/octelium-e2e-azure/ca.pem"})
				assert.Contains(t, cur.Spec.Template.Spec.HostAliases,
					k8scorev1.HostAlias{IP: "192.0.2.2", Hostnames: []string{azureVaultHost, azureLoginHost}})
				cm, err := c.CoreV1().ConfigMaps(vutils.K8sNS).Get(t.Context(), "fixture", k8smetav1.GetOptions{})
				require.Nil(t, err)
				assert.Equal(t, "test-ca", cm.Data["ca.pem"])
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
			_, err = c.CoreV1().ConfigMaps(vutils.K8sNS).Get(t.Context(), "fixture", k8smetav1.GetOptions{})
			assert.True(t, k8serr.IsNotFound(err))
		})
	}
}
