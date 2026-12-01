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
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"os"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/octelium/octelium-ee/cluster/secretman/secretman/stores"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
)

const (
	testKeySize = 32

	maxRoleSessionNameLen = 64

	webIdentityTokenFile = "/var/run/secrets/octelium/aws/token"

	blobFormatVersion byte = 1

	maxLenPrefixedField = 1<<16 - 1
)

var awsTestKey = sha256.Sum256([]byte("octelium-awskms-test-key-v1"))

var blobMagic = [4]byte{'O', 'A', 'W', 'S'}

var regionRegex = regexp.MustCompile(`^[a-z]+(-[a-z]+)+-[0-9]+$`)

type store struct {
	uid string

	c     *kms.Client
	keyID string

	testKey []byte
}

var _ stores.Store = (*store)(nil)

func NewStore(ctx context.Context, opts *stores.StoreOpts) (*store, error) {
	if opts == nil {
		return nil, errors.Errorf("Nil StoreOpts")
	}
	if opts.SecretStore == nil {
		return nil, errors.Errorf("Nil SecretStore")
	}
	if opts.SecretStore.Metadata == nil {
		return nil, errors.Errorf("Nil SecretStore metadata")
	}
	if opts.SecretStore.Metadata.Uid == "" {
		return nil, errors.Errorf("Empty SecretStore uid")
	}
	if opts.SecretStore.Spec == nil {
		return nil, errors.Errorf("Nil SecretStore spec")
	}

	spec := opts.SecretStore.Spec.GetAwsKeyManagementService()
	if spec == nil {
		return nil, errors.Errorf("Not an AWS KMS store type")
	}

	ret := &store{
		uid:   opts.SecretStore.Metadata.Uid,
		keyID: spec.KeyID,
	}

	if ldflags.IsTest() {
		testKey, err := getTestKey()
		if err != nil {
			return nil, err
		}

		ret.testKey = testKey

		return ret, nil
	}

	if spec.KeyID == "" {
		return nil, errors.Errorf("Empty AWS KMS keyID")
	}

	cfg, err := newConfig(ctx, spec, webIdentityTokenFile)
	if err != nil {
		return nil, err
	}

	ret.c = kms.NewFromConfig(cfg)

	return ret, nil
}

func newConfig(
	ctx context.Context,
	spec *enterprisev1.SecretStore_Spec_AWSKeyManagementService,
	tokenFile string,
	optFns ...func(*config.LoadOptions) error,
) (aws.Config, error) {
	if !regionRegex.MatchString(spec.Region) {
		return aws.Config{}, errors.Errorf("Invalid AWS KMS region: %q", spec.Region)
	}

	cfg, err := config.LoadDefaultConfig(
		ctx,
		append([]func(*config.LoadOptions) error{config.WithRegion(spec.Region)}, optFns...)...,
	)
	if err != nil {
		return aws.Config{}, err
	}

	if spec.RoleARN == "" {
		return cfg, nil
	}

	stsClient := sts.NewFromConfig(
		cfg,
		func(o *sts.Options) {
			o.Credentials = aws.AnonymousCredentials{}
		},
	)

	cfg.Credentials = aws.NewCredentialsCache(stscreds.NewWebIdentityRoleProvider(
		stsClient,
		spec.RoleARN,
		stscreds.IdentityTokenFile(tokenFile),
		func(o *stscreds.WebIdentityRoleOptions) {
			o.RoleSessionName = roleSessionName(vutils.GetMyRegionName())
		},
	))

	return cfg, nil
}

func getTestKey() ([]byte, error) {
	if val := strings.TrimSpace(os.Getenv("OCTELIUM_TEST_SS_SECRET")); val != "" {
		valBytes, err := base64.StdEncoding.DecodeString(val)
		if err != nil {
			return nil, err
		}
		if len(valBytes) != testKeySize {
			return nil, errors.Errorf(
				"Invalid OCTELIUM_TEST_SS_SECRET length: got %d, want %d",
				len(valBytes),
				testKeySize,
			)
		}

		return append([]byte(nil), valBytes...), nil
	}

	return append([]byte(nil), awsTestKey[:]...), nil
}

func (s *store) Encrypt(ctx context.Context, uid string, plaintext []byte) ([]byte, error) {
	if uid == "" {
		return nil, errors.Errorf("Empty uid")
	}
	if len(plaintext) == 0 {
		return nil, errors.Errorf("Empty plaintext")
	}

	if s.testKey != nil {
		return gcmSeal(s.testKey, plaintext, dataAAD(uid))
	}

	if s.c == nil {
		return nil, errors.Errorf("AWS KMS client is not initialized")
	}
	if s.keyID == "" {
		return nil, errors.Errorf("Empty AWS KMS keyID")
	}

	res, err := s.c.Encrypt(ctx, &kms.EncryptInput{
		KeyId:             aws.String(s.keyID),
		Plaintext:         plaintext,
		EncryptionContext: encryptionContext(uid),
	})
	if err != nil {
		return nil, errors.Wrapf(
			err,
			"Could not encrypt with AWS KMS key %q",
			s.keyID,
		)
	}
	if len(res.CiphertextBlob) == 0 {
		return nil, errors.Errorf("AWS KMS returned empty ciphertext")
	}

	keyARN, err := parseKeyARN(aws.ToString(res.KeyId))
	if err != nil {
		return nil, errors.Wrap(err, "AWS KMS returned an invalid key ARN")
	}

	return encodeBlob(keyARN, res.CiphertextBlob)
}

func (s *store) Decrypt(ctx context.Context, uid string, ciphertext []byte) ([]byte, error) {
	if uid == "" {
		return nil, errors.Errorf("Empty uid")
	}
	if len(ciphertext) == 0 {
		return nil, errors.Errorf("Empty ciphertext")
	}

	if s.testKey != nil {
		return gcmOpen(s.testKey, ciphertext, dataAAD(uid))
	}

	if s.c == nil {
		return nil, errors.Errorf("AWS KMS client is not initialized")
	}
	if s.keyID == "" {
		return nil, errors.Errorf("Empty AWS KMS keyID")
	}

	keyID := s.keyID
	region := ""
	if keyARN, blob, err := decodeBlob(ciphertext); err == nil {
		keyID = keyARN.String()
		region = keyARN.Region
		ciphertext = blob
	}

	res, err := s.c.Decrypt(ctx, &kms.DecryptInput{
		KeyId:             aws.String(keyID),
		CiphertextBlob:    ciphertext,
		EncryptionContext: encryptionContext(uid),
	}, func(o *kms.Options) {
		if region != "" {
			o.Region = region
		}
	})
	if err != nil {
		return nil, errors.Wrapf(
			err,
			"Could not decrypt with AWS KMS key %q",
			keyID,
		)
	}
	if len(res.Plaintext) == 0 {
		return nil, errors.Errorf("AWS KMS returned empty plaintext")
	}

	return res.Plaintext, nil
}

func (s *store) UID() string {
	if s == nil {
		return ""
	}

	return s.uid
}

func (s *store) Close() error {
	return nil
}

func (s *store) Initialize(ctx context.Context) error {
	if s == nil {
		return errors.Errorf("Nil AWS KMS store")
	}
	if s.uid == "" {
		return errors.Errorf("Empty SecretStore uid")
	}
	if s.keyID == "" && s.testKey == nil {
		return errors.Errorf("Empty AWS KMS keyID")
	}

	if s.testKey != nil {
		if len(s.testKey) != testKeySize {
			return errors.Errorf(
				"Invalid test key length: got %d, want %d",
				len(s.testKey),
				testKeySize,
			)
		}
	} else if s.c == nil {
		return errors.Errorf("AWS KMS client is not initialized")
	}

	return s.selfTest(ctx)
}

func (s *store) selfTest(ctx context.Context) error {
	plaintext, err := utilrand.GetRandomBytes(testKeySize)
	if err != nil {
		return err
	}
	defer zero(plaintext)

	ciphertext, err := s.Encrypt(ctx, "self-test", plaintext)
	if err != nil {
		return errors.Wrap(err, "AWS KMS store self-test encryption failed")
	}

	out, err := s.Decrypt(ctx, "self-test", ciphertext)
	if err != nil {
		return errors.Wrap(err, "AWS KMS store self-test decryption failed")
	}
	defer zero(out)

	if !bytes.Equal(out, plaintext) {
		return errors.Errorf("AWS KMS store self-test failed")
	}

	return nil
}

func encryptionContext(uid string) map[string]string {
	return map[string]string{
		"octelium.secretman.kek.awskms": "v1",
		"uid":                           uid,
	}
}

func dataAAD(uid string) []byte {
	return []byte("octelium.secretman.kek.awskms.v1\x00uid=" + uid)
}

func parseKeyARN(v string) (arn.ARN, error) {
	ret, err := arn.Parse(v)
	if err != nil {
		return arn.ARN{}, err
	}

	if ret.Service != "kms" || !regionRegex.MatchString(ret.Region) || ret.AccountID == "" ||
		!strings.HasPrefix(ret.Resource, "key/") || ret.Resource == "key/" {
		return arn.ARN{}, errors.Errorf("Invalid AWS KMS key ARN: %q", v)
	}

	return ret, nil
}

func encodeBlob(keyARN arn.ARN, ciphertext []byte) ([]byte, error) {
	if len(ciphertext) == 0 {
		return nil, errors.Errorf("Empty AWS KMS ciphertext")
	}

	keyARNBytes := []byte(keyARN.String())

	out := make([]byte, 0, len(blobMagic)+1+2+len(keyARNBytes)+len(ciphertext))
	out = append(out, blobMagic[:]...)
	out = append(out, blobFormatVersion)

	out, err := appendLenPrefixed(out, keyARNBytes)
	if err != nil {
		return nil, err
	}

	out = append(out, ciphertext...)

	return out, nil
}

func decodeBlob(blob []byte) (arn.ARN, []byte, error) {
	if len(blob) < len(blobMagic)+1 {
		return arn.ARN{}, nil, errors.Errorf("KEK blob is too short")
	}
	if !bytes.Equal(blob[:len(blobMagic)], blobMagic[:]) {
		return arn.ARN{}, nil, errors.Errorf("Invalid KEK blob magic")
	}

	buf := blob[len(blobMagic):]

	if buf[0] != blobFormatVersion {
		return arn.ARN{}, nil, errors.Errorf("Unsupported KEK blob format version: %d", buf[0])
	}
	buf = buf[1:]

	keyARNBytes, buf, err := readLenPrefixed(buf)
	if err != nil {
		return arn.ARN{}, nil, err
	}

	keyARN, err := parseKeyARN(string(keyARNBytes))
	if err != nil {
		return arn.ARN{}, nil, err
	}

	if len(buf) == 0 {
		return arn.ARN{}, nil, errors.Errorf("KEK blob has an empty ciphertext")
	}

	return keyARN, buf, nil
}

func appendLenPrefixed(dst, b []byte) ([]byte, error) {
	if len(b) > maxLenPrefixedField {
		return nil, errors.Errorf("KEK blob field is too large: %d", len(b))
	}

	var l [2]byte
	binary.BigEndian.PutUint16(l[:], uint16(len(b)))
	dst = append(dst, l[:]...)
	dst = append(dst, b...)

	return dst, nil
}

func readLenPrefixed(buf []byte) ([]byte, []byte, error) {
	if len(buf) < 2 {
		return nil, nil, errors.Errorf("KEK blob has a truncated length prefix")
	}

	n := int(binary.BigEndian.Uint16(buf[:2]))
	buf = buf[2:]

	if len(buf) < n {
		return nil, nil, errors.Errorf("KEK blob has a truncated field")
	}

	return buf[:n], buf[n:], nil
}

func roleSessionName(region string) string {
	const prefix = "octelium-secretman-"

	var b strings.Builder
	b.Grow(len(prefix) + len(region))
	b.WriteString(prefix)

	for _, r := range region {
		if isRoleSessionNameChar(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}

	ret := strings.TrimRight(b.String(), "-")
	if ret == strings.TrimSuffix(prefix, "-") {
		ret = prefix + "default"
	}

	if len(ret) > maxRoleSessionNameLen {
		ret = ret[:maxRoleSessionNameLen]
	}

	return ret
}

func isRoleSessionNameChar(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z':
		return true
	case r >= 'A' && r <= 'Z':
		return true
	case r >= '0' && r <= '9':
		return true
	}

	switch r {
	case '_', '+', '=', ',', '.', '@', '-':
		return true
	default:
		return false
	}
}

func gcmSeal(key, plaintext, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}

	aesgcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	nonce, err := utilrand.GetRandomBytes(aesgcm.NonceSize())
	if err != nil {
		return nil, err
	}

	return aesgcm.Seal(nonce, nonce, plaintext, aad), nil
}

func gcmOpen(key, blob, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}

	aesgcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	nonceSize := aesgcm.NonceSize()
	if len(blob) < nonceSize+aesgcm.Overhead() {
		return nil, errors.Errorf("Invalid AES-GCM blob length")
	}

	nonce, ciphertext := blob[:nonceSize], blob[nonceSize:]

	return aesgcm.Open(nil, nonce, ciphertext, aad)
}

func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
