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
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func awsKMSRetryer() aws.Retryer {
	return retry.NewStandard(func(o *retry.StandardOptions) {
		o.MaxAttempts = 3
		o.MaxBackoff = 10 * time.Millisecond
	})
}

func awsKMSContext(uid string) map[string]string {
	return map[string]string{"octelium.secretman.kek.awskms": "v1", "uid": uid}
}

func TestAWSKMSProxy(t *testing.T) {
	const keyARN = "arn:aws:kms:us-east-1:123456789012:key/1234abcd-12ab-34cd-56ef-1234567890ab"
	plaintext := bytes.Repeat([]byte{7}, 32)
	var endpoint string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parsed, err := url.Parse(endpoint)
		require.Nil(t, err)
		assert.Equal(t, parsed.Host, r.Host)
		assert.Contains(t, r.Header.Get("Authorization"), "Credential=ASIAUNIT/")
		assert.Equal(t, "unit-session", r.Header.Get("X-Amz-Security-Token"))
		var params struct {
			Context map[string]string `json:"EncryptionContext"`
		}
		require.Nil(t, json.NewDecoder(r.Body).Decode(&params))
		assert.Equal(t, awsKMSContext("dek-one"), params.Context)
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		if r.Header.Get("X-Amz-Target") == "TrentService.Encrypt" {
			json.NewEncoder(w).Encode(map[string]any{"KeyId": keyARN, "CiphertextBlob": []byte("ciphertext")})
		} else {
			json.NewEncoder(w).Encode(map[string]any{"KeyId": keyARN, "Plaintext": plaintext})
		}
	}))
	t.Cleanup(backend.Close)
	fixture := newAWSKMS(backend.URL, backend.Client())
	proxy := httptest.NewServer(fixture)
	t.Cleanup(proxy.Close)
	endpoint = proxy.URL
	client := kms.New(kms.Options{
		Region: "us-east-1", BaseEndpoint: aws.String(proxy.URL), HTTPClient: proxy.Client(),
		Credentials: credentials.NewStaticCredentialsProvider("ASIAUNIT", "unit-secret", "unit-session"),
		Retryer:     awsKMSRetryer(),
	})
	encrypt := func() kms.EncryptOutput {
		ret, err := client.Encrypt(t.Context(), &kms.EncryptInput{
			KeyId: aws.String("alias/test"), Plaintext: plaintext, EncryptionContext: awsKMSContext("dek-one"),
		})
		require.Nil(t, err)
		return *ret
	}
	fixture.SetFailures("ThrottlingException", "KMSInternalException")
	enc := encrypt()
	requests := fixture.Requests()
	require.Len(t, requests, 3)
	assert.Equal(t, "ThrottlingException", requests[0].Error)
	assert.Equal(t, "KMSInternalException", requests[1].Error)
	assert.Equal(t, keyARN, requests[2].KeyARN)
	assert.Equal(t, "us-east-1", requests[2].Region)
	assert.True(t, requests[2].Temporary)
	requests[2].Context["uid"] = "changed"
	assert.Equal(t, "dek-one", fixture.Requests()[2].Context["uid"])
	dec, err := client.Decrypt(t.Context(), &kms.DecryptInput{
		KeyId: aws.String(keyARN), CiphertextBlob: enc.CiphertextBlob, EncryptionContext: awsKMSContext("dek-one"),
	})
	require.Nil(t, err)
	assert.Equal(t, plaintext, dec.Plaintext)
	fixture.SetResponse("empty-ciphertext")
	assert.Empty(t, encrypt().CiphertextBlob)
	fixture.SetResponse("invalid-key-arn")
	assert.Contains(t, aws.ToString(encrypt().KeyId), ":alias/invalid")
	fixture.SetResponse("empty-plaintext")
	dec, err = client.Decrypt(t.Context(), &kms.DecryptInput{
		KeyId: aws.String(keyARN), CiphertextBlob: enc.CiphertextBlob, EncryptionContext: awsKMSContext("dek-one"),
	})
	require.Nil(t, err)
	assert.Empty(t, dec.Plaintext)
	fixture.SetResponse("")
	fixture.SetUnavailable(true)
	_, err = client.Encrypt(t.Context(), &kms.EncryptInput{
		KeyId: aws.String(keyARN), Plaintext: plaintext, EncryptionContext: awsKMSContext("dek-one"),
	})
	require.ErrorContains(t, err, "KMSInternalException")
	fixture.SetUnavailable(false)
	assert.NotEmpty(t, encrypt().CiphertextBlob)
}

func TestAWSKMSRejectsInvalidProjectedToken(t *testing.T) {
	fixture := newAWSKMS("http://unused.example", http.DefaultClient)
	fixture.verifyAssertion = func(context.Context, string) error {
		return errors.New("TokenReview rejected the token")
	}
	params := url.Values{
		"Action": {"AssumeRoleWithWebIdentity"}, "Version": {"2011-06-15"},
		"RoleArn": {"arn:aws:iam::123456789012:role/test"}, "RoleSessionName": {"octelium-secretman-default"},
		"WebIdentityToken": {"private-projected-token"},
	}
	req := httptest.NewRequest(http.MethodPost, "http://fixture/", strings.NewReader(params.Encode()))
	w := httptest.NewRecorder()
	fixture.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "InvalidIdentityToken")
	assert.NotContains(t, w.Body.String(), "private-projected-token")
	assert.Zero(t, fixture.Assumptions())
	require.Len(t, fixture.Requests(), 1)
	assert.Equal(t, "InvalidIdentityToken", fixture.Requests()[0].Error)
}

func awsKMSSDK(t *testing.T, fixture *AWSKMS, region, roleARN, token string) *kms.Client {
	t.Helper()

	for name, value := range map[string]string{
		"AWS_ENDPOINT_URL": fixture.URL, "AWS_ENDPOINT_URL_KMS": fixture.URL, "AWS_ENDPOINT_URL_STS": fixture.URL,
		"AWS_ACCESS_KEY_ID": fixture.defaultCreds.AccessKeyID, "AWS_SECRET_ACCESS_KEY": fixture.defaultCreds.SecretAccessKey,
		"AWS_SESSION_TOKEN": "", "AWS_PROFILE": "", "AWS_ROLE_ARN": "", "AWS_WEB_IDENTITY_TOKEN_FILE": "",
		"AWS_CONFIG_FILE": "/dev/null", "AWS_SHARED_CREDENTIALS_FILE": "/dev/null", "AWS_EC2_METADATA_DISABLED": "true",
	} {
		t.Setenv(name, value)
	}
	cfg, err := config.LoadDefaultConfig(t.Context(), config.WithRegion(region), config.WithRetryer(awsKMSRetryer))
	require.Nil(t, err)
	if roleARN != "" {
		tokenFile := t.TempDir() + "/token"
		require.Nil(t, os.WriteFile(tokenFile, []byte(token), 0600))
		stsClient := sts.NewFromConfig(cfg, func(o *sts.Options) { o.Credentials = aws.AnonymousCredentials{} })
		cfg.Credentials = aws.NewCredentialsCache(stscreds.NewWebIdentityRoleProvider(
			stsClient, roleARN, stscreds.IdentityTokenFile(tokenFile), func(o *stscreds.WebIdentityRoleOptions) {
				o.RoleSessionName = "octelium-secretman-default"
			}))
	}
	return kms.NewFromConfig(cfg)
}

func TestAWSKMSFakecloud(t *testing.T) {
	endpoint := os.Getenv("OCTELIUM_TEST_AWS_KMS_ENDPOINT")
	if endpoint == "" {
		t.Skip("OCTELIUM_TEST_AWS_KMS_ENDPOINT is not set")
	}
	fixture := newAWSKMS(endpoint, &http.Client{Timeout: 15 * time.Second})
	issuer := "https://octelium-e2e-" + utilrand.GetRandomStringCanonical(8) + ".example"
	fixture.seed(t, issuer)
	t.Cleanup(func() { fixture.Reset(t) })
	claims, err := json.Marshal(map[string]any{
		"iss": issuer, "sub": "system:serviceaccount:octelium:octeliumee-secretman",
		"aud": []string{awsKMSAudience}, "exp": time.Now().Add(time.Hour).Unix(),
	})
	require.Nil(t, err)
	token := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." +
		base64.RawURLEncoding.EncodeToString(claims) + "." + base64.RawURLEncoding.EncodeToString([]byte("fixture-signature"))
	fixture.verifyAssertion = func(ctx context.Context, got string) error {
		if got != token {
			return errors.New("Unexpected projected token")
		}
		return ctx.Err()
	}
	proxy := httptest.NewServer(fixture)
	t.Cleanup(proxy.Close)
	fixture.URL = proxy.URL
	client := awsKMSSDK(t, fixture, fixture.Region, fixture.RoleARN, token)
	plaintext := bytes.Repeat([]byte{3}, 32)
	encrypt := func(client *kms.Client, keyID string) *kms.EncryptOutput {
		ret, err := client.Encrypt(t.Context(), &kms.EncryptInput{
			KeyId: aws.String(keyID), Plaintext: plaintext, EncryptionContext: awsKMSContext("dek-one"),
		})
		require.Nil(t, err, "%v", err)
		return ret
	}
	decrypt := func(client *kms.Client, keyID string, blob []byte, uid string) error {
		ret, err := client.Decrypt(t.Context(), &kms.DecryptInput{
			KeyId: aws.String(keyID), CiphertextBlob: blob, EncryptionContext: awsKMSContext(uid),
		})
		if err == nil {
			assert.Equal(t, plaintext, ret.Plaintext)
		}
		return err
	}
	first := encrypt(client, fixture.Alias)
	assert.Equal(t, fixture.KeyARN, aws.ToString(first.KeyId))
	assert.False(t, bytes.Contains(first.CiphertextBlob, plaintext))
	require.Positive(t, fixture.Assumptions())
	require.Nil(t, decrypt(client, fixture.KeyARN, first.CiphertextBlob, "dek-one"))
	require.ErrorContains(t, decrypt(client, fixture.KeyARN, first.CiphertextBlob, "dek-two"), "InvalidCiphertextException")

	nextKey := fixture.CreateKey(t, fixture.Region)
	fixture.UpdateAlias(t, nextKey)
	require.Nil(t, decrypt(client, fixture.KeyARN, first.CiphertextBlob, "dek-one"))
	require.ErrorContains(t, decrypt(client, fixture.Alias, first.CiphertextBlob, "dek-one"), "IncorrectKeyException")
	second := encrypt(client, fixture.Alias)
	assert.Equal(t, nextKey, aws.ToString(second.KeyId))
	fixture.SetEnabled(t, fixture.KeyARN, false)
	require.ErrorContains(t, decrypt(client, fixture.KeyARN, first.CiphertextBlob, "dek-one"), "DisabledException")
	require.Nil(t, decrypt(client, nextKey, second.CiphertextBlob, "dek-one"))

	fixture.SetRoleActions(t, "kms:Encrypt")
	require.ErrorContains(t, decrypt(client, nextKey, second.CiphertextBlob, "dek-one"), "AccessDenied")
	fixture.Reset(t)
	fixture.SetTrustSubject(t, "system:serviceaccount:octelium:other")
	denied := awsKMSSDK(t, fixture, fixture.Region, fixture.RoleARN, token)
	_, err = denied.Encrypt(t.Context(), &kms.EncryptInput{
		KeyId: aws.String(nextKey), Plaintext: plaintext, EncryptionContext: awsKMSContext("dek-one"),
	})
	require.ErrorContains(t, err, "AccessDenied")
	fixture.Reset(t)

	otherRegion := "eu-west-1"
	otherKey := fixture.CreateKey(t, otherRegion)
	other := awsKMSSDK(t, fixture, otherRegion, fixture.RoleARN, token)
	third := encrypt(other, otherKey)
	require.Nil(t, decrypt(other, otherKey, third.CiphertextBlob, "dek-one"))
	require.True(t, slices.ContainsFunc(fixture.Requests(), func(req AWSKMSRequest) bool {
		return req.Operation == "Decrypt" && req.Region == otherRegion && req.KeyARN == otherKey
	}))

	assumptions := fixture.Assumptions()
	defaultClient := awsKMSSDK(t, fixture, fixture.Region, "", token)
	encrypt(defaultClient, fixture.AliasARN)
	assert.Equal(t, assumptions, fixture.Assumptions())
	requests := fixture.Requests()
	assert.False(t, requests[len(requests)-1].Temporary)
	for _, keyID := range []string{strings.Split(nextKey, "key/")[1], nextKey, fixture.Alias, fixture.AliasARN} {
		assert.Equal(t, nextKey, aws.ToString(encrypt(client, keyID).KeyId))
	}
	before := len(fixture.Requests())
	fixture.SetFailures("ThrottlingException", "KMSInternalException")
	encrypt(client, fixture.Alias)
	requests = fixture.Requests()[before:]
	require.Len(t, requests, 3)
	assert.Equal(t, "ThrottlingException", requests[0].Error)
	assert.Equal(t, "KMSInternalException", requests[1].Error)
	assert.Equal(t, http.StatusOK, requests[2].Status)
	t.Logf("Verified KMS and IAM enforcement against %s", endpoint)
}

func TestAWSKMSRejectsUnsupportedRequests(t *testing.T) {
	fixture := newAWSKMS("http://unused.example", http.DefaultClient)
	for _, body := range []string{`{`, `{}`, strings.Repeat("x", 65*1024)} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "http://fixture/", strings.NewReader(body))
		req.Header.Set("X-Amz-Target", "TrentService.CreateKey")
		fixture.ServeHTTP(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code, fmt.Sprintf("body length %d", len(body)))
	}
}
