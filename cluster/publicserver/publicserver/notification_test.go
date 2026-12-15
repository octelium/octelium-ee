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
	"net/http/httptest"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotificationJWKS(t *testing.T) {
	ctx := context.Background()

	tst, err := otests.Initialize(nil)
	require.Nil(t, err, "%+v", err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv, err := newServer(ctx, tst.C.OcteliumC)
	require.Nil(t, err)

	doRequest := func(method string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest(method, "/.well-known/notifications/jwks", nil))
		return w
	}

	assert.Equal(t, http.StatusNotFound, doRequest(http.MethodGet).Code)

	jwks1 := `{"keys":[{"kty":"OKP","crv":"Ed25519","x":"EnZIIaBQMaow-LBseW5t0VPnZkbM_JO9e3vvC2SylDE","kid":"drTV5yrWLj4DAwaPIXxSFeWJigGqkjzRzJHbH5j7wdw","use":"sig"}]}`
	jwks2 := `{"keys":[{"kty":"OKP","crv":"Ed25519","x":"x2","kid":"k2","use":"sig"}]}`

	sec, err := srv.octeliumC.EnterpriseC().CreateSecret(ctx, &enterprisev1.Secret{
		Metadata: &metav1.Metadata{
			Name:           notificationutils.JWKSSecretName,
			IsSystem:       true,
			IsSystemHidden: true,
		},
		Spec:   &enterprisev1.Secret_Spec{},
		Status: &enterprisev1.Secret_Status{},
		Data: &enterprisev1.Secret_Data{
			Type: &enterprisev1.Secret_Data_Value{
				Value: jwks1,
			},
		},
	})
	require.Nil(t, err)

	assert.Equal(t, http.StatusNotFound, doRequest(http.MethodGet).Code)

	srv.notificationJWKS.fetchedAt = time.Now().Add(-2 * notificationJWKSCacheDuration)

	w := doRequest(http.MethodGet)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, jwks1, w.Body.String())
	assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
	assert.Equal(t, "public, max-age=300", w.Header().Get("Cache-Control"))

	w = doRequest(http.MethodHead)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, w.Body.String())

	w = doRequest(http.MethodPost)
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)

	sec.Data = &enterprisev1.Secret_Data{
		Type: &enterprisev1.Secret_Data_Value{
			Value: jwks2,
		},
	}
	sec, err = srv.octeliumC.EnterpriseC().UpdateSecret(ctx, sec)
	require.Nil(t, err)

	assert.Equal(t, jwks1, doRequest(http.MethodGet).Body.String())

	srv.notificationJWKS.fetchedAt = time.Now().Add(-2 * notificationJWKSCacheDuration)
	assert.Equal(t, jwks2, doRequest(http.MethodGet).Body.String())

	sec.Data = &enterprisev1.Secret_Data{
		Type: &enterprisev1.Secret_Data_Value{
			Value: `{"keys":[]}`,
		},
	}
	_, err = srv.octeliumC.EnterpriseC().UpdateSecret(ctx, sec)
	require.Nil(t, err)

	srv.notificationJWKS.fetchedAt = time.Now().Add(-2 * notificationJWKSCacheDuration)
	w = doRequest(http.MethodGet)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, jwks2, w.Body.String())

	srv.notificationJWKS.jwks = nil
	srv.notificationJWKS.fetchedAt = time.Time{}
	assert.Equal(t, http.StatusServiceUnavailable, doRequest(http.MethodGet).Code)

	_, err = srv.octeliumC.EnterpriseC().DeleteSecret(ctx, &rmetav1.DeleteOptions{Uid: sec.Metadata.Uid})
	require.Nil(t, err)

	assert.Equal(t, http.StatusNotFound, doRequest(http.MethodGet).Code)
}

func TestNotificationJWKSStaleRetry(t *testing.T) {
	ctx := context.Background()

	tst, err := otests.Initialize(nil)
	require.Nil(t, err, "%+v", err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	srv, err := newServer(ctx, tst.C.OcteliumC)
	require.Nil(t, err)

	jwks1 := `{"keys":[{"kty":"OKP","crv":"Ed25519","x":"x1","kid":"k1","use":"sig"}]}`
	jwks2 := `{"keys":[{"kty":"OKP","crv":"Ed25519","x":"x2","kid":"k2","use":"sig"}]}`

	sec, err := srv.octeliumC.EnterpriseC().CreateSecret(ctx, &enterprisev1.Secret{
		Metadata: &metav1.Metadata{
			Name:           notificationutils.JWKSSecretName,
			IsSystem:       true,
			IsSystemHidden: true,
		},
		Spec:   &enterprisev1.Secret_Spec{},
		Status: &enterprisev1.Secret_Status{},
		Data: &enterprisev1.Secret_Data{
			Type: &enterprisev1.Secret_Data_Value{
				Value: jwks1,
			},
		},
	})
	require.Nil(t, err)

	ret, err := srv.getNotificationJWKS(ctx)
	require.Nil(t, err)
	assert.Equal(t, jwks1, string(ret))

	sec.Data = &enterprisev1.Secret_Data{
		Type: &enterprisev1.Secret_Data_Value{
			Value: `{"keys":[]}`,
		},
	}
	sec, err = srv.octeliumC.EnterpriseC().UpdateSecret(ctx, sec)
	require.Nil(t, err)

	srv.notificationJWKS.fetchedAt = time.Now().Add(-2 * notificationJWKSCacheDuration)

	ret, err = srv.getNotificationJWKS(ctx)
	require.Nil(t, err)
	assert.Equal(t, jwks1, string(ret))
	assert.Less(t, time.Since(srv.notificationJWKS.fetchedAt), notificationJWKSCacheDuration)

	sec.Data = &enterprisev1.Secret_Data{
		Type: &enterprisev1.Secret_Data_Value{
			Value: jwks2,
		},
	}
	_, err = srv.octeliumC.EnterpriseC().UpdateSecret(ctx, sec)
	require.Nil(t, err)

	ret, err = srv.getNotificationJWKS(ctx)
	require.Nil(t, err)
	assert.Equal(t, jwks1, string(ret))

	srv.notificationJWKS.fetchedAt = time.Now().Add(-2 * notificationJWKSCacheDuration)

	ret, err = srv.getNotificationJWKS(ctx)
	require.Nil(t, err)
	assert.Equal(t, jwks2, string(ret))
}
