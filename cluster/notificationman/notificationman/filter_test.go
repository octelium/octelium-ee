// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"testing"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func fMatchAny() *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_MatchAny{MatchAny: true},
	}
}

func fAll(of ...*enterprisev1.Notification_Spec_Filter) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_All_{
			All: &enterprisev1.Notification_Spec_Filter_All{Of: of},
		},
	}
}

func fAny(of ...*enterprisev1.Notification_Spec_Filter) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Any_{
			Any: &enterprisev1.Notification_Spec_Filter_Any{Of: of},
		},
	}
}

func fNot(f *enterprisev1.Notification_Spec_Filter) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Not{Not: f},
	}
}

func fEventType(types ...string) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_EventType_{
			EventType: &enterprisev1.Notification_Spec_Filter_EventType{Types: types},
		},
	}
}

func fResource(arg *enterprisev1.Notification_Spec_Filter_Resource) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Resource_{Resource: arg},
	}
}

func fActor(arg *enterprisev1.Notification_Spec_Filter_Actor) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Actor_{Actor: arg},
	}
}

func fChanged(paths ...string) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Changed_{
			Changed: &enterprisev1.Notification_Spec_Filter_Changed{Paths: paths},
		},
	}
}

func fCondition(cond *corev1.Condition) *enterprisev1.Notification_Spec_Filter {
	return &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Condition{Condition: cond},
	}
}

func fActorCluster() *enterprisev1.Notification_Spec_Filter {
	return fActor(&enterprisev1.Notification_Spec_Filter_Actor{
		Type: &enterprisev1.Notification_Spec_Filter_Actor_Cluster_{
			Cluster: &enterprisev1.Notification_Spec_Filter_Actor_Cluster{},
		},
	})
}

func TestFilterKinds(t *testing.T) {
	svcKey := notificationutils.GetKind("core/v1", "Service").Key()
	sessKey := notificationutils.GetKind("core/v1", "Session").Key()

	keys := func(m map[string]struct{}) []string {
		var ret []string
		for k := range m {
			ret = append(ret, k)
		}
		return ret
	}

	svcFilter := fResource(&enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "Service"})

	assert.Equal(t, []string{svcKey}, keys(getFilterKinds(svcFilter)))
	assert.Nil(t, getFilterKinds(fMatchAny()))
	assert.Nil(t, getFilterKinds(fActorCluster()))
	assert.Nil(t, getFilterKinds(fChanged("spec")))
	assert.Nil(t, getFilterKinds(fNot(svcFilter)))
	assert.Nil(t, getFilterKinds(fCondition(&corev1.Condition{})))
	assert.Empty(t, getFilterKinds(nil))

	assert.Equal(t, []string{svcKey}, keys(getFilterKinds(fAll(svcFilter, fChanged("spec")))))
	assert.Equal(t, []string{svcKey}, keys(getFilterKinds(fAll(fMatchAny(), svcFilter))))
	assert.Empty(t, getFilterKinds(fAll(svcFilter, fEventType("com.octelium.core.v1.Session.*"))))
	assert.Nil(t, getFilterKinds(fAll(fMatchAny(), fChanged("spec"))))

	assert.ElementsMatch(t, []string{svcKey, sessKey},
		keys(getFilterKinds(fAny(svcFilter, fEventType("com.octelium.core.v1.Session.created")))))
	assert.Nil(t, getFilterKinds(fAny(svcFilter, fMatchAny())))

	assert.Len(t, getFilterKinds(fEventType("com.octelium.*.*.*.deleted")), len(notificationutils.GetKinds()))
	assert.Len(t, getFilterKinds(fEventType("com.octelium.core.v1.*.deleted")), 16)
	assert.ElementsMatch(t, []string{
		"core/v1/Secret", "enterprise/v1/Secret", "access/v1/Secret", "cordium/v1/Secret",
	}, keys(getFilterKinds(fEventType("com.octelium.*.v1.Secret.*"))))
	assert.Empty(t, getFilterKinds(fEventType("com.octelium.enterprise.v1.Notification.test")))
}

func TestFilterMatch(t *testing.T) {
	tst := newTestServer(t)

	usrUID := uuid.NewString()
	sessUID := uuid.NewString()

	tst.coreC.sessions[sessUID] = &corev1.Session{
		Metadata: &metav1.Metadata{Uid: sessUID, Name: "sess"},
		Status: &corev1.Session_Status{
			UserRef: &metav1.ObjectReference{Uid: usrUID, Name: "alice"},
		},
	}
	tst.coreC.users[usrUID] = &corev1.User{
		Metadata: &metav1.Metadata{Uid: usrUID, Name: "alice"},
		Spec:     &corev1.User_Spec{Groups: []string{"ops"}},
	}

	svcKind := notificationutils.GetKind("core/v1", "Service")

	svc := newTestService("my-api-1.default", map[string]string{"tier": "critical"})
	svc.Status.NamespaceRef = &metav1.ObjectReference{Name: "default"}

	svcUpdated := newUpdatedService(svc, func(svc *corev1.Service) {
		svc.Spec.Port = 9999
		svc.Metadata.ActorRef = &metav1.ObjectReference{Uid: sessUID, Name: "sess"}
		delete(svc.Metadata.Labels, "tier")
	})

	otherSvc := newTestService("my-api-2.default", nil)

	newEvent := func(ev *resourceEvent, err error) *resourceEvent {
		require.Nil(t, err)
		return ev
	}

	created := newEvent(tst.srv.newResourceEvent(tst.ctx, svcKind, newCreateEvent(svc)))
	updated := newEvent(tst.srv.newResourceEvent(tst.ctx, svcKind, newUpdateEvent(svcUpdated, svc)))
	deleted := newEvent(tst.srv.newResourceEvent(tst.ctx, svcKind, newDeleteEvent(svc)))
	otherUpdated := newEvent(tst.srv.newResourceEvent(tst.ctx, svcKind,
		newUpdateEvent(newUpdatedService(otherSvc, func(svc *corev1.Service) { svc.Spec.Port = 1 }), otherSvc)))

	myAPI1Updates := fResource(&enterprisev1.Notification_Spec_Filter_Resource{
		ApiVersion: "core/v1",
		Kind:       "Service",
		Name:       "my-api-1.default",
		Operations: []enterprisev1.Notification_Spec_Filter_Resource_Operation{
			enterprisev1.Notification_Spec_Filter_Resource_UPDATE,
		},
	})

	match := func(f *enterprisev1.Notification_Spec_Filter, ev *resourceEvent) bool {
		ret, err := tst.srv.evalFilter(tst.ctx, f, &filterInput{event: ev})
		require.Nil(t, err)
		return ret
	}

	for _, tc := range []struct {
		name   string
		filter *enterprisev1.Notification_Spec_Filter
		event  *resourceEvent
		want   bool
	}{
		{"matchAny", fMatchAny(), created, true},
		{"matchAny false", &enterprisev1.Notification_Spec_Filter{
			Type: &enterprisev1.Notification_Spec_Filter_MatchAny{},
		}, created, false},
		{"unset", &enterprisev1.Notification_Spec_Filter{}, created, false},

		{"my-api-1 updated", myAPI1Updates, updated, true},
		{"my-api-1 created", myAPI1Updates, created, false},
		{"my-api-1 deleted", myAPI1Updates, deleted, false},
		{"my-api-2 updated", myAPI1Updates, otherUpdated, false},

		{"resource kind mismatch", fResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "User",
		}), created, false},
		{"resource uid", fResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service", Uid: svc.Metadata.Uid,
		}), deleted, true},
		{"resource uid mismatch", fResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service", Uid: uuid.NewString(),
		}), deleted, false},
		{"resource namespace", fResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service", Namespace: "default",
		}), created, true},
		{"resource namespace mismatch", fResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service", Namespace: "prod",
		}), created, false},
		{"resource labels", fResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service", Labels: map[string]string{"tier": "critical"},
		}), created, true},
		{"resource labels removed on update", fResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service", Labels: map[string]string{"tier": "critical"},
		}), updated, true},
		{"resource labels mismatch", fResource(&enterprisev1.Notification_Spec_Filter_Resource{
			ApiVersion: "core/v1", Kind: "Service", Labels: map[string]string{"tier": "low"},
		}), created, false},

		{"eventType", fEventType("com.octelium.core.v1.Service.created"), created, true},
		{"eventType wildcard", fEventType("com.octelium.*.*.*.deleted"), deleted, true},
		{"eventType wildcard mismatch", fEventType("com.octelium.*.*.*.deleted"), created, false},
		{"eventType kind wildcard", fEventType("com.octelium.core.v1.Service.*"), updated, true},

		{"all", fAll(myAPI1Updates, fChanged("spec")), updated, true},
		{"all short", fAll(myAPI1Updates, fChanged("status")), updated, false},
		{"all empty", fAll(), updated, false},
		{"any", fAny(fChanged("status"), fEventType("com.octelium.core.v1.Service.updated")), updated, true},
		{"any none", fAny(fChanged("status"), fEventType("com.octelium.core.v1.Service.created")), updated, false},
		{"any empty", fAny(), updated, false},
		{"not", fNot(fEventType("com.octelium.core.v1.Service.created")), updated, true},
		{"not matched", fNot(fEventType("com.octelium.core.v1.Service.updated")), updated, false},
		{"not empty", fNot(nil), updated, false},

		{"changed prefix", fChanged("spec"), updated, true},
		{"changed exact", fChanged("spec.port"), updated, true},
		{"changed longer", fChanged("spec.port.x"), updated, true},
		{"changed mismatch", fChanged("spec.portx"), updated, false},
		{"changed on create", fChanged("spec"), created, false},

		{"actor cluster", fActorCluster(), created, true},
		{"actor cluster on user change", fActorCluster(), updated, false},
		{"not actor cluster", fNot(fActorCluster()), updated, true},
		{"actor user", fActor(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_UserRef{
				UserRef: &metav1.ObjectReference{Uid: usrUID, Name: "alice"},
			},
		}), updated, true},
		{"actor user mismatch", fActor(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_UserRef{
				UserRef: &metav1.ObjectReference{Uid: uuid.NewString()},
			},
		}), updated, false},
		{"actor user without actor", fActor(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_UserRef{
				UserRef: &metav1.ObjectReference{Uid: usrUID},
			},
		}), created, false},
		{"actor session", fActor(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_SessionRef{
				SessionRef: &metav1.ObjectReference{Uid: sessUID},
			},
		}), updated, true},
		{"actor group", fActor(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_GroupRef{
				GroupRef: &metav1.ObjectReference{Name: "ops"},
			},
		}), updated, true},
		{"actor group mismatch", fActor(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_GroupRef{
				GroupRef: &metav1.ObjectReference{Name: "dev"},
			},
		}), updated, false},

		{"condition", fCondition(&corev1.Condition{
			Type: &corev1.Condition_Match{
				Match: `ctx.event.data.object.metadata.labels["tier"] == "critical"`,
			},
		}), created, true},
		{"condition false", fCondition(&corev1.Condition{
			Type: &corev1.Condition_Match{
				Match: `ctx.event.type == "com.octelium.core.v1.Service.deleted"`,
			},
		}), created, false},
		{"condition missing field", fCondition(&corev1.Condition{
			Type: &corev1.Condition_Match{
				Match: `ctx.event.data.object.metadata.labels["tier"] == "critical"`,
			},
		}), otherUpdated, false},

		{"motivating case", fAll(
			fResource(&enterprisev1.Notification_Spec_Filter_Resource{
				ApiVersion: "core/v1", Kind: "Service", Namespace: "default",
				Operations: []enterprisev1.Notification_Spec_Filter_Resource_Operation{
					enterprisev1.Notification_Spec_Filter_Resource_UPDATE,
				},
			}),
			fChanged("spec"),
			fNot(fActorCluster()),
		), updated, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, match(tc.filter, tc.event))
		})
	}

	t.Run("group cache", func(t *testing.T) {
		f := fActor(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_GroupRef{
				GroupRef: &metav1.ObjectReference{Name: "ops"},
			},
		})

		assert.True(t, match(f, updated))

		tst.coreC.mu.Lock()
		tst.coreC.users[usrUID] = proto.CloneOf(tst.coreC.users[usrUID])
		tst.coreC.users[usrUID].Spec.Groups = nil
		tst.coreC.mu.Unlock()

		assert.True(t, match(f, updated))

		tst.clock.add(actorCacheTTL + 1)
		assert.False(t, match(f, updated))
	})

	t.Run("fail closed", func(t *testing.T) {
		for _, f := range []*enterprisev1.Notification_Spec_Filter{
			fCondition(&corev1.Condition{
				Type: &corev1.Condition_Match{
					Match: `ctx.event.type +`,
				},
			}),
			fCondition(&corev1.Condition{
				Type: &corev1.Condition_Opa{
					Opa: &corev1.Condition_OPA{
						Type: &corev1.Condition_OPA_Inline{Inline: "package octelium.condition\nmatch := true"},
					},
				},
			}),
			fAll(fMatchAny(), fCondition(&corev1.Condition{
				Type: &corev1.Condition_All_{
					All: &corev1.Condition_All{
						Of: []*corev1.Condition{{
							Type: &corev1.Condition_Opa{
								Opa: &corev1.Condition_OPA{
									Type: &corev1.Condition_OPA_Inline{Inline: "package x"},
								},
							},
						}},
					},
				},
			})),
		} {
			ret, err := tst.srv.evalFilter(tst.ctx, f, &filterInput{event: created})
			assert.NotNil(t, err)
			assert.False(t, ret)
		}
	})
}
