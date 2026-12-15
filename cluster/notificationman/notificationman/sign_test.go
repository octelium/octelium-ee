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
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	tstVectorSeed       = "230cad7f3ce1bdbace6a3aef530fc5c750d40cccf942a1908af7c3354f05f8e6"
	tstVectorPublicKey  = "12764821a05031aa30f8b06c796e6dd153e76646ccfc93bd7b7bef0b64b29431"
	tstVectorX          = "EnZIIaBQMaow-LBseW5t0VPnZkbM_JO9e3vvC2SylDE"
	tstVectorKID        = "drTV5yrWLj4DAwaPIXxSFeWJigGqkjzRzJHbH5j7wdw"
	tstVectorEndpointID = "ep_8d0f2c4e-6a1b-4c3d-9e7f-5a2b1c0d9e8f"
	tstVectorMsgID      = "msg_0193f6a2-8000-7000-8000-000000000001"
	tstVectorTimestamp  = 1797292800
	tstVectorDigest     = "503da7ad5d4c0b33961ddc267a6c786fbc36ded66deb1978fbf32b6e009182d1"
	tstVectorV2a        = "v2a,83PND354JzI+hmOdXX3nMERwIxPBFwzW6UDWInwajnpwurJ+PSmCUQUbXy1K6yNpaUpGdJDlovowow0hKwq+Cw=="
	tstVectorHMAC       = "whsec_w3AnqASr9XOkTZGVmn5QSTIya75lyKQ/zIceR/kLhjo="
	tstVectorV1         = "v1,DubIlt82ZFVtf9bE830XB7VbQwlfxABMlKS4f25TS44="
	tstVectorBody       = `{"specversion":"1.0","id":"0193f6a2-8000-7000-8000-000000000002","source":"https://example.com","type":"com.octelium.enterprise.v1.Notification.test","subject":"enterprise/v1/Notification/ops-webhook","time":"2026-12-15T00:00:00Z","datacontenttype":"application/json","data":{"notificationRef":{"apiVersion":"enterprise/v1","kind":"Notification","uid":"8d0f2c4e-6a1b-4c3d-9e7f-5a2b1c0d9e8f","name":"ops-webhook"}}}`
)

func getTestVectorKey(t *testing.T) ed25519.PrivateKey {
	seed, err := hex.DecodeString(tstVectorSeed)
	require.Nil(t, err)

	sum := sha256.Sum256([]byte("octelium-notification-test-vector-seed-v1"))
	require.Equal(t, sum[:], seed)

	return ed25519.NewKeyFromSeed(seed)
}

func getTestVectorBody(t *testing.T) []byte {
	n := &enterprisev1.Notification{
		Metadata: &metav1.Metadata{
			Uid:  "8d0f2c4e-6a1b-4c3d-9e7f-5a2b1c0d9e8f",
			Name: "ops-webhook",
		},
	}

	info := newSystemEventInfo(n, "test", time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	info.id = "0193f6a2-8000-7000-8000-000000000002"

	body, err := getTestPayload(info, getSource("example.com"), n)
	require.Nil(t, err)

	return body
}

func TestTestVectorBody(t *testing.T) {
	body := getTestVectorBody(t)
	assert.Equal(t, tstVectorBody, string(body))
	assert.Len(t, body, 414)
}

func TestSignV2aVector(t *testing.T) {
	key := getTestVectorKey(t)
	body := getTestVectorBody(t)

	pub := key.Public().(ed25519.PublicKey)
	assert.Equal(t, tstVectorPublicKey, hex.EncodeToString(pub))

	assert.Equal(t, tstVectorDigest,
		hex.EncodeToString(getV2aDigest(tstVectorEndpointID, tstVectorMsgID, tstVectorTimestamp, body)))

	assert.Equal(t, tstVectorV2a, signV2a(key, tstVectorEndpointID, tstVectorMsgID, tstVectorTimestamp, body))

	k := getJWK(pub)
	assert.Equal(t, "OKP", k.Kty)
	assert.Equal(t, "Ed25519", k.Crv)
	assert.Equal(t, tstVectorX, k.X)
	assert.Equal(t, tstVectorKID, k.Kid)
	assert.Equal(t, "sig", k.Use)
}

func TestSignV1Vector(t *testing.T) {
	secret, err := parseHMACSecret(tstVectorHMAC)
	require.Nil(t, err)

	sum := sha256.Sum256([]byte("octelium-notification-hmac-test-secret-v1"))
	assert.Equal(t, sum[:], secret)

	assert.Equal(t, tstVectorV1, signV1(secret, tstVectorMsgID, tstVectorTimestamp, getTestVectorBody(t)))
}

func TestSignStandardWebhooks(t *testing.T) {
	key := getTestVectorKey(t)
	pub := key.Public().(ed25519.PublicKey)
	body := getTestVectorBody(t)

	libPublicKey, err := standardwebhooks.FormatAsymmetricPublicKey(pub)
	require.Nil(t, err)
	assert.Equal(t, libPublicKey, formatPublicKey(pub))

	now := time.Now()

	otherKey := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))

	headers := http.Header{}
	headers.Set("webhook-id", tstVectorMsgID)
	headers.Set("webhook-timestamp", strconv.FormatInt(now.Unix(), 10))
	headers.Set("webhook-signature", strings.Join([]string{
		signV2a(otherKey, tstVectorEndpointID, tstVectorMsgID, now.Unix(), body),
		signV2a(key, tstVectorEndpointID, tstVectorMsgID, now.Unix(), body),
	}, " "))

	wh, err := standardwebhooks.NewWebhookAsymmetric(tstVectorEndpointID, []string{formatPublicKey(pub)})
	require.Nil(t, err)
	assert.Nil(t, wh.Verify(body, headers))

	whOther, err := standardwebhooks.NewWebhookAsymmetric("ep_other", []string{formatPublicKey(pub)})
	require.Nil(t, err)
	assert.NotNil(t, whOther.Verify(body, headers))

	assert.NotNil(t, wh.Verify(append([]byte{' '}, body...), headers))

	secret, err := parseHMACSecret(tstVectorHMAC)
	require.Nil(t, err)

	headers.Set("webhook-signature", signV1(secret, tstVectorMsgID, now.Unix(), body))

	whHMAC, err := standardwebhooks.NewWebhook(tstVectorHMAC)
	require.Nil(t, err)
	assert.Nil(t, whHMAC.Verify(body, headers))
}

func TestParseHMACSecret(t *testing.T) {
	_, err := parseHMACSecret(tstVectorHMAC)
	assert.Nil(t, err)

	for _, arg := range []string{
		"",
		"w3AnqASr9XOkTZGVmn5QSTIya75lyKQ/zIceR/kLhjo=",
		"whsec_not-base64!",
		"whsec_AAAA",
		"whsec_" + strings.Repeat("A", 100),
	} {
		_, err := parseHMACSecret(arg)
		assert.NotNil(t, err, arg)
	}
}
