// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package hashicorpvault

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	vault "github.com/hashicorp/vault/api"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/cluster/secretman/secretman/migrations"
	"github.com/octelium/octelium-ee/cluster/secretman/secretman/stores"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/postgresutils"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const defaultTestVaultAddr = "http://127.0.0.1:8200"

func testVaultAddr() string {
	if addr := strings.TrimSpace(os.Getenv("VAULT_ADDR")); addr != "" {
		return addr
	}

	return defaultTestVaultAddr
}

func TestServer(t *testing.T) {
	ctx := context.Background()

	tst, err := otests.Initialize(nil)
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		return
	}

	t.Cleanup(func() {
		tst.Destroy()
	})

	fakeC := tst.C

	db, err := postgresutils.NewDB()
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		return
	}

	err = migrations.Migrate(ctx, db)
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		return
	}

	vaultAddr := testVaultAddr()

	vaultCfg := vault.DefaultConfig()
	assert.NotNil(t, vaultCfg)
	if vaultCfg == nil {
		return
	}

	assert.Nil(t, vaultCfg.Error, "%+v", vaultCfg.Error)
	if vaultCfg.Error != nil {
		return
	}

	vaultCfg.Address = vaultAddr

	vaultC, err := vault.NewClient(vaultCfg)
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		return
	}

	vaultC.SetToken(testToken)

	mounts, err := vaultC.Sys().ListMountsWithContext(ctx)
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		return
	}

	if _, ok := mounts[defaultTransitMountPath+"/"]; !ok {
		err = vaultC.Sys().MountWithContext(
			ctx,
			defaultTransitMountPath,
			&vault.MountInput{
				Type: "transit",
			},
		)
		assert.Nil(t, err, "%+v", err)
		if err != nil {
			return
		}
	}

	keyName := fmt.Sprintf("octelium-test-%s", vutils.UUIDv4())
	keyPath := fmt.Sprintf(
		"%s/keys/%s",
		defaultTransitMountPath,
		keyName,
	)

	_, err = vaultC.Logical().WriteWithContext(
		ctx,
		keyPath,
		map[string]interface{}{
			"type": "aes256-gcm96",
		},
	)
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		return
	}

	t.Cleanup(func() {
		cleanupCtx := context.Background()

		_, err := vaultC.Logical().WriteWithContext(
			cleanupCtx,
			keyPath+"/config",
			map[string]interface{}{
				"deletion_allowed": true,
			},
		)
		assert.Nil(t, err, "%+v", err)
		if err != nil {
			return
		}

		_, err = vaultC.Logical().DeleteWithContext(
			cleanupCtx,
			keyPath,
		)
		assert.Nil(t, err, "%+v", err)
	})

	ss, err := fakeC.OcteliumC.EnterpriseC().CreateSecretStore(
		ctx,
		&enterprisev1.SecretStore{
			Metadata: &metav1.Metadata{
				Name:           fmt.Sprintf("test-hashicorp-vault-%s", vutils.GetMyRegionName()),
				IsSystem:       true,
				IsSystemHidden: true,
			},
			Spec: &enterprisev1.SecretStore_Spec{
				Type: &enterprisev1.SecretStore_Spec_HashicorpVault_{
					HashicorpVault: &enterprisev1.SecretStore_Spec_HashicorpVault{
						Address: vaultAddr,
						Role:    "octelium-test",
						Key:     keyName,
					},
				},
			},
			Status: &enterprisev1.SecretStore_Status{
				State: enterprisev1.SecretStore_Status_OK,
				Type:  enterprisev1.SecretStore_Status_TYPE_HASHICORP_VAULT,
			},
		},
	)
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		return
	}

	store, err := NewStore(ctx, &stores.StoreOpts{
		SecretStore: ss,
	})
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		return
	}

	t.Cleanup(func() {
		assert.Nil(t, store.Close())
	})

	assert.Equal(t, ss.Metadata.Uid, store.UID())

	err = store.Initialize(ctx)
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		return
	}

	val, err := utilrand.GetRandomBytes(32)
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		return
	}

	const uid = "test-dek-uid"

	{
		ciphertext, err := store.Encrypt(ctx, uid, val)
		assert.Nil(t, err, "%+v", err)
		if err != nil {
			return
		}

		assert.NotEmpty(t, ciphertext)
		assert.NotEqual(t, val, ciphertext)

		plaintext, err := store.Decrypt(ctx, uid, ciphertext)
		assert.Nil(t, err, "%+v", err)
		if err != nil {
			return
		}

		assert.Equal(t, val, plaintext)

		p2, err := store.Decrypt(ctx, uid, ciphertext)
		assert.Nil(t, err, "%+v", err)
		if err != nil {
			return
		}

		assert.Equal(t, plaintext, p2)

		_, err = store.Decrypt(
			ctx,
			"different-dek-uid",
			ciphertext,
		)
		assert.NotNil(t, err)
	}

	{
		ciphertext1, err := store.Encrypt(ctx, uid, val)
		assert.Nil(t, err, "%+v", err)
		if err != nil {
			return
		}

		ciphertext2, err := store.Encrypt(ctx, uid, val)
		assert.Nil(t, err, "%+v", err)
		if err != nil {
			return
		}

		assert.NotEqual(t, ciphertext1, ciphertext2)

		plaintext1, err := store.Decrypt(ctx, uid, ciphertext1)
		assert.Nil(t, err, "%+v", err)
		if err != nil {
			return
		}

		plaintext2, err := store.Decrypt(ctx, uid, ciphertext2)
		assert.Nil(t, err, "%+v", err)
		if err != nil {
			return
		}

		assert.Equal(t, val, plaintext1)
		assert.Equal(t, val, plaintext2)
	}

	{
		ciphertext, err := store.Encrypt(ctx, uid, val)
		assert.Nil(t, err, "%+v", err)
		if err != nil {
			return
		}

		tampered := append([]byte(nil), ciphertext...)
		tampered[len(tampered)-1] ^= 0x01

		_, err = store.Decrypt(ctx, uid, tampered)
		assert.NotNil(t, err)
	}

	{
		_, err := store.Encrypt(ctx, "", val)
		assert.NotNil(t, err)

		_, err = store.Encrypt(ctx, uid, nil)
		assert.NotNil(t, err)

		_, err = store.Encrypt(ctx, uid, []byte{})
		assert.NotNil(t, err)

		_, err = store.Decrypt(ctx, "", []byte("invalid"))
		assert.NotNil(t, err)

		_, err = store.Decrypt(ctx, uid, nil)
		assert.NotNil(t, err)

		_, err = store.Decrypt(ctx, uid, []byte{})
		assert.NotNil(t, err)

		_, err = store.Decrypt(ctx, uid, []byte("invalid"))
		assert.NotNil(t, err)
	}

	assert.Nil(t, store.Close())
	assert.Nil(t, store.Close())
}

func TestGetMountPath(t *testing.T) {
	{
		ret, err := getMountPath("", "transit")
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, "transit", ret)
	}

	{
		ret, err := getMountPath("/custom/transit/", "transit")
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, "custom/transit", ret)
	}

	{
		_, err := getMountPath("/", "")
		assert.NotNil(t, err)
	}

	{
		_, err := getMountPath("../transit", "transit")
		assert.NotNil(t, err)
	}

	{
		_, err := getMountPath("transit/../other", "transit")
		assert.NotNil(t, err)
	}
}

func TestValidateKeyName(t *testing.T) {
	assert.Nil(t, validateKeyName("octelium-key"))
	assert.Nil(t, validateKeyName("octelium_key-01"))

	assert.NotNil(t, validateKeyName(""))
	assert.NotNil(t, validateKeyName(" "))
	assert.NotNil(t, validateKeyName("."))
	assert.NotNil(t, validateKeyName(".."))
	assert.NotNil(t, validateKeyName("path/to/key"))
}

type tstVaultRequest struct {
	method    string
	path      string
	token     string
	namespace string
	body      map[string]any
}

type tstVaultCiphertext struct {
	Mount     string `json:"mount"`
	Key       string `json:"key"`
	AAD       []byte `json:"aad"`
	Plaintext []byte `json:"plaintext"`
}

type tstVault struct {
	mu sync.Mutex

	jwt           string
	role          string
	authMount     string
	namespace     string
	leaseDuration int
	renewable     bool

	keys     map[[2]string]string
	tokens   map[string]bool
	logins   []string
	revoked  []string
	requests []tstVaultRequest
}

func newTstVault(jwt string) *tstVault {
	return &tstVault{
		jwt:           jwt,
		role:          "octelium-secretman",
		authMount:     "kubernetes",
		leaseDuration: 3600,
		renewable:     true,
		keys: map[[2]string]string{
			{"transit", "octelium-kek"}: "aes256-gcm96",
		},
		tokens: map[string]bool{},
	}
}

func (v *tstVault) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	v.mu.Lock()
	defer v.mu.Unlock()

	body := map[string]any{}
	json.NewDecoder(r.Body).Decode(&body)

	req := tstVaultRequest{
		method:    r.Method,
		path:      strings.TrimPrefix(r.URL.Path, "/v1/"),
		token:     r.Header.Get("X-Vault-Token"),
		namespace: r.Header.Get("X-Vault-Namespace"),
		body:      body,
	}
	v.requests = append(v.requests, req)

	if req.namespace != v.namespace {
		tstVaultWrite(w, http.StatusForbidden, map[string]any{"errors": []string{"permission denied"}})
		return
	}

	if req.path == "auth/"+v.authMount+"/login" {
		if body["jwt"] != v.jwt || body["role"] != v.role {
			tstVaultWrite(w, http.StatusBadRequest, map[string]any{"errors": []string{"permission denied"}})
			return
		}
		token := fmt.Sprintf("hvs.token-%d", len(v.logins)+1)
		v.logins = append(v.logins, token)
		v.tokens[token] = true
		tstVaultWrite(w, http.StatusOK, map[string]any{"auth": map[string]any{
			"client_token":   token,
			"lease_duration": v.leaseDuration,
			"renewable":      v.renewable,
		}})
		return
	}

	if !v.tokens[req.token] {
		tstVaultWrite(w, http.StatusForbidden, map[string]any{"errors": []string{"permission denied"}})
		return
	}

	if req.path == "auth/token/revoke-self" {
		delete(v.tokens, req.token)
		v.revoked = append(v.revoked, req.token)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if req.path == "auth/token/renew-self" {
		tstVaultWrite(w, http.StatusOK, map[string]any{"auth": map[string]any{
			"client_token":   req.token,
			"lease_duration": v.leaseDuration,
			"renewable":      v.renewable,
		}})
		return
	}

	for k, typ := range v.keys {
		switch req.path {
		case k[0] + "/keys/" + k[1]:
			tstVaultWrite(w, http.StatusOK, map[string]any{"data": map[string]any{
				"type":                typ,
				"supports_encryption": true,
				"supports_decryption": true,
				"derived":             false,
			}})
			return
		case k[0] + "/encrypt/" + k[1]:
			plaintext, _ := base64.StdEncoding.DecodeString(body["plaintext"].(string))
			aad, _ := base64.StdEncoding.DecodeString(body["associated_data"].(string))
			ciphertext, _ := json.Marshal(&tstVaultCiphertext{Mount: k[0], Key: k[1], AAD: aad, Plaintext: plaintext})
			tstVaultWrite(w, http.StatusOK, map[string]any{"data": map[string]any{
				"ciphertext": "vault:v1:" + base64.StdEncoding.EncodeToString(ciphertext),
			}})
			return
		case k[0] + "/decrypt/" + k[1]:
			aad, _ := base64.StdEncoding.DecodeString(body["associated_data"].(string))
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(body["ciphertext"].(string), "vault:v1:"))
			ciphertext := &tstVaultCiphertext{}
			if json.Unmarshal(raw, ciphertext) != nil || ciphertext.Mount != k[0] || ciphertext.Key != k[1] ||
				!bytes.Equal(ciphertext.AAD, aad) {
				tstVaultWrite(w, http.StatusBadRequest, map[string]any{"errors": []string{"cipher: message authentication failed"}})
				return
			}
			tstVaultWrite(w, http.StatusOK, map[string]any{"data": map[string]any{
				"plaintext": base64.StdEncoding.EncodeToString(ciphertext.Plaintext),
			}})
			return
		}
	}

	tstVaultWrite(w, http.StatusNotFound, map[string]any{"errors": []string{}})
}

func tstVaultWrite(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (v *tstVault) getRequests() []tstVaultRequest {
	v.mu.Lock()
	defer v.mu.Unlock()
	var ret []tstVaultRequest
	for _, req := range v.requests {
		if req.path != "auth/token/renew-self" {
			ret = append(ret, req)
		}
	}
	return ret
}

func (v *tstVault) getLogins() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.logins...)
}

func (v *tstVault) getRevoked() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.revoked...)
}

func tstNoTestMode(t *testing.T) {
	original := ldflags.TestMode
	ldflags.TestMode = "false"
	t.Cleanup(func() { ldflags.TestMode = original })
}

func tstTokenFile(t *testing.T, token string) string {
	ret := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(ret, []byte(token+"\n"), 0600))
	return ret
}

func tstServerCA(srv *httptest.Server) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
}

func tstOtherCA(t *testing.T) string {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "octelium-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func tstVaultStoreOpts(spec *enterprisev1.SecretStore_Spec_HashicorpVault) *stores.StoreOpts {
	return &stores.StoreOpts{
		SecretStore: &enterprisev1.SecretStore{
			Metadata: &metav1.Metadata{Uid: vutils.UUIDv4()},
			Spec: &enterprisev1.SecretStore_Spec{
				Type: &enterprisev1.SecretStore_Spec_HashicorpVault_{HashicorpVault: spec},
			},
		},
	}
}

func TestVaultLogsInWithTheProjectedToken(t *testing.T) {
	tstNoTestMode(t)
	v := newTstVault("projected-token")
	v.namespace = "admin/team"
	v.authMount = "jwt"
	v.keys = map[[2]string]string{{"security/transit", "octelium-kek"}: "chacha20-poly1305"}
	srv := httptest.NewTLSServer(v)
	defer srv.Close()

	s, err := newStore(t.Context(), tstVaultStoreOpts(&enterprisev1.SecretStore_Spec_HashicorpVault{
		Address:      srv.URL,
		Role:         "octelium-secretman",
		Key:          "octelium-kek",
		Namespace:    "admin/team",
		AuthMount:    "/jwt/",
		TransitMount: "security/transit",
		TrustedCAs:   []string{tstServerCA(srv)},
	}), tstTokenFile(t, "projected-token"))
	require.NoError(t, err)

	dek := bytes.Repeat([]byte{7}, 32)
	enc, err := s.Encrypt(t.Context(), "dek-one", dek)
	require.NoError(t, err)
	transitMount, keyName, _, err := decodeBlob(enc)
	require.NoError(t, err)
	assert.Equal(t, "security/transit", transitMount)
	assert.Equal(t, "octelium-kek", keyName)

	got, err := s.Decrypt(t.Context(), "dek-one", enc)
	require.NoError(t, err)
	assert.Equal(t, dek, got)

	_, err = s.Decrypt(t.Context(), "dek-two", enc)
	assert.Error(t, err)

	require.NoError(t, s.Close())
	require.NoError(t, s.Close())

	assert.Equal(t, []string{"hvs.token-1"}, v.getLogins())
	assert.Equal(t, []string{"hvs.token-1"}, v.getRevoked())

	reqs := v.getRequests()
	require.Len(t, reqs, 6)
	assert.Equal(t, "auth/jwt/login", reqs[0].path)
	assert.Equal(t, "projected-token", reqs[0].body["jwt"])
	assert.Equal(t, "octelium-secretman", reqs[0].body["role"])
	assert.Empty(t, reqs[0].token)
	assert.Equal(t, "security/transit/keys/octelium-kek", reqs[1].path)
	assert.Equal(t, "security/transit/encrypt/octelium-kek", reqs[2].path)
	assert.Equal(t, "security/transit/decrypt/octelium-kek", reqs[3].path)
	assert.Equal(t, "auth/token/revoke-self", reqs[5].path)
	for _, req := range reqs {
		assert.Equal(t, "admin/team", req.namespace)
	}
	for _, req := range reqs[1:] {
		assert.Equal(t, "hvs.token-1", req.token)
	}
	assert.False(t, strings.HasPrefix(reqs[3].body["ciphertext"].(string), string(blobMagic[:])))
}

func TestVaultLogsInAgainWithTheRotatedToken(t *testing.T) {
	tstNoTestMode(t)
	v := newTstVault("first-token")
	v.leaseDuration = 1
	v.renewable = false
	srv := httptest.NewServer(v)
	defer srv.Close()

	tokenFile := tstTokenFile(t, "first-token")
	s, err := newStore(t.Context(), tstVaultStoreOpts(&enterprisev1.SecretStore_Spec_HashicorpVault{
		Address: srv.URL,
		Role:    "octelium-secretman",
		Key:     "octelium-kek",
	}), tokenFile)
	require.NoError(t, err)

	v.mu.Lock()
	v.jwt = "rotated-token"
	v.mu.Unlock()
	require.NoError(t, os.WriteFile(tokenFile, []byte("rotated-token"), 0600))

	require.Eventually(t, func() bool {
		return len(v.getLogins()) >= 2
	}, 10*time.Second, 50*time.Millisecond)

	logins := v.getLogins()
	for _, req := range v.getRequests() {
		if req.path == "auth/kubernetes/login" && req.body["jwt"] == "rotated-token" {
			_, err = s.Encrypt(t.Context(), "dek-one", bytes.Repeat([]byte{1}, 32))
			require.NoError(t, err)
			require.NoError(t, s.Close())
			revoked := v.getRevoked()
			require.Len(t, revoked, 1)
			assert.Contains(t, v.getLogins()[1:], revoked[0])
			assert.NotEqual(t, logins[0], revoked[0])
			return
		}
	}
	t.Fatalf("secretman did not log in again with the rotated token")
}

func TestVaultRejectsAnUntrustedServer(t *testing.T) {
	tstNoTestMode(t)
	v := newTstVault("projected-token")
	srv := httptest.NewTLSServer(v)
	defer srv.Close()

	for _, trustedCAs := range [][]string{nil, {tstOtherCA(t)}} {
		_, err := newStore(t.Context(), tstVaultStoreOpts(&enterprisev1.SecretStore_Spec_HashicorpVault{
			Address:    srv.URL,
			Role:       "octelium-secretman",
			Key:        "octelium-kek",
			TrustedCAs: trustedCAs,
		}), tstTokenFile(t, "projected-token"))
		assert.Error(t, err)
	}

	_, err := newStore(t.Context(), tstVaultStoreOpts(&enterprisev1.SecretStore_Spec_HashicorpVault{
		Address:    srv.URL,
		Role:       "octelium-secretman",
		Key:        "octelium-kek",
		TrustedCAs: []string{"not a certificate"},
	}), tstTokenFile(t, "projected-token"))
	assert.Error(t, err)

	assert.Empty(t, v.getRequests())
}

func TestVaultDecryptsWithTheKeyThatWrapped(t *testing.T) {
	tstNoTestMode(t)
	v := newTstVault("projected-token")
	v.keys = map[[2]string]string{
		{"transit", "octelium-kek"}:   "aes256-gcm96",
		{"transit-2", "platform-kek"}: "aes128-gcm96",
	}
	srv := httptest.NewServer(v)
	defer srv.Close()
	tokenFile := tstTokenFile(t, "projected-token")
	dek := bytes.Repeat([]byte{9}, 32)

	oldStore, err := newStore(t.Context(), tstVaultStoreOpts(&enterprisev1.SecretStore_Spec_HashicorpVault{
		Address: srv.URL,
		Role:    "octelium-secretman",
		Key:     "octelium-kek",
	}), tokenFile)
	require.NoError(t, err)
	enc, err := oldStore.Encrypt(t.Context(), "dek-one", dek)
	require.NoError(t, err)
	require.NoError(t, oldStore.Close())

	s, err := newStore(t.Context(), tstVaultStoreOpts(&enterprisev1.SecretStore_Spec_HashicorpVault{
		Address:      srv.URL,
		Role:         "octelium-secretman",
		Key:          "platform-kek",
		TransitMount: "transit-2",
	}), tokenFile)
	require.NoError(t, err)
	defer s.Close()

	got, err := s.Decrypt(t.Context(), "dek-one", enc)
	require.NoError(t, err)
	assert.Equal(t, dek, got)

	rewrapped, err := s.Encrypt(t.Context(), "dek-one", got)
	require.NoError(t, err)
	transitMount, keyName, _, err := decodeBlob(rewrapped)
	require.NoError(t, err)
	assert.Equal(t, "transit-2", transitMount)
	assert.Equal(t, "platform-kek", keyName)

	got, err = s.Decrypt(t.Context(), "dek-one", rewrapped)
	require.NoError(t, err)
	assert.Equal(t, dek, got)

	var paths []string
	for _, req := range v.getRequests() {
		if strings.Contains(req.path, "/decrypt/") {
			paths = append(paths, req.path)
		}
	}
	assert.Equal(t, []string{"transit/decrypt/octelium-kek", "transit-2/decrypt/platform-kek"}, paths)
}

func TestVaultRejectsBlobsWithoutKey(t *testing.T) {
	tstNoTestMode(t)
	v := newTstVault("projected-token")
	srv := httptest.NewServer(v)
	defer srv.Close()

	s, err := newStore(t.Context(), tstVaultStoreOpts(&enterprisev1.SecretStore_Spec_HashicorpVault{
		Address: srv.URL,
		Role:    "octelium-secretman",
		Key:     "octelium-kek",
	}), tstTokenFile(t, "projected-token"))
	require.NoError(t, err)
	defer s.Close()

	enc, err := s.Encrypt(t.Context(), "dek-one", bytes.Repeat([]byte{1}, 32))
	require.NoError(t, err)
	_, _, raw, err := decodeBlob(enc)
	require.NoError(t, err)

	for _, blob := range [][]byte{
		raw,
		[]byte("wrapped"),
		append(append([]byte{}, blobMagic[:]...), 2, 0, 0),
	} {
		_, err := s.Decrypt(t.Context(), "dek-one", blob)
		assert.Error(t, err)
	}

	for _, req := range v.getRequests() {
		assert.NotContains(t, req.path, "/decrypt/")
	}
}

func TestVaultRejectsInvalidSpecs(t *testing.T) {
	tstNoTestMode(t)
	v := newTstVault("projected-token")
	srv := httptest.NewServer(v)
	defer srv.Close()

	for _, spec := range []*enterprisev1.SecretStore_Spec_HashicorpVault{
		{Address: srv.URL, Key: "octelium-kek"},
		{Address: srv.URL, Role: "octelium secretman", Key: "octelium-kek"},
		{Address: srv.URL, Role: "octelium-secretman", Key: "-octelium-kek"},
		{Address: srv.URL, Role: "octelium-secretman", Key: "octelium-kek", Namespace: "root"},
		{Address: srv.URL, Role: "octelium-secretman", Key: "octelium-kek", Namespace: "admin//team"},
		{Address: srv.URL, Role: "octelium-secretman", Key: "octelium-kek", AuthMount: "auth/../sys"},
		{Address: srv.URL, Role: "octelium-secretman", Key: "octelium-kek", TransitMount: "/"},
	} {
		_, err := newStore(t.Context(), tstVaultStoreOpts(spec), tstTokenFile(t, "projected-token"))
		assert.Error(t, err)
	}

	_, err := newStore(t.Context(), tstVaultStoreOpts(&enterprisev1.SecretStore_Spec_HashicorpVault{
		Address: srv.URL,
		Role:    "octelium-secretman",
		Key:     "octelium-kek",
	}), filepath.Join(t.TempDir(), "missing"))
	assert.Error(t, err)

	assert.Empty(t, v.getRequests())
}

func TestVaultBlobBoundaries(t *testing.T) {
	blob, err := encodeBlob("security/transit", "octelium-kek", []byte("vault:v3:wrapped"))
	require.NoError(t, err)
	transitMount, keyName, ciphertext, err := decodeBlob(blob)
	require.NoError(t, err)
	assert.Equal(t, "security/transit", transitMount)
	assert.Equal(t, "octelium-kek", keyName)
	assert.Equal(t, []byte("vault:v3:wrapped"), ciphertext)

	for _, k := range [][2]string{
		{"", "octelium-kek"},
		{"/transit", "octelium-kek"},
		{"transit/", "octelium-kek"},
		{" transit", "octelium-kek"},
		{"transit/../sys", "octelium-kek"},
		{"transit", ""},
		{"transit", "a/b"},
		{"transit", "."},
		{"transit", "-kek"},
		{"transit", "kek-"},
	} {
		_, err := encodeBlob(k[0], k[1], []byte("vault:v1:wrapped"))
		assert.Error(t, err, k)

		malformed := append(append([]byte{}, blobMagic[:]...), blobFormatVersion)
		malformed, err = appendLenPrefixed(malformed, []byte(k[0]))
		require.NoError(t, err)
		malformed, err = appendLenPrefixed(malformed, []byte(k[1]))
		require.NoError(t, err)
		_, _, _, err = decodeBlob(append(malformed, "vault:v1:wrapped"...))
		assert.Error(t, err, k)
	}

	_, err = encodeBlob("transit", "octelium-kek", nil)
	assert.Error(t, err)

	_, err = encodeBlob(strings.Repeat("a", maxLenPrefixedField+1), "octelium-kek", []byte("vault:v1:wrapped"))
	assert.Error(t, err)

	for i := 0; i < len(blob)-len("vault:v3:wrapped"); i++ {
		_, _, _, err := decodeBlob(blob[:i])
		assert.Error(t, err, i)
	}

	badMagic := append([]byte{}, blob...)
	badMagic[0] ^= 0xff
	_, _, _, err = decodeBlob(badMagic)
	assert.Error(t, err)

	badVersion := append([]byte{}, blob...)
	badVersion[len(blobMagic)] = blobFormatVersion + 1
	_, _, _, err = decodeBlob(badVersion)
	assert.Error(t, err)
}

func TestValidateVaultNames(t *testing.T) {
	for _, name := range []string{"a", "octelium-kek", "octelium_kek.v2", "A1"} {
		assert.Nil(t, validateKeyName(name), name)
		assert.True(t, nameRegex.MatchString(name), name)
	}

	for _, name := range []string{"-kek", "kek-", ".kek", "kek.", "octelium kek", "a/b", "kék", "kek\n"} {
		assert.NotNil(t, validateKeyName(name), name)
		assert.False(t, nameRegex.MatchString(name), name)
	}

	for _, namespace := range []string{"", "admin", "admin/", "admin/team", "admin/team-1.prod"} {
		assert.Nil(t, validateNamespace(namespace), namespace)
	}

	for _, namespace := range []string{
		"/", "/admin", "admin//team", "root", "admin/sys", "auth", "cubbyhole", "identity", "audit",
		"admin/..", ".", "ad min", "admin\t", "admin\x00",
	} {
		assert.NotNil(t, validateNamespace(namespace), namespace)
	}
}
