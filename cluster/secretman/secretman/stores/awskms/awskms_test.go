// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package awskms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/kms"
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
				Name:           fmt.Sprintf("test-aws-kms-%s", vutils.GetMyRegionName()),
				IsSystem:       true,
				IsSystemHidden: true,
			},
			Spec: &enterprisev1.SecretStore_Spec{
				Type: &enterprisev1.SecretStore_Spec_AwsKeyManagementService{
					AwsKeyManagementService: &enterprisev1.SecretStore_Spec_AWSKeyManagementService{
						KeyID:   "test-key",
						Region:  "us-east-1",
						RoleARN: "arn:aws:iam::123456789012:role/octelium-secretman",
					},
				},
			},
			Status: &enterprisev1.SecretStore_Status{
				State: enterprisev1.SecretStore_Status_OK,
				Type:  enterprisev1.SecretStore_Status_TYPE_AWS_KMS,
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

	ciphertext, err := store.Encrypt(ctx, uid, val)
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		return
	}
	assert.NotEmpty(t, ciphertext)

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

	_, err = store.Decrypt(ctx, "different-dek-uid", ciphertext)
	assert.NotNil(t, err)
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

func TestAWSRoleSessionNameBoundaries(t *testing.T) {
	for _, value := range []string{"", "---", "us-east-1", "region with spaces / ?", strings.Repeat("a", 200), "地区"} {
		name := roleSessionName(value)
		assert.NotEmpty(t, name)
		assert.LessOrEqual(t, len(name), maxRoleSessionNameLen)
		for _, char := range name {
			assert.True(t, isRoleSessionNameChar(char))
		}
	}
	assert.Equal(t, "octelium-secretman-default", roleSessionName(""))
	assert.NotEqual(t, dataAAD("one"), dataAAD("two"))
	assert.Equal(t, "uid", encryptionContext("uid")["uid"])
}

func TestAWSKMSRequests(t *testing.T) {
	const keyID = "arn:aws:kms:us-east-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab"
	plaintext := bytes.Repeat([]byte{1}, 32)
	ciphertext := []byte("wrapped")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			KeyID             string `json:"KeyId"`
			EncryptionContext map[string]string
			Plaintext         []byte
			CiphertextBlob    []byte
		}
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&req)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		assert.Equal(t, keyID, req.KeyID)
		assert.Equal(t, map[string]string{"octelium.secretman.kek.awskms": "v1", "uid": "dek-one"}, req.EncryptionContext)
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		switch r.Header.Get("X-Amz-Target") {
		case "TrentService.Encrypt":
			assert.Equal(t, plaintext, req.Plaintext)
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"CiphertextBlob": ciphertext, "KeyId": keyID}))
		case "TrentService.Decrypt":
			assert.Equal(t, ciphertext, req.CiphertextBlob)
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"Plaintext": plaintext}))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	s := &store{
		keyID: keyID,
		c: kms.New(kms.Options{
			Region:       "us-east-1",
			Credentials:  credentials.NewStaticCredentialsProvider("test", "test", ""),
			BaseEndpoint: aws.String(srv.URL),
			HTTPClient:   srv.Client(),
		}),
	}
	enc, err := s.Encrypt(t.Context(), "dek-one", plaintext)
	require.NoError(t, err)
	keyARN, wrapped, err := decodeBlob(enc)
	require.NoError(t, err)
	require.Equal(t, keyID, keyARN.String())
	require.Equal(t, ciphertext, wrapped)
	got, err := s.Decrypt(t.Context(), "dek-one", enc)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got)
}

type tstKMSRequest struct {
	target        string
	keyID         string
	authorization string
	securityToken string
}

type tstKMS struct {
	t *testing.T

	mu       sync.Mutex
	aliases  map[string]string
	requests []tstKMSRequest
	sts      []map[string]string
}

func newTstKMS(t *testing.T) (*tstKMS, *httptest.Server) {
	k := &tstKMS{t: t, aliases: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(k.serveHTTP))
	t.Cleanup(srv.Close)
	return k, srv
}

func (k *tstKMS) setAlias(alias, keyARN string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.aliases[alias] = keyARN
}

func (k *tstKMS) getRequests() []tstKMSRequest {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]tstKMSRequest(nil), k.requests...)
}

func (k *tstKMS) getSTSRequests() []map[string]string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]map[string]string(nil), k.sts...)
}

func (k *tstKMS) resolve(keyID string) string {
	if target, ok := k.aliases[keyID]; ok {
		return target
	}
	return keyID
}

func (k *tstKMS) serveHTTP(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if r.Header.Get("X-Amz-Target") == "" {
		if !assert.NoError(k.t, r.ParseForm()) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		assert.Empty(k.t, r.Header.Get("Authorization"))
		k.sts = append(k.sts, map[string]string{
			"Action":           r.PostForm.Get("Action"),
			"RoleArn":          r.PostForm.Get("RoleArn"),
			"RoleSessionName":  r.PostForm.Get("RoleSessionName"),
			"WebIdentityToken": r.PostForm.Get("WebIdentityToken"),
		})
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprint(w, `<AssumeRoleWithWebIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/">
  <AssumeRoleWithWebIdentityResult>
    <Credentials>
      <AccessKeyId>ASIAFEDERATED</AccessKeyId>
      <SecretAccessKey>federated-secret</SecretAccessKey>
      <SessionToken>federated-session</SessionToken>
      <Expiration>2099-01-01T00:00:00Z</Expiration>
    </Credentials>
  </AssumeRoleWithWebIdentityResult>
  <ResponseMetadata><RequestId>request-id</RequestId></ResponseMetadata>
</AssumeRoleWithWebIdentityResponse>`)
		return
	}

	var req struct {
		KeyID             string `json:"KeyId"`
		EncryptionContext map[string]string
		Plaintext         []byte
		CiphertextBlob    []byte
	}
	if !assert.NoError(k.t, json.NewDecoder(r.Body).Decode(&req)) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	target := r.Header.Get("X-Amz-Target")
	k.requests = append(k.requests, tstKMSRequest{
		target:        target,
		keyID:         req.KeyID,
		authorization: r.Header.Get("Authorization"),
		securityToken: r.Header.Get("X-Amz-Security-Token"),
	})
	encCtx, err := json.Marshal(req.EncryptionContext)
	require.NoError(k.t, err)

	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	switch target {
	case "TrentService.Encrypt":
		keyARN := k.resolve(req.KeyID)
		blob, err := json.Marshal([]string{keyARN, string(encCtx), string(req.Plaintext)})
		require.NoError(k.t, err)
		assert.NoError(k.t, json.NewEncoder(w).Encode(map[string]any{"CiphertextBlob": blob, "KeyId": keyARN}))
	case "TrentService.Decrypt":
		var blob []string
		if err := json.Unmarshal(req.CiphertextBlob, &blob); err != nil || len(blob) != 3 || blob[1] != string(encCtx) {
			w.Header().Set("X-Amzn-ErrorType", "InvalidCiphertextException")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"__type":"InvalidCiphertextException"}`)
			return
		}
		if k.resolve(req.KeyID) != blob[0] {
			w.Header().Set("X-Amzn-ErrorType", "IncorrectKeyException")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"__type":"IncorrectKeyException"}`)
			return
		}
		assert.NoError(k.t, json.NewEncoder(w).Encode(map[string]any{"Plaintext": []byte(blob[2]), "KeyId": blob[0]}))
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

func tstKMSClient(srv *httptest.Server, region string) *kms.Client {
	return kms.New(kms.Options{
		Region:       region,
		Credentials:  credentials.NewStaticCredentialsProvider("AKIATEST", "test", ""),
		BaseEndpoint: aws.String(srv.URL),
		HTTPClient:   srv.Client(),
	})
}

func tstLegacyKMSBlob(t *testing.T, keyARN, uid string, plaintext []byte) []byte {
	encCtx, err := json.Marshal(encryptionContext(uid))
	require.NoError(t, err)
	blob, err := json.Marshal([]string{keyARN, string(encCtx), string(plaintext)})
	require.NoError(t, err)
	return blob
}

func TestAWSKMSDecryptsWithTheKeyThatWrapped(t *testing.T) {
	ctx := t.Context()
	const alias = "alias/octelium-kek"
	const firstKeyARN = "arn:aws:kms:us-east-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab"
	const secondKeyARN = "arn:aws:kms:us-east-1:111122223333:key/0987dcba-09fe-87dc-65ba-ab0987654321"
	plaintext := bytes.Repeat([]byte{7}, 32)

	k, srv := newTstKMS(t)
	k.setAlias(alias, firstKeyARN)
	s := &store{keyID: alias, c: tstKMSClient(srv, "us-east-1")}

	first, err := s.Encrypt(ctx, "dek-one", plaintext)
	require.NoError(t, err)
	keyARN, _, err := decodeBlob(first)
	require.NoError(t, err)
	assert.Equal(t, firstKeyARN, keyARN.String())

	k.setAlias(alias, secondKeyARN)

	got, err := s.Decrypt(ctx, "dek-one", first)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got)

	second, err := s.Encrypt(ctx, "dek-one", plaintext)
	require.NoError(t, err)
	keyARN, _, err = decodeBlob(second)
	require.NoError(t, err)
	assert.Equal(t, secondKeyARN, keyARN.String())

	got, err = s.Decrypt(ctx, "dek-one", second)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got)

	_, err = s.Decrypt(ctx, "dek-two", first)
	assert.Error(t, err)

	got, err = s.Decrypt(ctx, "dek-one", tstLegacyKMSBlob(t, secondKeyARN, "dek-one", plaintext))
	require.NoError(t, err)
	assert.Equal(t, plaintext, got)

	var keyIDs []string
	for _, req := range k.getRequests() {
		keyIDs = append(keyIDs, req.target+" "+req.keyID)
		assert.Contains(t, req.authorization, "/us-east-1/kms/aws4_request")
	}
	assert.Equal(t, []string{
		"TrentService.Encrypt " + alias,
		"TrentService.Decrypt " + firstKeyARN,
		"TrentService.Encrypt " + alias,
		"TrentService.Decrypt " + secondKeyARN,
		"TrentService.Decrypt " + firstKeyARN,
		"TrentService.Decrypt " + alias,
	}, keyIDs)
}

func TestAWSKMSDecryptsInTheRegionOfTheKeyThatWrapped(t *testing.T) {
	ctx := t.Context()
	const previousKeyARN = "arn:aws:kms:eu-west-1:111122223333:key/mrk-1234abcd12ab34cd56ef1234567890ab"
	const currentKeyARN = "arn:aws:kms:us-east-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab"
	plaintext := bytes.Repeat([]byte{9}, 32)

	k, srv := newTstKMS(t)
	keyARN, err := arn.Parse(previousKeyARN)
	require.NoError(t, err)
	blob, err := encodeBlob(keyARN, tstLegacyKMSBlob(t, previousKeyARN, "dek-one", plaintext))
	require.NoError(t, err)

	s := &store{keyID: currentKeyARN, c: tstKMSClient(srv, "us-east-1")}
	got, err := s.Decrypt(ctx, "dek-one", blob)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got)

	enc, err := s.Encrypt(ctx, "dek-one", plaintext)
	require.NoError(t, err)
	_, err = s.Decrypt(ctx, "dek-one", enc)
	require.NoError(t, err)

	reqs := k.getRequests()
	require.Len(t, reqs, 3)
	assert.Equal(t, previousKeyARN, reqs[0].keyID)
	assert.Contains(t, reqs[0].authorization, "/eu-west-1/kms/aws4_request")
	assert.Equal(t, currentKeyARN, reqs[1].keyID)
	assert.Contains(t, reqs[1].authorization, "/us-east-1/kms/aws4_request")
	assert.Equal(t, currentKeyARN, reqs[2].keyID)
	assert.Contains(t, reqs[2].authorization, "/us-east-1/kms/aws4_request")
}

func tstIsolateAWSEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAAMBIENT")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "ambient-secret")
}

func TestAWSKMSAssumesRoleWithProjectedToken(t *testing.T) {
	ctx := t.Context()
	tstIsolateAWSEnv(t)
	const roleARN = "arn:aws:iam::111122223333:role/octelium-secretman"
	const keyARN = "arn:aws:kms:us-east-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab"

	assert.Equal(t, "/var/run/secrets/octelium/aws/token", webIdentityTokenFile)

	tokenFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenFile, []byte("projected-token"), 0600))

	k, srv := newTstKMS(t)
	cfg, err := newConfig(ctx, &enterprisev1.SecretStore_Spec_AWSKeyManagementService{
		KeyID:   keyARN,
		Region:  "us-east-1",
		RoleARN: roleARN,
	}, tokenFile, config.WithBaseEndpoint(srv.URL), config.WithHTTPClient(srv.Client()))
	require.NoError(t, err)

	s := &store{keyID: keyARN, c: kms.NewFromConfig(cfg)}
	plaintext := bytes.Repeat([]byte{3}, 32)
	enc, err := s.Encrypt(ctx, "dek-one", plaintext)
	require.NoError(t, err)
	got, err := s.Decrypt(ctx, "dek-one", enc)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got)

	assert.Equal(t, []map[string]string{{
		"Action":           "AssumeRoleWithWebIdentity",
		"RoleArn":          roleARN,
		"RoleSessionName":  roleSessionName(vutils.GetMyRegionName()),
		"WebIdentityToken": "projected-token",
	}}, k.getSTSRequests())

	reqs := k.getRequests()
	require.Len(t, reqs, 2)
	for _, req := range reqs {
		assert.Contains(t, req.authorization, "Credential=ASIAFEDERATED/")
		assert.Equal(t, "federated-session", req.securityToken)
	}
}

func TestAWSKMSUsesDefaultCredentialsWithoutRoleARN(t *testing.T) {
	ctx := t.Context()
	tstIsolateAWSEnv(t)
	const keyARN = "arn:aws:kms:us-east-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab"

	k, srv := newTstKMS(t)
	cfg, err := newConfig(ctx, &enterprisev1.SecretStore_Spec_AWSKeyManagementService{
		KeyID:  keyARN,
		Region: "us-east-1",
	}, filepath.Join(t.TempDir(), "missing"), config.WithBaseEndpoint(srv.URL), config.WithHTTPClient(srv.Client()))
	require.NoError(t, err)

	s := &store{keyID: keyARN, c: kms.NewFromConfig(cfg)}
	_, err = s.Encrypt(ctx, "dek-one", bytes.Repeat([]byte{3}, 32))
	require.NoError(t, err)

	assert.Empty(t, k.getSTSRequests())
	reqs := k.getRequests()
	require.Len(t, reqs, 1)
	assert.Contains(t, reqs[0].authorization, "Credential=AKIAAMBIENT/")
}

func TestAWSKMSRejectsInvalidRegion(t *testing.T) {
	tstIsolateAWSEnv(t)
	for _, region := range []string{"", "US-EAST-1", "us-east-1.example.com", "us-east-1/", "us east 1", "kms.us-east-1"} {
		_, err := newConfig(t.Context(), &enterprisev1.SecretStore_Spec_AWSKeyManagementService{
			KeyID:  "alias/octelium",
			Region: region,
		}, webIdentityTokenFile)
		assert.Error(t, err, region)
	}
	for _, region := range []string{"us-east-1", "us-gov-west-1", "cn-north-1", "ap-southeast-5", "eusc-de-east-1"} {
		_, err := newConfig(t.Context(), &enterprisev1.SecretStore_Spec_AWSKeyManagementService{
			KeyID:  "alias/octelium",
			Region: region,
		}, webIdentityTokenFile)
		assert.NoError(t, err, region)
	}
}

func TestAWSKMSBlobBoundaries(t *testing.T) {
	keyARN, err := parseKeyARN("arn:aws-us-gov:kms:us-gov-west-1:111122223333:key/mrk-1234abcd12ab34cd56ef1234567890ab")
	require.NoError(t, err)

	blob, err := encodeBlob(keyARN, []byte("ciphertext"))
	require.NoError(t, err)
	got, ciphertext, err := decodeBlob(blob)
	require.NoError(t, err)
	assert.Equal(t, keyARN, got)
	assert.Equal(t, []byte("ciphertext"), ciphertext)

	_, err = encodeBlob(keyARN, nil)
	assert.Error(t, err)

	for _, length := range []int{0, 1, 4, 5, 6, 7, len(blob) - len("ciphertext")} {
		_, _, err = decodeBlob(blob[:length])
		assert.Error(t, err, length)
	}

	invalid := bytes.Clone(blob)
	invalid[0] = 'X'
	_, _, err = decodeBlob(invalid)
	assert.Error(t, err)

	invalid = bytes.Clone(blob)
	invalid[4] = 2
	_, _, err = decodeBlob(invalid)
	assert.Error(t, err)

	for _, value := range []string{
		"",
		"1234abcd-12ab-34cd-56ef-1234567890ab",
		"alias/octelium",
		"arn:aws:kms:us-east-1:111122223333:alias/octelium",
		"arn:aws:iam::111122223333:role/octelium",
		"arn:aws:kms::111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab",
		"arn:aws:kms:us-east-1::key/1234abcd-12ab-34cd-56ef-1234567890ab",
		"arn:aws:kms:us-east-1:111122223333:key/",
		"arn:aws:kms:attacker.example.com/x:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab",
	} {
		_, err := parseKeyARN(value)
		assert.Error(t, err, value)

		invalid, err := appendLenPrefixed(append(blobMagic[:], blobFormatVersion), []byte(value))
		require.NoError(t, err)
		_, _, err = decodeBlob(append(invalid, []byte("ciphertext")...))
		assert.Error(t, err, value)
	}
}
