// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationutils

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/asaskevich/govalidator"
	"github.com/octelium/octelium-ee/pkg/apiutils/uaccessv1"
	"github.com/octelium/octelium-ee/pkg/apiutils/ucordiumv1"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/rsc/raccessv1"
	"github.com/octelium/octelium/apis/rsc/rcordiumv1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/renterprisev1"
	"github.com/octelium/octelium/apis/rsc/rriskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/rgx"
	"github.com/pkg/errors"
	"google.golang.org/grpc"
)

const (
	SigningKeysSecretName = "sys:notification-signing-keys"
	JWKSSecretName        = "sys:notification-jwks"

	EventTypePrefix = "com.octelium"

	maxWebhookURLBytes = 2048

	ActionCreated       = "created"
	ActionUpdated       = "updated"
	ActionDeleted       = "deleted"
	ActionTest          = "test"
	ActionEventsDropped = "events_dropped"

	MaxFilterDepth        = 8
	MaxFilterNodes        = 64
	MaxFilterConditions   = 8
	MaxFilterEventTypes   = 32
	MaxFilterChangedPaths = 32
	MaxFilterLabels       = 32
	MaxFilterOperations   = 3
	maxFilterStringBytes  = 256
	maxChangedPathBytes   = 256
	eventTypeSegmentCount = 6
)

type Kind struct {
	API     string
	Version string
	Kind    string
}

func (k *Kind) APIVersion() string {
	return fmt.Sprintf("%s/%s", k.API, k.Version)
}

func (k *Kind) Key() string {
	return fmt.Sprintf("%s/%s/%s", k.API, k.Version, k.Kind)
}

func (k *Kind) Actions() []string {
	if k.API == uriskv1.API && k.Kind == uriskv1.KindDetection {
		return []string{ActionCreated, ActionUpdated}
	}

	return resourceActions
}

var kinds = getKinds()

func getKinds() []*Kind {
	var ret []*Kind

	for _, svc := range []struct {
		api     string
		version string
		desc    *grpc.ServiceDesc
	}{
		{api: ucorev1.API, version: ucorev1.Version, desc: &rcorev1.ResourceService_ServiceDesc},
		{api: uenterprisev1.API, version: uenterprisev1.Version, desc: &renterprisev1.ResourceService_ServiceDesc},
		{api: uaccessv1.API, version: uaccessv1.Version, desc: &raccessv1.ResourceService_ServiceDesc},
		{api: uriskv1.API, version: uriskv1.Version, desc: &rriskv1.ResourceService_ServiceDesc},
		{api: uriskv1.API, version: uriskv1.Version, desc: &criskv1.DetectionWatchService_ServiceDesc},
		{api: ucordiumv1.API, version: ucordiumv1.Version, desc: &rcordiumv1.ResourceService_ServiceDesc},
	} {
		for _, stream := range svc.desc.Streams {
			kind, ok := strings.CutPrefix(stream.StreamName, "Watch")
			if !ok || kind == "" {
				continue
			}

			ret = append(ret, &Kind{
				API:     svc.api,
				Version: svc.version,
				Kind:    kind,
			})
		}
	}

	return ret
}

func GetKinds() []*Kind {
	return kinds
}

func GetKind(apiVersion, kind string) *Kind {
	for _, k := range kinds {
		if k.Kind == kind && k.APIVersion() == apiVersion {
			return k
		}
	}

	return nil
}

func IsSecretKind(kind string) bool {
	return strings.HasSuffix(kind, "Secret")
}

func GetEventType(apiVersion, kind, action string) string {
	return fmt.Sprintf("%s.%s.%s.%s", EventTypePrefix, strings.ReplaceAll(apiVersion, "/", "."), kind, action)
}

func GetSubject(apiVersion, kind, name string) string {
	return fmt.Sprintf("%s/%s/%s", apiVersion, kind, name)
}

func GetEventTypes() []*enterprisev1.NotificationEventType {
	var ret []*enterprisev1.NotificationEventType

	for _, k := range kinds {
		for _, action := range k.Actions() {
			ret = append(ret, &enterprisev1.NotificationEventType{
				Type:       GetEventType(k.APIVersion(), k.Kind, action),
				ApiVersion: k.APIVersion(),
				Kind:       k.Kind,
				Action:     action,
			})
		}
	}

	for _, action := range []string{ActionTest, ActionEventsDropped} {
		ret = append(ret, &enterprisev1.NotificationEventType{
			Type:       GetEventType(uenterprisev1.APIVersion, uenterprisev1.KindNotification, action),
			ApiVersion: uenterprisev1.APIVersion,
			Kind:       uenterprisev1.KindNotification,
			Action:     action,
		})
	}

	return ret
}

var rgxEventTypeSegment = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

var resourceActions = []string{ActionCreated, ActionUpdated, ActionDeleted}

func ValidateEventTypePattern(arg string) error {
	segments := strings.Split(arg, ".")
	if len(segments) != eventTypeSegmentCount || segments[0] != "com" || segments[1] != "octelium" {
		return errors.Errorf("Invalid event type: %s", arg)
	}

	for _, segment := range segments[2:] {
		if segment != "*" && !rgxEventTypeSegment.MatchString(segment) {
			return errors.Errorf("Invalid event type: %s", arg)
		}
	}

	api, version, kind, action := segments[2], segments[3], segments[4], segments[5]

	var isKnown bool
	for _, k := range kinds {
		if (api != "*" && api != k.API) ||
			(version != "*" && version != k.Version) ||
			(kind != "*" && kind != k.Kind) {
			continue
		}

		isKnown = true
		if action == "*" || slices.Contains(k.Actions(), action) {
			return nil
		}
	}
	if !isKnown {
		return errors.Errorf("Unknown event type: %s", arg)
	}

	if (action == ActionTest || action == ActionEventsDropped) &&
		(api == "*" || api == uenterprisev1.API) &&
		(version == "*" || version == uenterprisev1.Version) &&
		(kind == "*" || kind == uenterprisev1.KindNotification) {
		return nil
	}

	return errors.Errorf("Unknown event type action: %s", arg)
}

func MatchEventType(pattern, typ string) bool {
	if pattern == typ {
		return true
	}

	patternSegments := strings.Split(pattern, ".")
	typSegments := strings.Split(typ, ".")

	if len(patternSegments) != len(typSegments) {
		return false
	}

	for i, segment := range patternSegments {
		if segment != "*" && segment != typSegments[i] {
			return false
		}
	}

	return true
}

var rgxChangedPath = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*(\.[a-z][a-zA-Z0-9]*)*$`)

func ValidateFilter(f *enterprisev1.Notification_Spec_Filter) error {
	v := &filterValidator{}
	return v.validate(f, 1)
}

type filterValidator struct {
	nodes      int
	conditions int
}

func (v *filterValidator) validate(f *enterprisev1.Notification_Spec_Filter, depth int) error {
	if f == nil {
		return errors.Errorf("Nil filter")
	}

	if depth > MaxFilterDepth {
		return errors.Errorf("The filter is too deep")
	}

	v.nodes++
	if v.nodes > MaxFilterNodes {
		return errors.Errorf("The filter has too many nodes")
	}

	validateChildren := func(children []*enterprisev1.Notification_Spec_Filter, name string) error {
		if len(children) == 0 {
			return errors.Errorf("Empty %s filter", name)
		}

		for _, child := range children {
			if err := v.validate(child, depth+1); err != nil {
				return err
			}
		}

		return nil
	}

	switch f.Type.(type) {
	case *enterprisev1.Notification_Spec_Filter_MatchAny:
		if !f.GetMatchAny() {
			return errors.Errorf("matchAny must be true")
		}
		return nil
	case *enterprisev1.Notification_Spec_Filter_All_:
		return validateChildren(f.GetAll().GetOf(), "all")
	case *enterprisev1.Notification_Spec_Filter_Any_:
		return validateChildren(f.GetAny().GetOf(), "any")
	case *enterprisev1.Notification_Spec_Filter_Not:
		return v.validate(f.GetNot(), depth+1)
	case *enterprisev1.Notification_Spec_Filter_EventType_:
		return validateFilterEventType(f.GetEventType())
	case *enterprisev1.Notification_Spec_Filter_Resource_:
		return validateFilterResource(f.GetResource())
	case *enterprisev1.Notification_Spec_Filter_Actor_:
		return validateFilterActor(f.GetActor())
	case *enterprisev1.Notification_Spec_Filter_Changed_:
		return validateFilterChanged(f.GetChanged())
	case *enterprisev1.Notification_Spec_Filter_Condition:
		if f.GetCondition() == nil {
			return errors.Errorf("Nil condition")
		}
		v.conditions++
		if v.conditions > MaxFilterConditions {
			return errors.Errorf("The filter has too many conditions")
		}
		return nil
	default:
		return errors.Errorf("The filter type must be set")
	}
}

func validateFilterEventType(arg *enterprisev1.Notification_Spec_Filter_EventType) error {
	if arg == nil || len(arg.Types) == 0 {
		return errors.Errorf("eventType types must be set")
	}

	if len(arg.Types) > MaxFilterEventTypes {
		return errors.Errorf("Too many eventType types")
	}

	for _, typ := range arg.Types {
		if err := ValidateEventTypePattern(typ); err != nil {
			return err
		}

		if !isResourceEventTypePattern(typ) {
			return errors.Errorf("The event type %s does not match any resource event type", typ)
		}
	}

	return nil
}

func isResourceEventTypePattern(pattern string) bool {
	for _, k := range kinds {
		for _, action := range resourceActions {
			if MatchEventType(pattern, GetEventType(k.APIVersion(), k.Kind, action)) {
				return true
			}
		}
	}

	return false
}

func validateFilterResource(arg *enterprisev1.Notification_Spec_Filter_Resource) error {
	if arg == nil {
		return errors.Errorf("Nil resource filter")
	}

	if GetKind(arg.ApiVersion, arg.Kind) == nil {
		return errors.Errorf("Unknown resource apiVersion and kind: %s %s", arg.ApiVersion, arg.Kind)
	}

	if len(arg.Name) > maxFilterStringBytes || strings.ContainsFunc(arg.Name, isInvalidNameRune) {
		return errors.Errorf("Invalid resource name: %s", arg.Name)
	}

	if arg.Uid != "" && !govalidator.IsUUID(arg.Uid) {
		return errors.Errorf("Invalid resource uid: %s", arg.Uid)
	}

	if arg.Namespace != "" {
		if arg.ApiVersion != ucorev1.APIVersion || arg.Kind != ucorev1.KindService {
			return errors.Errorf("namespace is only valid for the core/v1 Service kind")
		}
		if !rgx.NameMain.MatchString(arg.Namespace) {
			return errors.Errorf("Invalid resource namespace: %s", arg.Namespace)
		}
	}

	if arg.Name != "" && arg.ApiVersion == ucorev1.APIVersion && arg.Kind == ucorev1.KindService {
		if !isValidServiceName(arg.Name) {
			return errors.Errorf("Invalid Service name: %s", arg.Name)
		}

		if _, ns, ok := strings.Cut(arg.Name, "."); ok && arg.Namespace != "" && ns != arg.Namespace {
			return errors.Errorf("The Service name %s is not in the namespace %s", arg.Name, arg.Namespace)
		}
	}

	if len(arg.Labels) > MaxFilterLabels {
		return errors.Errorf("Too many resource labels")
	}

	for k, val := range arg.Labels {
		if !rgx.NameMain.MatchString(k) {
			return errors.Errorf("Invalid label key: %s", k)
		}
		if !rgx.LabelVal.MatchString(val) {
			return errors.Errorf("Invalid label value: %s", k)
		}
	}

	if len(arg.Operations) > MaxFilterOperations {
		return errors.Errorf("Too many resource operations")
	}

	for i, op := range arg.Operations {
		if _, ok := enterprisev1.Notification_Spec_Filter_Resource_Operation_name[int32(op)]; !ok ||
			op == enterprisev1.Notification_Spec_Filter_Resource_OPERATION_UNSET {
			return errors.Errorf("Invalid resource operation")
		}
		if slices.Contains(arg.Operations[:i], op) {
			return errors.Errorf("Duplicate resource operation: %s", op.String())
		}
	}

	return nil
}

func isInvalidNameRune(r rune) bool {
	return r <= 32 || r >= 127
}

func validateFilterActor(arg *enterprisev1.Notification_Spec_Filter_Actor) error {
	if arg == nil {
		return errors.Errorf("Nil actor filter")
	}

	switch arg.Type.(type) {
	case *enterprisev1.Notification_Spec_Filter_Actor_UserRef:
		return validateFilterRef(arg.GetUserRef())
	case *enterprisev1.Notification_Spec_Filter_Actor_GroupRef:
		return validateFilterRef(arg.GetGroupRef())
	case *enterprisev1.Notification_Spec_Filter_Actor_SessionRef:
		return validateFilterRef(arg.GetSessionRef())
	case *enterprisev1.Notification_Spec_Filter_Actor_Cluster_:
		return nil
	default:
		return errors.Errorf("The actor type must be set")
	}
}

func validateFilterRef(arg interface {
	GetName() string
	GetUid() string
}) error {
	if arg == nil || (arg.GetName() == "" && arg.GetUid() == "") {
		return errors.Errorf("The actor reference must have a name or uid")
	}

	if len(arg.GetName()) > maxFilterStringBytes || strings.ContainsFunc(arg.GetName(), isInvalidNameRune) {
		return errors.Errorf("Invalid actor name: %s", arg.GetName())
	}

	if arg.GetUid() != "" && !govalidator.IsUUID(arg.GetUid()) {
		return errors.Errorf("Invalid actor uid: %s", arg.GetUid())
	}

	return nil
}

func validateFilterChanged(arg *enterprisev1.Notification_Spec_Filter_Changed) error {
	if arg == nil || len(arg.Paths) == 0 {
		return errors.Errorf("changed paths must be set")
	}

	if len(arg.Paths) > MaxFilterChangedPaths {
		return errors.Errorf("Too many changed paths")
	}

	for _, pth := range arg.Paths {
		if len(pth) > maxChangedPathBytes || !rgxChangedPath.MatchString(pth) {
			return errors.Errorf("Invalid changed path: %s", pth)
		}
	}

	return nil
}

func isValidServiceName(arg string) bool {
	args := strings.Split(arg, ".")
	if len(args) > 2 || strings.Contains(arg, "--") {
		return false
	}

	for _, arg := range args {
		if !rgx.NameMain.MatchString(arg) {
			return false
		}
	}

	return true
}

func IsPathPrefixMatch(a, b string) bool {
	if a == b {
		return true
	}

	return strings.HasPrefix(a, b+".") || strings.HasPrefix(b, a+".")
}

var reservedHeaders = []string{
	"content-type", "content-length", "content-encoding", "host", "user-agent", "authorization",
	"cookie", "connection", "te", "trailer", "transfer-encoding", "upgrade", "keep-alive",
}

var reservedHeaderPrefixes = []string{
	"proxy-", "webhook-", "ce-", "octelium-",
}

func IsReservedHeader(key string) bool {
	key = strings.ToLower(key)

	if slices.Contains(reservedHeaders, key) {
		return true
	}

	for _, prefix := range reservedHeaderPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}

	return false
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func ParseWebhookURL(arg string) (*url.URL, error) {
	if arg == "" {
		return nil, errors.Errorf("The webhook URL is required")
	}

	if len(arg) > maxWebhookURLBytes {
		return nil, errors.Errorf("The webhook URL is too long")
	}

	ret, err := url.Parse(arg)
	if err != nil || ret.Host == "" || ret.Hostname() == "" {
		return nil, errors.Errorf("Invalid webhook URL")
	}

	if ret.User != nil {
		return nil, errors.Errorf("The webhook URL must not contain credentials")
	}

	if ret.Fragment != "" {
		return nil, errors.Errorf("The webhook URL must not contain a fragment")
	}

	if port := ret.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return nil, errors.Errorf("Invalid webhook URL port: %s", port)
		}
	}

	switch ret.Scheme {
	case "https", "http":
	default:
		return nil, errors.Errorf("The webhook URL must use https")
	}

	return ret, nil
}

var nat64Prefix = netip.MustParsePrefix("64:ff9b::/96")

func IsPublicAddr(addr netip.Addr) bool {
	addr = addr.Unmap()

	if addr.Is6() && nat64Prefix.Contains(addr) {
		b := addr.As16()
		return IsPublicAddr(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}))
	}

	if !addr.IsValid() || addr.IsLoopback() || addr.IsPrivate() || addr.IsUnspecified() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() {
		return false
	}

	if addr.Is4() && addr == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return false
	}

	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}

	return true
}
