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
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"mime"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/require"
)

const (
	azureVaultHost = "octelium-e2e.vault.azure.net"
	azureLoginHost = "login.microsoftonline.com"
	azureAudience  = "api://AzureADTokenExchange"
)

type AzureKeyVaultRequest struct {
	Operation  string
	Key        string
	Version    string
	APIVersion string
	Status     int
}

type azureKeyVersion struct {
	key     *rsa.PrivateKey
	enabled bool
}

type AzureKeyVault struct {
	URL      string
	TenantID string
	ClientID string
	Key      string

	mu              sync.Mutex
	keys            map[string]map[string]*azureKeyVersion
	primary         map[string]string
	bearer          string
	verifyAssertion func(context.Context, string) error
	authentications int
	denied          bool
	deniedOperation string
	failures        []int
	wrapResponse    string
	requests        []AzureKeyVaultRequest
}

func newAzureKeyVault(t *testing.T) *AzureKeyVault {
	t.Helper()

	ret := &AzureKeyVault{
		URL:      "https://" + azureVaultHost,
		TenantID: "0b3f1e7a-24c4-4a42-8e0e-7c1c2f9e5d21",
		ClientID: "6f1d2b9c-7a51-4c4e-9a0f-2d8f2f4f8b11",
		Key:      "octelium-e2e",
		keys:     map[string]map[string]*azureKeyVersion{},
		primary:  map[string]string{},
		bearer:   utilrand.GetRandomStringCanonical(48),
	}
	ret.Rotate(t, ret.Key)
	return ret
}

func (v *AzureKeyVault) SecretStoreSpec() *enterprisev1.SecretStore_Spec {
	return &enterprisev1.SecretStore_Spec{
		Type: &enterprisev1.SecretStore_Spec_AzureKeyVault_{
			AzureKeyVault: &enterprisev1.SecretStore_Spec_AzureKeyVault{
				VaultURL: v.URL,
				TenantID: v.TenantID,
				ClientID: v.ClientID,
				Key:      v.Key,
			},
		},
	}
}

func (v *AzureKeyVault) Rotate(t *testing.T, name string) string {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.Nil(t, err)
	version := utilrand.GetRandomStringCanonical(32)

	v.mu.Lock()
	defer v.mu.Unlock()
	if v.keys[name] == nil {
		v.keys[name] = map[string]*azureKeyVersion{}
	}
	v.keys[name][version] = &azureKeyVersion{key: key, enabled: true}
	v.primary[name] = version
	return version
}

func (v *AzureKeyVault) SetEnabled(t *testing.T, name, version string, enabled bool) {
	t.Helper()

	v.mu.Lock()
	defer v.mu.Unlock()
	require.Contains(t, v.keys, name)
	if version == "" {
		for _, key := range v.keys[name] {
			key.enabled = enabled
		}
		return
	}
	require.Contains(t, v.keys[name], version)
	v.keys[name][version].enabled = enabled
}

func (v *AzureKeyVault) Version(name string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.primary[name]
}

func (v *AzureKeyVault) Requests() []AzureKeyVaultRequest {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.requests)
}

func (v *AzureKeyVault) Authentications() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.authentications
}

func (v *AzureKeyVault) SetDenied(denied bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.denied = denied
}

func (v *AzureKeyVault) SetDeniedOperation(operation string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.deniedOperation = operation
}

func (v *AzureKeyVault) SetFailures(codes ...int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.failures = slices.Clone(codes)
}

func (v *AzureKeyVault) SetWrapResponse(response string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.wrapResponse = response
}

func (v *AzureKeyVault) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	v.mu.Lock()
	defer v.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)

	if r.Host == azureLoginHost {
		v.serveIdentity(w, r)
		return
	}
	if r.Host != azureVaultHost {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	if r.Header.Get("Authorization") != "Bearer "+v.bearer {
		w.Header().Set("WWW-Authenticate", `Bearer authorization="https://`+azureLoginHost+`/`+v.TenantID+`" resource="https://vault.azure.net"`)
		v.writeError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	parts := strings.Split(strings.Trim(path.Clean(r.URL.Path), "/"), "/")
	if r.Method != http.MethodPost || len(parts) < 3 || len(parts) > 4 || parts[0] != "keys" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	operation := parts[len(parts)-1]
	if operation != "wrapkey" && operation != "unwrapkey" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	version := ""
	if len(parts) == 4 {
		version = parts[2]
	}
	if version == "" && operation == "wrapkey" {
		version = v.primary[parts[1]]
	}
	req := AzureKeyVaultRequest{
		Operation: operation, Key: parts[1], Version: version,
		APIVersion: r.URL.Query().Get("api-version"), Status: http.StatusOK,
	}
	fail := func(status int, code string) {
		req.Status = status
		v.writeError(w, status, code)
	}
	defer func() { v.requests = append(v.requests, req) }()

	if req.APIVersion == "" {
		fail(http.StatusBadRequest, "BadParameter")
		return
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		fail(http.StatusUnsupportedMediaType, "BadParameter")
		return
	}
	if v.denied || v.deniedOperation == operation {
		fail(http.StatusForbidden, "Forbidden")
		return
	}
	if len(v.failures) > 0 {
		code := v.failures[0]
		v.failures = v.failures[1:]
		w.Header().Set("Retry-After", "1")
		errorCode := "ServiceUnavailable"
		if code == http.StatusTooManyRequests {
			errorCode = "Throttled"
		}
		fail(code, errorCode)
		return
	}
	key := v.keys[req.Key][version]
	if key == nil {
		fail(http.StatusNotFound, "KeyNotFound")
		return
	}
	if !key.enabled {
		fail(http.StatusForbidden, "KeyDisabled")
		return
	}

	var body struct {
		Algorithm string `json:"alg"`
		Value     string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Algorithm != "RSA-OAEP-256" {
		fail(http.StatusBadRequest, "BadParameter")
		return
	}
	value, err := base64.RawURLEncoding.DecodeString(body.Value)
	if err != nil || len(value) == 0 {
		fail(http.StatusBadRequest, "BadParameter")
		return
	}
	if operation == "wrapkey" {
		value, err = rsa.EncryptOAEP(sha256.New(), rand.Reader, &key.key.PublicKey, value, nil)
	} else {
		value, err = rsa.DecryptOAEP(sha256.New(), rand.Reader, key.key, value, nil)
	}
	if err != nil {
		fail(http.StatusBadRequest, "BadParameter")
		return
	}
	kid := v.URL + "/keys/" + req.Key + "/" + version
	if operation == "wrapkey" {
		switch v.wrapResponse {
		case "missing-version":
			kid = v.URL + "/keys/" + req.Key
		case "empty-result":
			value = nil
		}
	}
	json.NewEncoder(w).Encode(map[string]string{
		"kid": kid, "value": base64.RawURLEncoding.EncodeToString(value),
	})
}

func (v *AzureKeyVault) writeError(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": code},
	})
}

func (v *AzureKeyVault) serveIdentity(w http.ResponseWriter, r *http.Request) {
	login := "https://" + azureLoginHost + "/" + v.TenantID
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/common/discovery/instance":
		json.NewEncoder(w).Encode(map[string]any{
			"tenant_discovery_endpoint": login + "/v2.0/.well-known/openid-configuration",
			"api-version":               "1.1",
			"metadata": []map[string]any{{
				"preferred_network": azureLoginHost,
				"preferred_cache":   azureLoginHost,
				"aliases":           []string{azureLoginHost},
			}},
		})
	case r.Method == http.MethodGet && r.URL.Path == "/"+v.TenantID+"/v2.0/.well-known/openid-configuration":
		json.NewEncoder(w).Encode(map[string]any{
			"token_endpoint":         login + "/oauth2/v2.0/token",
			"authorization_endpoint": login + "/oauth2/v2.0/authorize",
			"issuer":                 login + "/v2.0",
		})
	case r.Method == http.MethodPost && r.URL.Path == "/"+v.TenantID+"/oauth2/v2.0/token":
		err := r.ParseForm()
		if err == nil && (r.PostForm.Get("client_id") != v.ClientID ||
			r.PostForm.Get("grant_type") != "client_credentials" ||
			r.PostForm.Get("client_assertion_type") != "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" ||
			!slices.Contains(strings.Fields(r.PostForm.Get("scope")), "https://vault.azure.net/.default") ||
			r.PostForm.Get("client_assertion") == "") {
			err = errors.New("Invalid workload identity request")
		}
		if err == nil && v.verifyAssertion != nil {
			err = v.verifyAssertion(r.Context(), r.PostForm.Get("client_assertion"))
		}
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{
				"error": "invalid_client", "error_description": "Workload identity authentication failed",
			})
			return
		}
		v.authentications++
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": v.bearer, "token_type": "Bearer", "expires_in": 3600,
		})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}
