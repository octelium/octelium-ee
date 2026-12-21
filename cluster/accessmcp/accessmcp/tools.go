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
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/userctx"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/pkg/errors"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const instructions = `This server lets you request just-in-time access to the Services of an Octelium Cluster on behalf of the authenticated User, and review the access Requests of other Users when the User is a reviewer.

To request access:
1. Use list_services to find the Service, then list_catalogs with its exact service name to compare levels and scope. For partial requests, pass catalog, accessLevel and services containing just the selected Service. If a whole Catalog is required, inspect list_catalog_services and ask the User before requesting broader access. Use list_requests with service and forMe to inspect existing grants.
2. Call preview_request with the arguments that you intend to pass to create_request. Address every reported problem. Do not create the Request if the outcome is DENIED, NO_MATCH or NOT_REQUESTABLE. Check pending Requests before creating duplicates. Reuse an existing grant only if isActive and coversRequestedScope are both true and the access lasts long enough.
3. Call create_request with a justification that describes the actual task.
4. Poll get_request, at most every 30 seconds, until its state is no longer PENDING and its grant is no longer SCHEDULED or PROVISIONING (a SCHEDULED grant starts at accessStartsAt). If review.awaitingRequester is true, relay the reviewer's question to the User and answer it with respond_to_request.
5. The access can be used once the state is APPROVED and grant is ACTIVE, until accessEndsAt. Call end_access once the task is done.

To review access Requests, use list_review_requests and get_review_case. Only approve or reject a Request with set_review_decision when the User explicitly asks you to.`

const itemsPerPage = 50

const (
	decisionApprove          = "APPROVE"
	decisionReject           = "REJECT"
	decisionWithdraw         = "WITHDRAW"
	actionRequestInformation = "REQUEST_INFORMATION"
)

var urgencies = []any{"VERY_LOW", "LOW", "NORMAL", "HIGH", "VERY_HIGH", "HIGHEST"}

type listCatalogsInput struct {
	Service string `json:"service,omitempty" jsonschema:"Only list Catalogs that include this exact Service name"`
	Query   string `json:"query,omitempty" jsonschema:"Only list the Catalogs whose name, display name or description contains this text, or that include a Service whose name or display name contains it"`
	Page    uint32 `json:"page,omitempty" jsonschema:"The zero-based page number"`
}

type listServicesInput struct {
	Query     string `json:"query,omitempty" jsonschema:"Only list the Services whose name, display name or description contains this text"`
	Namespace string `json:"namespace,omitempty" jsonschema:"Only list the Services of this Namespace"`
	Page      uint32 `json:"page,omitempty" jsonschema:"The zero-based page number"`
}

type listCatalogServicesInput struct {
	Catalog string `json:"catalog" jsonschema:"The name of the Catalog"`
	Page    uint32 `json:"page,omitempty" jsonschema:"The zero-based page number"`
}

type requestInput struct {
	Catalog         string   `json:"catalog,omitempty" jsonschema:"The name of the Catalog to request. Either catalog or service must be set"`
	Service         string   `json:"service,omitempty" jsonschema:"The name of a single Service to request (e.g. svc1 or svc1.ns1). It resolves to the only Catalog that includes the Service and that you can request. Either catalog or service must be set"`
	AccessLevel     string   `json:"accessLevel,omitempty" jsonschema:"The name of the Catalog's access level. It defaults to the Catalog's first access level. It can only be set with catalog"`
	Services        []string `json:"services,omitempty" jsonschema:"Restricts the Request to a subset of the Catalog's Services. It requires a Catalog that allows partial requests. It can only be set with catalog"`
	Justification   string   `json:"justification,omitempty" jsonschema:"Why the access is needed. At most 1500 characters"`
	Ticket          string   `json:"ticket,omitempty" jsonschema:"A reference to an external ticket that justifies the access (e.g. a Jira issue key). At most 256 characters"`
	DurationMinutes uint32   `json:"durationMinutes,omitempty" jsonschema:"How long the access should last once approved, in minutes. It defaults to the access level's default duration and it is capped by its maximum duration"`
	Urgency         string   `json:"urgency,omitempty" jsonschema:"How urgent the Request is"`
	StartAt         string   `json:"startAt,omitempty" jsonschema:"The RFC 3339 time at which the access should start. The access starts as soon as it is approved if unset"`
}

type requestNameInput struct {
	Name string `json:"name" jsonschema:"The name of the Request"`
}

type listRequestsInput struct {
	Service  string `json:"service,omitempty" jsonschema:"Only list Requests whose scope includes this Service"`
	ForMe    bool   `json:"forMe,omitempty" jsonschema:"Only list Requests whose subject is the authenticated User"`
	State    string `json:"state,omitempty" jsonschema:"Only list the Requests in this state"`
	IsActive bool   `json:"isActive,omitempty" jsonschema:"Only list the approved Requests whose access is currently granted"`
	Query    string `json:"query,omitempty" jsonschema:"Only list the Requests whose name, Catalog, justification or ticket contains this text"`
	Page     uint32 `json:"page,omitempty" jsonschema:"The zero-based page number"`
}

type requestReasonInput struct {
	Name   string `json:"name" jsonschema:"The name of the Request"`
	Reason string `json:"reason,omitempty" jsonschema:"An optional explanation. At most 1500 characters"`
}

type respondToRequestInput struct {
	Name     string `json:"name" jsonschema:"The name of the pending Request"`
	Response string `json:"response" jsonschema:"The answer to the reviewer's question. At most 1500 characters"`
}

type listReviewRequestsInput struct {
	Filter  string `json:"filter,omitempty" jsonschema:"NEEDS_MY_DECISION (the default) lists the pending Requests that need your decision. WAITING_ON_OTHERS lists the pending Requests that you already decided on at their current step. DECIDED_BY_ME lists the Requests that you reviewed at any step"`
	Query   string `json:"query,omitempty" jsonschema:"Only list the Requests whose name, Catalog, requester, subject, justification or ticket contains this text"`
	Urgency string `json:"urgency,omitempty" jsonschema:"Only list the Requests of this urgency"`
	Page    uint32 `json:"page,omitempty" jsonschema:"The zero-based page number"`
}

type setReviewDecisionInput struct {
	Name            string `json:"name" jsonschema:"The name of the Request"`
	Decision        string `json:"decision" jsonschema:"APPROVE or REJECT the Request at its current step, or WITHDRAW your current decision"`
	StepName        string `json:"stepName" jsonschema:"The current review step of the Request (request.review.currentStep from get_review_case)"`
	SpecRevision    uint32 `json:"specRevision" jsonschema:"The spec revision of the Request that you decided on (request.specRevision from get_review_case)"`
	Justification   string `json:"justification,omitempty" jsonschema:"Why you made the decision. At most 1500 characters. Some review steps require it"`
	DurationMinutes uint32 `json:"durationMinutes,omitempty" jsonschema:"Narrows the access duration of an approval, in minutes. It cannot exceed the Request's effective duration"`
}

type requestInformationInput struct {
	Name    string `json:"name" jsonschema:"The name of the pending Request"`
	Message string `json:"message" jsonschema:"The question to the requester. At most 1500 characters"`
}

func newInputSchema[T any](enums map[string][]any) *jsonschema.Schema {
	ret, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err)
	}

	for name, vals := range enums {
		ret.Properties[name].Enum = vals
	}

	return ret
}

func boolPtr(v bool) *bool {
	return &v
}

func readOnlyAnnotations(title string) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		Title:          title,
		ReadOnlyHint:   true,
		IdempotentHint: true,
		OpenWorldHint:  boolPtr(false),
	}
}

func writeAnnotations(title string, isDestructive bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		Title:           title,
		DestructiveHint: boolPtr(isDestructive),
		OpenWorldHint:   boolPtr(false),
	}
}

func addTool[In, Out any](s *server, t *mcp.Tool, fn func(ctx context.Context, in *In) (Out, error)) {
	mcp.AddTool(s.mcpSrv, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		var zero Out

		ctx, err := s.getAuthCtx(ctx, req)
		if err != nil {
			return nil, zero, err
		}

		ret, err := fn(ctx, &in)
		if err != nil {
			return nil, zero, toToolError(err)
		}

		return nil, ret, nil
	})
}

func toToolError(err error) error {
	st, ok := status.FromError(err)
	if !ok {
		return err
	}

	switch st.Code() {
	case codes.Internal, codes.Unknown, codes.DataLoss:
		return errors.Errorf("Internal error")
	case codes.Unavailable, codes.DeadlineExceeded, codes.Canceled:
		return errors.Errorf("The Cluster is temporarily unavailable. Retry later")
	default:
		return errors.New(st.Message())
	}
}

func getCommonListOptions(page uint32) *metav1.CommonListOptions {
	return &metav1.CommonListOptions{
		Page:         page,
		ItemsPerPage: itemsPerPage,
	}
}

func getRef(name string) *metav1.ObjectReference {
	return &metav1.ObjectReference{
		Name: name,
	}
}

func (s *server) addTools() {
	addTool(s, &mcp.Tool{
		Name:        "list_catalogs",
		Description: "List the access Catalogs that you can request. A Catalog groups Services and offers one or more access levels. Catalog-wide Request references may cover other Services. Use list_requests to check coverage.",
		Annotations: readOnlyAnnotations("List Catalogs"),
	}, s.listCatalogs)

	addTool(s, &mcp.Tool{
		Name:        "list_services",
		Description: "List the Services that you can request access to, with counts of matching Catalogs and Requests.",
		Annotations: readOnlyAnnotations("List Services"),
	}, s.listServices)

	addTool(s, &mcp.Tool{
		Name:        "list_catalog_services",
		Description: "List the Services that a Catalog grants access to.",
		Annotations: readOnlyAnnotations("List Catalog Services"),
	}, s.listCatalogServices)

	addTool(s, &mcp.Tool{
		Name:        "preview_request",
		Description: "Evaluate an access Request against the access Policies without creating it. It reports whether the Request would be auto-approved, reviewed, denied or rejected, what it lacks (e.g. a required justification or ticket), how long the access would last and whether existing Requests cover the selected scope and are active.",
		InputSchema: newInputSchema[requestInput](map[string][]any{"urgency": urgencies}),
		Annotations: readOnlyAnnotations("Preview Access Request"),
	}, s.previewRequest)

	addTool(s, &mcp.Tool{
		Name:        "create_request",
		Description: "Create an access Request for yourself. Call preview_request with the same arguments first. The Request is evaluated asynchronously: poll get_request until its state is no longer PENDING and its grant is no longer SCHEDULED or PROVISIONING.",
		InputSchema: newInputSchema[requestInput](map[string][]any{"urgency": urgencies}),
		Annotations: writeAnnotations("Create Access Request", false),
	}, s.createRequest)

	addTool(s, &mcp.Tool{
		Name:        "get_request",
		Description: "Get an access Request that you created or that is for you, including its state, its review progress and the reviewers' questions.",
		Annotations: readOnlyAnnotations("Get Access Request"),
	}, s.getRequest)

	addTool(s, &mcp.Tool{
		Name:        "list_requests",
		Description: "List the access Requests that you created or that are for you, the most recent first.",
		InputSchema: newInputSchema[listRequestsInput](map[string][]any{
			"state": {"PENDING", "APPROVED", "REJECTED", "REVOKED", "EXPIRED", "CANCELLED"},
		}),
		Annotations: readOnlyAnnotations("List Access Requests"),
	}, s.listRequests)

	addTool(s, &mcp.Tool{
		Name:        "cancel_request",
		Description: "Cancel a pending access Request.",
		Annotations: writeAnnotations("Cancel Access Request", true),
	}, s.cancelRequest)

	addTool(s, &mcp.Tool{
		Name:        "end_access",
		Description: "End the access granted by an approved Request before it expires. Call it once the task that needed the access is done.",
		Annotations: writeAnnotations("End Access", true),
	}, s.endAccess)

	addTool(s, &mcp.Tool{
		Name:        "respond_to_request",
		Description: "Answer a reviewer's question about a pending access Request.",
		Annotations: writeAnnotations("Respond to Reviewer", false),
	}, s.respondToRequest)

	addTool(s, &mcp.Tool{
		Name:        "list_review_requests",
		Description: "List the access Requests of other Users that you review. By default, it lists the pending Requests that currently need your decision.",
		InputSchema: newInputSchema[listReviewRequestsInput](map[string][]any{
			"filter":  {"NEEDS_MY_DECISION", "WAITING_ON_OTHERS", "DECIDED_BY_ME"},
			"urgency": urgencies,
		}),
		Annotations: readOnlyAnnotations("List Requests to Review"),
	}, s.listReviewRequests)

	addTool(s, &mcp.Tool{
		Name:        "get_review_case",
		Description: "Get everything needed to decide on an access Request that you review: the Request and its review progress, the other reviews, the subject's other Requests for the same Catalog and the actions that you can take.",
		Annotations: readOnlyAnnotations("Get Review Case"),
	}, s.getReviewCase)

	addTool(s, &mcp.Tool{
		Name:        "set_review_decision",
		Description: "Approve or reject an access Request at its current review step, or withdraw your decision. Only use it when the user explicitly asks you to decide on this specific Request. The decision is refused if the Request changed since you read it with get_review_case.",
		InputSchema: newInputSchema[setReviewDecisionInput](map[string][]any{
			"decision": {decisionApprove, decisionReject, decisionWithdraw},
		}),
		Annotations: writeAnnotations("Set Review Decision", true),
	}, s.setReviewDecision)

	addTool(s, &mcp.Tool{
		Name:        "request_information",
		Description: "Ask the requester of a pending access Request that you review for more information.",
		Annotations: writeAnnotations("Ask Requester", false),
	}, s.requestInformation)
}

func (in *requestInput) toRequest() (*accessv1.Request, error) {
	spec := &accessv1.Request_Spec{
		Justification: in.Justification,
		Ticket:        in.Ticket,
	}

	switch {
	case in.Catalog != "" && in.Service != "":
		return nil, errors.Errorf("Set either catalog or service, not both")
	case in.Catalog != "":
		catalog := &accessv1.Request_Spec_Resource_Catalog{
			CatalogRef:  getRef(in.Catalog),
			AccessLevel: in.AccessLevel,
		}

		for _, svc := range in.Services {
			catalog.ServiceRefs = append(catalog.ServiceRefs, getRef(svc))
		}

		spec.Resource = &accessv1.Request_Spec_Resource{
			Type: &accessv1.Request_Spec_Resource_Catalog_{
				Catalog: catalog,
			},
		}
	case in.Service != "":
		if in.AccessLevel != "" || len(in.Services) > 0 {
			return nil, errors.Errorf("accessLevel and services can only be set with catalog")
		}

		spec.Resource = &accessv1.Request_Spec_Resource{
			Type: &accessv1.Request_Spec_Resource_ServiceRef{
				ServiceRef: getRef(in.Service),
			},
		}
	default:
		return nil, errors.Errorf("Either catalog or service must be set")
	}

	if in.Urgency != "" {
		urgency, ok := accessv1.Request_Spec_Urgency_value[in.Urgency]
		if !ok || urgency == 0 {
			return nil, errors.Errorf("Invalid urgency: %s", in.Urgency)
		}
		spec.Urgency = accessv1.Request_Spec_Urgency(urgency)
	}

	if in.DurationMinutes > 0 {
		spec.Duration = &metav1.Duration{
			Type: &metav1.Duration_Minutes{
				Minutes: in.DurationMinutes,
			},
		}
	}

	if in.StartAt != "" {
		startAt, err := time.Parse(time.RFC3339, in.StartAt)
		if err != nil {
			return nil, errors.Errorf("startAt must be an RFC 3339 time")
		}
		spec.StartAt = timestamppb.New(startAt)
	}

	return &accessv1.Request{
		Metadata: &metav1.Metadata{},
		Spec:     spec,
	}, nil
}

func (s *server) listCatalogs(ctx context.Context, in *listCatalogsInput) (catalogListView, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return catalogListView{}, err
	}
	req := &accessv1.ListUserCatalogOptions{
		Common:     getCommonListOptions(in.Page),
		Query:      in.Query,
		SubjectRef: umetav1.GetObjectReference(i.User),
	}
	if in.Service != "" {
		req.ServiceRef = getRef(in.Service)
	}
	ret, err := s.userSrv.ListCatalog(ctx, req)
	if err != nil {
		return catalogListView{}, err
	}

	return toCatalogListView(ret), nil
}

func (s *server) listServices(ctx context.Context, in *listServicesInput) (serviceListView, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return serviceListView{}, err
	}

	req := &accessv1.ListUserServiceOptions{
		Common:     getCommonListOptions(in.Page),
		Query:      in.Query,
		SubjectRef: umetav1.GetObjectReference(i.User),
	}

	if in.Namespace != "" {
		req.NamespaceRef = getRef(in.Namespace)
	}

	ret, err := s.userSrv.ListService(ctx, req)
	if err != nil {
		return serviceListView{}, err
	}

	return toServiceListView(ret), nil
}

func (s *server) listCatalogServices(ctx context.Context, in *listCatalogServicesInput) (serviceListView, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return serviceListView{}, err
	}
	ret, err := s.userSrv.ListCatalogService(ctx, &accessv1.ListUserCatalogServiceOptions{
		SubjectRef: umetav1.GetObjectReference(i.User),
		Common:     getCommonListOptions(in.Page),
		CatalogRef: getRef(in.Catalog),
	})
	if err != nil {
		return serviceListView{}, err
	}

	return toServiceListView(ret), nil
}

func (s *server) previewRequest(ctx context.Context, in *requestInput) (previewView, error) {
	req, err := in.toRequest()
	if err != nil {
		return previewView{}, err
	}

	ret, err := s.userSrv.PreviewRequest(ctx, req)
	if err != nil {
		return previewView{}, err
	}

	return toPreviewView(ret), nil
}

func (s *server) createRequest(ctx context.Context, in *requestInput) (requestView, error) {
	req, err := in.toRequest()
	if err != nil {
		return requestView{}, err
	}

	ret, err := s.userSrv.CreateRequest(ctx, req)
	if err != nil {
		return requestView{}, err
	}

	return toRequestView(ret), nil
}

func (s *server) getRequest(ctx context.Context, in *requestNameInput) (requestView, error) {
	ret, err := s.userSrv.GetRequest(ctx, &metav1.GetOptions{
		Name: in.Name,
	})
	if err != nil {
		return requestView{}, err
	}

	return toRequestView(ret), nil
}

func (s *server) listRequests(ctx context.Context, in *listRequestsInput) (requestListView, error) {
	req := &accessv1.ListUserRequestOptions{
		Common:   getCommonListOptions(in.Page),
		IsActive: in.IsActive,
		Query:    in.Query,
	}

	if in.Service != "" {
		req.ServiceRef = getRef(in.Service)
	}
	if in.ForMe {
		req.Relation = accessv1.ListUserRequestOptions_FOR_ME
	}
	if in.State != "" {
		state, ok := accessv1.Request_Status_State_Status_value[in.State]
		if !ok || state == 0 {
			return requestListView{}, errors.Errorf("Invalid state: %s", in.State)
		}
		req.State = accessv1.Request_Status_State_Status(state)
	}

	ret, err := s.userSrv.ListRequest(ctx, req)
	if err != nil {
		return requestListView{}, err
	}

	return toRequestListView(ret), nil
}

func (s *server) cancelRequest(ctx context.Context, in *requestReasonInput) (requestView, error) {
	if _, err := s.userSrv.CancelRequest(ctx, &accessv1.CancelRequestRequest{
		RequestRef: getRef(in.Name),
		Reason:     in.Reason,
	}); err != nil {
		return requestView{}, err
	}

	return s.getRequest(ctx, &requestNameInput{
		Name: in.Name,
	})
}

func (s *server) endAccess(ctx context.Context, in *requestReasonInput) (requestView, error) {
	ret, err := s.userSrv.EndAccess(ctx, &accessv1.EndAccessRequest{
		RequestRef: getRef(in.Name),
		Reason:     in.Reason,
	})
	if err != nil {
		return requestView{}, err
	}

	return toRequestView(ret), nil
}

func (s *server) respondToRequest(ctx context.Context, in *respondToRequestInput) (requestView, error) {
	ret, err := s.userSrv.RespondToRequest(ctx, &accessv1.RespondToRequestRequest{
		RequestRef: getRef(in.Name),
		Response:   in.Response,
	})
	if err != nil {
		return requestView{}, err
	}

	return toRequestView(ret), nil
}

func (s *server) listReviewRequests(ctx context.Context, in *listReviewRequestsInput) (requestListView, error) {
	req := &accessv1.ListReviewerRequestOptions{
		Common: getCommonListOptions(in.Page),
		Query:  in.Query,
	}

	if in.Filter != "" {
		filter, ok := accessv1.ListReviewerRequestOptions_Filter_value[in.Filter]
		if !ok || filter == 0 {
			return requestListView{}, errors.Errorf("Invalid filter: %s", in.Filter)
		}
		req.Filter = accessv1.ListReviewerRequestOptions_Filter(filter)
	}

	if in.Urgency != "" {
		urgency, ok := accessv1.Request_Spec_Urgency_value[in.Urgency]
		if !ok || urgency == 0 {
			return requestListView{}, errors.Errorf("Invalid urgency: %s", in.Urgency)
		}
		req.Urgency = accessv1.Request_Spec_Urgency(urgency)
	}

	ret, err := s.reviewerSrv.ListRequest(ctx, req)
	if err != nil {
		return requestListView{}, err
	}

	return toRequestListView(ret), nil
}

func (s *server) getReviewCase(ctx context.Context, in *requestNameInput) (reviewCaseView, error) {
	ret, err := s.reviewerSrv.GetReviewCase(ctx, &accessv1.GetReviewCaseRequest{
		RequestRef: getRef(in.Name),
	})
	if err != nil {
		return reviewCaseView{}, err
	}

	return toReviewCaseView(ret), nil
}

func (s *server) setReviewDecision(ctx context.Context, in *setReviewDecisionInput) (reviewView, error) {
	req := &accessv1.SetReviewDecisionRequest{
		RequestRef:           getRef(in.Name),
		Justification:        in.Justification,
		ExpectedStepName:     in.StepName,
		ExpectedSpecRevision: in.SpecRevision,
	}

	switch in.Decision {
	case decisionApprove:
		req.Decision = accessv1.Review_Spec_DECISION_APPROVE
	case decisionReject:
		req.Decision = accessv1.Review_Spec_DECISION_REJECT
	case decisionWithdraw:
		req.Decision = accessv1.Review_Spec_DECISION_UNSET
	default:
		return reviewView{}, errors.Errorf("Invalid decision: %s", in.Decision)
	}

	if in.DurationMinutes > 0 {
		req.Duration = &metav1.Duration{
			Type: &metav1.Duration_Minutes{
				Minutes: in.DurationMinutes,
			},
		}
	}

	ret, err := s.reviewerSrv.SetReviewDecision(ctx, req)
	if err != nil {
		return reviewView{}, err
	}

	return toReviewView(ret), nil
}

func (s *server) requestInformation(ctx context.Context, in *requestInformationInput) (requestView, error) {
	ret, err := s.reviewerSrv.RequestInformation(ctx, &accessv1.RequestInformationRequest{
		RequestRef: getRef(in.Name),
		Message:    in.Message,
	})
	if err != nil {
		return requestView{}, err
	}

	return toRequestView(ret), nil
}
