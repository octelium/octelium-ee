// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pkg/errors"
)

const (
	hmacSecretPrefix  = "whsec_"
	publicKeyPrefix   = "whpk_"
	minHMACSecretSize = 24
	maxHMACSecretSize = 64
)

type jwk struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Kid string `json:"kid"`
	Use string `json:"use"`
}

type jwks struct {
	Keys []*jwk `json:"keys"`
}

func getV2aDigest(endpointID, msgID string, timestamp int64, body []byte) []byte {
	h := sha256.New()
	fmt.Fprintf(h, "%s.%s.%d.", endpointID, msgID, timestamp)
	h.Write(body)
	return h.Sum(nil)
}

func signV2a(key ed25519.PrivateKey, endpointID, msgID string, timestamp int64, body []byte) string {
	return "v2a," + base64.StdEncoding.EncodeToString(
		ed25519.Sign(key, getV2aDigest(endpointID, msgID, timestamp, body)))
}

func signV1(secret []byte, msgID string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	fmt.Fprintf(mac, "%s.%d.", msgID, timestamp)
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func parseHMACSecret(arg string) ([]byte, error) {
	encoded, ok := strings.CutPrefix(strings.TrimSpace(arg), hmacSecretPrefix)
	if !ok {
		return nil, errors.Errorf("The HMAC secret must start with %s", hmacSecretPrefix)
	}

	ret, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errors.Errorf("The HMAC secret is not valid base64")
	}

	if len(ret) < minHMACSecretSize || len(ret) > maxHMACSecretSize {
		return nil, errors.Errorf("The HMAC secret must be %d to %d bytes", minHMACSecretSize, maxHMACSecretSize)
	}

	return ret, nil
}

func formatPublicKey(key ed25519.PublicKey) string {
	return publicKeyPrefix + base64.StdEncoding.EncodeToString(key)
}

func getKID(key ed25519.PublicKey) string {
	thumbprint, _ := json.Marshal(struct {
		Crv string `json:"crv"`
		Kty string `json:"kty"`
		X   string `json:"x"`
	}{
		Crv: "Ed25519",
		Kty: "OKP",
		X:   base64.RawURLEncoding.EncodeToString(key),
	})

	sum := sha256.Sum256(thumbprint)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func getJWK(key ed25519.PublicKey) *jwk {
	return &jwk{
		Kty: "OKP",
		Crv: "Ed25519",
		X:   base64.RawURLEncoding.EncodeToString(key),
		Kid: getKID(key),
		Use: "sig",
	}
}
