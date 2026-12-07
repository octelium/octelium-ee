// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package suite

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	eeharness "github.com/octelium/octelium-ee/cluster/e2e/harness"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const accessMCPService = "access-mcp.octelium"

type accessMCPRequest struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Reason string `json:"reason"`
	Origin string `json:"origin"`
}

func callAccessMCP(ctx context.Context, h *eeharness.H, token string,
	name string, args map[string]any, out any) error {
	res, err := h.HTTPPublicToken(accessMCPService, token).R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("Accept", "application/json, text/event-stream").
		SetHeader("MCP-Protocol-Version", "2025-06-18").
		SetBody(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      name,
				"arguments": args,
			},
		}).
		Post("/mcp")
	if err != nil {
		return err
	}

	if res.StatusCode() != http.StatusOK {
		return errors.Errorf("got status %d: %s", res.StatusCode(), res.String())
	}

	var ret struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Result struct {
			IsError           bool            `json:"isError"`
			StructuredContent json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(res.Body(), &ret); err != nil {
		return err
	}

	if ret.Error != nil {
		return errors.Errorf("%s failed: %s", name, ret.Error.Message)
	}

	if ret.Result.IsError {
		return errors.Errorf("%s failed: %s", name, res.String())
	}

	if out == nil {
		return nil
	}

	return json.Unmarshal(ret.Result.StructuredContent, out)
}

func testAccessMCP(t *testing.T, ch *harness.H) {
	h := eeharness.Wrap(ch)

	ctx := t.Context()

	svc, err := h.CoreC().GetService(ctx, &metav1.GetOptions{Name: accessMCPService})
	require.NoError(t, err)
	assert.Equal(t, corev1.Service_Spec_MCP, svc.Spec.Mode)

	h.MustWaitService(t, accessMCPService)

	c := newAccessCast(t, h)

	h.CreateAccessPolicy(t, c.autoApproveRule("auto-approve-mcp"))

	a := h.NewActorWithAuthorization(t, &corev1.User_Spec_Authorization{
		InlinePolicies: eeharness.ServicePolicy("access-mcp", svc),
	})

	t.Run("RequiresAuthentication", func(t *testing.T) {
		res, err := h.HTTPPublic(accessMCPService).R().
			SetHeader("Content-Type", "application/json").
			SetHeader("Accept", "application/json, text/event-stream").
			SetBody(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`).
			Post("/mcp")
		require.NoError(t, err)
		assert.Equal(t, http.StatusUnauthorized, res.StatusCode())
	})

	t.Run("DeniedForAnUnauthorizedSession", func(t *testing.T) {
		token := h.AccessToken(t, h.CreateWorkloadUser(t, nil))

		h.Eventually(t, "the access MCP Service to deny an unauthorized Session",
			eeharness.PropagationBudget, func(ctx context.Context) error {
				err := callAccessMCP(ctx, h, token, "list_catalogs", map[string]any{}, nil)
				if err == nil || !strings.Contains(err.Error(), "got status 403") {
					return errors.Errorf("got %v, want a 403 status", err)
				}
				return nil
			})
	})

	var created accessMCPRequest

	t.Run("CreatesARequestForItsCaller", func(t *testing.T) {
		h.Eventually(t, "the access MCP Service to list the Catalog", eeharness.PropagationBudget,
			func(ctx context.Context) error {
				var catalogs struct {
					Catalogs []struct {
						Name string `json:"name"`
					} `json:"catalogs"`
				}
				if err := callAccessMCP(ctx, h, a.Token, "list_catalogs", map[string]any{
					"query": c.alphaCatalog.Metadata.Name,
				}, &catalogs); err != nil {
					return err
				}
				if len(catalogs.Catalogs) != 1 {
					return errors.Errorf("got %d Catalogs", len(catalogs.Catalogs))
				}
				return nil
			})

		require.NoError(t, callAccessMCP(ctx, h, a.Token, "create_request", map[string]any{
			"catalog":         c.alphaCatalog.Metadata.Name,
			"justification":   "e2e",
			"durationMinutes": 5,
		}, &created))
		require.NotEmpty(t, created.Name)
		assert.Equal(t, "PENDING", created.State)
		assert.Equal(t, "MCP", created.Origin)

		var fetched accessMCPRequest
		require.NoError(t, callAccessMCP(ctx, h, a.Token, "get_request", map[string]any{
			"name": created.Name,
		}, &fetched))
		assert.Equal(t, created.Name, fetched.Name)
		assert.Equal(t, "MCP", fetched.Origin)

		req, err := h.AccessC().GetRequest(ctx, &metav1.GetOptions{Name: created.Name})
		require.NoError(t, err)
		assert.Equal(t, accessv1.Origin_MCP, req.Status.Origin.Type)
		assert.NotNil(t, req.Status.Origin.SessionRef)
		assert.Equal(t, a.User.Metadata.Uid, req.Status.UserRef.Uid)

		h.WaitRequestState(t, req, accessv1.Request_Status_State_APPROVED, eeharness.RequestBudget)
	})

	t.Run("EndsTheAccess", func(t *testing.T) {
		require.NotEmpty(t, created.Name)

		var ended accessMCPRequest
		require.NoError(t, callAccessMCP(ctx, h, a.Token, "end_access", map[string]any{
			"name": created.Name,
		}, &ended))
		assert.Equal(t, "EXPIRED", ended.State)
		assert.Equal(t, "ENDED_EARLY", ended.Reason)
	})

	t.Run("CannotReadOtherUsersRequests", func(t *testing.T) {
		require.NotEmpty(t, created.Name)

		other := h.NewActorWithAuthorization(t, &corev1.User_Spec_Authorization{
			InlinePolicies: eeharness.ServicePolicy("access-mcp", svc),
		})

		var refused bool
		h.Eventually(t, "the access MCP Service to answer another User",
			eeharness.PropagationBudget, func(ctx context.Context) error {
				err := callAccessMCP(ctx, h, other.Token, "get_request", map[string]any{
					"name": created.Name,
				}, nil)
				if err != nil && strings.Contains(err.Error(), "got status") {
					return err
				}
				refused = err != nil
				return nil
			})
		assert.True(t, refused, "another User could read the Request")
	})
}
