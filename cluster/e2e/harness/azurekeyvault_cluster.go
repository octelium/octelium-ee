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
	"math/big"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/require"
	authenticationv1 "k8s.io/api/authentication/v1"
	k8scorev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	k8smetav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

func (h *H) AzureKeyVault(t *testing.T) *AzureKeyVault {
	t.Helper()

	ret := newAzureKeyVault(t)
	ret.verifyAssertion = func(ctx context.Context, token string) error {
		return verifyAzureKeyVaultAssertion(ctx, h.K8sC(), token)
	}

	cert, certPEM := azureKeyVaultCertificate(t)
	port := h.Port()
	lis, err := listenAllInterfaces(port)
	require.Nil(t, err)
	srv := &http.Server{
		Handler:           ret,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	go srv.Serve(tls.NewListener(lis, &tls.Config{
		MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert},
	}))
	t.Cleanup(func() { srv.Close() })

	ctx, cancel := h.Ctx(t)
	defer cancel()
	name := h.Name()
	svc, err := h.K8sC().CoreV1().Services(vutils.K8sNS).Create(ctx, &k8scorev1.Service{
		ObjectMeta: k8smetav1.ObjectMeta{Name: name},
		Spec: k8scorev1.ServiceSpec{Ports: []k8scorev1.ServicePort{{
			Name: "https", Port: 443, TargetPort: intstr.FromInt(port),
		}}},
	}, k8smetav1.CreateOptions{})
	require.Nil(t, err)
	t.Cleanup(func() {
		ctx, cancel := h.Ctx(t)
		defer cancel()
		require.Nil(t, h.K8sC().CoreV1().Services(vutils.K8sNS).Delete(ctx, name, k8smetav1.DeleteOptions{}))
	})

	addressType := discoveryv1.AddressTypeIPv4
	if ip := net.ParseIP(h.ExternalIP); ip != nil && ip.To4() == nil {
		addressType = discoveryv1.AddressTypeIPv6
	}
	portName := "https"
	backendPort := int32(port)
	protocol := k8scorev1.ProtocolTCP
	ready := true
	_, err = h.K8sC().DiscoveryV1().EndpointSlices(vutils.K8sNS).Create(ctx, &discoveryv1.EndpointSlice{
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
		require.Nil(t, h.K8sC().DiscoveryV1().EndpointSlices(vutils.K8sNS).Delete(ctx, name, k8smetav1.DeleteOptions{}))
	})

	configureAzureKeyVault(t, h.K8sC(), h.WaitRollout, name, svc.Spec.ClusterIP, certPEM)
	return ret
}

func verifyAzureKeyVaultAssertion(ctx context.Context, c kubernetes.Interface, token string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	review, err := c.AuthenticationV1().TokenReviews().Create(ctx, &authenticationv1.TokenReview{
		Spec: authenticationv1.TokenReviewSpec{Token: token, Audiences: []string{azureAudience}},
	}, k8smetav1.CreateOptions{})
	if err != nil {
		return err
	}
	if !review.Status.Authenticated ||
		review.Status.User.Username != "system:serviceaccount:"+vutils.K8sNS+":octeliumee-secretman" ||
		!slices.Contains(review.Status.Audiences, azureAudience) {
		return errors.New("Invalid SecretManager service account token")
	}
	return nil
}

func azureKeyVaultCertificate(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.Nil(t, err)
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	require.Nil(t, err)
	crt := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: azureVaultHost},
		DNSNames:  []string{azureVaultHost, azureLoginHost},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(24 * time.Hour),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, crt, crt, &key.PublicKey, key)
	require.Nil(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key},
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func configureAzureKeyVault(t *testing.T, c kubernetes.Interface,
	wait func(context.Context, string) error, name, addr string, certPEM []byte) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	_, err := c.CoreV1().ConfigMaps(vutils.K8sNS).Create(ctx, &k8scorev1.ConfigMap{
		ObjectMeta: k8smetav1.ObjectMeta{Name: name}, Data: map[string]string{"ca.pem": string(certPEM)},
	}, k8smetav1.CreateOptions{})
	require.Nil(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		require.Nil(t, c.CoreV1().ConfigMaps(vutils.K8sNS).Delete(ctx, name, k8smetav1.DeleteOptions{}))
	})

	dep, err := c.AppsV1().Deployments(vutils.K8sNS).Get(ctx,
		"octeliumee-secretman", k8smetav1.GetOptions{})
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
			cur.Spec.Template.Spec.Volumes = volumes
			cur.Spec.Template.Spec.HostAliases = aliases
			_, err = c.AppsV1().Deployments(vutils.K8sNS).Update(ctx, cur, k8smetav1.UpdateOptions{})
			return err
		}))
		require.Nil(t, wait(ctx, dep.Name))
	})

	container := &dep.Spec.Template.Spec.Containers[0]
	container.Env = slices.DeleteFunc(container.Env, func(itm k8scorev1.EnvVar) bool {
		return itm.Name == "SSL_CERT_FILE"
	})
	container.Env = append(container.Env, k8scorev1.EnvVar{
		Name: "SSL_CERT_FILE", Value: "/etc/octelium-e2e-azure/ca.pem",
	})
	container.VolumeMounts = append(container.VolumeMounts, k8scorev1.VolumeMount{
		Name: name, MountPath: "/etc/octelium-e2e-azure", ReadOnly: true,
	})
	dep.Spec.Template.Spec.Volumes = append(dep.Spec.Template.Spec.Volumes, k8scorev1.Volume{
		Name: name, VolumeSource: k8scorev1.VolumeSource{ConfigMap: &k8scorev1.ConfigMapVolumeSource{
			LocalObjectReference: k8scorev1.LocalObjectReference{Name: name},
		}},
	})
	dep.Spec.Template.Spec.HostAliases = append(dep.Spec.Template.Spec.HostAliases, k8scorev1.HostAlias{
		IP: addr, Hostnames: []string{azureVaultHost, azureLoginHost},
	})
	_, err = c.AppsV1().Deployments(vutils.K8sNS).Update(ctx, dep, k8smetav1.UpdateOptions{})
	require.Nil(t, err)
	require.Nil(t, wait(ctx, dep.Name))
}
