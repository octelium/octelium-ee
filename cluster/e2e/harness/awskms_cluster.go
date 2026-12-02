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
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/cluster/common/k8sutils"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	k8scorev1 "k8s.io/api/core/v1"
	k8smetav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

func (h *H) AWSKMS(t *testing.T) *AWSKMS {
	t.Helper()

	c := h.K8sC()
	ctx, cancel := h.Ctx(t)
	defer cancel()
	namespace := "e2e-aws-kms-" + h.Name()
	_, err := c.CoreV1().Namespaces().Create(ctx, &k8scorev1.Namespace{
		ObjectMeta: k8smetav1.ObjectMeta{Name: namespace},
	}, k8smetav1.CreateOptions{})
	require.Nil(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if t.Failed() {
			pods, err := c.CoreV1().Pods(namespace).List(ctx, k8smetav1.ListOptions{})
			if err == nil {
				for _, pod := range pods.Items {
					lines := int64(80)
					data, err := c.CoreV1().Pods(namespace).GetLogs(pod.Name,
						&k8scorev1.PodLogOptions{TailLines: &lines}).DoRaw(ctx)
					if err == nil {
						t.Logf("AWS KMS emulator %s: %s", pod.Name, data)
					}
				}
			}
		}
		require.Nil(t, c.CoreV1().Namespaces().Delete(ctx, namespace, k8smetav1.DeleteOptions{}))
	})
	labels := map[string]string{"app": "fakecloud"}
	_, err = c.AppsV1().Deployments(namespace).Create(ctx, &appsv1.Deployment{
		ObjectMeta: k8smetav1.ObjectMeta{Name: "fakecloud"},
		Spec: appsv1.DeploymentSpec{
			Selector: &k8smetav1.LabelSelector{MatchLabels: labels},
			Template: k8scorev1.PodTemplateSpec{
				ObjectMeta: k8smetav1.ObjectMeta{Labels: labels},
				Spec: k8scorev1.PodSpec{Containers: []k8scorev1.Container{{
					Name: "fakecloud", Image: "ghcr.io/faiscadev/fakecloud:0.50.0",
					Args: []string{"--verify-sigv4", "--iam", "strict"},
					Env:  []k8scorev1.EnvVar{{Name: "FAKECLOUD_REGION", Value: "us-east-1"}},
					ReadinessProbe: &k8scorev1.Probe{
						ProbeHandler:  k8scorev1.ProbeHandler{TCPSocket: &k8scorev1.TCPSocketAction{Port: intstr.FromInt32(4566)}},
						PeriodSeconds: 1,
					},
				}}},
			},
		},
	}, k8smetav1.CreateOptions{})
	require.Nil(t, err)
	_, err = c.CoreV1().Services(namespace).Create(ctx, &k8scorev1.Service{
		ObjectMeta: k8smetav1.ObjectMeta{Name: "fakecloud"},
		Spec: k8scorev1.ServiceSpec{Selector: labels, Ports: []k8scorev1.ServicePort{{
			Name: "http", Port: 4566, TargetPort: intstr.FromInt32(4566),
		}}},
	}, k8smetav1.CreateOptions{})
	require.Nil(t, err)
	h.Eventually(t, "the AWS KMS emulator to become ready", harness.DeploymentBudget,
		func(ctx context.Context) error {
			return k8sutils.WaitReadinessDeploymentWithNS(ctx, c, "fakecloud", namespace)
		})
	port := h.Port()
	h.StartBackground(t, fmt.Sprintf("exec kubectl -n %s port-forward --address 127.0.0.1 svc/fakecloud %d:4566", namespace, port))
	client := h.HTTPNoRetry().GetClient()
	t.Cleanup(client.CloseIdleConnections)
	ret := newAWSKMS(fmt.Sprintf("http://127.0.0.1:%d", port), client)
	h.Eventually(t, "the AWS KMS emulator API to answer", PropagationBudget,
		func(ctx context.Context) error { return ret.iam(ctx, "ListUsers", nil, nil) })

	ctx, discoveryCancel := h.Ctx(t)
	defer discoveryCancel()
	data, err := c.Discovery().RESTClient().Get().AbsPath("/.well-known/openid-configuration").Do(ctx).Raw()
	require.Nil(t, err)
	var discovery struct {
		Issuer string `json:"issuer"`
	}
	require.Nil(t, json.Unmarshal(data, &discovery))
	require.NotEmpty(t, discovery.Issuer)
	ret.seed(t, discovery.Issuer)
	ret.verifyAssertion = func(ctx context.Context, token string) error {
		return verifyAWSKMSAssertion(ctx, c, token)
	}
	port = h.Port()
	lis, err := listenAllInterfaces(port)
	require.Nil(t, err)
	ret.URL = "http://" + net.JoinHostPort(h.ExternalIP, strconv.Itoa(port))
	srv := &http.Server{
		Handler: ret, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second,
	}
	go srv.Serve(lis)
	t.Cleanup(func() { srv.Close() })
	configureAWSKMS(t, c, h.WaitRollout, ret)
	return ret
}

func verifyAWSKMSAssertion(ctx context.Context, c kubernetes.Interface, token string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	review, err := c.AuthenticationV1().TokenReviews().Create(ctx, &authenticationv1.TokenReview{
		Spec: authenticationv1.TokenReviewSpec{Token: token, Audiences: []string{awsKMSAudience}},
	}, k8smetav1.CreateOptions{})
	if err != nil {
		return err
	}
	if !review.Status.Authenticated ||
		review.Status.User.Username != "system:serviceaccount:"+vutils.K8sNS+":octeliumee-secretman" ||
		!slices.Contains(review.Status.Audiences, awsKMSAudience) {
		return errors.New("Invalid SecretManager service account token")
	}
	return nil
}

func configureAWSKMS(t *testing.T, c kubernetes.Interface,
	wait func(context.Context, string) error, fixture *AWSKMS) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	dep, err := c.AppsV1().Deployments(vutils.K8sNS).Get(ctx, "octeliumee-secretman", k8smetav1.GetOptions{})
	require.Nil(t, err)
	require.NotEmpty(t, dep.Spec.Template.Spec.Containers)
	containerName := dep.Spec.Template.Spec.Containers[0].Name
	env := slices.Clone(dep.Spec.Template.Spec.Containers[0].Env)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		require.Nil(t, retry.RetryOnConflict(retry.DefaultRetry, func() error {
			cur, err := c.AppsV1().Deployments(vutils.K8sNS).Get(ctx, dep.Name, k8smetav1.GetOptions{})
			if err != nil {
				return err
			}
			for i := range cur.Spec.Template.Spec.Containers {
				if cur.Spec.Template.Spec.Containers[i].Name == containerName {
					cur.Spec.Template.Spec.Containers[i].Env = env
				}
			}
			_, err = c.AppsV1().Deployments(vutils.K8sNS).Update(ctx, cur, k8smetav1.UpdateOptions{})
			return err
		}))
		require.Nil(t, wait(ctx, dep.Name))
	})
	container := &dep.Spec.Template.Spec.Containers[0]
	container.Env = slices.DeleteFunc(container.Env, func(itm k8scorev1.EnvVar) bool {
		return strings.HasPrefix(itm.Name, "AWS_")
	})
	container.Env = append(container.Env, []k8scorev1.EnvVar{
		{Name: "AWS_ENDPOINT_URL", Value: fixture.URL},
		{Name: "AWS_ENDPOINT_URL_KMS", Value: fixture.URL},
		{Name: "AWS_ENDPOINT_URL_STS", Value: fixture.URL},
		{Name: "AWS_ACCESS_KEY_ID", Value: fixture.defaultCreds.AccessKeyID},
		{Name: "AWS_SECRET_ACCESS_KEY", Value: fixture.defaultCreds.SecretAccessKey},
		{Name: "AWS_EC2_METADATA_DISABLED", Value: "true"},
		{Name: "AWS_CONFIG_FILE", Value: "/dev/null"},
		{Name: "AWS_SHARED_CREDENTIALS_FILE", Value: "/dev/null"},
		{Name: "AWS_MAX_ATTEMPTS", Value: "3"},
		{Name: "AWS_RETRY_MODE", Value: "standard"},
	}...)
	_, err = c.AppsV1().Deployments(vutils.K8sNS).Update(ctx, dep, k8smetav1.UpdateOptions{})
	require.Nil(t, err)
	require.Nil(t, wait(ctx, dep.Name))
}
