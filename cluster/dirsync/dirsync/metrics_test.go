// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package dirsync

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSCIMMetrics(t *testing.T) {
	srv, handler, dp := newSCIMPatchTestServer(t)
	octeliumC := &temporaryErrorTestClient{ClientInterface: srv.octeliumC}
	srv.octeliumC = octeliumC
	m := metricstest.New(t)

	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Octelium-Session-Uid", dp.Status.SessionRef.Uid)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	create := func(path, body string) string {
		w := request(http.MethodPost, path, body)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var res resourceCommon
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		return res.ID
	}
	getChanges := func() map[string]int {
		ret := map[string]int{}
		for _, operation := range []string{"CREATE", "UPDATE", "DEACTIVATE", "DELETE", "MEMBERSHIP"} {
			for _, outcome := range []string{metrics.OutcomeSuccess, metrics.OutcomeFailure} {
				if val := int(m.GetValue(metricsee.DirectoryChanges.Definition,
					metrics.AttrOperation.String(operation), metrics.AttrOutcome.String(outcome))); val > 0 {
					ret[operation+" "+outcome] = val
				}
			}
		}
		return ret
	}
	getRejections := func(reason string) int {
		return int(m.GetValue(metricsee.DirectorySCIMRejections.Definition, metrics.AttrReason.String(reason)))
	}

	usrs, grps := srv.getUserPrefix(dp), srv.getGroupPrefix(dp)
	usrID := create(usrs, `{"userName":"alice","active":true}`)
	grpID := create(grps, `{"displayName":"Engineering"}`)
	usr, grp := usrs+"/"+usrID, grps+"/"+grpID
	assert.Equal(t, map[string]int{"CREATE SUCCESS": 2}, getChanges())

	members := fmt.Sprintf(`{"displayName":"Engineering","members":[{"value":%q}]}`, usrID)
	for _, tc := range []struct {
		method, path, body string
		want               int
		changes            map[string]int
	}{
		{http.MethodGet, usr, "", http.StatusOK, map[string]int{"CREATE SUCCESS": 2}},
		{http.MethodPut, usr, `{"userName":"alice","active":true}`, http.StatusOK, map[string]int{"CREATE SUCCESS": 2}},
		{http.MethodPut, usr, `{"userName":"alice","displayName":"Alice","active":true}`, http.StatusOK,
			map[string]int{"CREATE SUCCESS": 2, "UPDATE SUCCESS": 1}},
		{http.MethodPut, grp, members, http.StatusOK,
			map[string]int{"CREATE SUCCESS": 2, "UPDATE SUCCESS": 1, "MEMBERSHIP SUCCESS": 1}},
		{http.MethodPut, grp, members, http.StatusOK,
			map[string]int{"CREATE SUCCESS": 2, "UPDATE SUCCESS": 1, "MEMBERSHIP SUCCESS": 1}},
		{http.MethodPut, grp, `{"displayName":"Platform","members":[]}`, http.StatusOK,
			map[string]int{"CREATE SUCCESS": 2, "UPDATE SUCCESS": 2, "MEMBERSHIP SUCCESS": 2}},
		{http.MethodPatch, usr, `{"Operations":[{"op":"replace","path":"active","value":false}]}`, http.StatusOK,
			map[string]int{"CREATE SUCCESS": 2, "UPDATE SUCCESS": 2, "MEMBERSHIP SUCCESS": 2, "DEACTIVATE SUCCESS": 1}},
		{http.MethodPatch, usr, `{"Operations":[{"op":"replace","path":"active","value":false}]}`, http.StatusOK,
			map[string]int{"CREATE SUCCESS": 2, "UPDATE SUCCESS": 2, "MEMBERSHIP SUCCESS": 2, "DEACTIVATE SUCCESS": 1}},
	} {
		w := request(tc.method, tc.path, tc.body)
		require.Equal(t, tc.want, w.Code, w.Body.String())
		assert.Equal(t, tc.changes, getChanges(), "%s %s %s", tc.method, tc.path, tc.body)
	}
	assert.Empty(t, m.ListPoints(metricsee.DirectorySCIMRejections.Definition))

	request(http.MethodPost, usrs, `{`)
	assert.Equal(t, 1, getRejections("INVALID"))
	assert.Equal(t, 1, getChanges()["CREATE FAILURE"])

	request(http.MethodGet, usrs+"/5f9b2c57-3a46-4f43-9a37-4a3a8f6c1c11", "")
	assert.Equal(t, 1, getRejections("INVALID"))
	request(http.MethodPatch, usrs+"/5f9b2c57-3a46-4f43-9a37-4a3a8f6c1c11", "{}")
	assert.Equal(t, 2, getRejections("INVALID"))

	octeliumC.err = status.Error(codes.DeadlineExceeded, "unavailable")
	request(http.MethodDelete, usr, "")
	assert.Equal(t, 1, getRejections("INTERNAL"))
	assert.Equal(t, 1, getChanges()["DELETE FAILURE"])
	octeliumC.err = nil

	assert.Equal(t, http.StatusNoContent, request(http.MethodDelete, usr, "").Code)
	assert.Equal(t, http.StatusNoContent, request(http.MethodDelete, grp, "").Code)
	assert.Equal(t, 2, getChanges()["DELETE SUCCESS"])

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, usrs, nil))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Equal(t, 1, getRejections("UNAUTHENTICATED"))
}

func TestGetSCIMRejectionReason(t *testing.T) {
	for _, tc := range []struct {
		method string
		status int
		want   string
	}{
		{http.MethodGet, http.StatusOK, ""},
		{http.MethodPost, http.StatusCreated, ""},
		{http.MethodGet, http.StatusNotFound, ""},
		{http.MethodPatch, http.StatusNotFound, "INVALID"},
		{http.MethodPost, http.StatusConflict, "INVALID"},
		{http.MethodGet, http.StatusUnauthorized, "UNAUTHENTICATED"},
		{http.MethodGet, http.StatusInternalServerError, "INTERNAL"},
		{http.MethodPut, http.StatusServiceUnavailable, "INTERNAL"},
	} {
		assert.Equal(t, tc.want, getSCIMRejectionReason(tc.method, tc.status), "%s %d", tc.method, tc.status)
	}
}
