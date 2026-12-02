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
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/stretchr/testify/require"
)

const awsKMSAudience = "sts.amazonaws.com"

type AWSKMSRequest struct {
	Operation   string
	KeyID       string
	KeyARN      string
	Region      string
	Context     map[string]string
	Temporary   bool
	RoleARN     string
	SessionName string
	Status      int
	Error       string
}

type AWSKMS struct {
	URL      string
	Region   string
	KeyARN   string
	Alias    string
	AliasARN string
	RoleARN  string

	admin        *kms.Client
	backend      string
	c            *http.Client
	issuer       string
	providerARN  string
	roleName     string
	defaultCreds aws.Credentials

	verifyAssertion func(context.Context, string) error
	mu              sync.Mutex
	keys            []string
	requests        []AWSKMSRequest
	assumptions     int
	unavailable     bool
	failures        []string
	response        string
}

func newAWSKMS(backend string, client *http.Client) *AWSKMS {
	return &AWSKMS{
		Region: "us-east-1", backend: backend, c: client,
		admin: kms.New(kms.Options{
			Region: "us-east-1", BaseEndpoint: aws.String(backend), HTTPClient: client,
			Credentials: credentials.NewStaticCredentialsProvider("test", "test", ""),
		}),
	}
}

func (a *AWSKMS) SecretStoreSpec() *enterprisev1.SecretStore_Spec {
	return &enterprisev1.SecretStore_Spec{
		Type: &enterprisev1.SecretStore_Spec_AwsKeyManagementService{
			AwsKeyManagementService: &enterprisev1.SecretStore_Spec_AWSKeyManagementService{
				KeyID: a.Alias, Region: a.Region, RoleARN: a.RoleARN,
			},
		},
	}
}

func (a *AWSKMS) Requests() []AWSKMSRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	ret := slices.Clone(a.requests)
	for i := range ret {
		ret[i].Context = maps.Clone(ret[i].Context)
	}
	return ret
}

func (a *AWSKMS) Assumptions() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.assumptions
}

func (a *AWSKMS) SetUnavailable(unavailable bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.unavailable = unavailable
}

func (a *AWSKMS) SetFailures(codes ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.failures = slices.Clone(codes)
}

func (a *AWSKMS) SetResponse(response string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.response = response
}

func (a *AWSKMS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64*1024))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	req := AWSKMSRequest{}
	if _, credential, ok := strings.Cut(r.Header.Get("Authorization"), "Credential="); ok {
		scope := strings.Split(strings.SplitN(credential, ",", 2)[0], "/")
		if len(scope) == 5 {
			req.Region = scope[2]
			req.Temporary = r.Header.Get("X-Amz-Security-Token") != ""
		}
	}
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.requests = append(a.requests, req)
		if req.Operation == "AssumeRoleWithWebIdentity" && req.Status == http.StatusOK {
			a.assumptions++
		}
	}()

	if target := r.Header.Get("X-Amz-Target"); target != "" {
		req.Operation = strings.TrimPrefix(target, "TrentService.")
		var params struct {
			KeyID   string            `json:"KeyId"`
			Context map[string]string `json:"EncryptionContext"`
		}
		if err := json.Unmarshal(body, &params); err != nil ||
			(target != "TrentService.Encrypt" && target != "TrentService.Decrypt") {
			req.Status = http.StatusBadRequest
			w.WriteHeader(req.Status)
			return
		}
		req.KeyID, req.Context = params.KeyID, params.Context
	} else {
		params, err := url.ParseQuery(string(body))
		req.Operation = params.Get("Action")
		req.RoleARN, req.SessionName = params.Get("RoleArn"), params.Get("RoleSessionName")
		if err != nil || req.Operation != "AssumeRoleWithWebIdentity" || params.Get("Version") != "2011-06-15" ||
			params.Get("WebIdentityToken") == "" || r.Header.Get("Authorization") != "" {
			req.Status = http.StatusBadRequest
			w.WriteHeader(req.Status)
			return
		}
		if a.verifyAssertion != nil {
			if err := a.verifyAssertion(r.Context(), params.Get("WebIdentityToken")); err != nil {
				req.Status, req.Error = http.StatusBadRequest, "InvalidIdentityToken"
				w.Header().Set("Content-Type", "text/xml")
				w.WriteHeader(req.Status)
				io.WriteString(w, `<ErrorResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><Error><Type>Sender</Type><Code>InvalidIdentityToken</Code><Message>Invalid projected service account token</Message></Error><RequestId>e2e</RequestId></ErrorResponse>`)
				return
			}
		}
	}

	if req.Operation == "Encrypt" || req.Operation == "Decrypt" {
		a.mu.Lock()
		failure := ""
		if a.unavailable {
			failure = "KMSInternalException"
		} else if len(a.failures) > 0 {
			failure, a.failures = a.failures[0], a.failures[1:]
		}
		a.mu.Unlock()
		if failure != "" {
			req.Status, req.Error = http.StatusInternalServerError, failure
			if failure == "ThrottlingException" {
				req.Status = http.StatusBadRequest
			}
			w.Header().Set("Content-Type", "application/x-amz-json-1.1")
			w.Header().Set("X-Amzn-ErrorType", failure)
			w.WriteHeader(req.Status)
			json.NewEncoder(w).Encode(map[string]string{"__type": failure, "message": failure})
			return
		}
	}

	upstream, err := http.NewRequestWithContext(r.Context(), r.Method, a.backend+r.URL.RequestURI(), bytes.NewReader(body))
	if err != nil {
		req.Status = http.StatusBadGateway
		w.WriteHeader(req.Status)
		return
	}
	upstream.Header, upstream.Host = r.Header.Clone(), r.Host
	if req.Operation == "AssumeRoleWithWebIdentity" {
		err := v4.NewSigner().SignHTTP(r.Context(), aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"},
			upstream, fmt.Sprintf("%x", sha256.Sum256(body)), "sts", a.Region, time.Now())
		if err != nil {
			req.Status = http.StatusBadGateway
			w.WriteHeader(req.Status)
			return
		}
	}
	resp, err := a.c.Do(upstream)
	if err != nil {
		req.Status = http.StatusBadGateway
		w.WriteHeader(req.Status)
		return
	}
	defer resp.Body.Close()
	result, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		req.Status = http.StatusBadGateway
		w.WriteHeader(req.Status)
		return
	}
	req.Status = resp.StatusCode
	if req.Operation == "Encrypt" || req.Operation == "Decrypt" {
		var fields map[string]json.RawMessage
		if json.Unmarshal(result, &fields) == nil {
			json.Unmarshal(fields["KeyId"], &req.KeyARN)
			json.Unmarshal(fields["__type"], &req.Error)
			a.mu.Lock()
			response := a.response
			a.mu.Unlock()
			if resp.StatusCode == http.StatusOK {
				switch {
				case req.Operation == "Encrypt" && response == "empty-ciphertext":
					fields["CiphertextBlob"] = json.RawMessage(`null`)
				case req.Operation == "Encrypt" && response == "invalid-key-arn":
					fields["KeyId"] = json.RawMessage(`"arn:aws:kms:us-east-1:000000000000:alias/invalid"`)
				case req.Operation == "Decrypt" && response == "empty-plaintext":
					fields["Plaintext"] = json.RawMessage(`null`)
				}
				result, err = json.Marshal(fields)
				if err != nil {
					req.Status = http.StatusInternalServerError
					w.WriteHeader(req.Status)
					return
				}
			}
		}
	}
	for key, values := range resp.Header {
		if !strings.EqualFold(key, "Content-Length") {
			w.Header()[key] = slices.Clone(values)
		}
	}
	w.WriteHeader(req.Status)
	w.Write(result)
}

func (a *AWSKMS) CreateKey(t *testing.T, region string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	res, err := a.admin.CreateKey(ctx, &kms.CreateKeyInput{}, func(o *kms.Options) { o.Region = region })
	require.Nil(t, err)
	keyARN := aws.ToString(res.KeyMetadata.Arn)
	require.NotEmpty(t, keyARN)
	a.mu.Lock()
	a.keys = append(a.keys, keyARN)
	a.mu.Unlock()
	return keyARN
}

func (a *AWSKMS) UpdateAlias(t *testing.T, keyARN string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	_, err := a.admin.UpdateAlias(ctx, &kms.UpdateAliasInput{
		AliasName: aws.String(a.Alias), TargetKeyId: aws.String(keyARN),
	})
	require.Nil(t, err)
}

func (a *AWSKMS) SetEnabled(t *testing.T, keyARN string, enabled bool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	region := strings.Split(keyARN, ":")[3]
	opts := func(o *kms.Options) { o.Region = region }
	var err error
	if enabled {
		_, err = a.admin.EnableKey(ctx, &kms.EnableKeyInput{KeyId: aws.String(keyARN)}, opts)
	} else {
		_, err = a.admin.DisableKey(ctx, &kms.DisableKeyInput{KeyId: aws.String(keyARN)}, opts)
	}
	require.Nil(t, err)
}

func (a *AWSKMS) Reset(t *testing.T) {
	t.Helper()

	a.SetUnavailable(false)
	a.SetFailures()
	a.SetResponse("")
	a.SetRoleActions(t, "kms:Encrypt", "kms:Decrypt")
	a.SetTrustSubject(t, "system:serviceaccount:octelium:octeliumee-secretman")
	a.mu.Lock()
	keys := slices.Clone(a.keys)
	a.mu.Unlock()
	for _, key := range keys {
		a.SetEnabled(t, key, true)
	}
}
