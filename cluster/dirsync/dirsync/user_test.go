// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package dirsync

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/gorilla/mux"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/middlewares"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/admin"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	utils_types "github.com/octelium/octelium/pkg/utils/types"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestUser(t *testing.T) {
	ctx := context.Background()

	tst, err := otests.Initialize(nil)
	assert.Nil(t, err, "%+v", err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	fakeC := tst.C

	srv, err := newServer(ctx, fakeC.OcteliumC)
	assert.Nil(t, err)

	idp, err := fakeC.OcteliumC.EnterpriseC().CreateDirectoryProvider(ctx, &enterprisev1.DirectoryProvider{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &enterprisev1.DirectoryProvider_Spec{
			Type: &enterprisev1.DirectoryProvider_Spec_Scim{
				Scim: &enterprisev1.DirectoryProvider_Spec_SCIM{},
			},
		},
		Status: &enterprisev1.DirectoryProvider_Status{
			Id: utilrand.GetRandomStringCanonical(4),
		},
	})
	assert.Nil(t, err)

	{
		reqURL, _ := url.Parse("http://localhost/scim/v2/Users")
		query := reqURL.Query()
		query.Add("filter", `userName eq "usr1@example.com"`)
		reqURL.RawQuery = query.Encode()

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))
		reqHTTP := httptest.NewRequest("GET", path, nil)

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		w := httptest.NewRecorder()

		srv.handleListUser(w, reqHTTP)

		resp := w.Result()
		bb, err := io.ReadAll(resp.Body)
		assert.Nil(t, err)
		resp.Body.Close()

		res := &responseUserList{}
		err = json.Unmarshal(bb, res)
		assert.Nil(t, err)

		assert.Equal(t, 0, len(res.Resources))
	}

	var usr *corev1.User
	var dpUsr *enterprisev1.DirectoryProviderUser

	{
		reqURL, _ := url.Parse("http://localhost/scim/v2/Users")

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))

		req := &resourceUser{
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
		}

		reqBody, err := json.Marshal(req)
		assert.Nil(t, err)
		reqHTTP := httptest.NewRequest("POST", path, bytes.NewBuffer(reqBody))

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		w := httptest.NewRecorder()

		srv.handleCreateUser(w, reqHTTP)

		resp := w.Result()
		bb, err := io.ReadAll(resp.Body)
		assert.Nil(t, err)
		resp.Body.Close()

		assert.Equal(t, http.StatusCreated, resp.StatusCode)

		res := &resourceUser{}
		err = json.Unmarshal(bb, res)
		assert.Nil(t, err)

		dpUsr, err = srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(ctx, &rmetav1.GetOptions{
			Uid: res.ID,
		})
		assert.Nil(t, err)
		usr, err = srv.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{
			Uid: dpUsr.Status.UserRef.Uid,
		})
		assert.Nil(t, err, "%+v", err)

		scimUsr, err := srv.toUserSCIM(dpUsr)
		assert.Nil(t, err)
		assert.True(t, reflect.DeepEqual(res, scimUsr))

		assert.Equal(t, idp.Metadata.Uid, dpUsr.Status.DirectoryProviderRef.Uid)
		assert.False(t, usr.Spec.IsDisabled)

		{
			reqBody, err := json.Marshal(req)
			assert.Nil(t, err)
			reqHTTP := httptest.NewRequest("POST", path, bytes.NewBuffer(reqBody))

			reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
				DirectoryProvider: idp,
			}))

			w := httptest.NewRecorder()

			srv.handleCreateUser(w, reqHTTP)

			resp := w.Result()

			assert.Equal(t, http.StatusConflict, resp.StatusCode)
		}
	}

	{
		reqURL, _ := url.Parse("http://localhost/scim/v2/Users")
		query := reqURL.Query()
		query.Add("filter", `userName eq "usr1@example.com"`)
		reqURL.RawQuery = query.Encode()

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))
		reqHTTP := httptest.NewRequest("GET", path, nil)

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		w := httptest.NewRecorder()

		srv.handleListUser(w, reqHTTP)

		resp := w.Result()
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		bb, err := io.ReadAll(resp.Body)
		assert.Nil(t, err)
		resp.Body.Close()

		res := &responseUserList{}
		err = json.Unmarshal(bb, res)
		assert.Nil(t, err)

		assert.Equal(t, maxItemsPerPage, res.ItemsPerPage)
		assert.Equal(t, 1, res.StartIndex)
		assert.Equal(t, 1, len(res.Resources))
		assert.Equal(t, res.Resources[0].ID, dpUsr.Metadata.Uid)
	}

	{
		reqURL, _ := url.Parse(fmt.Sprintf("http://localhost/scim/v2/Users/%s", dpUsr.Metadata.Uid))

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))
		reqHTTP := httptest.NewRequest("GET", path, nil)

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		reqHTTP = mux.SetURLVars(reqHTTP, map[string]string{
			"uid": dpUsr.Metadata.Uid,
		})

		w := httptest.NewRecorder()

		srv.handleGetUser(w, reqHTTP)

		resp := w.Result()
		bb, err := io.ReadAll(resp.Body)
		assert.Nil(t, err)
		resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)

		res := &resourceUser{}
		err = json.Unmarshal(bb, res)
		assert.Nil(t, err)

		assert.Equal(t, res.ID, dpUsr.Metadata.Uid)
	}

	{
		reqURL, _ := url.Parse(fmt.Sprintf("http://localhost/scim/v2/Users/%s", dpUsr.Metadata.Uid))

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))

		req := &patchRequest{
			Operations: []patchRequestOperations{
				{
					Op:    "Replace",
					Path:  `userName`,
					Value: "usr1b@example.com",
				},
			},
		}
		reqBody, _ := json.Marshal(req)
		reqHTTP := httptest.NewRequest("PATCH", path, bytes.NewBuffer(reqBody))

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		reqHTTP = mux.SetURLVars(reqHTTP, map[string]string{
			"uid": dpUsr.Metadata.Uid,
		})

		w := httptest.NewRecorder()

		srv.handlePatchUser(w, reqHTTP)

		resp := w.Result()
		bb, err := io.ReadAll(resp.Body)
		assert.Nil(t, err)
		resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)

		res := &resourceUser{}
		err = json.Unmarshal(bb, res)
		assert.Nil(t, err)

		assert.Equal(t, res.ID, dpUsr.Metadata.Uid)
		assert.Equal(t, "usr1b@example.com", res.UserName)

		dpUsr, err = srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(ctx, &rmetav1.GetOptions{
			Uid: res.ID,
		})
		assert.Nil(t, err)
		usr, err = srv.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{
			Uid: dpUsr.Status.UserRef.Uid,
		})
		assert.Nil(t, err)

		scimUsr, err := srv.toUserSCIM(dpUsr)
		assert.Nil(t, err)
		assert.Equal(t, "usr1b@example.com", scimUsr.UserName)
	}

	{
		reqURL, _ := url.Parse(fmt.Sprintf("http://localhost/scim/v2/Users/%s", dpUsr.Metadata.Uid))

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))

		req := &patchRequest{
			Operations: []patchRequestOperations{
				{
					Op:    "Replace",
					Path:  `emails[type eq "work"].value`,
					Value: "workemail1234@example.com",
				},
				{
					Op:    "Replace",
					Path:  `active`,
					Value: false,
				},
			},
		}
		reqBody, _ := json.Marshal(req)
		reqHTTP := httptest.NewRequest("PATCH", path, bytes.NewBuffer(reqBody))

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		reqHTTP = mux.SetURLVars(reqHTTP, map[string]string{
			"uid": dpUsr.Metadata.Uid,
		})

		w := httptest.NewRecorder()

		srv.handlePatchUser(w, reqHTTP)

		resp := w.Result()
		bb, err := io.ReadAll(resp.Body)
		assert.Nil(t, err)
		resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)

		res := &resourceUser{}
		err = json.Unmarshal(bb, res)
		assert.Nil(t, err)

		dpUsr, err = srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(ctx, &rmetav1.GetOptions{
			Uid: res.ID,
		})
		assert.Nil(t, err)
		usr, err = srv.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{
			Uid: dpUsr.Status.UserRef.Uid,
		})
		assert.Nil(t, err)

		assert.Equal(t, res.ID, dpUsr.Metadata.Uid)
		assert.Equal(t, "workemail1234@example.com", res.Emails[0].Value)
		assert.False(t, *res.Active)

		dpUsr, err = srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(ctx, &rmetav1.GetOptions{
			Uid: res.ID,
		})
		assert.Nil(t, err)
		usr, err = srv.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{
			Uid: dpUsr.Status.UserRef.Uid,
		})
		assert.Nil(t, err)
		assert.True(t, usr.Spec.IsDisabled)

		scimUsr, err := srv.toUserSCIM(dpUsr)
		assert.Nil(t, err)
		assert.Equal(t, "usr1b@example.com", scimUsr.UserName)
	}

	{
		reqURL, _ := url.Parse(fmt.Sprintf("http://localhost/scim/v2/Users/%s", dpUsr.Metadata.Uid))

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))

		reqHTTP := httptest.NewRequest("PATCH", path, nil)

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		reqHTTP = mux.SetURLVars(reqHTTP, map[string]string{
			"uid": dpUsr.Metadata.Uid,
		})

		w := httptest.NewRecorder()

		srv.handleDeleteUser(w, reqHTTP)

		resp := w.Result()

		assert.Equal(t, http.StatusNoContent, resp.StatusCode)

		_, err = srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(ctx, &rmetav1.GetOptions{
			Uid: dpUsr.Metadata.Uid,
		})
		assert.NotNil(t, err)
		assert.True(t, grpcerr.IsNotFound(err))

		_, err = srv.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{
			Uid: usr.Metadata.Uid,
		})
		assert.NotNil(t, err)
		assert.True(t, grpcerr.IsNotFound(err))

	}

}

func TestSCIMUserBodyValidationBoundaries(t *testing.T) {
	for _, input := range []string{"", "{", "[]", strings.Repeat("x", (1<<20)+1)} {
		request := httptest.NewRequest(http.MethodPost, "/scim/provider/Users", strings.NewReader(input))
		_, err := (&server{}).unmarshalUserSCIMFromReqBody(request, httptest.NewRecorder())
		assert.Error(t, err)
	}
	request := httptest.NewRequest(http.MethodPost, "/scim/provider/Users", strings.NewReader(`{"externalId":"external"}`))
	value, err := (&server{}).unmarshalUserSCIMFromReqBody(request, httptest.NewRecorder())
	require.NoError(t, err)
	assert.Equal(t, "external", value.ExternalID)
}

type scimPatchTestBody struct {
	io.Reader
	closed bool
}

func (b *scimPatchTestBody) Close() error {
	b.closed = true
	return nil
}

func TestSCIMUserPatchBodyErrors(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	request := func(method, path string, body io.Reader) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, body)
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	w := request(http.MethodPost, srv.getUserPrefix(dp), strings.NewReader(`{"externalId":"patch-user","userName":"patch@example.com","active":true,"emails":[{"value":"patch@example.com","type":"work","primary":true}]}`))
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var scimUsr resourceUser
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimUsr))
	link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimUsr.ID})
	require.NoError(t, err)
	usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: link.Status.UserRef.Uid})
	require.NoError(t, err)
	require.False(t, usr.Spec.IsDisabled)
	patch := `{"Operations":[{"op":"Replace","path":"active","value":false}]}`
	readErr := fmt.Errorf("private transport failure")
	for _, tc := range []struct {
		name   string
		body   io.Reader
		status int
	}{
		{"Oversized", strings.NewReader(patch + strings.Repeat(" ", (1<<20)+1-len(patch))), http.StatusRequestEntityTooLarge},
		{"ReadFailure", iotest.ErrReader(readErr), http.StatusBadRequest},
		{"ReadFailureAfterValidPatch", io.MultiReader(strings.NewReader(patch), iotest.ErrReader(readErr)), http.StatusBadRequest},
		{"WrappedSizeFailure", iotest.ErrReader(fmt.Errorf("body read: %w", &http.MaxBytesError{Limit: 1 << 20})), http.StatusRequestEntityTooLarge},
		{"MalformedJSON", strings.NewReader("{"), http.StatusBadRequest},
		{"ExactLimit", strings.NewReader(patch + strings.Repeat(" ", (1<<20)-len(patch))), http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &scimPatchTestBody{Reader: tc.body}
			w := request(http.MethodPatch, srv.getUserPrefix(dp)+"/"+scimUsr.ID, body)
			assert.True(t, body.closed)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			assert.Equal(t, "application/scim+json", w.Header().Get("Content-Type"))
			updatedUsr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
			require.NoError(t, err)
			updatedLink, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: link.Metadata.Uid})
			require.NoError(t, err)
			if tc.status == http.StatusOK {
				assert.True(t, updatedUsr.Spec.IsDisabled)
				var response resourceUser
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
				require.NotNil(t, response.Active)
				assert.False(t, *response.Active)
				assert.Equal(t, scimUsr.ID, response.ID)
				return
			}
			assert.Equal(t, usr.Metadata.ResourceVersion, updatedUsr.Metadata.ResourceVersion)
			assert.False(t, updatedUsr.Spec.IsDisabled)
			assert.Equal(t, link.Metadata.ResourceVersion, updatedLink.Metadata.ResourceVersion)
			var response responseError
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			assert.Equal(t, fmt.Sprint(tc.status), response.Status)
			assert.Equal(t, []string{"urn:ietf:params:scim:api:messages:2.0:Error"}, response.Schemas)
			assert.NotEmpty(t, response.Detail)
			assert.NotContains(t, response.Detail, readErr.Error())
		})
	}
}

func TestSCIMUserConversionRejectsNullEntries(t *testing.T) {
	srv := &server{}
	dp := &enterprisev1.DirectoryProvider{Status: &enterprisev1.DirectoryProvider_Status{Id: "provider"}}
	for _, tc := range []struct {
		name string
		user *resourceUser
	}{
		{"NilUser", nil},
		{"NullEmail", &resourceUser{Emails: []*resourceUserEmail{nil}}},
		{"TrailingNullEmail", &resourceUser{Emails: []*resourceUserEmail{{Primary: true, Value: "user@example.com"}, nil}}},
		{"NullPhoto", &resourceUser{Photos: []*resourceUserPhoto{nil}}},
		{"TrailingNullPhoto", &resourceUser{Photos: []*resourceUserPhoto{{Primary: true, Value: "https://example.com/avatar.png"}, nil}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NotPanics(t, func() {
				usr, err := srv.getUserFromSCIM(tc.user, dp)
				assert.Error(t, err)
				assert.Nil(t, usr)
			})
		})
	}
}

func TestSCIMUserNestedEntryValidation(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	bodyFor := func(name, fields string, active bool) string {
		if fields != "" {
			fields = "," + fields
		}
		return fmt.Sprintf(`{"externalId":%q,"userName":%q,"active":%t,"displayName":"Nested User"%s}`, name, name, active, fields)
	}
	w := request(http.MethodPost, srv.getUserPrefix(dp), bodyFor("existing@example.com", `"emails":[{"primary":true,"value":"existing@example.com"}]`, true))
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var existing resourceUser
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &existing))
	link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: existing.ID})
	require.NoError(t, err)
	usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: link.Status.UserRef.Uid})
	require.NoError(t, err)
	users, err := srv.octeliumC.CoreC().ListUser(t.Context(), &rmetav1.ListOptions{})
	require.NoError(t, err)
	links, err := srv.octeliumC.EnterpriseC().ListDirectoryProviderUser(t.Context(), &rmetav1.ListOptions{})
	require.NoError(t, err)
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		for i, tc := range []struct {
			name, fields string
		}{
			{"NullEmail", `"emails":[null]`},
			{"LeadingNullEmail", `"emails":[null,{"primary":true,"value":"candidate@example.com"}]`},
			{"TrailingNullEmail", `"emails":[{"primary":true,"value":"candidate@example.com"},null]`},
			{"NullPhoto", `"photos":[null]`},
			{"LeadingNullPhoto", `"photos":[null,{"primary":true,"value":"https://example.com/avatar.png"}]`},
			{"TrailingNullPhoto", `"photos":[{"primary":true,"value":"https://example.com/avatar.png"},null]`},
			{"NullEmailAndPhoto", `"emails":[null],"photos":[null]`},
			{"InvalidEmailType", `"emails":["invalid"]`},
			{"InvalidPhotoType", `"photos":[123]`},
		} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				path := srv.getUserPrefix(dp)
				if method == http.MethodPut {
					path += "/" + existing.ID
				}
				var w *httptest.ResponseRecorder
				require.NotPanics(t, func() {
					w = request(method, path, bodyFor(fmt.Sprintf("candidate%d@example.com", i), tc.fields, false))
				})
				require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
				assert.Equal(t, "application/scim+json", w.Header().Get("Content-Type"))
				var response responseError
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
				assert.Equal(t, "400", response.Status)
				assert.Equal(t, []string{"urn:ietf:params:scim:api:messages:2.0:Error"}, response.Schemas)
				assert.NotEmpty(t, response.Detail)
				updatedUsr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
				require.NoError(t, err)
				assert.True(t, proto.Equal(usr, updatedUsr))
				updatedLink, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: link.Metadata.Uid})
				require.NoError(t, err)
				assert.True(t, proto.Equal(link, updatedLink))
				updatedUsers, err := srv.octeliumC.CoreC().ListUser(t.Context(), &rmetav1.ListOptions{})
				require.NoError(t, err)
				assert.Len(t, updatedUsers.Items, len(users.Items))
				updatedLinks, err := srv.octeliumC.EnterpriseC().ListDirectoryProviderUser(t.Context(), &rmetav1.ListOptions{})
				require.NoError(t, err)
				assert.Len(t, updatedLinks.Items, len(links.Items))
			})
		}
	}

	for i, tc := range []struct {
		name, fields, email, photo string
	}{
		{name: "Omitted"},
		{name: "NullArrays", fields: `"emails":null,"photos":null`},
		{name: "EmptyArrays", fields: `"emails":[],"photos":[]`},
		{
			name:   "ValidEntries",
			fields: `"emails":[{"value":"secondary@example.com"},{"primary":true,"value":"profile@example.com"}],"photos":[{"value":"https://example.com/secondary.png","type":"thumbnail"},{"primary":true,"type":"photo","value":"https://example.com/avatar.png"}]`,
			email:  "profile@example.com",
			photo:  "https://example.com/avatar.png",
		},
	} {
		t.Run("Valid/"+tc.name, func(t *testing.T) {
			body := bodyFor(fmt.Sprintf("valid%d@example.com", i), tc.fields, false)
			w := request(http.MethodPost, srv.getUserPrefix(dp), body)
			require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
			var response resourceUser
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: response.ID})
			require.NoError(t, err)
			usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: link.Status.UserRef.Uid})
			require.NoError(t, err)
			assert.Equal(t, tc.email, usr.Spec.Email)
			assert.Equal(t, tc.photo, usr.Metadata.PicURL)
			assert.True(t, usr.Spec.IsDisabled)
			body = bodyFor(fmt.Sprintf("valid%d@example.com", i), tc.fields, true)
			w = request(http.MethodPut, srv.getUserPrefix(dp)+"/"+response.ID, body)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			updatedUsr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
			require.NoError(t, err)
			assert.False(t, updatedUsr.Spec.IsDisabled)
			assert.Equal(t, tc.email, updatedUsr.Spec.Email)
			assert.Equal(t, tc.photo, updatedUsr.Metadata.PicURL)
		})
	}
}

func TestSCIMStoredUserNullEntriesReturnErrors(t *testing.T) {
	for _, field := range []string{"emails", "photos"} {
		t.Run(field, func(t *testing.T) {
			srv, handler, dp := newSCIMPatchTestServer(t)
			request := func(method, path, body string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, path, strings.NewReader(body))
				r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				return w
			}
			body := `{"externalId":"stored-user","userName":"stored@example.com","active":true,"emails":[{"primary":true,"value":"stored@example.com","type":"work"}],"photos":[{"primary":true,"value":"https://example.com/avatar.png"}]}`
			w := request(http.MethodPost, srv.getUserPrefix(dp), body)
			require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
			var response resourceUser
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: response.ID})
			require.NoError(t, err)
			usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: link.Status.UserRef.Uid})
			require.NoError(t, err)
			attrs, err := pbutils.ConvertToMap(link.Status.Attrs)
			require.NoError(t, err)
			attrs[field] = append(attrs[field].([]any), nil)
			link.Status.Attrs, err = pbutils.MapToStruct(attrs)
			require.NoError(t, err)
			link, err = srv.octeliumC.EnterpriseC().UpdateDirectoryProviderUser(t.Context(), link)
			require.NoError(t, err)
			path := srv.getUserPrefix(dp) + "/" + response.ID
			require.NotPanics(t, func() {
				w = request(http.MethodPatch, path, `{"Operations":[{"op":"Replace","path":"emails[type eq \"work\"].value","value":"changed@example.com"}]}`)
			})
			require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
			var errorResponse responseError
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &errorResponse))
			assert.Equal(t, "500", errorResponse.Status)
			assert.Equal(t, []string{"urn:ietf:params:scim:api:messages:2.0:Error"}, errorResponse.Schemas)
			assert.Equal(t, "Internal error", errorResponse.Detail)
			updatedUsr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
			require.NoError(t, err)
			assert.True(t, proto.Equal(usr, updatedUsr))
			updatedLink, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: link.Metadata.Uid})
			require.NoError(t, err)
			assert.True(t, proto.Equal(link, updatedLink))
			w = request(http.MethodPut, path, body)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			w = request(http.MethodGet, path, "")
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		})
	}
}

func TestSCIMUserPatchCompatibility(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	create := func(body string) (string, string) {
		w := request(http.MethodPost, srv.getUserPrefix(dp), body)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimUsr resourceUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimUsr))
		link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimUsr.ID})
		require.NoError(t, err)
		return scimUsr.ID, link.Status.UserRef.Uid
	}
	getUser := func(uid string) *corev1.User {
		usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: uid})
		require.NoError(t, err)
		return usr
	}

	scimID, usrUID := create(`{"externalId":"compat-user","userName":"compat@example.com","active":true,"displayName":"Before","name":{"givenName":"Old","familyName":"Name"},"emails":[{"value":"compat@example.com","type":"work","primary":true}]}`)
	path := srv.getUserPrefix(dp) + "/" + scimID

	for _, tc := range []struct {
		name     string
		patch    string
		disabled bool
	}{
		{"StringFalse", `{"Operations":[{"op":"Replace","path":"active","value":"False"}]}`, true},
		{"StringTrue", `{"Operations":[{"op":"Replace","path":"active","value":"True"}]}`, false},
		{"NoPathFalse", `{"Operations":[{"op":"replace","value":{"active":false}}]}`, true},
		{"NoPathTrue", `{"Operations":[{"op":"replace","value":{"active":true}}]}`, false},
		{"CaseInsensitivePath", `{"Operations":[{"op":"Replace","path":"Active","value":false}]}`, true},
		{"BooleanTrue", `{"Operations":[{"op":"Replace","path":"active","value":true}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := request(http.MethodPatch, path, tc.patch)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, tc.disabled, getUser(usrUID).Spec.IsDisabled)
			var response resourceUser
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			require.NotNil(t, response.Active)
			assert.Equal(t, !tc.disabled, *response.Active)
		})
	}

	t.Run("NoPathAttributes", func(t *testing.T) {
		w := request(http.MethodPatch, path, `{"Operations":[{"op":"replace","value":{"displayName":"Flag Name","name.givenName":"Flag","name.familyName":"User","externalId":"ignored"}}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		usr := getUser(usrUID)
		assert.Equal(t, "Flag Name", usr.Metadata.DisplayName)
		assert.Equal(t, "Flag", usr.Spec.Info.FirstName)
		assert.Equal(t, "User", usr.Spec.Info.LastName)
		assert.Equal(t, "compat@example.com", usr.Spec.Email)
	})

	t.Run("NamePaths", func(t *testing.T) {
		w := request(http.MethodPatch, path, `{"Operations":[{"op":"Replace","path":"displayName","value":"Path Name"},{"op":"Add","path":"name.givenName","value":"Path"},{"op":"Replace","path":"name.familyName","value":"Person"}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		usr := getUser(usrUID)
		assert.Equal(t, "Path Name", usr.Metadata.DisplayName)
		assert.Equal(t, "Path", usr.Spec.Info.FirstName)
		assert.Equal(t, "Person", usr.Spec.Info.LastName)
	})

	t.Run("NameObject", func(t *testing.T) {
		w := request(http.MethodPatch, path, `{"Operations":[{"op":"replace","path":"name","value":{"givenName":"Object","familyName":"Value"}}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		usr := getUser(usrUID)
		assert.Equal(t, "Object", usr.Spec.Info.FirstName)
		assert.Equal(t, "Value", usr.Spec.Info.LastName)
	})

	t.Run("UnknownAttributes", func(t *testing.T) {
		before := getUser(usrUID)
		w := request(http.MethodPatch, path, `{"Operations":[{"op":"Add","path":"nickName","value":"Babs"},{"op":"Replace","path":"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:employeeNumber","value":"42"}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		after := getUser(usrUID)
		assert.Equal(t, before.Metadata.DisplayName, after.Metadata.DisplayName)
		assert.Equal(t, before.Spec.IsDisabled, after.Spec.IsDisabled)
	})

	for _, tc := range []struct {
		name  string
		patch string
	}{
		{"InvalidActiveString", `{"Operations":[{"op":"Replace","path":"active","value":"maybe"}]}`},
		{"InvalidActiveNumber", `{"Operations":[{"op":"Replace","path":"active","value":0}]}`},
		{"NoPathScalar", `{"Operations":[{"op":"replace","value":false}]}`},
		{"InvalidDisplayName", `{"Operations":[{"op":"replace","path":"displayName","value":1}]}`},
		{"InvalidName", `{"Operations":[{"op":"replace","path":"name","value":"name"}]}`},
		{"InvalidNoPathActive", `{"Operations":[{"op":"replace","value":{"active":"maybe"}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := getUser(usrUID)
			w := request(http.MethodPatch, path, tc.patch)
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			after := getUser(usrUID)
			assert.Equal(t, before.Metadata.ResourceVersion, after.Metadata.ResourceVersion)
		})
	}

	t.Run("AddWorkEmail", func(t *testing.T) {
		scimID, usrUID := create(`{"externalId":"no-email","userName":"no-email","active":true}`)
		assert.Empty(t, getUser(usrUID).Spec.Email)
		w := request(http.MethodPatch, srv.getUserPrefix(dp)+"/"+scimID, `{"Operations":[{"op":"Add","path":"emails[type eq \"work\"].value","value":"added@example.com"}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, "added@example.com", getUser(usrUID).Spec.Email)
		w = request(http.MethodPatch, srv.getUserPrefix(dp)+"/"+scimID, `{"Operations":[{"op":"Replace","path":"emails[type eq \"work\"].value","value":"changed@example.com"}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, "changed@example.com", getUser(usrUID).Spec.Email)
	})
}

func TestSCIMUserListFilterCompatibility(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	w := request(http.MethodPost, srv.getUserPrefix(dp), `{"externalId":"filter-user","userName":"filter@example.com","active":true}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	for _, tc := range []struct {
		filter string
		status int
		count  int
	}{
		{`userName eq "filter@example.com"`, http.StatusOK, 1},
		{`userName Eq "filter@example.com"`, http.StatusOK, 1},
		{`USERNAME EQ "filter@example.com"`, http.StatusOK, 1},
		{` userName  eq  "filter@example.com" `, http.StatusOK, 1},
		{`userName eq filter@example.com`, http.StatusOK, 1},
		{`userName eq "missing@example.com"`, http.StatusOK, 0},
		{`externalId eq "filter-user"`, http.StatusOK, 1},
		{`EXTERNALID eq "filter-user"`, http.StatusOK, 1},
		{`externalId eq "missing-user"`, http.StatusOK, 0},
		{`displayName eq "filter@example.com"`, http.StatusBadRequest, 0},
		{`userName co "filter"`, http.StatusBadRequest, 0},
		{`userName`, http.StatusBadRequest, 0},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			query := url.Values{}
			query.Set("filter", tc.filter)
			w := request(http.MethodGet, srv.getUserPrefix(dp)+"?"+query.Encode(), "")
			require.Equal(t, tc.status, w.Code, w.Body.String())
			if tc.status != http.StatusOK {
				return
			}
			res := &responseUserList{}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), res))
			assert.Len(t, res.Resources, tc.count)
			assert.Equal(t, tc.count, res.TotalResults)
		})
	}
}

func TestSCIMUserEmailCase(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	bodyFor := func(userName, email string) string {
		return fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"externalId":%q,"userName":%q,"active":true,"emails":[{"value":%q,"type":"work","primary":true}]}`,
			userName, userName, email)
	}
	getUserUID := func(t *testing.T, scimID string) string {
		t.Helper()
		link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimID})
		require.NoError(t, err)
		return link.Status.UserRef.Uid
	}
	getUser := func(t *testing.T, scimID string) *corev1.User {
		t.Helper()
		usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: getUserUID(t, scimID)})
		require.NoError(t, err)
		return usr
	}
	assertEmail := func(t *testing.T, body []byte, email string) resourceUser {
		t.Helper()
		var scimUsr resourceUser
		require.NoError(t, json.Unmarshal(body, &scimUsr))
		require.Len(t, scimUsr.Emails, 1)
		assert.Equal(t, email, scimUsr.Emails[0].Value)
		return scimUsr
	}
	create := func(t *testing.T, userName, email string) string {
		t.Helper()
		w := request(http.MethodPost, srv.getUserPrefix(dp), bodyFor(userName, email))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		return assertEmail(t, w.Body.Bytes(), email).ID
	}

	t.Run("Create", func(t *testing.T) {
		for _, tc := range []struct {
			name, email, coreEmail string
		}{
			{"mixed", "Jane.Doe@Contoso.com", "jane.doe@contoso.com"},
			{"upper", "BOB@CONTOSO.COM", "bob@contoso.com"},
			{"lower", "carol@contoso.com", "carol@contoso.com"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				scimID := create(t, tc.email, tc.email)
				assert.Equal(t, tc.coreEmail, getUser(t, scimID).Spec.Email)

				w := request(http.MethodGet, srv.getUserPrefix(dp)+"/"+scimID, "")
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Equal(t, tc.email, assertEmail(t, w.Body.Bytes(), tc.email).UserName)

				query := url.Values{}
				query.Set("filter", fmt.Sprintf(`userName eq "%s"`, tc.email))
				w = request(http.MethodGet, srv.getUserPrefix(dp)+"?"+query.Encode(), "")
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				res := &responseUserList{}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), res))
				require.Len(t, res.Resources, 1)
				assert.Equal(t, scimID, res.Resources[0].ID)
			})
		}
	})

	t.Run("Update", func(t *testing.T) {
		scimID := create(t, "update-user", "update@contoso.com")
		path := srv.getUserPrefix(dp) + "/" + scimID

		w := request(http.MethodPut, path, bodyFor("update-user", "Update.PUT@Contoso.com"))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assertEmail(t, w.Body.Bytes(), "Update.PUT@Contoso.com")
		assert.Equal(t, "update.put@contoso.com", getUser(t, scimID).Spec.Email)

		w = request(http.MethodPatch, path, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[
			{"op":"Replace","path":"displayName","value":"Pvlo"},
			{"op":"Replace","path":"emails[type eq \"work\"].value","value":"TestBcwqnm@test.microsoft.com"},
			{"op":"Replace","path":"name.givenName","value":"Gtfd"},
			{"op":"Replace","path":"name.familyName","value":"Pkqf"},
			{"op":"Replace","path":"externalId","value":"Eqpj"},
			{"op":"Replace","path":"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:employeeNumber","value":"Eqpj"}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assertEmail(t, w.Body.Bytes(), "TestBcwqnm@test.microsoft.com")
		usr := getUser(t, scimID)
		assert.Equal(t, "testbcwqnm@test.microsoft.com", usr.Spec.Email)
		assert.Equal(t, "Pvlo", usr.Metadata.DisplayName)
		assert.Equal(t, "Gtfd", usr.Spec.Info.FirstName)
		assert.Equal(t, "Pkqf", usr.Spec.Info.LastName)

		w = request(http.MethodPatch, path, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"active":false}}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assertEmail(t, w.Body.Bytes(), "TestBcwqnm@test.microsoft.com")
		usr = getUser(t, scimID)
		assert.True(t, usr.Spec.IsDisabled)
		assert.Equal(t, "testbcwqnm@test.microsoft.com", usr.Spec.Email)
	})

	t.Run("LinkExisting", func(t *testing.T) {
		coreSrv, err := admin.NewServer(t.Context(), &admin.Opts{OcteliumC: srv.octeliumC, IsEmbedded: true})
		require.NoError(t, err)
		existing, err := coreSrv.CreateUser(t.Context(), &corev1.User{
			Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
			Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN, Email: "existing@contoso.com"},
		})
		require.NoError(t, err)

		scimID := create(t, "link-user", "Existing@Contoso.com")
		assert.Equal(t, existing.Metadata.Uid, getUserUID(t, scimID))
		assert.Equal(t, "existing@contoso.com", getUser(t, scimID).Spec.Email)
	})

	t.Run("AnotherUserEmail", func(t *testing.T) {
		create(t, "owner-user", "owner@contoso.com")
		scimID := create(t, "other-user", "other@contoso.com")

		w := request(http.MethodPatch, srv.getUserPrefix(dp)+"/"+scimID,
			`{"Operations":[{"op":"Replace","path":"emails[type eq \"work\"].value","value":"Owner@Contoso.com"}]}`)
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		assert.Equal(t, "other@contoso.com", getUser(t, scimID).Spec.Email)
	})

	t.Run("NonASCII", func(t *testing.T) {
		scimID := create(t, "kevin-admin", "kevin-admin@contoso.com")

		for idx, email := range []string{"\u212Aevin-admin@contoso.com", "kevin-adm\u0130n@contoso.com"} {
			require.Equal(t, "kevin-admin@contoso.com", strings.ToLower(email))

			w := request(http.MethodPost, srv.getUserPrefix(dp), bodyFor(fmt.Sprintf("non-ascii-%d", idx), email))
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

			w = request(http.MethodPatch, srv.getUserPrefix(dp)+"/"+scimID,
				fmt.Sprintf(`{"Operations":[{"op":"Replace","path":"emails[type eq \"work\"].value","value":%q}]}`, email))
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Equal(t, "kevin-admin@contoso.com", getUser(t, scimID).Spec.Email)
		}
	})
}

type userRefsTestCoreClient struct {
	rcorev1.ResourceServiceClient
	unavailable string
}

func (c *userRefsTestCoreClient) check(kind string) error {
	if c.unavailable == kind {
		return status.Error(codes.Unavailable, "unavailable")
	}
	return nil
}

func (c *userRefsTestCoreClient) GetPolicy(ctx context.Context, in *rmetav1.GetOptions, opts ...grpc.CallOption) (*corev1.Policy, error) {
	if err := c.check("Policy"); err != nil {
		return nil, err
	}
	return c.ResourceServiceClient.GetPolicy(ctx, in, opts...)
}

func (c *userRefsTestCoreClient) GetIdentityProvider(ctx context.Context, in *rmetav1.GetOptions, opts ...grpc.CallOption) (*corev1.IdentityProvider, error) {
	if err := c.check("IdentityProvider"); err != nil {
		return nil, err
	}
	return c.ResourceServiceClient.GetIdentityProvider(ctx, in, opts...)
}

func TestSCIMUserKeepsAdminSettings(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	octeliumC := srv.octeliumC
	refsC := &userRefsTestCoreClient{ResourceServiceClient: octeliumC.CoreC()}
	srv.octeliumC = &groupTestClient{
		ClientInterface: octeliumC,
		coreC:           &groupTestCoreClient{ResourceServiceClient: refsC},
	}
	adminSrv, err := admin.NewServer(t.Context(), &admin.Opts{OcteliumC: octeliumC, IsEmbedded: true})
	assert.Nil(t, err)

	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	bodyFor := func(name, displayName string, active bool) string {
		return fmt.Sprintf(`{"externalId":%q,"userName":%q,"displayName":%q,"active":%t,"locale":"en-US","name":{"givenName":"Directory","familyName":"User"},"emails":[{"value":"%s@contoso.com","type":"work","primary":true}]}`,
			name, name, displayName, active, name)
	}
	getUser := func(t *testing.T, uid string) *corev1.User {
		t.Helper()
		usr, err := octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: uid})
		require.NoError(t, err)
		return usr
	}
	createSCIMUser := func(t *testing.T, name, displayName string) (string, *enterprisev1.DirectoryProviderUser) {
		t.Helper()
		w := request(http.MethodPost, srv.getUserPrefix(dp), bodyFor(name, displayName, true))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimUsr resourceUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimUsr))
		link, err := octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimUsr.ID})
		require.NoError(t, err)
		return srv.getUserPrefix(dp) + "/" + scimUsr.ID, link
	}
	createPolicy := func(t *testing.T, name string) *corev1.Policy {
		t.Helper()
		ret, err := octeliumC.CoreC().CreatePolicy(t.Context(), &corev1.Policy{
			Metadata: &metav1.Metadata{Name: name},
			Spec:     &corev1.Policy_Spec{},
			Status:   &corev1.Policy_Status{},
		})
		require.NoError(t, err)
		return ret
	}
	deletePolicy := func(t *testing.T, policy *corev1.Policy) {
		t.Helper()
		_, err := octeliumC.CoreC().DeletePolicy(t.Context(), &rmetav1.DeleteOptions{Uid: policy.Metadata.Uid})
		require.NoError(t, err)
	}
	createIdentityProvider := func(t *testing.T) *corev1.IdentityProvider {
		t.Helper()
		ret, err := octeliumC.CoreC().CreateIdentityProvider(t.Context(), &corev1.IdentityProvider{
			Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
			Spec:     &corev1.IdentityProvider_Spec{},
			Status:   &corev1.IdentityProvider_Status{},
		})
		require.NoError(t, err)
		return ret
	}
	createGroup := func(t *testing.T) *corev1.Group {
		t.Helper()
		ret, err := octeliumC.CoreC().CreateGroup(t.Context(), &corev1.Group{
			Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
			Spec:     &corev1.Group_Spec{},
			Status:   &corev1.Group_Status{},
		})
		require.NoError(t, err)
		return ret
	}

	grp := createGroup(t)
	policy := createPolicy(t, utilrand.GetRandomStringCanonical(8))
	idp := createIdentityProvider(t)
	attrs, err := pbutils.MapToStruct(map[string]any{"team": "security"})
	require.NoError(t, err)

	adminSpec := func(name string) *corev1.User_Spec {
		return &corev1.User_Spec{
			Type:   corev1.User_Spec_HUMAN,
			Email:  name + "@contoso.com",
			Groups: []string{grp.Metadata.Name},
			Attrs:  attrs,
			Session: &corev1.User_Spec_Session{
				MaxPerUser:   3,
				DefaultState: corev1.Session_Spec_PENDING,
			},
			Authorization: &corev1.User_Spec_Authorization{
				Policies: []string{policy.Metadata.Name},
				InlinePolicies: []*corev1.InlinePolicy{
					{
						Name: "deny-all",
						Spec: &corev1.Policy_Spec{
							Rules: []*corev1.Policy_Spec_Rule{
								{
									Effect: corev1.Policy_Spec_Rule_DENY,
									Condition: &corev1.Condition{
										Type: &corev1.Condition_MatchAny{MatchAny: true},
									},
								},
							},
						},
					},
				},
			},
			Authentication: &corev1.User_Spec_Authentication{
				Identities: []*corev1.User_Spec_Authentication_Identity{
					{IdentityProvider: idp.Metadata.Name, Identifier: name},
				},
				AuthenticatorDefaultState: corev1.Authenticator_Spec_PENDING,
			},
			Info: &corev1.User_Spec_Info{
				Locale:     "fr-FR",
				FirstName:  "Admin",
				MiddleName: "Middle",
				LastName:   "Value",
				Phone:      "+15550100",
				Website:    "https://example.com",
				Country:    "US",
			},
		}
	}
	directorySpec := func(name string, disabled bool) *corev1.User_Spec {
		ret := adminSpec(name)
		ret.IsDisabled = disabled
		ret.Info.Locale = "en-US"
		ret.Info.FirstName = "Directory"
		ret.Info.LastName = "User"
		return ret
	}
	metadata := func(name string) *metav1.Metadata {
		return &metav1.Metadata{
			Name:        name,
			DisplayName: "Admin Name",
			Description: "Admin description",
			Labels:      map[string]string{"env": "prod"},
			Annotations: map[string]string{"example.com/owner": "admin"},
			Tags:        []string{"admin"},
		}
	}
	assertUser := func(t *testing.T, expected *corev1.User_Spec, uid, displayName string) {
		t.Helper()
		usr := getUser(t, uid)
		assert.True(t, pbutils.IsEqual(expected, usr.Spec), "%v\n%v", expected, usr.Spec)
		assert.Equal(t, displayName, usr.Metadata.DisplayName)
		assert.Equal(t, "Admin description", usr.Metadata.Description)
		assert.Equal(t, map[string]string{"env": "prod"}, usr.Metadata.Labels)
		assert.Equal(t, map[string]string{"example.com/owner": "admin"}, usr.Metadata.Annotations)
		assert.Equal(t, []string{"admin"}, usr.Metadata.Tags)
	}
	update := func(t *testing.T, path, name, uid string) {
		t.Helper()
		w := request(http.MethodPatch, path, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"False"}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assertUser(t, directorySpec(name, true), uid, "Directory Name")

		w = request(http.MethodPut, path, bodyFor(name, "Directory Put", true))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assertUser(t, directorySpec(name, false), uid, "Directory Put")
	}

	t.Run("LinkedUser", func(t *testing.T) {
		usr, err := adminSrv.CreateUser(t.Context(), &corev1.User{Metadata: metadata("linked-admin"), Spec: adminSpec("linked")})
		require.NoError(t, err)

		path, link := createSCIMUser(t, "linked", "Directory Name")
		require.Equal(t, usr.Metadata.Uid, link.Status.UserRef.Uid)
		assert.NotContains(t, link.Metadata.Annotations, directoryOwnedAnnotation)
		assert.Equal(t, "linked-admin", getUser(t, usr.Metadata.Uid).Metadata.Name)
		assertUser(t, directorySpec("linked", false), usr.Metadata.Uid, "Directory Name")
		update(t, path, "linked", usr.Metadata.Uid)
	})

	t.Run("ProvisionedUser", func(t *testing.T) {
		path, link := createSCIMUser(t, "provisioned", "Directory Name")
		assert.Equal(t, "true", link.Metadata.Annotations[directoryOwnedAnnotation])

		usr := getUser(t, link.Status.UserRef.Uid)
		usr.Metadata.Description = metadata("").Description
		usr.Metadata.Labels = metadata("").Labels
		usr.Metadata.Annotations = metadata("").Annotations
		usr.Metadata.Tags = metadata("").Tags
		usr.Spec = adminSpec("provisioned")
		usr, err := adminSrv.UpdateUser(t.Context(), usr)
		require.NoError(t, err)

		update(t, path, "provisioned", usr.Metadata.Uid)
	})

	t.Run("RelinkedUser", func(t *testing.T) {
		createSCIMGroup := func(t *testing.T, memberID string) *corev1.Group {
			t.Helper()
			w := request(http.MethodPost, srv.getGroupPrefix(dp),
				fmt.Sprintf(`{"displayName":%q,"members":[{"value":%q}]}`, utilrand.GetRandomStringCanonical(8), memberID))
			require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
			var scimGrp resourceGroup
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
			link, err := octeliumC.EnterpriseC().GetDirectoryProviderGroup(t.Context(), &rmetav1.GetOptions{Uid: scimGrp.ID})
			require.NoError(t, err)
			ret, err := octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: link.Status.GroupRef.Uid})
			require.NoError(t, err)
			return ret
		}

		otherGrp := createGroup(t)
		_, err := octeliumC.EnterpriseC().CreateDirectoryProviderGroup(t.Context(), &enterprisev1.DirectoryProviderGroup{
			Metadata: &metav1.Metadata{Name: otherGrp.Metadata.Name},
			Spec:     &enterprisev1.DirectoryProviderGroup_Spec{},
			Status: &enterprisev1.DirectoryProviderGroup_Status{
				GroupRef:             umetav1.GetObjectReference(otherGrp),
				DirectoryProviderRef: &metav1.ObjectReference{Uid: vutils.UUIDv4()},
			},
		})
		require.NoError(t, err)

		spec := adminSpec("relinked")
		spec.Groups = append(spec.Groups, otherGrp.Metadata.Name)
		usr, err := adminSrv.CreateUser(t.Context(), &corev1.User{Metadata: metadata("relinked-admin"), Spec: spec})
		require.NoError(t, err)
		kept := []string{grp.Metadata.Name, otherGrp.Metadata.Name}

		path, link := createSCIMUser(t, "relinked", "Directory Name")
		assert.Equal(t, kept, getUser(t, usr.Metadata.Uid).Spec.Groups)
		scimGrp := createSCIMGroup(t, link.Metadata.Uid)
		assert.Equal(t, append(slices.Clone(kept), scimGrp.Metadata.Name), getUser(t, usr.Metadata.Uid).Spec.Groups)

		w := request(http.MethodPost, srv.getUserPrefix(dp),
			`{"userName":"relinked-alias","active":true,"emails":[{"value":"relinked@contoso.com","type":"work","primary":true}]}`)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		assert.Equal(t, append(slices.Clone(kept), scimGrp.Metadata.Name), getUser(t, usr.Metadata.Uid).Spec.Groups)
		var alias resourceUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &alias))

		for _, itm := range []string{path, srv.getUserPrefix(dp) + "/" + alias.ID} {
			w = request(http.MethodDelete, itm, "")
			require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		}
		getUser(t, usr.Metadata.Uid)

		_, link = createSCIMUser(t, "relinked", "Directory Name")
		require.Equal(t, usr.Metadata.Uid, link.Status.UserRef.Uid)
		assert.Equal(t, kept, getUser(t, usr.Metadata.Uid).Spec.Groups)
	})

	t.Run("DeletedReferences", func(t *testing.T) {
		for _, mode := range []string{"Link", "Patch", "Put"} {
			t.Run(mode, func(t *testing.T) {
				name := "deleted-refs-" + strings.ToLower(mode)
				deletedGrp, deletedIDP := createGroup(t), createIdentityProvider(t)
				deleted := createPolicy(t, "deleted-"+strings.ToLower(mode))
				deletedChild := createPolicy(t, "child."+policy.Metadata.Name)

				spec := adminSpec(name)
				spec.Groups = append(spec.Groups, deletedGrp.Metadata.Name)
				spec.Authorization.Policies = []string{deletedChild.Metadata.Name, deleted.Metadata.Name}
				spec.Authentication.Identities = append(spec.Authentication.Identities,
					&corev1.User_Spec_Authentication_Identity{IdentityProvider: deletedIDP.Metadata.Name, Identifier: name})
				usr, err := adminSrv.CreateUser(t.Context(), &corev1.User{Metadata: metadata(name), Spec: spec})
				require.NoError(t, err)

				deleteRefs := func() {
					deletePolicy(t, deleted)
					deletePolicy(t, deletedChild)
					_, err := octeliumC.CoreC().DeleteGroup(t.Context(), &rmetav1.DeleteOptions{Uid: deletedGrp.Metadata.Uid})
					require.NoError(t, err)
					_, err = octeliumC.CoreC().DeleteIdentityProvider(t.Context(), &rmetav1.DeleteOptions{Uid: deletedIDP.Metadata.Uid})
					require.NoError(t, err)
				}

				if mode == "Link" {
					deleteRefs()
					_, link := createSCIMUser(t, name, "Directory Name")
					require.Equal(t, usr.Metadata.Uid, link.Status.UserRef.Uid)
					assertUser(t, directorySpec(name, false), usr.Metadata.Uid, "Directory Name")
					return
				}

				path, link := createSCIMUser(t, name, "Directory Name")
				require.Equal(t, usr.Metadata.Uid, link.Status.UserRef.Uid)
				before := getUser(t, usr.Metadata.Uid)
				assert.Equal(t, spec.Authorization.Policies, before.Spec.Authorization.Policies)
				deleteRefs()

				method, body := http.MethodPatch, `{"Operations":[{"op":"Replace","path":"active","value":"False"}]}`
				if mode == "Put" {
					method, body = http.MethodPut, bodyFor(name, "Directory Name", false)
				}

				for _, kind := range []string{"Policy", "IdentityProvider"} {
					refsC.unavailable = kind
					w := request(method, path, body)
					refsC.unavailable = ""
					assert.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
					assert.True(t, pbutils.IsEqual(before, getUser(t, usr.Metadata.Uid)))
				}

				w := request(method, path, body)
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assertUser(t, directorySpec(name, true), usr.Metadata.Uid, "Directory Name")
			})
		}
	})
}

func TestSCIMUserPatchOperations(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	create := func(t *testing.T, emails string) string {
		t.Helper()
		name := utilrand.GetRandomStringCanonical(8)
		w := request(http.MethodPost, srv.getUserPrefix(dp), fmt.Sprintf(
			`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"externalId":%q,"userName":%q,"active":true,"displayName":"Before","locale":"en-US","name":{"givenName":"Old","familyName":"Name","formatted":"Old Name"},"emails":%s}`,
			name, name, emails))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimUsr resourceUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimUsr))
		return scimUsr.ID
	}
	newEmail := func() string {
		return fmt.Sprintf("%s@example.com", utilrand.GetRandomStringCanonical(8))
	}
	createWork := func(t *testing.T, email string) string {
		t.Helper()
		return create(t, fmt.Sprintf(`[{"value":%q,"type":"work","primary":true}]`, email))
	}
	patch := func(scimID, ops string) *httptest.ResponseRecorder {
		return request(http.MethodPatch, srv.getUserPrefix(dp)+"/"+scimID,
			fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[%s]}`, ops))
	}
	mustPatch := func(t *testing.T, scimID, ops string) {
		t.Helper()
		w := patch(scimID, ops)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	}
	getLink := func(t *testing.T, scimID string) *enterprisev1.DirectoryProviderUser {
		t.Helper()
		link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimID})
		require.NoError(t, err)
		return link
	}
	getUser := func(t *testing.T, scimID string) *corev1.User {
		t.Helper()
		usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: getLink(t, scimID).Status.UserRef.Uid})
		require.NoError(t, err)
		return usr
	}
	getSCIM := func(t *testing.T, scimID string) *resourceUser {
		t.Helper()
		w := request(http.MethodGet, srv.getUserPrefix(dp)+"/"+scimID, "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		scimUsr := &resourceUser{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), scimUsr))
		return scimUsr
	}
	countByExternalID := func(t *testing.T, externalID string) int {
		t.Helper()
		query := url.Values{}
		query.Set("filter", fmt.Sprintf(`externalId eq "%s"`, externalID))
		w := request(http.MethodGet, srv.getUserPrefix(dp)+"?"+query.Encode(), "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		res := &responseUserList{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), res))
		return res.TotalResults
	}
	assertEmails := func(t *testing.T, scimID, emails, coreEmail string) {
		t.Helper()
		var expected []*resourceUserEmail
		require.NoError(t, json.Unmarshal([]byte(emails), &expected))
		assert.ElementsMatch(t, expected, getSCIM(t, scimID).Emails)
		assert.Equal(t, coreEmail, getUser(t, scimID).Spec.Email)
	}

	t.Run("KeycloakTerminSolutions", func(t *testing.T) {
		body := func(externalID, email string, active bool) string {
			return fmt.Sprintf(`{"op":"add","path":"externalId","value":%q},
				{"op":"replace","path":"name.givenName","value":"Jane"},
				{"op":"replace","path":"name.familyName","value":""},
				{"op":"replace","path":"emails[primary eq true].value","value":%q},
				{"op":"replace","path":"active","value":%t}`, externalID, email, active)
		}
		scimID := createWork(t, newEmail())
		externalID, email := vutils.UUIDv4(), newEmail()

		mustPatch(t, scimID, body(externalID, email, true))
		assertEmails(t, scimID, fmt.Sprintf(`[{"value":%q,"type":"work","primary":true}]`, email), email)
		assert.Equal(t, "Jane", getUser(t, scimID).Spec.Info.FirstName)
		assert.Empty(t, getUser(t, scimID).Spec.Info.LastName)
		assert.Equal(t, externalID, getSCIM(t, scimID).ExternalID)
		assert.Equal(t, 1, countByExternalID(t, externalID))

		mustPatch(t, scimID, body(externalID, "", true))
		assertEmails(t, scimID, `[{"type":"work","primary":true}]`, "")

		mustPatch(t, scimID, body(externalID, email, false))
		assertEmails(t, scimID, fmt.Sprintf(`[{"value":%q,"type":"work","primary":true}]`, email), email)
		assert.True(t, getUser(t, scimID).Spec.IsDisabled)

		scimID = create(t, `[]`)
		mustPatch(t, scimID, body(vutils.UUIDv4(), "", true))
		assertEmails(t, scimID, `[]`, "")
		email = newEmail()
		mustPatch(t, scimID, body(vutils.UUIDv4(), email, true))
		assertEmails(t, scimID, fmt.Sprintf(`[{"value":%q,"primary":true}]`, email), email)
	})

	t.Run("KeycloakShebangLabs", func(t *testing.T) {
		scimID := createWork(t, newEmail())
		externalID, email := vutils.UUIDv4(), newEmail()
		userName := getSCIM(t, scimID).UserName

		mustPatch(t, scimID, fmt.Sprintf(`{"op":"replace","path":"userName","value":%q},
			{"op":"replace","path":"externalId","value":%q},
			{"op":"replace","path":"active","value":false},
			{"op":"replace","path":"displayName","value":"Jane Doe"},
			{"op":"replace","path":"name","value":{"givenName":"Jane","familyName":"Doe"}},
			{"op":"replace","path":"emails","value":[{"value":%q,"type":"work","primary":true}]},
			{"op":"remove","path":"title"},
			{"op":"remove","path":"locale"},
			{"op":"replace","path":"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User","value":{"department":"IT"}}`,
			userName, externalID, email))
		assertEmails(t, scimID, fmt.Sprintf(`[{"value":%q,"type":"work","primary":true}]`, email), email)
		scimUsr := getSCIM(t, scimID)
		assert.Equal(t, userName, scimUsr.UserName)
		assert.Equal(t, externalID, scimUsr.ExternalID)
		assert.Empty(t, scimUsr.Locale)
		usr := getUser(t, scimID)
		assert.True(t, usr.Spec.IsDisabled)
		assert.Equal(t, "Jane Doe", usr.Metadata.DisplayName)
		assert.Equal(t, "Jane", usr.Spec.Info.FirstName)
		assert.Equal(t, "Doe", usr.Spec.Info.LastName)
		assert.Empty(t, usr.Spec.Info.Locale)
	})

	t.Run("SailPointIdentityIQ", func(t *testing.T) {
		scimID := createWork(t, newEmail())

		for range 2 {
			email := newEmail()
			mustPatch(t, scimID, fmt.Sprintf(`{"op":"replace","path":"emails","value":[{"value":%q}]}`, email))
			assertEmails(t, scimID, fmt.Sprintf(`[{"value":%q,"primary":true}]`, email), email)

			mustPatch(t, scimID, `{"op":"replace","path":"emails","value":[]}`)
			assertEmails(t, scimID, fmt.Sprintf(`[{"value":%q,"primary":true}]`, email), email)
		}
	})

	t.Run("EntraID", func(t *testing.T) {
		email := newEmail()
		scimID := createWork(t, email)
		externalID := utilrand.GetRandomStringCanonical(8)

		mustPatch(t, scimID, fmt.Sprintf(`{"op":"Replace","path":"externalId","value":%q},
			{"op":"Add","path":"manager","value":[{"$ref":"http://example.com/Users/1","value":"1"}]},
			{"op":"Add","path":"phoneNumbers[type eq \"mobile\"].value","value":"123"},
			{"op":"replace","path":"emails[type eq \"work\"].primary","value":"(974)693-6276 x6968"}`, externalID))
		assertEmails(t, scimID, fmt.Sprintf(`[{"value":%q,"type":"work","primary":true}]`, email), email)
		assert.Equal(t, 1, countByExternalID(t, externalID))

		home, work := newEmail(), newEmail()
		scimID = create(t, `[]`)
		mustPatch(t, scimID, fmt.Sprintf(`{"op":"Add","path":"emails[type eq \"home\"].value","value":%q}`, home))
		assertEmails(t, scimID, fmt.Sprintf(`[{"value":%q,"type":"home"}]`, home), "")
		mustPatch(t, scimID, fmt.Sprintf(`{"op":"Add","path":"emails[type eq \"work\"].value","value":%q}`, work))
		assertEmails(t, scimID, fmt.Sprintf(`[{"value":%q,"type":"home"},{"value":%q,"type":"work","primary":true}]`, home, work), work)
	})

	t.Run("Emails", func(t *testing.T) {
		for _, tc := range []struct {
			name, emails, ops, expected, coreEmail string
		}{
			{
				name:      "ReplaceNoPath",
				emails:    `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:       `{"op":"replace","value":{"displayName":"After","emails":[{"value":"New@ID","type":"work","primary":true}]}}`,
				expected:  `[{"value":"New@ID","type":"work","primary":true}]`,
				coreEmail: "new@ID",
			},
			{
				name:      "ReplaceNoPathOrder",
				emails:    `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:       `{"op":"replace","value":{"emails[type eq \"work\"].value":"new@ID","emails":[{"value":"list@ID","type":"work","primary":true}]}}`,
				expected:  `[{"value":"new@ID","type":"work","primary":true}]`,
				coreEmail: "new@ID",
			},
			{
				name:      "ReplaceOneObject",
				emails:    `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:       `{"op":"Replace","path":"Emails","value":{"Value":"new@ID","Type":"work","Primary":"True","display":null}}`,
				expected:  `[{"value":"new@ID","type":"work","primary":true}]`,
				coreEmail: "new@ID",
			},
			{
				name:      "ReplaceKeepsPrimaryType",
				emails:    `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:       `{"op":"replace","path":"emails","value":[{"value":"home@ID","type":"home"},{"value":"new@ID","type":"Work","primary":false}]}`,
				expected:  `[{"value":"home@ID","type":"home"},{"value":"new@ID","type":"Work","primary":true}]`,
				coreEmail: "new@ID",
			},
			{
				name:      "ReplaceKeepsPrimaryValue",
				emails:    `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:       `{"op":"replace","path":"emails","value":[{"value":"new@ID","type":"work"},{"value":"Old@ID","type":"other"}]}`,
				expected:  `[{"value":"new@ID","type":"work"},{"value":"Old@ID","type":"other","primary":true}]`,
				coreEmail: "old@ID",
			},
			{
				name:     "ReplaceAmbiguous",
				emails:   `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:      `{"op":"replace","path":"emails","value":[{"value":"a@ID"},{"value":"b@ID"}]}`,
				expected: `[{"value":"a@ID"},{"value":"b@ID"}]`,
			},
			{
				name:     "ReplaceOtherType",
				emails:   `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:      `{"op":"replace","path":"emails","value":[{"value":"home@ID","type":"home"}]}`,
				expected: `[{"value":"home@ID","type":"home"}]`,
			},
			{
				name:     "ReplaceWithoutPrimary",
				emails:   `[{"value":"old@ID","type":"work"}]`,
				ops:      `{"op":"replace","path":"emails","value":[{"value":"new@ID","type":"work"}]}`,
				expected: `[{"value":"new@ID","type":"work"}]`,
			},
			{
				name:      "ReplaceWithoutAddress",
				emails:    `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:       `{"op":"replace","path":"emails","value":[{"value":"","type":"work","primary":true},{"value":null},{}]},{"op":"replace","value":{"emails":null}}`,
				expected:  `[{"value":"old@ID","type":"work","primary":true}]`,
				coreEmail: "old@ID",
			},
			{
				name:      "ReplaceOtherPrimaryType",
				emails:    `[{"value":"old@ID","type":"other","primary":true}]`,
				ops:       `{"op":"replace","path":"emails[primary eq \"True\"].value","value":"new@ID"}`,
				expected:  `[{"value":"new@ID","type":"other","primary":true}]`,
				coreEmail: "new@ID",
			},
			{
				name:      "AddSecondary",
				emails:    `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:       `{"op":"add","value":{"emails":[{"value":"home@ID","type":"home"}],"nickname":"Babs"}}`,
				expected:  `[{"value":"old@ID","type":"work","primary":true},{"value":"home@ID","type":"home"}]`,
				coreEmail: "old@ID",
			},
			{
				name:      "AddPrimary",
				emails:    `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:       `{"op":"Add","path":"emails","value":[{"value":"new@ID","type":"work","primary":true}]}`,
				expected:  `[{"value":"old@ID","type":"work"},{"value":"new@ID","type":"work","primary":true}]`,
				coreEmail: "new@ID",
			},
			{
				name:      "AddPrimaryString",
				emails:    `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:       `{"op":"add","path":"emails","value":{"value":"new@ID","type":"home","primary":"True"}}`,
				expected:  `[{"value":"old@ID","type":"work"},{"value":"new@ID","type":"home","primary":true}]`,
				coreEmail: "new@ID",
			},
			{
				name:      "AddExisting",
				emails:    `[{"value":"old@ID","type":"work","primary":true},{"value":"home@ID","type":"home"}]`,
				ops:       `{"op":"add","path":"emails","value":[{"value":"OLD@ID","type":"work"},{"value":"home@ID","type":"home"}]}`,
				expected:  `[{"value":"OLD@ID","type":"work","primary":true},{"value":"home@ID","type":"home"}]`,
				coreEmail: "old@ID",
			},
			{
				name:     "AddExistingWithoutPrimary",
				emails:   `[{"value":"old@ID","type":"work"}]`,
				ops:      `{"op":"add","path":"emails","value":[{"value":"old@ID","type":"work"}]}`,
				expected: `[{"value":"old@ID","type":"work"}]`,
			},
			{
				name:      "RemoveThenAdd",
				emails:    `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:       `{"op":"remove","path":"emails"},{"op":"add","path":"emails","value":[{"value":"new@ID","type":"work"}]}`,
				expected:  `[{"value":"new@ID","type":"work","primary":true}]`,
				coreEmail: "new@ID",
			},
			{
				name:     "Remove",
				emails:   `[{"value":"old@ID","type":"work","primary":true},{"value":"home@ID","type":"home"}]`,
				ops:      `{"op":"remove","path":"emails"}`,
				expected: `[]`,
			},
			{
				name:     "RemoveWork",
				emails:   `[{"value":"old@ID","type":"work","primary":true},{"value":"home@ID","type":"home"}]`,
				ops:      `{"op":"Remove","path":"emails[type eq \"work\"]"}`,
				expected: `[{"value":"home@ID","type":"home"}]`,
			},
			{
				name:      "RemoveSecondary",
				emails:    `[{"value":"old@ID","type":"work","primary":true},{"value":"home@ID","type":"home"}]`,
				ops:       `{"op":"remove","path":"emails[type eq \"home\"].value"}`,
				expected:  `[{"value":"old@ID","type":"work","primary":true}]`,
				coreEmail: "old@ID",
			},
			{
				name:     "RemovePrimary",
				emails:   `[{"value":"old@ID","type":"work","primary":true},{"value":"home@ID","type":"home"}]`,
				ops:      `{"op":"remove","path":"emails[primary eq true]"}`,
				expected: `[{"value":"home@ID","type":"home"}]`,
			},
			{
				name:      "RemoveListed",
				emails:    `[{"value":"old@ID","type":"work","primary":true}]`,
				ops:       `{"op":"Remove","path":"emails","value":[{"value":"home@ID"}]}`,
				expected:  `[{"value":"old@ID","type":"work","primary":true}]`,
				coreEmail: "old@ID",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				domain := fmt.Sprintf("%s.example.com", utilrand.GetRandomStringCanonical(8))
				withDomain := func(arg string) string {
					return strings.ReplaceAll(arg, "@ID", "@"+domain)
				}

				scimID := create(t, withDomain(tc.emails))
				for range 2 {
					mustPatch(t, scimID, withDomain(tc.ops))
					assertEmails(t, scimID, withDomain(tc.expected), withDomain(tc.coreEmail))
				}
			})
		}
	})

	t.Run("Paths", func(t *testing.T) {
		scimID := createWork(t, newEmail())
		for _, path := range []string{
			`emails[type eq "work"].value`,
			`emails[ type  eq  "work" ].value`,
			`emails [type eq"work"] . value`,
			`EMAILS[TYPE EQ "WORK"].VALUE`,
			` urn:ietf:params:scim:schemas:core:2.0:User:emails[type eq "work"].value `,
			`URN:ietf:params:scim:schemas:core:2.0:user:emails[primary eq true].value`,
		} {
			email := newEmail()
			mustPatch(t, scimID, fmt.Sprintf(`{"op":"replace","path":%q,"value":%q}`, path, email))
			assertEmails(t, scimID, fmt.Sprintf(`[{"value":%q,"type":"work","primary":true}]`, email), email)

			email = newEmail()
			mustPatch(t, scimID, fmt.Sprintf(`{"op":"replace","value":{%q:%q}}`, path, email))
			assertEmails(t, scimID, fmt.Sprintf(`[{"value":%q,"type":"work","primary":true}]`, email), email)
		}

		mustPatch(t, scimID, `{"op":"replace","path":"urn:ietf:params:scim:schemas:core:2.0:User:name.givenName","value":"Urn"},
			{"op":"replace","value":{"urn:ietf:params:scim:schemas:core:2.0:User:displayName":"Urn Name","urn:ietf:params:scim:schemas:core:2.0:User:active":false}}`)
		usr := getUser(t, scimID)
		assert.Equal(t, "Urn", usr.Spec.Info.FirstName)
		assert.Equal(t, "Urn Name", usr.Metadata.DisplayName)
		assert.True(t, usr.Spec.IsDisabled)
	})

	t.Run("Remove", func(t *testing.T) {
		email := newEmail()
		scimID := createWork(t, email)
		userName := getSCIM(t, scimID).UserName

		mustPatch(t, scimID, `{"op":"remove","path":"displayName"},{"op":"Remove","path":"locale"},{"op":"remove","path":"externalId"},{"op":"remove","path":"name.givenName"}`)
		scimUsr := getSCIM(t, scimID)
		assert.Empty(t, scimUsr.DisplayName)
		assert.Empty(t, scimUsr.Locale)
		assert.Empty(t, scimUsr.ExternalID)
		assert.Equal(t, resourceUserName{FamilyName: "Name", Formatted: "Old Name"}, scimUsr.Name)
		usr := getUser(t, scimID)
		assert.Empty(t, usr.Metadata.DisplayName)
		assert.Empty(t, usr.Spec.Info.Locale)
		assert.Empty(t, usr.Spec.Info.FirstName)
		assert.Equal(t, "Name", usr.Spec.Info.LastName)

		mustPatch(t, scimID, `{"op":"remove","path":"name"}`)
		scimUsr = getSCIM(t, scimID)
		assert.Equal(t, resourceUserName{}, scimUsr.Name)
		assert.Equal(t, userName, scimUsr.UserName)
		assert.Empty(t, getUser(t, scimID).Spec.Info.LastName)
		assert.Equal(t, email, getUser(t, scimID).Spec.Email)
	})

	t.Run("Ignored", func(t *testing.T) {
		scimID := createWork(t, newEmail())
		mustPatch(t, scimID, `{"op":"replace","path":"active","value":false}`)
		link, usr := getLink(t, scimID), getUser(t, scimID)

		for _, op := range []string{
			`{"op":"remove"}`,
			`{"op":"remove","value":{"displayName":"Before"}}`,
			`{"op":"remove","path":"active"}`,
			`{"op":"remove","path":"userName"}`,
			`{"op":"remove","path":"id"}`,
			`{"op":"remove","path":"nickName"}`,
			`{"op":"remove","path":"name","value":{"givenName":"Old"}}`,
			`{"op":"remove","path":"emails[type eq \"work\" and value ew \"example.com\"]"}`,
			`{"op":"replace","path":"emails[type eq \"work\"","value":"ignored@example.com"}`,
			`{"op":"replace","path":"emails[type eq \"work\"]","value":"ignored@example.com"}`,
			`{"op":"replace","path":"emails[type eq \"work\"].type","value":"home"}`,
			`{"op":"replace","path":"emails[primary eq false].value","value":"ignored@example.com"}`,
			`{"op":"replace","path":"emails.value","value":"ignored@example.com"}`,
			`{"op":"replace","path":"externalId","value":null}`,
			`{"op":"add","path":"urn:ietf:params:scim:schemas:core:2.0:User:","value":"ignored"}`,
			`{"op":"add","path":"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:displayName","value":"ignored"}`,
		} {
			mustPatch(t, scimID, op)
			assert.True(t, proto.Equal(link.Status, getLink(t, scimID).Status), op)
			curUsr := getUser(t, scimID)
			assert.True(t, proto.Equal(usr.Spec, curUsr.Spec), op)
			assert.Equal(t, usr.Metadata.DisplayName, curUsr.Metadata.DisplayName, op)
		}
	})

	t.Run("Invalid", func(t *testing.T) {
		scimID := createWork(t, newEmail())
		link, usr := getLink(t, scimID), getUser(t, scimID)

		for _, op := range []string{
			`{"op":"replace","path":"userName","value":""}`,
			`{"op":"replace","path":"userName","value":" "}`,
			`{"op":"replace","value":{"userName":""}}`,
			`{"op":"replace","path":"externalId","value":1}`,
			`{"op":"replace","path":"emails","value":"user@example.com"}`,
			`{"op":"replace","path":"emails","value":[null]}`,
			`{"op":"add","path":"emails","value":[{"value":1}]}`,
			`{"op":"replace","path":"emails[primary eq true].value","value":1}`,
			`{"op":"replace","path":"emails","value":[{"value":"invalid","primary":true}]}`,
		} {
			w := patch(scimID, `{"op":"replace","path":"displayName","value":"After"},`+op)
			assert.Equal(t, http.StatusBadRequest, w.Code, op)
			assert.Equal(t, link.Metadata.ResourceVersion, getLink(t, scimID).Metadata.ResourceVersion, op)
			assert.Equal(t, usr.Metadata.ResourceVersion, getUser(t, scimID).Metadata.ResourceVersion, op)
		}
	})

	t.Run("DisableWithRejectedEmail", func(t *testing.T) {
		otherEmail := newEmail()
		otherID := createWork(t, otherEmail)

		for _, email := range []string{otherEmail, "invalid"} {
			for _, op := range []string{
				fmt.Sprintf(`{"op":"replace","path":"emails[primary eq true].value","value":%q}`, email),
				fmt.Sprintf(`{"op":"Replace","path":"emails[type eq \"work\"].value","value":%q}`, email),
				fmt.Sprintf(`{"op":"replace","path":"emails","value":[{"value":%q,"type":"work","primary":true}]}`, email),
			} {
				curEmail := newEmail()
				scimID := createWork(t, curEmail)
				emails := fmt.Sprintf(`[{"value":%q,"type":"work","primary":true}]`, curEmail)

				w := patch(scimID, op+`,{"op":"replace","path":"active","value":true}`)
				assert.Equal(t, http.StatusBadRequest, w.Code, op)
				assertEmails(t, scimID, emails, curEmail)

				for range 2 {
					mustPatch(t, scimID, op+`,{"op":"replace","path":"displayName","value":"After"},{"op":"replace","path":"active","value":false}`)
					usr := getUser(t, scimID)
					assert.True(t, usr.Spec.IsDisabled, op)
					assert.Equal(t, "After", usr.Metadata.DisplayName)
					require.NotNil(t, getSCIM(t, scimID).Active)
					assert.False(t, *getSCIM(t, scimID).Active)
					assertEmails(t, scimID, emails, curEmail)
				}

				mustPatch(t, scimID, `{"op":"replace","path":"active","value":true}`)
				assert.False(t, getUser(t, scimID).Spec.IsDisabled)
				assertEmails(t, scimID, emails, curEmail)
			}
		}

		assert.Equal(t, otherEmail, getUser(t, otherID).Spec.Email)
		assert.False(t, getUser(t, otherID).Spec.IsDisabled)
	})
}

func TestSCIMUserLenientTypes(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	getLink := func(t *testing.T, scimID string) *enterprisev1.DirectoryProviderUser {
		t.Helper()
		link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimID})
		require.NoError(t, err)
		return link
	}
	getUser := func(t *testing.T, scimID string) *corev1.User {
		t.Helper()
		usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: getLink(t, scimID).Status.UserRef.Uid})
		require.NoError(t, err)
		return usr
	}
	getAttrs := func(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		ret := make(map[string]any)
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &ret), w.Body.String())
		return ret
	}
	create := func(t *testing.T, body string) string {
		t.Helper()
		w := request(http.MethodPost, srv.getUserPrefix(dp), body)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		return getAttrs(t, w)["id"].(string)
	}
	newName := func() string {
		return utilrand.GetRandomStringCanonical(8)
	}

	t.Run("OneLoginEnterprise", func(t *testing.T) {
		name := newName()
		bodyFor := func(email, lastName string) string {
			return fmt.Sprintf(`{"schemas":["urn:scim:schemas:core:1.0","urn:scim:schemas:extension:enterprise:1.0"],"userName":%q,"name":{"familyName":%q,"givenName":"Jane","formatted":"Jane Doe"},"emails":{"value":%q,"type":"work","primary":true},"title":"Engineer","urn:scim:schemas:extension:enterprise:1.0":{"department":"IT","manager":{"managerId":"1","displayName":"John Roe"}}}`,
				name, lastName, email)
		}
		assertUser := func(t *testing.T, w *httptest.ResponseRecorder, email, lastName string) string {
			t.Helper()
			scimID := getAttrs(t, w)["id"].(string)
			for _, w := range []*httptest.ResponseRecorder{w, request(http.MethodGet, srv.getUserPrefix(dp)+"/"+scimID, "")} {
				assert.Equal(t, []any{
					map[string]any{"value": email, "type": "work", "primary": true},
				}, getAttrs(t, w)["emails"])
			}
			usr := getUser(t, scimID)
			assert.Equal(t, email, usr.Spec.Email)
			assert.Equal(t, lastName, usr.Spec.Info.LastName)
			assert.False(t, usr.Spec.IsDisabled)
			return scimID
		}

		w := request(http.MethodPost, srv.getUserPrefix(dp), bodyFor(name+"@example.com", "Doe"))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		scimID := assertUser(t, w, name+"@example.com", "Doe")

		w = request(http.MethodPut, srv.getUserPrefix(dp)+"/"+scimID, bodyFor(name+"-new@example.com", "Smith"))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, scimID, assertUser(t, w, name+"-new@example.com", "Smith"))
	})

	t.Run("SameAsStrict", func(t *testing.T) {
		email, photo := newName()+"@example.com", "https://example.com/avatar.png"
		strictTrue := `{"userName":%q,"active":true,"emails":[{"value":"` + email + `","type":"work","primary":true}],"photos":[{"value":"` + photo + `","primary":true}]}`
		strictFalse := `{"userName":%q,"active":false,"emails":[{"value":"` + email + `","type":"work"}],"photos":[{"value":"` + photo + `"}]}`

		name := newName()
		scimID := create(t, fmt.Sprintf(`{"userName":%q}`, name))
		put := func(t *testing.T, body string) (map[string]any, *corev1.User_Spec, string) {
			t.Helper()
			w := request(http.MethodPut, srv.getUserPrefix(dp)+"/"+scimID, fmt.Sprintf(body, name))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			usr := getUser(t, scimID)
			return getAttrs(t, w), usr.Spec, usr.Metadata.PicURL
		}

		for _, tc := range []struct {
			name, strict, body string
		}{
			{"True", strictTrue, `{"userName":%q,"active":"True","emails":[{"value":"` + email + `","type":"work","primary":"True"}],"photos":[{"value":"` + photo + `","primary":"True"}]}`},
			{"LowerTrue", strictTrue, `{"userName":%q,"active":"true","emails":[{"value":"` + email + `","type":"work","primary":"true"}],"photos":[{"value":"` + photo + `","primary":"true"}]}`},
			{"False", strictFalse, `{"userName":%q,"active":"False","emails":[{"value":"` + email + `","type":"work","primary":"False"}],"photos":[{"value":"` + photo + `","primary":"False"}]}`},
			{"UpperFalse", strictFalse, `{"userName":%q,"ACTIVE":"FALSE","EMAILS":[{"VALUE":"` + email + `","TYPE":"work","PRIMARY":"FALSE"}],"photos":[{"value":"` + photo + `","PRIMARY":"FALSE"}]}`},
			{"Object", strictTrue, `{"userName":%q,"active":true,"emails":{"value":"` + email + `","type":"work","primary":"true"},"photos":[{"value":"` + photo + `","primary":true}]}`},
			{"NullPrimary", strictFalse, `{"userName":%q,"active":false,"emails":{"value":"` + email + `","type":"work","primary":null},"photos":[{"value":"` + photo + `","primary":null}]}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				attrs, spec, picURL := put(t, tc.strict)
				put(t, `{"userName":%q}`)
				curAttrs, curSpec, curPicURL := put(t, tc.body)
				assert.Equal(t, attrs, curAttrs)
				assert.True(t, proto.Equal(spec, curSpec))
				assert.Equal(t, picURL, curPicURL)
				assert.Equal(t, tc.strict == strictFalse, curSpec.IsDisabled)
				assert.Equal(t, tc.strict == strictTrue, curSpec.Email == email)
				assert.Equal(t, tc.strict == strictTrue, curPicURL == photo)
			})
		}
	})

	t.Run("CreateDisabled", func(t *testing.T) {
		scimID := create(t, fmt.Sprintf(`{"userName":%q,"active":"False"}`, newName()))
		assert.True(t, getUser(t, scimID).Spec.IsDisabled)
		assert.Equal(t, false, getLink(t, scimID).Status.Attrs.AsMap()["active"])
	})

	t.Run("NullActive", func(t *testing.T) {
		scimID := create(t, fmt.Sprintf(`{"userName":%q,"active":null}`, newName()))
		assert.False(t, getUser(t, scimID).Spec.IsDisabled)
		assert.NotContains(t, getLink(t, scimID).Status.Attrs.AsMap(), "active")
	})

	t.Run("Invalid", func(t *testing.T) {
		name := newName()
		scimID := create(t, fmt.Sprintf(`{"userName":%q,"active":true,"emails":[{"value":"%s@example.com","primary":true}]}`, name, name))
		link, usr := getLink(t, scimID), getUser(t, scimID)

		for _, attr := range []string{
			`"active":""`,
			`"active":"yes"`,
			`"active":"1"`,
			`"active":1`,
			`"active":[true]`,
			`"active":{"value":true}`,
			`"emails":"user@example.com"`,
			`"emails":["user@example.com"]`,
			`"emails":[null]`,
			`"emails":{"value":1}`,
			`"emails":{"value":"user@example.com","primary":"yes"}`,
			`"emails":[{"value":"user@example.com","primary":1}]`,
			`"photos":{"value":"https://example.com/avatar.png"}`,
			`"photos":[{"value":"https://example.com/avatar.png","primary":""}]`,
		} {
			w := request(http.MethodPost, srv.getUserPrefix(dp), fmt.Sprintf(`{"userName":%q,%s}`, newName(), attr))
			assert.Equal(t, http.StatusBadRequest, w.Code, attr)
			w = request(http.MethodPut, srv.getUserPrefix(dp)+"/"+scimID, fmt.Sprintf(`{"userName":%q,%s}`, name, attr))
			assert.Equal(t, http.StatusBadRequest, w.Code, attr)
		}

		assert.Equal(t, link.Metadata.ResourceVersion, getLink(t, scimID).Metadata.ResourceVersion)
		assert.Equal(t, usr.Metadata.ResourceVersion, getUser(t, scimID).Metadata.ResourceVersion)
	})

	t.Run("GroupMembersObject", func(t *testing.T) {
		scimIDs := []string{
			create(t, fmt.Sprintf(`{"userName":%q}`, newName())),
			create(t, fmt.Sprintf(`{"userName":%q}`, newName())),
		}
		name := newName()
		w := request(http.MethodPost, srv.getGroupPrefix(dp),
			fmt.Sprintf(`{"displayName":%q,"members":[{"value":%q},{"value":%q}]}`, name, scimIDs[0], scimIDs[1]))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

		w = request(http.MethodPut, srv.getGroupPrefix(dp)+"/"+getAttrs(t, w)["id"].(string),
			fmt.Sprintf(`{"displayName":%q,"members":{"value":%q}}`, name, scimIDs[0]))
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		for _, scimID := range scimIDs {
			assert.Len(t, getUser(t, scimID).Spec.Groups, 1)
		}
	})
}

func TestSCIMUserDisableWithRejectedProfile(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	getAttrs := func(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		ret := make(map[string]any)
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &ret), w.Body.String())
		return ret
	}
	getLink := func(t *testing.T, scimID string) *enterprisev1.DirectoryProviderUser {
		t.Helper()
		link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimID})
		require.NoError(t, err)
		return link
	}
	getUser := func(t *testing.T, scimID string) *corev1.User {
		t.Helper()
		usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: getLink(t, scimID).Status.UserRef.Uid})
		require.NoError(t, err)
		return usr
	}
	bodyFor := func(userName, email, displayName, givenName, active string) string {
		if active != "" {
			active = fmt.Sprintf(`,"active":%s`, active)
		}
		return fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"externalId":%q,"userName":%q,"displayName":%q,"name":{"givenName":%q,"familyName":"Doe"},"emails":[{"value":%q,"type":"work","primary":true}]%s}`,
			userName, userName, displayName, givenName, email, active)
	}
	create := func(t *testing.T) (string, string) {
		t.Helper()
		name := utilrand.GetRandomStringCanonical(8)
		w := request(http.MethodPost, srv.getUserPrefix(dp), bodyFor(name, name+"@example.com", "Before", "Jane", "true"))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		scimID := getAttrs(t, w)["id"].(string)

		w = request(http.MethodPost, srv.getGroupPrefix(dp), fmt.Sprintf(`{"displayName":%q,"members":[{"value":%q}]}`,
			utilrand.GetRandomStringCanonical(8), scimID))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

		usr := getUser(t, scimID)
		require.Len(t, usr.Spec.Groups, 1)
		usr.Spec.Attrs = pbutils.MapToStructMust(map[string]any{"team": "platform"})
		usr.Spec.Session = &corev1.User_Spec_Session{MaxPerUser: 3}
		_, err := srv.coreSrv.UpdateUser(t.Context(), usr)
		require.NoError(t, err)
		return scimID, name
	}
	assertUnchanged := func(t *testing.T, scimID string, usr *corev1.User, link *enterprisev1.DirectoryProviderUser) {
		t.Helper()
		assert.True(t, proto.Equal(usr, getUser(t, scimID)))
		assert.True(t, proto.Equal(link, getLink(t, scimID)))
	}
	assertDisabled := func(t *testing.T, scimID string, usr *corev1.User, link *enterprisev1.DirectoryProviderUser) {
		t.Helper()
		curUsr := getUser(t, scimID)
		assert.True(t, curUsr.Spec.IsDisabled)
		spec := pbutils.Clone(usr.Spec).(*corev1.User_Spec)
		spec.IsDisabled = true
		assert.True(t, proto.Equal(spec, curUsr.Spec))
		assert.Equal(t, usr.Metadata.DisplayName, curUsr.Metadata.DisplayName)
		attrs := link.Status.Attrs.AsMap()
		attrs["active"] = false
		assert.Equal(t, attrs, getLink(t, scimID).Status.Attrs.AsMap())
	}

	_, otherName := create(t)
	otherEmail := otherName + "@example.com"

	for _, tc := range []struct {
		name, email, displayName, givenName string
	}{
		{"EmailInUse", otherEmail, "After", "John"},
		{"InvalidEmail", "invalid", "After", "John"},
		{"NonASCIIEmail", "j\u00f6hn@example.com", "After", "John"},
		{"LongGivenName", "", "After", strings.Repeat("a", 300)},
		{"LongDisplayName", "", strings.Repeat("a", 2000), "John"},
		{"EmailInUseAndLongGivenName", otherEmail, "After", strings.Repeat("a", 300)},
	} {
		t.Run("Put/"+tc.name, func(t *testing.T) {
			scimID, name := create(t)
			path := srv.getUserPrefix(dp) + "/" + scimID
			email := tc.email
			if email == "" {
				email = name + "-new@example.com"
			}
			usr, link := getUser(t, scimID), getLink(t, scimID)

			for _, active := range []string{"true", `"True"`, "null", ""} {
				w := request(http.MethodPut, path, bodyFor(name, email, tc.displayName, tc.givenName, active))
				require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
				assertUnchanged(t, scimID, usr, link)
			}

			for _, active := range []string{"false", `"False"`} {
				w := request(http.MethodPut, path, bodyFor(name, email, tc.displayName, tc.givenName, active))
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assertDisabled(t, scimID, usr, link)
				attrs := getAttrs(t, w)
				assert.Equal(t, scimID, attrs["id"])
				assert.Equal(t, false, attrs["active"])
				assert.Equal(t, "Before", attrs["displayName"])
				assert.Equal(t, getAttrs(t, request(http.MethodGet, path, "")), attrs)
			}

			w := request(http.MethodPut, path, bodyFor(name, email, tc.displayName, tc.givenName, "true"))
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.True(t, getUser(t, scimID).Spec.IsDisabled)

			w = request(http.MethodPut, path, bodyFor(name, name+"-new@example.com", "After", "John", "true"))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			curUsr := getUser(t, scimID)
			assert.False(t, curUsr.Spec.IsDisabled)
			assert.Equal(t, name+"-new@example.com", curUsr.Spec.Email)
			assert.Equal(t, "After", curUsr.Metadata.DisplayName)
			assert.Equal(t, "John", curUsr.Spec.Info.FirstName)
			assert.Equal(t, usr.Spec.Groups, curUsr.Spec.Groups)
		})
	}

	t.Run("Patch", func(t *testing.T) {
		givenNameOp := fmt.Sprintf(`{"op":"replace","path":"name.givenName","value":%q}`, strings.Repeat("a", 300))
		emailOp := fmt.Sprintf(`{"op":"replace","path":"emails[type eq \"work\"].value","value":%q}`, otherEmail)
		for _, ops := range []string{givenNameOp, emailOp + "," + givenNameOp} {
			scimID, _ := create(t)
			path := srv.getUserPrefix(dp) + "/" + scimID
			usr, link := getUser(t, scimID), getLink(t, scimID)

			w := request(http.MethodPatch, path, fmt.Sprintf(`{"Operations":[%s]}`, ops))
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assertUnchanged(t, scimID, usr, link)

			for range 2 {
				w = request(http.MethodPatch, path, fmt.Sprintf(`{"Operations":[%s,{"op":"replace","path":"active","value":false}]}`, ops))
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assertDisabled(t, scimID, usr, link)
				assert.Equal(t, false, getAttrs(t, w)["active"])
			}
		}
	})

	t.Run("AcceptedProfile", func(t *testing.T) {
		scimID, name := create(t)
		w := request(http.MethodPut, srv.getUserPrefix(dp)+"/"+scimID, bodyFor(name, name+"-new@example.com", "After", "John", "false"))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		usr := getUser(t, scimID)
		assert.True(t, usr.Spec.IsDisabled)
		assert.Equal(t, name+"-new@example.com", usr.Spec.Email)
		assert.Equal(t, "After", usr.Metadata.DisplayName)
	})

	t.Run("NoStoredAttrs", func(t *testing.T) {
		scimID, name := create(t)
		usr, link := getUser(t, scimID), getLink(t, scimID)
		link.Status.Attrs = nil
		link, err := srv.octeliumC.EnterpriseC().UpdateDirectoryProviderUser(t.Context(), link)
		require.NoError(t, err)

		w := request(http.MethodPut, srv.getUserPrefix(dp)+"/"+scimID, bodyFor(name, "invalid", "After", "John", "false"))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assertDisabled(t, scimID, usr, link)
	})

	t.Run("RejectedUser", func(t *testing.T) {
		scimID, name := create(t)
		usr := getUser(t, scimID)
		usr.Spec.Type = corev1.User_Spec_TYPE_UNKNOWN
		usr, err := srv.octeliumC.CoreC().UpdateUser(t.Context(), usr)
		require.NoError(t, err)
		link := getLink(t, scimID)

		w := request(http.MethodPut, srv.getUserPrefix(dp)+"/"+scimID, bodyFor(name, "invalid", "After", "John", "false"))
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		assertUnchanged(t, scimID, usr, link)
	})
}
