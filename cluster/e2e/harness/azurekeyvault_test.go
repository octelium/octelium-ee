// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package harness

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azkeys"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func azureKeyVaultSDK(t *testing.T, vault *AzureKeyVault, clientID string) *azkeys.Client {
	t.Helper()

	cert, certPEM := azureKeyVaultCertificate(t)
	srv := httptest.NewUnstartedServer(vault)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(certPEM))
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	tokenFile := filepath.Join(t.TempDir(), "token")
	require.Nil(t, os.WriteFile(tokenFile, []byte("projected-service-account-token"), 0600))
	t.Setenv("AZURE_FEDERATED_TOKEN_FILE", tokenFile)
	t.Setenv("AZURE_AUTHORITY_HOST", "https://"+azureLoginHost+"/")
	if vault.verifyAssertion == nil {
		vault.verifyAssertion = func(ctx context.Context, token string) error {
			if token != "projected-service-account-token" {
				return errors.New("Invalid projected token")
			}
			return ctx.Err()
		}
	}
	if clientID == "" {
		clientID = vault.ClientID
	}
	opts := azcore.ClientOptions{Transport: &http.Client{Transport: transport}}
	credential, err := azidentity.NewWorkloadIdentityCredential(&azidentity.WorkloadIdentityCredentialOptions{
		ClientOptions: opts, ClientID: clientID, TenantID: vault.TenantID,
	})
	require.Nil(t, err)
	client, err := azkeys.NewClient(vault.URL, credential, &azkeys.ClientOptions{ClientOptions: opts})
	require.Nil(t, err)
	return client
}

func azureWrap(t *testing.T, client *azkeys.Client, name string, value []byte) azkeys.WrapKeyResponse {
	t.Helper()

	algorithm := azkeys.EncryptionAlgorithmRSAOAEP256
	ret, err := client.WrapKey(t.Context(), name, "", azkeys.KeyOperationParameters{
		Algorithm: &algorithm, Value: value,
	}, nil)
	require.Nil(t, err)
	require.NotNil(t, ret.KID)
	return ret
}

func azureUnwrap(t *testing.T, client *azkeys.Client, name, version string, value []byte) ([]byte, error) {
	t.Helper()

	algorithm := azkeys.EncryptionAlgorithmRSAOAEP256
	ret, err := client.UnwrapKey(t.Context(), name, version, azkeys.KeyOperationParameters{
		Algorithm: &algorithm, Value: value,
	}, nil)
	return ret.Result, err
}

func TestAzureKeyVaultSDK(t *testing.T) {
	vault := newAzureKeyVault(t)
	client := azureKeyVaultSDK(t, vault, "")
	plaintext := bytes.Repeat([]byte{7}, 32)
	first := azureWrap(t, client, vault.Key, plaintext)
	assert.Equal(t, vault.Version(vault.Key), first.KID.Version())
	assert.NotEqual(t, plaintext, first.Result)
	assert.Len(t, first.Result, 256)
	assert.Equal(t, 1, vault.Authentications())

	nextVersion := vault.Rotate(t, vault.Key)
	second := azureWrap(t, client, vault.Key, plaintext)
	assert.Equal(t, nextVersion, second.KID.Version())
	require.NotEqual(t, first.KID.Version(), second.KID.Version())
	for _, wrapped := range []azkeys.WrapKeyResponse{first, second} {
		got, err := azureUnwrap(t, client, vault.Key, wrapped.KID.Version(), wrapped.Result)
		require.Nil(t, err)
		assert.Equal(t, plaintext, got)
	}

	vault.SetEnabled(t, vault.Key, first.KID.Version(), false)
	_, err := azureUnwrap(t, client, vault.Key, first.KID.Version(), first.Result)
	require.ErrorContains(t, err, "KeyDisabled")
	got, err := azureUnwrap(t, client, vault.Key, second.KID.Version(), second.Result)
	require.Nil(t, err)
	assert.Equal(t, plaintext, got)

	nextKey := vault.Key + "-next"
	vault.Rotate(t, nextKey)
	moved := azureWrap(t, client, nextKey, plaintext)
	vault.SetEnabled(t, vault.Key, "", false)
	got, err = azureUnwrap(t, client, nextKey, moved.KID.Version(), moved.Result)
	require.Nil(t, err)
	assert.Equal(t, plaintext, got)
	_, err = azureUnwrap(t, client, vault.Key, second.KID.Version(), second.Result)
	require.ErrorContains(t, err, "KeyDisabled")

	requests := vault.Requests()
	require.NotEmpty(t, requests)
	for _, req := range requests {
		assert.Equal(t, "7.5", req.APIVersion)
	}
	requests[0].Key = "changed"
	assert.Equal(t, vault.Key, vault.Requests()[0].Key)
}

func TestAzureKeyVaultRejectsInvalidWrapping(t *testing.T) {
	vault := newAzureKeyVault(t)
	client := azureKeyVaultSDK(t, vault, "")
	wrapped := azureWrap(t, client, vault.Key, bytes.Repeat([]byte{3}, 32))
	otherVersion := vault.Rotate(t, vault.Key)
	for _, tc := range []struct {
		name    string
		key     string
		version string
		value   []byte
	}{
		{name: "WrongVersion", key: vault.Key, version: otherVersion, value: wrapped.Result},
		{name: "UnknownKey", key: "missing", version: wrapped.KID.Version(), value: wrapped.Result},
		{name: "UnknownVersion", key: vault.Key, version: "missing", value: wrapped.Result},
		{name: "Truncated", key: vault.Key, version: wrapped.KID.Version(), value: wrapped.Result[:32]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := azureUnwrap(t, client, tc.key, tc.version, tc.value)
			require.NotNil(t, err)
		})
	}
	tampered := bytes.Clone(wrapped.Result)
	tampered[0] ^= 1
	_, err := azureUnwrap(t, client, vault.Key, wrapped.KID.Version(), tampered)
	require.NotNil(t, err)
	assert.Equal(t, 1, vault.Authentications())
}

func TestAzureKeyVaultSDKAuthenticationFailure(t *testing.T) {
	for _, name := range []string{"InvalidClient", "InvalidProjectedToken"} {
		t.Run(name, func(t *testing.T) {
			vault := newAzureKeyVault(t)
			clientID := ""
			if name == "InvalidClient" {
				clientID = "00000000-0000-0000-0000-000000000001"
			} else {
				vault.verifyAssertion = func(context.Context, string) error {
					return errors.New("TokenReview rejected the service account token")
				}
			}
			client := azureKeyVaultSDK(t, vault, clientID)
			algorithm := azkeys.EncryptionAlgorithmRSAOAEP256
			_, err := client.WrapKey(t.Context(), vault.Key, "", azkeys.KeyOperationParameters{
				Algorithm: &algorithm, Value: bytes.Repeat([]byte{1}, 32),
			}, nil)
			require.ErrorContains(t, err, "invalid_client")
			assert.Zero(t, vault.Authentications())
			assert.Empty(t, vault.Requests())
		})
	}
}

func TestAzureKeyVaultSDKFailures(t *testing.T) {
	vault := newAzureKeyVault(t)
	client := azureKeyVaultSDK(t, vault, "")
	vault.SetDenied(true)
	algorithm := azkeys.EncryptionAlgorithmRSAOAEP256
	_, err := client.WrapKey(t.Context(), vault.Key, "", azkeys.KeyOperationParameters{
		Algorithm: &algorithm, Value: bytes.Repeat([]byte{1}, 32),
	}, nil)
	require.ErrorContains(t, err, "Forbidden")
	vault.SetDenied(false)

	failures := []int{http.StatusTooManyRequests, http.StatusServiceUnavailable}
	vault.SetFailures(failures...)
	failures[0] = http.StatusForbidden
	before := len(vault.Requests())
	wrapped := azureWrap(t, client, vault.Key, bytes.Repeat([]byte{1}, 32))
	requests := vault.Requests()[before:]
	require.Len(t, requests, 3)
	assert.Equal(t, http.StatusTooManyRequests, requests[0].Status)
	assert.Equal(t, http.StatusServiceUnavailable, requests[1].Status)
	assert.Equal(t, http.StatusOK, requests[2].Status)
	assert.NotEmpty(t, wrapped.Result)

	vault.SetDeniedOperation("unwrapkey")
	_, err = azureUnwrap(t, client, vault.Key, wrapped.KID.Version(), wrapped.Result)
	require.ErrorContains(t, err, "Forbidden")
	azureWrap(t, client, vault.Key, bytes.Repeat([]byte{1}, 32))
	vault.SetDeniedOperation("")
	_, err = azureUnwrap(t, client, vault.Key, wrapped.KID.Version(), wrapped.Result)
	require.Nil(t, err)

	vault.SetWrapResponse("empty-result")
	assert.Empty(t, azureWrap(t, client, vault.Key, bytes.Repeat([]byte{1}, 32)).Result)
	vault.SetWrapResponse("missing-version")
	assert.Empty(t, azureWrap(t, client, vault.Key, bytes.Repeat([]byte{1}, 32)).KID.Version())
	vault.SetWrapResponse("")
	assert.NotEmpty(t, azureWrap(t, client, vault.Key, bytes.Repeat([]byte{1}, 32)).KID.Version())
}

func TestAzureKeyVaultIdentityRequestValidation(t *testing.T) {
	vault := newAzureKeyVault(t)
	for _, tc := range []struct {
		field string
		value string
	}{
		{field: "client_id", value: "other"},
		{field: "client_assertion", value: ""},
		{field: "scope", value: "https://management.azure.com/.default"},
		{field: "grant_type", value: "password"},
		{field: "client_assertion_type", value: "other"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			body := url.Values{
				"client_id": {vault.ClientID}, "client_assertion": {"projected-token"},
				"scope": {"https://vault.azure.net/.default"}, "grant_type": {"client_credentials"},
				"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
			}
			body.Set(tc.field, tc.value)
			req := httptest.NewRequest(http.MethodPost, "https://"+azureLoginHost+"/"+vault.TenantID+"/oauth2/v2.0/token",
				strings.NewReader(body.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			vault.ServeHTTP(w, req)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Zero(t, vault.Authentications())
		})
	}
}

func TestAzureKeyVaultDataPlaneRequestValidation(t *testing.T) {
	vault := newAzureKeyVault(t)
	for _, tc := range []struct {
		name   string
		url    string
		bearer string
		body   string
		want   int
	}{
		{name: "Challenge", url: vault.URL + "/keys/key/wrapkey", want: http.StatusUnauthorized},
		{name: "WrongBearer", url: vault.URL + "/keys/key/wrapkey", bearer: "other", want: http.StatusUnauthorized},
		{name: "UnknownHost", url: "https://other.example/keys/key/wrapkey", want: http.StatusNotFound},
		{name: "InvalidJSON", url: vault.URL + "/keys/" + vault.Key + "/wrapkey", bearer: vault.bearer, body: "{", want: http.StatusBadRequest},
		{name: "WrongAlgorithm", url: vault.URL + "/keys/" + vault.Key + "/wrapkey", bearer: vault.bearer,
			body: `{"alg":"RSA-OAEP","value":"AQ"}`, want: http.StatusBadRequest},
		{name: "InvalidBase64", url: vault.URL + "/keys/" + vault.Key + "/wrapkey", bearer: vault.bearer,
			body: `{"alg":"RSA-OAEP-256","value":"!"}`, want: http.StatusBadRequest},
		{name: "EmptyPayload", url: vault.URL + "/keys/" + vault.Key + "/wrapkey", bearer: vault.bearer,
			body: `{"alg":"RSA-OAEP-256","value":""}`, want: http.StatusBadRequest},
		{name: "MissingAPIVersion", url: vault.URL + "/keys/" + vault.Key + "/wrapkey", bearer: vault.bearer,
			body: `{"alg":"RSA-OAEP-256","value":"AQ"}`, want: http.StatusBadRequest},
		{name: "InvalidContentType", url: vault.URL + "/keys/" + vault.Key + "/wrapkey", bearer: vault.bearer,
			body: `{"alg":"RSA-OAEP-256","value":"AQ"}`, want: http.StatusUnsupportedMediaType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.url, strings.NewReader(tc.body))
			if tc.name != "MissingAPIVersion" {
				req.URL.RawQuery = "api-version=7.5"
			}
			req.Header.Set("Content-Type", "application/json")
			if tc.name == "InvalidContentType" {
				req.Header.Set("Content-Type", "text/plain")
			}
			if tc.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+tc.bearer)
			}
			w := httptest.NewRecorder()
			vault.ServeHTTP(w, req)
			assert.Equal(t, tc.want, w.Code)
			if tc.name == "Challenge" || tc.name == "WrongBearer" {
				assert.Contains(t, w.Header().Get("WWW-Authenticate"), "https://"+azureLoginHost+"/"+vault.TenantID)
			}
		})
	}
	assert.Zero(t, vault.Authentications())
}

func TestAzureKeyVaultCertificate(t *testing.T) {
	cert, certPEM := azureKeyVaultCertificate(t)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(certPEM))
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	require.Nil(t, err)
	for _, name := range []string{azureVaultHost, azureLoginHost} {
		_, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name})
		require.Nil(t, err)
	}
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "other.example"})
	require.NotNil(t, err)
	_, err = leaf.Verify(x509.VerifyOptions{Roots: x509.NewCertPool(), DNSName: azureVaultHost})
	require.NotNil(t, err)
}
