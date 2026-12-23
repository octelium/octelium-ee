// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package enterprise

import (
	"context"
	"crypto/x509"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	apisrvcommon "github.com/octelium/octelium/cluster/apiserver/apiserver/common"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/serr"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	oc "github.com/octelium/octelium/cluster/common/octeliumc"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"google.golang.org/grpc"
)

const (
	maxNotifications                = 100
	maxNotificationURLBytes         = 2048
	maxNotificationCAPEMBytes       = 64 * 1024
	maxNotificationHeaders          = 10
	maxNotificationHeaderValueBytes = 1024
	maxNotificationCELBytes         = 4096
	maxNotificationPayloadCELBytes  = 8192
	maxNotificationMaxAttempts      = 10
	maxNotificationConcurrency      = 16
	maxNotificationAllowedNetworks  = 64
	minNotificationTimeout          = time.Second
	maxNotificationTimeout          = 30 * time.Second
	notificationEndpointIDPrefix    = "ep_"
	notificationManAddr             = "octeliumee-notificationman.octelium.svc:8080"
	notificationManAddrTest         = "localhost:32127"
	notificationManAddrMock         = "localhost:40003"
	notificationBasicUsernameMaxLen = 256
)

func (s *Server) CreateNotification(ctx context.Context, req *enterprisev1.Notification) (*enterprisev1.Notification, error) {

	if err := apivalidation.ValidateCommon(req, &apivalidation.ValidateCommonOpts{
		ValidateMetadataOpts: apivalidation.ValidateMetadataOpts{
			RequireName: true,
		},
	}); err != nil {
		return nil, err
	}

	_, err := s.octeliumC.EnterpriseC().GetNotification(ctx, apivalidation.ObjectToRGetOptions(req))
	if err == nil {
		return nil, serr.InvalidArg("The Notification %s already exists", req.Metadata.Name)
	}

	if !grpcerr.IsNotFound(err) {
		return nil, serr.K8sInternal(err)
	}

	itemList, err := s.octeliumC.EnterpriseC().ListNotification(ctx, &rmetav1.ListOptions{
		Paginate:     true,
		ItemsPerPage: 1,
	})
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	if itemList.ListResponseMeta.GetTotalCount() >= maxNotifications {
		return nil, serr.InvalidArg("The maximum number of Notifications (%d) has been reached", maxNotifications)
	}

	if err := s.validateNotification(ctx, req); err != nil {
		return nil, err
	}

	item := &enterprisev1.Notification{
		Metadata: apisrvcommon.MetadataFrom(req.Metadata),
		Spec:     req.Spec,
		Status: &enterprisev1.Notification_Status{
			Type:           getNotificationStatusType(req.Spec),
			State:          getNotificationState(req.Spec, enterprisev1.Notification_Status_STATE_UNKNOWN),
			StateUpdatedAt: pbutils.Now(),
		},
	}

	item, err = s.octeliumC.EnterpriseC().CreateNotification(ctx, item)
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	setNotificationEndpointID(item)

	return item, nil
}

func (s *Server) GetNotification(ctx context.Context, req *metav1.GetOptions) (*enterprisev1.Notification, error) {
	if err := apivalidation.CheckGetOptions(req, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	ret, err := s.octeliumC.EnterpriseC().GetNotification(ctx, apivalidation.GetOptionsToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	setNotificationEndpointID(ret)

	return ret, nil
}

func (s *Server) ListNotification(ctx context.Context, req *enterprisev1.ListNotificationOptions) (*enterprisev1.NotificationList, error) {
	if req == nil {
		req = &enterprisev1.ListNotificationOptions{}
	}

	itemList, err := s.octeliumC.EnterpriseC().ListNotification(ctx, urscsrv.GetPublicListOptions(req))
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	for _, item := range itemList.Items {
		setNotificationEndpointID(item)
	}

	return itemList, nil
}

func (s *Server) UpdateNotification(ctx context.Context, req *enterprisev1.Notification) (*enterprisev1.Notification, error) {

	if err := apivalidation.ValidateCommon(req, &apivalidation.ValidateCommonOpts{
		ValidateMetadataOpts: apivalidation.ValidateMetadataOpts{
			RequireName: true,
		},
	}); err != nil {
		return nil, err
	}

	item, err := s.octeliumC.EnterpriseC().GetNotification(ctx, apivalidation.ObjectToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	if err := apivalidation.CheckIsSystem(item); err != nil {
		return nil, err
	}

	if err := s.validateNotification(ctx, req); err != nil {
		return nil, err
	}

	apisrvcommon.MetadataUpdate(item.Metadata, req.Metadata)
	item.Spec = req.Spec
	if item.Status == nil {
		item.Status = &enterprisev1.Notification_Status{}
	}

	item.Status.Type = getNotificationStatusType(req.Spec)
	item.Status.EndpointID = getNotificationEndpointID(item.Metadata.Uid)

	if state := getNotificationState(req.Spec, item.Status.State); state != item.Status.State {
		item.Status.State = state
		item.Status.Message = ""
		item.Status.StateUpdatedAt = pbutils.Now()
	}

	item, err = s.octeliumC.EnterpriseC().UpdateNotification(ctx, item)
	if err != nil {
		return nil, serr.K8sInternal(err)
	}

	return item, nil
}

func (s *Server) DeleteNotification(ctx context.Context, req *metav1.DeleteOptions) (*metav1.OperationResult, error) {

	item, err := s.octeliumC.EnterpriseC().GetNotification(ctx, apivalidation.DeleteOptionsToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	if err := apivalidation.CheckIsSystem(item); err != nil {
		return nil, err
	}

	_, err = s.octeliumC.EnterpriseC().DeleteNotification(ctx, &rmetav1.DeleteOptions{Uid: item.Metadata.Uid})
	if err != nil {
		return nil, serr.K8sInternal(err)
	}

	return &metav1.OperationResult{}, nil
}

func (s *Server) ListNotificationEventType(ctx context.Context,
	req *enterprisev1.ListNotificationEventTypeRequest) (*enterprisev1.NotificationEventTypeList, error) {
	return &enterprisev1.NotificationEventTypeList{
		Items: notificationutils.GetEventTypes(),
	}, nil
}

func (s *Server) TestNotification(ctx context.Context,
	req *enterprisev1.TestNotificationRequest) (*enterprisev1.NotificationDelivery, error) {
	c, err := s.getNotificationManClient()
	if err != nil {
		return nil, err
	}

	return c.TestNotification(ctx, req)
}

func (s *Server) ResumeNotification(ctx context.Context,
	req *enterprisev1.ResumeNotificationRequest) (*metav1.OperationResult, error) {
	c, err := s.getNotificationManClient()
	if err != nil {
		return nil, err
	}

	return c.ResumeNotification(ctx, req)
}

func (s *Server) ListNotificationDelivery(ctx context.Context,
	req *enterprisev1.ListNotificationDeliveryOptions) (*enterprisev1.NotificationDeliveryList, error) {
	c, err := s.getNotificationManClient()
	if err != nil {
		return nil, err
	}

	return c.ListNotificationDelivery(ctx, req)
}

func (s *Server) GetNotificationDelivery(ctx context.Context,
	req *enterprisev1.GetNotificationDeliveryRequest) (*enterprisev1.NotificationDelivery, error) {
	c, err := s.getNotificationManClient()
	if err != nil {
		return nil, err
	}

	return c.GetNotificationDelivery(ctx, req)
}

func (s *Server) RedeliverNotificationDelivery(ctx context.Context,
	req *enterprisev1.RedeliverNotificationDeliveryRequest) (*enterprisev1.NotificationDelivery, error) {
	c, err := s.getNotificationManClient()
	if err != nil {
		return nil, err
	}

	return c.RedeliverNotificationDelivery(ctx, req)
}

func (s *Server) GetNotificationSummary(ctx context.Context,
	req *enterprisev1.GetNotificationSummaryRequest) (*enterprisev1.GetNotificationSummaryResponse, error) {
	c, err := s.getNotificationManClient()
	if err != nil {
		return nil, err
	}

	return c.GetNotificationSummary(ctx, req)
}

func (s *Server) ListNotificationSigningKey(ctx context.Context,
	req *enterprisev1.ListNotificationSigningKeyRequest) (*enterprisev1.NotificationSigningKeyList, error) {
	c, err := s.getNotificationManClient()
	if err != nil {
		return nil, err
	}

	return c.ListNotificationSigningKey(ctx, req)
}

func (s *Server) getNotificationManClient() (enterprisev1.MainServiceClient, error) {
	s.notificationMu.Lock()
	defer s.notificationMu.Unlock()

	if s.notificationC != nil {
		return s.notificationC, nil
	}

	var host string

	if ovutils.IsMockMode() {
		host = notificationManAddrMock
	} else if ldflags.IsTest() {
		host = notificationManAddrTest
	} else {
		host = notificationManAddr
	}

	grpcOpts, err := oc.DefaultDialOpts(context.Background())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	grpcConn, err := grpc.NewClient(host, grpcOpts...)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	s.notificationC = enterprisev1.NewMainServiceClient(grpcConn)

	return s.notificationC, nil
}

func getNotificationEndpointID(uid string) string {
	return notificationEndpointIDPrefix + uid
}

func setNotificationEndpointID(item *enterprisev1.Notification) {
	if item.Status == nil {
		item.Status = &enterprisev1.Notification_Status{}
	}

	item.Status.EndpointID = getNotificationEndpointID(item.Metadata.Uid)
}

func getNotificationStatusType(spec *enterprisev1.Notification_Spec) enterprisev1.Notification_Status_Type {
	switch spec.GetType().(type) {
	case *enterprisev1.Notification_Spec_Webhook_:
		return enterprisev1.Notification_Status_WEBHOOK
	default:
		return enterprisev1.Notification_Status_TYPE_UNKNOWN
	}
}

func getNotificationState(spec *enterprisev1.Notification_Spec,
	cur enterprisev1.Notification_Status_State) enterprisev1.Notification_Status_State {
	if spec.GetIsDisabled() {
		return enterprisev1.Notification_Status_DISABLED
	}

	switch cur {
	case enterprisev1.Notification_Status_ACTIVE,
		enterprisev1.Notification_Status_FAILING,
		enterprisev1.Notification_Status_SUSPENDED:
		return cur
	default:
		return enterprisev1.Notification_Status_ACTIVE
	}
}

func (s *Server) validateNotification(ctx context.Context, req *enterprisev1.Notification) error {
	spec := req.Spec
	if spec == nil {
		return grpcutils.InvalidArg("Nil spec")
	}

	if spec.Filter == nil {
		return grpcutils.InvalidArg("The filter is required")
	}

	if err := notificationutils.ValidateFilter(spec.Filter); err != nil {
		return grpcutils.InvalidArgWithErr(err)
	}

	v := &notificationFilterValidator{
		s:        s,
		skipRefs: spec.IsDisabled,
	}

	if err := v.validate(ctx, spec.Filter); err != nil {
		return err
	}

	if err := validateNotificationDelivery(spec.Delivery); err != nil {
		return err
	}

	switch spec.Type.(type) {
	case *enterprisev1.Notification_Spec_Webhook_:
		return s.validateNotificationWebhook(ctx, spec.GetWebhook(), spec.IsDisabled)
	default:
		return grpcutils.InvalidArg("The Notification type must be set")
	}
}

type notificationFilterValidator struct {
	s              *Server
	celEngine      *celengine.CELEngine
	skipRefs       bool
	conditionNodes int
	celExprs       int
}

func (v *notificationFilterValidator) validate(ctx context.Context, f *enterprisev1.Notification_Spec_Filter) error {
	switch f.Type.(type) {
	case *enterprisev1.Notification_Spec_Filter_All_:
		for _, child := range f.GetAll().GetOf() {
			if err := v.validate(ctx, child); err != nil {
				return err
			}
		}
	case *enterprisev1.Notification_Spec_Filter_Any_:
		for _, child := range f.GetAny().GetOf() {
			if err := v.validate(ctx, child); err != nil {
				return err
			}
		}
	case *enterprisev1.Notification_Spec_Filter_Not:
		return v.validate(ctx, f.GetNot())
	case *enterprisev1.Notification_Spec_Filter_Resource_:
		resource := f.GetResource()
		if resource.ApiVersion == ucorev1.APIVersion && resource.Kind == ucorev1.KindService && resource.Name != "" {
			if resource.Namespace != "" && !strings.Contains(resource.Name, ".") {
				resource.Name = fmt.Sprintf("%s.%s", resource.Name, resource.Namespace)
			} else {
				resource.Name = vutils.GetServiceFullNameFromName(resource.Name)
			}

			if resource.Name == "" {
				return grpcutils.InvalidArg("Invalid Service name")
			}
		}
	case *enterprisev1.Notification_Spec_Filter_Actor_:
		return v.validateActor(ctx, f.GetActor())
	case *enterprisev1.Notification_Spec_Filter_Condition:
		return v.validateCondition(ctx, f.GetCondition(), 0)
	}

	return nil
}

func (v *notificationFilterValidator) validateActor(ctx context.Context, actor *enterprisev1.Notification_Spec_Filter_Actor) error {
	if v.skipRefs {
		return nil
	}

	setRef := func(ref *metav1.ObjectReference, md *metav1.Metadata) {
		ref.Uid = md.Uid
		ref.Name = md.Name
	}

	switch actor.Type.(type) {
	case *enterprisev1.Notification_Spec_Filter_Actor_UserRef:
		ref := actor.GetUserRef()
		usr, err := v.s.octeliumC.CoreC().GetUser(ctx, apivalidation.ObjectReferenceToRGetOptions(ref))
		if err != nil {
			return getNotificationActorErr(err, "User")
		}
		setRef(ref, usr.Metadata)
	case *enterprisev1.Notification_Spec_Filter_Actor_GroupRef:
		ref := actor.GetGroupRef()
		grp, err := v.s.octeliumC.CoreC().GetGroup(ctx, apivalidation.ObjectReferenceToRGetOptions(ref))
		if err != nil {
			return getNotificationActorErr(err, "Group")
		}
		setRef(ref, grp.Metadata)
	case *enterprisev1.Notification_Spec_Filter_Actor_SessionRef:
		ref := actor.GetSessionRef()
		sess, err := v.s.octeliumC.CoreC().GetSession(ctx, apivalidation.ObjectReferenceToRGetOptions(ref))
		if err != nil {
			return getNotificationActorErr(err, "Session")
		}
		setRef(ref, sess.Metadata)
	}

	return nil
}

func getNotificationActorErr(err error, kind string) error {
	if grpcerr.IsNotFound(err) {
		return grpcutils.InvalidArg("The actor %s is not found", kind)
	}

	return grpcutils.InternalWithErr(err)
}

func (v *notificationFilterValidator) validateCondition(ctx context.Context, c *corev1.Condition, depth int) error {
	if c == nil {
		return grpcutils.InvalidArg("Nil Condition")
	}

	if depth > maxConditionDepth {
		return grpcutils.InvalidArg("Condition nesting is too deep")
	}

	v.conditionNodes++
	if v.conditionNodes > notificationutils.MaxFilterNodes {
		return grpcutils.InvalidArg("The filter Conditions have too many nodes")
	}

	validateChildren := func(children []*corev1.Condition, field string) error {
		if len(children) == 0 {
			return grpcutils.InvalidArg("Empty %s Condition", field)
		}
		if len(children) > maxConditionChildren {
			return grpcutils.InvalidArg("%s Condition has too many children", field)
		}
		for _, child := range children {
			if err := v.validateCondition(ctx, child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	switch c.Type.(type) {
	case *corev1.Condition_All_:
		return validateChildren(c.GetAll().GetOf(), "all")
	case *corev1.Condition_Any_:
		return validateChildren(c.GetAny().GetOf(), "any")
	case *corev1.Condition_None_:
		return validateChildren(c.GetNone().GetOf(), "none")
	case *corev1.Condition_Match:
		return v.validateCEL(ctx, c.GetMatch())
	case *corev1.Condition_Not:
		return v.validateCEL(ctx, c.GetNot())
	case *corev1.Condition_MatchAny:
		return nil
	case *corev1.Condition_Opa:
		return grpcutils.InvalidArg("OPA Conditions are not supported in Notification filters")
	default:
		return grpcutils.InvalidArg("Invalid Condition type")
	}
}

func (v *notificationFilterValidator) validateCEL(ctx context.Context, arg string) error {
	if strings.TrimSpace(arg) == "" {
		return grpcutils.InvalidArg("Empty CEL expression")
	}

	if len(arg) > maxNotificationCELBytes {
		return grpcutils.InvalidArg("CEL expression is too long")
	}

	v.celExprs++
	if v.celExprs > notificationutils.MaxFilterConditions {
		return grpcutils.InvalidArg("The filter has too many CEL expressions")
	}

	if v.celEngine == nil {
		engine, err := celengine.New(ctx, &celengine.Opts{})
		if err != nil {
			return grpcutils.InternalWithErr(err)
		}
		v.celEngine = engine
	}

	if err := v.celEngine.AddPolicy(ctx, arg); err != nil {
		return grpcutils.InvalidArgWithErr(err)
	}

	return nil
}

func validateNotificationDelivery(delivery *enterprisev1.Notification_Spec_Delivery) error {
	if delivery == nil {
		return nil
	}

	if delivery.Timeout != nil {
		timeout, err := metav1DurationToTimeDuration(delivery.Timeout)
		if err != nil {
			return grpcutils.InvalidArg("Invalid delivery timeout: %s", err.Error())
		}

		if timeout < minNotificationTimeout || timeout > maxNotificationTimeout {
			return grpcutils.InvalidArg("The delivery timeout must be between %s and %s",
				minNotificationTimeout, maxNotificationTimeout)
		}
	}

	if delivery.Retry != nil && delivery.Retry.MaxAttempts > maxNotificationMaxAttempts {
		return grpcutils.InvalidArg("The delivery maxAttempts cannot exceed %d", maxNotificationMaxAttempts)
	}

	if delivery.MaxConcurrentRequests > maxNotificationConcurrency {
		return grpcutils.InvalidArg("The delivery maxConcurrentRequests cannot exceed %d", maxNotificationConcurrency)
	}

	return nil
}

func validateNotificationPayload(ctx context.Context, payload *enterprisev1.Notification_Spec_Webhook_Payload) error {
	switch payload.GetType().(type) {
	case *enterprisev1.Notification_Spec_Webhook_Payload_Mode_:
		if _, ok := enterprisev1.Notification_Spec_Webhook_Payload_Mode_name[int32(payload.GetMode())]; !ok {
			return grpcutils.InvalidArg("Invalid payload mode")
		}
	case *enterprisev1.Notification_Spec_Webhook_Payload_Eval:
		exp := payload.GetEval()
		if strings.TrimSpace(exp) == "" {
			return grpcutils.InvalidArg("Empty payload CEL expression")
		}

		if len(exp) > maxNotificationPayloadCELBytes {
			return grpcutils.InvalidArg("The payload CEL expression is too long")
		}

		engine, err := celengine.New(ctx, &celengine.Opts{})
		if err != nil {
			return grpcutils.InternalWithErr(err)
		}

		if err := engine.AddPolicyMapAny(ctx, exp); err != nil {
			return grpcutils.InvalidArgWithErr(err)
		}

		if err := engine.AddPolicy(ctx, fmt.Sprintf("(\n%s\n) == {}", exp)); err != nil {
			return grpcutils.InvalidArg("The result of the payload CEL expression must be a map")
		}
	}

	return nil
}

func (s *Server) validateNotificationWebhook(ctx context.Context,
	webhook *enterprisev1.Notification_Spec_Webhook, skipRefs bool) error {
	if webhook == nil {
		return grpcutils.InvalidArg("Nil webhook")
	}

	if err := s.validateNotificationURL(ctx, webhook.Url); err != nil {
		return err
	}

	if err := s.validateNotificationAuth(ctx, webhook.Auth, skipRefs); err != nil {
		return err
	}

	if hmac := webhook.GetSignature().GetHmac(); hmac != nil {
		if hmac.Secret == nil {
			return grpcutils.InvalidArg("The HMAC secret is required")
		}

		if err := s.validateNotificationSecret(ctx, hmac.Secret, skipRefs); err != nil {
			return err
		}

		if hmac.PreviousSecret != nil {
			if err := s.validateNotificationSecret(ctx, hmac.PreviousSecret, skipRefs); err != nil {
				return err
			}
		}
	}

	if err := validateNotificationPayload(ctx, webhook.Payload); err != nil {
		return err
	}

	if len(webhook.Headers) > maxNotificationHeaders {
		return grpcutils.InvalidArg("Webhook has too many headers")
	}

	if err := validateHeaders("Webhook", webhook.Headers, true); err != nil {
		return err
	}

	for _, h := range webhook.Headers {
		if h.Key != strings.TrimSpace(h.Key) {
			return grpcutils.InvalidArg("The webhook header %q must not have surrounding spaces", h.Key)
		}
		if notificationutils.IsReservedHeader(h.Key) {
			return grpcutils.InvalidArg("The webhook header %s is reserved", h.Key)
		}
		if len(h.Value) > maxNotificationHeaderValueBytes {
			return grpcutils.InvalidArg("The webhook header %s value is too long", h.Key)
		}
		if custom := webhook.GetAuth().GetCustom(); custom != nil && strings.EqualFold(h.Key, custom.GetHeader()) {
			return grpcutils.InvalidArg("The webhook header %s is already set by the custom auth", h.Key)
		}
	}

	if caPEM := webhook.GetTls().GetCaPEM(); caPEM != "" {
		if len(caPEM) > maxNotificationCAPEMBytes {
			return grpcutils.InvalidArg("The webhook caPEM is too large")
		}

		if !x509.NewCertPool().AppendCertsFromPEM([]byte(caPEM)) {
			return grpcutils.InvalidArg("The webhook caPEM does not contain any valid certificate")
		}
	}

	return nil
}

func (s *Server) validateNotificationURL(ctx context.Context, arg string) error {
	if arg == "" {
		return grpcutils.InvalidArg("The webhook URL is required")
	}

	if len(arg) > maxNotificationURLBytes {
		return grpcutils.InvalidArg("The webhook URL is too long")
	}

	u, err := url.Parse(arg)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return grpcutils.InvalidArg("Invalid webhook URL")
	}

	if u.User != nil {
		return grpcutils.InvalidArg("The webhook URL must not contain credentials")
	}

	if u.Fragment != "" {
		return grpcutils.InvalidArg("The webhook URL must not contain a fragment")
	}

	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return grpcutils.InvalidArg("Invalid webhook URL port: %s", port)
		}
	}

	switch u.Scheme {
	case "https", "http":
	default:
		return grpcutils.InvalidArg("The webhook URL must use https")
	}

	host := strings.ToLower(u.Hostname())
	addr, err := netip.ParseAddr(host)
	isLiteral := err == nil
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		addr = netip.AddrFrom4([4]byte{127, 0, 0, 1})
		isLiteral = true
	}
	addr = addr.Unmap()

	if u.Scheme == "https" && (!isLiteral || notificationutils.IsPublicAddr(addr)) {
		return nil
	}

	cc, err := s.octeliumC.EnterpriseV1Utils().GetClusterConfig(ctx)
	if err != nil {
		return grpcutils.InternalWithErr(err)
	}

	networks := cc.GetSpec().GetNotification().GetAllowedPrivateNetworks()

	if !isLiteral {
		if len(networks) == 0 {
			return grpcutils.InvalidArg("http webhook URLs require the ClusterConfig notification allowedPrivateNetworks")
		}
		return nil
	}

	for _, network := range networks {
		if prefix, err := netip.ParsePrefix(network); err == nil && prefix.Contains(addr) {
			return nil
		}
	}

	if u.Scheme == "http" {
		return grpcutils.InvalidArg("The http webhook URL address must be inside the allowedPrivateNetworks")
	}

	return grpcutils.InvalidArg(
		"The webhook URL address %s is not public and is not inside the allowedPrivateNetworks", addr)
}

func (s *Server) validateNotificationAuth(ctx context.Context,
	auth *enterprisev1.Notification_Spec_Webhook_Auth, skipRefs bool) error {
	if auth == nil {
		return nil
	}

	switch auth.Type.(type) {
	case *enterprisev1.Notification_Spec_Webhook_Auth_Bearer_:
		return s.validateNotificationSecret(ctx, auth.GetBearer(), skipRefs)
	case *enterprisev1.Notification_Spec_Webhook_Auth_Basic_:
		basic := auth.GetBasic()
		if strings.TrimSpace(basic.GetUsername()) == "" {
			return grpcutils.InvalidArg("The basic auth username must be set")
		}
		if len(basic.GetUsername()) > notificationBasicUsernameMaxLen || strings.Contains(basic.GetUsername(), ":") ||
			strings.ContainsFunc(basic.GetUsername(), func(r rune) bool { return r < 32 || r == 127 }) {
			return grpcutils.InvalidArg("Invalid basic auth username")
		}
		return s.validateNotificationSecret(ctx, basic.GetPassword(), skipRefs)
	case *enterprisev1.Notification_Spec_Webhook_Auth_Custom_:
		custom := auth.GetCustom()
		if err := validateCustomAuthHeader("Webhook", custom.GetHeader()); err != nil {
			return err
		}
		if custom.GetHeader() != strings.TrimSpace(custom.GetHeader()) {
			return grpcutils.InvalidArg("The custom auth header %q must not have surrounding spaces", custom.GetHeader())
		}
		if notificationutils.IsReservedHeader(custom.GetHeader()) {
			return grpcutils.InvalidArg("The custom auth header %s is reserved", custom.GetHeader())
		}
		return s.validateNotificationSecret(ctx, custom.GetValue(), skipRefs)
	default:
		return grpcutils.InvalidArg("Invalid webhook auth type")
	}
}

func (s *Server) validateNotificationSecret(ctx context.Context, ref secretOwner, skipRefs bool) error {
	if !skipRefs {
		return s.validateSecretOwner(ctx, ref)
	}

	if ref == nil || ref.GetFromSecret() == "" {
		return grpcutils.InvalidArg("You must set fromSecret")
	}

	if err := apivalidation.ValidateName(ref.GetFromSecret(), 0, 0); err != nil {
		return grpcutils.InvalidArg("Invalid Secret name: %s", ref.GetFromSecret())
	}

	return nil
}

func validateClusterConfigNotification(arg *enterprisev1.ClusterConfig_Spec_Notification) error {
	if arg == nil {
		return nil
	}

	if len(arg.AllowedPrivateNetworks) > maxNotificationAllowedNetworks {
		return grpcutils.InvalidArg("Too many notification allowedPrivateNetworks")
	}

	for _, network := range arg.AllowedPrivateNetworks {
		if _, err := netip.ParsePrefix(network); err != nil {
			return grpcutils.InvalidArg("Invalid notification allowedPrivateNetworks CIDR: %s", network)
		}
	}

	return nil
}
