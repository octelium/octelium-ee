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

	"github.com/octelium/octelium-ee/cluster/common/components"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/cluster/common/k8sutils"
	oc "github.com/octelium/octelium/cluster/genesis/genesis/components"
	utils_types "github.com/octelium/octelium/pkg/utils/types"
	appsv1 "k8s.io/api/apps/v1"
	k8scorev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func getNotificationManService() *k8scorev1.Service {

	ret := &k8scorev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      getComponentName(componentNotificationMan),
			Namespace: ns,
			Labels:    getComponentLabels(componentNotificationMan),
		},
		Spec: k8scorev1.ServiceSpec{
			Type:     k8scorev1.ServiceTypeClusterIP,
			Selector: getComponentLabels(componentNotificationMan),
			Ports:    getStoreServicePorts(),
		},
	}

	return ret
}

func getNotificationManDeployment(o *CommonOpts) *appsv1.Deployment {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      getComponentName(componentNotificationMan),
			Namespace: ns,
			Labels:    getComponentLabels(componentNotificationMan),
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: nil,
			Strategy: appsv1.DeploymentStrategy{
				Type: appsv1.RecreateDeploymentStrategyType,
			},
			Selector: &metav1.LabelSelector{
				MatchLabels: getComponentLabels(componentNotificationMan),
			},
			Template: k8scorev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      getComponentPodLabels(componentNotificationMan),
					Annotations: getAnnotations(),
				},
				Spec: k8scorev1.PodSpec{
					AutomountServiceAccountToken: utils_types.BoolToPtr(false),
					NodeSelector:                 getNodeSelectorControlPlane(o.ClusterConfig),
					ImagePullSecrets:             getImagePullSecrets(),
					SecurityContext:              getStorePodSecurityContext(),
					Containers: []k8scorev1.Container{
						{
							Name: componentNotificationMan,

							Image:           components.GetImage(components.NotificationMan, ""),
							ImagePullPolicy: k8sutils.GetImagePullPolicy(),

							Resources: k8scorev1.ResourceRequirements{
								Requests: getDefaultRequests(),
								Limits:   getDuckDBResourceLimit(),
							},
							VolumeMounts: []k8scorev1.VolumeMount{
								{
									Name:      "octelium",
									MountPath: "/octelium-data",
								},
							},

							LivenessProbe:   getDefaultLivenessProbe(),
							SecurityContext: oc.MainSecurityContext(),
						},
					},

					Volumes: []k8scorev1.Volume{
						{
							Name: "octelium",
							VolumeSource: k8scorev1.VolumeSource{
								PersistentVolumeClaim: &k8scorev1.PersistentVolumeClaimVolumeSource{
									ClaimName: "octelium-notificationman",
								},
							},
						},
					},
				},
			},
		},
	}

	oc.SetDeploymentSPIFFE(deployment, &o.CommonOpts)
	return deployment
}

func getNotificationManNetworkPolicy(c *corev1.ClusterConfig) *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      getComponentName(componentNotificationMan),
			Namespace: ns,
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{
				MatchLabels: getComponentLabels(componentNotificationMan),
			},
			Ingress: []networkingv1.NetworkPolicyIngressRule{
				{
					Ports: []networkingv1.NetworkPolicyPort{
						{
							Protocol: &tcpProtocol,
							Port: &intstr.IntOrString{
								IntVal: 8080,
							},
						},
					},
					From: []networkingv1.NetworkPolicyPeer{
						{
							PodSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{
									"app": "octelium",
								},
							},
						},
					},
				},
			},
			PolicyTypes: []networkingv1.PolicyType{
				networkingv1.PolicyTypeIngress,
			},
		},
	}
}

func CreateNotificationMan(ctx context.Context, o *CommonOpts) error {

	if _, err := k8sutils.CreateOrUpdateDeployment(ctx, o.K8sC, getNotificationManDeployment(o)); err != nil {
		return err
	}

	if _, err := k8sutils.CreateOrUpdateService(ctx, o.K8sC, getNotificationManService()); err != nil {
		return err
	}

	if _, err := k8sutils.CreateOrUpdateNetworkPolicy(ctx, o.K8sC, getNotificationManNetworkPolicy(o.ClusterConfig)); err != nil {
		return err
	}

	return nil
}
