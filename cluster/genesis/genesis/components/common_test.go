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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes/fake"
)

func TestComponentPodLabels(t *testing.T) {
	opts := &CommonOpts{}
	opts.K8sC = fake.NewClientset()
	opts.ClusterConfig = &corev1.ClusterConfig{Metadata: &ometav1.Metadata{Name: "default"}, Spec: &corev1.ClusterConfig_Spec{}, Status: &corev1.ClusterConfig_Status{Domain: "example.com"}}
	opts.Region = &corev1.Region{Metadata: &ometav1.Metadata{Name: "default", Uid: "region-uid"}, Spec: &corev1.Region_Spec{}, Status: &corev1.Region_Status{}}

	for _, tc := range []struct {
		component  string
		deployment *appsv1.Deployment
	}{
		{component: componentCloudMan, deployment: getCloudManDeployment(opts)},
		{component: componentClusterMan, deployment: getClusterManDeployment(opts)},
		{component: componentCollector, deployment: getCollectorDeployment(opts)},
		{component: componentLogStore, deployment: getLogStoreDeployment(opts)},
		{component: componentMetricStore, deployment: getMetricStoreDeployment(opts)},
		{component: componentNocturne, deployment: getNocturneDeployment(opts)},
		{component: componentPolicyPortal, deployment: getPolicyPortalDeployment(opts)},
		{component: componentRscServer, deployment: getRscServerDeployment(opts)},
		{component: componentRscStore, deployment: getRscStoreDeployment(opts)},
		{component: componentSecretMan, deployment: getSecretManDeployment(opts)},
	} {
		t.Run(tc.component, func(t *testing.T) {
			assert.Equal(t, map[string]string{
				"app":                         "octelium",
				"octelium.com/app":            "octeliumee",
				"octelium.com/component":      tc.component,
				"octelium.com/component-type": "cluster",
			}, tc.deployment.Spec.Selector.MatchLabels)
			assert.Empty(t, tc.deployment.Spec.Selector.MatchExpressions)

			assert.Equal(t, map[string]string{
				"app":                              "octelium",
				"octelium.com/app":                 "octeliumee",
				"octelium.com/component":           tc.component,
				"octelium.com/component-type":      "cluster",
				"octelium.com/component-namespace": "octeliumee",
			}, tc.deployment.Spec.Template.Labels)

			selector, err := metav1.LabelSelectorAsSelector(tc.deployment.Spec.Selector)
			require.NoError(t, err)
			assert.True(t, selector.Matches(labels.Set(tc.deployment.Spec.Template.Labels)))
		})
	}
}
