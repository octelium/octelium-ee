// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package publicserver

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"go.uber.org/zap"
)

const notificationJWKSCacheDuration = 60 * time.Second

type notificationJWKS struct {
	mu        sync.Mutex
	jwks      []byte
	fetchedAt time.Time
}

func (s *Server) getNotificationJWKS(ctx context.Context) ([]byte, error) {
	c := &s.notificationJWKS

	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.fetchedAt.IsZero() && time.Since(c.fetchedAt) < notificationJWKSCacheDuration {
		return c.jwks, nil
	}

	sec, err := s.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
		Name: notificationutils.JWKSSecretName,
	})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			c.jwks = nil
			c.fetchedAt = time.Now()
			return nil, nil
		}

		if c.jwks != nil {
			c.fetchedAt = time.Now()
			return c.jwks, nil
		}

		return nil, err
	}

	jwks := []byte(uenterprisev1.ToSecret(sec).GetValueStr())
	if err := validateJWKS(jwks); err != nil {
		zap.L().Warn("Invalid Notification JWKS", zap.Error(err))
		if c.jwks != nil {
			c.fetchedAt = time.Now()
			return c.jwks, nil
		}
		return nil, err
	}

	c.jwks = jwks
	c.fetchedAt = time.Now()

	return c.jwks, nil
}

func (s *Server) handleNotificationJWKS(w http.ResponseWriter, r *http.Request) {
	jwks, err := s.getNotificationJWKS(r.Context())
	if err != nil {
		zap.L().Warn("Could not get Notification JWKS", zap.Error(err))
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}

	if jwks == nil {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")

	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	if _, err := w.Write(jwks); err != nil {
		zap.L().Debug("Could not write Notification JWKS response", zap.Error(err))
	}
}
