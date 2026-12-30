// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package dirsync

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/gosimple/slug"
	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/enterprise"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/renterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/admin"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/cluster/common/tests"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	utils_types "github.com/octelium/octelium/pkg/utils/types"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestServer(t *testing.T) {
	ctx := context.Background()

	tst, err := otests.Initialize(nil)
	assert.Nil(t, err, "%+v", err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	fakeC := tst.C

	srv, err := newServer(ctx, fakeC.OcteliumC)
	assert.Nil(t, err)

	handler, err := srv.getHTTPHandler(ctx)
	assert.Nil(t, err)

	httpSrv := &http.Server{
		Handler:      handler,
		Addr:         fmt.Sprintf("localhost:%d", tests.GetPort()),
		WriteTimeout: 15 * time.Second,
		ReadTimeout:  15 * time.Second,
	}
	go func() {
		httpSrv.ListenAndServe()
	}()

	time.Sleep(1 * time.Second)

	apiSrv, err := enterprise.NewServer(ctx, srv.octeliumC)
	assert.Nil(t, err)

	dp, err := apiSrv.CreateDirectoryProvider(ctx, &enterprisev1.DirectoryProvider{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &enterprisev1.DirectoryProvider_Spec{
			Type: &enterprisev1.DirectoryProvider_Spec_Scim{
				Scim: &enterprisev1.DirectoryProvider_Spec_SCIM{},
			},
		},
	})
	assert.Nil(t, err)

	resp, err := apiSrv.GenerateDirectoryProviderCredential(ctx, &enterprisev1.GenerateDirectoryProviderCredentialRequest{
		DirectoryProviderRef: umetav1.GetObjectReference(dp),
		Mode:                 enterprisev1.GenerateDirectoryProviderCredentialRequest_BEARER,
	})
	assert.Nil(t, err)
	assert.NotNil(t, resp.GetBearer())

	dp, err = srv.octeliumC.EnterpriseC().GetDirectoryProvider(ctx, &rmetav1.GetOptions{
		Uid: dp.Metadata.Uid,
	})
	assert.Nil(t, err)

	client := resty.New().SetHeader("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)

	{
		r, err := client.R().SetBody(&resourceUser{
			resourceCommon: resourceCommon{
				ExternalID: utilrand.GetRandomString(12),
				Schemas:    []string{"urn:ietf:params:scim:schemas:core:2.0:User"},
				Meta: resourceMeta{
					ResourceType: "User",
				},
			},
			UserName: "usr1@example.com",
			Active:   utils_types.BoolToPtr(true),
			Emails: []*resourceUserEmail{
				{
					Primary: true,
					Value:   "usr1@example.com",
					Type:    "work",
				},
			},
			Name: resourceUserName{
				Formatted:  "User One",
				GivenName:  "User",
				FamilyName: "One",
			},
		}).Post(fmt.Sprintf("http://%s/scim/%s/Users", httpSrv.Addr, dp.Status.Id))
		assert.Nil(t, err, "%+v", err)
		assert.True(t, r.IsSuccess())
	}

	{
		r, err := client.R().SetBody(&resourceGroup{
			resourceCommon: resourceCommon{
				ExternalID: utilrand.GetRandomString(12),
				Schemas:    []string{"urn:ietf:params:scim:schemas:core:2.0:Group"},
				Meta: resourceMeta{
					ResourceType: "Group",
				},
			},
			DisplayName: utilrand.GetRandomStringCanonical(8),
		}).Post(fmt.Sprintf("http://%s/scim/%s/Groups", httpSrv.Addr, dp.Status.Id))
		assert.Nil(t, err, "%+v", err)
		assert.True(t, r.IsSuccess())
	}

	{
		r, err := client.R().Get(fmt.Sprintf("http://%s/scim/%s/ServiceProviderConfig", httpSrv.Addr, dp.Status.Id))
		assert.Nil(t, err, "%+v", err)
		assert.True(t, r.IsSuccess())

		resp := &serviceProviderConfig{}
		err = json.Unmarshal(r.Body(), resp)
		assert.Nil(t, err)
		assert.True(t, resp.Patch.Supported)
	}

	{
		r, err := client.R().Get(fmt.Sprintf("http://%s/scim/%s/ResourceTypes", httpSrv.Addr, dp.Status.Id))
		assert.Nil(t, err, "%+v", err)
		assert.True(t, r.IsSuccess())

		resp := &responseResourceTypes{}
		err = json.Unmarshal(r.Body(), resp)
		assert.Nil(t, err)
		assert.Equal(t, 2, len(resp.Resources))
		assert.Equal(t, "User", resp.Resources[0].Name)
	}

	{
		r, err := client.R().Get(fmt.Sprintf("http://%s/scim/%s/Schemas", httpSrv.Addr, dp.Status.Id))
		assert.Nil(t, err, "%+v", err)
		assert.True(t, r.IsSuccess())

		resp := &schemasResponse{}
		err = json.Unmarshal(r.Body(), resp)
		assert.Nil(t, err)
		assert.Equal(t, 2, len(resp.Resources))
		assert.Equal(t, "User", resp.Resources[0].Name)
		assert.Equal(t, "userName", resp.Resources[0].Attributes[0].Name)
	}
}

func TestSCIMServiceProviderConfig(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	w := request(http.MethodGet, srv.getPrefix(dp)+"/ServiceProviderConfig", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "application/scim+json", w.Header().Get("Content-Type"))
	assert.JSONEq(t, `{
		"schemas": ["urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"],
		"patch": {"supported": true},
		"bulk": {"supported": false, "maxOperations": 1000, "maxPayloadSize": 1048576},
		"filter": {"supported": true, "maxResults": 300},
		"changePassword": {"supported": false},
		"sort": {"supported": false},
		"etag": {"supported": false},
		"authenticationSchemes": [{
			"type": "oauthbearertoken",
			"name": "Bearer Token Authentication",
			"description": "Authentication using a static OAuth 2.0 Bearer Token",
			"specUri": "https://www.rfc-editor.org/rfc/rfc6750",
			"primary": true
		}]
	}`, w.Body.String())

	var config serviceProviderConfig
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &config))

	create := func(path, body string) string {
		w := request(http.MethodPost, path, body)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var rsc resourceCommon
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rsc))
		return rsc.ID
	}
	usrID := create(srv.getUserPrefix(dp), fmt.Sprintf(`{"userName":%q,"active":true}`, utilrand.GetRandomStringCanonical(8)))
	grpID := create(srv.getGroupPrefix(dp), fmt.Sprintf(`{"displayName":%q}`, utilrand.GetRandomStringCanonical(8)))

	for _, tc := range []struct {
		name, path, operation string
		code                  int
	}{
		{"User", srv.getUserPrefix(dp) + "/" + usrID, `{"op":"replace","path":"active","value":true}`, http.StatusOK},
		{"Group", srv.getGroupPrefix(dp) + "/" + grpID,
			fmt.Sprintf(`{"op":"add","path":"members","value":[{"value":%q}]}`, usrID), http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			getBody := func(count int) string {
				return fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[%s]}`,
					strings.TrimSuffix(strings.Repeat(tc.operation+",", count), ","))
			}

			w := request(http.MethodPatch, tc.path, getBody(config.Bulk.MaxOperations))
			assert.Equal(t, tc.code, w.Code, w.Body.String())
			w = request(http.MethodPatch, tc.path, getBody(config.Bulk.MaxOperations+1))
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

			body := getBody(1)
			body += strings.Repeat(" ", config.Bulk.MaxPayloadSize-len(body))
			w = request(http.MethodPatch, tc.path, body)
			assert.Equal(t, tc.code, w.Code, w.Body.String())
			w = request(http.MethodPatch, tc.path, body+" ")
			assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code, w.Body.String())
		})
	}
}

func TestSCIMQueryPaginationBoundaries(t *testing.T) {
	for _, tc := range []struct {
		query              string
		count, start, page uint32
	}{
		{"", maxItemsPerPage, 1, 0},
		{"?count=0", 0, 1, 0},
		{"?count=-1&startIndex=-1", maxItemsPerPage, 1, 0},
		{"?count=invalid&startIndex=invalid", maxItemsPerPage, 1, 0},
		{"?count=1000000&startIndex=100001", maxItemsPerPage, 1, 0},
		{"?count=2&startIndex=5", 2, 5, 2},
		{"?count=3&startIndex=2", 3, 2, 0},
	} {
		r := httptest.NewRequest(http.MethodGet, "/scim/provider/Users"+tc.query, nil)
		assert.Equal(t, tc.count, getItemsPerPage(r))
		assert.Equal(t, tc.count, getSCIMCount(r))
		assert.Equal(t, tc.start, getSCIMStartIndex(r))
		assert.Equal(t, tc.page, getBackendPage(r))
	}
}

func TestSCIMErrorResponsesHideInternalDetails(t *testing.T) {
	for _, tc := range []struct {
		code codes.Code
		want int
	}{
		{codes.NotFound, http.StatusNotFound},
		{codes.InvalidArgument, http.StatusBadRequest},
		{codes.Canceled, http.StatusServiceUnavailable},
		{codes.DeadlineExceeded, http.StatusServiceUnavailable},
		{codes.Unauthenticated, http.StatusForbidden},
		{codes.PermissionDenied, http.StatusForbidden},
		{codes.Internal, http.StatusInternalServerError},
	} {
		w := httptest.NewRecorder()
		(&server{}).setErrorFromAPI(w, status.Error(tc.code, "private database password"))
		assert.Equal(t, tc.want, w.Code)
		var body responseError
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, fmt.Sprint(tc.want), body.Status)
		assert.Equal(t, []string{"urn:ietf:params:scim:api:messages:2.0:Error"}, body.Schemas)
		assert.NotContains(t, body.Detail, "password")
	}
}

func TestSCIMMetadataDocuments(t *testing.T) {
	srv := &server{}
	for _, tc := range []struct {
		name   string
		handle func(http.ResponseWriter, *http.Request)
	}{
		{"ServiceProviderConfig", srv.handleServiceProviderConfig},
		{"Schemas", srv.handleSchemas},
		{"ResourceTypes", srv.handleResourceTypes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			tc.handle(w, httptest.NewRequest(http.MethodGet, "/scim/provider/"+tc.name, nil))
			assert.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, "application/scim+json", w.Header().Get("Content-Type"))
			var doc map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &doc))
			assert.NotEmpty(t, doc)
		})
	}
}

func TestDirectorySynchronizationHistoryBounded(t *testing.T) {
	var history []*enterprisev1.DirectoryProvider_Status_Synchronization
	for range maxLastSynchronizations + 3 {
		rec := &enterprisev1.DirectoryProvider_Status_Synchronization{State: enterprisev1.DirectoryProvider_Status_Synchronization_SUCCESS}
		history = appendLastSync(history, rec)
		assert.NotSame(t, rec, history[0])
		rec.State = enterprisev1.DirectoryProvider_Status_Synchronization_FAILED
		assert.Equal(t, enterprisev1.DirectoryProvider_Status_Synchronization_SUCCESS, history[0].State)
	}
	assert.Len(t, history, maxLastSynchronizations)
}

func TestDirectorySynchronizationRecordsPartialFailureAndRecovery(t *testing.T) {
	fail := &atomic.Bool{}
	fail.Store(true)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/realms/test/protocol/openid-connect/token":
			json.NewEncoder(w).Encode(map[string]any{"access_token": "token", "expires_in": 3600})
		case "/admin/realms/test/users":
			if r.URL.Query().Get("first") != "0" {
				json.NewEncoder(w).Encode([]any{})
				return
			}
			email := "recovered@example.com"
			if fail.Load() {
				email = "invalid-email"
			}
			json.NewEncoder(w).Encode([]map[string]any{
				{"id": "valid-user", "email": "valid@example.com", "enabled": true},
				{"id": "invalid-user", "email": email, "enabled": true},
			})
		case "/admin/realms/test/groups":
			json.NewEncoder(w).Encode([]any{})
		default:
			t.Errorf("unexpected Keycloak request: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(provider.Close)
	tst, err := otests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })
	sec, err := tst.C.OcteliumC.EnterpriseC().CreateSecret(t.Context(), &enterprisev1.Secret{
		Metadata: &metav1.Metadata{Name: "keycloak-credential"},
		Spec:     &enterprisev1.Secret_Spec{},
		Data:     &enterprisev1.Secret_Data{Type: &enterprisev1.Secret_Data_Value{Value: "client-secret"}},
	})
	require.NoError(t, err)
	dp, err := tst.C.OcteliumC.EnterpriseC().CreateDirectoryProvider(t.Context(), &enterprisev1.DirectoryProvider{
		Metadata: &metav1.Metadata{Name: "keycloak-sync"},
		Spec: &enterprisev1.DirectoryProvider_Spec{
			Type: &enterprisev1.DirectoryProvider_Spec_Keycloak_{
				Keycloak: &enterprisev1.DirectoryProvider_Spec_Keycloak{
					Url:      provider.URL,
					Realm:    "test",
					ClientID: "client",
					ClientSecret: &enterprisev1.DirectoryProvider_Spec_Keycloak_ClientSecret{
						Type: &enterprisev1.DirectoryProvider_Spec_Keycloak_ClientSecret_FromSecret{FromSecret: sec.Metadata.Name},
					},
				},
			},
		},
		Status: &enterprisev1.DirectoryProvider_Status{Id: "keycloak"},
	})
	require.NoError(t, err)
	srv, err := newServer(t.Context(), tst.C.OcteliumC)
	require.NoError(t, err)
	m := metricstest.New(t)
	err = srv.Synchronize(t.Context(), dp)
	assert.ErrorContains(t, err, "invalid-email")
	dp, err = tst.C.OcteliumC.EnterpriseC().GetDirectoryProvider(t.Context(), &rmetav1.GetOptions{Uid: dp.Metadata.Uid})
	require.NoError(t, err)
	assert.Equal(t, enterprisev1.DirectoryProvider_Status_Synchronization_FAILED, dp.Status.Synchronization.State)
	require.Len(t, dp.Status.LastSynchronizations, 1)
	assert.Equal(t, enterprisev1.DirectoryProvider_Status_Synchronization_FAILED, dp.Status.LastSynchronizations[0].State)
	assert.NotNil(t, dp.Status.Synchronization.CreatedAt)
	assert.NotNil(t, dp.Status.Synchronization.CompletedAt)
	users, err := tst.C.OcteliumC.EnterpriseC().ListDirectoryProviderUser(t.Context(), &rmetav1.ListOptions{})
	require.NoError(t, err)
	assert.Len(t, users.Items, 1)

	fail.Store(false)
	require.NoError(t, srv.Synchronize(t.Context(), dp))
	dp, err = tst.C.OcteliumC.EnterpriseC().GetDirectoryProvider(t.Context(), &rmetav1.GetOptions{Uid: dp.Metadata.Uid})
	require.NoError(t, err)
	assert.Equal(t, enterprisev1.DirectoryProvider_Status_Synchronization_SUCCESS, dp.Status.Synchronization.State)
	require.Len(t, dp.Status.LastSynchronizations, 2)
	assert.Equal(t, enterprisev1.DirectoryProvider_Status_Synchronization_SUCCESS, dp.Status.LastSynchronizations[0].State)
	assert.Equal(t, enterprisev1.DirectoryProvider_Status_Synchronization_FAILED, dp.Status.LastSynchronizations[1].State)
	users, err = tst.C.OcteliumC.EnterpriseC().ListDirectoryProviderUser(t.Context(), &rmetav1.ListOptions{})
	require.NoError(t, err)
	assert.Len(t, users.Items, 2)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.NotNil(t, srv.Synchronize(ctx, dp))
	for _, outcome := range []string{metrics.OutcomeSuccess, metrics.OutcomeFailure, metrics.OutcomeCancelled} {
		assert.Equal(t, float64(1), m.GetValue(metricsee.DirectorySyncs.Definition, metrics.AttrOutcome.String(outcome)), outcome)
	}
}

func newSCIMPatchTestServer(t *testing.T) (*server, http.Handler, *enterprisev1.DirectoryProvider) {
	t.Helper()
	tst, err := otests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })
	srv, err := newServer(t.Context(), tst.C.OcteliumC)
	require.NoError(t, err)
	api, err := enterprise.NewServer(t.Context(), tst.C.OcteliumC)
	assert.Nil(t, err)
	dp, err := api.CreateDirectoryProvider(t.Context(), &enterprisev1.DirectoryProvider{
		Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
		Spec: &enterprisev1.DirectoryProvider_Spec{
			Type: &enterprisev1.DirectoryProvider_Spec_Scim{Scim: &enterprisev1.DirectoryProvider_Spec_SCIM{}},
		},
	})
	require.NoError(t, err)
	_, err = api.GenerateDirectoryProviderCredential(t.Context(), &enterprisev1.GenerateDirectoryProviderCredentialRequest{
		DirectoryProviderRef: umetav1.GetObjectReference(dp),
		Mode:                 enterprisev1.GenerateDirectoryProviderCredentialRequest_BEARER,
	})
	require.NoError(t, err)
	dp, err = tst.C.OcteliumC.EnterpriseC().GetDirectoryProvider(t.Context(), &rmetav1.GetOptions{Uid: dp.Metadata.Uid})
	require.NoError(t, err)
	handler, err := srv.getHTTPHandler(t.Context())
	require.NoError(t, err)
	return srv, handler, dp
}

func TestSCIMListResponseRequiredFields(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	list := func(t *testing.T, path string, query url.Values) map[string]json.RawMessage {
		t.Helper()
		w := request(http.MethodGet, path+"?"+query.Encode(), "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, "application/scim+json", w.Header().Get("Content-Type"))
		doc := map[string]json.RawMessage{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &doc))
		assert.JSONEq(t, `["urn:ietf:params:scim:api:messages:2.0:ListResponse"]`, string(doc["schemas"]))
		return doc
	}

	for _, tc := range []struct {
		name    string
		path    string
		body    string
		match   string
		noMatch []string
	}{
		{
			name:  "Users",
			path:  srv.getUserPrefix(dp),
			body:  `{"externalId":"list-user","userName":"list@example.com","active":true}`,
			match: `userName eq "list@example.com"`,
			noMatch: []string{
				`userName eq "missing@example.com"`,
				`externalId eq "missing-user"`,
			},
		},
		{
			name:    "Groups",
			path:    srv.getGroupPrefix(dp),
			body:    `{"externalId":"list-group","displayName":"Engineering"}`,
			match:   `displayName eq "Engineering"`,
			noMatch: []string{`displayName eq "Missing"`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertEmpty := func(query url.Values, itemsPerPage string) {
				doc := list(t, tc.path, query)
				assert.Equal(t, "0", string(doc["totalResults"]))
				assert.Equal(t, "[]", string(doc["Resources"]))
				assert.Equal(t, "1", string(doc["startIndex"]))
				assert.Equal(t, itemsPerPage, string(doc["itemsPerPage"]))
			}
			assertOne := func(query url.Values, itemsPerPage string) {
				doc := list(t, tc.path, query)
				assert.Equal(t, "1", string(doc["totalResults"]))
				assert.Equal(t, "1", string(doc["startIndex"]))
				assert.Equal(t, itemsPerPage, string(doc["itemsPerPage"]))
				var resources []map[string]any
				require.NoError(t, json.Unmarshal(doc["Resources"], &resources))
				require.Len(t, resources, 1)
				assert.NotEmpty(t, resources[0]["id"])
			}

			assertEmpty(url.Values{}, "300")
			assertEmpty(url.Values{"startIndex": {"1"}, "count": {"100"}}, "100")

			w := request(http.MethodPost, tc.path, tc.body)
			require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

			for _, filter := range tc.noMatch {
				assertEmpty(url.Values{"filter": {filter}}, "300")
				assertEmpty(url.Values{"filter": {filter}, "startIndex": {"1"}, "count": {"100"}}, "100")
			}

			assertOne(url.Values{}, "300")
			assertOne(url.Values{"filter": {tc.match}}, "300")
			assertOne(url.Values{"filter": {tc.match}, "startIndex": {"1"}, "count": {"100"}}, "100")
		})
	}
}

func TestSCIMConcurrentUserUpdates(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)

	type scimRequest struct {
		method, path, body string
		status             int
	}

	const rounds = 8

	request := func(req scimRequest) *httptest.ResponseRecorder {
		r := httptest.NewRequest(req.method, req.path, strings.NewReader(req.body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	requestAll := func(t *testing.T, reqs ...scimRequest) {
		t.Helper()
		responses := make([]*httptest.ResponseRecorder, len(reqs))
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, req := range reqs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				responses[i] = request(req)
			}()
		}
		close(start)
		wg.Wait()
		for i, w := range responses {
			assert.Equal(t, reqs[i].status, w.Code, "%s %s %s", reqs[i].method, reqs[i].path, w.Body.String())
		}
	}
	createUser := func(t *testing.T, body string) (string, string) {
		t.Helper()
		w := request(scimRequest{method: http.MethodPost, path: srv.getUserPrefix(dp), body: body})
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimUsr resourceUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimUsr))
		link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimUsr.ID})
		require.NoError(t, err)
		return scimUsr.ID, link.Status.UserRef.Uid
	}
	createGroup := func(t *testing.T, memberIDs ...string) (string, string) {
		t.Helper()
		members := []resourceGroupMember{}
		for _, id := range memberIDs {
			members = append(members, resourceGroupMember{Value: id})
		}
		body, err := json.Marshal(&resourceGroup{DisplayName: utilrand.GetRandomStringCanonical(8), Members: members})
		require.NoError(t, err)
		w := request(scimRequest{method: http.MethodPost, path: srv.getGroupPrefix(dp), body: string(body)})
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimGrp resourceGroup
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
		link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderGroup(t.Context(), &rmetav1.GetOptions{Uid: scimGrp.ID})
		require.NoError(t, err)
		return scimGrp.ID, link.Status.GroupRef.Name
	}
	getUser := func(t *testing.T, uid string) *corev1.User {
		t.Helper()
		usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: uid})
		require.NoError(t, err)
		return usr
	}
	patchUser := func(scimID, op string) scimRequest {
		return scimRequest{http.MethodPatch, srv.getUserPrefix(dp) + "/" + scimID,
			fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[%s]}`, op), http.StatusOK}
	}
	patchGroup := func(scimID, op string) scimRequest {
		return scimRequest{http.MethodPatch, srv.getGroupPrefix(dp) + "/" + scimID,
			fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[%s]}`, op), http.StatusNoContent}
	}
	const disableOp = `{"op":"replace","value":{"active":false}}`

	t.Run("DisableAndGroups", func(t *testing.T) {
		for i := range rounds {
			name := utilrand.GetRandomStringCanonical(8)
			usrID, usrUID := createUser(t, fmt.Sprintf(`{"userName":%q,"active":true}`, name))

			disableReq := patchUser(usrID, disableOp)
			if i%2 == 1 {
				disableReq = scimRequest{http.MethodPut, srv.getUserPrefix(dp) + "/" + usrID,
					fmt.Sprintf(`{"userName":%q,"active":false}`, name), http.StatusOK}
			}
			reqs := []scimRequest{disableReq}
			var expected []string
			for range 3 {
				grpID, grpName := createGroup(t)
				reqs = append(reqs, patchGroup(grpID, fmt.Sprintf(`{"op":"add","path":"members","value":[{"value":%q}]}`, usrID)))
				expected = append(expected, grpName)

				grpID, _ = createGroup(t, usrID)
				reqs = append(reqs, patchGroup(grpID, fmt.Sprintf(`{"op":"remove","path":"members[value eq \"%s\"]"}`, usrID)))
			}
			grpID, _ := createGroup(t, usrID)
			reqs = append(reqs, scimRequest{http.MethodDelete, srv.getGroupPrefix(dp) + "/" + grpID, "", http.StatusNoContent})

			requestAll(t, reqs...)

			usr := getUser(t, usrUID)
			assert.True(t, usr.Spec.IsDisabled)
			assert.ElementsMatch(t, expected, usr.Spec.Groups)
		}
	})

	t.Run("UserAttributes", func(t *testing.T) {
		for range rounds {
			usrID, usrUID := createUser(t, fmt.Sprintf(`{"userName":%q,"active":true}`, utilrand.GetRandomStringCanonical(8)))

			requestAll(t,
				patchUser(usrID, disableOp),
				patchUser(usrID, `{"op":"Replace","path":"displayName","value":"Concurrent"}`),
				patchUser(usrID, `{"op":"Replace","path":"name.givenName","value":"First"}`),
				patchUser(usrID, `{"op":"Replace","path":"name.familyName","value":"Last"}`),
			)

			usr := getUser(t, usrUID)
			assert.True(t, usr.Spec.IsDisabled)
			assert.Equal(t, "Concurrent", usr.Metadata.DisplayName)
			assert.Equal(t, "First", usr.Spec.Info.FirstName)
			assert.Equal(t, "Last", usr.Spec.Info.LastName)

			w := request(scimRequest{method: http.MethodGet, path: srv.getUserPrefix(dp) + "/" + usrID})
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var scimUsr resourceUser
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimUsr))
			require.NotNil(t, scimUsr.Active)
			assert.False(t, *scimUsr.Active)
			assert.Equal(t, "Concurrent", scimUsr.DisplayName)
			assert.Equal(t, resourceUserName{GivenName: "First", FamilyName: "Last"}, scimUsr.Name)
		}
	})

	t.Run("LinkAndGroups", func(t *testing.T) {
		for range rounds {
			name := utilrand.GetRandomStringCanonical(8)
			body := func(userName string) string {
				return fmt.Sprintf(`{"userName":%q,"active":true,"emails":[{"value":"%s@example.com","primary":true}]}`, userName, name)
			}
			usrID, usrUID := createUser(t, body(name))

			var reqs []scimRequest
			var expected []string
			for range 3 {
				grpID, grpName := createGroup(t)
				reqs = append(reqs, patchGroup(grpID, fmt.Sprintf(`{"op":"add","path":"members","value":[{"value":%q}]}`, usrID)))
				expected = append(expected, grpName)
			}
			reqs = append(reqs, scimRequest{http.MethodPost, srv.getUserPrefix(dp), body(name + "-alias"), http.StatusCreated})

			requestAll(t, reqs...)

			assert.ElementsMatch(t, expected, getUser(t, usrUID).Spec.Groups)
		}
	})

	t.Run("SlowBody", func(t *testing.T) {
		usrID, usrUID := createUser(t, fmt.Sprintf(`{"userName":%q,"active":true}`, utilrand.GetRandomStringCanonical(8)))

		for _, method := range []string{http.MethodPut, http.MethodPatch} {
			body, bodyWriter := io.Pipe()
			slowDone := make(chan struct{})
			go func() {
				defer close(slowDone)
				r := httptest.NewRequest(method, srv.getUserPrefix(dp)+"/"+usrID, body)
				r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
				handler.ServeHTTP(httptest.NewRecorder(), r)
			}()
			_, err := bodyWriter.Write([]byte("{"))
			require.NoError(t, err)

			done := make(chan int, 1)
			go func() {
				done <- request(patchUser(usrID, disableOp)).Code
			}()
			select {
			case code := <-done:
				assert.Equal(t, http.StatusOK, code)
			case <-time.After(10 * time.Second):
				t.Errorf("Blocked by a slow %s request", method)
			}

			require.NoError(t, bodyWriter.Close())
			<-slowDone
		}

		assert.True(t, getUser(t, usrUID).Spec.IsDisabled)
	})

	t.Run("OtherUsers", func(t *testing.T) {
		grpID, grpName := createGroup(t)
		var reqs []scimRequest
		var usrUIDs []string
		for range 20 {
			usrID, usrUID := createUser(t, fmt.Sprintf(`{"userName":%q,"active":true}`, utilrand.GetRandomStringCanonical(8)))
			usrUIDs = append(usrUIDs, usrUID)
			reqs = append(reqs, patchUser(usrID, disableOp),
				patchGroup(grpID, fmt.Sprintf(`{"op":"add","path":"members","value":[{"value":%q}]}`, usrID)))
		}

		requestAll(t, reqs...)

		for _, uid := range usrUIDs {
			usr := getUser(t, uid)
			assert.True(t, usr.Spec.IsDisabled)
			assert.True(t, slices.Equal([]string{grpName}, usr.Spec.Groups))
		}
	})
}

func TestSCIMResourceNames(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	coreSrv, err := admin.NewServer(t.Context(), &admin.Opts{OcteliumC: srv.octeliumC, IsEmbedded: true})
	assert.Nil(t, err)

	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	postUser := func(userName, email string) *httptest.ResponseRecorder {
		emails := ""
		if email != "" {
			emails = fmt.Sprintf(`,"emails":[{"value":%q,"type":"work","primary":true}]`, email)
		}
		return request(http.MethodPost, srv.getUserPrefix(dp),
			fmt.Sprintf(`{"userName":%q,"active":true%s}`, userName, emails))
	}
	postGroup := func(displayName string, memberIDs ...string) *httptest.ResponseRecorder {
		members := []resourceGroupMember{}
		for _, id := range memberIDs {
			members = append(members, resourceGroupMember{Value: id})
		}
		body, err := json.Marshal(&resourceGroup{DisplayName: displayName, Members: members})
		require.NoError(t, err)
		return request(http.MethodPost, srv.getGroupPrefix(dp), string(body))
	}
	patchGroup := func(scimID, op string) *httptest.ResponseRecorder {
		return request(http.MethodPatch, srv.getGroupPrefix(dp)+"/"+scimID,
			fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[%s]}`, op))
	}
	addMemberOp := func(memberID string) string {
		return fmt.Sprintf(`{"op":"Add","path":"members","value":[{"value":%q}]}`, memberID)
	}
	getUser := func(t *testing.T, scimID string) (*enterprisev1.DirectoryProviderUser, *corev1.User) {
		t.Helper()
		link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimID})
		require.NoError(t, err)
		usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: link.Status.UserRef.Uid})
		require.NoError(t, err)
		return link, usr
	}
	getGroup := func(t *testing.T, scimID string) (*enterprisev1.DirectoryProviderGroup, *corev1.Group) {
		t.Helper()
		link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderGroup(t.Context(), &rmetav1.GetOptions{Uid: scimID})
		require.NoError(t, err)
		grp, err := srv.octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: link.Status.GroupRef.Uid})
		require.NoError(t, err)
		return link, grp
	}
	createUser := func(t *testing.T, userName, email string) string {
		t.Helper()
		w := postUser(userName, email)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var res resourceUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		assert.Equal(t, userName, res.UserName)
		return res.ID
	}
	createGroup := func(t *testing.T, displayName string, memberIDs ...string) string {
		t.Helper()
		w := postGroup(displayName, memberIDs...)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var res resourceGroup
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		assert.Equal(t, displayName, res.DisplayName)
		return res.ID
	}
	createOldGroup := func(t *testing.T, displayName string) string {
		t.Helper()
		name := fmt.Sprintf("%s-%s", dp.Status.Id, slug.Make(displayName))
		require.Greater(t, len(name), 40)
		require.LessOrEqual(t, len(name), 54)
		grp, err := srv.octeliumC.CoreC().CreateGroup(t.Context(), &corev1.Group{
			Metadata: &metav1.Metadata{Name: name, DisplayName: displayName},
			Spec:     &corev1.Group_Spec{},
			Status:   &corev1.Group_Status{},
		})
		require.NoError(t, err)
		attrs, err := pbutils.MapToStruct(map[string]any{"displayName": displayName})
		require.NoError(t, err)
		link, err := srv.octeliumC.EnterpriseC().CreateDirectoryProviderGroup(t.Context(), &enterprisev1.DirectoryProviderGroup{
			Metadata: &metav1.Metadata{Name: name},
			Spec:     &enterprisev1.DirectoryProviderGroup_Spec{},
			Status: &enterprisev1.DirectoryProviderGroup_Status{
				DirectoryProviderRef: umetav1.GetObjectReference(dp),
				GroupRef:             umetav1.GetObjectReference(grp),
				Attrs:                attrs,
			},
		})
		require.NoError(t, err)
		return link.Metadata.Uid
	}
	assertValidName := func(t *testing.T, name string) {
		t.Helper()
		assert.NoError(t, apivalidation.ValidateName(name, 0, 0))
		assert.True(t, strings.HasPrefix(name, dp.Status.Id+"-"), name)
	}
	assertFound := func(t *testing.T, prefix, attr, value, scimID string) {
		t.Helper()
		query := url.Values{}
		query.Set("filter", fmt.Sprintf(`%s eq "%s"`, attr, value))
		w := request(http.MethodGet, prefix+"?"+query.Encode(), "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var res struct {
			TotalResults int              `json:"totalResults"`
			Resources    []resourceCommon `json:"Resources"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		assert.Equal(t, 1, res.TotalResults)
		require.Len(t, res.Resources, 1)
		assert.Equal(t, scimID, res.Resources[0].ID)
	}

	t.Run("KeepsValidNames", func(t *testing.T) {
		for _, tc := range []struct {
			value, name string
		}{
			{"alice", "alice"},
			{"Bob.Smith@contoso.com", "bob-smithatcontoso-com"},
			{"_carol_", "carol"},
			{strings.Repeat("a", 33), strings.Repeat("a", 33)},
		} {
			name := fmt.Sprintf("%s-%s", dp.Status.Id, tc.name)

			link, usr := getUser(t, createUser(t, tc.value, ""))
			assert.Equal(t, name, usr.Metadata.Name)
			assert.Equal(t, name, link.Metadata.Name)

			grpLink, grp := getGroup(t, createGroup(t, tc.value))
			assert.Equal(t, name, grp.Metadata.Name)
			assert.Equal(t, name, grpLink.Metadata.Name)
		}
	})

	t.Run("StableNames", func(t *testing.T) {
		dp := &enterprisev1.DirectoryProvider{Status: &enterprisev1.DirectoryProvider_Status{Id: "abc123"}}
		for _, tc := range []struct {
			value, userName, groupName string
		}{
			{"john_doe@contoso.com", "abc123-john-doeatconto-a64u5c066t", "abc123-john-doeatcontoso-com-a64u5c066t"},
			{"christopher.montgomery@subsidiary.example.com", "abc123-christopher-mon-hf8u1lsv5v", "abc123-christopher-montgomery-hf8u1lsv5v"},
			{"SG - Global Engineering Platform Administrators", "abc123-sg-global-engin-p83nfhlhhs", "abc123-sg-global-engineering-p83nfhlhhs"},
			{"\U0001F600", "abc123-u123kd1cbr", "abc123-u123kd1cbr"},
		} {
			assert.Equal(t, tc.userName, srv.genUserName(&resourceUser{UserName: tc.value}, dp))
			assert.Equal(t, tc.groupName, srv.genGroupName(&resourceGroup{DisplayName: tc.value}, dp))
		}
	})

	t.Run("Users", func(t *testing.T) {
		for _, tc := range []struct {
			name, userName, email string
		}{
			{"long", "christopher.montgomery@subsidiary.example.com", "christopher.montgomery@subsidiary.example.com"},
			{"longer", strings.Repeat("long.name.", 30) + "@example.com", ""},
			{"underscore", "john_doe@contoso.com", "john_doe@contoso.com"},
			{"underscoreAndHyphen", "a_-_b--c__d@contoso.com", ""},
			{"entraGuest", "Jane.Doe_gmail.com#EXT#@contoso.onmicrosoft.com", "jane.doe@gmail.com"},
			{"noLetters", "\U0001F600", ""},
			{"nonLatin", "\u6771\u4eac\u90fd\u55b6\u696d\u90e8\u6771\u4eac\u90fd\u55b6\u696d\u90e8", ""},
			{"uuid", "0b2f1a3c-9d1e-4c1b-8f0a-3f3e5d6c7b8a", ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				scimID := createUser(t, tc.userName, tc.email)
				link, usr := getUser(t, scimID)
				assertValidName(t, usr.Metadata.Name)
				assertValidName(t, link.Metadata.Name)
				assert.Equal(t, tc.email, usr.Spec.Email)
				assert.NoError(t, apivalidation.ValidateName(
					fmt.Sprintf("%s-%s", usr.Metadata.Name, utilrand.GetRandomStringLowercase(6)), 0, 0))
				assertFound(t, srv.getUserPrefix(dp), "userName", tc.userName, scimID)

				for _, userName := range []string{tc.userName, strings.ToUpper(tc.userName)} {
					w := postUser(userName, tc.email)
					assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
				}

				grpID := createGroup(t, utilrand.GetRandomStringCanonical(8), scimID)
				_, grp := getGroup(t, grpID)
				_, usr = getUser(t, scimID)
				assert.Equal(t, []string{grp.Metadata.Name}, usr.Spec.Groups)

				w := request(http.MethodPatch, srv.getUserPrefix(dp)+"/"+scimID,
					`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"False"}]}`)
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				_, usr = getUser(t, scimID)
				assert.True(t, usr.Spec.IsDisabled)

				w = request(http.MethodPut, srv.getUserPrefix(dp)+"/"+scimID,
					fmt.Sprintf(`{"userName":%q,"displayName":"Updated","active":true}`, tc.userName))
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				_, nUsr := getUser(t, scimID)
				assert.Equal(t, usr.Metadata.Name, nUsr.Metadata.Name)
				assert.Equal(t, "Updated", nUsr.Metadata.DisplayName)
				assert.False(t, nUsr.Spec.IsDisabled)

				w = request(http.MethodDelete, srv.getUserPrefix(dp)+"/"+scimID, "")
				require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
				_, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
				assert.True(t, grpcerr.IsNotFound(err))

				createUser(t, tc.userName, tc.email)
			})
		}
	})

	t.Run("SimilarUsers", func(t *testing.T) {
		names := map[string]struct{}{}
		for _, userName := range []string{
			"mary_ann@contoso.com",
			"mary.ann@contoso.com",
			"maximiliane.von.hohenstein@contoso.example.com",
			"maximiliane.von.hohenstein@fabrikam.example.com",
			"maximiliane_von_hohenstein@contoso.example.com",
		} {
			_, usr := getUser(t, createUser(t, userName, ""))
			names[usr.Metadata.Name] = struct{}{}
		}
		assert.Len(t, names, 5)
	})

	t.Run("LinkExistingUser", func(t *testing.T) {
		email := "existing.user.with.long.name@contoso.example.com"
		name := utilrand.GetRandomStringCanonical(8)
		usr, err := coreSrv.CreateUser(t.Context(), &corev1.User{
			Metadata: &metav1.Metadata{Name: name},
			Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN, Email: email},
		})
		require.NoError(t, err)

		link, linked := getUser(t, createUser(t, "existing_"+email, email))
		assertValidName(t, link.Metadata.Name)
		assert.Equal(t, usr.Metadata.Uid, linked.Metadata.Uid)
		assert.Equal(t, name, linked.Metadata.Name)
	})

	t.Run("Groups", func(t *testing.T) {
		for _, tc := range []struct {
			name, displayName string
		}{
			{"underscore", "Sales_EMEA"},
			{"from41To54", "SG Global Engineering Platform Readers"},
			{"over54", "SG - Global Engineering Platform and Infrastructure Administrators (Production)"},
			{"over100", strings.Repeat("Engineering \u6771\u4eac ", 20)},
			{"noLetters", "\U0001F600"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				aliceID := createUser(t, utilrand.GetRandomStringCanonical(8), "")
				bobID := createUser(t, utilrand.GetRandomStringCanonical(8), "")
				grpID := createGroup(t, tc.displayName, aliceID)
				link, grp := getGroup(t, grpID)
				assertValidName(t, grp.Metadata.Name)
				assertValidName(t, link.Metadata.Name)
				assertFound(t, srv.getGroupPrefix(dp), "displayName", tc.displayName, grpID)
				assert.True(t, strings.HasPrefix(tc.displayName, grp.Metadata.DisplayName))

				_, err := coreSrv.UpdateGroup(t.Context(), grp)
				assert.NoError(t, err)

				for _, displayName := range []string{tc.displayName, strings.ToUpper(tc.displayName)} {
					w := postGroup(displayName)
					assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
				}

				w := patchGroup(grpID, addMemberOp(bobID))
				require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
				for _, id := range []string{aliceID, bobID} {
					_, usr := getUser(t, id)
					assert.Equal(t, []string{grp.Metadata.Name}, usr.Spec.Groups)
				}

				w = patchGroup(grpID, fmt.Sprintf(`{"op":"Remove","path":"members[value eq \"%s\"]"}`, aliceID))
				require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
				_, alice := getUser(t, aliceID)
				assert.Empty(t, alice.Spec.Groups)

				w = request(http.MethodDelete, srv.getGroupPrefix(dp)+"/"+grpID, "")
				require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
				_, bob := getUser(t, bobID)
				assert.Empty(t, bob.Spec.Groups)

				createGroup(t, tc.displayName)
			})
		}
	})

	t.Run("RequiredAttributes", func(t *testing.T) {
		for _, value := range []string{"", "  "} {
			w := postUser(value, "")
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			w = postGroup(value)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		}
	})

	t.Run("ConcurrentCreates", func(t *testing.T) {
		const count = 6
		codes := make([]int, count)
		var wg sync.WaitGroup
		for i := range count {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = postUser("concurrent_user_with_long_name@contoso.example.com", "").Code
			}()
		}
		wg.Wait()

		created := 0
		for _, code := range codes {
			if code == http.StatusCreated {
				created++
			}
		}
		assert.Equal(t, 1, created, "%v", codes)
	})

	t.Run("ExistingUserLinks", func(t *testing.T) {
		userName := "Existing.Linked.User@contoso.example.com"
		name := fmt.Sprintf("%s-%s", dp.Status.Id, slug.Make(userName))
		require.Greater(t, len(name), 40)
		usr, err := coreSrv.CreateUser(t.Context(), &corev1.User{
			Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
			Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN, Email: strings.ToLower(userName)},
		})
		require.NoError(t, err)
		attrs, err := pbutils.MapToStruct(map[string]any{"userName": userName})
		require.NoError(t, err)
		link, err := srv.octeliumC.EnterpriseC().CreateDirectoryProviderUser(t.Context(), &enterprisev1.DirectoryProviderUser{
			Metadata: &metav1.Metadata{Name: name},
			Spec:     &enterprisev1.DirectoryProviderUser_Spec{},
			Status: &enterprisev1.DirectoryProviderUser_Status{
				DirectoryProviderRef: umetav1.GetObjectReference(dp),
				UserRef:              umetav1.GetObjectReference(usr),
				Attrs:                attrs,
			},
		})
		require.NoError(t, err)

		for _, val := range []string{userName, strings.ToLower(userName)} {
			w := postUser(val, userName)
			assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
		}

		w := request(http.MethodPatch, srv.getUserPrefix(dp)+"/"+link.Metadata.Uid,
			`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"False"}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		nLink, nUsr := getUser(t, link.Metadata.Uid)
		assert.Equal(t, name, nLink.Metadata.Name)
		assert.Equal(t, usr.Metadata.Name, nUsr.Metadata.Name)
		assert.True(t, nUsr.Spec.IsDisabled)
	})

	t.Run("ExistingGroups", func(t *testing.T) {
		assertRenamed := func(t *testing.T, grpID, uid, linkName string, memberIDs ...string) {
			t.Helper()
			link, grp := getGroup(t, grpID)
			assertValidName(t, grp.Metadata.Name)
			assert.Equal(t, uid, grp.Metadata.Uid)
			assert.Equal(t, linkName, link.Metadata.Name)
			assert.Equal(t, grp.Metadata.Name, link.Status.GroupRef.Name)
			for _, id := range memberIDs {
				_, usr := getUser(t, id)
				assert.Equal(t, []string{grp.Metadata.Name}, usr.Spec.Groups)
			}
		}

		t.Run("Patch", func(t *testing.T) {
			displayName := "SG Existing Engineering Patch Group"
			grpID := createOldGroup(t, displayName)
			link, grp := getGroup(t, grpID)
			usrID := createUser(t, utilrand.GetRandomStringCanonical(8), "")

			w := postGroup(displayName)
			assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
			w = postGroup(strings.ToLower(displayName))
			assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())

			w = patchGroup(grpID, addMemberOp(usrID))
			require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			assertRenamed(t, grpID, grp.Metadata.Uid, link.Metadata.Name, usrID)

			_, grp = getGroup(t, grpID)
			w = patchGroup(grpID, `{"op":"Replace","value":{"displayName":"Renamed"}}`)
			require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			_, nGrp := getGroup(t, grpID)
			assert.Equal(t, grp.Metadata.Name, nGrp.Metadata.Name)
			assert.Equal(t, "Renamed", nGrp.Metadata.DisplayName)

			w = postGroup(displayName)
			assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())

			w = request(http.MethodDelete, srv.getGroupPrefix(dp)+"/"+grpID, "")
			require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			_, usr := getUser(t, usrID)
			assert.Empty(t, usr.Spec.Groups)
			createGroup(t, displayName)
		})

		t.Run("Put", func(t *testing.T) {
			displayName := "SG Existing Engineering Replaced Group"
			createGroup(t, "Short")
			grpID := createOldGroup(t, displayName)
			link, grp := getGroup(t, grpID)
			usrID := createUser(t, utilrand.GetRandomStringCanonical(8), "")

			w := request(http.MethodPut, srv.getGroupPrefix(dp)+"/"+grpID,
				fmt.Sprintf(`{"displayName":"Short","members":[{"value":%q}]}`, usrID))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assertRenamed(t, grpID, grp.Metadata.Uid, link.Metadata.Name, usrID)
		})

		t.Run("Concurrent", func(t *testing.T) {
			grpID := createOldGroup(t, "SG Existing Engineering Busy Group")
			link, grp := getGroup(t, grpID)
			usrIDs := make([]string, 8)
			for i := range usrIDs {
				usrIDs[i] = createUser(t, utilrand.GetRandomStringCanonical(8), "")
			}

			codes := make([]int, len(usrIDs))
			var wg sync.WaitGroup
			for i, id := range usrIDs {
				wg.Add(1)
				go func() {
					defer wg.Done()
					codes[i] = patchGroup(grpID, addMemberOp(id)).Code
				}()
			}
			wg.Wait()
			for _, code := range codes {
				assert.Equal(t, http.StatusNoContent, code)
			}
			assertRenamed(t, grpID, grp.Metadata.Uid, link.Metadata.Name, usrIDs...)
		})

		t.Run("Delete", func(t *testing.T) {
			displayName := "SG Existing Engineering Delete Group"
			grpID := createOldGroup(t, displayName)
			_, grp := getGroup(t, grpID)
			w := request(http.MethodDelete, srv.getGroupPrefix(dp)+"/"+grpID, "")
			require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			_, err := srv.octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: grp.Metadata.Uid})
			assert.True(t, grpcerr.IsNotFound(err))
			createGroup(t, displayName)
		})
	})
}

type deletedTestClient struct {
	octeliumc.ClientInterface
	coreC *deletedTestCoreClient
}

func (c *deletedTestClient) CoreC() rcorev1.ResourceServiceClient {
	return c.coreC
}

type deletedTestCoreClient struct {
	rcorev1.ResourceServiceClient
	beforeGetUser    func()
	afterDeleteGroup func()
}

func (c *deletedTestCoreClient) GetUser(ctx context.Context, in *rmetav1.GetOptions, opts ...grpc.CallOption) (*corev1.User, error) {
	if c.beforeGetUser != nil {
		c.beforeGetUser()
	}
	return c.ResourceServiceClient.GetUser(ctx, in, opts...)
}

func (c *deletedTestCoreClient) DeleteGroup(ctx context.Context, in *rmetav1.DeleteOptions, opts ...grpc.CallOption) (*rmetav1.OperationResult, error) {
	ret, err := c.ResourceServiceClient.DeleteGroup(ctx, in, opts...)
	if err == nil && c.afterDeleteGroup != nil {
		c.afterDeleteGroup()
	}
	return ret, err
}

func TestSCIMDeletedResources(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	octeliumC := srv.octeliumC
	coreC := &deletedTestCoreClient{ResourceServiceClient: octeliumC.CoreC()}
	srv.octeliumC = &deletedTestClient{ClientInterface: octeliumC, coreC: coreC}
	usrPrefix := srv.getUserPrefix(dp)
	grpPrefix := srv.getGroupPrefix(dp)

	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	patchBody := func(op string) string {
		return fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[%s]}`, op)
	}
	create := func(t *testing.T, prefix, body string) string {
		t.Helper()
		w := request(http.MethodPost, prefix, body)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var res resourceCommon
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		return res.ID
	}
	getUser := func(t *testing.T, scimID string) *corev1.User {
		t.Helper()
		link, err := octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimID})
		require.NoError(t, err)
		usr, err := octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: link.Status.UserRef.Uid})
		require.NoError(t, err)
		return usr
	}
	getGroup := func(t *testing.T, scimID string) *corev1.Group {
		t.Helper()
		link, err := octeliumC.EnterpriseC().GetDirectoryProviderGroup(t.Context(), &rmetav1.GetOptions{Uid: scimID})
		require.NoError(t, err)
		grp, err := octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: link.Status.GroupRef.Uid})
		require.NoError(t, err)
		return grp
	}
	assertNotFound := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
		var res responseError
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		assert.Equal(t, "404", res.Status)
		assert.Equal(t, []string{"urn:ietf:params:scim:api:messages:2.0:Error"}, res.Schemas)
	}

	for _, kind := range []struct {
		name       string
		prefix     string
		attr       string
		patchOp    string
		getCore    func(t *testing.T, scimID string) umetav1.ResourceObjectI
		deleteCore func(ctx context.Context, in *rmetav1.DeleteOptions, opts ...grpc.CallOption) (*rmetav1.OperationResult, error)
		deleteLink func(ctx context.Context, in *rmetav1.DeleteOptions, opts ...grpc.CallOption) (*rmetav1.OperationResult, error)
	}{
		{
			name:    "Users",
			prefix:  usrPrefix,
			attr:    "userName",
			patchOp: `{"op":"Replace","path":"active","value":"False"}`,
			getCore: func(t *testing.T, scimID string) umetav1.ResourceObjectI {
				return getUser(t, scimID)
			},
			deleteCore: octeliumC.CoreC().DeleteUser,
			deleteLink: octeliumC.EnterpriseC().DeleteDirectoryProviderUser,
		},
		{
			name:    "Groups",
			prefix:  grpPrefix,
			attr:    "displayName",
			patchOp: `{"op":"Replace","value":{"displayName":"Changed"}}`,
			getCore: func(t *testing.T, scimID string) umetav1.ResourceObjectI {
				return getGroup(t, scimID)
			},
			deleteCore: octeliumC.CoreC().DeleteGroup,
			deleteLink: octeliumC.EnterpriseC().DeleteDirectoryProviderGroup,
		},
	} {
		t.Run(kind.name, func(t *testing.T) {
			value := utilrand.GetRandomStringCanonical(8)
			body := fmt.Sprintf(`{%q:%q}`, kind.attr, value)
			scimID := create(t, kind.prefix, body)
			path := kind.prefix + "/" + scimID
			old := kind.getCore(t, scimID).GetMetadata()

			_, err := kind.deleteCore(t.Context(), &rmetav1.DeleteOptions{Uid: old.Uid})
			require.NoError(t, err)
			assertNotFound(t, request(http.MethodPut, path, body))
			assertNotFound(t, request(http.MethodPatch, path, patchBody(kind.patchOp)))

			_, err = kind.deleteLink(t.Context(), &rmetav1.DeleteOptions{Uid: scimID})
			require.NoError(t, err)
			assertNotFound(t, request(http.MethodGet, path, ""))
			assertNotFound(t, request(http.MethodPut, path, body))
			w := request(http.MethodPatch, path, patchBody(kind.patchOp))
			assertNotFound(t, w)
			assert.NotContains(t, w.Body.String(), "User not found")
			w = request(http.MethodDelete, path, "")
			assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())

			newID := create(t, kind.prefix, body)
			assert.NotEqual(t, scimID, newID)
			cur := kind.getCore(t, newID).GetMetadata()
			assert.Equal(t, old.Name, cur.Name)
			assert.NotEqual(t, old.Uid, cur.Uid)
			assertNotFound(t, request(http.MethodGet, path, ""))
			w = request(http.MethodGet, kind.prefix+"/"+newID, "")
			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			w = request(http.MethodPost, kind.prefix, body)
			assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
		})
	}

	t.Run("Members", func(t *testing.T) {
		usrBody := `{"userName":"deleted.member@example.com"}`
		usrID := create(t, usrPrefix, usrBody)
		grpID := create(t, grpPrefix, fmt.Sprintf(`{"displayName":"Deleted Members","members":[{"value":%q}]}`, usrID))
		grpName := getGroup(t, grpID).Metadata.Name
		usr := getUser(t, usrID)
		require.Equal(t, []string{grpName}, usr.Spec.Groups)
		_, err := octeliumC.CoreC().DeleteUser(t.Context(), &rmetav1.DeleteOptions{Uid: usr.Metadata.Uid})
		require.NoError(t, err)
		_, err = octeliumC.EnterpriseC().DeleteDirectoryProviderUser(t.Context(), &rmetav1.DeleteOptions{Uid: usrID})
		require.NoError(t, err)

		addMember := func(memberID string) *httptest.ResponseRecorder {
			return request(http.MethodPatch, grpPrefix+"/"+grpID,
				patchBody(fmt.Sprintf(`{"op":"Add","path":"members","value":[{"value":%q}]}`, memberID)))
		}
		assert.Equal(t, http.StatusNoContent, addMember(usrID).Code)
		newID := create(t, usrPrefix, usrBody)
		assert.Empty(t, getUser(t, newID).Spec.Groups)
		w := addMember(newID)
		assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assert.Equal(t, []string{grpName}, getUser(t, newID).Spec.Groups)
	})

	t.Run("LinkRemovedDuringUserDelete", func(t *testing.T) {
		email := "deleted.linked@example.com"
		_, err := octeliumC.CoreC().CreateUser(t.Context(), &corev1.User{
			Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
			Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN, Email: email},
			Status:   &corev1.User_Status{},
		})
		require.NoError(t, err)
		scimID := create(t, usrPrefix, fmt.Sprintf(`{"userName":%q,"emails":[{"value":%q,"primary":true}]}`, email, email))
		usr := getUser(t, scimID)

		isRemoved := false
		coreC.beforeGetUser = func() {
			coreC.beforeGetUser = nil
			_, err := octeliumC.CoreC().DeleteUser(t.Context(), &rmetav1.DeleteOptions{Uid: usr.Metadata.Uid})
			assert.NoError(t, err)
			_, err = octeliumC.EnterpriseC().DeleteDirectoryProviderUser(t.Context(), &rmetav1.DeleteOptions{Uid: scimID})
			assert.NoError(t, err)
			isRemoved = true
		}
		w := request(http.MethodDelete, usrPrefix+"/"+scimID, "")
		assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assert.True(t, isRemoved)
	})

	t.Run("LinkRemovedDuringGroupDelete", func(t *testing.T) {
		scimID := create(t, grpPrefix, `{"displayName":"Deleted During Delete"}`)

		isRemoved := false
		coreC.afterDeleteGroup = func() {
			coreC.afterDeleteGroup = nil
			_, err := octeliumC.EnterpriseC().DeleteDirectoryProviderGroup(t.Context(), &rmetav1.DeleteOptions{Uid: scimID})
			assert.NoError(t, err)
			isRemoved = true
		}
		w := request(http.MethodDelete, grpPrefix+"/"+scimID, "")
		assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assert.True(t, isRemoved)
	})
}

type temporaryErrorTestClient struct {
	octeliumc.ClientInterface
	err error
}

func (c *temporaryErrorTestClient) EnterpriseC() renterprisev1.ResourceServiceClient {
	return &temporaryErrorTestEnterpriseClient{ResourceServiceClient: c.ClientInterface.EnterpriseC(), err: c.err}
}

type temporaryErrorTestEnterpriseClient struct {
	renterprisev1.ResourceServiceClient
	err error
}

func (c *temporaryErrorTestEnterpriseClient) GetDirectoryProviderUser(ctx context.Context, in *rmetav1.GetOptions, opts ...grpc.CallOption) (*enterprisev1.DirectoryProviderUser, error) {
	if c.err != nil {
		return nil, c.err
	}
	return c.ResourceServiceClient.GetDirectoryProviderUser(ctx, in, opts...)
}

func TestSCIMTemporaryErrors(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	octeliumC := &temporaryErrorTestClient{ClientInterface: srv.octeliumC}
	srv.octeliumC = octeliumC

	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	create := func(t *testing.T, path, body string) string {
		t.Helper()
		w := request(http.MethodPost, path, body)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var res resourceCommon
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		return path + "/" + res.ID
	}

	usr := create(t, srv.getUserPrefix(dp), `{"userName":"alice","active":true}`)
	grp := create(t, srv.getGroupPrefix(dp), `{"displayName":"Engineering"}`)
	usrID := usr[strings.LastIndex(usr, "/")+1:]

	for _, tc := range []struct {
		name, method, path, body string
		want                     int
	}{
		{"GetUser", http.MethodGet, usr, "", http.StatusOK},
		{"PutUser", http.MethodPut, usr, `{"userName":"alice","active":true}`, http.StatusOK},
		{"PatchUser", http.MethodPatch, usr, `{"Operations":[{"op":"replace","path":"active","value":false}]}`, http.StatusOK},
		{"AddMember", http.MethodPatch, grp, fmt.Sprintf(`{"Operations":[{"op":"add","path":"members","value":[{"value":%q}]}]}`, usrID), http.StatusNoContent},
		{"DeleteUser", http.MethodDelete, usr, "", http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, code := range []codes.Code{codes.DeadlineExceeded, codes.Canceled} {
				octeliumC.err = status.Error(code, "private database password")
				w := request(tc.method, tc.path, tc.body)
				require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
				assert.Equal(t, "application/scim+json", w.Header().Get("Content-Type"))
				var body responseError
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
				assert.Equal(t, "503", body.Status)
				assert.Equal(t, []string{"urn:ietf:params:scim:api:messages:2.0:Error"}, body.Schemas)
				assert.NotContains(t, body.Detail, "password")
			}

			octeliumC.err = nil
			w := request(tc.method, tc.path, tc.body)
			assert.Equal(t, tc.want, w.Code, w.Body.String())
		})
	}
}

func TestSCIMErrorResponses(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	octeliumC := &temporaryErrorTestClient{ClientInterface: srv.octeliumC}
	srv.octeliumC = octeliumC

	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	create := func(t *testing.T, path, body string) string {
		t.Helper()
		w := request(http.MethodPost, path, body)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var res resourceCommon
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		return path + "/" + res.ID
	}
	assertError := func(t *testing.T, w *httptest.ResponseRecorder, status int, scimType, detail string) {
		t.Helper()
		require.Equal(t, status, w.Code, w.Body.String())
		assert.Equal(t, "application/scim+json", w.Header().Get("Content-Type"))
		doc := map[string]any{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &doc))
		want := map[string]any{
			"schemas": []any{"urn:ietf:params:scim:api:messages:2.0:Error"},
			"status":  fmt.Sprint(status),
			"detail":  detail,
		}
		if scimType != "" {
			want["scimType"] = scimType
		}
		assert.Equal(t, want, doc)
	}

	usrs := srv.getUserPrefix(dp)
	grps := srv.getGroupPrefix(dp)
	aliceBody := `{"userName":"alice","active":true,"emails":[{"value":"alice@example.com","type":"work","primary":true}]}`
	usr := create(t, usrs, aliceBody)
	create(t, usrs, `{"userName":"bob","active":true,"emails":[{"value":"bob@example.com","type":"work","primary":true}]}`)
	grp := create(t, grps, `{"displayName":"Engineering"}`)

	tooLarge := strings.Repeat(" ", (1<<20)+1)
	patch := func(op string) string {
		return fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[%s]}`, op)
	}
	tooMany := patch(strings.TrimSuffix(strings.Repeat(`{"op":"replace","path":"externalId","value":"1"},`, 1001), ","))
	filter := func(val string) string {
		return "?" + url.Values{"filter": {val}}.Encode()
	}

	for _, tc := range []struct {
		name, method, path, body string
		status                   int
		scimType, detail         string
	}{
		{"CreateUserDuplicate", http.MethodPost, usrs, aliceBody, http.StatusConflict, "uniqueness", "Resource already exists"},
		{"CreateUserNoUserName", http.MethodPost, usrs, `{"active":true}`, http.StatusBadRequest, "invalidValue", "userName is required"},
		{"CreateUserInvalidJSON", http.MethodPost, usrs, `{`, http.StatusBadRequest, "invalidSyntax", "Invalid request body"},
		{"CreateUserInvalidType", http.MethodPost, usrs, `{"userName":1}`, http.StatusBadRequest, "invalidSyntax", "Invalid request body"},
		{"CreateUserTooLarge", http.MethodPost, usrs, tooLarge, http.StatusRequestEntityTooLarge, "", "Request body is too large"},
		{"UpdateUserInvalidJSON", http.MethodPut, usr, `{`, http.StatusBadRequest, "invalidSyntax", "Invalid request body"},
		{"UpdateUserTooLarge", http.MethodPut, usr, tooLarge, http.StatusRequestEntityTooLarge, "", "Request body is too large"},
		{"UpdateUserEmailInUse", http.MethodPut, usr, `{"userName":"alice","active":true,"emails":[{"value":"bob@example.com","primary":true}]}`,
			http.StatusBadRequest, "", "A value is invalid or already in use"},
		{"PatchUserInvalidJSON", http.MethodPatch, usr, `{`, http.StatusBadRequest, "invalidSyntax", "Invalid request body"},
		{"PatchUserTooLarge", http.MethodPatch, usr, tooLarge, http.StatusRequestEntityTooLarge, "", "Request body is too large"},
		{"PatchUserNoOperations", http.MethodPatch, usr, patch(""), http.StatusBadRequest, "invalidSyntax", "No Operations found"},
		{"PatchUserTooManyOperations", http.MethodPatch, usr, tooMany, http.StatusBadRequest, "", "Too many Operations found"},
		{"PatchUserInvalidOperation", http.MethodPatch, usr, patch(`{"op":"move","path":"active","value":true}`),
			http.StatusBadRequest, "invalidSyntax", "Invalid patch operation type"},
		{"PatchUserInvalidActive", http.MethodPatch, usr, patch(`{"op":"replace","path":"active","value":"maybe"}`),
			http.StatusBadRequest, "invalidValue", "active must be a boolean"},
		{"PatchUserInvalidDisplayName", http.MethodPatch, usr, patch(`{"op":"replace","path":"displayName","value":1}`),
			http.StatusBadRequest, "invalidValue", "displayName must be a string"},
		{"PatchUserEmailInUse", http.MethodPatch, usr, patch(`{"op":"replace","path":"emails[type eq \"work\"].value","value":"bob@example.com"}`),
			http.StatusBadRequest, "", "A value is invalid or already in use"},
		{"ListUserUnsupportedFilter", http.MethodGet, usrs + filter(`userName sw "a"`), "", http.StatusBadRequest, "invalidFilter", "Unsupported filter"},

		{"CreateGroupDuplicate", http.MethodPost, grps, `{"displayName":"Engineering"}`, http.StatusConflict, "uniqueness", "Resource already exists"},
		{"CreateGroupNoDisplayName", http.MethodPost, grps, `{"externalId":"1"}`, http.StatusBadRequest, "invalidValue", "displayName is required"},
		{"CreateGroupInvalidJSON", http.MethodPost, grps, `{`, http.StatusBadRequest, "invalidSyntax", "Invalid request body"},
		{"CreateGroupTooLarge", http.MethodPost, grps, tooLarge, http.StatusRequestEntityTooLarge, "", "Request body is too large"},
		{"UpdateGroupInvalidJSON", http.MethodPut, grp, `{`, http.StatusBadRequest, "invalidSyntax", "Invalid request body"},
		{"UpdateGroupTooLarge", http.MethodPut, grp, tooLarge, http.StatusRequestEntityTooLarge, "", "Request body is too large"},
		{"UpdateGroupInvalidMembers", http.MethodPut, grp, `{"displayName":"Engineering","members":[{"value":"alice"}]}`,
			http.StatusBadRequest, "invalidValue", "No valid member UID found"},
		{"PatchGroupInvalidJSON", http.MethodPatch, grp, `{`, http.StatusBadRequest, "invalidSyntax", "Invalid request body"},
		{"PatchGroupTooLarge", http.MethodPatch, grp, tooLarge, http.StatusRequestEntityTooLarge, "", "Request body is too large"},
		{"PatchGroupNoOperations", http.MethodPatch, grp, patch(""), http.StatusBadRequest, "invalidSyntax", "No Operations found"},
		{"PatchGroupTooManyOperations", http.MethodPatch, grp, tooMany, http.StatusBadRequest, "", "Too many Operations found"},
		{"PatchGroupInvalidOperation", http.MethodPatch, grp, patch(`{"op":"move","path":"members"}`),
			http.StatusBadRequest, "invalidSyntax", "Invalid patch operation type"},
		{"PatchGroupInvalidDisplayName", http.MethodPatch, grp, patch(`{"op":"replace","path":"displayName","value":1}`),
			http.StatusBadRequest, "invalidValue", "displayName must be a string"},
		{"PatchGroupInvalidMember", http.MethodPatch, grp, patch(`{"op":"add","path":"members","value":[{"value":"alice"}]}`),
			http.StatusBadRequest, "invalidValue", "Invalid member UID"},
		{"ListGroupUnsupportedFilter", http.MethodGet, grps + filter(`displayName sw "a"`), "", http.StatusBadRequest, "invalidFilter", "Unsupported filter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertError(t, request(tc.method, tc.path, tc.body), tc.status, tc.scimType, tc.detail)
		})
	}

	t.Run("MalformedID", func(t *testing.T) {
		for _, tc := range []struct {
			path, putBody, patchBody string
		}{
			{usrs, aliceBody, patch(`{"op":"replace","path":"active","value":false}`)},
			{grps, `{"displayName":"Engineering"}`, patch(`{"op":"replace","path":"displayName","value":"Sales"}`)},
		} {
			for _, id := range []string{"00919288221112222", "alice", strings.ToUpper(vutils.UUIDv4()), ""} {
				for method, body := range map[string]string{
					http.MethodGet: "", http.MethodPut: tc.putBody, http.MethodPatch: tc.patchBody,
				} {
					want := request(method, tc.path+"/"+vutils.UUIDv4(), body)
					require.Equal(t, http.StatusNotFound, want.Code, want.Body.String())
					w := request(method, tc.path+"/"+id, body)
					assert.Equal(t, http.StatusNotFound, w.Code, "%s %q", method, id)
					assert.Equal(t, want.Body.String(), w.Body.String())
				}
				assertError(t, request(http.MethodDelete, tc.path+"/"+id, ""), http.StatusNotFound, "", "Resource not found")
			}
		}
		assert.Equal(t, http.StatusOK, request(http.MethodGet, usr, "").Code)
		assert.Equal(t, http.StatusOK, request(http.MethodGet, grp, "").Code)
	})

	t.Run("CreateGroupRenamedDuplicate", func(t *testing.T) {
		w := request(http.MethodPatch, grp, patch(`{"op":"replace","path":"displayName","value":"Research"}`))
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assertError(t, request(http.MethodPost, grps, `{"displayName":"Research"}`),
			http.StatusConflict, "uniqueness", "Group is already created")
	})

	t.Run("ConcurrentCreateUser", func(t *testing.T) {
		octeliumC.err = status.Error(codes.NotFound, "not found")
		w := request(http.MethodPost, usrs, aliceBody)
		octeliumC.err = nil
		assertError(t, w, http.StatusConflict, "uniqueness", "Resource already exists")
		assert.Equal(t, http.StatusOK, request(http.MethodGet, usr, "").Code)
	})
}
