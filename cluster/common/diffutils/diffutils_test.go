// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package diffutils

import (
	"fmt"
	"testing"

	"github.com/octelium/octelium/apis/main/cordiumv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

func newTestMetadata(name string) *metav1.Metadata {
	return &metav1.Metadata{
		Uid:             vutils.UUIDv4(),
		Name:            name,
		ResourceVersion: vutils.UUIDv7(),
		CreatedAt:       pbutils.Now(),
	}
}

func newTestService(labels map[string]string) *corev1.Service {
	md := newTestMetadata("svc.default")
	md.Labels = labels

	return &corev1.Service{
		ApiVersion: "core/v1",
		Kind:       "Service",
		Metadata:   md,
		Spec: &corev1.Service_Spec{
			Port: 8080,
			Config: &corev1.Service_Spec_Config{
				Upstream: &corev1.Service_Spec_Config_Upstream{
					Type: &corev1.Service_Spec_Config_Upstream_Url{
						Url: "https://example.com",
					},
				},
			},
		},
		Status: &corev1.Service_Status{},
	}
}

func newUpdated[T proto.Message](obj T, fn func(obj T)) T {
	ret := proto.CloneOf(obj)
	fn(ret)

	return ret
}

func TestGetChangedPaths(t *testing.T) {
	svc := newTestService(map[string]string{"a": "b"})

	for _, tc := range []struct {
		name string
		fn   func(svc *corev1.Service)
		want []string
	}{
		{
			name: "no change",
			fn:   func(svc *corev1.Service) {},
		},
		{
			name: "excluded metadata",
			fn: func(svc *corev1.Service) {
				svc.Metadata.ActorRef = &metav1.ObjectReference{Uid: "x"}
				svc.Metadata.ActorOperation = "op"
				svc.Metadata.UpdatedAt = pbutils.Now()
				svc.Metadata.LastResourceVersion = svc.Metadata.ResourceVersion
				svc.Metadata.ResourceVersion = vutils.UUIDv7()
			},
		},
		{
			name: "scalar",
			fn: func(svc *corev1.Service) {
				svc.Spec.IsTLS = true
			},
			want: []string{"spec.isTLS"},
		},
		{
			name: "oneof switch",
			fn: func(svc *corev1.Service) {
				svc.Spec.Config.Upstream.Type = &corev1.Service_Spec_Config_Upstream_Loadbalance_{
					Loadbalance: &corev1.Service_Spec_Config_Upstream_Loadbalance{},
				}
			},
			want: []string{"spec.config.upstream.url", "spec.config.upstream.loadbalance"},
		},
		{
			name: "oneof value",
			fn: func(svc *corev1.Service) {
				svc.Spec.Config.Upstream.Type = &corev1.Service_Spec_Config_Upstream_Url{
					Url: "https://example.org",
				}
			},
			want: []string{"spec.config.upstream.url"},
		},
		{
			name: "map",
			fn: func(svc *corev1.Service) {
				svc.Metadata.Labels["c"] = "d"
			},
			want: []string{"metadata.labels"},
		},
		{
			name: "message set",
			fn: func(svc *corev1.Service) {
				svc.Spec.Authorization = &corev1.Service_Spec_Authorization{
					InlinePolicies: []*corev1.InlinePolicy{{Name: "p1"}},
				}
			},
			want: []string{"spec.authorization.inlinePolicies"},
		},
		{
			name: "well-known type",
			fn: func(svc *corev1.Service) {
				svc.Metadata.CreatedAt = pbutils.Timestamp(svc.Metadata.CreatedAt.AsTime().Add(1))
			},
			want: []string{"metadata.createdAt"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svcNew := newUpdated(svc, tc.fn)
			if tc.want == nil {
				assert.Empty(t, GetChangedPaths(svc, svcNew))
			} else {
				assert.Equal(t, tc.want, GetChangedPaths(svc, svcNew))
			}
		})
	}

	withPolicies := newUpdated(svc, func(svc *corev1.Service) {
		svc.Spec.Authorization = &corev1.Service_Spec_Authorization{
			InlinePolicies: []*corev1.InlinePolicy{{Name: "p1"}},
		}
	})

	assert.Equal(t, []string{"spec.authorization.inlinePolicies"},
		GetChangedPaths(withPolicies, newUpdated(withPolicies, func(svc *corev1.Service) {
			svc.Spec.Authorization.InlinePolicies[0].Name = "p2"
		})))
}

func TestGetChangedPathsInvalid(t *testing.T) {
	svc := newTestService(nil)

	var nilSvc *corev1.Service
	var nilPolicy *corev1.Policy

	assert.Nil(t, GetChangedPaths(nil, svc))
	assert.Nil(t, GetChangedPaths(svc, nil))
	assert.Nil(t, GetChangedPaths(nilSvc, svc))
	assert.Nil(t, GetChangedPaths(svc, nilSvc))
	assert.Nil(t, GetChangedPaths(nilPolicy, svc))
	assert.Nil(t, GetChangedPaths(&corev1.Policy{Metadata: svc.Metadata}, svc))
}

func TestGetChangedPathsPresence(t *testing.T) {
	svc := newTestService(nil)
	svc.Spec.Config = nil

	withConfig := newUpdated(svc, func(svc *corev1.Service) {
		svc.Spec.Config = &corev1.Service_Spec_Config{
			Upstream: &corev1.Service_Spec_Config_Upstream{
				Type: &corev1.Service_Spec_Config_Upstream_Url{Url: "https://example.com"},
			},
		}
		svc.Metadata.ActorRef = &metav1.ObjectReference{Uid: "x", Name: "sess"}
	})

	assert.Equal(t, []string{"spec.config.upstream.url"}, GetChangedPaths(svc, withConfig))
	assert.Equal(t, []string{"spec.config.upstream.url"}, GetChangedPaths(withConfig, svc))

	assert.Equal(t, []string{"spec.config"}, GetChangedPaths(svc, newUpdated(svc, func(svc *corev1.Service) {
		svc.Spec.Config = &corev1.Service_Spec_Config{}
	})))
}

func TestGetChangedPathsAuthorization(t *testing.T) {
	usr := &corev1.User{
		ApiVersion: "core/v1",
		Kind:       "User",
		Metadata:   newTestMetadata("usr"),
		Spec: &corev1.User_Spec{
			Type:   corev1.User_Spec_HUMAN,
			Groups: []string{"dev"},
			Info:   &corev1.User_Spec_Info{FirstName: "Usr"},
		},
		Status: &corev1.User_Status{},
	}

	assert.Equal(t, []string{"spec.groups"}, GetChangedPaths(usr, newUpdated(usr, func(usr *corev1.User) {
		usr.Spec.Groups = append(usr.Spec.Groups, "admins")
	})))
	assert.Equal(t, []string{"spec.groups"}, GetChangedPaths(usr, newUpdated(usr, func(usr *corev1.User) {
		usr.Spec.Groups = nil
	})))
	assert.Equal(t, []string{"spec.authorization.policies"}, GetChangedPaths(usr, newUpdated(usr, func(usr *corev1.User) {
		usr.Spec.Authorization = &corev1.User_Spec_Authorization{Policies: []string{"allow-all"}}
	})))
	assert.Equal(t, []string{"spec.info.firstName", "spec.isDisabled"},
		GetChangedPaths(usr, newUpdated(usr, func(usr *corev1.User) {
			usr.Spec.Info.FirstName = "Usr 2"
			usr.Spec.IsDisabled = true
		})))

	plcy := &corev1.Policy{
		ApiVersion: "core/v1",
		Kind:       "Policy",
		Metadata:   newTestMetadata("plcy"),
		Spec: &corev1.Policy_Spec{
			Rules: []*corev1.Policy_Spec_Rule{
				{
					Effect: corev1.Policy_Spec_Rule_DENY,
					Condition: &corev1.Condition{
						Type: &corev1.Condition_Match{Match: `ctx.user.spec.type == "WORKLOAD"`},
					},
				},
			},
			Attrs: &structpb.Struct{Fields: map[string]*structpb.Value{"key": structpb.NewStringValue("value")}},
		},
		Status: &corev1.Policy_Status{},
	}

	assert.Equal(t, []string{"spec.rules"}, GetChangedPaths(plcy, newUpdated(plcy, func(plcy *corev1.Policy) {
		plcy.Spec.Rules[0].Effect = corev1.Policy_Spec_Rule_ALLOW
	})))
	assert.Equal(t, []string{"spec.attrs"}, GetChangedPaths(plcy, newUpdated(plcy, func(plcy *corev1.Policy) {
		plcy.Spec.Attrs.Fields["secretKey"] = structpb.NewStringValue("secret-value")
	})))
	assert.Equal(t, []string{"metadata.description"}, GetChangedPaths(plcy, newUpdated(plcy, func(plcy *corev1.Policy) {
		plcy.Metadata.Description = "new description"
	})))
}

func TestGetChangedPathsSecret(t *testing.T) {
	coreSecret := &corev1.Secret{
		ApiVersion: "core/v1",
		Kind:       "Secret",
		Metadata:   newTestMetadata("sec"),
		Spec:       &corev1.Secret_Spec{},
		Data:       &corev1.Secret_Data{Type: &corev1.Secret_Data_Value{Value: "top-secret"}},
	}

	assert.Equal(t, []string{"data"}, GetChangedPaths(coreSecret, newUpdated(coreSecret, func(sec *corev1.Secret) {
		sec.Data.Type = &corev1.Secret_Data_ValueBytes{ValueBytes: []byte("other")}
	})))
	assert.Equal(t, []string{"data"}, GetChangedPaths(coreSecret, newUpdated(coreSecret, func(sec *corev1.Secret) {
		sec.Status = &corev1.Secret_Status{}
	})))
	assert.Equal(t, []string{"metadata.labels", "spec"},
		GetChangedPaths(coreSecret, newUpdated(coreSecret, func(sec *corev1.Secret) {
			sec.Metadata.Labels = map[string]string{"a": "b"}
			sec.Spec.Data = &corev1.Secret_Spec_Data{Type: &corev1.Secret_Spec_Data_Value{Value: "v"}}
		})))

	entSecret := &enterprisev1.Secret{
		ApiVersion: "enterprise/v1",
		Kind:       "Secret",
		Metadata:   newTestMetadata("sec"),
		Spec: &enterprisev1.Secret_Spec{
			Data: &enterprisev1.Secret_Spec_Data{
				Type: &enterprisev1.Secret_Spec_Data_Value{Value: "top-secret"},
			},
		},
	}

	assert.Equal(t, []string{"spec"}, GetChangedPaths(entSecret, newUpdated(entSecret, func(sec *enterprisev1.Secret) {
		sec.Spec.Data.Type = &enterprisev1.Secret_Spec_Data_ValueBytes{ValueBytes: []byte("other")}
	})))

	userSecret := &cordiumv1.UserSecret{
		ApiVersion: "cordium/v1",
		Kind:       "UserSecret",
		Metadata:   newTestMetadata("sec"),
		Spec:       &cordiumv1.UserSecret_Spec{},
		Data:       &cordiumv1.UserSecret_Data{Type: &cordiumv1.UserSecret_Data_Value{Value: "top-secret"}},
	}

	assert.Equal(t, []string{"data"}, GetChangedPaths(userSecret, newUpdated(userSecret, func(sec *cordiumv1.UserSecret) {
		sec.Data.Type = &cordiumv1.UserSecret_Data_Value{Value: "other"}
	})))
}

func TestGetSecretChangedPaths(t *testing.T) {
	assert.Equal(t, []string{"data"}, getSecretChangedPaths(nil))
	assert.Equal(t, []string{"metadata.labels", "spec"},
		getSecretChangedPaths([]string{"metadata.labels", "spec.data.value", "spec.other"}))
	assert.Equal(t, []string{"data"}, getSecretChangedPaths([]string{"data.value"}))
	assert.Equal(t, []string{"data"}, getSecretChangedPaths([]string{"status.x"}))
}

func TestCollapseChangedPaths(t *testing.T) {
	var paths []string
	for i := range 120 {
		paths = append(paths, fmt.Sprintf("spec.f%d", i))
	}
	paths = append(paths, "metadata.labels", "status.x")

	assert.Equal(t, []string{"spec", "metadata", "status"}, CollapseChangedPaths(paths))
	assert.Nil(t, CollapseChangedPaths(nil))
}

func TestCollapseChangedPathsDepth(t *testing.T) {
	short := []string{"spec.a.b", "metadata.labels"}
	assert.Equal(t, short, CollapseChangedPaths(short))

	var paths []string
	for i := range 60 {
		paths = append(paths, fmt.Sprintf("spec.config.f%d.x", i), fmt.Sprintf("spec.config.f%d.y", i))
	}
	for i := range 30 {
		paths = append(paths, fmt.Sprintf("spec.other.f%d", i))
	}
	paths = append(paths, "metadata.labels")

	ret := CollapseChangedPaths(paths)
	assert.Len(t, ret, 91)
	assert.Contains(t, ret, "spec.config.f0")
	assert.Contains(t, ret, "spec.other.f0")
	assert.Contains(t, ret, "metadata.labels")

	paths = append(paths, "spec.other.f30")
	for i := range 10 {
		paths = append(paths, fmt.Sprintf("status.f%d", i))
	}
	assert.Equal(t, []string{"spec.config", "spec.other", "metadata.labels", "status.f0", "status.f1", "status.f2",
		"status.f3", "status.f4", "status.f5", "status.f6", "status.f7", "status.f8", "status.f9"}, CollapseChangedPaths(paths))

	paths = nil
	for i := range 200 {
		paths = append(paths, fmt.Sprintf("spec.f%d", i))
	}
	assert.Equal(t, []string{"spec"}, CollapseChangedPaths(paths))
}
