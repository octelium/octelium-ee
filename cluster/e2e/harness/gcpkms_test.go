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
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	kms "cloud.google.com/go/kms/apiv1"
	"cloud.google.com/go/kms/apiv1/kmspb"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type gcpKMSBackend struct {
	kmspb.UnimplementedKeyManagementServiceServer
}

func (s *gcpKMSBackend) Encrypt(ctx context.Context, req *kmspb.EncryptRequest) (*kmspb.EncryptResponse, error) {
	if !gcpKMSValidCRC(req.Plaintext, req.PlaintextCrc32C) ||
		!gcpKMSValidCRC(req.AdditionalAuthenticatedData, req.AdditionalAuthenticatedDataCrc32C) {
		return nil, status.Error(codes.InvalidArgument, "Invalid request checksum")
	}
	return &kmspb.EncryptResponse{
		Name: req.Name + "/cryptoKeyVersions/1", Ciphertext: []byte("opaque-ciphertext"),
		CiphertextCrc32C: gcpKMSCRC([]byte("opaque-ciphertext")), VerifiedPlaintextCrc32C: true,
		VerifiedAdditionalAuthenticatedDataCrc32C: true,
	}, nil
}

func (s *gcpKMSBackend) Decrypt(ctx context.Context, req *kmspb.DecryptRequest) (*kmspb.DecryptResponse, error) {
	if !gcpKMSValidCRC(req.Ciphertext, req.CiphertextCrc32C) ||
		!gcpKMSValidCRC(req.AdditionalAuthenticatedData, req.AdditionalAuthenticatedDataCrc32C) {
		return nil, status.Error(codes.InvalidArgument, "Invalid request checksum")
	}
	plaintext := bytes.Repeat([]byte{7}, 32)
	return &kmspb.DecryptResponse{Plaintext: plaintext, PlaintextCrc32C: gcpKMSCRC(plaintext)}, nil
}

func gcpKMSProxy(t *testing.T) *GCPKMS {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	kmspb.RegisterKeyManagementServiceServer(srv, &gcpKMSBackend{})
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)
	t.Cleanup(func() { lis.Close() })
	conn, err := grpc.NewClient("passthrough:///backend", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) { return lis.DialContext(ctx) }))
	require.Nil(t, err)
	t.Cleanup(func() { conn.Close() })
	return newGCPKMS(t, kmspb.NewKeyManagementServiceClient(conn))
}

func gcpKMSSDK(t *testing.T, fixture *GCPKMS) *kms.KeyManagementClient {
	t.Helper()

	cert, ca := gcpKMSCertificate(t)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.Nil(t, err)
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert},
	})))
	kmspb.RegisterKeyManagementServiceServer(srv, fixture)
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)
	path := filepath.Join(t.TempDir(), "credentials.json")
	require.Nil(t, os.WriteFile(path, fixture.credentials, 0600))
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)
	t.Setenv("GOOGLE_API_USE_MTLS_ENDPOINT", "never")
	t.Setenv("GOOGLE_API_USE_CLIENT_CERTIFICATE", "false")
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(ca))
	client, err := kms.NewKeyManagementClient(t.Context(),
		option.WithGRPCDialOption(grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
			if addr != gcpKMSHost+":443" {
				return nil, fmt.Errorf("Unexpected KMS endpoint %q", addr)
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", lis.Addr().String())
		})),
		option.WithGRPCDialOption(grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
			MinVersion: tls.VersionTLS12, RootCAs: pool, ServerName: gcpKMSHost,
		}))),
	)
	require.Nil(t, err)
	t.Cleanup(func() { client.Close() })
	return client
}

func gcpKMSEncryptRequest(key string) *kmspb.EncryptRequest {
	plaintext := bytes.Repeat([]byte{7}, 32)
	aad := []byte("octelium.secretman.kek.gcpkms.v1\x00uid=dek-one")
	return &kmspb.EncryptRequest{
		Name: key, Plaintext: plaintext, AdditionalAuthenticatedData: aad,
		PlaintextCrc32C: gcpKMSCRC(plaintext), AdditionalAuthenticatedDataCrc32C: gcpKMSCRC(aad),
	}
}

func gcpKMSDecryptRequest(key string, ciphertext []byte) *kmspb.DecryptRequest {
	aad := []byte("octelium.secretman.kek.gcpkms.v1\x00uid=dek-one")
	return &kmspb.DecryptRequest{
		Name: key, Ciphertext: ciphertext, AdditionalAuthenticatedData: aad,
		CiphertextCrc32C: gcpKMSCRC(ciphertext), AdditionalAuthenticatedDataCrc32C: gcpKMSCRC(aad),
	}
}

func TestGCPKMSProxy(t *testing.T) {
	fixture := gcpKMSProxy(t)
	client := gcpKMSSDK(t, fixture)
	fixture.SetFailures(codes.Unavailable, codes.DeadlineExceeded)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	enc, err := client.Encrypt(ctx, gcpKMSEncryptRequest(fixture.KeyPath()))
	require.Nil(t, err)
	assert.Equal(t, fixture.KeyPath()+"/cryptoKeyVersions/1", enc.Name)
	assert.True(t, enc.VerifiedPlaintextCrc32C)
	assert.True(t, enc.VerifiedAdditionalAuthenticatedDataCrc32C)
	assert.True(t, gcpKMSValidCRC(enc.Ciphertext, enc.CiphertextCrc32C))
	dec, err := client.Decrypt(ctx, gcpKMSDecryptRequest(fixture.KeyPath(), enc.Ciphertext))
	require.Nil(t, err)
	assert.Equal(t, bytes.Repeat([]byte{7}, 32), dec.Plaintext)
	assert.True(t, gcpKMSValidCRC(dec.Plaintext, dec.PlaintextCrc32C))
	requests := fixture.Requests()
	require.Len(t, requests, 4)
	assert.Equal(t, codes.Unavailable, requests[0].Code)
	assert.Equal(t, codes.DeadlineExceeded, requests[1].Code)
	assert.Equal(t, "Encrypt", requests[2].Operation)
	assert.Equal(t, "Decrypt", requests[3].Operation)
	assert.Equal(t, enc.Name, requests[3].Version)
	for _, req := range requests {
		assert.True(t, req.Authenticated)
		assert.True(t, req.Checksums)
		assert.Equal(t, fixture.KeyPath(), req.Key)
		assert.Equal(t, "octelium.secretman.kek.gcpkms.v1\x00uid=dek-one", req.AAD)
	}
	requests[0].Key = "changed"
	assert.Equal(t, fixture.KeyPath(), fixture.Requests()[0].Key)

	fixture.SetUnauthenticated(true)
	_, err = client.Encrypt(ctx, gcpKMSEncryptRequest(fixture.KeyPath()))
	assert.Equal(t, codes.Unauthenticated, status.Code(err))
	fixture.SetUnauthenticated(false)
	fixture.SetDeniedOperation("Decrypt")
	_, err = client.Decrypt(ctx, gcpKMSDecryptRequest(fixture.KeyPath(), enc.Ciphertext))
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = client.Encrypt(ctx, gcpKMSEncryptRequest(fixture.KeyPath()))
	require.Nil(t, err)
	fixture.SetDeniedOperation("")
	bad := gcpKMSEncryptRequest(fixture.KeyPath())
	bad.PlaintextCrc32C.Value ^= 1
	_, err = client.Encrypt(ctx, bad)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestGCPKMSResponseFailures(t *testing.T) {
	fixture := gcpKMSProxy(t)
	client := gcpKMSSDK(t, fixture)
	for _, response := range []string{
		"empty-ciphertext", "missing-version", "wrong-key", "unverified-plaintext", "unverified-aad", "missing-checksum", "bad-checksum",
	} {
		t.Run("Encrypt/"+response, func(t *testing.T) {
			fixture.SetResponse("Encrypt", response)
			ret, err := client.Encrypt(t.Context(), gcpKMSEncryptRequest(fixture.KeyPath()))
			require.Nil(t, err)
			switch response {
			case "empty-ciphertext":
				assert.Empty(t, ret.Ciphertext)
			case "missing-version":
				assert.Empty(t, ret.Name)
			case "wrong-key":
				assert.NotEqual(t, fixture.KeyPath(), strings.Split(ret.Name, "/cryptoKeyVersions/")[0])
			case "unverified-plaintext":
				assert.False(t, ret.VerifiedPlaintextCrc32C)
			case "unverified-aad":
				assert.False(t, ret.VerifiedAdditionalAuthenticatedDataCrc32C)
			case "missing-checksum":
				assert.Nil(t, ret.CiphertextCrc32C)
			case "bad-checksum":
				assert.False(t, gcpKMSValidCRC(ret.Ciphertext, ret.CiphertextCrc32C))
			}
		})
	}
	for _, response := range []string{"missing-checksum", "bad-checksum", "wrong-plaintext"} {
		t.Run("Decrypt/"+response, func(t *testing.T) {
			fixture.SetResponse("Decrypt", response)
			ret, err := client.Decrypt(t.Context(), gcpKMSDecryptRequest(fixture.KeyPath(), []byte("opaque-ciphertext")))
			require.Nil(t, err)
			switch response {
			case "missing-checksum":
				assert.Nil(t, ret.PlaintextCrc32C)
			case "bad-checksum":
				assert.False(t, gcpKMSValidCRC(ret.Plaintext, ret.PlaintextCrc32C))
			case "wrong-plaintext":
				assert.NotEqual(t, bytes.Repeat([]byte{7}, 32), ret.Plaintext)
				assert.True(t, gcpKMSValidCRC(ret.Plaintext, ret.PlaintextCrc32C))
			}
		})
	}

	fixture.SetResponses("Encrypt", "unverified-aad", "bad-checksum")
	for i := range 3 {
		ret, err := client.Encrypt(t.Context(), gcpKMSEncryptRequest(fixture.KeyPath()))
		require.Nil(t, err)
		assert.Equal(t, i != 0, ret.VerifiedAdditionalAuthenticatedDataCrc32C)
		assert.Equal(t, i != 1, gcpKMSValidCRC(ret.Ciphertext, ret.CiphertextCrc32C))
	}
}

func TestGCPKMSValidatesCredentials(t *testing.T) {
	fixture := newGCPKMS(t, nil)
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.Nil(t, err)
	claims := jwt.MapClaims{
		"iss": fixture.identity, "sub": fixture.identity, "iat": time.Now().Add(-time.Minute).Unix(),
		"exp": time.Now().Add(time.Hour).Unix(), "scope": "https://www.googleapis.com/auth/cloud-platform",
	}
	for _, name := range []string{
		"Valid", "KMSScope", "WrongIssuer", "WrongSubject", "WrongScope", "Expired", "MissingExpiry", "FutureIssuedAt", "WrongKeyID", "WrongSignature", "MissingToken", "MalformedToken", "Unsigned",
	} {
		t.Run(name, func(t *testing.T) {
			c := maps.Clone(claims)
			switch name {
			case "KMSScope":
				c["scope"] = "https://www.googleapis.com/auth/cloudkms"
			case "WrongIssuer":
				c["iss"] = "other@example.com"
			case "WrongSubject":
				c["sub"] = "other@example.com"
			case "WrongScope":
				c["scope"] = "https://www.googleapis.com/auth/compute"
			case "Expired":
				c["exp"] = time.Now().Add(-time.Second).Unix()
			case "MissingExpiry":
				delete(c, "exp")
			case "FutureIssuedAt":
				c["iat"] = time.Now().Add(time.Hour).Unix()
			}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
			token.Header["kid"] = "octelium-e2e"
			var signingKey any = fixture.signingKey
			if name == "WrongKeyID" {
				token.Header["kid"] = "other"
			}
			if name == "WrongSignature" {
				signingKey = otherKey
			}
			if name == "Unsigned" {
				token.Method, signingKey = jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType
			}
			signed, err := token.SignedString(signingKey)
			require.Nil(t, err)
			if name == "MissingToken" {
				signed = ""
			}
			if name == "MalformedToken" {
				signed = "invalid"
			}
			ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("authorization", "Bearer "+signed))
			assert.Equal(t, name == "Valid" || name == "KMSScope", fixture.authenticate(ctx))
		})
	}
	assert.False(t, fixture.authenticate(t.Context()))
}

func TestGCPKMSEmulator(t *testing.T) {
	endpoint := os.Getenv("OCTELIUM_TEST_GCP_KMS_ENDPOINT")
	if endpoint == "" {
		t.Skip("OCTELIUM_TEST_GCP_KMS_ENDPOINT is not set")
	}
	conn, err := grpc.NewClient(endpoint, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.Nil(t, err)
	t.Cleanup(func() { conn.Close() })
	fixture := newGCPKMS(t, kmspb.NewKeyManagementServiceClient(conn))
	fixture.KeyRing = fmt.Sprintf("secretman-%d", time.Now().UnixNano())
	key := fixture.CreateKey(t, fixture.Project, fixture.Location, fixture.KeyRing, fixture.Key)
	client := gcpKMSSDK(t, fixture)
	encrypt := func(key string) *kmspb.EncryptResponse {
		ret, err := client.Encrypt(t.Context(), gcpKMSEncryptRequest(key))
		require.Nil(t, err)
		assert.True(t, ret.VerifiedPlaintextCrc32C)
		assert.True(t, ret.VerifiedAdditionalAuthenticatedDataCrc32C)
		assert.True(t, gcpKMSValidCRC(ret.Ciphertext, ret.CiphertextCrc32C))
		assert.False(t, bytes.Contains(ret.Ciphertext, bytes.Repeat([]byte{7}, 32)))
		return ret
	}
	decrypt := func(req *kmspb.DecryptRequest) error {
		ret, err := client.Decrypt(t.Context(), req)
		if err == nil {
			assert.Equal(t, bytes.Repeat([]byte{7}, 32), ret.Plaintext)
			assert.True(t, gcpKMSValidCRC(ret.Plaintext, ret.PlaintextCrc32C))
		}
		return err
	}
	first := encrypt(key)
	assert.Equal(t, fixture.Version(t, key), first.Name)
	require.Nil(t, decrypt(gcpKMSDecryptRequest(key, first.Ciphertext)))
	wrongAAD := gcpKMSDecryptRequest(key, first.Ciphertext)
	wrongAAD.AdditionalAuthenticatedData = []byte("octelium.secretman.kek.gcpkms.v1\x00uid=dek-two")
	wrongAAD.AdditionalAuthenticatedDataCrc32C = gcpKMSCRC(wrongAAD.AdditionalAuthenticatedData)
	assert.Equal(t, codes.InvalidArgument, status.Code(decrypt(wrongAAD)))
	badCRC := gcpKMSDecryptRequest(key, first.Ciphertext)
	badCRC.CiphertextCrc32C.Value ^= 1
	assert.Equal(t, codes.InvalidArgument, status.Code(decrypt(badCRC)))
	corrupt := bytes.Clone(first.Ciphertext)
	corrupt[len(corrupt)-1] ^= 1
	assert.Equal(t, codes.InvalidArgument, status.Code(decrypt(gcpKMSDecryptRequest(key, corrupt))))

	nextVersion := fixture.Rotate(t, key)
	require.NotEqual(t, first.Name, nextVersion)
	require.Nil(t, decrypt(gcpKMSDecryptRequest(key, first.Ciphertext)))
	second := encrypt(key)
	assert.Equal(t, nextVersion, second.Name)
	fixture.SetEnabled(t, first.Name, false)
	require.NotNil(t, decrypt(gcpKMSDecryptRequest(key, first.Ciphertext)))
	require.Nil(t, decrypt(gcpKMSDecryptRequest(key, second.Ciphertext)))
	fixture.SetEnabled(t, nextVersion, false)
	_, err = client.Encrypt(t.Context(), gcpKMSEncryptRequest(key))
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	fixture.Reset(t)
	require.Nil(t, decrypt(gcpKMSDecryptRequest(key, first.Ciphertext)))

	otherKey := fixture.CreateKey(t, "octelium-e2e-next", "europe-west1", fixture.KeyRing, "secretman-next")
	third := encrypt(otherKey)
	require.Nil(t, decrypt(gcpKMSDecryptRequest(otherKey, third.Ciphertext)))
	assert.Equal(t, codes.InvalidArgument, status.Code(decrypt(gcpKMSDecryptRequest(otherKey, second.Ciphertext))))
	_, err = client.Encrypt(t.Context(), gcpKMSEncryptRequest(key+"-missing"))
	assert.Equal(t, codes.NotFound, status.Code(err))
	badEncrypt := gcpKMSEncryptRequest(key)
	badEncrypt.AdditionalAuthenticatedDataCrc32C.Value ^= 1
	_, err = client.Encrypt(t.Context(), badEncrypt)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	for _, req := range fixture.Requests() {
		assert.True(t, req.Authenticated)
	}
	t.Logf("Verified KMS encryption, checksums, AAD and key versions against %s", endpoint)
}
