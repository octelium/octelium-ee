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
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/require"
)

func (a *AWSKMS) iam(ctx context.Context, action string, params url.Values, out any) error {
	if params == nil {
		params = url.Values{}
	}
	params.Set("Action", action)
	params.Set("Version", "2010-05-08")
	body := params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.backend, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := v4.NewSigner().SignHTTP(ctx, aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"},
		req, fmt.Sprintf("%x", sha256.Sum256([]byte(body))), "iam", a.Region, time.Now()); err != nil {
		return err
	}
	res, err := a.c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.Errorf("IAM %s returned %d", action, res.StatusCode)
	}
	if out != nil {
		return xml.NewDecoder(io.LimitReader(res.Body, 64*1024)).Decode(out)
	}
	return nil
}

func (a *AWSKMS) seed(t *testing.T, issuer string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	a.KeyARN = a.CreateKey(t, a.Region)
	keyARN, err := arn.Parse(a.KeyARN)
	require.Nil(t, err)
	name := "octelium-e2e-" + utilrand.GetRandomStringCanonical(8)
	a.Alias = "alias/" + name
	a.AliasARN = fmt.Sprintf("arn:%s:kms:%s:%s:%s", keyARN.Partition, a.Region, keyARN.AccountID, a.Alias)
	_, err = a.admin.CreateAlias(ctx, &kms.CreateAliasInput{
		AliasName: aws.String(a.Alias), TargetKeyId: aws.String(a.KeyARN),
	})
	require.Nil(t, err)
	a.issuer, a.roleName = issuer, name
	var provider struct {
		ARN string `xml:"CreateOpenIDConnectProviderResult>OpenIDConnectProviderArn"`
	}
	require.Nil(t, a.iam(ctx, "CreateOpenIDConnectProvider", url.Values{
		"Url": {issuer}, "ClientIDList.member.1": {awsKMSAudience},
		"ThumbprintList.member.1": {strings.Repeat("0", 40)},
	}, &provider))
	a.providerARN = provider.ARN
	require.NotEmpty(t, a.providerARN)
	var role struct {
		ARN string `xml:"CreateRoleResult>Role>Arn"`
	}
	require.Nil(t, a.iam(ctx, "CreateRole", url.Values{
		"RoleName":                 {a.roleName},
		"AssumeRolePolicyDocument": {a.trustPolicy(t, "system:serviceaccount:octelium:octeliumee-secretman")},
	}, &role))
	a.RoleARN = role.ARN
	require.NotEmpty(t, a.RoleARN)
	a.SetRoleActions(t, "kms:Encrypt", "kms:Decrypt")

	userName := name + "-default"
	require.Nil(t, a.iam(ctx, "CreateUser", url.Values{"UserName": {userName}}, nil))
	require.Nil(t, a.iam(ctx, "PutUserPolicy", url.Values{
		"UserName": {userName}, "PolicyName": {"kms"},
		"PolicyDocument": {a.keyPolicy(t, "kms:Encrypt", "kms:Decrypt")},
	}, nil))
	var accessKey struct {
		Key struct {
			ID     string `xml:"AccessKeyId"`
			Secret string `xml:"SecretAccessKey"`
		} `xml:"CreateAccessKeyResult>AccessKey"`
	}
	require.Nil(t, a.iam(ctx, "CreateAccessKey", url.Values{"UserName": {userName}}, &accessKey))
	require.NotEmpty(t, accessKey.Key.ID)
	require.NotEmpty(t, accessKey.Key.Secret)
	a.defaultCreds = aws.Credentials{AccessKeyID: accessKey.Key.ID, SecretAccessKey: accessKey.Key.Secret}
}

func (a *AWSKMS) trustPolicy(t *testing.T, subject string) string {
	t.Helper()

	prefix := strings.TrimSuffix(strings.TrimPrefix(a.issuer, "https://"), "/")
	doc, err := json.Marshal(map[string]any{
		"Version": "2012-10-17", "Statement": []map[string]any{{
			"Effect": "Allow", "Action": "sts:AssumeRoleWithWebIdentity",
			"Principal": map[string]string{"Federated": a.providerARN},
			"Condition": map[string]any{"StringEquals": map[string]string{
				prefix + ":sub": subject, prefix + ":aud": awsKMSAudience,
			}},
		}},
	})
	require.Nil(t, err)
	return string(doc)
}

func (a *AWSKMS) keyPolicy(t *testing.T, actions ...string) string {
	t.Helper()

	keyARN, err := arn.Parse(a.KeyARN)
	require.Nil(t, err)
	doc, err := json.Marshal(map[string]any{
		"Version": "2012-10-17", "Statement": []map[string]any{{
			"Effect": "Allow", "Action": actions,
			"Resource": fmt.Sprintf("arn:%s:kms:*:%s:key/*", keyARN.Partition, keyARN.AccountID),
		}},
	})
	require.Nil(t, err)
	return string(doc)
}

func (a *AWSKMS) SetRoleActions(t *testing.T, actions ...string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	require.Nil(t, a.iam(ctx, "PutRolePolicy", url.Values{
		"RoleName": {a.roleName}, "PolicyName": {"kms"}, "PolicyDocument": {a.keyPolicy(t, actions...)},
	}, nil))
}

func (a *AWSKMS) SetTrustSubject(t *testing.T, subject string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	require.Nil(t, a.iam(ctx, "UpdateAssumeRolePolicy", url.Values{
		"RoleName": {a.roleName}, "PolicyDocument": {a.trustPolicy(t, subject)},
	}, nil))
}
