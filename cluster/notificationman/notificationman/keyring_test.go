// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func getTestKeyStates(keys []*signingKey, now time.Time) []enterprisev1.NotificationSigningKey_State {
	var ret []enterprisev1.NotificationSigningKey_State
	for _, info := range getSigningKeyInfos(keys, now) {
		ret = append(ret, info.state)
	}

	return ret
}

func TestRotateSigningKeys(t *testing.T) {
	day := 24 * time.Hour
	now := testBase

	keys, changed, err := rotateSigningKeys(nil, now)
	require.Nil(t, err)
	assert.True(t, changed)
	require.Len(t, keys, 1)
	assert.Equal(t, []enterprisev1.NotificationSigningKey_State{
		enterprisev1.NotificationSigningKey_PRIMARY,
	}, getTestKeyStates(keys, now))

	first := keys[0]

	keys, changed, err = rotateSigningKeys(keys, now.Add(179*day))
	require.Nil(t, err)
	assert.False(t, changed)
	assert.Len(t, keys, 1)

	now = now.Add(180 * day)
	keys, changed, err = rotateSigningKeys(keys, now)
	require.Nil(t, err)
	assert.True(t, changed)
	require.Len(t, keys, 2)
	assert.Equal(t, first, keys[0])
	assert.Equal(t, now.Add(keyPublishBefore), keys[1].PrimaryAt)
	assert.Equal(t, []enterprisev1.NotificationSigningKey_State{
		enterprisev1.NotificationSigningKey_PRIMARY,
		enterprisev1.NotificationSigningKey_NEXT,
	}, getTestKeyStates(keys, now))

	second := keys[1]

	now = now.Add(30 * day)
	keys, changed, err = rotateSigningKeys(keys, now)
	require.Nil(t, err)
	assert.False(t, changed)
	assert.Equal(t, []enterprisev1.NotificationSigningKey_State{
		enterprisev1.NotificationSigningKey_PREVIOUS,
		enterprisev1.NotificationSigningKey_PRIMARY,
	}, getTestKeyStates(keys, now))

	infos := getSigningKeyInfos(keys, now)
	assert.False(t, infos[0].isRetired)
	assert.Equal(t, second.PrimaryAt.Add(keyCoSignDuration), infos[0].retireAt)

	now = now.Add(30 * day)
	keys, changed, err = rotateSigningKeys(keys, now)
	require.Nil(t, err)
	assert.False(t, changed)
	require.Len(t, keys, 2)
	assert.True(t, getSigningKeyInfos(keys, now)[0].isRetired)

	now = now.Add(day)
	keys, changed, err = rotateSigningKeys(keys, now)
	require.Nil(t, err)
	assert.True(t, changed)
	require.Len(t, keys, 1)
	assert.Equal(t, second, keys[0])
}

func TestKeyRing(t *testing.T) {
	tst := newTestServer(t)
	day := 24 * time.Hour

	getJWKSKids := func() []string {
		tst.enterpriseC.mu.Lock()
		jwksSec := tst.enterpriseC.secrets[notificationutils.JWKSSecretName]
		tst.enterpriseC.mu.Unlock()

		require.NotNil(t, jwksSec)
		assert.True(t, jwksSec.Metadata.IsSystem)
		assert.True(t, jwksSec.Metadata.IsSystemHidden)

		ret := &jwks{}
		require.Nil(t, json.Unmarshal([]byte(uenterprisev1.ToSecret(jwksSec).GetValueStr()), ret))

		var kids []string
		for _, k := range ret.Keys {
			assert.Equal(t, "OKP", k.Kty)
			kids = append(kids, k.Kid)
		}
		return kids
	}

	tst.enterpriseC.mu.Lock()
	ringSec := tst.enterpriseC.secrets[notificationutils.SigningKeysSecretName]
	tst.enterpriseC.mu.Unlock()
	require.NotNil(t, ringSec)
	assert.True(t, ringSec.Metadata.IsSystemHidden)

	keys := tst.srv.keys.list(tst.clock.get())
	require.Len(t, keys, 1)
	assert.Equal(t, enterprisev1.NotificationSigningKey_PRIMARY, keys[0].State)
	assert.Equal(t, []string{keys[0].Kid}, getJWKSKids())
	assert.Len(t, tst.srv.keys.getSigners(tst.clock.get()), 1)

	require.Nil(t, tst.srv.keys.reconcile(tst.ctx))
	assert.Equal(t, keys[0].Kid, tst.srv.keys.list(tst.clock.get())[0].Kid)

	tst.clock.add(180 * day)
	require.Nil(t, tst.srv.keys.reconcile(tst.ctx))

	keys = tst.srv.keys.list(tst.clock.get())
	require.Len(t, keys, 2)
	assert.Equal(t, enterprisev1.NotificationSigningKey_NEXT, keys[1].State)
	assert.Equal(t, []string{keys[0].Kid, keys[1].Kid}, getJWKSKids())
	assert.Len(t, tst.srv.keys.getSigners(tst.clock.get()), 1)

	tst.clock.add(30 * day)
	require.Nil(t, tst.srv.keys.reconcile(tst.ctx))
	assert.Len(t, tst.srv.keys.getSigners(tst.clock.get()), 2)

	tst.clock.add(31 * day)
	require.Nil(t, tst.srv.keys.reconcile(tst.ctx))
	assert.Len(t, tst.srv.keys.getSigners(tst.clock.get()), 1)
	assert.Equal(t, []string{keys[1].Kid}, getJWKSKids())

	tst.enterpriseC.setSecretValue(notificationutils.SigningKeysSecretName, "invalid")
	assert.NotNil(t, tst.srv.keys.reconcile(tst.ctx))
	assert.Len(t, tst.srv.keys.getSigners(tst.clock.get()), 1)
}

func TestKeyRingPublishFailure(t *testing.T) {
	tst := newTestServer(t)

	tst.enterpriseC.mu.Lock()
	clear(tst.enterpriseC.secrets)
	tst.enterpriseC.secretErrs = map[string]error{
		notificationutils.JWKSSecretName: status.Error(codes.Unavailable, "unavailable"),
	}
	tst.enterpriseC.mu.Unlock()

	r := newKeyRing(tst.srv)
	require.NotNil(t, r.reconcile(tst.ctx))
	assert.False(t, r.isReady(tst.clock.get()))

	tst.enterpriseC.mu.Lock()
	assert.NotNil(t, tst.enterpriseC.secrets[notificationutils.SigningKeysSecretName])
	assert.Nil(t, tst.enterpriseC.secrets[notificationutils.JWKSSecretName])
	tst.enterpriseC.secretErrs = nil
	tst.enterpriseC.mu.Unlock()

	require.Nil(t, r.reconcile(tst.ctx))
	assert.True(t, r.isReady(tst.clock.get()))

	tst.enterpriseC.mu.Lock()
	jwksSec := tst.enterpriseC.secrets[notificationutils.JWKSSecretName]
	tst.enterpriseC.mu.Unlock()
	require.NotNil(t, jwksSec)

	keys := &jwks{}
	require.Nil(t, json.Unmarshal([]byte(uenterprisev1.ToSecret(jwksSec).GetValueStr()), keys))
	require.Len(t, keys.Keys, 1)
	assert.Equal(t, r.list(tst.clock.get())[0].Kid, keys.Keys[0].Kid)
}
