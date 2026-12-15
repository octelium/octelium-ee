// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package components

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestCreateNotificationManUsesRecreateForNewAndExistingDeployments(t *testing.T) {
	for _, name := range []string{"New", "RollingUpdate"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			client := fake.NewClientset()
			opts := &CommonOpts{}
			opts.K8sC = client
			if name == "RollingUpdate" {
				previous := getNotificationManDeployment(opts)
				previous.Spec.Strategy = appsv1.DeploymentStrategy{
					Type:          appsv1.RollingUpdateDeploymentStrategyType,
					RollingUpdate: &appsv1.RollingUpdateDeployment{},
				}
				_, err := client.AppsV1().Deployments(ns).Create(ctx, previous, metav1.CreateOptions{})
				require.NoError(t, err)
			}

			require.NoError(t, CreateNotificationMan(ctx, opts))
			deployment, err := client.AppsV1().Deployments(ns).Get(ctx,
				getComponentName(componentNotificationMan), metav1.GetOptions{})
			require.NoError(t, err)
			assert.Equal(t, appsv1.RecreateDeploymentStrategyType, deployment.Spec.Strategy.Type)
			assert.Nil(t, deployment.Spec.Strategy.RollingUpdate)
			require.Len(t, deployment.Spec.Template.Spec.Volumes, 1)
			require.NotNil(t, deployment.Spec.Template.Spec.Volumes[0].PersistentVolumeClaim)
			assert.Equal(t, "octelium-notificationman",
				deployment.Spec.Template.Spec.Volumes[0].PersistentVolumeClaim.ClaimName)
		})
	}
}

func TestCreateNotificationManNetworkPolicy(t *testing.T) {
	ctx := context.Background()
	client := fake.NewClientset()
	opts := &CommonOpts{}
	opts.K8sC = client

	require.NoError(t, CreateNotificationMan(ctx, opts))

	policy, err := client.NetworkingV1().NetworkPolicies(ns).Get(ctx,
		getComponentName(componentNotificationMan), metav1.GetOptions{})
	require.NoError(t, err)
	require.Len(t, policy.Spec.Ingress, 1)
	require.Len(t, policy.Spec.Ingress[0].Ports, 1)
	assert.Equal(t, int32(8080), policy.Spec.Ingress[0].Ports[0].Port.IntVal)

	svc, err := client.CoreV1().Services(ns).Get(ctx, getComponentName(componentNotificationMan), metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, "octeliumee-notificationman", svc.Name)
}
