// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package accessmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/access"
	"github.com/octelium/octelium-ee/cluster/common/accesscmd"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/admin"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/user"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/tests/tstuser"
	"github.com/octelium/octelium/cluster/common/userctx"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type testEnv struct {
	ctx       context.Context
	octeliumC octeliumc.ClientInterface
	adminSrv  *admin.Server
	usrSrv    *user.Server
	mainSrv   *access.ServerMain
	httpSrv   *httptest.Server

	mu    sync.Mutex
	users map[string]*tstuser.User
}

func newTestEnv(t *testing.T) *testEnv {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	adminSrv, err := admin.NewServer(ctx, &admin.Opts{
		OcteliumC:  tst.C.OcteliumC,
		IsEmbedded: true,
	})
	require.NoError(t, err)

	ret := &testEnv{
		ctx:       ctx,
		octeliumC: tst.C.OcteliumC,
		adminSrv:  adminSrv,
		usrSrv:    user.NewServer(tst.C.OcteliumC),
		mainSrv:   access.NewServerMain(tst.C.OcteliumC),
		users:     make(map[string]*tstuser.User),
	}

	srv, err := newServer(ctx, tst.C.OcteliumC, ret.getUserCtx)
	require.NoError(t, err)

	ret.httpSrv = httptest.NewServer(srv.getHTTPHandler())
	t.Cleanup(ret.httpSrv.Close)

	return ret
}

func (e *testEnv) getUserCtx(ctx context.Context, sessionUID string) (context.Context, error) {
	e.mu.Lock()
	usr, ok := e.users[sessionUID]
	e.mu.Unlock()
	if !ok {
		return nil, grpcutils.NotFound("Session UID not Found")
	}

	return context.WithValue(ctx, "octelium-user-ctx", usr.Ctx().Value("octelium-user-ctx")), nil
}

func (e *testEnv) newUser(t *testing.T) *tstuser.User {
	usr, err := tstuser.NewUser(e.octeliumC, e.adminSrv, e.usrSrv, nil)
	require.NoError(t, err)

	e.mu.Lock()
	e.users[usr.Session.Metadata.Uid] = usr
	e.mu.Unlock()

	return usr
}

func (e *testEnv) newCatalog(t *testing.T, fn func(spec *accessv1.Catalog_Spec)) *accessv1.Catalog {
	svc, err := e.octeliumC.CoreC().CreateService(e.ctx, &corev1.Service{
		Metadata: &metav1.Metadata{
			Name: fmt.Sprintf("%s.default", utilrand.GetRandomStringCanonical(8)),
		},
		Spec:   &corev1.Service_Spec{},
		Status: &corev1.Service_Status{},
	})
	require.NoError(t, err)

	spec := &accessv1.Catalog_Spec{
		ResourceCollection: &accessv1.Catalog_Spec_ResourceCollection{
			Service: &accessv1.Catalog_Spec_ResourceCollection_Service{
				Services: []string{svc.Metadata.Name},
			},
		},
		AccessLevels: []*accessv1.Catalog_Spec_AccessLevel{
			{
				Name: "full",
				Type: &accessv1.Catalog_Spec_AccessLevel_Full_{
					Full: &accessv1.Catalog_Spec_AccessLevel_Full{},
				},
				MaxDuration: &metav1.Duration{
					Type: &metav1.Duration_Hours{
						Hours: 2,
					},
				},
			},
		},
	}

	if fn != nil {
		fn(spec)
	}

	ret, err := e.mainSrv.CreateCatalog(e.ctx, &accessv1.Catalog{
		Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
		Spec:     spec,
	})
	require.NoError(t, err)

	return ret
}

func reviewStep(name string, usr *tstuser.User) *accessv1.Policy_Spec_Rule_Action_Review_Step {
	return &accessv1.Policy_Spec_Rule_Action_Review_Step{
		Name:                name,
		ApprovalRequirement: accessv1.Policy_Spec_Rule_Action_Review_Step_ANY,
		Reviewers: []*accessv1.Policy_Spec_Rule_Action_Review_Step_Reviewer{
			{
				Type: &accessv1.Policy_Spec_Rule_Action_Review_Step_Reviewer_User_{
					User: &accessv1.Policy_Spec_Rule_Action_Review_Step_Reviewer_User{
						UserRef: umetav1.GetObjectReference(usr.Usr),
					},
				},
			},
		},
	}
}

func (e *testEnv) newPolicy(t *testing.T, cat *accessv1.Catalog, effect accessv1.Policy_Spec_Rule_Effect,
	step *accessv1.Policy_Spec_Rule_Action_Review_Step) {
	rule := &accessv1.Policy_Spec_Rule{
		Name:   "rule",
		Effect: effect,
		Condition: &accessv1.Policy_Spec_Rule_Condition{
			Type: &accessv1.Policy_Spec_Rule_Condition_Resource_{
				Resource: &accessv1.Policy_Spec_Rule_Condition_Resource{
					Type: &accessv1.Policy_Spec_Rule_Condition_Resource_CatalogRef{
						CatalogRef: umetav1.GetObjectReference(cat),
					},
				},
			},
		},
	}

	if step != nil {
		rule.Action = &accessv1.Policy_Spec_Rule_Action{
			Type: &accessv1.Policy_Spec_Rule_Action_Review_{
				Review: &accessv1.Policy_Spec_Rule_Action_Review{
					Steps: []*accessv1.Policy_Spec_Rule_Action_Review_Step{step},
				},
			},
		}
	}

	_, err := e.mainSrv.CreatePolicy(e.ctx, &accessv1.Policy{
		Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
		Spec: &accessv1.Policy_Spec{
			Rules: []*accessv1.Policy_Spec_Rule{rule},
		},
	})
	require.NoError(t, err)
}

func (e *testEnv) getRequest(t *testing.T, name string) *accessv1.Request {
	ret, err := e.octeliumC.AccessC().GetRequest(e.ctx, &rmetav1.GetOptions{Name: name})
	require.NoError(t, err)
	return ret
}

func (e *testEnv) setPendingReview(t *testing.T, name string,
	step *accessv1.Policy_Spec_Rule_Action_Review_Step) *accessv1.Request {
	req := e.getRequest(t, name)

	req.Status.Rule = &accessv1.Policy_Spec_Rule{
		Name:   "rule",
		Effect: accessv1.Policy_Spec_Rule_REVIEW,
		Action: &accessv1.Policy_Spec_Rule_Action{
			Type: &accessv1.Policy_Spec_Rule_Action_Review_{
				Review: &accessv1.Policy_Spec_Rule_Action_Review{
					Steps: []*accessv1.Policy_Spec_Rule_Action_Review_Step{step},
				},
			},
		},
	}
	req.Status.State.Reason = accessv1.Request_Status_State_AWAITING_REVIEW
	require.NoError(t, accesscmd.StartReviewStep(e.ctx, &accesscmd.StartReviewStepOpts{
		OcteliumC: e.octeliumC,
		Request:   req,
		Index:     0,
	}))

	req, err := e.octeliumC.AccessC().UpdateRequest(e.ctx, req)
	require.NoError(t, err)
	return req
}

func (e *testEnv) setApproved(t *testing.T, name string) {
	req := e.getRequest(t, name)

	accesscmd.SetRequestState(req, &accesscmd.StateChange{
		Status: accessv1.Request_Status_State_APPROVED,
		Reason: accessv1.Request_Status_State_AUTO_APPROVED,
	})
	req.Status.AccessStartsAt = pbutils.Now()
	req.Status.AccessEndsAt = pbutils.Timestamp(time.Now().Add(time.Hour))
	req.Status.Grant = &accessv1.Request_Status_Grant{State: accessv1.Request_Status_Grant_ACTIVE}

	req, err := e.octeliumC.AccessC().UpdateRequest(e.ctx, req)
	require.NoError(t, err)

	pt, err := accesscmd.BuildPolicyTrigger(req)
	require.NoError(t, err)
	_, err = e.octeliumC.CoreC().CreatePolicyTrigger(e.ctx, pt)
	require.NoError(t, err)
}

type sessionTransport struct {
	sessionUID string
	sessionRef string
}

func (s *sessionTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if s.sessionUID != "" {
		r.Header.Set(headerSessionUID, s.sessionUID)
	}
	if s.sessionRef != "" {
		r.Header.Set(headerSessionRef, s.sessionRef)
		r.Header.Set(headerReqPath, r.URL.Path)
	}

	return http.DefaultTransport.RoundTrip(r)
}

func (e *testEnv) connect(t *testing.T, sessionUID string, protocolVersion string) *mcp.ClientSession {
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v1.0.0"}, nil)

	transport := &sessionTransport{sessionUID: sessionUID}

	e.mu.Lock()
	usr, ok := e.users[sessionUID]
	e.mu.Unlock()
	if ok {
		sessionRef, err := pbutils.MarshalJSON(umetav1.GetObjectReference(usr.Session), false)
		require.NoError(t, err)
		transport.sessionRef = string(sessionRef)
	}

	ret, err := c.Connect(e.ctx, &mcp.StreamableClientTransport{
		Endpoint: fmt.Sprintf("%s/mcp", e.httpSrv.URL),
		HTTPClient: &http.Client{
			Transport: transport,
		},
	}, &mcp.ClientSessionOptions{ProtocolVersion: protocolVersion})
	require.NoError(t, err)
	t.Cleanup(func() {
		ret.Close()
	})

	return ret
}

func callTool[T any](t *testing.T, sess *mcp.ClientSession, name string, args any) T {
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	require.NoError(t, err)
	require.False(t, res.IsError, "%s: %s", name, getToolError(res))

	b, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)

	var ret T
	require.NoError(t, json.Unmarshal(b, &ret))
	return ret
}

func callToolErr(t *testing.T, sess *mcp.ClientSession, name string, args any) string {
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	require.NoError(t, err)
	require.True(t, res.IsError, "%s did not fail", name)

	return getToolError(res)
}

func getToolError(res *mcp.CallToolResult) string {
	var ret []string
	for _, itm := range res.Content {
		if txt, ok := itm.(*mcp.TextContent); ok {
			ret = append(ret, txt.Text)
		}
	}

	return strings.Join(ret, "\n")
}

func TestProtocolVersions(t *testing.T) {
	e := newTestEnv(t)

	usr := e.newUser(t)
	cat := e.newCatalog(t, nil)

	for _, version := range []string{"2026-07-28", "2025-11-25", "2025-06-18", "2025-03-26"} {
		t.Run(version, func(t *testing.T) {
			sess := e.connect(t, usr.Session.Metadata.Uid, version)

			tools, err := sess.ListTools(e.ctx, nil)
			require.NoError(t, err)

			toolMap := make(map[string]*mcp.Tool)
			for _, itm := range tools.Tools {
				toolMap[itm.Name] = itm
			}

			assert.Len(t, toolMap, 14)
			for _, name := range []string{
				"list_catalogs", "list_services", "list_catalog_services", "preview_request", "create_request",
				"get_request", "list_requests", "cancel_request", "end_access", "respond_to_request",
				"list_review_requests", "get_review_case", "set_review_decision", "request_information",
			} {
				assert.Contains(t, toolMap, name)
			}

			assert.True(t, toolMap["list_catalogs"].Annotations.ReadOnlyHint)
			assert.False(t, toolMap["create_request"].Annotations.ReadOnlyHint)
			assert.True(t, *toolMap["set_review_decision"].Annotations.DestructiveHint)

			schema, err := json.Marshal(toolMap["set_review_decision"].InputSchema)
			require.NoError(t, err)
			assert.Contains(t, string(schema), `"enum":["APPROVE","REJECT","WITHDRAW"]`)

			res := callTool[catalogListView](t, sess, "list_catalogs", map[string]any{
				"query": cat.Metadata.Name,
			})
			require.Len(t, res.Catalogs, 1)
			assert.Equal(t, cat.Metadata.Name, res.Catalogs[0].Name)
		})
	}
}

func TestRequestAndReview(t *testing.T) {
	e := newTestEnv(t)

	requester := e.newUser(t)
	reviewer := e.newUser(t)
	other := e.newUser(t)

	cat := e.newCatalog(t, func(spec *accessv1.Catalog_Spec) {
		spec.Requirements = &accessv1.Catalog_Spec_Requirements{
			Justification: &accessv1.Catalog_Spec_Requirements_Justification{IsRequired: true},
		}
	})
	svcName := cat.Spec.ResourceCollection.Service.Services[0]
	step := reviewStep("lead", reviewer)
	e.newPolicy(t, cat, accessv1.Policy_Spec_Rule_REVIEW, step)

	requesterSess := e.connect(t, requester.Session.Metadata.Uid, "")
	reviewerSess := e.connect(t, reviewer.Session.Metadata.Uid, "")
	otherSess := e.connect(t, other.Session.Metadata.Uid, "")

	catalogs := callTool[catalogListView](t, requesterSess, "list_catalogs", map[string]any{
		"query": svcName,
	})
	require.Len(t, catalogs.Catalogs, 1)
	assert.Equal(t, cat.Metadata.Name, catalogs.Catalogs[0].Name)
	require.Len(t, catalogs.Catalogs[0].AccessLevels, 1)
	assert.Equal(t, "full", catalogs.Catalogs[0].AccessLevels[0].Name)
	assert.EqualValues(t, 120, catalogs.Catalogs[0].AccessLevels[0].MaxDurationMinutes)
	assert.True(t, catalogs.Catalogs[0].Requirements.JustificationRequired)

	services := callTool[serviceListView](t, requesterSess, "list_catalog_services", map[string]any{
		"catalog": cat.Metadata.Name,
	})
	require.Len(t, services.Services, 1)
	assert.Equal(t, svcName, services.Services[0].Name)

	incomplete := callTool[previewView](t, requesterSess, "preview_request", map[string]any{
		"catalog": cat.Metadata.Name,
	})
	assert.Equal(t, "INCOMPLETE", incomplete.Outcome)
	require.Len(t, incomplete.Problems, 1)
	assert.Equal(t, "spec.justification", incomplete.Problems[0].Field)

	args := map[string]any{
		"service":         svcName,
		"justification":   "Investigate the failed deployment",
		"durationMinutes": 30,
		"urgency":         "HIGH",
	}

	preview := callTool[previewView](t, requesterSess, "preview_request", args)
	assert.Equal(t, "REVIEW", preview.Outcome)
	assert.Equal(t, cat.Metadata.Name, preview.Catalog)
	assert.Equal(t, []string{svcName}, preview.Services)
	assert.EqualValues(t, 30, preview.EffectiveDurationMinutes)
	assert.EqualValues(t, 120, preview.MaxDurationMinutes)
	require.Len(t, preview.ReviewSteps, 1)
	assert.Equal(t, "lead", preview.ReviewSteps[0].Name)
	assert.Empty(t, preview.ExistingRequests)

	assert.Contains(t, callToolErr(t, requesterSess, "preview_request", map[string]any{
		"catalog": cat.Metadata.Name,
		"service": svcName,
	}), "either catalog or service")

	created := callTool[requestView](t, requesterSess, "create_request", args)
	assert.NotEmpty(t, created.Name)
	assert.Equal(t, "PENDING", created.State)
	assert.Equal(t, "SUBMITTED", created.Reason)
	assert.Equal(t, cat.Metadata.Name, created.Catalog)
	assert.Equal(t, "full", created.AccessLevel)
	assert.Equal(t, "Investigate the failed deployment", created.Justification)
	assert.Equal(t, "HIGH", created.Urgency)
	assert.EqualValues(t, 30, created.DurationMinutes)
	assert.EqualValues(t, 1, created.SpecRevision)
	assert.Equal(t, "MCP", created.Origin)
	assert.Equal(t, requester.Usr.Metadata.Name, created.Requester.Name)
	assert.Equal(t, requester.Usr.Metadata.Name, created.Subject.Name)

	stored := e.getRequest(t, created.Name)
	assert.Equal(t, accessv1.Origin_MCP, stored.Status.Origin.Type)
	assert.Equal(t, requester.Session.Metadata.Uid, stored.Status.Origin.SessionRef.Uid)
	require.NotNil(t, stored.Metadata.ActorRef)
	assert.Equal(t, "Session", stored.Metadata.ActorRef.Kind)
	assert.Equal(t, requester.Session.Metadata.Uid, stored.Metadata.ActorRef.Uid)
	assert.Equal(t, "mcp", stored.Metadata.ActorOperation)

	preview = callTool[previewView](t, requesterSess, "preview_request", args)
	require.Len(t, preview.ExistingRequests, 1)
	assert.Equal(t, created.Name, preview.ExistingRequests[0].Name)
	assert.False(t, preview.ExistingRequests[0].IsActive)
	assert.True(t, preview.ExistingRequests[0].CoversRequestedScope)

	list := callTool[requestListView](t, requesterSess, "list_requests", map[string]any{
		"state": "PENDING",
	})
	require.Len(t, list.Requests, 1)
	assert.Equal(t, created.Name, list.Requests[0].Name)
	assert.EqualValues(t, 1, list.TotalCount)

	assert.NotEmpty(t, callToolErr(t, otherSess, "get_request", map[string]any{
		"name": created.Name,
	}))

	e.setPendingReview(t, created.Name, step)

	pending := callTool[requestView](t, requesterSess, "get_request", map[string]any{
		"name": created.Name,
	})
	require.NotNil(t, pending.Review)
	assert.Equal(t, "lead", pending.Review.CurrentStep)
	assert.EqualValues(t, 1, pending.Review.RequiredApprovals)

	toReview := callTool[requestListView](t, reviewerSess, "list_review_requests", map[string]any{})
	require.Len(t, toReview.Requests, 1)
	assert.Equal(t, created.Name, toReview.Requests[0].Name)

	assert.Empty(t, callTool[requestListView](t, otherSess, "list_review_requests", map[string]any{}).Requests)

	assert.NotEmpty(t, callToolErr(t, otherSess, "request_information", map[string]any{
		"name":    created.Name,
		"message": "Why?",
	}))

	asked := callTool[requestView](t, reviewerSess, "request_information", map[string]any{
		"name":    created.Name,
		"message": "Which deployment?",
	})
	require.NotNil(t, asked.Review)
	assert.True(t, asked.Review.AwaitingRequester)

	pending = callTool[requestView](t, requesterSess, "get_request", map[string]any{
		"name": created.Name,
	})
	require.Len(t, pending.Review.Questions, 1)
	assert.Equal(t, "Which deployment?", pending.Review.Questions[0].Question)
	assert.Equal(t, reviewer.Usr.Metadata.Name, pending.Review.Questions[0].From)
	assert.True(t, pending.Review.AwaitingRequester)

	reviewCase := callTool[reviewCaseView](t, reviewerSess, "get_review_case", map[string]any{
		"name": created.Name,
	})
	assert.True(t, reviewCase.Flags.IsAwaitingRequester)
	assert.ElementsMatch(t, []string{decisionReject, actionRequestInformation}, reviewCase.AllowedActions)

	responded := callTool[requestView](t, requesterSess, "respond_to_request", map[string]any{
		"name":     created.Name,
		"response": "The payments deployment",
	})
	assert.False(t, responded.Review.AwaitingRequester)
	assert.Equal(t, "The payments deployment", responded.Review.Questions[0].Response)

	reviewCase = callTool[reviewCaseView](t, reviewerSess, "get_review_case", map[string]any{
		"name": created.Name,
	})
	assert.Contains(t, reviewCase.AllowedActions, decisionApprove)
	assert.Equal(t, "lead", reviewCase.Request.Review.CurrentStep)
	assert.Equal(t, created.Name, reviewCase.Request.Name)
	assert.True(t, reviewCase.Flags.IsFirstRequest)
	assert.True(t, reviewCase.Flags.IsFullAccess)
	assert.Nil(t, reviewCase.MyReview)

	assert.NotEmpty(t, callToolErr(t, otherSess, "get_review_case", map[string]any{
		"name": created.Name,
	}))

	assert.NotEmpty(t, callToolErr(t, requesterSess, "set_review_decision", map[string]any{
		"name":         created.Name,
		"decision":     decisionApprove,
		"stepName":     reviewCase.Request.Review.CurrentStep,
		"specRevision": reviewCase.Request.SpecRevision,
	}))

	assert.Contains(t, callToolErr(t, reviewerSess, "set_review_decision", map[string]any{
		"name":         created.Name,
		"decision":     decisionApprove,
		"stepName":     reviewCase.Request.Review.CurrentStep,
		"specRevision": reviewCase.Request.SpecRevision + 1,
	}), "changed after you opened it")

	assert.NotEmpty(t, callToolErr(t, reviewerSess, "set_review_decision", map[string]any{
		"name":         created.Name,
		"decision":     "MAYBE",
		"stepName":     reviewCase.Request.Review.CurrentStep,
		"specRevision": reviewCase.Request.SpecRevision,
	}))

	review := callTool[reviewView](t, reviewerSess, "set_review_decision", map[string]any{
		"name":            created.Name,
		"decision":        decisionApprove,
		"stepName":        reviewCase.Request.Review.CurrentStep,
		"specRevision":    reviewCase.Request.SpecRevision,
		"justification":   "Looks fine",
		"durationMinutes": 15,
	})
	assert.Equal(t, decisionApprove, review.Decision)
	assert.Equal(t, "lead", review.Step)
	assert.Equal(t, created.Name, review.Request)
	assert.Equal(t, reviewer.Usr.Metadata.Name, review.Reviewer)
	assert.Equal(t, "MCP", review.Origin)
	assert.EqualValues(t, 15, review.DurationMinutes)

	stored = e.getRequest(t, created.Name)
	storedReview, err := e.octeliumC.AccessC().GetReview(e.ctx, &rmetav1.GetOptions{Name: review.Name})
	require.NoError(t, err)
	assert.Equal(t, accessv1.Origin_MCP, storedReview.Status.Origin.Type)
	assert.Equal(t, reviewer.Session.Metadata.Uid, storedReview.Status.Origin.SessionRef.Uid)
	assert.EqualValues(t, 15, toMinutes(storedReview.Spec.Duration))
	assert.Equal(t, stored.Status.SpecRevision, storedReview.Status.SpecRevision)
	require.NotNil(t, storedReview.Metadata.ActorRef)
	assert.Equal(t, reviewer.Session.Metadata.Uid, storedReview.Metadata.ActorRef.Uid)
	assert.Equal(t, "mcp", storedReview.Metadata.ActorOperation)

	reviewCase = callTool[reviewCaseView](t, reviewerSess, "get_review_case", map[string]any{
		"name": created.Name,
	})
	require.NotNil(t, reviewCase.MyReview)
	assert.Equal(t, decisionApprove, reviewCase.MyReview.Decision)
	assert.EqualValues(t, 15, reviewCase.MyReview.DurationMinutes)

	withdrawn := callTool[reviewView](t, reviewerSess, "set_review_decision", map[string]any{
		"name":         created.Name,
		"decision":     decisionWithdraw,
		"stepName":     reviewCase.Request.Review.CurrentStep,
		"specRevision": reviewCase.Request.SpecRevision,
	})
	assert.Equal(t, "NONE", withdrawn.Decision)

	cancelled := callTool[requestView](t, requesterSess, "cancel_request", map[string]any{
		"name":   created.Name,
		"reason": "No longer needed",
	})
	assert.Equal(t, "CANCELLED", cancelled.State)
	assert.Equal(t, "CANCELLED_BY_USER", cancelled.Reason)

	assert.Equal(t, "CANCELLED", callTool[requestView](t, requesterSess, "cancel_request", map[string]any{
		"name": created.Name,
	}).State)

	assert.NotEmpty(t, callToolErr(t, otherSess, "cancel_request", map[string]any{
		"name": created.Name,
	}))
}

func TestEndAccess(t *testing.T) {
	e := newTestEnv(t)

	requester := e.newUser(t)
	cat := e.newCatalog(t, nil)
	e.newPolicy(t, cat, accessv1.Policy_Spec_Rule_AUTO_APPROVE, nil)

	sess := e.connect(t, requester.Session.Metadata.Uid, "2025-06-18")

	preview := callTool[previewView](t, sess, "preview_request", map[string]any{
		"catalog":     cat.Metadata.Name,
		"accessLevel": "full",
	})
	assert.Equal(t, "AUTO_APPROVED", preview.Outcome)
	assert.Empty(t, preview.ReviewSteps)

	created := callTool[requestView](t, sess, "create_request", map[string]any{
		"catalog":     cat.Metadata.Name,
		"accessLevel": "full",
	})

	assert.NotEmpty(t, callToolErr(t, sess, "end_access", map[string]any{
		"name": created.Name,
	}))

	e.setApproved(t, created.Name)

	preview = callTool[previewView](t, sess, "preview_request", map[string]any{
		"catalog":     cat.Metadata.Name,
		"accessLevel": "full",
	})
	require.Len(t, preview.ExistingRequests, 1)
	assert.True(t, preview.ExistingRequests[0].IsActive)
	assert.True(t, preview.ExistingRequests[0].CoversRequestedScope)

	services := callTool[serviceListView](t, sess, "list_services", map[string]any{})
	require.Len(t, services.Services, 1)
	assert.EqualValues(t, 1, services.Services[0].Active)
	active := callTool[requestListView](t, sess, "list_requests", map[string]any{
		"isActive": true,
		"forMe":    true,
		"service":  services.Services[0].Name,
	})
	require.Len(t, active.Requests, 1)
	assert.Equal(t, "APPROVED", active.Requests[0].State)
	assert.Equal(t, "ACTIVE", active.Requests[0].Grant)
	assert.NotEmpty(t, active.Requests[0].AccessEndsAt)

	catalogs := callTool[catalogListView](t, sess, "list_catalogs", map[string]any{
		"query": cat.Metadata.Name,
	})
	require.Len(t, catalogs.Catalogs, 1)
	assert.Equal(t, created.Name, catalogs.Catalogs[0].ActiveRequest)

	ended := callTool[requestView](t, sess, "end_access", map[string]any{
		"name":   created.Name,
		"reason": "Task done",
	})
	assert.Equal(t, "EXPIRED", ended.State)
	assert.Equal(t, "ENDED_EARLY", ended.Reason)
	assert.Equal(t, "Task done", ended.Message)
	assert.Equal(t, "ENDED", ended.Grant)

	assert.Empty(t, callTool[requestListView](t, sess, "list_requests", map[string]any{
		"isActive": true,
	}).Requests)
}

func TestAuthentication(t *testing.T) {
	e := newTestEnv(t)

	t.Run("NoSession", func(t *testing.T) {
		for _, sessionUID := range []string{"", "not-a-uuid"} {
			req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/mcp", e.httpSrv.URL),
				strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if sessionUID != "" {
				req.Header.Set(headerSessionUID, sessionUID)
			}

			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			resp.Body.Close()
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
		}
	})

	t.Run("UnknownSession", func(t *testing.T) {
		sess := e.connect(t, "5b8a3ba4-bd2f-4b4b-9a5c-1f3c29a1b0c1", "")
		assert.Contains(t, callToolErr(t, sess, "list_catalogs", map[string]any{}), "Session UID not Found")
	})
}

func TestToRequest(t *testing.T) {
	_, err := (&requestInput{}).toRequest()
	assert.Error(t, err)

	_, err = (&requestInput{Catalog: "c", Service: "s"}).toRequest()
	assert.Error(t, err)

	_, err = (&requestInput{Service: "s", AccessLevel: "full"}).toRequest()
	assert.Error(t, err)

	_, err = (&requestInput{Service: "s", Services: []string{"s"}}).toRequest()
	assert.Error(t, err)

	_, err = (&requestInput{Catalog: "c", StartAt: "tomorrow"}).toRequest()
	assert.Error(t, err)

	_, err = (&requestInput{Catalog: "c", Urgency: "URGENCY_UNSET"}).toRequest()
	assert.Error(t, err)

	req, err := (&requestInput{Service: "svc.ns"}).toRequest()
	require.NoError(t, err)
	assert.Equal(t, "svc.ns", req.Spec.Resource.GetServiceRef().Name)

	req, err = (&requestInput{
		Catalog:         "c",
		AccessLevel:     "read",
		Services:        []string{"a", "b.ns"},
		Justification:   "j",
		Ticket:          "OPS-1",
		DurationMinutes: 90,
		Urgency:         "HIGHEST",
		StartAt:         "2026-12-07T10:00:00Z",
	}).toRequest()
	require.NoError(t, err)

	catalog := req.Spec.Resource.GetCatalog()
	assert.Equal(t, "c", catalog.CatalogRef.Name)
	assert.Equal(t, "read", catalog.AccessLevel)
	assert.Equal(t, []string{"a", "b.ns"}, toRefNames(catalog.ServiceRefs))
	assert.Equal(t, "j", req.Spec.Justification)
	assert.Equal(t, "OPS-1", req.Spec.Ticket)
	assert.Equal(t, 90*time.Minute, umetav1.ToDuration(req.Spec.Duration).ToGo())
	assert.Equal(t, accessv1.Request_Spec_HIGHEST, req.Spec.Urgency)
	assert.Equal(t, time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC), req.Spec.StartAt.AsTime())
}

func TestToToolError(t *testing.T) {
	assert.EqualError(t, toToolError(grpcutils.InvalidArg("The deadline has passed")), "The deadline has passed")
	assert.EqualError(t, toToolError(grpcutils.Unauthorized("Not allowed")), "Not allowed")
	assert.EqualError(t, toToolError(status.Error(codes.Internal, "pq: connection refused")), "Internal error")
	assert.EqualError(t, toToolError(status.Error(codes.Unknown, "secret detail")), "Internal error")
	assert.EqualError(t, toToolError(status.Error(codes.Unavailable, "dial tcp")),
		"The Cluster is temporarily unavailable. Retry later")
	assert.EqualError(t, toToolError(fmt.Errorf("plain")), "plain")
}

func TestNewUserCtxFn(t *testing.T) {
	mdlwr, err := userctx.New(context.Background(), nil)
	require.NoError(t, err)

	ctx, err := newUserCtxFn(mdlwr)(context.Background(), "5b8a3ba4-bd2f-4b4b-9a5c-1f3c29a1b0c1")
	require.NoError(t, err)

	md, ok := metadata.FromIncomingContext(ctx)
	require.True(t, ok)
	assert.Equal(t, []string{"5b8a3ba4-bd2f-4b4b-9a5c-1f3c29a1b0c1"}, md.Get("x-octelium-session-uid"))

	ctx, err = newUserCtxFn(mdlwr)(metadata.NewIncomingContext(context.Background(),
		metadata.Pairs("x-octelium-req-path", "/mcp")), "5b8a3ba4-bd2f-4b4b-9a5c-1f3c29a1b0c1")
	require.NoError(t, err)

	md, ok = metadata.FromIncomingContext(ctx)
	require.True(t, ok)
	assert.Equal(t, []string{"5b8a3ba4-bd2f-4b4b-9a5c-1f3c29a1b0c1"}, md.Get("x-octelium-session-uid"))
	assert.Equal(t, []string{"/mcp"}, md.Get("x-octelium-req-path"))
}

func TestStatelessJSONRPC(t *testing.T) {
	e := newTestEnv(t)

	usr := e.newUser(t)
	cat := e.newCatalog(t, nil)

	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/mcp", e.httpSrv.URL),
		strings.NewReader(fmt.Sprintf(
			`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"list_catalogs","arguments":{"query":%q}}}`,
			cat.Metadata.Name)))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	req.Header.Set(headerSessionUID, usr.Session.Metadata.Uid)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	assert.Empty(t, resp.Header.Get("Mcp-Session-Id"))

	var res struct {
		ID     int `json:"id"`
		Result struct {
			IsError           bool            `json:"isError"`
			StructuredContent catalogListView `json:"structuredContent"`
		} `json:"result"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&res))
	assert.Equal(t, 7, res.ID)
	assert.False(t, res.Result.IsError)
	require.Len(t, res.Result.StructuredContent.Catalogs, 1)
	assert.Equal(t, cat.Metadata.Name, res.Result.StructuredContent.Catalogs[0].Name)
}

func TestListServices(t *testing.T) {
	e := newTestEnv(t)

	requester := e.newUser(t)
	subject := e.newUser(t)

	ns, err := e.octeliumC.CoreC().CreateNamespace(e.ctx, &corev1.Namespace{
		Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
		Spec:     &corev1.Namespace_Spec{},
		Status:   &corev1.Namespace_Status{},
	})
	require.NoError(t, err)

	newService := func(name string) *corev1.Service {
		svc, err := e.octeliumC.CoreC().CreateService(e.ctx, &corev1.Service{
			Metadata: &metav1.Metadata{Name: fmt.Sprintf("%s.%s", name, ns.Metadata.Name)},
			Spec:     &corev1.Service_Spec{Mode: corev1.Service_Spec_POSTGRES},
			Status:   &corev1.Service_Status{NamespaceRef: umetav1.GetObjectReference(ns)},
		})
		require.NoError(t, err)
		return svc
	}

	db := newService("db")
	other := newService("other")

	e.newCatalog(t, func(spec *accessv1.Catalog_Spec) {
		spec.ResourceCollection.Service.Services = []string{db.Metadata.Name}
		spec.Audience = &accessv1.Catalog_Spec_Audience{
			Users: []string{requester.Usr.Metadata.Name},
		}
	})
	e.newCatalog(t, func(spec *accessv1.Catalog_Spec) {
		spec.ResourceCollection.Service.Services = []string{other.Metadata.Name}
		spec.Audience = &accessv1.Catalog_Spec_Audience{
			Users: []string{subject.Usr.Metadata.Name},
			OnBehalf: &accessv1.Catalog_Spec_Audience_OnBehalf{
				Users: []string{requester.Usr.Metadata.Name},
			},
		}
	})

	sess := e.connect(t, requester.Session.Metadata.Uid, "")

	tools, err := sess.ListTools(e.ctx, nil)
	require.NoError(t, err)
	for _, itm := range tools.Tools {
		if itm.Name == "list_services" {
			assert.True(t, itm.Annotations.ReadOnlyHint)
		}
	}

	services := callTool[serviceListView](t, sess, "list_services", map[string]any{})
	require.Len(t, services.Services, 1)
	assert.Equal(t, db.Metadata.Name, services.Services[0].Name)
	assert.Equal(t, ns.Metadata.Name, services.Services[0].Namespace)
	assert.Equal(t, "POSTGRES", services.Services[0].Type)
	assert.EqualValues(t, 1, services.Services[0].TotalCatalog)
	for _, tc := range []struct {
		name  string
		count int
	}{{db.Metadata.Name, 1}, {other.Metadata.Name, 0}} {
		catalogs := callTool[catalogListView](t, sess, "list_catalogs", map[string]any{"service": tc.name})
		assert.Len(t, catalogs.Catalogs, tc.count)
	}
	assert.EqualValues(t, 1, services.TotalCount)

	assert.Len(t, callTool[serviceListView](t, sess, "list_services", map[string]any{
		"query":     "DB",
		"namespace": ns.Metadata.Name,
	}).Services, 1)
	assert.Empty(t, callTool[serviceListView](t, sess, "list_services", map[string]any{
		"query": other.Metadata.Name,
	}).Services)
	assert.Empty(t, callTool[serviceListView](t, sess, "list_services", map[string]any{
		"namespace": utilrand.GetRandomStringCanonical(8),
	}).Services)

	preview := callTool[previewView](t, sess, "preview_request", map[string]any{
		"service": services.Services[0].Name,
	})
	assert.Empty(t, preview.Problems)
}
