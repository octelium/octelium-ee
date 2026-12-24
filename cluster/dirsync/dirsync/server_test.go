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
	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/enterprise"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/tests"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	utils_types "github.com/octelium/octelium/pkg/utils/types"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

	apiSrv := enterprise.NewServer(srv.octeliumC)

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
		{codes.Canceled, http.StatusBadRequest},
		{codes.DeadlineExceeded, http.StatusBadRequest},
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
}

func newSCIMPatchTestServer(t *testing.T) (*server, http.Handler, *enterprisev1.DirectoryProvider) {
	t.Helper()
	tst, err := otests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })
	srv, err := newServer(t.Context(), tst.C.OcteliumC)
	require.NoError(t, err)
	api := enterprise.NewServer(tst.C.OcteliumC)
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
