// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/enterprise"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/middlewares"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/renterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func newSCIMAuthFixture(t *testing.T) (*middleware, *enterprisev1.DirectoryProvider, context.Context) {
	t.Helper()
	tst, err := otests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })
	api, err := enterprise.NewServer(t.Context(), tst.C.OcteliumC)
	assert.Nil(t, err)
	dp, err := api.CreateDirectoryProvider(t.Context(), &enterprisev1.DirectoryProvider{
		Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
		Spec:     &enterprisev1.DirectoryProvider_Spec{Type: &enterprisev1.DirectoryProvider_Spec_Scim{Scim: &enterprisev1.DirectoryProvider_Spec_SCIM{}}},
	})
	require.NoError(t, err)
	_, err = api.GenerateDirectoryProviderCredential(t.Context(), &enterprisev1.GenerateDirectoryProviderCredentialRequest{
		DirectoryProviderRef: umetav1.GetObjectReference(dp),
		Mode:                 enterprisev1.GenerateDirectoryProviderCredentialRequest_BEARER,
	})
	require.NoError(t, err)
	dp, err = tst.C.OcteliumC.EnterpriseC().GetDirectoryProvider(t.Context(), &rmetav1.GetOptions{Uid: dp.Metadata.Uid})
	require.NoError(t, err)
	ctx := middlewares.SetCtxRequestContext(t.Context(), &middlewares.RequestContext{})
	return &middleware{octeliumC: tst.C.OcteliumC}, dp, ctx
}

func TestSCIMAuthenticationProviderBinding(t *testing.T) {
	m, dp, ctx := newSCIMAuthFixture(t)
	called := false
	m.next = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		req := middlewares.GetCtxRequestContext(r.Context())
		assert.Equal(t, dp.Metadata.Uid, req.DirectoryProvider.Metadata.Uid)
		assert.Equal(t, dp.Status.SessionRef.Uid, req.Session.Metadata.Uid)
		w.WriteHeader(http.StatusNoContent)
	})
	for _, tc := range []struct {
		session, path string
		want          int
	}{
		{dp.Status.SessionRef.Uid, "/scim/" + dp.Status.Id + "/Users", http.StatusNoContent},
		{"", "/scim/" + dp.Status.Id + "/Users", http.StatusUnauthorized},
		{vutils.UUIDv4(), "/scim/" + dp.Status.Id + "/Users", http.StatusUnauthorized},
		{dp.Status.SessionRef.Uid, "/scim/wrong-provider/Users", http.StatusUnauthorized},
		{dp.Status.SessionRef.Uid, "/wrong/" + dp.Status.Id + "/Users", http.StatusUnauthorized},
		{dp.Status.SessionRef.Uid, "/", http.StatusUnauthorized},
	} {
		called = false
		r := httptest.NewRequest(http.MethodGet, tc.path, nil).WithContext(ctx)
		r.Header.Set("X-Octelium-Session-Uid", tc.session)
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		assert.Equal(t, tc.want, w.Code)
		assert.Equal(t, tc.want == http.StatusNoContent, called)
	}
	dp.Spec.IsDisabled = true
	_, err := m.octeliumC.EnterpriseC().UpdateDirectoryProvider(t.Context(), dp)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodGet, "/scim/"+dp.Status.Id+"/Users", nil).WithContext(ctx)
	r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestSCIMAuthenticationRejectsWrongSessionType(t *testing.T) {
	m, dp, ctx := newSCIMAuthFixture(t)
	session, err := m.octeliumC.CoreC().GetSession(t.Context(), &rmetav1.GetOptions{Uid: dp.Status.SessionRef.Uid})
	require.NoError(t, err)
	session.Status.Type = corev1.Session_Status_CLIENT
	_, err = m.octeliumC.CoreC().UpdateSession(t.Context(), session)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodGet, "/scim/"+dp.Status.Id+"/Users", nil).WithContext(ctx)
	r.Header.Set("X-Octelium-Session-Uid", session.Metadata.Uid)
	_, err = m.getContext(r)
	assert.ErrorContains(t, err, "CLIENTLESS")
	handler, err := New(t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected downstream handler") }), m.octeliumC)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestSCIMAuthenticationRejectsShortPaths(t *testing.T) {
	m, dp, ctx := newSCIMAuthFixture(t)
	called := false
	m.next = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})
	for _, path := range []string{"/", "//", "///", "/scim", "/scim/", "/scim//", "///scim///", "/wrong/"} {
		t.Run(path, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
			r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
			w := httptest.NewRecorder()
			assert.NotPanics(t, func() { m.ServeHTTP(w, r) })
			assert.Equal(t, http.StatusUnauthorized, w.Code)
			assert.False(t, called)
		})
	}

	r := httptest.NewRequest(http.MethodGet, "/scim/"+dp.Status.Id+"/Users", nil).WithContext(ctx)
	r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.True(t, called)
}

type authTestClient struct {
	octeliumc.ClientInterface
	errs map[string]error
}

func (c *authTestClient) CoreC() rcorev1.ResourceServiceClient {
	return &authTestCoreClient{ResourceServiceClient: c.ClientInterface.CoreC(), errs: c.errs}
}

func (c *authTestClient) EnterpriseC() renterprisev1.ResourceServiceClient {
	return &authTestEnterpriseClient{ResourceServiceClient: c.ClientInterface.EnterpriseC(), errs: c.errs}
}

type authTestCoreClient struct {
	rcorev1.ResourceServiceClient
	errs map[string]error
}

func (c *authTestCoreClient) GetSession(ctx context.Context, in *rmetav1.GetOptions, opts ...grpc.CallOption) (*corev1.Session, error) {
	if err := c.errs["Session"]; err != nil {
		return nil, err
	}
	return c.ResourceServiceClient.GetSession(ctx, in, opts...)
}

func (c *authTestCoreClient) GetUser(ctx context.Context, in *rmetav1.GetOptions, opts ...grpc.CallOption) (*corev1.User, error) {
	if err := c.errs["User"]; err != nil {
		return nil, err
	}
	return c.ResourceServiceClient.GetUser(ctx, in, opts...)
}

type authTestEnterpriseClient struct {
	renterprisev1.ResourceServiceClient
	errs map[string]error
}

func (c *authTestEnterpriseClient) GetDirectoryProvider(ctx context.Context, in *rmetav1.GetOptions, opts ...grpc.CallOption) (*enterprisev1.DirectoryProvider, error) {
	if err := c.errs["DirectoryProvider"]; err != nil {
		return nil, err
	}
	return c.ResourceServiceClient.GetDirectoryProvider(ctx, in, opts...)
}

func TestSCIMAuthenticationStoreErrors(t *testing.T) {
	m, dp, ctx := newSCIMAuthFixture(t)
	errs := make(map[string]error)
	m.octeliumC = &authTestClient{ClientInterface: m.octeliumC, errs: errs}
	called := false
	m.next = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})
	request := func(ctx context.Context) *httptest.ResponseRecorder {
		called = false
		r := httptest.NewRequest(http.MethodPost, "/scim/"+dp.Status.Id+"/Users", nil).WithContext(ctx)
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		assert.Equal(t, w.Code == http.StatusNoContent, called)
		return w
	}
	assertTemporary := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		assert.Equal(t, http.StatusServiceUnavailable, w.Code)
		assert.Equal(t, "application/scim+json", w.Header().Get("Content-Type"))
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, map[string]any{
			"schemas": []any{"urn:ietf:params:scim:api:messages:2.0:Error"},
			"status":  "503",
			"detail":  "Temporarily unavailable",
		}, body)
	}

	for _, kind := range []string{"Session", "User", "DirectoryProvider"} {
		t.Run(kind, func(t *testing.T) {
			for _, code := range []codes.Code{
				codes.Internal, codes.Unavailable, codes.DeadlineExceeded, codes.Canceled,
				codes.ResourceExhausted, codes.Aborted, codes.Unknown,
			} {
				errs[kind] = status.Error(code, "private database password")
				assertTemporary(t, request(ctx))
			}

			for _, code := range []codes.Code{codes.NotFound, codes.InvalidArgument} {
				errs[kind] = status.Error(code, "private database password")
				w := request(ctx)
				assert.Equal(t, http.StatusUnauthorized, w.Code)
				assert.Empty(t, w.Body.String())
			}

			delete(errs, kind)
			assert.Equal(t, http.StatusNoContent, request(ctx).Code)
		})
	}

	t.Run("Canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		assertTemporary(t, request(ctx))
	})

	t.Run("Deleted", func(t *testing.T) {
		_, err := m.octeliumC.CoreC().DeleteSession(t.Context(), &rmetav1.DeleteOptions{Uid: dp.Status.SessionRef.Uid})
		require.NoError(t, err)
		w := request(ctx)
		assert.Equal(t, http.StatusUnauthorized, w.Code)
		assert.Empty(t, w.Body.String())
	})
}
