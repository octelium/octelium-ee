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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/kms/apiv1/kmspb"
	"github.com/octelium/octelium/cluster/common/k8sutils"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	appsv1 "k8s.io/api/apps/v1"
	k8scorev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	k8smetav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

func (h *H) GCPKMS(t *testing.T) *GCPKMS {
	t.Helper()

	c := h.K8sC()
	ctx, cancel := h.Ctx(t)
	defer cancel()
	namespace := "e2e-gcp-kms-" + h.Name()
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
						t.Logf("GCP KMS emulator %s: %s", pod.Name, data)
					}
				}
			}
		}
		require.Nil(t, c.CoreV1().Namespaces().Delete(ctx, namespace, k8smetav1.DeleteOptions{}))
	})
	labels := map[string]string{"app": "gcp-kms"}
	_, err = c.AppsV1().Deployments(namespace).Create(ctx, &appsv1.Deployment{
		ObjectMeta: k8smetav1.ObjectMeta{Name: "gcp-kms"},
		Spec: appsv1.DeploymentSpec{
			Selector: &k8smetav1.LabelSelector{MatchLabels: labels},
			Template: k8scorev1.PodTemplateSpec{
				ObjectMeta: k8smetav1.ObjectMeta{Labels: labels},
				Spec: k8scorev1.PodSpec{Containers: []k8scorev1.Container{{
					Name: "gcp-kms", Image: "ghcr.io/blackwell-systems/gcp-kms-emulator:0.10.2",
					ReadinessProbe: &k8scorev1.Probe{
						ProbeHandler:  k8scorev1.ProbeHandler{TCPSocket: &k8scorev1.TCPSocketAction{Port: intstr.FromInt32(9090)}},
						PeriodSeconds: 1,
					},
				}}},
			},
		},
	}, k8smetav1.CreateOptions{})
	require.Nil(t, err)
	_, err = c.CoreV1().Services(namespace).Create(ctx, &k8scorev1.Service{
		ObjectMeta: k8smetav1.ObjectMeta{Name: "gcp-kms"},
		Spec: k8scorev1.ServiceSpec{Selector: labels, Ports: []k8scorev1.ServicePort{{
			Name: "grpc", Port: 9090, TargetPort: intstr.FromInt32(9090),
		}}},
	}, k8smetav1.CreateOptions{})
	require.Nil(t, err)
	h.Eventually(t, "the GCP KMS emulator to become ready", harness.DeploymentBudget,
		func(ctx context.Context) error {
			return k8sutils.WaitReadinessDeploymentWithNS(ctx, c, "gcp-kms", namespace)
		})
	port := h.Port()
	h.StartBackground(t, fmt.Sprintf("exec kubectl -n %s port-forward --address 127.0.0.1 svc/gcp-kms %d:9090", namespace, port))
	conn, err := grpc.NewClient(fmt.Sprintf("127.0.0.1:%d", port),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.Nil(t, err)
	t.Cleanup(func() { conn.Close() })
	ret := newGCPKMS(t, kmspb.NewKeyManagementServiceClient(conn))
	h.Eventually(t, "the GCP KMS emulator API to answer", PropagationBudget,
		func(ctx context.Context) error {
			_, err := ret.admin.GetKeyRing(ctx, &kmspb.GetKeyRingRequest{
				Name: "projects/octelium-e2e/locations/global/keyRings/secretman",
			})
			if status.Code(err) == codes.NotFound {
				return nil
			}
			return err
		})
	ret.CreateKey(t, ret.Project, ret.Location, ret.KeyRing, ret.Key)

	cert, certPEM := gcpKMSCertificate(t)
	port = h.Port()
	lis, err := listenAllInterfaces(port)
	require.Nil(t, err)
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert},
	})))
	kmspb.RegisterKeyManagementServiceServer(srv, ret)
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)

	ctx, routeCancel := h.Ctx(t)
	defer routeCancel()
	name := h.Name()
	svc, err := c.CoreV1().Services(vutils.K8sNS).Create(ctx, &k8scorev1.Service{
		ObjectMeta: k8smetav1.ObjectMeta{Name: name},
		Spec: k8scorev1.ServiceSpec{Ports: []k8scorev1.ServicePort{{
			Name: "grpc", Port: 443, TargetPort: intstr.FromInt(port),
		}}},
	}, k8smetav1.CreateOptions{})
	require.Nil(t, err)
	t.Cleanup(func() {
		ctx, cancel := h.Ctx(t)
		defer cancel()
		require.Nil(t, c.CoreV1().Services(vutils.K8sNS).Delete(ctx, name, k8smetav1.DeleteOptions{}))
	})
	addressType := discoveryv1.AddressTypeIPv4
	if ip := net.ParseIP(h.ExternalIP); ip != nil && ip.To4() == nil {
		addressType = discoveryv1.AddressTypeIPv6
	}
	portName, backendPort := "grpc", int32(port)
	protocol, ready := k8scorev1.ProtocolTCP, true
	_, err = c.DiscoveryV1().EndpointSlices(vutils.K8sNS).Create(ctx, &discoveryv1.EndpointSlice{
		ObjectMeta: k8smetav1.ObjectMeta{
			Name: name, Labels: map[string]string{discoveryv1.LabelServiceName: name},
		},
		AddressType: addressType,
		Ports:       []discoveryv1.EndpointPort{{Name: &portName, Port: &backendPort, Protocol: &protocol}},
		Endpoints: []discoveryv1.Endpoint{{
			Addresses: []string{h.ExternalIP}, Conditions: discoveryv1.EndpointConditions{Ready: &ready},
		}},
	}, k8smetav1.CreateOptions{})
	require.Nil(t, err)
	t.Cleanup(func() {
		ctx, cancel := h.Ctx(t)
		defer cancel()
		require.Nil(t, c.DiscoveryV1().EndpointSlices(vutils.K8sNS).Delete(ctx, name, k8smetav1.DeleteOptions{}))
	})
	configureGCPKMS(t, c, h.WaitRollout, name, svc.Spec.ClusterIP, certPEM, ret.credentials)
	return ret
}

func gcpKMSCertificate(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.Nil(t, err)
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	require.Nil(t, err)
	crt := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: gcpKMSHost}, DNSNames: []string{gcpKMSHost},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(24 * time.Hour),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, crt, crt, &key.PublicKey, key)
	require.Nil(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key},
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func configureGCPKMS(t *testing.T, c kubernetes.Interface,
	wait func(context.Context, string) error, name, addr string, certPEM, credentialsJSON []byte) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	_, err := c.CoreV1().Secrets(vutils.K8sNS).Create(ctx, &k8scorev1.Secret{
		ObjectMeta: k8smetav1.ObjectMeta{Name: name},
		Data:       map[string][]byte{"ca.pem": certPEM, "credentials.json": credentialsJSON},
	}, k8smetav1.CreateOptions{})
	require.Nil(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		require.Nil(t, c.CoreV1().Secrets(vutils.K8sNS).Delete(ctx, name, k8smetav1.DeleteOptions{}))
	})
	dep, err := c.AppsV1().Deployments(vutils.K8sNS).Get(ctx, "octeliumee-secretman", k8smetav1.GetOptions{})
	require.Nil(t, err)
	require.NotEmpty(t, dep.Spec.Template.Spec.Containers)
	containerName := dep.Spec.Template.Spec.Containers[0].Name
	env := slices.Clone(dep.Spec.Template.Spec.Containers[0].Env)
	mounts := slices.Clone(dep.Spec.Template.Spec.Containers[0].VolumeMounts)
	volumes := slices.Clone(dep.Spec.Template.Spec.Volumes)
	aliases := slices.Clone(dep.Spec.Template.Spec.HostAliases)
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
					cur.Spec.Template.Spec.Containers[i].VolumeMounts = mounts
				}
			}
			cur.Spec.Template.Spec.Volumes, cur.Spec.Template.Spec.HostAliases = volumes, aliases
			_, err = c.AppsV1().Deployments(vutils.K8sNS).Update(ctx, cur, k8smetav1.UpdateOptions{})
			return err
		}))
		require.Nil(t, wait(ctx, dep.Name))
	})
	container := &dep.Spec.Template.Spec.Containers[0]
	container.Env = slices.DeleteFunc(container.Env, func(itm k8scorev1.EnvVar) bool {
		return strings.HasPrefix(itm.Name, "GOOGLE_") || itm.Name == "SSL_CERT_FILE"
	})
	container.Env = append(container.Env,
		k8scorev1.EnvVar{Name: "GOOGLE_APPLICATION_CREDENTIALS", Value: "/etc/octelium-e2e-gcp/credentials.json"},
		k8scorev1.EnvVar{Name: "SSL_CERT_FILE", Value: "/etc/octelium-e2e-gcp/ca.pem"},
		k8scorev1.EnvVar{Name: "GOOGLE_API_USE_MTLS_ENDPOINT", Value: "never"},
		k8scorev1.EnvVar{Name: "GOOGLE_API_USE_CLIENT_CERTIFICATE", Value: "false"},
	)
	container.VolumeMounts = append(container.VolumeMounts, k8scorev1.VolumeMount{
		Name: name, MountPath: "/etc/octelium-e2e-gcp", ReadOnly: true,
	})
	dep.Spec.Template.Spec.Volumes = append(dep.Spec.Template.Spec.Volumes, k8scorev1.Volume{
		Name: name, VolumeSource: k8scorev1.VolumeSource{Secret: &k8scorev1.SecretVolumeSource{SecretName: name}},
	})
	var hostAliases []k8scorev1.HostAlias
	for _, alias := range dep.Spec.Template.Spec.HostAliases {
		alias.Hostnames = slices.DeleteFunc(slices.Clone(alias.Hostnames), func(host string) bool { return host == gcpKMSHost })
		if len(alias.Hostnames) > 0 {
			hostAliases = append(hostAliases, alias)
		}
	}
	dep.Spec.Template.Spec.HostAliases = append(hostAliases, k8scorev1.HostAlias{IP: addr, Hostnames: []string{gcpKMSHost}})
	_, err = c.AppsV1().Deployments(vutils.K8sNS).Update(ctx, dep, k8smetav1.UpdateOptions{})
	require.Nil(t, err)
	require.Nil(t, wait(ctx, dep.Name))
}
