// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package gcpkms

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	kms "cloud.google.com/go/kms/apiv1"
	"cloud.google.com/go/kms/apiv1/kmspb"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/cluster/secretman/secretman/migrations"
	"github.com/octelium/octelium-ee/cluster/secretman/secretman/stores"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/postgresutils"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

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

	ss, err := fakeC.OcteliumC.EnterpriseC().CreateSecretStore(
		ctx,
		&enterprisev1.SecretStore{
			Metadata: &metav1.Metadata{
				Name:           fmt.Sprintf("test-gcp-kms-%s", vutils.GetMyRegionName()),
				IsSystem:       true,
				IsSystemHidden: true,
			},
			Spec: &enterprisev1.SecretStore_Spec{
				Type: &enterprisev1.SecretStore_Spec_GoogleCloudKeyManagementService_{
					GoogleCloudKeyManagementService: &enterprisev1.SecretStore_Spec_GoogleCloudKeyManagementService{
						Project:  "octelium-test",
						Location: "global",
						KeyRing:  "octelium-test",
						Key:      "octelium-test-key",
					},
				},
			},
			Status: &enterprisev1.SecretStore_Status{
				State: enterprisev1.SecretStore_Status_OK,
				Type:  enterprisev1.SecretStore_Status_TYPE_GCP_KMS,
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
}

func TestStoreAEADPayloadBoundaries(t *testing.T) {
	for _, size := range []int{16, 24, 32} {
		key := bytes.Repeat([]byte{byte(size)}, size)
		for _, plaintext := range [][]byte{nil, {0}, bytes.Repeat([]byte{0, 255, 128, 1}, 16384)} {
			blob, err := gcmSeal(key, plaintext, []byte("resource-one"))
			require.NoError(t, err)
			got, err := gcmOpen(key, blob, []byte("resource-one"))
			require.NoError(t, err)
			assert.True(t, bytes.Equal(plaintext, got))
			_, err = gcmOpen(key, blob, []byte("resource-two"))
			assert.Error(t, err)
			for _, length := range []int{0, 1, 11, len(blob) - 1} {
				_, err = gcmOpen(key, blob[:length], []byte("resource-one"))
				assert.Error(t, err)
			}
			blob[len(blob)-1] ^= 1
			_, err = gcmOpen(key, blob, []byte("resource-one"))
			assert.Error(t, err)
		}
	}
	_, err := gcmSeal([]byte("invalid"), []byte("value"), nil)
	assert.Error(t, err)
	_, err = gcmOpen([]byte("invalid"), nil, nil)
	assert.Error(t, err)
}

func TestStoreRejectsMissingConfiguration(t *testing.T) {
	for _, opts := range []*stores.StoreOpts{nil, {}, {SecretStore: &enterprisev1.SecretStore{}}, {SecretStore: &enterprisev1.SecretStore{Metadata: &metav1.Metadata{Uid: "uid"}}}} {
		_, err := NewStore(t.Context(), opts)
		assert.Error(t, err)
	}
}

func TestGCPKeyPathChecksumAndAAD(t *testing.T) {
	assert.Equal(t, "projects/project/locations/global/keyRings/ring/cryptoKeys/key", getKeyPath("project", "global", "ring", "key"))
	assert.Equal(t, uint32(0xe3069283), crc32c([]byte("123456789")))
	assert.Zero(t, crc32c(nil))
	assert.NotEqual(t, dataAAD("one"), dataAAD("two"))
}

type testKMSServer struct {
	kmspb.UnimplementedKeyManagementServiceServer
	t            *testing.T
	keyPath      string
	plaintext    []byte
	ciphertext   []byte
	encryptCalls atomic.Int32
}

func (s *testKMSServer) Encrypt(_ context.Context, req *kmspb.EncryptRequest) (*kmspb.EncryptResponse, error) {
	assert.Equal(s.t, s.keyPath, req.Name)
	assert.Equal(s.t, s.plaintext, req.Plaintext)
	assert.Equal(s.t, dataAAD("dek-one"), req.AdditionalAuthenticatedData)
	assert.Equal(s.t, int64(crc32c(req.Plaintext)), req.PlaintextCrc32C.GetValue())
	assert.Equal(s.t, int64(crc32c(req.AdditionalAuthenticatedData)), req.AdditionalAuthenticatedDataCrc32C.GetValue())
	return &kmspb.EncryptResponse{
		Name:                    s.keyPath + "/cryptoKeyVersions/2",
		Ciphertext:              s.ciphertext,
		CiphertextCrc32C:        wrapperspb.Int64(int64(crc32c(s.ciphertext))),
		VerifiedPlaintextCrc32C: true,
		VerifiedAdditionalAuthenticatedDataCrc32C: s.encryptCalls.Add(1) > 1,
	}, nil
}

func (s *testKMSServer) Decrypt(_ context.Context, req *kmspb.DecryptRequest) (*kmspb.DecryptResponse, error) {
	assert.Equal(s.t, s.keyPath, req.Name)
	assert.Equal(s.t, s.ciphertext, req.Ciphertext)
	assert.Equal(s.t, dataAAD("dek-one"), req.AdditionalAuthenticatedData)
	assert.Equal(s.t, int64(crc32c(req.Ciphertext)), req.CiphertextCrc32C.GetValue())
	assert.Equal(s.t, int64(crc32c(req.AdditionalAuthenticatedData)), req.AdditionalAuthenticatedDataCrc32C.GetValue())
	return &kmspb.DecryptResponse{Plaintext: s.plaintext, PlaintextCrc32C: wrapperspb.Int64(int64(crc32c(s.plaintext)))}, nil
}

func TestGCPKMSRequests(t *testing.T) {
	provider := &testKMSServer{
		t:          t,
		keyPath:    getKeyPath("project", "global", "ring", "key"),
		plaintext:  bytes.Repeat([]byte{1}, 32),
		ciphertext: []byte("wrapped"),
	}
	listener := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	kmspb.RegisterKeyManagementServiceServer(srv, provider)
	go srv.Serve(listener)
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///kms", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	client, err := kms.NewKeyManagementClient(t.Context(), option.WithGRPCConn(conn))
	require.NoError(t, err)
	s := &store{keyPath: provider.keyPath, c: client}
	t.Cleanup(func() { s.Close() })
	enc, err := s.Encrypt(t.Context(), "dek-one", provider.plaintext)
	require.NoError(t, err)
	keyVersion, wrapped, err := decodeBlob(enc)
	require.NoError(t, err)
	require.Equal(t, provider.keyPath+"/cryptoKeyVersions/2", keyVersion)
	require.Equal(t, provider.ciphertext, wrapped)
	assert.EqualValues(t, 2, provider.encryptCalls.Load())
	got, err := s.Decrypt(t.Context(), "dek-one", enc)
	require.NoError(t, err)
	assert.Equal(t, provider.plaintext, got)
}

type tstKMS struct {
	kmspb.UnimplementedKeyManagementServiceServer
	mu            sync.Mutex
	primary       map[string]string
	encrypts      []*kmspb.EncryptRequest
	decrypts      []*kmspb.DecryptRequest
	tamperEncrypt func(res *kmspb.EncryptResponse, call int)
	tamperDecrypt func(res *kmspb.DecryptResponse, call int)
}

func (s *tstKMS) Encrypt(_ context.Context, req *kmspb.EncryptRequest) (*kmspb.EncryptResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.encrypts = append(s.encrypts, req)
	keyVersion, ok := s.primary[req.Name]
	if !ok {
		return nil, status.Errorf(codes.NotFound, "CryptoKey %s not found", req.Name)
	}
	ciphertext := []byte(keyVersion + "|" + string(req.AdditionalAuthenticatedData) + "|" + string(req.Plaintext))
	res := &kmspb.EncryptResponse{
		Name:                    keyVersion,
		Ciphertext:              ciphertext,
		CiphertextCrc32C:        wrapperspb.Int64(int64(crc32c(ciphertext))),
		VerifiedPlaintextCrc32C: true,
		VerifiedAdditionalAuthenticatedDataCrc32C: true,
	}
	if s.tamperEncrypt != nil {
		s.tamperEncrypt(res, len(s.encrypts))
	}
	return res, nil
}

func (s *tstKMS) Decrypt(_ context.Context, req *kmspb.DecryptRequest) (*kmspb.DecryptResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.decrypts = append(s.decrypts, req)
	parts := strings.SplitN(string(req.Ciphertext), "|", 3)
	if len(parts) != 3 || !strings.HasPrefix(parts[0], req.Name+"/cryptoKeyVersions/") ||
		parts[1] != string(req.AdditionalAuthenticatedData) {
		return nil, status.Error(codes.InvalidArgument, "Decryption failed: the ciphertext is invalid.")
	}
	res := &kmspb.DecryptResponse{
		Plaintext:       []byte(parts[2]),
		PlaintextCrc32C: wrapperspb.Int64(int64(crc32c([]byte(parts[2])))),
		UsedPrimary:     s.primary[req.Name] == parts[0],
	}
	if s.tamperDecrypt != nil {
		s.tamperDecrypt(res, len(s.decrypts))
	}
	return res, nil
}

func tstKMSStore(t *testing.T, srv *tstKMS, keyPath string) *store {
	listener := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	kmspb.RegisterKeyManagementServiceServer(grpcSrv, srv)
	go grpcSrv.Serve(listener)
	t.Cleanup(grpcSrv.Stop)
	conn, err := grpc.NewClient("passthrough:///kms", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	client, err := kms.NewKeyManagementClient(t.Context(), option.WithGRPCConn(conn))
	require.NoError(t, err)
	ret := &store{keyPath: keyPath, c: client}
	t.Cleanup(func() { ret.Close() })
	return ret
}

func TestGCPKMSRecordsTheKeyVersionThatWrapped(t *testing.T) {
	keyPath := getKeyPath("acme-security", "europe-west1", "octelium", "octelium-kek")
	srv := &tstKMS{primary: map[string]string{keyPath: keyPath + "/cryptoKeyVersions/1"}}
	s := tstKMSStore(t, srv, keyPath)
	dek := bytes.Repeat([]byte{7}, 32)

	enc1, err := s.Encrypt(t.Context(), "dek-one", dek)
	require.NoError(t, err)
	keyVersion, _, err := decodeBlob(enc1)
	require.NoError(t, err)
	assert.Equal(t, keyPath+"/cryptoKeyVersions/1", keyVersion)

	srv.primary[keyPath] = keyPath + "/cryptoKeyVersions/2"

	enc2, err := s.Encrypt(t.Context(), "dek-one", dek)
	require.NoError(t, err)
	keyVersion, wrapped, err := decodeBlob(enc2)
	require.NoError(t, err)
	assert.Equal(t, keyPath+"/cryptoKeyVersions/2", keyVersion)
	assert.True(t, bytes.HasPrefix(wrapped, []byte(keyVersion+"|")))

	for _, enc := range [][]byte{enc1, enc2} {
		got, err := s.Decrypt(t.Context(), "dek-one", enc)
		require.NoError(t, err)
		assert.Equal(t, dek, got)
	}

	require.Len(t, srv.decrypts, 2)
	for _, req := range srv.decrypts {
		assert.Equal(t, keyPath, req.Name)
		assert.False(t, bytes.HasPrefix(req.Ciphertext, blobMagic[:]))
	}

	_, err = s.Decrypt(t.Context(), "dek-two", enc2)
	assert.Error(t, err)
}

func TestGCPKMSDecryptsWithTheKeyThatWrapped(t *testing.T) {
	oldKey := getKeyPath("acme-security", "europe-west1", "octelium", "octelium-kek")
	newKey := getKeyPath("acme-platform", "us", "platform", "kek")
	srv := &tstKMS{primary: map[string]string{
		oldKey: oldKey + "/cryptoKeyVersions/3",
		newKey: newKey + "/cryptoKeyVersions/1",
	}}
	dek := bytes.Repeat([]byte{9}, 32)

	enc, err := tstKMSStore(t, srv, oldKey).Encrypt(t.Context(), "dek-one", dek)
	require.NoError(t, err)

	s := tstKMSStore(t, srv, newKey)
	got, err := s.Decrypt(t.Context(), "dek-one", enc)
	require.NoError(t, err)
	assert.Equal(t, dek, got)
	require.Len(t, srv.decrypts, 1)
	assert.Equal(t, oldKey, srv.decrypts[0].Name)

	rewrapped, err := s.Encrypt(t.Context(), "dek-one", got)
	require.NoError(t, err)
	keyVersion, _, err := decodeBlob(rewrapped)
	require.NoError(t, err)
	assert.Equal(t, newKey+"/cryptoKeyVersions/1", keyVersion)

	got, err = s.Decrypt(t.Context(), "dek-one", rewrapped)
	require.NoError(t, err)
	assert.Equal(t, dek, got)
	assert.Equal(t, newKey, srv.decrypts[1].Name)
}

func TestGCPKMSRejectsAnotherKeyVersion(t *testing.T) {
	keyPath := getKeyPath("acme-security", "global", "octelium", "octelium-kek")
	for _, name := range []string{
		"",
		keyPath,
		keyPath + "/cryptoKeyVersions/",
		keyPath + "-2/cryptoKeyVersions/1",
		getKeyPath("acme-security", "global", "octelium", "other") + "/cryptoKeyVersions/1",
		getKeyPath("acme-attacker", "global", "octelium", "octelium-kek") + "/cryptoKeyVersions/1",
		keyPath + "/cryptoKeyVersions/1/extra",
	} {
		srv := &tstKMS{
			primary: map[string]string{keyPath: keyPath + "/cryptoKeyVersions/1"},
			tamperEncrypt: func(res *kmspb.EncryptResponse, _ int) {
				res.Name = name
			},
		}
		_, err := tstKMSStore(t, srv, keyPath).Encrypt(t.Context(), "dek-one", bytes.Repeat([]byte{1}, 32))
		assert.Error(t, err, name)
		assert.Len(t, srv.encrypts, 1, name)
	}
}

func TestGCPKMSRetriesUnverifiedResponses(t *testing.T) {
	keyPath := getKeyPath("acme-security", "global", "octelium", "octelium-kek")
	dek := bytes.Repeat([]byte{3}, 32)
	unverified := []func(res *kmspb.EncryptResponse){
		func(res *kmspb.EncryptResponse) { res.CiphertextCrc32C = nil },
		func(res *kmspb.EncryptResponse) { res.VerifiedPlaintextCrc32C = false },
		func(res *kmspb.EncryptResponse) {
			res.CiphertextCrc32C = wrapperspb.Int64(res.CiphertextCrc32C.GetValue() + 1)
		},
		func(res *kmspb.EncryptResponse) { res.Ciphertext = nil },
	}

	for _, tamper := range unverified {
		srv := &tstKMS{
			primary: map[string]string{keyPath: keyPath + "/cryptoKeyVersions/1"},
			tamperEncrypt: func(res *kmspb.EncryptResponse, call int) {
				if call < 3 {
					tamper(res)
				}
			},
		}
		s := tstKMSStore(t, srv, keyPath)
		enc, err := s.Encrypt(t.Context(), "dek-one", dek)
		require.NoError(t, err)
		assert.Len(t, srv.encrypts, 3)

		srv.tamperEncrypt = func(res *kmspb.EncryptResponse, _ int) { tamper(res) }
		_, err = s.Encrypt(t.Context(), "dek-one", dek)
		assert.Error(t, err)
		assert.Len(t, srv.encrypts, 6)

		srv.tamperDecrypt = func(res *kmspb.DecryptResponse, call int) {
			if call < 3 {
				res.PlaintextCrc32C = wrapperspb.Int64(res.PlaintextCrc32C.GetValue() + 1)
			}
		}
		got, err := s.Decrypt(t.Context(), "dek-one", enc)
		require.NoError(t, err)
		assert.Equal(t, dek, got)
		assert.Len(t, srv.decrypts, 3)

		srv.tamperDecrypt = func(res *kmspb.DecryptResponse, _ int) { res.PlaintextCrc32C = nil }
		_, err = s.Decrypt(t.Context(), "dek-one", enc)
		assert.Error(t, err)
		assert.Len(t, srv.decrypts, 6)
	}
}

func TestGCPKMSRejectsBlobsWithoutKeyVersion(t *testing.T) {
	keyPath := getKeyPath("acme-security", "global", "octelium", "octelium-kek")
	srv := &tstKMS{primary: map[string]string{keyPath: keyPath + "/cryptoKeyVersions/1"}}
	s := tstKMSStore(t, srv, keyPath)

	for _, blob := range [][]byte{
		[]byte(keyPath + "/cryptoKeyVersions/1|" + string(dataAAD("dek-one")) + "|" + string(bytes.Repeat([]byte{1}, 32))),
		[]byte("wrapped"),
		append(append([]byte{}, blobMagic[:]...), 2, 0, 0),
	} {
		_, err := s.Decrypt(t.Context(), "dek-one", blob)
		assert.Error(t, err)
	}
	assert.Empty(t, srv.decrypts)
}

func TestGCPKMSBlobBoundaries(t *testing.T) {
	keyVersion := getKeyPath("acme-security", "global", "octelium", "octelium-kek") + "/cryptoKeyVersions/12"
	blob, err := encodeBlob(keyVersion, []byte("wrapped"))
	require.NoError(t, err)
	gotVersion, gotCiphertext, err := decodeBlob(blob)
	require.NoError(t, err)
	assert.Equal(t, keyVersion, gotVersion)
	assert.Equal(t, []byte("wrapped"), gotCiphertext)
	keyName, err := getKeyNameFromVersion(gotVersion)
	require.NoError(t, err)
	assert.Equal(t, getKeyPath("acme-security", "global", "octelium", "octelium-kek"), keyName)

	for _, invalid := range []string{
		"",
		"projects/acme-security/locations/global/keyRings/octelium/cryptoKeys/octelium-kek",
		"projects/acme-security/locations/global/keyRings/octelium/cryptoKeys/octelium-kek/cryptoKeyVersions/",
		"projects/acme-security/locations/global/keyRings/octelium/cryptoKeys/octelium-kek/cryptoKeyVersions/1/x",
		"projects/acme-security/locations/global/keyRings/octelium/cryptoKeys/a/b/cryptoKeyVersions/1",
		"projects//locations/global/keyRings/octelium/cryptoKeys/octelium-kek/cryptoKeyVersions/1",
		"/projects/acme-security/locations/global/keyRings/octelium/cryptoKeys/octelium-kek/cryptoKeyVersions/1",
	} {
		_, err := encodeBlob(invalid, []byte("wrapped"))
		assert.Error(t, err, invalid)
		_, err = getKeyNameFromVersion(invalid)
		assert.Error(t, err, invalid)
	}

	_, err = encodeBlob(keyVersion, nil)
	assert.Error(t, err)
	_, err = encodeBlob(keyVersion, []byte{})
	assert.Error(t, err)

	for i := range len(blob) - len("wrapped") {
		_, _, err := decodeBlob(blob[:i])
		assert.Error(t, err, i)
	}
	_, _, err = decodeBlob(blob[:len(blob)-len("wrapped")])
	assert.Error(t, err)

	badMagic := append([]byte{}, blob...)
	badMagic[0] = 'X'
	_, _, err = decodeBlob(badMagic)
	assert.Error(t, err)

	badVersion := append([]byte{}, blob...)
	badVersion[len(blobMagic)] = blobFormatVersion + 1
	_, _, err = decodeBlob(badVersion)
	assert.Error(t, err)

	badName := append([]byte{}, blob...)
	copy(badName[len(blobMagic)+1+2:], "x")
	_, _, err = decodeBlob(badName)
	assert.Error(t, err)

	longName := keyVersion + strings.Repeat("1", maxLenPrefixedField)
	_, err = encodeBlob(longName, []byte("wrapped"))
	assert.Error(t, err)
}
