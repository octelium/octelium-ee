// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"fmt"
	"testing"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
)

func TestGetChangedPaths(t *testing.T) {
	kind := notificationutils.GetKind("core/v1", "Service")
	svc := newTestService("svc.default", map[string]string{"a": "b"})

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
				svc.Metadata.CreatedAt = pbutils.Now()
			},
			want: []string{"metadata.createdAt"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svcNew := newUpdatedService(svc, tc.fn)
			if tc.want == nil {
				assert.Empty(t, getChangedPaths(kind, svc, svcNew))
			} else {
				assert.Equal(t, tc.want, getChangedPaths(kind, svc, svcNew))
			}
		})
	}

	withPolicies := newUpdatedService(svc, func(svc *corev1.Service) {
		svc.Spec.Authorization = &corev1.Service_Spec_Authorization{
			InlinePolicies: []*corev1.InlinePolicy{{Name: "p1"}},
		}
	})

	assert.Equal(t, []string{"spec.authorization.inlinePolicies"},
		getChangedPaths(kind, withPolicies, newUpdatedService(withPolicies, func(svc *corev1.Service) {
			svc.Spec.Authorization.InlinePolicies[0].Name = "p2"
		})))

	assert.Nil(t, getChangedPaths(kind, nil, svc))
}

func TestCollapseChangedPaths(t *testing.T) {
	var paths []string
	for i := range 120 {
		paths = append(paths, fmt.Sprintf("spec.f%d", i))
	}
	paths = append(paths, "metadata.labels", "status.x")

	assert.Equal(t, []string{"spec", "metadata", "status"}, collapseChangedPaths(paths))
}

func TestGetSecretChangedPaths(t *testing.T) {
	assert.Equal(t, []string{"data"}, getSecretChangedPaths(nil))
	assert.Equal(t, []string{"metadata.labels", "spec"},
		getSecretChangedPaths([]string{"metadata.labels", "spec.data.value", "spec.other"}))
	assert.Equal(t, []string{"data"}, getSecretChangedPaths([]string{"data.value"}))
	assert.Equal(t, []string{"data"}, getSecretChangedPaths([]string{"status.x"}))
}

func TestGetChangedPathsPresence(t *testing.T) {
	kind := notificationutils.GetKind("core/v1", "Service")
	svc := newTestService("svc.default", nil)
	svc.Spec.Config = nil

	withConfig := newUpdatedService(svc, func(svc *corev1.Service) {
		svc.Spec.Config = &corev1.Service_Spec_Config{
			Upstream: &corev1.Service_Spec_Config_Upstream{
				Type: &corev1.Service_Spec_Config_Upstream_Url{Url: "https://example.com"},
			},
		}
		svc.Metadata.ActorRef = &metav1.ObjectReference{Uid: "x", Name: "sess"}
	})

	assert.Equal(t, []string{"spec.config.upstream.url"}, getChangedPaths(kind, svc, withConfig))
	assert.Equal(t, []string{"spec.config.upstream.url"}, getChangedPaths(kind, withConfig, svc))

	assert.Equal(t, []string{"spec.config"}, getChangedPaths(kind, svc, newUpdatedService(svc, func(svc *corev1.Service) {
		svc.Spec.Config = &corev1.Service_Spec_Config{}
	})))
}

func TestCollapseChangedPathsDepth(t *testing.T) {
	short := []string{"spec.a.b", "metadata.labels"}
	assert.Equal(t, short, collapseChangedPaths(short))

	var paths []string
	for i := range 60 {
		paths = append(paths, fmt.Sprintf("spec.config.f%d.x", i), fmt.Sprintf("spec.config.f%d.y", i))
	}
	for i := range 30 {
		paths = append(paths, fmt.Sprintf("spec.other.f%d", i))
	}
	paths = append(paths, "metadata.labels")

	ret := collapseChangedPaths(paths)
	assert.Len(t, ret, 91)
	assert.Contains(t, ret, "spec.config.f0")
	assert.Contains(t, ret, "spec.other.f0")
	assert.Contains(t, ret, "metadata.labels")

	paths = append(paths, "spec.other.f30")
	for i := range 10 {
		paths = append(paths, fmt.Sprintf("status.f%d", i))
	}
	assert.Equal(t, []string{"spec.config", "spec.other", "metadata.labels", "status.f0", "status.f1", "status.f2",
		"status.f3", "status.f4", "status.f5", "status.f6", "status.f7", "status.f8", "status.f9"}, collapseChangedPaths(paths))

	paths = nil
	for i := range 200 {
		paths = append(paths, fmt.Sprintf("spec.f%d", i))
	}
	assert.Equal(t, []string{"spec"}, collapseChangedPaths(paths))
}
