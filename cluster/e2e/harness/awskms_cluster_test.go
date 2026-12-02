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

	"github.com/aws/aws-sdk-go-v2/aws"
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
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestAWSKMSValidatesProjectedToken(t *testing.T) {
	for _, tc := range []struct {
		name          string
		authenticated bool
		username      string
		audiences     []string
		err           error
	}{
		{name: "Valid", authenticated: true, username: "system:serviceaccount:octelium:octeliumee-secretman", audiences: []string{awsKMSAudience}},
		{name: "Unauthenticated", username: "system:serviceaccount:octelium:octeliumee-secretman", audiences: []string{awsKMSAudience}},
		{name: "WrongServiceAccount", authenticated: true, username: "system:serviceaccount:octelium:other", audiences: []string{awsKMSAudience}},
		{name: "WrongNamespace", authenticated: true, username: "system:serviceaccount:default:octeliumee-secretman", audiences: []string{awsKMSAudience}},
		{name: "WrongAudience", authenticated: true, username: "system:serviceaccount:octelium:octeliumee-secretman", audiences: []string{"vault"}},
		{name: "MissingAudience", authenticated: true, username: "system:serviceaccount:octelium:octeliumee-secretman"},
		{name: "ReviewFailure", err: errors.New("TokenReview unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := fake.NewClientset()
			c.PrependReactor("create", "tokenreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
				review := action.(k8stesting.CreateAction).GetObject().(*authenticationv1.TokenReview)
				assert.Equal(t, "projected-token", review.Spec.Token)
				assert.Equal(t, []string{awsKMSAudience}, review.Spec.Audiences)
				return true, &authenticationv1.TokenReview{Status: authenticationv1.TokenReviewStatus{
					Authenticated: tc.authenticated, User: authenticationv1.UserInfo{Username: tc.username},
					Audiences: tc.audiences,
				}}, tc.err
			})
			err := verifyAWSKMSAssertion(t.Context(), c, "projected-token")
			if tc.name == "Valid" {
				require.Nil(t, err)
			} else {
				require.NotNil(t, err)
				assert.NotContains(t, err.Error(), "projected-token")
			}
		})
	}
}

func TestAWSKMSRestoresPodConfiguration(t *testing.T) {
	dep := &appsv1.Deployment{
		ObjectMeta: k8smetav1.ObjectMeta{Name: "octeliumee-secretman", Namespace: vutils.K8sNS},
		Spec: appsv1.DeploymentSpec{Template: k8scorev1.PodTemplateSpec{Spec: k8scorev1.PodSpec{
			Containers: []k8scorev1.Container{
				{Name: "secretman", Env: []k8scorev1.EnvVar{
					{Name: "AZURE_FEDERATED_TOKEN_FILE", Value: "/azure/token"},
					{Name: "AWS_ENDPOINT_URL_KMS", Value: "https://previous.example"},
					{Name: "AWS_CONTAINER_CREDENTIALS_FULL_URI", Value: "http://previous.example"},
					{Name: "AWS_SESSION_TOKEN", Value: "previous-session"},
				}, VolumeMounts: []k8scorev1.VolumeMount{{Name: "aws-token", MountPath: "/var/run/secrets/octelium/aws"}}},
				{Name: "sidecar", Env: []k8scorev1.EnvVar{{Name: "AWS_REGION", Value: "us-west-2"}}},
			},
			Volumes: []k8scorev1.Volume{{Name: "aws-token"}},
		}}},
	}
	c := fake.NewClientset(dep)
	var waits, conflicts int
	wait := func(ctx context.Context, name string) error {
		require.Nil(t, ctx.Err())
		_, ok := ctx.Deadline()
		require.True(t, ok)
		assert.Equal(t, dep.Name, name)
		waits++
		return nil
	}
	t.Run("Configure", func(t *testing.T) {
		configureAWSKMS(t, c, wait, &AWSKMS{
			URL: "http://192.0.2.1:12345", defaultCreds: aws.Credentials{AccessKeyID: "issued-key", SecretAccessKey: "issued-secret"},
		})
		cur, err := c.AppsV1().Deployments(vutils.K8sNS).Get(t.Context(), dep.Name, k8smetav1.GetOptions{})
		require.Nil(t, err)
		assert.Equal(t, 1, waits)
		env := map[string]string{}
		for _, item := range cur.Spec.Template.Spec.Containers[0].Env {
			env[item.Name] = item.Value
		}
		assert.Equal(t, "http://192.0.2.1:12345", env["AWS_ENDPOINT_URL_KMS"])
		assert.Equal(t, "http://192.0.2.1:12345", env["AWS_ENDPOINT_URL_STS"])
		assert.Equal(t, "issued-key", env["AWS_ACCESS_KEY_ID"])
		assert.Equal(t, "true", env["AWS_EC2_METADATA_DISABLED"])
		assert.Equal(t, "/dev/null", env["AWS_CONFIG_FILE"])
		assert.Equal(t, "/azure/token", env["AZURE_FEDERATED_TOKEN_FILE"])
		assert.NotContains(t, env, "AWS_SESSION_TOKEN")
		assert.NotContains(t, env, "AWS_CONTAINER_CREDENTIALS_FULL_URI")
		cur.Annotations = map[string]string{"another-test": "preserved"}
		_, err = c.AppsV1().Deployments(vutils.K8sNS).Update(t.Context(), cur, k8smetav1.UpdateOptions{})
		require.Nil(t, err)
		c.PrependReactor("update", "deployments", func(action k8stesting.Action) (bool, runtime.Object, error) {
			if conflicts == 0 {
				conflicts++
				return true, nil, k8serr.NewConflict(schema.GroupResource{Group: "apps", Resource: "deployments"}, dep.Name, errors.New("changed"))
			}
			return false, nil, nil
		})
		t.Cleanup(func() { require.ErrorIs(t, t.Context().Err(), context.Canceled) })
	})
	assert.Equal(t, 2, waits)
	assert.Equal(t, 1, conflicts)
	cur, err := c.AppsV1().Deployments(vutils.K8sNS).Get(t.Context(), dep.Name, k8smetav1.GetOptions{})
	require.Nil(t, err)
	assert.Equal(t, dep.Spec.Template.Spec, cur.Spec.Template.Spec)
	assert.Equal(t, "preserved", cur.Annotations["another-test"])
}
