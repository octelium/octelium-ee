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
	"strings"
	"sync"
	"testing"
	"testing/iotest"

	"github.com/gorilla/mux"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/middlewares"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	utils_types "github.com/octelium/octelium/pkg/utils/types"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"golang.org/x/exp/slices"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestGroup(t *testing.T) {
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
		Spec: &enterprisev1.DirectoryProvider_Spec{},
		Status: &enterprisev1.DirectoryProvider_Status{
			Id: utilrand.GetRandomStringCanonical(4),
		},
	})
	assert.Nil(t, err)

	{
		reqURL, _ := url.Parse("http://localhost/scim/v2/Users")
		query := reqURL.Query()
		query.Add("filter", `displayName eq "group1@example.com"`)
		reqURL.RawQuery = query.Encode()

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))
		reqHTTP := httptest.NewRequest("GET", path, nil)

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		w := httptest.NewRecorder()

		srv.handleListGroup(w, reqHTTP)

		resp := w.Result()
		bb, err := io.ReadAll(resp.Body)
		assert.Nil(t, err)
		resp.Body.Close()

		res := &responseGroupList{}
		err = json.Unmarshal(bb, res)
		assert.Nil(t, err)

		assert.Equal(t, 0, len(res.Resources))
	}

	var grp *corev1.Group
	var dpGrp *enterprisev1.DirectoryProviderGroup

	{
		reqURL, _ := url.Parse("http://localhost/scim/v2/Groups")

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))

		req := &resourceGroup{
			resourceCommon: resourceCommon{
				ExternalID: utilrand.GetRandomString(12),
				Schemas:    []string{"urn:ietf:params:scim:schemas:core:2.0:Group"},
				Meta: resourceMeta{
					ResourceType: "Group",
				},
			},
			DisplayName: "group1@example.com",
		}

		reqBody, err := json.Marshal(req)
		assert.Nil(t, err)
		reqHTTP := httptest.NewRequest("POST", path, bytes.NewBuffer(reqBody))

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		w := httptest.NewRecorder()

		srv.handleCreateGroup(w, reqHTTP)

		resp := w.Result()
		bb, err := io.ReadAll(resp.Body)
		assert.Nil(t, err)
		resp.Body.Close()

		assert.Equal(t, http.StatusCreated, resp.StatusCode)

		res := &resourceGroup{}
		err = json.Unmarshal(bb, res)
		assert.Nil(t, err)

		dpGrp, err = srv.octeliumC.EnterpriseC().GetDirectoryProviderGroup(ctx, &rmetav1.GetOptions{
			Uid: res.ID,
		})
		assert.Nil(t, err)
		grp, err = srv.octeliumC.CoreC().GetGroup(ctx, &rmetav1.GetOptions{
			Uid: dpGrp.Status.GroupRef.Uid,
		})
		assert.Nil(t, err)

		scimGroup, err := srv.toGroupSCIM(dpGrp)
		assert.Nil(t, err)
		assert.True(t, reflect.DeepEqual(res, scimGroup))

		assert.Equal(t, "group1@example.com", grp.Metadata.DisplayName)

		{
			reqBody, err := json.Marshal(req)
			assert.Nil(t, err)
			reqHTTP := httptest.NewRequest("POST", path, bytes.NewBuffer(reqBody))

			reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
				DirectoryProvider: idp,
			}))

			w := httptest.NewRecorder()

			srv.handleCreateGroup(w, reqHTTP)

			resp := w.Result()

			assert.Equal(t, http.StatusConflict, resp.StatusCode)
		}
	}

	{
		reqURL, _ := url.Parse("http://localhost/scim/v2/Group")
		query := reqURL.Query()
		query.Add("filter", `displayName eq "group1@example.com"`)
		reqURL.RawQuery = query.Encode()

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))
		reqHTTP := httptest.NewRequest("GET", path, nil)

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		w := httptest.NewRecorder()

		srv.handleListGroup(w, reqHTTP)

		resp := w.Result()
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		bb, err := io.ReadAll(resp.Body)
		assert.Nil(t, err)
		resp.Body.Close()

		res := &responseGroupList{}
		err = json.Unmarshal(bb, res)
		assert.Nil(t, err)

		assert.Equal(t, 1, res.StartIndex)
		assert.Equal(t, 1, len(res.Resources))
		assert.Equal(t, res.Resources[0].ID, dpGrp.Metadata.Uid)
	}

	{
		reqURL, _ := url.Parse(fmt.Sprintf("http://localhost/scim/v2/Groups/%s", dpGrp.Metadata.Uid))

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))
		reqHTTP := httptest.NewRequest("GET", path, nil)

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		reqHTTP = mux.SetURLVars(reqHTTP, map[string]string{
			"uid": dpGrp.Metadata.Uid,
		})

		w := httptest.NewRecorder()

		srv.handleGetGroup(w, reqHTTP)

		resp := w.Result()
		bb, err := io.ReadAll(resp.Body)
		assert.Nil(t, err)
		resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)

		res := &resourceGroup{}
		err = json.Unmarshal(bb, res)
		assert.Nil(t, err)

		assert.Equal(t, res.ID, dpGrp.Metadata.Uid)
	}

	{
		reqURL, _ := url.Parse(fmt.Sprintf("http://localhost/scim/v2/Groups/%s", dpGrp.Metadata.Uid))

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))

		req := &patchRequest{
			Operations: []patchRequestOperations{
				{
					Op:    "Replace",
					Path:  `displayName`,
					Value: "group1b@example.com",
				},
			},
		}
		reqBody, _ := json.Marshal(req)
		reqHTTP := httptest.NewRequest("PATCH", path, bytes.NewBuffer(reqBody))

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		reqHTTP = mux.SetURLVars(reqHTTP, map[string]string{
			"uid": dpGrp.Metadata.Uid,
		})

		w := httptest.NewRecorder()

		srv.handlePatchGroup(w, reqHTTP)

		resp := w.Result()

		assert.Equal(t, http.StatusNoContent, resp.StatusCode)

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
		assert.Nil(t, err)

		scimUsr, err := srv.toUserSCIM(dpUsr)
		assert.Nil(t, err)
		assert.True(t, reflect.DeepEqual(res, scimUsr))

		assert.False(t, usr.Spec.IsDisabled)
	}

	{
		reqURL, _ := url.Parse(fmt.Sprintf("http://localhost/scim/v2/Groups/%s", dpGrp.Metadata.Uid))

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))

		scimUsr, err := srv.toUserSCIM(dpUsr)
		assert.Nil(t, err)

		req := &patchRequest{
			Operations: []patchRequestOperations{
				{
					Op:   "Add",
					Path: `Members`,
					Value: []resourceGroupMember{
						{
							Value:   dpUsr.Metadata.Uid,
							Display: scimUsr.UserName,
						},
					},
				},
			},
		}
		reqBody, _ := json.Marshal(req)
		reqHTTP := httptest.NewRequest("PATCH", path, bytes.NewBuffer(reqBody))

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		reqHTTP = mux.SetURLVars(reqHTTP, map[string]string{
			"uid": dpGrp.Metadata.Uid,
		})

		w := httptest.NewRecorder()

		srv.handlePatchGroup(w, reqHTTP)

		resp := w.Result()

		assert.Equal(t, http.StatusNoContent, resp.StatusCode)

		usr, err = srv.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
		assert.Nil(t, err)

		assert.True(t, ucorev1.ToUser(usr).HasGroupName(grp.Metadata.Name))
	}

	{
		reqURL, _ := url.Parse(fmt.Sprintf("http://localhost/scim/v2/Groups/%s", dpGrp.Metadata.Uid))

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))

		scimUsr, err := srv.toUserSCIM(dpUsr)
		assert.Nil(t, err)

		req := &patchRequest{
			Operations: []patchRequestOperations{
				{
					Op:   "Remove",
					Path: `Members`,
					Value: []resourceGroupMember{
						{
							Value:   dpUsr.Metadata.Uid,
							Display: scimUsr.UserName,
						},
					},
				},
			},
		}
		reqBody, _ := json.Marshal(req)
		reqHTTP := httptest.NewRequest("PATCH", path, bytes.NewBuffer(reqBody))

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		reqHTTP = mux.SetURLVars(reqHTTP, map[string]string{
			"uid": dpGrp.Metadata.Uid,
		})

		w := httptest.NewRecorder()

		srv.handlePatchGroup(w, reqHTTP)

		resp := w.Result()

		assert.Equal(t, http.StatusNoContent, resp.StatusCode)

		usr, err = srv.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
		assert.Nil(t, err)

		assert.False(t, ucorev1.ToUser(usr).HasGroupName(grp.Metadata.Name))
	}

	{
		reqURL, _ := url.Parse(fmt.Sprintf("http://localhost/scim/v2/Groups/%s", dpGrp.Metadata.Uid))

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))

		reqHTTP := httptest.NewRequest("PATCH", path, nil)

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		reqHTTP = mux.SetURLVars(reqHTTP, map[string]string{
			"uid": dpGrp.Metadata.Uid,
		})

		w := httptest.NewRecorder()

		srv.handleDeleteGroup(w, reqHTTP)

		resp := w.Result()

		assert.Equal(t, http.StatusNoContent, resp.StatusCode)

		_, err = srv.octeliumC.CoreC().GetGroup(ctx, &rmetav1.GetOptions{Uid: dpGrp.Metadata.Uid})
		assert.NotNil(t, err)
		assert.True(t, grpcerr.IsNotFound(err))

	}

	{
		reqURL, _ := url.Parse("http://localhost/scim/v2/Groups")

		path := reqURL.String()
		zap.L().Debug("path", zap.String("val", path))

		req := &resourceGroup{
			resourceCommon: resourceCommon{
				ExternalID: utilrand.GetRandomString(12),
				Schemas:    []string{"urn:ietf:params:scim:schemas:core:2.0:Group"},
				Meta: resourceMeta{
					ResourceType: "Group",
				},
			},
			DisplayName: "group2@example.com",
			Members: []resourceGroupMember{
				{
					Value: dpUsr.Metadata.Uid,
				},
			},
		}

		reqBody, err := json.Marshal(req)
		assert.Nil(t, err)
		reqHTTP := httptest.NewRequest("POST", path, bytes.NewBuffer(reqBody))

		reqHTTP = reqHTTP.WithContext(context.WithValue(reqHTTP.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{
			DirectoryProvider: idp,
		}))

		w := httptest.NewRecorder()

		srv.handleCreateGroup(w, reqHTTP)

		resp := w.Result()
		bb, err := io.ReadAll(resp.Body)
		assert.Nil(t, err)
		resp.Body.Close()

		assert.Equal(t, http.StatusCreated, resp.StatusCode)

		res := &resourceGroup{}
		err = json.Unmarshal(bb, res)
		assert.Nil(t, err)

		dpGrp, err = srv.octeliumC.EnterpriseC().GetDirectoryProviderGroup(ctx, &rmetav1.GetOptions{
			Uid: res.ID,
		})
		assert.Nil(t, err)
		grp, err = srv.octeliumC.CoreC().GetGroup(ctx, &rmetav1.GetOptions{
			Uid: dpGrp.Status.GroupRef.Uid,
		})
		assert.Nil(t, err)

		scimGroup, err := srv.toGroupSCIM(dpGrp)
		assert.Nil(t, err)
		assert.True(t, reflect.DeepEqual(res, scimGroup))

		assert.Equal(t, "group2@example.com", grp.Metadata.DisplayName)

		usr, err := srv.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{
			Uid: dpUsr.Status.UserRef.Uid,
		})
		assert.Nil(t, err)

		assert.True(t, slices.Contains(usr.Spec.Groups, grp.Metadata.Name))
	}

}

func TestSCIMGroupBodyValidationBoundaries(t *testing.T) {
	for _, input := range []string{"", "{", "[]", strings.Repeat("x", (1<<20)+1)} {
		request := httptest.NewRequest(http.MethodPost, "/scim/provider/Groups", strings.NewReader(input))
		_, err := (&server{}).unmarshalGroupSCIMFromReqBody(request, httptest.NewRecorder())
		assert.Error(t, err)
	}
	request := httptest.NewRequest(http.MethodPost, "/scim/provider/Groups", strings.NewReader(`{"externalId":"external"}`))
	value, err := (&server{}).unmarshalGroupSCIMFromReqBody(request, httptest.NewRecorder())
	require.NoError(t, err)
	assert.Equal(t, "external", value.ExternalID)
}

func TestSCIMGroupPatchBodyErrors(t *testing.T) {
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
	w = request(http.MethodPost, srv.getGroupPrefix(dp), strings.NewReader(fmt.Sprintf(`{"externalId":"patch-group","displayName":"Before","members":[{"value":%q}]}`, scimUsr.ID)))
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var scimGrp resourceGroup
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
	link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderGroup(t.Context(), &rmetav1.GetOptions{Uid: scimGrp.ID})
	require.NoError(t, err)
	grp, err := srv.octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: link.Status.GroupRef.Uid})
	require.NoError(t, err)
	usrLink, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimUsr.ID})
	require.NoError(t, err)
	usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: usrLink.Status.UserRef.Uid})
	require.NoError(t, err)
	require.Contains(t, usr.Spec.Groups, grp.Metadata.Name)
	patch, err := json.Marshal(&patchRequest{Operations: []patchRequestOperations{
		{Op: "Remove", Path: fmt.Sprintf(`members[value eq "%s"]`, scimUsr.ID)},
	}})
	require.NoError(t, err)
	readErr := fmt.Errorf("private transport failure")
	for _, tc := range []struct {
		name   string
		body   io.Reader
		status int
	}{
		{"Oversized", strings.NewReader(string(patch) + strings.Repeat(" ", (1<<20)+1-len(patch))), http.StatusRequestEntityTooLarge},
		{"ReadFailure", iotest.ErrReader(readErr), http.StatusBadRequest},
		{"ReadFailureAfterValidPatch", io.MultiReader(bytes.NewReader(patch), iotest.ErrReader(readErr)), http.StatusBadRequest},
		{"WrappedSizeFailure", iotest.ErrReader(fmt.Errorf("body read: %w", &http.MaxBytesError{Limit: 1 << 20})), http.StatusRequestEntityTooLarge},
		{"MalformedJSON", strings.NewReader("{"), http.StatusBadRequest},
		{"ExactLimit", strings.NewReader(string(patch) + strings.Repeat(" ", (1<<20)-len(patch))), http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &scimPatchTestBody{Reader: tc.body}
			w := request(http.MethodPatch, srv.getGroupPrefix(dp)+"/"+scimGrp.ID, body)
			assert.True(t, body.closed)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			assert.Equal(t, "application/scim+json", w.Header().Get("Content-Type"))
			updatedGrp, err := srv.octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: grp.Metadata.Uid})
			require.NoError(t, err)
			updatedLink, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderGroup(t.Context(), &rmetav1.GetOptions{Uid: link.Metadata.Uid})
			require.NoError(t, err)
			updatedUsr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
			require.NoError(t, err)
			if tc.status == http.StatusNoContent {
				assert.Equal(t, "Before", updatedGrp.Metadata.DisplayName)
				assert.NotContains(t, updatedUsr.Spec.Groups, grp.Metadata.Name)
				assert.Empty(t, w.Body.String())
				return
			}
			assert.Equal(t, grp.Metadata.ResourceVersion, updatedGrp.Metadata.ResourceVersion)
			assert.Equal(t, "Before", updatedGrp.Metadata.DisplayName)
			assert.Equal(t, link.Metadata.ResourceVersion, updatedLink.Metadata.ResourceVersion)
			assert.Equal(t, usr.Metadata.ResourceVersion, updatedUsr.Metadata.ResourceVersion)
			assert.Contains(t, updatedUsr.Spec.Groups, grp.Metadata.Name)
			var response responseError
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			assert.Equal(t, fmt.Sprint(tc.status), response.Status)
			assert.Equal(t, []string{"urn:ietf:params:scim:api:messages:2.0:Error"}, response.Schemas)
			assert.NotEmpty(t, response.Detail)
			assert.NotContains(t, response.Detail, readErr.Error())
		})
	}
}

func TestSCIMGroupMembershipReplace(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	createUser := func(name string) (string, string) {
		w := request(http.MethodPost, srv.getUserPrefix(dp), fmt.Sprintf(`{"externalId":%q,"userName":%q,"active":true}`, name, name))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimUsr resourceUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimUsr))
		link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimUsr.ID})
		require.NoError(t, err)
		return scimUsr.ID, link.Status.UserRef.Uid
	}
	groupsOf := func(uid string) []string {
		usr, err := srv.octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: uid})
		require.NoError(t, err)
		return usr.Spec.Groups
	}

	aliceID, aliceUID := createUser("alice")
	bobID, bobUID := createUser("bob")

	w := request(http.MethodPost, srv.getGroupPrefix(dp), fmt.Sprintf(`{"externalId":"replace-group","displayName":"Engineering","members":[{"value":%q},{"value":%q}]}`, aliceID, bobID))
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var scimGrp resourceGroup
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
	link, err := srv.octeliumC.EnterpriseC().GetDirectoryProviderGroup(t.Context(), &rmetav1.GetOptions{Uid: scimGrp.ID})
	require.NoError(t, err)
	grp, err := srv.octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: link.Status.GroupRef.Uid})
	require.NoError(t, err)
	require.Contains(t, groupsOf(aliceUID), grp.Metadata.Name)
	require.Contains(t, groupsOf(bobUID), grp.Metadata.Name)

	manual, err := srv.octeliumC.CoreC().CreateUser(t.Context(), &corev1.User{
		Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
		Spec: &corev1.User_Spec{
			Type:   corev1.User_Spec_HUMAN,
			Groups: []string{grp.Metadata.Name},
		},
		Status: &corev1.User_Status{},
	})
	require.NoError(t, err)

	path := srv.getGroupPrefix(dp) + "/" + scimGrp.ID

	t.Run("PutRemovesMissingMembers", func(t *testing.T) {
		w := request(http.MethodPut, path, fmt.Sprintf(`{"displayName":"Engineering","members":[{"value":%q}]}`, aliceID))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Contains(t, groupsOf(aliceUID), grp.Metadata.Name)
		assert.NotContains(t, groupsOf(bobUID), grp.Metadata.Name)
		assert.Contains(t, groupsOf(manual.Metadata.Uid), grp.Metadata.Name)
	})

	t.Run("PutWithoutMembersKeepsMembers", func(t *testing.T) {
		w := request(http.MethodPut, path, `{"displayName":"Engineering"}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Contains(t, groupsOf(aliceUID), grp.Metadata.Name)
		assert.NotContains(t, groupsOf(bobUID), grp.Metadata.Name)
	})

	t.Run("PatchReplaceMembers", func(t *testing.T) {
		w := request(http.MethodPatch, path, fmt.Sprintf(`{"Operations":[{"op":"replace","path":"members","value":[{"value":%q}]}]}`, bobID))
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assert.NotContains(t, groupsOf(aliceUID), grp.Metadata.Name)
		assert.Contains(t, groupsOf(bobUID), grp.Metadata.Name)
		assert.Contains(t, groupsOf(manual.Metadata.Uid), grp.Metadata.Name)
	})

	t.Run("PatchReplaceNoPathMembers", func(t *testing.T) {
		w := request(http.MethodPatch, path, fmt.Sprintf(`{"Operations":[{"op":"replace","value":{"members":[{"value":%q},{"value":%q}]}}]}`, aliceID, bobID))
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assert.Contains(t, groupsOf(aliceUID), grp.Metadata.Name)
		assert.Contains(t, groupsOf(bobUID), grp.Metadata.Name)
	})

	t.Run("PatchReplaceEmptyMembers", func(t *testing.T) {
		w := request(http.MethodPatch, path, `{"Operations":[{"op":"replace","path":"members","value":[]}]}`)
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assert.NotContains(t, groupsOf(aliceUID), grp.Metadata.Name)
		assert.NotContains(t, groupsOf(bobUID), grp.Metadata.Name)
		assert.Contains(t, groupsOf(manual.Metadata.Uid), grp.Metadata.Name)
	})

	t.Run("PatchInvalidMembers", func(t *testing.T) {
		w := request(http.MethodPatch, path, `{"Operations":[{"op":"replace","path":"members","value":"alice"}]}`)
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	})

	for _, tc := range []struct {
		name, patch, displayName string
	}{
		{"PatchDisplayName", `{"Operations":[{"op":"Replace","path":"displayName","value":"Platform"}]}`, "Platform"},
		{"PatchNoPathDisplayName", fmt.Sprintf(`{"Operations":[{"op":"replace","value":{"id":%q,"displayName":"Platform Team"}}]}`, scimGrp.ID), "Platform Team"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := request(http.MethodPatch, path, tc.patch)
			require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			updatedGrp, err := srv.octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: grp.Metadata.Uid})
			require.NoError(t, err)
			assert.Equal(t, tc.displayName, updatedGrp.Metadata.DisplayName)
			assert.Equal(t, grp.Metadata.Name, updatedGrp.Metadata.Name)
			w = request(http.MethodGet, path, "")
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var response resourceGroup
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			assert.Equal(t, tc.displayName, response.DisplayName)
		})
	}

	t.Run("ListFilterCaseInsensitive", func(t *testing.T) {
		for _, filter := range []string{`displayName eq "Platform Team"`, `displayname EQ "Platform Team"`} {
			query := url.Values{}
			query.Set("filter", filter)
			w := request(http.MethodGet, srv.getGroupPrefix(dp)+"?"+query.Encode(), "")
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			res := &responseGroupList{}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), res))
			require.Len(t, res.Resources, 1)
			assert.Equal(t, scimGrp.ID, res.Resources[0].ID)
		}
	})
}

type groupTestClient struct {
	octeliumc.ClientInterface
	coreC *groupTestCoreClient
}

func (c *groupTestClient) CoreC() rcorev1.ResourceServiceClient {
	return c.coreC
}

type groupTestCoreClient struct {
	rcorev1.ResourceServiceClient
	beforeUpdateUser func(usr *corev1.User) error
	beforeGetGroup   func(req *rmetav1.GetOptions) error
	beforeListUser   func(req *rmetav1.ListOptions) error
}

func (c *groupTestCoreClient) UpdateUser(ctx context.Context, in *corev1.User, opts ...grpc.CallOption) (*corev1.User, error) {
	if c.beforeUpdateUser != nil {
		if err := c.beforeUpdateUser(in); err != nil {
			return nil, err
		}
	}
	return c.ResourceServiceClient.UpdateUser(ctx, in, opts...)
}

func (c *groupTestCoreClient) GetGroup(ctx context.Context, in *rmetav1.GetOptions, opts ...grpc.CallOption) (*corev1.Group, error) {
	if c.beforeGetGroup != nil {
		if err := c.beforeGetGroup(in); err != nil {
			return nil, err
		}
	}
	return c.ResourceServiceClient.GetGroup(ctx, in, opts...)
}

func (c *groupTestCoreClient) ListUser(ctx context.Context, in *rmetav1.ListOptions, opts ...grpc.CallOption) (*corev1.UserList, error) {
	if c.beforeListUser != nil {
		if err := c.beforeListUser(in); err != nil {
			return nil, err
		}
	}
	return c.ResourceServiceClient.ListUser(ctx, in, opts...)
}

func TestSCIMGroupDeleteMembership(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	octeliumC := srv.octeliumC
	coreC := &groupTestCoreClient{ResourceServiceClient: octeliumC.CoreC()}
	srv.octeliumC = &groupTestClient{ClientInterface: octeliumC, coreC: coreC}

	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	getUser := func(t *testing.T, uid string) *corev1.User {
		t.Helper()
		usr, err := octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: uid})
		require.NoError(t, err)
		return usr
	}
	createUser := func(t *testing.T) (string, string) {
		t.Helper()
		name := utilrand.GetRandomStringCanonical(8)
		w := request(http.MethodPost, srv.getUserPrefix(dp), fmt.Sprintf(`{"externalId":%q,"userName":%q,"active":true}`, name, name))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimUsr resourceUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimUsr))
		link, err := octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimUsr.ID})
		require.NoError(t, err)
		return scimUsr.ID, link.Status.UserRef.Uid
	}
	createGroup := func(t *testing.T, displayName string, memberIDs ...string) (string, *corev1.Group) {
		t.Helper()
		members := []resourceGroupMember{}
		for _, id := range memberIDs {
			members = append(members, resourceGroupMember{Value: id})
		}
		body, err := json.Marshal(&resourceGroup{DisplayName: displayName, Members: members})
		require.NoError(t, err)
		w := request(http.MethodPost, srv.getGroupPrefix(dp), string(body))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimGrp resourceGroup
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
		link, err := octeliumC.EnterpriseC().GetDirectoryProviderGroup(t.Context(), &rmetav1.GetOptions{Uid: scimGrp.ID})
		require.NoError(t, err)
		grp, err := octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: link.Status.GroupRef.Uid})
		require.NoError(t, err)
		return scimGrp.ID, grp
	}
	deleteCoreGroup := func(t *testing.T, grp *corev1.Group) {
		t.Helper()
		_, err := octeliumC.CoreC().DeleteGroup(t.Context(), &rmetav1.DeleteOptions{Uid: grp.Metadata.Uid})
		require.NoError(t, err)
	}
	assertGroupExists := func(t *testing.T, scimID string, grp *corev1.Group, exists bool) {
		t.Helper()
		_, err := octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: grp.Metadata.Uid})
		assert.Equal(t, exists, err == nil)
		assert.Equal(t, !exists, grpcerr.IsNotFound(err))
		_, err = octeliumC.EnterpriseC().GetDirectoryProviderGroup(t.Context(), &rmetav1.GetOptions{Uid: scimID})
		assert.Equal(t, exists, err == nil)
		assert.Equal(t, !exists, grpcerr.IsNotFound(err))
	}
	disable := func(t *testing.T, scimID, usrUID string) {
		t.Helper()
		w := request(http.MethodPatch, srv.getUserPrefix(dp)+"/"+scimID,
			`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"False"}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.True(t, getUser(t, usrUID).Spec.IsDisabled)
	}

	t.Run("RemovesGroupFromUsers", func(t *testing.T) {
		aliceID, aliceUID := createUser(t)
		bobID, bobUID := createUser(t)
		grpID, grp := createGroup(t, "Delete Members", aliceID, bobID)
		_, kept := createGroup(t, "Kept Members", aliceID)

		manual, err := octeliumC.CoreC().CreateUser(t.Context(), &corev1.User{
			Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
			Spec: &corev1.User_Spec{
				Type:   corev1.User_Spec_WORKLOAD,
				Groups: []string{kept.Metadata.Name, grp.Metadata.Name},
				Authorization: &corev1.User_Spec_Authorization{
					Policies: []string{"deleted-policy"},
				},
			},
			Status: &corev1.User_Status{},
		})
		require.NoError(t, err)
		expected := pbutils.Clone(manual.Spec).(*corev1.User_Spec)
		expected.Groups = []string{kept.Metadata.Name}

		w := request(http.MethodDelete, srv.getGroupPrefix(dp)+"/"+grpID, "")
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assert.Empty(t, w.Body.String())
		assertGroupExists(t, grpID, grp, false)

		assert.Equal(t, []string{kept.Metadata.Name}, getUser(t, aliceUID).Spec.Groups)
		assert.Empty(t, getUser(t, bobUID).Spec.Groups)
		assert.True(t, pbutils.IsEqual(expected, getUser(t, manual.Metadata.Uid).Spec))

		disable(t, aliceID, aliceUID)
		disable(t, bobID, bobUID)
		assert.Equal(t, []string{kept.Metadata.Name}, getUser(t, aliceUID).Spec.Groups)

		w = request(http.MethodDelete, srv.getGroupPrefix(dp)+"/"+grpID, "")
		assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())

		_, recreated := createGroup(t, "Delete Members", bobID)
		assert.Equal(t, grp.Metadata.Name, recreated.Metadata.Name)
		assert.NotContains(t, getUser(t, aliceUID).Spec.Groups, grp.Metadata.Name)
		assert.Contains(t, getUser(t, bobUID).Spec.Groups, grp.Metadata.Name)
	})

	t.Run("CoreGroupAlreadyDeleted", func(t *testing.T) {
		grpID, grp := createGroup(t, "Already Deleted")
		deleteCoreGroup(t, grp)
		w := request(http.MethodDelete, srv.getGroupPrefix(dp)+"/"+grpID, "")
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assertGroupExists(t, grpID, grp, false)
	})

	t.Run("RepairsUsersWithDeletedGroups", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			update func(t *testing.T, usrID, usrUID, grpID string)
		}{
			{"PatchUser", func(t *testing.T, usrID, usrUID, grpID string) {
				disable(t, usrID, usrUID)
			}},
			{"PutUser", func(t *testing.T, usrID, usrUID, grpID string) {
				w := request(http.MethodPut, srv.getUserPrefix(dp)+"/"+usrID, `{"userName":"repaired","active":false}`)
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.True(t, getUser(t, usrUID).Spec.IsDisabled)
			}},
			{"AddMember", func(t *testing.T, usrID, usrUID, grpID string) {
				w := request(http.MethodPatch, srv.getGroupPrefix(dp)+"/"+grpID,
					fmt.Sprintf(`{"Operations":[{"op":"Add","path":"members","value":[{"value":%q}]}]}`, usrID))
				require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			}},
			{"DeleteAnotherGroup", func(t *testing.T, usrID, usrUID, grpID string) {
				otherID, other := createGroup(t, utilrand.GetRandomStringCanonical(8))
				usr := getUser(t, usrUID)
				usr.Spec.Groups = append(usr.Spec.Groups, other.Metadata.Name)
				_, err := octeliumC.CoreC().UpdateUser(t.Context(), usr)
				require.NoError(t, err)
				w := request(http.MethodDelete, srv.getGroupPrefix(dp)+"/"+otherID, "")
				require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
				assert.NotContains(t, getUser(t, usrUID).Spec.Groups, other.Metadata.Name)
				disable(t, usrID, usrUID)
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				usrID, usrUID := createUser(t)
				_, deleted := createGroup(t, utilrand.GetRandomStringCanonical(8), usrID)
				grpID, grp := createGroup(t, utilrand.GetRandomStringCanonical(8), usrID)
				deleteCoreGroup(t, deleted)
				require.Equal(t, []string{deleted.Metadata.Name, grp.Metadata.Name}, getUser(t, usrUID).Spec.Groups)
				if tc.name == "AddMember" {
					grpID, grp = createGroup(t, utilrand.GetRandomStringCanonical(8))
				}

				tc.update(t, usrID, usrUID, grpID)

				assert.NotContains(t, getUser(t, usrUID).Spec.Groups, deleted.Metadata.Name)
				assert.Contains(t, getUser(t, usrUID).Spec.Groups, grp.Metadata.Name)
			})
		}
	})

	t.Run("KeepsGroupWhenUsersCannotBeUpdated", func(t *testing.T) {
		aliceID, aliceUID := createUser(t)
		bobID, bobUID := createUser(t)
		grpID, grp := createGroup(t, "Retry Delete", aliceID, bobID)

		coreC.beforeUpdateUser = func(usr *corev1.User) error {
			if usr.Metadata.Uid == aliceUID {
				return status.Error(codes.Unavailable, "unavailable")
			}
			return nil
		}
		w := request(http.MethodDelete, srv.getGroupPrefix(dp)+"/"+grpID, "")
		coreC.beforeUpdateUser = nil
		assert.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		assertGroupExists(t, grpID, grp, true)
		assert.Contains(t, getUser(t, aliceUID).Spec.Groups, grp.Metadata.Name)

		w = request(http.MethodDelete, srv.getGroupPrefix(dp)+"/"+grpID, "")
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assertGroupExists(t, grpID, grp, false)
		assert.Empty(t, getUser(t, aliceUID).Spec.Groups)
		assert.Empty(t, getUser(t, bobUID).Spec.Groups)
	})

	t.Run("KeepsConcurrentUserChanges", func(t *testing.T) {
		usrID, usrUID := createUser(t)
		grpID, grp := createGroup(t, "Concurrent Delete", usrID)
		_, added := createGroup(t, "Concurrent Added")

		changes := 0
		coreC.beforeUpdateUser = func(*corev1.User) error {
			if changes++; changes > 1 {
				return nil
			}
			usr := getUser(t, usrUID)
			usr.Spec.IsDisabled = true
			usr.Spec.Groups = append(usr.Spec.Groups, added.Metadata.Name)
			_, err := octeliumC.CoreC().UpdateUser(t.Context(), usr)
			return err
		}
		w := request(http.MethodDelete, srv.getGroupPrefix(dp)+"/"+grpID, "")
		coreC.beforeUpdateUser = nil
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assert.Equal(t, 2, changes)
		assertGroupExists(t, grpID, grp, false)
		assert.True(t, getUser(t, usrUID).Spec.IsDisabled)
		assert.Equal(t, []string{added.Metadata.Name}, getUser(t, usrUID).Spec.Groups)
	})

	t.Run("KeepsGroupsOnOtherErrors", func(t *testing.T) {
		usrID, usrUID := createUser(t)
		_, first := createGroup(t, "Errors First", usrID)
		_, second := createGroup(t, "Errors Second", usrID)
		groups := []string{first.Metadata.Name, second.Metadata.Name}
		path := srv.getUserPrefix(dp) + "/" + usrID

		w := request(http.MethodPatch, path, `{"Operations":[{"op":"Replace","path":"emails[type eq \"work\"].value","value":"invalid"}]}`)
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		assert.Equal(t, groups, getUser(t, usrUID).Spec.Groups)

		deleteCoreGroup(t, first)
		coreC.beforeGetGroup = func(req *rmetav1.GetOptions) error {
			if req.Name == second.Metadata.Name {
				return status.Error(codes.Unavailable, "unavailable")
			}
			return nil
		}
		w = request(http.MethodPatch, path, `{"Operations":[{"op":"Replace","path":"active","value":false}]}`)
		coreC.beforeGetGroup = nil
		assert.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		assert.Equal(t, groups, getUser(t, usrUID).Spec.Groups)

		disable(t, usrID, usrUID)
		assert.Equal(t, []string{second.Metadata.Name}, getUser(t, usrUID).Spec.Groups)
	})
}

func TestSCIMGroupPatchOperations(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	octeliumC := srv.octeliumC
	coreC := &groupTestCoreClient{ResourceServiceClient: octeliumC.CoreC()}
	srv.octeliumC = &groupTestClient{ClientInterface: octeliumC, coreC: coreC}

	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	type member struct {
		scimID, uid string
	}
	members := map[string]*member{}
	replacements := []string{"$UNKNOWN", vutils.UUIDv4()}
	for _, name := range []string{"alice", "bob", "carol"} {
		w := request(http.MethodPost, srv.getUserPrefix(dp), fmt.Sprintf(`{"externalId":%q,"userName":%q,"active":true}`, name, name))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimUsr resourceUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimUsr))
		link, err := octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimUsr.ID})
		require.NoError(t, err)
		members[name] = &member{scimID: scimUsr.ID, uid: link.Status.UserRef.Uid}
		replacements = append(replacements, "$"+strings.ToUpper(name), scimUsr.ID)
	}
	replacer := strings.NewReplacer(replacements...)

	type testGroup struct {
		scimID, displayName string
		grp                 *corev1.Group
		manualUID           string
	}
	createGroup := func(t *testing.T) *testGroup {
		t.Helper()
		ret := &testGroup{displayName: utilrand.GetRandomStringCanonical(8)}
		w := request(http.MethodPost, srv.getGroupPrefix(dp), replacer.Replace(
			fmt.Sprintf(`{"externalId":"before","displayName":%q,"members":[{"value":"$ALICE"},{"value":"$BOB"}]}`, ret.displayName)))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimGrp resourceGroup
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
		ret.scimID = scimGrp.ID
		link, err := octeliumC.EnterpriseC().GetDirectoryProviderGroup(t.Context(), &rmetav1.GetOptions{Uid: scimGrp.ID})
		require.NoError(t, err)
		ret.grp, err = octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: link.Status.GroupRef.Uid})
		require.NoError(t, err)
		manual, err := octeliumC.CoreC().CreateUser(t.Context(), &corev1.User{
			Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
			Spec: &corev1.User_Spec{
				Type:   corev1.User_Spec_HUMAN,
				Groups: []string{ret.grp.Metadata.Name},
			},
			Status: &corev1.User_Status{},
		})
		require.NoError(t, err)
		ret.manualUID = manual.Metadata.Uid
		return ret
	}
	patchGroup := func(grp *testGroup, operations string) *httptest.ResponseRecorder {
		return request(http.MethodPatch, srv.getGroupPrefix(dp)+"/"+grp.scimID, replacer.Replace(
			fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[%s]}`, operations)))
	}
	assertMembers := func(t *testing.T, grp *testGroup, names ...string) {
		t.Helper()
		for name, itm := range members {
			usr, err := octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: itm.uid})
			require.NoError(t, err)
			assert.Equal(t, slices.Contains(names, name), slices.Contains(usr.Spec.Groups, grp.grp.Metadata.Name), name)
		}
		manual, err := octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: grp.manualUID})
		require.NoError(t, err)
		assert.Equal(t, []string{grp.grp.Metadata.Name}, manual.Spec.Groups)
	}
	assertAttrs := func(t *testing.T, grp *testGroup, displayName, externalID string) {
		t.Helper()
		w := request(http.MethodGet, srv.getGroupPrefix(dp)+"/"+grp.scimID, "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var scimGrp resourceGroup
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
		assert.Equal(t, grp.scimID, scimGrp.ID)
		assert.Equal(t, displayName, scimGrp.DisplayName)
		assert.Equal(t, externalID, scimGrp.ExternalID)
		updated, err := octeliumC.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: grp.grp.Metadata.Uid})
		require.NoError(t, err)
		assert.Equal(t, displayName, updated.Metadata.DisplayName)
		assert.Equal(t, grp.grp.Metadata.Name, updated.Metadata.Name)
	}

	type testStep struct {
		operations  string
		displayName string
		externalID  string
		members     []string
	}
	for _, tc := range []struct {
		name  string
		steps []testStep
	}{
		{"Okta", []testStep{
			{`{"op":"replace","value":{"id":"$ALICE","displayName":"Okta Group"}}`, "Okta Group", "before", []string{"alice", "bob"}},
			{`{"op":"remove","path":"members[value eq \"$ALICE\"]"},{"op":"add","path":"members","value":[{"value":"$CAROL","display":"carol"}]}`,
				"Okta Group", "before", []string{"bob", "carol"}},
			{`{"op":"replace","path":"members","value":[{"value":"$ALICE","display":"alice"},{"value":"$CAROL","display":"carol"}]}`,
				"Okta Group", "before", []string{"alice", "carol"}},
		}},
		{"EntraID", []testStep{
			{`{"op":"Replace","path":"displayName","value":"Entra Group"}`, "Entra Group", "before", []string{"alice", "bob"}},
			{`{"op":"Replace","path":"externalId","value":"8aa1a0c0-c4c3-4bc0-b4a5-2ef676900159"}`,
				"Entra Group", "8aa1a0c0-c4c3-4bc0-b4a5-2ef676900159", []string{"alice", "bob"}},
			{`{"op":"Add","path":"members","value":[{"$ref":null,"value":"$CAROL"}]}`,
				"Entra Group", "8aa1a0c0-c4c3-4bc0-b4a5-2ef676900159", []string{"alice", "bob", "carol"}},
			{`{"op":"Remove","path":"members","value":[{"$ref":null,"value":"$ALICE"}]}`,
				"Entra Group", "8aa1a0c0-c4c3-4bc0-b4a5-2ef676900159", []string{"bob", "carol"}},
		}},
		{"EntraIDCompliant", []testStep{
			{`{"op":"replace","value":{"displayName":"QZ8VBENMYTC0","externalId":"dfbf417d-687d-4f93-9211-d6e5110fa616"}}`,
				"QZ8VBENMYTC0", "dfbf417d-687d-4f93-9211-d6e5110fa616", []string{"alice", "bob"}},
			{`{"op":"remove","path":"members[value eq \"$ALICE\"]"}`,
				"QZ8VBENMYTC0", "dfbf417d-687d-4f93-9211-d6e5110fa616", []string{"bob"}},
		}},
		{"Authentik", []testStep{
			{`{"op":"replace","value":{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"externalId":"authentik","displayName":"Authentik Group"}}`,
				"Authentik Group", "authentik", []string{"alice", "bob"}},
			{`{"op":"replace","path":"displayName","value":"Authentik AWS"},{"op":"replace","path":"externalId","value":"authentik-aws"}`,
				"Authentik AWS", "authentik-aws", []string{"alice", "bob"}},
			{`{"op":"add","path":"members","value":[{"value":"$CAROL"}]},{"op":"remove","path":"members[value eq \"$BOB\"]"}`,
				"Authentik AWS", "authentik-aws", []string{"alice", "carol"}},
		}},
		{"SailPointIdentityIQ", []testStep{
			{`{"op":"add","value":{"members":{"value":"$CAROL"}}}`, "", "before", []string{"alice", "bob", "carol"}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grp := createGroup(t)
			for _, step := range tc.steps {
				w := patchGroup(grp, step.operations)
				require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
				assert.Empty(t, w.Body.String())
				displayName := step.displayName
				if displayName == "" {
					displayName = grp.displayName
				}
				assertAttrs(t, grp, displayName, step.externalID)
				assertMembers(t, grp, step.members...)
			}
		})
	}

	for _, tc := range []struct {
		name, operations string
		members          []string
	}{
		{"AddObject", `{"op":"add","path":"members","value":{"value":"$CAROL"}}`, []string{"alice", "bob", "carol"}},
		{"AddStrings", `{"op":"add","path":"members","value":["$CAROL"]}`, []string{"alice", "bob", "carol"}},
		{"AddNoPathList", `{"op":"Add","value":{"members":[{"value":"$CAROL"}]}}`, []string{"alice", "bob", "carol"}},
		{"AddExisting", `{"op":"add","value":{"members":{"value":"$ALICE"}}}`, []string{"alice", "bob"}},
		{"AddPrefix", `{"op":"add","path":"urn:ietf:params:scim:schemas:core:2.0:Group:members","value":[{"value":"$CAROL"}]}`,
			[]string{"alice", "bob", "carol"}},
		{"AddNoPathPrefix", `{"op":"add","value":{"URN:ietf:params:scim:schemas:core:2.0:Group:Members":[{"value":"$CAROL"}]}}`,
			[]string{"alice", "bob", "carol"}},
		{"RemoveObject", `{"op":"remove","path":"members","value":{"value":"$ALICE"}}`, []string{"bob"}},
		{"RemoveStrings", `{"op":"remove","path":"members","value":["$ALICE","$BOB"]}`, nil},
		{"RemoveNoPathObject", `{"op":"remove","value":{"members":{"value":"$ALICE"}}}`, []string{"bob"}},
		{"RemoveNoPathList", `{"op":"Remove","value":{"Members":[{"value":"$ALICE"},{"value":"$BOB"}]}}`, nil},
		{"RemoveNotMember", `{"op":"remove","path":"members","value":[{"value":"$CAROL"}]}`, []string{"alice", "bob"}},
		{"RemoveFilterSpaces", `{"op":"remove","path":" Members [ value  EQ  \"$ALICE\" ] "}`, []string{"bob"}},
		{"RemoveFilterNoSpace", `{"op":"remove","path":"members[value eq\"$ALICE\"]"}`, []string{"bob"}},
		{"RemoveFilterSingleQuotes", `{"op":"remove","path":"members[ value eq '$ALICE' ]"}`, []string{"bob"}},
		{"RemoveFilterPrefix", `{"op":"remove","path":"urn:ietf:params:scim:schemas:core:2.0:Group:members[value eq \"$ALICE\"]"}`, []string{"bob"}},
		{"RemoveFilterNullValue", `{"op":"remove","path":"members[value eq \"$ALICE\"]","value":null}`, []string{"bob"}},
		{"RemoveAll", `{"op":"remove","path":"members"}`, nil},
		{"RemoveAllNull", `{"op":"Remove","path":"Members","value":null}`, nil},
		{"RemoveAllAndAdd", `{"op":"remove","path":"members"},{"op":"add","path":"members","value":[{"value":"$ALICE"},{"value":"$CAROL"}]}`,
			[]string{"alice", "carol"}},
		{"AddAndRemoveAll", `{"op":"add","path":"members","value":[{"value":"$CAROL"}]},{"op":"remove","path":"members"}`, nil},
		{"AddAndRemove", `{"op":"add","path":"members","value":[{"value":"$CAROL"}]},{"op":"remove","path":"members[value eq \"$CAROL\"]"}`,
			[]string{"alice", "bob"}},
		{"RemoveAndAdd", `{"op":"remove","path":"members[value eq \"$ALICE\"]"},{"op":"add","path":"members","value":[{"value":"$ALICE"}]}`,
			[]string{"alice", "bob"}},
		{"ReplaceAndRemove", `{"op":"replace","path":"members","value":[{"value":"$ALICE"},{"value":"$CAROL"}]},{"op":"remove","path":"members[value eq \"$ALICE\"]"}`,
			[]string{"carol"}},
		{"RemoveAndReplace", `{"op":"remove","path":"members[value eq \"$ALICE\"]"},{"op":"replace","path":"members","value":[{"value":"$ALICE"}]}`,
			[]string{"alice"}},
		{"ReplaceStrings", `{"op":"replace","path":"members","value":["$BOB","$CAROL"]}`, []string{"bob", "carol"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grp := createGroup(t)
			w := patchGroup(grp, tc.operations)
			require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			assertMembers(t, grp, tc.members...)
			assertAttrs(t, grp, grp.displayName, "before")
		})
	}

	for _, tc := range []struct {
		name, operations, displayName, externalID string
	}{
		{"AddDisplayName", `{"op":"add","path":"displayName","value":"Added"}`, "Added", "before"},
		{"AddNoPathDisplayName", `{"op":"add","value":{"displayName":"Added","externalId":"added","members":null}}`, "Added", "added"},
		{"PrefixDisplayName", `{"op":"replace","path":"urn:ietf:params:scim:schemas:core:2.0:Group:displayName","value":"Prefix"}`, "Prefix", "before"},
		{"AddExternalID", `{"op":"add","path":"externalId","value":"added"}`, "", "added"},
		{"NullExternalID", `{"op":"replace","value":{"displayName":"Null","externalId":null}}`, "Null", "before"},
		{"RemoveExternalID", `{"op":"remove","path":"externalId"}`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grp := createGroup(t)
			w := patchGroup(grp, tc.operations)
			require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			displayName := tc.displayName
			if displayName == "" {
				displayName = grp.displayName
			}
			assertAttrs(t, grp, displayName, tc.externalID)
			assertMembers(t, grp, "alice", "bob")
		})
	}

	t.Run("Ignored", func(t *testing.T) {
		grp := createGroup(t)
		for _, operations := range []string{
			`{"op":"remove"}`,
			`{"op":"remove","value":"members"}`,
			`{"op":"remove","value":{"members":null}}`,
			`{"op":"remove","value":{"members":[]}}`,
			`{"op":"remove","value":{"displayName":"After"}}`,
			`{"op":"remove","path":"members","value":[]}`,
			`{"op":"remove","path":"members","value":[{"display":"alice"}]}`,
			`{"op":"remove","path":"members.value"}`,
			`{"op":"remove","path":"members[value eq $ALICE]"}`,
			`{"op":"remove","path":"members[display eq \"alice\"]"}`,
			`{"op":"remove","path":"members[type eq \"User\"]"}`,
			`{"op":"remove","path":"displayName"}`,
			`{"op":"remove","path":"id"}`,
			`{"op":"add","value":"members"}`,
			`{"op":"add","path":"members","value":[]}`,
			`{"op":"add","path":"members[value eq \"$CAROL\"]","value":[{"value":"$CAROL"}]}`,
			`{"op":"add","path":"nickName","value":"After"}`,
			`{"op":"replace","path":"members[value eq \"$ALICE\"]","value":[{"value":"$CAROL"}]}`,
			`{"op":"replace","value":{"id":"$CAROL","meta":{"resourceType":"User"},"nickName":"After"}}`,
		} {
			w := patchGroup(grp, operations)
			require.Equal(t, http.StatusNoContent, w.Code, operations)
			assertMembers(t, grp, "alice", "bob")
			assertAttrs(t, grp, grp.displayName, "before")
		}
	})

	t.Run("Invalid", func(t *testing.T) {
		grp := createGroup(t)
		for _, operations := range []string{
			`{"op":"add","path":"members"}`,
			`{"op":"add","path":"members","value":"$CAROL"}`,
			`{"op":"add","path":"members","value":{"display":"carol"}}`,
			`{"op":"add","value":{"members":"$CAROL"}}`,
			`{"op":"add","path":"displayName","value":1}`,
			`{"op":"add","path":"externalId","value":1}`,
			`{"op":"remove","path":"members","value":"$ALICE"}`,
			`{"op":"remove","path":"members","value":{}}`,
			`{"op":"remove","path":"members","value":{"display":"alice"}}`,
			`{"op":"remove","value":{"members":"$ALICE"}}`,
			`{"op":"replace","value":"After"}`,
			`{"op":"replace","path":"externalId","value":{"value":"after"}}`,
			`{"op":"replace","path":"members","value":{"value":"$CAROL"}}`,
			`{"op":"move","path":"members"}`,
		} {
			for _, prefix := range []string{
				"",
				`{"op":"add","path":"members","value":[{"value":"$CAROL"}]},`,
				`{"op":"remove","path":"members"},{"op":"replace","value":{"displayName":"After","externalId":"after"}},`,
			} {
				w := patchGroup(grp, prefix+operations)
				require.Equal(t, http.StatusBadRequest, w.Code, operations)
				assertMembers(t, grp, "alice", "bob")
				assertAttrs(t, grp, grp.displayName, "before")
			}
		}
	})

	t.Run("KeepsAccessWhenMembersAreSentAgain", func(t *testing.T) {
		grp := createGroup(t)
		var updated []string
		coreC.beforeUpdateUser = func(usr *corev1.User) error {
			updated = append(updated, usr.Metadata.Uid)
			return nil
		}
		defer func() {
			coreC.beforeUpdateUser = nil
		}()
		w := patchGroup(grp, `{"op":"remove","path":"members"},{"op":"add","path":"members","value":[{"value":"$ALICE"},{"value":"$CAROL"}]}`)
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assert.ElementsMatch(t, []string{members["bob"].uid, members["carol"].uid}, updated)
		assertMembers(t, grp, "alice", "carol")
	})

	t.Run("RemoveAllReportsFailure", func(t *testing.T) {
		grp := createGroup(t)
		coreC.beforeUpdateUser = func(usr *corev1.User) error {
			if usr.Metadata.Uid == members["alice"].uid {
				return fmt.Errorf("could not update User")
			}
			return nil
		}
		w := patchGroup(grp, `{"op":"remove","path":"members"}`)
		assert.GreaterOrEqual(t, w.Code, http.StatusBadRequest, w.Body.String())
		assertMembers(t, grp, "alice")

		coreC.beforeUpdateUser = nil
		w = patchGroup(grp, `{"op":"remove","path":"members"}`)
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assertMembers(t, grp)
	})

	t.Run("UnknownMember", func(t *testing.T) {
		grp := createGroup(t)
		for _, operations := range []string{
			`{"op":"add","value":{"members":{"value":"$UNKNOWN"}}}`,
			`{"op":"remove","value":{"members":{"value":"$UNKNOWN"}}}`,
			`{"op":"add","path":"members","value":["$UNKNOWN"]}`,
		} {
			w := patchGroup(grp, operations)
			assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			assertMembers(t, grp, "alice", "bob")
		}
	})

	createMember := func(t *testing.T) *member {
		t.Helper()
		w := request(http.MethodPost, srv.getUserPrefix(dp), fmt.Sprintf(`{"userName":%q}`, utilrand.GetRandomStringCanonical(8)))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimUsr resourceUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimUsr))
		link, err := octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimUsr.ID})
		require.NoError(t, err)
		return &member{scimID: scimUsr.ID, uid: link.Status.UserRef.Uid}
	}

	for _, tc := range []struct {
		name  string
		getID func(t *testing.T) string
	}{
		{"NeverExisted", func(t *testing.T) string {
			return vutils.UUIDv4()
		}},
		{"DeletedByIdP", func(t *testing.T) string {
			usr := createMember(t)
			w := request(http.MethodDelete, srv.getUserPrefix(dp)+"/"+usr.scimID, "")
			require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			return usr.scimID
		}},
		{"DeletedInOctelium", func(t *testing.T) string {
			usr := createMember(t)
			_, err := octeliumC.CoreC().DeleteUser(t.Context(), &rmetav1.DeleteOptions{Uid: usr.uid})
			require.NoError(t, err)
			return usr.scimID
		}},
		{"NestedGroup", func(t *testing.T) string {
			return createGroup(t).scimID
		}},
		{"OtherDirectoryProvider", func(t *testing.T) string {
			usr, err := octeliumC.CoreC().CreateUser(t.Context(), &corev1.User{
				Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
				Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN},
				Status:   &corev1.User_Status{},
			})
			require.NoError(t, err)
			link, err := octeliumC.EnterpriseC().CreateDirectoryProviderUser(t.Context(), &enterprisev1.DirectoryProviderUser{
				Metadata: &metav1.Metadata{Name: usr.Metadata.Name},
				Spec:     &enterprisev1.DirectoryProviderUser_Spec{},
				Status: &enterprisev1.DirectoryProviderUser_Status{
					UserRef:              umetav1.GetObjectReference(usr),
					DirectoryProviderRef: &metav1.ObjectReference{Uid: vutils.UUIDv4()},
				},
			})
			require.NoError(t, err)
			t.Cleanup(func() {
				usr, err := octeliumC.CoreC().GetUser(context.Background(), &rmetav1.GetOptions{Uid: usr.Metadata.Uid})
				require.NoError(t, err)
				assert.Empty(t, usr.Spec.Groups)
			})
			return link.Metadata.Uid
		}},
	} {
		t.Run("SkipsUnknownMember"+tc.name, func(t *testing.T) {
			memberID := tc.getID(t)
			for _, step := range []struct {
				operations, displayName string
				members                 []string
			}{
				{`{"op":"add","path":"members","value":[{"value":"$ID"},{"value":"$CAROL"}]}`, "", []string{"alice", "bob", "carol"}},
				{`{"op":"Add","path":"members","value":[{"value":"$CAROL"},{"value":"$ID"}]}`, "", []string{"alice", "bob", "carol"}},
				{`{"op":"add","path":"members","value":[{"value":"$ID"}]},{"op":"add","path":"members","value":[{"value":"$CAROL"}]}`,
					"", []string{"alice", "bob", "carol"}},
				{`{"op":"add","value":{"members":{"value":"$ID"}}},{"op":"replace","path":"displayName","value":"After"}`,
					"After", []string{"alice", "bob"}},
				{`{"op":"replace","path":"members","value":[{"value":"$ID"},{"value":"$ALICE"},{"value":"$CAROL"}]}`,
					"", []string{"alice", "carol"}},
				{`{"op":"replace","value":{"displayName":"After","members":[{"value":"$ID"}]}}`, "After", nil},
				{`{"op":"remove","path":"members[value eq \"$ID\"]"}`, "", []string{"alice", "bob"}},
				{`{"op":"Remove","path":"members","value":[{"value":"$ID"},{"value":"$ALICE"}]}`, "", []string{"bob"}},
				{`{"op":"remove","path":"members[value eq \"$ID\"]"},{"op":"add","path":"members","value":[{"value":"$CAROL"}]}`,
					"", []string{"alice", "bob", "carol"}},
			} {
				grp := createGroup(t)
				w := patchGroup(grp, strings.ReplaceAll(step.operations, "$ID", memberID))
				require.Equal(t, http.StatusNoContent, w.Code, step.operations)
				assert.Empty(t, w.Body.String())
				assertMembers(t, grp, step.members...)
				displayName := step.displayName
				if displayName == "" {
					displayName = grp.displayName
				}
				assertAttrs(t, grp, displayName, "before")
			}
		})
	}

	t.Run("SkipsMemberDeletedDuringReplace", func(t *testing.T) {
		first, second := createMember(t), createMember(t)
		grp := createGroup(t)
		w := patchGroup(grp, fmt.Sprintf(`{"op":"replace","path":"members","value":[%q,%q]}`, first.scimID, second.scimID))
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())

		var updated []string
		coreC.beforeUpdateUser = func(usr *corev1.User) error {
			updated = append(updated, usr.Metadata.Uid)
			if len(updated) > 1 {
				return nil
			}
			other := first.uid
			if usr.Metadata.Uid == first.uid {
				other = second.uid
			}
			_, err := octeliumC.CoreC().DeleteUser(t.Context(), &rmetav1.DeleteOptions{Uid: other})
			return err
		}
		defer func() {
			coreC.beforeUpdateUser = nil
		}()
		w = patchGroup(grp, `{"op":"replace","path":"members","value":[]}`)
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		require.Len(t, updated, 1)
		usr, err := octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: updated[0]})
		require.NoError(t, err)
		assert.Empty(t, usr.Spec.Groups)
	})

	t.Run("UnknownMemberKeepsFailure", func(t *testing.T) {
		for _, tc := range []struct {
			operations string
			members    []string
		}{
			{`{"op":"add","path":"members","value":[{"value":"$CAROL"},{"value":"$UNKNOWN"}]}`, []string{"alice", "bob", "carol"}},
			{`{"op":"remove","path":"members[value eq \"$ALICE\"]"},{"op":"remove","path":"members[value eq \"$UNKNOWN\"]"}`, []string{"bob"}},
			{`{"op":"replace","path":"members","value":[{"value":"$UNKNOWN"},{"value":"$BOB"}]}`, []string{"bob"}},
		} {
			grp := createGroup(t)
			coreC.beforeUpdateUser = func(usr *corev1.User) error {
				return status.Error(codes.Unavailable, "could not update User")
			}
			w := patchGroup(grp, tc.operations)
			coreC.beforeUpdateUser = nil
			assert.Equal(t, http.StatusInternalServerError, w.Code, tc.operations)
			assertMembers(t, grp, "alice", "bob")

			w = patchGroup(grp, tc.operations)
			assert.Equal(t, http.StatusNoContent, w.Code, tc.operations)
			assertMembers(t, grp, tc.members...)
		}
	})

	t.Run("InvalidMemberID", func(t *testing.T) {
		grp := createGroup(t)
		for _, operations := range []string{
			`{"op":"add","path":"members","value":[{"value":"carol"}]}`,
			`{"op":"add","path":"members","value":[{"value":"$CAROL"},{"value":""}]}`,
			`{"op":"add","path":"members","value":[{"value":"$CAROL"}]},{"op":"remove","path":"members[value eq \"alice\"]"}`,
			`{"op":"remove","path":"members[value eq \"$ALICE\"]"},{"op":"add","path":"members","value":["carol@example.com"]}`,
			`{"op":"replace","path":"members","value":[{"value":"$CAROL"},{"value":"alice"}]}`,
			`{"op":"replace","value":{"displayName":"After","externalId":"after","members":[{"value":"alice"}]}}`,
		} {
			w := patchGroup(grp, operations)
			require.Equal(t, http.StatusBadRequest, w.Code, operations)
			assertMembers(t, grp, "alice", "bob")
			assertAttrs(t, grp, grp.displayName, "before")
		}

		w := patchGroup(grp, `{"op":"add","path":"members","value":[{"value":"carol"}]},{"op":"replace","path":"members","value":[{"value":"$ALICE"}]}`)
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assertMembers(t, grp, "alice")
	})

	putGroup := func(grp *testGroup, members string) *httptest.ResponseRecorder {
		return request(http.MethodPut, srv.getGroupPrefix(dp)+"/"+grp.scimID, replacer.Replace(
			fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"externalId":"after","displayName":"After","members":%s}`, members)))
	}

	t.Run("NoReadableMembers", func(t *testing.T) {
		grp := createGroup(t)
		for _, value := range []string{
			`[{"display":"alice"}]`,
			`[{"display":"alice"},{"display":"bob"}]`,
			`[{"$ref":"https://example.com/scim/Users/$ALICE","type":"User"}]`,
			`[{"id":"$ALICE"}]`,
			`[{"value":null,"display":"alice"}]`,
			`[{"value":1}]`,
			`[{"value":["$ALICE"]}]`,
			`[{}]`,
			`[null]`,
			`[""]`,
			`[1]`,
			`[["$ALICE"]]`,
			`[{"value":""}]`,
			`[{"value":"alice"}]`,
			`[{"value":"alice@example.com"},{"value":"bob@example.com"}]`,
		} {
			w := putGroup(grp, value)
			require.Equal(t, http.StatusBadRequest, w.Code, value)
			assertMembers(t, grp, "alice", "bob")
			assertAttrs(t, grp, grp.displayName, "before")

			for _, operations := range []string{
				`{"op":"replace","path":"members","value":%s}`,
				`{"op":"Replace","path":"urn:ietf:params:scim:schemas:core:2.0:Group:members","value":%s}`,
				`{"op":"replace","value":{"displayName":"After","externalId":"after","members":%s}}`,
				`{"op":"replace","path":"members","value":%s},{"op":"add","path":"members","value":[{"value":"$CAROL"}]}`,
				`{"op":"remove","path":"members[value eq \"$ALICE\"]"},{"op":"replace","path":"members","value":%s}`,
			} {
				w := patchGroup(grp, fmt.Sprintf(operations, value))
				require.Equal(t, http.StatusBadRequest, w.Code, operations, value)
				assertMembers(t, grp, "alice", "bob")
				assertAttrs(t, grp, grp.displayName, "before")
			}
		}
	})

	for _, tc := range []struct {
		name, value string
		members     []string
	}{
		{"Empty", `[]`, nil},
		{"UnknownMember", `[{"value":"$UNKNOWN"}]`, nil},
		{"NoDisplay", `[{"value":"$ALICE","display":null},{"value":"$CAROL"}]`, []string{"alice", "carol"}},
		{"UnreadableFirst", `[{"display":"bob"},{"value":"$ALICE"},{"value":"$CAROL"}]`, []string{"alice", "carol"}},
		{"UnreadableLast", `[{"value":"$ALICE"},{"value":null},{},null]`, []string{"alice"}},
	} {
		t.Run("ReplaceMembers"+tc.name, func(t *testing.T) {
			grp := createGroup(t)
			w := putGroup(grp, tc.value)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assertMembers(t, grp, tc.members...)
			assertAttrs(t, grp, "After", "after")

			grp = createGroup(t)
			w = patchGroup(grp, fmt.Sprintf(`{"op":"replace","path":"members","value":%s}`, tc.value))
			require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			assertMembers(t, grp, tc.members...)
			assertAttrs(t, grp, grp.displayName, "before")
		})
	}
}

func TestSCIMGroupMembers(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	octeliumC := srv.octeliumC
	coreC := &groupTestCoreClient{ResourceServiceClient: octeliumC.CoreC()}
	srv.octeliumC = &groupTestClient{ClientInterface: octeliumC, coreC: coreC}

	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	type testUser struct {
		scimID, uid string
	}
	createUser := func(t *testing.T, email string) *testUser {
		t.Helper()
		name := utilrand.GetRandomStringCanonical(8)
		if email == "" {
			email = fmt.Sprintf("%s@example.com", name)
		}
		w := request(http.MethodPost, srv.getUserPrefix(dp), fmt.Sprintf(
			`{"externalId":%q,"userName":%q,"active":true,"emails":[{"primary":true,"type":"work","value":%q}]}`, name, name, email))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var scimUsr resourceUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimUsr))
		link, err := octeliumC.EnterpriseC().GetDirectoryProviderUser(t.Context(), &rmetav1.GetOptions{Uid: scimUsr.ID})
		require.NoError(t, err)
		return &testUser{scimID: scimUsr.ID, uid: link.Status.UserRef.Uid}
	}
	getUser := func(t *testing.T, usr *testUser) *corev1.User {
		t.Helper()
		ret, err := octeliumC.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: usr.uid})
		require.NoError(t, err)
		return ret
	}
	setGroups := func(t *testing.T, usr *testUser, groups ...string) {
		t.Helper()
		itm := getUser(t, usr)
		itm.Spec.Groups = groups
		_, err := octeliumC.CoreC().UpdateUser(t.Context(), itm)
		require.NoError(t, err)
	}
	getBody := func(displayName string, usrs ...*testUser) string {
		members := []resourceGroupMember{}
		for _, usr := range usrs {
			members = append(members, resourceGroupMember{Value: usr.scimID, Display: "display-" + usr.scimID})
		}
		body, err := json.Marshal(map[string]any{"displayName": displayName, "members": members})
		require.NoError(t, err)
		return string(body)
	}
	getMemberIDs := func(t *testing.T, w *httptest.ResponseRecorder) []string {
		t.Helper()
		var scimGrp resourceGroup
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
		ret := []string{}
		for _, member := range scimGrp.Members {
			ret = append(ret, member.Value)
		}
		return ret
	}
	getIDs := func(usrs ...*testUser) []string {
		ret := []string{}
		for _, usr := range usrs {
			ret = append(ret, usr.scimID)
		}
		return ret
	}

	type testGroup struct {
		path, displayName, name string
	}
	createGroup := func(t *testing.T, usrs ...*testUser) *testGroup {
		t.Helper()
		displayName := utilrand.GetRandomStringCanonical(8)
		w := request(http.MethodPost, srv.getGroupPrefix(dp), getBody(displayName, usrs...))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		assert.Equal(t, getIDs(usrs...), getMemberIDs(t, w))
		var scimGrp resourceGroup
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
		link, err := octeliumC.EnterpriseC().GetDirectoryProviderGroup(t.Context(), &rmetav1.GetOptions{Uid: scimGrp.ID})
		require.NoError(t, err)
		return &testGroup{
			path:        srv.getGroupPrefix(dp) + "/" + scimGrp.ID,
			displayName: displayName,
			name:        link.Status.GroupRef.Name,
		}
	}
	patchGroup := func(t *testing.T, grp *testGroup, operations string) {
		t.Helper()
		w := request(http.MethodPatch, grp.path,
			fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[%s]}`, operations))
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	}
	addMember := func(t *testing.T, grp *testGroup, usr *testUser) {
		t.Helper()
		patchGroup(t, grp, fmt.Sprintf(`{"op":"add","path":"members","value":[{"value":%q}]}`, usr.scimID))
	}
	removeMember := func(t *testing.T, grp *testGroup, usr *testUser) {
		t.Helper()
		patchGroup(t, grp, fmt.Sprintf(`{"op":"remove","path":"members[value eq \"%s\"]"}`, usr.scimID))
	}
	assertMembers := func(t *testing.T, grp *testGroup, usrs ...*testUser) {
		t.Helper()
		w := request(http.MethodGet, grp.path, "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.ElementsMatch(t, getIDs(usrs...), getMemberIDs(t, w))
	}
	assertAccess := func(t *testing.T, grp *testGroup, usr *testUser, isMember bool) {
		t.Helper()
		assert.Equal(t, isMember, slices.Contains(getUser(t, usr).Spec.Groups, grp.name))
	}
	failUpdate := func(t *testing.T, usrs ...*testUser) {
		t.Helper()
		coreC.beforeUpdateUser = func(itm *corev1.User) error {
			for _, usr := range usrs {
				if usr.uid == itm.Metadata.Uid {
					return status.Error(codes.Unavailable, "")
				}
			}
			return nil
		}
		t.Cleanup(func() { coreC.beforeUpdateUser = nil })
	}

	alice, bob, carol := createUser(t, ""), createUser(t, ""), createUser(t, "")

	t.Run("Current", func(t *testing.T) {
		grp := createGroup(t, alice, bob)
		assertMembers(t, grp, alice, bob)

		addMember(t, grp, carol)
		assertMembers(t, grp, alice, bob, carol)

		removeMember(t, grp, alice)
		assertMembers(t, grp, bob, carol)

		w := request(http.MethodPut, grp.path, getBody(grp.displayName, alice))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, getIDs(alice), getMemberIDs(t, w))
		assertMembers(t, grp, alice)

		w = request(http.MethodPut, grp.path, fmt.Sprintf(`{"displayName":%q}`, grp.displayName))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assertMembers(t, grp, alice)

		patchGroup(t, grp, `{"op":"remove","path":"members"}`)
		assertMembers(t, grp)
		w = request(http.MethodGet, grp.path, "")
		assert.NotContains(t, w.Body.String(), "members")
	})

	t.Run("KeepsDisplay", func(t *testing.T) {
		grp := createGroup(t, alice)
		addMember(t, grp, bob)
		var scimGrp resourceGroup
		w := request(http.MethodGet, grp.path, "")
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
		assert.ElementsMatch(t, []resourceGroupMember{
			{Value: alice.scimID, Display: "display-" + alice.scimID},
			{Value: bob.scimID},
		}, scimGrp.Members)
	})

	t.Run("ChangedInOctelium", func(t *testing.T) {
		dave := createUser(t, "")
		grp := createGroup(t, alice, dave)
		manual, err := octeliumC.CoreC().CreateUser(t.Context(), &corev1.User{
			Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
			Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN, Groups: []string{grp.name}},
			Status:   &corev1.User_Status{},
		})
		require.NoError(t, err)
		_, err = octeliumC.EnterpriseC().CreateDirectoryProviderUser(t.Context(), &enterprisev1.DirectoryProviderUser{
			Metadata: &metav1.Metadata{Name: manual.Metadata.Name},
			Spec:     &enterprisev1.DirectoryProviderUser_Spec{},
			Status: &enterprisev1.DirectoryProviderUser_Status{
				UserRef:              umetav1.GetObjectReference(manual),
				DirectoryProviderRef: &metav1.ObjectReference{Uid: vutils.UUIDv4()},
			},
		})
		require.NoError(t, err)
		assertMembers(t, grp, alice, dave)

		setGroups(t, bob, grp.name)
		assertMembers(t, grp, alice, bob, dave)

		setGroups(t, bob)
		assertMembers(t, grp, alice, dave)

		_, err = octeliumC.CoreC().DeleteUser(t.Context(), &rmetav1.DeleteOptions{Uid: dave.uid})
		require.NoError(t, err)
		assertMembers(t, grp, alice)
	})

	t.Run("SharedUser", func(t *testing.T) {
		email := fmt.Sprintf("%s@example.com", utilrand.GetRandomStringCanonical(8))
		first, second := createUser(t, email), createUser(t, email)
		require.Equal(t, first.uid, second.uid)

		assertMembers(t, createGroup(t, first), first)
		assertMembers(t, createGroup(t, second), second)
		assertMembers(t, createGroup(t, first, second), first, second)

		grp := createGroup(t, alice)
		addMember(t, grp, first)
		assertAccess(t, grp, first, true)
		assertMembers(t, grp, alice)
	})

	t.Run("ExcludedAttributes", func(t *testing.T) {
		grp := createGroup(t, alice)
		filter := "filter=" + url.QueryEscape(fmt.Sprintf(`displayName eq "%s"`, grp.displayName))
		for _, tc := range []struct {
			query      string
			isExcluded bool
		}{
			{"excludedAttributes=members", true},
			{"excludedAttributes=Members", true},
			{"excludedAttributes=meta,%20members", true},
			{"excludedAttributes=urn:ietf:params:scim:schemas:core:2.0:Group:members", true},
			{"excludedAttributes=", false},
			{"excludedAttributes=meta", false},
			{"excludedAttributes=membership", false},
			{"count=100", false},
		} {
			w := request(http.MethodGet, grp.path+"?"+tc.query, "")
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), grp.displayName)
			assert.Equal(t, tc.isExcluded, !strings.Contains(w.Body.String(), "members"), tc.query)

			w = request(http.MethodGet, srv.getGroupPrefix(dp)+"?"+tc.query+"&"+filter, "")
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), grp.displayName)
			assert.Equal(t, tc.isExcluded, !strings.Contains(w.Body.String(), "members"), tc.query)
		}

		coreC.beforeListUser = func(req *rmetav1.ListOptions) error {
			t.Errorf("Unexpected ListUser: %+v", req)
			return nil
		}
		defer func() { coreC.beforeListUser = nil }()
		w := request(http.MethodGet, grp.path+"?excludedAttributes=members", "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	})

	t.Run("LastMembersOnFailure", func(t *testing.T) {
		grp := createGroup(t, alice, bob)
		removeMember(t, grp, bob)

		coreC.beforeListUser = func(req *rmetav1.ListOptions) error {
			return status.Error(codes.ResourceExhausted, "")
		}
		assertMembers(t, grp, alice, bob)

		coreC.beforeListUser = nil
		assertMembers(t, grp, alice)
	})

	t.Run("LargeGroup", func(t *testing.T) {
		grp := createGroup(t, alice)
		usrs := make([]*testUser, userLinksPerPage+1)
		errs := make([]error, len(usrs))
		idxs := make(chan int)
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for idx := range idxs {
					usrs[idx], errs[idx] = func() (*testUser, error) {
						name := fmt.Sprintf("%s-%d", utilrand.GetRandomStringCanonical(8), idx)
						spec := &corev1.User_Spec{Type: corev1.User_Spec_HUMAN}
						if idx%4 == 0 {
							spec.Groups = []string{grp.name}
						}
						usr, err := octeliumC.CoreC().CreateUser(t.Context(), &corev1.User{
							Metadata: &metav1.Metadata{Name: name}, Spec: spec, Status: &corev1.User_Status{},
						})
						if err != nil {
							return nil, err
						}
						link, err := octeliumC.EnterpriseC().CreateDirectoryProviderUser(t.Context(), &enterprisev1.DirectoryProviderUser{
							Metadata: &metav1.Metadata{Name: name},
							Spec:     &enterprisev1.DirectoryProviderUser_Spec{},
							Status: &enterprisev1.DirectoryProviderUser_Status{
								UserRef:              umetav1.GetObjectReference(usr),
								DirectoryProviderRef: umetav1.GetObjectReference(dp),
							},
						})
						if err != nil {
							return nil, err
						}
						return &testUser{scimID: link.Metadata.Uid, uid: usr.Metadata.Uid}, nil
					}()
				}
			})
		}
		for idx := range usrs {
			idxs <- idx
		}
		close(idxs)
		wg.Wait()

		members := []*testUser{alice}
		for idx, usr := range usrs {
			require.NoError(t, errs[idx])
			if idx%4 == 0 {
				members = append(members, usr)
			}
		}
		require.Greater(t, len(members), maxUserLinkLookups)
		assertMembers(t, grp, members...)
	})

	t.Run("PutReportsFailedAdd", func(t *testing.T) {
		grp := createGroup(t, alice)
		body := getBody("After "+grp.displayName, carol, &testUser{scimID: vutils.UUIDv4()}, bob)

		failUpdate(t, carol)
		w := request(http.MethodPut, grp.path, body)
		require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		assertMembers(t, grp, bob)

		coreC.beforeUpdateUser = nil
		w = request(http.MethodPut, grp.path, body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, getIDs(carol, bob), getMemberIDs(t, w))
		assert.Contains(t, w.Body.String(), "After "+grp.displayName)
		assertMembers(t, grp, bob, carol)
	})

	t.Run("PutReportsFailedRemove", func(t *testing.T) {
		grp := createGroup(t, alice, bob)

		failUpdate(t, bob)
		w := request(http.MethodPut, grp.path, getBody(grp.displayName, carol))
		require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		assertAccess(t, grp, bob, true)
		assertMembers(t, grp, bob, carol)

		coreC.beforeUpdateUser = nil
		coreC.beforeListUser = func(req *rmetav1.ListOptions) error {
			return status.Error(codes.Unavailable, "")
		}
		w = request(http.MethodPut, grp.path, getBody(grp.displayName, carol))
		coreC.beforeListUser = nil
		require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		assertAccess(t, grp, bob, true)

		w = request(http.MethodPut, grp.path, getBody(grp.displayName, carol))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assertAccess(t, grp, bob, false)
		assertMembers(t, grp, carol)
	})

	t.Run("SkippedMembers", func(t *testing.T) {
		rejected := createUser(t, "")
		itm := getUser(t, rejected)
		itm.Spec.Email = "invalid"
		_, err := octeliumC.CoreC().UpdateUser(t.Context(), itm)
		require.NoError(t, err)

		body := getBody(utilrand.GetRandomStringCanonical(8),
			alice, rejected, &testUser{scimID: vutils.UUIDv4()}, &testUser{scimID: "bob@example.com"}, &testUser{}, bob)
		w := request(http.MethodPost, srv.getGroupPrefix(dp), body)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		assert.Equal(t, getIDs(alice, bob), getMemberIDs(t, w))

		var scimGrp resourceGroup
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
		grp := &testGroup{path: srv.getGroupPrefix(dp) + "/" + scimGrp.ID}
		assertMembers(t, grp, alice, bob)

		w = request(http.MethodPut, grp.path, body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, getIDs(alice, bob), getMemberIDs(t, w))
		assertMembers(t, grp, alice, bob)
	})

	t.Run("PostReturnsAddedMembers", func(t *testing.T) {
		body := getBody(utilrand.GetRandomStringCanonical(8), alice, bob, carol)

		failUpdate(t, bob)
		w := request(http.MethodPost, srv.getGroupPrefix(dp), body)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		assert.Equal(t, getIDs(alice, carol), getMemberIDs(t, w))

		var scimGrp resourceGroup
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &scimGrp))
		grp := &testGroup{path: srv.getGroupPrefix(dp) + "/" + scimGrp.ID}
		assertMembers(t, grp, alice, carol)

		coreC.beforeUpdateUser = nil
		w = request(http.MethodPut, grp.path, body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assertMembers(t, grp, alice, bob, carol)
	})
}
