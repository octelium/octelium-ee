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
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"hash/crc32"
	"slices"
	"strings"
	"sync"
	"testing"

	"cloud.google.com/go/kms/apiv1/kmspb"
	"github.com/golang-jwt/jwt/v5"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const gcpKMSHost = "cloudkms.googleapis.com"

var gcpKMSCRC32C = crc32.MakeTable(crc32.Castagnoli)

type GCPKMSRequest struct {
	Operation     string
	Key           string
	Version       string
	AAD           string
	Authenticated bool
	Checksums     bool
	Code          codes.Code
	Response      string
}

type GCPKMS struct {
	kmspb.UnimplementedKeyManagementServiceServer

	Project  string
	Location string
	KeyRing  string
	Key      string

	admin             kmspb.KeyManagementServiceClient
	credentials       []byte
	identity          string
	signingKey        *rsa.PrivateKey
	mu                sync.Mutex
	keys              map[string][]string
	versions          map[[32]byte]string
	requests          []GCPKMSRequest
	unauthenticated   bool
	deniedOperation   string
	failures          []codes.Code
	responseOperation string
	response          string
	responses         []string
}

func newGCPKMS(t *testing.T, admin kmspb.KeyManagementServiceClient) *GCPKMS {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.Nil(t, err)
	ret := &GCPKMS{
		Project: "octelium-e2e", Location: "global", KeyRing: "secretman", Key: "secretman",
		admin: admin, signingKey: key, identity: "secretman@octelium-e2e.iam.gserviceaccount.com",
		keys: map[string][]string{}, versions: map[[32]byte]string{},
	}
	privateKey, err := x509.MarshalPKCS8PrivateKey(key)
	require.Nil(t, err)
	ret.credentials, err = json.Marshal(map[string]string{
		"type": "service_account", "project_id": ret.Project,
		"private_key_id": "octelium-e2e", "client_email": ret.identity,
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateKey})),
		"token_uri":   "https://oauth2.googleapis.com/token",
	})
	require.Nil(t, err)
	return ret
}

func (g *GCPKMS) KeyPath() string {
	return fmt.Sprintf("projects/%s/locations/%s/keyRings/%s/cryptoKeys/%s", g.Project, g.Location, g.KeyRing, g.Key)
}

func (g *GCPKMS) SecretStoreSpec() *enterprisev1.SecretStore_Spec {
	return &enterprisev1.SecretStore_Spec{
		Type: &enterprisev1.SecretStore_Spec_GoogleCloudKeyManagementService_{
			GoogleCloudKeyManagementService: &enterprisev1.SecretStore_Spec_GoogleCloudKeyManagementService{
				Project: g.Project, Location: g.Location, KeyRing: g.KeyRing, Key: g.Key,
			},
		},
	}
}

func (g *GCPKMS) Requests() []GCPKMSRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.requests)
}

func (g *GCPKMS) SetUnauthenticated(unauthenticated bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.unauthenticated = unauthenticated
}

func (g *GCPKMS) SetDeniedOperation(operation string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.deniedOperation = operation
}

func (g *GCPKMS) SetFailures(failures ...codes.Code) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.failures = slices.Clone(failures)
}

func (g *GCPKMS) SetResponse(operation, response string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.responseOperation, g.response = operation, response
	g.responses = nil
}

func (g *GCPKMS) SetResponses(operation string, responses ...string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.responseOperation, g.response = operation, ""
	g.responses = slices.Clone(responses)
}

func (g *GCPKMS) CreateKey(t *testing.T, project, location, ring, key string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), PropagationBudget)
	defer cancel()
	parent := fmt.Sprintf("projects/%s/locations/%s", project, location)
	_, err := g.admin.CreateKeyRing(ctx, &kmspb.CreateKeyRingRequest{Parent: parent, KeyRingId: ring})
	if status.Code(err) != codes.AlreadyExists {
		require.Nil(t, err)
	}
	ret, err := g.admin.CreateCryptoKey(ctx, &kmspb.CreateCryptoKeyRequest{
		Parent: parent + "/keyRings/" + ring, CryptoKeyId: key,
		CryptoKey: &kmspb.CryptoKey{
			Purpose: kmspb.CryptoKey_ENCRYPT_DECRYPT,
			VersionTemplate: &kmspb.CryptoKeyVersionTemplate{
				Algorithm:       kmspb.CryptoKeyVersion_GOOGLE_SYMMETRIC_ENCRYPTION,
				ProtectionLevel: kmspb.ProtectionLevel_SOFTWARE,
			},
		},
	})
	require.Nil(t, err)
	require.NotEmpty(t, ret.GetPrimary().GetName())
	g.mu.Lock()
	g.keys[ret.Name] = []string{ret.Primary.Name}
	g.mu.Unlock()
	return ret.Name
}

func (g *GCPKMS) Version(t *testing.T, key string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), PropagationBudget)
	defer cancel()
	ret, err := g.admin.GetCryptoKey(ctx, &kmspb.GetCryptoKeyRequest{Name: key})
	require.Nil(t, err)
	require.NotEmpty(t, ret.GetPrimary().GetName())
	return ret.Primary.Name
}

func (g *GCPKMS) Rotate(t *testing.T, key string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), PropagationBudget)
	defer cancel()
	version, err := g.admin.CreateCryptoKeyVersion(ctx, &kmspb.CreateCryptoKeyVersionRequest{Parent: key})
	require.Nil(t, err)
	_, err = g.admin.UpdateCryptoKeyPrimaryVersion(ctx, &kmspb.UpdateCryptoKeyPrimaryVersionRequest{
		Name: key, CryptoKeyVersionId: version.Name[strings.LastIndex(version.Name, "/")+1:],
	})
	require.Nil(t, err)
	g.mu.Lock()
	g.keys[key] = append(g.keys[key], version.Name)
	g.mu.Unlock()
	return version.Name
}

func (g *GCPKMS) SetEnabled(t *testing.T, version string, enabled bool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), PropagationBudget)
	defer cancel()
	state := kmspb.CryptoKeyVersion_DISABLED
	if enabled {
		state = kmspb.CryptoKeyVersion_ENABLED
	}
	_, err := g.admin.UpdateCryptoKeyVersion(ctx, &kmspb.UpdateCryptoKeyVersionRequest{
		CryptoKeyVersion: &kmspb.CryptoKeyVersion{Name: version, State: state},
		UpdateMask:       &fieldmaskpb.FieldMask{Paths: []string{"state"}},
	})
	require.Nil(t, err)
}

func (g *GCPKMS) Reset(t *testing.T) {
	t.Helper()

	g.mu.Lock()
	g.unauthenticated, g.deniedOperation = false, ""
	g.failures, g.responses, g.response, g.responseOperation = nil, nil, "", ""
	var versions []string
	for _, keyVersions := range g.keys {
		versions = append(versions, keyVersions...)
	}
	g.mu.Unlock()
	for _, version := range versions {
		g.SetEnabled(t, version, true)
	}
}

func (g *GCPKMS) authenticate(ctx context.Context) bool {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok || len(md.Get("authorization")) != 1 {
		return false
	}
	bearer, ok := strings.CutPrefix(md.Get("authorization")[0], "Bearer ")
	if !ok {
		return false
	}
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(bearer, claims, func(token *jwt.Token) (any, error) {
		if token.Header["kid"] != "octelium-e2e" {
			return nil, status.Error(codes.Unauthenticated, "Invalid signing key")
		}
		return &g.signingKey.PublicKey, nil
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(g.identity), jwt.WithSubject(g.identity),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	scope, _ := claims["scope"].(string)
	return err == nil && (slices.Contains(strings.Fields(scope), "https://www.googleapis.com/auth/cloud-platform") ||
		slices.Contains(strings.Fields(scope), "https://www.googleapis.com/auth/cloudkms"))
}

func (g *GCPKMS) prepare(ctx context.Context, req *GCPKMSRequest) error {
	req.Authenticated = g.authenticate(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	if !req.Authenticated || g.unauthenticated {
		return status.Error(codes.Unauthenticated, "Invalid service account credentials")
	}
	if g.deniedOperation == req.Operation {
		return status.Error(codes.PermissionDenied, "The service account cannot perform this operation")
	}
	if len(g.failures) > 0 {
		code := g.failures[0]
		g.failures = g.failures[1:]
		return status.Error(code, "Injected KMS failure")
	}
	if g.responseOperation == req.Operation {
		req.Response = g.response
		if len(g.responses) > 0 {
			req.Response = g.responses[0]
			g.responses = g.responses[1:]
		}
	}
	return nil
}

func (g *GCPKMS) record(req GCPKMSRequest, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	req.Code = status.Code(err)
	g.requests = append(g.requests, req)
}

func (g *GCPKMS) Encrypt(ctx context.Context, in *kmspb.EncryptRequest) (out *kmspb.EncryptResponse, err error) {
	req := GCPKMSRequest{
		Operation: "Encrypt", Key: in.Name, AAD: string(in.AdditionalAuthenticatedData),
		Checksums: gcpKMSValidCRC(in.Plaintext, in.PlaintextCrc32C) &&
			gcpKMSValidCRC(in.AdditionalAuthenticatedData, in.AdditionalAuthenticatedDataCrc32C),
	}
	defer func() { g.record(req, err) }()
	if err = g.prepare(ctx, &req); err != nil {
		return nil, err
	}
	out, err = g.admin.Encrypt(ctx, in)
	if err != nil {
		return nil, err
	}
	req.Version = out.Name
	g.mu.Lock()
	g.versions[sha256.Sum256(out.Ciphertext)] = out.Name
	g.mu.Unlock()
	switch req.Response {
	case "empty-ciphertext":
		out.Ciphertext = nil
		out.CiphertextCrc32C = gcpKMSCRC(out.Ciphertext)
	case "missing-version":
		out.Name = ""
	case "wrong-key":
		out.Name = in.Name + "-other/cryptoKeyVersions/1"
	case "unverified-plaintext":
		out.VerifiedPlaintextCrc32C = false
	case "unverified-aad":
		out.VerifiedAdditionalAuthenticatedDataCrc32C = false
	case "missing-checksum":
		out.CiphertextCrc32C = nil
	case "bad-checksum":
		out.CiphertextCrc32C.Value ^= 1
	}
	return out, nil
}

func (g *GCPKMS) Decrypt(ctx context.Context, in *kmspb.DecryptRequest) (out *kmspb.DecryptResponse, err error) {
	g.mu.Lock()
	version := g.versions[sha256.Sum256(in.Ciphertext)]
	g.mu.Unlock()
	req := GCPKMSRequest{
		Operation: "Decrypt", Key: in.Name, Version: version, AAD: string(in.AdditionalAuthenticatedData),
		Checksums: gcpKMSValidCRC(in.Ciphertext, in.CiphertextCrc32C) &&
			gcpKMSValidCRC(in.AdditionalAuthenticatedData, in.AdditionalAuthenticatedDataCrc32C),
	}
	defer func() { g.record(req, err) }()
	if err = g.prepare(ctx, &req); err != nil {
		return nil, err
	}
	out, err = g.admin.Decrypt(ctx, in)
	if err != nil {
		return nil, err
	}
	switch req.Response {
	case "missing-checksum":
		out.PlaintextCrc32C = nil
	case "bad-checksum":
		out.PlaintextCrc32C.Value ^= 1
	case "wrong-plaintext":
		out.Plaintext = append([]byte(nil), out.Plaintext...)
		out.Plaintext[0] ^= 1
		out.PlaintextCrc32C = gcpKMSCRC(out.Plaintext)
	}
	return out, nil
}

func gcpKMSCRC(value []byte) *wrapperspb.Int64Value {
	return wrapperspb.Int64(int64(crc32.Checksum(value, gcpKMSCRC32C)))
}

func gcpKMSValidCRC(value []byte, checksum *wrapperspb.Int64Value) bool {
	return checksum != nil && checksum.Value == int64(crc32.Checksum(value, gcpKMSCRC32C))
}
