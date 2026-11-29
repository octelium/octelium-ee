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

	"github.com/octelium/octelium-ee/cluster/common/collectorutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestCreateMetricStoreUsesRecreateForNewAndExistingDeployments(t *testing.T) {
	for _, name := range []string{"New", "RollingUpdate"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			client := fake.NewClientset()
			opts := &CommonOpts{}
			opts.K8sC = client
			if name == "RollingUpdate" {
				previous := getMetricStoreDeployment(opts)
				previous.Spec.Strategy = appsv1.DeploymentStrategy{
					Type:          appsv1.RollingUpdateDeploymentStrategyType,
					RollingUpdate: &appsv1.RollingUpdateDeployment{},
				}
				_, err := client.AppsV1().Deployments(ns).Create(ctx, previous, metav1.CreateOptions{})
				require.NoError(t, err)
			}

			require.NoError(t, CreateMetricStore(ctx, opts))
			deployment, err := client.AppsV1().Deployments(ns).Get(ctx,
				getComponentName(componentMetricStore), metav1.GetOptions{})
			require.NoError(t, err)
			assert.Equal(t, appsv1.RecreateDeploymentStrategyType, deployment.Spec.Strategy.Type)
			assert.Nil(t, deployment.Spec.Strategy.RollingUpdate)
			require.Len(t, deployment.Spec.Template.Spec.Volumes, 1)
			require.NotNil(t, deployment.Spec.Template.Spec.Volumes[0].PersistentVolumeClaim)
			assert.Equal(t, "octelium-metricstore",
				deployment.Spec.Template.Spec.Volumes[0].PersistentVolumeClaim.ClaimName)
		})
	}
}

func TestMetricStoreReconciliationRepairsRoutingAndPreservesClusterIP(t *testing.T) {
	client := fake.NewClientset()
	opts := &CommonOpts{}
	opts.K8sC = client
	require.NoError(t, CreateMetricStore(t.Context(), opts))
	name := getComponentName(componentMetricStore)
	service, err := client.CoreV1().Services(ns).Get(t.Context(), name, metav1.GetOptions{})
	require.NoError(t, err)
	service.Spec.ClusterIP = "10.96.0.22"
	service.Spec.ClusterIPs = []string{"10.96.0.22"}
	service.Spec.Selector = map[string]string{"wrong": "target"}
	service.Spec.Ports = nil
	_, err = client.CoreV1().Services(ns).Update(t.Context(), service, metav1.UpdateOptions{})
	require.NoError(t, err)
	policy, err := client.NetworkingV1().NetworkPolicies(ns).Get(t.Context(), name, metav1.GetOptions{})
	require.NoError(t, err)
	policy.Spec.Ingress = nil
	_, err = client.NetworkingV1().NetworkPolicies(ns).Update(t.Context(), policy, metav1.UpdateOptions{})
	require.NoError(t, err)
	require.NoError(t, CreateMetricStore(t.Context(), opts))
	service, err = client.CoreV1().Services(ns).Get(t.Context(), name, metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, "10.96.0.22", service.Spec.ClusterIP)
	assert.Equal(t, []string{"10.96.0.22"}, service.Spec.ClusterIPs)
	assert.Equal(t, getComponentLabels(componentMetricStore), service.Spec.Selector)
	require.Len(t, service.Spec.Ports, 2)
	assert.EqualValues(t, 8080, service.Spec.Ports[0].Port)
	assert.EqualValues(t, collectorutils.IngestPort, service.Spec.Ports[1].Port)
	policy, err = client.NetworkingV1().NetworkPolicies(ns).Get(t.Context(), name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Len(t, policy.Spec.Ingress, 2)
	ingest := policy.Spec.Ingress[1]
	require.Len(t, ingest.Ports, 1)
	assert.EqualValues(t, collectorutils.IngestPort, ingest.Ports[0].Port.IntVal)
	require.Len(t, ingest.From, 1)
	assert.Equal(t, map[string]string{"octelium.com/component": "svc", "octelium.com/svc": collectorutils.ServiceName}, ingest.From[0].PodSelector.MatchLabels)
}
