// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

const (
	keyRotateEvery    = 180 * 24 * time.Hour
	keyPublishBefore  = 30 * 24 * time.Hour
	keyCoSignDuration = 30 * 24 * time.Hour
	keyRemoveAfter    = 24 * time.Hour

	keyRingRefresh = 1 * time.Hour
	keyRingRetry   = 10 * time.Second
)

type signingKey struct {
	Seed      []byte    `json:"seed"`
	CreatedAt time.Time `json:"createdAt"`
	PrimaryAt time.Time `json:"primaryAt"`

	privateKey ed25519.PrivateKey
	publicKey  ed25519.PublicKey
	kid        string
}

type keyRingData struct {
	Keys []*signingKey `json:"keys"`
}

type signingKeyInfo struct {
	key       *signingKey
	state     enterprisev1.NotificationSigningKey_State
	retireAt  time.Time
	isRetired bool
}

type keyRing struct {
	s    *Server
	mu   sync.RWMutex
	keys []*signingKey
}

func newKeyRing(s *Server) *keyRing {
	return &keyRing{
		s: s,
	}
}

func newSigningKey(createdAt, primaryAt time.Time) (*signingKey, error) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}

	ret := &signingKey{
		Seed:      seed,
		CreatedAt: createdAt.UTC(),
		PrimaryAt: primaryAt.UTC(),
	}

	if err := ret.init(); err != nil {
		return nil, err
	}

	return ret, nil
}

func (k *signingKey) init() error {
	if len(k.Seed) != ed25519.SeedSize {
		return errors.Errorf("Invalid signing key seed size")
	}

	k.privateKey = ed25519.NewKeyFromSeed(k.Seed)
	k.publicKey = k.privateKey.Public().(ed25519.PublicKey)
	k.kid = getKID(k.publicKey)

	return nil
}

func getSigningKeyInfos(keys []*signingKey, now time.Time) []*signingKeyInfo {
	primaryIdx := -1
	for i, k := range keys {
		if !k.PrimaryAt.After(now) {
			primaryIdx = i
		}
	}

	ret := make([]*signingKeyInfo, 0, len(keys))
	for i, k := range keys {
		info := &signingKeyInfo{
			key: k,
		}

		if i+1 < len(keys) {
			info.retireAt = keys[i+1].PrimaryAt.Add(keyCoSignDuration)
		}

		switch {
		case k.PrimaryAt.After(now):
			info.state = enterprisev1.NotificationSigningKey_NEXT
		case i == primaryIdx:
			info.state = enterprisev1.NotificationSigningKey_PRIMARY
		default:
			info.state = enterprisev1.NotificationSigningKey_PREVIOUS
			info.isRetired = !now.Before(info.retireAt)
		}

		ret = append(ret, info)
	}

	return ret
}

func rotateSigningKeys(keys []*signingKey, now time.Time) ([]*signingKey, bool, error) {
	ret := slices.Clone(keys)
	changed := false

	if len(ret) == 0 {
		k, err := newSigningKey(now, now)
		if err != nil {
			return nil, false, err
		}
		return []*signingKey{k}, true, nil
	}

	if newest := ret[len(ret)-1]; !now.Before(newest.CreatedAt.Add(keyRotateEvery)) {
		k, err := newSigningKey(now, now.Add(keyPublishBefore))
		if err != nil {
			return nil, false, err
		}
		ret = append(ret, k)
		changed = true
	}

	infos := getSigningKeyInfos(ret, now)
	ret = ret[:0:0]
	for _, info := range infos {
		if info.isRetired && !now.Before(info.retireAt.Add(keyRemoveAfter)) {
			changed = true
			continue
		}
		ret = append(ret, info.key)
	}

	return ret, changed, nil
}

func getJWKS(keys []*signingKey) ([]byte, error) {
	ret := &jwks{
		Keys: []*jwk{},
	}

	for _, k := range keys {
		ret.Keys = append(ret.Keys, getJWK(k.publicKey))
	}

	return json.Marshal(ret)
}

func (r *keyRing) run(ctx context.Context) {
	for {
		interval := keyRingRefresh
		if err := r.reconcile(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			zap.L().Warn("Could not reconcile Notification signing keys", zap.Error(err))
			interval = keyRingRetry
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

func (r *keyRing) reconcile(ctx context.Context) error {
	now := r.s.now()

	sec, err := r.s.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{Name: notificationutils.SigningKeysSecretName})
	if err != nil && !grpcerr.IsNotFound(err) {
		return err
	}

	var keys []*signingKey
	if err == nil {
		data := &keyRingData{}
		if err := json.Unmarshal([]byte(uenterprisev1.ToSecret(sec).GetValueStr()), data); err != nil {
			return errors.Errorf("Could not parse the Notification signing keys: %+v", err)
		}
		for _, k := range data.Keys {
			if err := k.init(); err != nil {
				return err
			}
		}
		keys = data.Keys
		slices.SortFunc(keys, func(a, b *signingKey) int {
			return a.PrimaryAt.Compare(b.PrimaryAt)
		})
	} else {
		sec = nil
	}

	keys, changed, err := rotateSigningKeys(keys, now)
	if err != nil {
		return err
	}

	if changed {
		dataBytes, err := json.Marshal(&keyRingData{Keys: keys})
		if err != nil {
			return err
		}

		if err := r.s.setSystemSecret(ctx, sec, notificationutils.SigningKeysSecretName, dataBytes); err != nil {
			return err
		}

		zap.L().Info("Notification signing keys updated", zap.Int("keys", len(keys)))
	}

	jwksBytes, err := getJWKS(keys)
	if err != nil {
		return err
	}

	jwksSec, err := r.s.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{Name: notificationutils.JWKSSecretName})
	if err != nil && !grpcerr.IsNotFound(err) {
		return err
	}

	if err != nil || !bytes.Equal([]byte(uenterprisev1.ToSecret(jwksSec).GetValueStr()), jwksBytes) {
		if err != nil {
			jwksSec = nil
		}

		if err := r.s.setSystemSecret(ctx, jwksSec, notificationutils.JWKSSecretName, jwksBytes); err != nil {
			return err
		}
	}

	r.mu.Lock()
	r.keys = keys
	r.mu.Unlock()

	return nil
}

func (s *Server) setSystemSecret(ctx context.Context, sec *enterprisev1.Secret, name string, value []byte) error {
	data := &enterprisev1.Secret_Data{
		Type: &enterprisev1.Secret_Data_Value{
			Value: string(value),
		},
	}

	if sec == nil {
		_, err := s.octeliumC.EnterpriseC().CreateSecret(ctx, &enterprisev1.Secret{
			Metadata: &metav1.Metadata{
				Name:           name,
				IsSystem:       true,
				IsSystemHidden: true,
			},
			Spec:   &enterprisev1.Secret_Spec{},
			Status: &enterprisev1.Secret_Status{},
			Data:   data,
		})
		return err
	}

	sec.Data = data
	_, err := s.octeliumC.EnterpriseC().UpdateSecret(ctx, sec)
	return err
}

func (r *keyRing) getSigners(now time.Time) []ed25519.PrivateKey {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var ret []ed25519.PrivateKey
	var previous []ed25519.PrivateKey

	for _, info := range getSigningKeyInfos(r.keys, now) {
		switch {
		case info.state == enterprisev1.NotificationSigningKey_PRIMARY:
			ret = append(ret, info.key.privateKey)
		case info.state == enterprisev1.NotificationSigningKey_PREVIOUS && !info.isRetired:
			previous = append(previous, info.key.privateKey)
		}
	}

	return append(ret, previous...)
}

func (r *keyRing) isReady(now time.Time) bool {
	return len(r.getSigners(now)) > 0
}

func (r *keyRing) list(now time.Time) []*enterprisev1.NotificationSigningKey {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var ret []*enterprisev1.NotificationSigningKey
	for _, info := range getSigningKeyInfos(r.keys, now) {
		item := &enterprisev1.NotificationSigningKey{
			Kid:       info.key.kid,
			State:     info.state,
			PublicKey: formatPublicKey(info.key.publicKey),
			CreatedAt: pbutils.Timestamp(info.key.CreatedAt),
			PrimaryAt: pbutils.Timestamp(info.key.PrimaryAt),
		}
		if !info.retireAt.IsZero() {
			item.RetireAt = pbutils.Timestamp(info.retireAt)
		}
		ret = append(ret, item)
	}

	return ret
}
