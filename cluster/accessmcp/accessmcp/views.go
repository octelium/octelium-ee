// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package accessmcp

import (
	"time"

	"github.com/octelium/octelium-ee/cluster/common/accesscmd"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type userView struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName,omitempty"`
	Email       string `json:"email,omitempty"`
	Type        string `json:"type,omitempty"`
}

type questionView struct {
	From        string `json:"from,omitempty"`
	Question    string `json:"question"`
	AskedAt     string `json:"askedAt,omitempty"`
	Response    string `json:"response,omitempty"`
	RespondedAt string `json:"respondedAt,omitempty"`
}

type reviewStepView struct {
	Name                string   `json:"name"`
	ApprovalRequirement string   `json:"approvalRequirement,omitempty"`
	ApprovalCount       uint32   `json:"approvalCount,omitempty"`
	Reviewers           []string `json:"reviewers,omitempty"`
	TimeoutMinutes      uint64   `json:"timeoutMinutes,omitempty"`
}

type reviewProgressView struct {
	Steps             []reviewStepView `json:"steps,omitempty"`
	CurrentStep       string           `json:"currentStep,omitempty"`
	Approvals         uint32           `json:"approvals,omitempty"`
	RequiredApprovals uint32           `json:"requiredApprovals,omitempty"`
	AwaitingRequester bool             `json:"awaitingRequester,omitempty"`
	Questions         []questionView   `json:"questions,omitempty"`
}

type requestView struct {
	Name                     string              `json:"name"`
	State                    string              `json:"state"`
	Reason                   string              `json:"reason,omitempty"`
	Message                  string              `json:"message,omitempty"`
	Catalog                  string              `json:"catalog,omitempty"`
	AccessLevel              string              `json:"accessLevel,omitempty"`
	Services                 []string            `json:"services,omitempty"`
	Namespaces               []string            `json:"namespaces,omitempty"`
	Requester                *userView           `json:"requester,omitempty"`
	Subject                  *userView           `json:"subject,omitempty"`
	Justification            string              `json:"justification,omitempty"`
	Ticket                   string              `json:"ticket,omitempty"`
	Urgency                  string              `json:"urgency,omitempty"`
	DurationMinutes          uint64              `json:"durationMinutes,omitempty"`
	EffectiveDurationMinutes uint64              `json:"effectiveDurationMinutes,omitempty"`
	CreatedAt                string              `json:"createdAt,omitempty"`
	Deadline                 string              `json:"deadline,omitempty"`
	StartAt                  string              `json:"startAt,omitempty"`
	AccessStartsAt           string              `json:"accessStartsAt,omitempty"`
	AccessEndsAt             string              `json:"accessEndsAt,omitempty"`
	Grant                    string              `json:"grant,omitempty"`
	SpecRevision             uint32              `json:"specRevision"`
	Origin                   string              `json:"origin,omitempty"`
	Review                   *reviewProgressView `json:"review,omitempty"`
}

type requestListView struct {
	Requests   []requestView `json:"requests,omitempty"`
	Page       uint32        `json:"page"`
	TotalCount uint32        `json:"totalCount"`
	HasMore    bool          `json:"hasMore"`
}

type requirementsView struct {
	JustificationRequired  bool   `json:"justificationRequired,omitempty"`
	JustificationMinLength uint32 `json:"justificationMinLength,omitempty"`
	TicketRequired         bool   `json:"ticketRequired,omitempty"`
	TicketLabel            string `json:"ticketLabel,omitempty"`
	TicketPattern          string `json:"ticketPattern,omitempty"`
}

type accessLevelView struct {
	Name                   string `json:"name"`
	DisplayName            string `json:"displayName,omitempty"`
	Description            string `json:"description,omitempty"`
	Type                   string `json:"type,omitempty"`
	DefaultDurationMinutes uint64 `json:"defaultDurationMinutes,omitempty"`
	MaxDurationMinutes     uint64 `json:"maxDurationMinutes,omitempty"`
	MinAAL                 string `json:"minAAL,omitempty"`
	OverridesGuardrails    bool   `json:"overridesGuardrails,omitempty"`
}

type catalogView struct {
	Membership           string            `json:"membership,omitempty"`
	Name                 string            `json:"name"`
	DisplayName          string            `json:"displayName,omitempty"`
	Description          string            `json:"description,omitempty"`
	AccessLevels         []accessLevelView `json:"accessLevels,omitempty"`
	TotalServices        uint32            `json:"totalServices"`
	AllowPartialRequests bool              `json:"allowPartialRequests,omitempty"`
	Requirements         *requirementsView `json:"requirements,omitempty"`
	ActiveRequest        string            `json:"activeRequest,omitempty"`
	AccessEndsAt         string            `json:"accessEndsAt,omitempty"`
	PendingRequest       string            `json:"pendingRequest,omitempty"`
}

type catalogListView struct {
	Catalogs   []catalogView `json:"catalogs,omitempty"`
	Page       uint32        `json:"page"`
	TotalCount uint32        `json:"totalCount"`
	HasMore    bool          `json:"hasMore"`
}

type serviceView struct {
	TotalCatalog uint32 `json:"totalCatalog,omitempty"`
	Active       uint32 `json:"activeRequests,omitempty"`
	Pending      uint32 `json:"pendingRequests,omitempty"`
	Scheduled    uint32 `json:"scheduledRequests,omitempty"`
	Provisioning uint32 `json:"provisioningRequests,omitempty"`
	Name         string `json:"name"`
	DisplayName  string `json:"displayName,omitempty"`
	Description  string `json:"description,omitempty"`
	Namespace    string `json:"namespace,omitempty"`
	Type         string `json:"type,omitempty"`
	Port         uint32 `json:"port,omitempty"`
}

type serviceListView struct {
	Services   []serviceView `json:"services,omitempty"`
	Page       uint32        `json:"page"`
	TotalCount uint32        `json:"totalCount"`
	HasMore    bool          `json:"hasMore"`
}

type problemView struct {
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

type briefRequestView struct {
	Name         string   `json:"name"`
	State        string   `json:"state"`
	AccessLevel  string   `json:"accessLevel,omitempty"`
	Services     []string `json:"selectedServices,omitempty"`
	AccessEndsAt string   `json:"accessEndsAt,omitempty"`
}

type existingRequestView struct {
	IsActive             bool   `json:"isActive"`
	CoversRequestedScope bool   `json:"coversRequestedScope"`
	Name                 string `json:"name"`
	State                string `json:"state"`
	AccessEndsAt         string `json:"accessEndsAt,omitempty"`
}

type previewView struct {
	Outcome                  string                `json:"outcome"`
	Message                  string                `json:"message,omitempty"`
	Problems                 []problemView         `json:"problems,omitempty"`
	Catalog                  string                `json:"catalog,omitempty"`
	AccessLevel              string                `json:"accessLevel,omitempty"`
	Services                 []string              `json:"services,omitempty"`
	Namespaces               []string              `json:"namespaces,omitempty"`
	EffectiveDurationMinutes uint64                `json:"effectiveDurationMinutes,omitempty"`
	MaxDurationMinutes       uint64                `json:"maxDurationMinutes,omitempty"`
	Requirements             *requirementsView     `json:"requirements,omitempty"`
	ReviewSteps              []reviewStepView      `json:"reviewSteps,omitempty"`
	ExistingRequests         []existingRequestView `json:"existingRequests,omitempty"`
	CandidateCatalogs        []string              `json:"candidateCatalogs,omitempty"`
}

type reviewView struct {
	Name            string `json:"name"`
	Request         string `json:"request,omitempty"`
	Reviewer        string `json:"reviewer,omitempty"`
	Decision        string `json:"decision"`
	Step            string `json:"step,omitempty"`
	SpecRevision    uint32 `json:"specRevision,omitempty"`
	Justification   string `json:"justification,omitempty"`
	DurationMinutes uint64 `json:"durationMinutes,omitempty"`
	SetAt           string `json:"setAt,omitempty"`
	Origin          string `json:"origin,omitempty"`
}

type reviewFlagsView struct {
	IsOnBehalf          bool `json:"isOnBehalf,omitempty"`
	IsFirstRequest      bool `json:"isFirstRequest,omitempty"`
	OverridesGuardrails bool `json:"overridesGuardrails,omitempty"`
	IsExtension         bool `json:"isExtension,omitempty"`
	IsFullAccess        bool `json:"isFullAccess,omitempty"`
	IsSpecChanged       bool `json:"isSpecChanged,omitempty"`
	IsAwaitingRequester bool `json:"isAwaitingRequester,omitempty"`
}

type reviewCaseView struct {
	Request        requestView        `json:"request"`
	AllowedActions []string           `json:"allowedActions,omitempty"`
	MyReview       *reviewView        `json:"myReview,omitempty"`
	Reviews        []reviewView       `json:"reviews,omitempty"`
	Flags          reviewFlagsView    `json:"flags"`
	SubjectGroups  []string           `json:"subjectGroups,omitempty"`
	ActiveRequests []briefRequestView `json:"activeRequests,omitempty"`
	RecentRequests []briefRequestView `json:"recentRequests,omitempty"`
}

func toTime(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}

	return ts.AsTime().UTC().Format(time.RFC3339)
}

func toMinutes(d *metav1.Duration) uint64 {
	if d == nil {
		return 0
	}

	return uint64(umetav1.ToDuration(d).ToGo() / time.Minute)
}

func toRefNames(refs []*metav1.ObjectReference) []string {
	var ret []string
	for _, ref := range refs {
		if ref.GetName() != "" {
			ret = append(ret, ref.GetName())
		}
	}

	return ret
}

func toUserView(i *accessv1.UserInfo) *userView {
	if i.GetUserRef().GetName() == "" {
		return nil
	}

	ret := &userView{
		Name:        i.UserRef.Name,
		DisplayName: i.DisplayName,
		Email:       i.Email,
	}

	if i.Type != corev1.User_Spec_TYPE_UNKNOWN {
		ret.Type = i.Type.String()
	}

	return ret
}

func toRequirementsView(r *accessv1.Catalog_Spec_Requirements) *requirementsView {
	if r == nil {
		return nil
	}

	ret := &requirementsView{
		JustificationRequired:  r.GetJustification().GetIsRequired(),
		JustificationMinLength: r.GetJustification().GetMinLength(),
		TicketRequired:         r.GetTicket().GetIsRequired(),
		TicketLabel:            r.GetTicket().GetLabel(),
		TicketPattern:          r.GetTicket().GetPattern(),
	}

	if *ret == (requirementsView{}) {
		return nil
	}

	return ret
}

func toReviewStepViews(wf *accessv1.Request_Status_Workflow) []reviewStepView {
	var ret []reviewStepView

	for _, step := range wf.GetSteps() {
		itm := reviewStepView{
			Name:           step.Name,
			ApprovalCount:  step.ApprovalCount,
			TimeoutMinutes: toMinutes(step.Timeout),
		}

		if step.ApprovalRequirement != accessv1.Policy_Spec_Rule_Action_Review_Step_APPROVAL_REQUIREMENT_UNSET {
			itm.ApprovalRequirement = step.ApprovalRequirement.String()
		}

		for _, reviewer := range step.Reviewers {
			if reviewer.DisplayName != "" {
				itm.Reviewers = append(itm.Reviewers, reviewer.DisplayName)
			}
		}

		ret = append(ret, itm)
	}

	return ret
}

func toReviewProgressView(req *accessv1.Request) *reviewProgressView {
	ret := &reviewProgressView{
		Steps:             toReviewStepViews(req.GetStatus().GetWorkflow()),
		AwaitingRequester: accesscmd.IsAwaitingRequester(req),
	}

	if accesscmd.IsPending(req) {
		if state := accesscmd.CurrentStepState(req); state != nil {
			ret.CurrentStep = state.Name
			ret.Approvals = state.Approvals
			ret.RequiredApprovals = state.RequiredApprovals
		}
	}

	for _, itm := range req.GetStatus().GetReview().GetInformationRequests() {
		ret.Questions = append(ret.Questions, questionView{
			From:        itm.UserRef.GetName(),
			Question:    itm.Message,
			AskedAt:     toTime(itm.RequestedAt),
			Response:    itm.Response,
			RespondedAt: toTime(itm.RespondedAt),
		})
	}

	if len(ret.Steps) == 0 && ret.CurrentStep == "" && len(ret.Questions) == 0 {
		return nil
	}

	return ret
}

func toRequestView(req *accessv1.Request) requestView {
	spec := req.GetSpec()
	status := req.GetStatus()

	ret := requestView{
		Name:                     req.GetMetadata().GetName(),
		State:                    status.GetState().GetStatus().String(),
		Message:                  status.GetState().GetMessage(),
		Catalog:                  spec.GetResource().GetCatalog().GetCatalogRef().GetName(),
		AccessLevel:              spec.GetResource().GetCatalog().GetAccessLevel(),
		Services:                 toRefNames(status.GetResolvedScope().GetServiceRefs()),
		Namespaces:               toRefNames(status.GetResolvedScope().GetNamespaceRefs()),
		Requester:                toUserView(status.GetRequesterInfo()),
		Subject:                  toUserView(status.GetSubjectInfo()),
		Justification:            spec.GetJustification(),
		Ticket:                   spec.GetTicket(),
		DurationMinutes:          toMinutes(spec.GetDuration()),
		EffectiveDurationMinutes: toMinutes(status.GetEffectiveDuration()),
		CreatedAt:                toTime(req.GetMetadata().GetCreatedAt()),
		Deadline:                 toTime(spec.GetDeadline()),
		StartAt:                  toTime(spec.GetStartAt()),
		AccessStartsAt:           toTime(status.GetAccessStartsAt()),
		AccessEndsAt:             toTime(status.GetAccessEndsAt()),
		SpecRevision:             status.GetSpecRevision(),
		Review:                   toReviewProgressView(req),
	}

	if reason := status.GetState().GetReason(); reason != accessv1.Request_Status_State_REASON_UNSET {
		ret.Reason = reason.String()
	}

	if ret.Catalog == "" {
		ret.Catalog = status.GetResolvedScope().GetCatalogRef().GetName()
	}

	if ret.AccessLevel == "" {
		ret.AccessLevel = status.GetResolvedScope().GetAccessLevel().GetName()
	}

	if urgency := spec.GetUrgency(); urgency != accessv1.Request_Spec_URGENCY_UNSET {
		ret.Urgency = urgency.String()
	}

	if grant := status.GetGrant().GetState(); grant != accessv1.Request_Status_Grant_STATE_UNSET {
		ret.Grant = grant.String()
	}

	if origin := status.GetOrigin().GetType(); origin != accessv1.Origin_TYPE_UNSET {
		ret.Origin = origin.String()
	}

	return ret
}

func toRequestListView(list *accessv1.RequestList) requestListView {
	ret := requestListView{
		Page:       list.GetListResponseMeta().GetPage(),
		TotalCount: list.GetListResponseMeta().GetTotalCount(),
		HasMore:    list.GetListResponseMeta().GetHasMore(),
	}

	for _, itm := range list.GetItems() {
		ret.Requests = append(ret.Requests, toRequestView(itm))
	}

	return ret
}

func toCatalogView(catalog *accessv1.UserCatalog) catalogView {
	ret := catalogView{
		Membership:           catalog.GetMembership().String(),
		Name:                 catalog.GetMetadata().GetName(),
		DisplayName:          catalog.GetMetadata().GetDisplayName(),
		Description:          catalog.GetMetadata().GetDescription(),
		TotalServices:        catalog.GetTotalService(),
		AllowPartialRequests: catalog.GetAllowPartialRequests(),
		Requirements:         toRequirementsView(catalog.GetRequirements()),
		ActiveRequest:        catalog.GetViewer().GetActiveRequestRef().GetName(),
		AccessEndsAt:         toTime(catalog.GetViewer().GetAccessEndsAt()),
		PendingRequest:       catalog.GetViewer().GetPendingRequestRef().GetName(),
	}

	for _, level := range catalog.GetAccessLevels() {
		itm := accessLevelView{
			Name:                   level.Name,
			DisplayName:            level.DisplayName,
			Description:            level.Description,
			DefaultDurationMinutes: toMinutes(level.DefaultDuration),
			MaxDurationMinutes:     toMinutes(level.MaxDuration),
			OverridesGuardrails:    level.OverridesGuardrails,
		}

		if level.Type != accessv1.UserCatalog_AccessLevel_TYPE_UNSET {
			itm.Type = level.Type.String()
		}

		if level.MinAAL != corev1.Session_Status_Authentication_Info_AAL_UNSET {
			itm.MinAAL = level.MinAAL.String()
		}

		ret.AccessLevels = append(ret.AccessLevels, itm)
	}

	return ret
}

func toCatalogListView(list *accessv1.UserCatalogList) catalogListView {
	ret := catalogListView{
		Page:       list.GetListResponseMeta().GetPage(),
		TotalCount: list.GetListResponseMeta().GetTotalCount(),
		HasMore:    list.GetListResponseMeta().GetHasMore(),
	}

	for _, itm := range list.GetItems() {
		ret.Catalogs = append(ret.Catalogs, toCatalogView(itm))
	}

	return ret
}

func toServiceListView(list *accessv1.ServiceList) serviceListView {
	ret := serviceListView{
		Page:       list.GetListResponseMeta().GetPage(),
		TotalCount: list.GetListResponseMeta().GetTotalCount(),
		HasMore:    list.GetListResponseMeta().GetHasMore(),
	}

	for _, itm := range list.GetItems() {
		viewer := itm.GetStatus().GetViewer()
		svc := serviceView{
			TotalCatalog: itm.GetStatus().GetTotalCatalog(),
			Active:       viewer.GetTotalActiveRequest(),
			Pending:      viewer.GetTotalPendingRequest(),
			Scheduled:    viewer.GetTotalScheduledRequest(),
			Provisioning: viewer.GetTotalProvisioningRequest(),
			Name:         itm.GetMetadata().GetName(),
			DisplayName:  itm.GetMetadata().GetDisplayName(),
			Description:  itm.GetMetadata().GetDescription(),
			Namespace:    itm.GetStatus().GetNamespace(),
			Port:         itm.GetSpec().GetPort(),
		}

		if typ := itm.GetSpec().GetType(); typ != corev1.Service_Spec_MODE_UNSET {
			svc.Type = typ.String()
		}

		ret.Services = append(ret.Services, svc)
	}

	return ret
}

func toPreviewView(preview *accessv1.RequestPreview) previewView {
	ret := previewView{
		Outcome:                  preview.GetOutcome().String(),
		Message:                  preview.GetMessage(),
		Catalog:                  preview.GetRequest().GetSpec().GetResource().GetCatalog().GetCatalogRef().GetName(),
		AccessLevel:              preview.GetRequest().GetSpec().GetResource().GetCatalog().GetAccessLevel(),
		Services:                 toRefNames(preview.GetResolvedScope().GetServiceRefs()),
		Namespaces:               toRefNames(preview.GetResolvedScope().GetNamespaceRefs()),
		EffectiveDurationMinutes: toMinutes(preview.GetEffectiveDuration()),
		MaxDurationMinutes:       toMinutes(preview.GetMaxDuration()),
		Requirements:             toRequirementsView(preview.GetRequirements()),
		ReviewSteps:              toReviewStepViews(preview.GetWorkflow()),
	}

	if ret.Catalog == "" {
		ret.Catalog = preview.GetResolvedScope().GetCatalogRef().GetName()
	}

	if ret.AccessLevel == "" {
		ret.AccessLevel = preview.GetResolvedScope().GetAccessLevel().GetName()
	}

	if ret.Message == "" {
		ret.Message = preview.GetWorkflow().GetMessage()
	}

	for _, itm := range preview.GetProblems() {
		ret.Problems = append(ret.Problems, problemView{
			Field:   itm.Field,
			Message: itm.Message,
		})
	}

	for _, itm := range preview.GetExistingRequests() {
		ret.ExistingRequests = append(ret.ExistingRequests, existingRequestView{
			IsActive:             itm.IsActive,
			CoversRequestedScope: itm.CoversRequestedScope,
			Name:                 itm.RequestRef.GetName(),
			State:                itm.State.String(),
			AccessEndsAt:         toTime(itm.AccessEndsAt),
		})
	}

	for _, itm := range preview.GetCandidateCatalogs() {
		ret.CandidateCatalogs = append(ret.CandidateCatalogs, itm.GetMetadata().GetName())
	}

	return ret
}

func toReviewView(review *accessv1.Review) reviewView {
	ret := reviewView{
		Name:            review.GetMetadata().GetName(),
		Request:         review.GetStatus().GetRequestRef().GetName(),
		Reviewer:        review.GetStatus().GetUserRef().GetName(),
		Decision:        toDecision(review.GetSpec().GetDecision()),
		Step:            review.GetStatus().GetStepName(),
		SpecRevision:    review.GetStatus().GetSpecRevision(),
		Justification:   review.GetSpec().GetJustification(),
		DurationMinutes: toMinutes(review.GetSpec().GetDuration()),
		SetAt:           toTime(review.GetStatus().GetSetAt()),
	}

	if origin := review.GetStatus().GetOrigin().GetType(); origin != accessv1.Origin_TYPE_UNSET {
		ret.Origin = origin.String()
	}

	return ret
}

func toDecision(d accessv1.Review_Spec_Decision) string {
	switch d {
	case accessv1.Review_Spec_DECISION_APPROVE:
		return decisionApprove
	case accessv1.Review_Spec_DECISION_REJECT:
		return decisionReject
	default:
		return "NONE"
	}
}

func toBriefRequestViews(items []*accessv1.Request) []briefRequestView {
	var ret []briefRequestView

	for _, itm := range items {
		ret = append(ret, briefRequestView{
			AccessLevel:  itm.GetSpec().GetResource().GetCatalog().GetAccessLevel(),
			Services:     toRefNames(itm.GetSpec().GetResource().GetCatalog().GetServiceRefs()),
			Name:         itm.GetMetadata().GetName(),
			State:        itm.GetStatus().GetState().GetStatus().String(),
			AccessEndsAt: toTime(itm.GetStatus().GetAccessEndsAt()),
		})
	}

	return ret
}

func toReviewCaseView(rc *accessv1.ReviewCase) reviewCaseView {
	ret := reviewCaseView{
		Request: toRequestView(rc.GetRequest()),
		Flags: reviewFlagsView{
			IsOnBehalf:          rc.GetFlags().GetIsOnBehalf(),
			IsFirstRequest:      rc.GetFlags().GetIsFirstRequest(),
			OverridesGuardrails: rc.GetFlags().GetOverridesGuardrails(),
			IsExtension:         rc.GetFlags().GetIsExtension(),
			IsFullAccess:        rc.GetFlags().GetIsFullAccess(),
			IsSpecChanged:       rc.GetFlags().GetIsSpecChanged(),
			IsAwaitingRequester: rc.GetFlags().GetIsAwaitingRequester(),
		},
		SubjectGroups:  rc.GetSubjectGroups(),
		ActiveRequests: toBriefRequestViews(rc.GetActiveRequests()),
		RecentRequests: toBriefRequestViews(rc.GetRecentRequests()),
	}

	for _, action := range rc.GetAllowedActions() {
		switch action {
		case accessv1.ReviewCase_APPROVE:
			ret.AllowedActions = append(ret.AllowedActions, decisionApprove)
		case accessv1.ReviewCase_REJECT:
			ret.AllowedActions = append(ret.AllowedActions, decisionReject)
		case accessv1.ReviewCase_WITHDRAW:
			ret.AllowedActions = append(ret.AllowedActions, decisionWithdraw)
		case accessv1.ReviewCase_REQUEST_INFORMATION:
			ret.AllowedActions = append(ret.AllowedActions, actionRequestInformation)
		}
	}

	if rc.GetMyReview() != nil {
		itm := toReviewView(rc.GetMyReview())
		ret.MyReview = &itm
	}

	for _, itm := range rc.GetReviews() {
		ret.Reviews = append(ret.Reviews, toReviewView(itm))
	}

	return ret
}
