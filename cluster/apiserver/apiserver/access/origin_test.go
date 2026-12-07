// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package access

import (
	"context"
	"testing"

	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/userctx"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPIOrigin(t *testing.T) {
	sess := &corev1.Session{
		Metadata: &metav1.Metadata{
			Name: "sess",
			Uid:  "5b8a3ba4-bd2f-4b4b-9a5c-1f3c29a1b0c1",
		},
	}
	i := &userctx.UserCtx{Session: sess}

	assert.Equal(t, &accessv1.Origin{
		Type:       accessv1.Origin_API,
		SessionRef: umetav1.GetObjectReference(sess),
	}, apiOrigin(context.Background(), i))

	assert.Equal(t, &accessv1.Origin{
		Type:       accessv1.Origin_MCP,
		SessionRef: umetav1.GetObjectReference(sess),
	}, apiOrigin(WithOriginType(context.Background(), accessv1.Origin_MCP), i))

	for _, typ := range []accessv1.Origin_Type{
		accessv1.Origin_TYPE_UNSET,
		accessv1.Origin_INTEGRATION,
		accessv1.Origin_SYSTEM,
	} {
		assert.Equal(t, accessv1.Origin_API,
			apiOrigin(WithOriginType(context.Background(), typ), i).Type)
	}

	assert.Equal(t, &accessv1.Origin{
		Type: accessv1.Origin_MCP,
	}, apiOrigin(WithOriginType(context.Background(), accessv1.Origin_MCP), &userctx.UserCtx{}))
}

func TestMCPOriginRequest(t *testing.T) {
	l := newLifecycleTest(t)

	requester := l.newUser(t)
	reviewer := l.newUser(t)

	cat := l.newCatalog(t, nil)

	l.newPolicy(t, &accessv1.Policy_Spec_Rule{
		Name:   "deny-mcp",
		Effect: accessv1.Policy_Spec_Rule_DENY,
		Condition: &accessv1.Policy_Spec_Rule_Condition{
			Type: &accessv1.Policy_Spec_Rule_Condition_All_{
				All: &accessv1.Policy_Spec_Rule_Condition_All{
					Of: []*accessv1.Policy_Spec_Rule_Condition{
						catalogCondition(cat),
						{
							Type: &accessv1.Policy_Spec_Rule_Condition_Match{
								Match: `ctx.request.status.origin.type == "MCP"`,
							},
						},
					},
				},
			},
		},
		Message: "Not over MCP",
	})

	mcpCtx := WithOriginType(requester.Ctx(), accessv1.Origin_MCP)

	apiPreview, err := l.userSrv.PreviewRequest(requester.Ctx(),
		&accessv1.Request{Spec: catalogRequestSpec(umetav1.GetObjectReference(cat))})
	require.NoError(t, err)
	assert.Equal(t, accessv1.RequestPreview_NO_MATCH, apiPreview.Outcome)
	assert.Equal(t, accessv1.Origin_API, apiPreview.Request.Status.Origin.Type)

	mcpPreview, err := l.userSrv.PreviewRequest(mcpCtx,
		&accessv1.Request{Spec: catalogRequestSpec(umetav1.GetObjectReference(cat))})
	require.NoError(t, err)
	assert.Equal(t, accessv1.RequestPreview_DENIED, mcpPreview.Outcome)
	assert.Equal(t, "Not over MCP", mcpPreview.Message)
	assert.Equal(t, accessv1.Origin_MCP, mcpPreview.Request.Status.Origin.Type)
	assert.Equal(t, requester.Session.Metadata.Uid, mcpPreview.Request.Status.Origin.SessionRef.Uid)

	created, err := l.userSrv.CreateRequest(mcpCtx, &accessv1.Request{
		Metadata: &metav1.Metadata{},
		Spec:     catalogRequestSpec(umetav1.GetObjectReference(cat)),
	})
	require.NoError(t, err)
	assert.Equal(t, accessv1.Origin_MCP, created.Status.Origin.Type)
	assert.Equal(t, requester.Session.Metadata.Uid, created.Status.Origin.SessionRef.Uid)

	req := l.setPendingReview(t, created, userReviewerStep("lead", reviewer))

	review, err := l.reviewerSrv.SetReviewDecision(WithOriginType(reviewer.Ctx(), accessv1.Origin_MCP),
		&accessv1.SetReviewDecisionRequest{
			RequestRef:           umetav1.GetObjectReference(req),
			Decision:             accessv1.Review_Spec_DECISION_APPROVE,
			ExpectedStepName:     "lead",
			ExpectedSpecRevision: req.Status.SpecRevision,
		})
	require.NoError(t, err)
	assert.Equal(t, accessv1.Origin_MCP, review.Status.Origin.Type)
	assert.Equal(t, reviewer.Session.Metadata.Uid, review.Status.Origin.SessionRef.Uid)
}
