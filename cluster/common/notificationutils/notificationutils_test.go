// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationutils

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKinds(t *testing.T) {
	counts := map[string]int{}
	seen := map[string]bool{}
	for _, k := range GetKinds() {
		counts[k.APIVersion()]++
		assert.False(t, seen[k.Key()], k.Key())
		seen[k.Key()] = true
	}

	assert.Equal(t, map[string]int{
		"core/v1":       16,
		"enterprise/v1": 12,
		"access/v1":     9,
		"risk/v1":       5,
		"cordium/v1":    11,
	}, counts)

	for _, arg := range [][2]string{
		{"core/v1", "Service"}, {"core/v1", "Secret"}, {"enterprise/v1", "Notification"},
		{"access/v1", "Request"}, {"risk/v1", "Detection"}, {"risk/v1", "ResponseAction"}, {"cordium/v1", "Workspace"},
	} {
		k := GetKind(arg[0], arg[1])
		require.NotNil(t, k, arg)
		assert.Equal(t, arg[0], k.APIVersion())
		assert.Equal(t, arg[1], k.Kind)
	}

	for _, arg := range [][2]string{
		{"core/v1", "AccessLog"}, {"core/v2", "Service"}, {"enterprise/v1", "Service"}, {"", ""}, {"core/v1", "service"},
	} {
		assert.Nil(t, GetKind(arg[0], arg[1]), arg)
	}

	assert.Equal(t, "core/v1/Service", GetKind("core/v1", "Service").Key())
}

func TestIsSecretKind(t *testing.T) {
	for _, k := range []string{"Secret", "UserSecret"} {
		assert.True(t, IsSecretKind(k), k)
	}
	for _, k := range []string{"Service", "SecretStore", "secret", ""} {
		assert.False(t, IsSecretKind(k), k)
	}
}

func TestEventTypes(t *testing.T) {
	assert.Equal(t, "com.octelium.core.v1.Service.updated", GetEventType("core/v1", "Service", ActionUpdated))
	assert.Equal(t, "core/v1/Service/my-api-1.default", GetSubject("core/v1", "Service", "my-api-1.default"))

	types := GetEventTypes()
	assert.Len(t, types, len(GetKinds())*3+1)

	byType := map[string]*enterprisev1.NotificationEventType{}
	for _, typ := range types {
		assert.Nil(t, ValidateEventTypePattern(typ.Type), typ.Type)
		assert.Equal(t, GetEventType(typ.ApiVersion, typ.Kind, typ.Action), typ.Type)
		byType[typ.Type] = typ
	}

	for _, typ := range []string{
		"com.octelium.core.v1.Service.created",
		"com.octelium.access.v1.Request.deleted",
		"com.octelium.enterprise.v1.Notification.test",
		"com.octelium.enterprise.v1.Notification.events_dropped",
		"com.octelium.cordium.v1.UserSecret.updated",
	} {
		assert.NotNil(t, byType[typ], typ)
	}
}

func TestDetectionEventTypes(t *testing.T) {
	var actions []string
	for _, typ := range GetEventTypes() {
		if typ.ApiVersion == "risk/v1" && typ.Kind == "Detection" {
			actions = append(actions, typ.Action)
		}
	}
	assert.Equal(t, []string{ActionCreated, ActionUpdated}, actions)

	for _, arg := range []string{
		"com.octelium.risk.v1.Detection.created",
		"com.octelium.risk.v1.Detection.updated",
		"com.octelium.risk.v1.Detection.*",
		"com.octelium.risk.v1.*.deleted",
		"com.octelium.risk.v1.ResponseAction.deleted",
	} {
		assert.Nil(t, ValidateEventTypePattern(arg), arg)
	}
	for _, arg := range []string{
		"com.octelium.risk.v1.Detection.deleted",
		"com.octelium.*.*.Detection.deleted",
	} {
		assert.NotNil(t, ValidateEventTypePattern(arg), arg)
	}
}

func TestValidateEventTypePattern(t *testing.T) {
	for _, arg := range []string{
		"com.octelium.core.v1.Service.updated",
		"com.octelium.*.*.*.deleted",
		"com.octelium.access.v1.Request.*",
		"com.octelium.*.v1.Secret.*",
		"com.octelium.*.*.*.*",
		"com.octelium.enterprise.v1.Notification.test",
		"com.octelium.*.*.Notification.events_dropped",
		"com.octelium.*.*.*.events_dropped",
	} {
		assert.Nil(t, ValidateEventTypePattern(arg), arg)
	}

	for _, arg := range []string{
		"",
		"com.octelium.core.v1.Service",
		"com.octelium.core.v1.Service.updated.extra",
		"org.octelium.core.v1.Service.updated",
		"com.example.core.v1.Service.updated",
		"com.octelium.core.v1.Service.updatd",
		"com.octelium.core.v2.Service.updated",
		"com.octelium.core.v1.Unknown.updated",
		"com.octelium.core.v1.Service.test",
		"com.octelium.core.v1.*.events_dropped",
		"com.octelium.core.v1.Serv*.updated",
		"com.octelium.core.v1.Service.",
		"com.octelium.core.v1..updated",
		"com.octelium.core.v1.Service.up-dated",
		"com.octelium.core.v1.Service.updated ",
		"com.octelium.core.v1." + strings.Repeat("A", 65) + ".updated",
	} {
		assert.NotNil(t, ValidateEventTypePattern(arg), arg)
	}
}

func TestMatchEventType(t *testing.T) {
	typ := "com.octelium.core.v1.Service.updated"

	for _, pattern := range []string{
		typ,
		"com.octelium.*.*.*.updated",
		"com.octelium.core.v1.Service.*",
		"com.octelium.*.*.*.*",
		"com.octelium.core.*.Service.updated",
	} {
		assert.True(t, MatchEventType(pattern, typ), pattern)
	}

	for _, pattern := range []string{
		"com.octelium.core.v1.Service.created",
		"com.octelium.*.*.*.deleted",
		"com.octelium.core.v1.Session.*",
		"com.octelium.enterprise.*.*.*",
		"com.octelium.*.*.*",
		"com.octelium.core.v1.Service.updated.*",
		"",
	} {
		assert.False(t, MatchEventType(pattern, typ), pattern)
	}
}

func TestIsPathPrefixMatch(t *testing.T) {
	for _, arg := range [][2]string{
		{"spec", "spec"},
		{"spec", "spec.config.upstream.url"},
		{"spec.config.upstream.url", "spec"},
		{"metadata.labels", "metadata.labels"},
	} {
		assert.True(t, IsPathPrefixMatch(arg[0], arg[1]), arg)
	}

	for _, arg := range [][2]string{
		{"spec", "status"},
		{"spec.config", "spec.configs"},
		{"spec.configs", "spec.config"},
		{"metadata.label", "metadata.labels"},
		{"", "spec"},
	} {
		assert.False(t, IsPathPrefixMatch(arg[0], arg[1]), arg)
	}
}

func filterResource(arg *enterprisev1.Notification_Spec_Filter_Resource) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Resource_{
			Resource: arg,
		},
	}
}

func filterAll(of ...*enterprisev1.Notification_Spec_Filter) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_All_{
			All: &enterprisev1.Notification_Spec_Filter_All{Of: of},
		},
	}
}

func filterAny(of ...*enterprisev1.Notification_Spec_Filter) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Any_{
			Any: &enterprisev1.Notification_Spec_Filter_Any{Of: of},
		},
	}
}

func filterNot(arg *enterprisev1.Notification_Spec_Filter) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Not{
			Not: arg,
		},
	}
}

func filterEventType(types ...string) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_EventType_{
			EventType: &enterprisev1.Notification_Spec_Filter_EventType{Types: types},
		},
	}
}

func filterActor(arg *enterprisev1.Notification_Spec_Filter_Actor) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Actor_{
			Actor: arg,
		},
	}
}

func filterChanged(paths ...string) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Changed_{
			Changed: &enterprisev1.Notification_Spec_Filter_Changed{Paths: paths},
		},
	}
}

func filterCondition(arg *corev1.Condition) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Condition{
			Condition: arg,
		},
	}
}

func TestValidateFilter(t *testing.T) {
	matchAny := &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_MatchAny{MatchAny: true},
	}
	cond := &corev1.Condition{Type: &corev1.Condition_Match{Match: "true"}}

	deep := matchAny
	for range MaxFilterDepth - 1 {
		deep = filterNot(deep)
	}

	var many []*enterprisev1.Notification_Spec_Filter
	for range MaxFilterNodes - 1 {
		many = append(many, matchAny)
	}

	var conditions []*enterprisev1.Notification_Spec_Filter
	for range MaxFilterConditions {
		conditions = append(conditions, filterCondition(cond))
	}

	for _, f := range []*enterprisev1.Notification_Spec_Filter{
		matchAny,
		deep,
		filterAny(many...),
		filterAll(conditions...),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service", Name: "my-api-1.default",
			Operations: []enterprisev1.Notification_Spec_Filter_Resource_Operation{
				enterprisev1.Notification_Spec_Filter_Resource_UPDATE,
			},
		}),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service", Namespace: "prod",
			Uid:    "2f9e4c1a-7b3d-4e5f-8a9b-0c1d2e3f4a5b",
			Labels: map[string]string{"tier": "critical"},
		}),
		filterAll(
			filterResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "Service"}),
			filterChanged("spec", "metadata.labels"),
			filterNot(filterActor(&enterprisev1.Notification_Spec_Filter_Actor{
				Type: &enterprisev1.Notification_Spec_Filter_Actor_Cluster_{
					Cluster: &enterprisev1.Notification_Spec_Filter_Actor_Cluster{},
				},
			})),
		),
		filterAll(
			filterEventType("com.octelium.*.*.*.deleted"),
			filterNot(filterResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "Session"})),
		),
		filterActor(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_UserRef{UserRef: &metav1.ObjectReference{Name: "alice"}},
		}),
		filterActor(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_GroupRef{GroupRef: &metav1.ObjectReference{Uid: "2f9e4c1a-7b3d-4e5f-8a9b-0c1d2e3f4a5b"}},
		}),
	} {
		assert.Nil(t, ValidateFilter(f), "%+v", f)
	}

	for _, f := range []*enterprisev1.Notification_Spec_Filter{
		nil,
		{},
		{Type: &enterprisev1.Notification_Spec_Filter_MatchAny{MatchAny: false}},
		filterNot(deep),
		filterAny(append(many, matchAny)...),
		filterAll(append(conditions, filterCondition(cond))...),
		filterAll(),
		filterAny(),
		filterNot(nil),
		filterAll(matchAny, nil),
		filterCondition(nil),
		filterEventType(),
		filterEventType("com.octelium.core.v1.Service.updatd"),
		filterChanged(),
		filterChanged("Spec"),
		filterChanged("spec..config"),
		filterChanged("spec.config-upstream"),
		filterResource(nil),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1"}),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "Unknown"}),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "Service", Name: "my api"}),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "Service", Uid: "abc"}),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "User", Namespace: "prod"}),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "Service", Namespace: "Prod!"}),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "Service", Labels: map[string]string{"Bad Key": "v"}}),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service",
			Operations: []enterprisev1.Notification_Spec_Filter_Resource_Operation{
				enterprisev1.Notification_Spec_Filter_Resource_OPERATION_UNSET,
			},
		}),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service",
			Operations: []enterprisev1.Notification_Spec_Filter_Resource_Operation{
				enterprisev1.Notification_Spec_Filter_Resource_UPDATE,
				enterprisev1.Notification_Spec_Filter_Resource_UPDATE,
			},
		}),
		filterResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service",
			Operations: []enterprisev1.Notification_Spec_Filter_Resource_Operation{100},
		}),
		filterActor(nil),
		filterActor(&enterprisev1.Notification_Spec_Filter_Actor{}),
		filterActor(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_UserRef{UserRef: &metav1.ObjectReference{}},
		}),
		filterActor(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_SessionRef{SessionRef: &metav1.ObjectReference{Uid: "abc"}},
		}),
	} {
		assert.NotNil(t, ValidateFilter(f), "%+v", f)
	}
}

func TestIsReservedHeader(t *testing.T) {
	for _, key := range []string{
		"content-type", "Content-Type", "HOST", "authorization", "Cookie", "transfer-encoding",
		"proxy-authorization", "Webhook-Signature", "ce-id", "Octelium-Foo", "keep-alive",
	} {
		assert.True(t, IsReservedHeader(key), key)
	}

	for _, key := range []string{
		"X-Custom", "x-api-key", "accept", "x-webhook-foo", "proxy",
	} {
		assert.False(t, IsReservedHeader(key), key)
	}
}

func TestParseWebhookURL(t *testing.T) {
	for _, arg := range []string{
		"https://example.com", "https://example.com:8443/hook?a=b", "http://10.0.0.1/hook", "https://[2606:4700:4700::1111]/hook",
		"https://hooks.example.com/services/T000/B000/a%2Fb",
	} {
		res, err := ParseWebhookURL(arg)
		assert.Nil(t, err, arg)
		assert.Equal(t, arg, res.String())
	}

	for _, arg := range []string{
		"", "/hook", "example.com/hook", "ftp://example.com/token", "https:///token", "https://user:token@example.com",
		"https://example.com/#token", "https://example.com:0/token", "https://example.com:99999/token",
		"https://example.com:x/token", "https://example.com/token\n", " https://example.com/token",
		"https://example.com/token" + strings.Repeat("a", maxWebhookURLBytes),
	} {
		_, err := ParseWebhookURL(arg)
		assert.NotNil(t, err, arg)
		assert.NotContains(t, err.Error(), "token", arg)
	}
}

func TestIsPublicAddr(t *testing.T) {
	for _, arg := range []string{
		"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:4700:4700::1111", "::ffff:1.1.1.1", "64:ff9b::808:808",
	} {
		assert.True(t, IsPublicAddr(netip.MustParseAddr(arg)), arg)
	}

	for _, arg := range []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1",
		"0.0.0.0", "0.1.2.3", "224.0.0.1", "255.255.255.255", "240.0.0.1", "198.18.0.1", "192.0.0.8",
		"::1", "::", "fc00::1", "fd12::1", "fe80::1", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "64:ff9b::a00:1", "64:ff9b:1::1",
		"2001:db8::1",
	} {
		assert.False(t, IsPublicAddr(netip.MustParseAddr(arg)), arg)
	}
}

func TestValidateFilterServiceName(t *testing.T) {
	for _, arg := range []*enterprisev1.Notification_Spec_Filter_Resource{
		{ApiVersion: "core/v1", Kind: "Service", Name: "my-api-1"},
		{ApiVersion: "core/v1", Kind: "Service", Name: "my-api-1.default"},
		{ApiVersion: "core/v1", Kind: "Service", Name: "my-api-1", Namespace: "prod"},
		{ApiVersion: "core/v1", Kind: "Service", Name: "my-api-1.prod", Namespace: "prod"},
		{ApiVersion: "core/v1", Kind: "User", Name: "alice"},
	} {
		assert.Nil(t, ValidateFilter(filterResource(arg)), "%+v", arg)
	}

	for _, arg := range []*enterprisev1.Notification_Spec_Filter_Resource{
		{ApiVersion: "core/v1", Kind: "Service", Name: "my-api-1.test.prod"},
		{ApiVersion: "core/v1", Kind: "Service", Name: "my-api-1.default", Namespace: "prod"},
		{ApiVersion: "core/v1", Kind: "Service", Name: "My-Api"},
		{ApiVersion: "core/v1", Kind: "Service", Name: "my-api-1."},
		{ApiVersion: "core/v1", Kind: "Service", Name: ".default"},
		{ApiVersion: "core/v1", Kind: "Service", Name: "my--api"},
	} {
		assert.NotNil(t, ValidateFilter(filterResource(arg)), "%+v", arg)
	}
}

func TestValidateFilterSystemEventTypes(t *testing.T) {
	for _, arg := range []string{
		"com.octelium.enterprise.v1.Notification.*",
		"com.octelium.*.*.*.*",
		"com.octelium.enterprise.v1.Notification.updated",
	} {
		assert.Nil(t, ValidateFilter(filterEventType(arg)), arg)
	}

	for _, arg := range []string{
		"com.octelium.enterprise.v1.Notification.test",
		"com.octelium.enterprise.v1.Notification.events_dropped",
		"com.octelium.*.*.*.events_dropped",
		"com.octelium.*.*.Notification.test",
	} {
		assert.Nil(t, ValidateEventTypePattern(arg), arg)
		assert.NotNil(t, ValidateFilter(filterEventType(arg)), arg)
		assert.NotNil(t, ValidateFilter(filterEventType("com.octelium.core.v1.Service.updated", arg)), arg)
	}
}
