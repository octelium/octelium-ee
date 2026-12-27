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
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/admin"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/user"
	"github.com/octelium/octelium/cluster/common/tests/tstuser"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestNotification(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	srv, err := NewServer(ctx, tst.C.OcteliumC)
	assert.Nil(t, err)

	adminSrv, err := admin.NewServer(ctx, &admin.Opts{
		OcteliumC:  tst.C.OcteliumC,
		IsEmbedded: true,
	})
	assert.Nil(t, err)
	usr, err := tstuser.NewUser(tst.C.OcteliumC, adminSrv, user.NewServer(tst.C.OcteliumC), nil)
	require.Nil(t, err)

	sec := tstCreateDeviceManagerSecret(ctx, t, srv)

	spec := tstNotificationSpec("https://hooks.example.com/octelium", &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_All_{
			All: &enterprisev1.Notification_Spec_Filter_All{
				Of: []*enterprisev1.Notification_Spec_Filter{
					{
						Type: &enterprisev1.Notification_Spec_Filter_Resource_{
							Resource: &enterprisev1.Notification_Spec_Filter_Resource{
								ApiVersion: "core/v1",
								Kind:       "Service",
								Name:       "svc1",
							},
						},
					},
					{
						Type: &enterprisev1.Notification_Spec_Filter_Actor_{
							Actor: &enterprisev1.Notification_Spec_Filter_Actor{
								Type: &enterprisev1.Notification_Spec_Filter_Actor_UserRef{
									UserRef: &metav1.ObjectReference{
										Name: usr.Usr.Metadata.Name,
									},
								},
							},
						},
					},
					{
						Type: &enterprisev1.Notification_Spec_Filter_Condition{
							Condition: &corev1.Condition{
								Type: &corev1.Condition_Match{
									Match: `ctx.event.data.changedPaths.exists(p, p.startsWith("spec."))`,
								},
							},
						},
					},
				},
			},
		},
	})
	spec.GetWebhook().Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
		Type: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer_{
			Bearer: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer{
				Type: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer_FromSecret{
					FromSecret: sec.Metadata.Name,
				},
			},
		},
	}

	item, err := srv.CreateNotification(ctx, &enterprisev1.Notification{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: spec,
		Status: &enterprisev1.Notification_Status{
			State:      enterprisev1.Notification_Status_SUSPENDED,
			EndpointID: "ep_invalid",
		},
	})
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, enterprisev1.Notification_Status_WEBHOOK, item.Status.Type)
	assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, item.Status.State)
	assert.Equal(t, "ep_"+item.Metadata.Uid, item.Status.EndpointID)
	assert.NotNil(t, item.Status.StateUpdatedAt)

	filters := item.Spec.Filter.GetAll().GetOf()
	assert.Equal(t, "svc1.default", filters[0].GetResource().Name)
	assert.Equal(t, usr.Usr.Metadata.Uid, filters[1].GetActor().GetUserRef().Uid)
	assert.Equal(t, usr.Usr.Metadata.Name, filters[1].GetActor().GetUserRef().Name)

	{
		ret, err := srv.GetNotification(ctx, &metav1.GetOptions{Uid: item.Metadata.Uid})
		require.Nil(t, err)
		assert.True(t, proto.Equal(item, ret))

		_, err = srv.CreateNotification(ctx, &enterprisev1.Notification{
			Metadata: &metav1.Metadata{
				Name: item.Metadata.Name,
			},
			Spec: spec,
		})
		assert.True(t, grpcerr.IsInvalidArg(err))

		itemList, err := srv.ListNotification(ctx, &enterprisev1.ListNotificationOptions{})
		require.Nil(t, err)
		assert.Len(t, itemList.Items, 1)
	}

	update := func(fn func(n *enterprisev1.Notification)) *enterprisev1.Notification {
		cur, err := srv.GetNotification(ctx, &metav1.GetOptions{Uid: item.Metadata.Uid})
		require.Nil(t, err)
		fn(cur)
		ret, err := srv.UpdateNotification(ctx, cur)
		require.Nil(t, err, "%+v", err)
		return ret
	}

	setState := func(state enterprisev1.Notification_Status_State) {
		cur, err := tst.C.OcteliumC.EnterpriseC().GetNotification(ctx, &rmetav1.GetOptions{Uid: item.Metadata.Uid})
		require.Nil(t, err)
		cur.Status.State = state
		cur.Status.Message = "msg"
		_, err = tst.C.OcteliumC.EnterpriseC().UpdateNotification(ctx, cur)
		require.Nil(t, err)
	}

	{
		ret := update(func(n *enterprisev1.Notification) {
			n.Spec.IsDisabled = true
		})
		assert.Equal(t, enterprisev1.Notification_Status_DISABLED, ret.Status.State)
		assert.True(t, ret.Status.StateUpdatedAt.AsTime().After(item.Status.StateUpdatedAt.AsTime()))

		ret = update(func(n *enterprisev1.Notification) {
			n.Spec.IsDisabled = false
		})
		assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, ret.Status.State)
	}

	for _, state := range []enterprisev1.Notification_Status_State{
		enterprisev1.Notification_Status_FAILING,
		enterprisev1.Notification_Status_SUSPENDED,
	} {
		setState(state)
		ret := update(func(n *enterprisev1.Notification) {
			n.Status = nil
			n.Spec.GetWebhook().Endpoint = tstNotificationEndpoint("https://hooks.example.com/other")
		})
		assert.Equal(t, state, ret.Status.State)
		assert.Equal(t, "msg", ret.Status.Message)
		assert.Equal(t, "https://hooks.example.com/other", ret.Spec.GetWebhook().GetEndpoint().GetUrl())
	}

	{
		setState(enterprisev1.Notification_Status_ERROR)
		ret := update(func(n *enterprisev1.Notification) {})
		assert.Equal(t, enterprisev1.Notification_Status_ACTIVE, ret.Status.State)
		assert.Empty(t, ret.Status.Message)
		assert.Equal(t, "ep_"+item.Metadata.Uid, ret.Status.EndpointID)
	}

	{
		cur, err := srv.GetNotification(ctx, &metav1.GetOptions{Uid: item.Metadata.Uid})
		require.Nil(t, err)
		cur.Spec.GetWebhook().Endpoint = tstNotificationEndpoint("ftp://hooks.example.com")
		_, err = srv.UpdateNotification(ctx, cur)
		assert.True(t, grpcerr.IsInvalidArg(err))
	}

	_, err = srv.DeleteNotification(ctx, &metav1.DeleteOptions{Uid: item.Metadata.Uid})
	require.Nil(t, err)

	_, err = srv.GetNotification(ctx, &metav1.GetOptions{Uid: item.Metadata.Uid})
	assert.True(t, grpcerr.IsNotFound(err))
}

func TestNotificationValidation(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	srv, err := NewServer(ctx, tst.C.OcteliumC)
	assert.Nil(t, err)

	sec := tstCreateDeviceManagerSecret(ctx, t, srv)

	resourceFilter := &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Resource_{
			Resource: &enterprisev1.Notification_Spec_Filter_Resource{
				ApiVersion: "core/v1",
				Kind:       "User",
			},
		},
	}

	conditionFilter := func(cond *corev1.Condition) *enterprisev1.Notification_Spec_Filter {
		return &enterprisev1.Notification_Spec_Filter{
			Type: &enterprisev1.Notification_Spec_Filter_Condition{
				Condition: cond,
			},
		}
	}

	actorFilter := func(actor *enterprisev1.Notification_Spec_Filter_Actor) *enterprisev1.Notification_Spec_Filter {
		return &enterprisev1.Notification_Spec_Filter{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_{
				Actor: actor,
			},
		}
	}

	secretRef := func(name string) *enterprisev1.Notification_Spec_SecretRef {
		return &enterprisev1.Notification_Spec_SecretRef{
			Type: &enterprisev1.Notification_Spec_SecretRef_FromSecret{FromSecret: name},
		}
	}

	withWebhook := func(url string, fn func(w *enterprisev1.Notification_Spec_Webhook)) *enterprisev1.Notification_Spec {
		ret := tstNotificationSpec(url, resourceFilter)
		fn(ret.GetWebhook())
		return ret
	}

	secretEndpoint := func(name string) *enterprisev1.Notification_Spec_Webhook_Endpoint {
		return &enterprisev1.Notification_Spec_Webhook_Endpoint{
			Type: &enterprisev1.Notification_Spec_Webhook_Endpoint_FromSecret{FromSecret: name},
		}
	}

	evalPayload := func(exp string) *enterprisev1.Notification_Spec_Webhook_Payload {
		return &enterprisev1.Notification_Spec_Webhook_Payload{
			Type: &enterprisev1.Notification_Spec_Webhook_Payload_Eval{Eval: exp},
		}
	}

	withDelivery := func(delivery *enterprisev1.Notification_Spec_Delivery) *enterprisev1.Notification_Spec {
		ret := tstNotificationSpec("https://example.com", resourceFilter)
		ret.Delivery = delivery
		return ret
	}

	validCAPEM, _, _ := tstCertificatePEM(t, time.Now(), time.Now().Add(time.Hour))

	for _, tc := range []struct {
		name  string
		spec  *enterprisev1.Notification_Spec
		valid bool
	}{
		{name: "Valid", spec: tstNotificationSpec("https://example.com", resourceFilter), valid: true},
		{name: "NilSpec"},
		{name: "NilFilter", spec: tstNotificationSpec("https://example.com", nil)},
		{name: "NoType", spec: &enterprisev1.Notification_Spec{Filter: resourceFilter}},
		{name: "UnknownKind", spec: tstNotificationSpec("https://example.com", &enterprisev1.Notification_Spec_Filter{
			Type: &enterprisev1.Notification_Spec_Filter_Resource_{
				Resource: &enterprisev1.Notification_Spec_Filter_Resource{ApiVersion: "core/v1", Kind: "Unknown"},
			},
		})},
		{name: "CEL", spec: tstNotificationSpec("https://example.com", conditionFilter(&corev1.Condition{
			Type: &corev1.Condition_Any_{
				Any: &corev1.Condition_Any{
					Of: []*corev1.Condition{
						{Type: &corev1.Condition_Match{Match: `ctx.event.type.endsWith(".deleted")`}},
						{Type: &corev1.Condition_Not{Not: `ctx.event.data.isTruncated`}},
					},
				},
			},
		})), valid: true},
		{name: "InvalidCEL", spec: tstNotificationSpec("https://example.com", conditionFilter(&corev1.Condition{
			Type: &corev1.Condition_Match{Match: `ctx.event.type ==`},
		}))},
		{name: "LongCEL", spec: tstNotificationSpec("https://example.com", conditionFilter(&corev1.Condition{
			Type: &corev1.Condition_Match{Match: `ctx.event.type == "` + strings.Repeat("a", 4096) + `"`},
		}))},
		{name: "EmptyCEL", spec: tstNotificationSpec("https://example.com", conditionFilter(&corev1.Condition{
			Type: &corev1.Condition_Match{Match: ` `},
		}))},
		{name: "OPA", spec: tstNotificationSpec("https://example.com", conditionFilter(&corev1.Condition{
			Type: &corev1.Condition_Opa{Opa: &corev1.Condition_OPA{
				Type: &corev1.Condition_OPA_Inline{Inline: "package octelium.condition\nmatch := true"},
			}},
		}))},
		{name: "NestedOPA", spec: tstNotificationSpec("https://example.com", conditionFilter(&corev1.Condition{
			Type: &corev1.Condition_All_{All: &corev1.Condition_All{Of: []*corev1.Condition{
				{Type: &corev1.Condition_MatchAny{MatchAny: true}},
				{Type: &corev1.Condition_Opa{Opa: &corev1.Condition_OPA{
					Type: &corev1.Condition_OPA_Inline{Inline: "package octelium.condition\nmatch := true"},
				}}},
			}}},
		}))},
		{name: "UnknownUser", spec: tstNotificationSpec("https://example.com", actorFilter(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_UserRef{UserRef: &metav1.ObjectReference{Name: "missing"}},
		}))},
		{name: "UnknownGroup", spec: tstNotificationSpec("https://example.com", actorFilter(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_GroupRef{GroupRef: &metav1.ObjectReference{Name: "missing"}},
		}))},
		{name: "UnknownSession", spec: tstNotificationSpec("https://example.com", actorFilter(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_SessionRef{SessionRef: &metav1.ObjectReference{Name: "missing"}},
		}))},
		{name: "ClusterActor", spec: tstNotificationSpec("https://example.com", actorFilter(&enterprisev1.Notification_Spec_Filter_Actor{
			Type: &enterprisev1.Notification_Spec_Filter_Actor_Cluster_{Cluster: &enterprisev1.Notification_Spec_Filter_Actor_Cluster{}},
		})), valid: true},
		{name: "NilEndpoint", spec: withWebhook("", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Endpoint = nil
		})},
		{name: "EmptyEndpoint", spec: withWebhook("", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Endpoint = &enterprisev1.Notification_Spec_Webhook_Endpoint{}
		})},
		{name: "SecretURL", spec: withWebhook("", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Endpoint = secretEndpoint(sec.Metadata.Name)
		}), valid: true},
		{name: "MissingSecretURL", spec: withWebhook("", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Endpoint = secretEndpoint(utilrand.GetRandomStringCanonical(8))
		})},
		{name: "EmptySecretURL", spec: withWebhook("", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Endpoint = secretEndpoint("")
		})},
		{name: "EmptyURL", spec: tstNotificationSpec("", resourceFilter)},
		{name: "RelativeURL", spec: tstNotificationSpec("/hook", resourceFilter)},
		{name: "FTPURL", spec: tstNotificationSpec("ftp://example.com", resourceFilter)},
		{name: "URLCredentials", spec: tstNotificationSpec("https://user:pass@example.com", resourceFilter)},
		{name: "URLFragment", spec: tstNotificationSpec("https://example.com/#frag", resourceFilter)},
		{name: "HTTPURL", spec: tstNotificationSpec("http://10.0.0.1/hook", resourceFilter)},
		{name: "PublicLiteral", spec: tstNotificationSpec("https://1.1.1.1/hook", resourceFilter), valid: true},
		{name: "PrivateLiteral", spec: tstNotificationSpec("https://10.0.0.1/hook", resourceFilter)},
		{name: "LoopbackLiteral", spec: tstNotificationSpec("https://127.0.0.1:8443/hook", resourceFilter)},
		{name: "MappedLiteral", spec: tstNotificationSpec("https://[::ffff:169.254.169.254]/hook", resourceFilter)},
		{name: "Localhost", spec: tstNotificationSpec("https://localhost/hook", resourceFilter)},
		{name: "LocalhostSubdomain", spec: tstNotificationSpec("https://app.LOCALHOST/hook", resourceFilter)},
		{name: "Bearer", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
				Type: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer_{
					Bearer: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer{
						Type: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer_FromSecret{FromSecret: sec.Metadata.Name},
					},
				},
			}
		}), valid: true},
		{name: "MissingBearerSecret", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
				Type: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer_{
					Bearer: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer{
						Type: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer_FromSecret{FromSecret: "missing"},
					},
				},
			}
		})},
		{name: "NilBasic", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
				Type: &enterprisev1.Notification_Spec_Webhook_Auth_Basic_{},
			}
		})},
		{name: "BasicColon", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
				Type: &enterprisev1.Notification_Spec_Webhook_Auth_Basic_{
					Basic: &enterprisev1.Notification_Spec_Webhook_Auth_Basic{
						Username: "a:b",
						Password: &enterprisev1.Notification_Spec_Webhook_Auth_Basic_Password{
							Type: &enterprisev1.Notification_Spec_Webhook_Auth_Basic_Password_FromSecret{FromSecret: sec.Metadata.Name},
						},
					},
				},
			}
		})},
		{name: "Basic", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
				Type: &enterprisev1.Notification_Spec_Webhook_Auth_Basic_{
					Basic: &enterprisev1.Notification_Spec_Webhook_Auth_Basic{
						Username: "octelium",
						Password: &enterprisev1.Notification_Spec_Webhook_Auth_Basic_Password{
							Type: &enterprisev1.Notification_Spec_Webhook_Auth_Basic_Password_FromSecret{FromSecret: sec.Metadata.Name},
						},
					},
				},
			}
		}), valid: true},
		{name: "ReservedCustomAuth", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
				Type: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_{
					Custom: &enterprisev1.Notification_Spec_Webhook_Auth_Custom{
						Header: "Webhook-Signature",
						Value: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_Value{
							Type: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_Value_FromSecret{FromSecret: sec.Metadata.Name},
						},
					},
				},
			}
		})},
		{name: "CustomAuth", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
				Type: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_{
					Custom: &enterprisev1.Notification_Spec_Webhook_Auth_Custom{
						Header: "X-Api-Key",
						Value: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_Value{
							Type: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_Value_FromSecret{FromSecret: sec.Metadata.Name},
						},
					},
				},
			}
		}), valid: true},
		{name: "HMAC", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Signature = &enterprisev1.Notification_Spec_Webhook_Signature{
				Hmac: &enterprisev1.Notification_Spec_Webhook_Signature_HMAC{
					Secret:         secretRef(sec.Metadata.Name),
					PreviousSecret: secretRef(sec.Metadata.Name),
				},
			}
		}), valid: true},
		{name: "HMACNoSecret", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Signature = &enterprisev1.Notification_Spec_Webhook_Signature{
				Hmac: &enterprisev1.Notification_Spec_Webhook_Signature_HMAC{},
			}
		})},
		{name: "HMACMissingPreviousSecret", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Signature = &enterprisev1.Notification_Spec_Webhook_Signature{
				Hmac: &enterprisev1.Notification_Spec_Webhook_Signature_HMAC{
					Secret:         secretRef(sec.Metadata.Name),
					PreviousSecret: secretRef("missing"),
				},
			}
		})},
		{name: "InvalidPayloadMode", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = &enterprisev1.Notification_Spec_Webhook_Payload{
				Type: &enterprisev1.Notification_Spec_Webhook_Payload_Mode_{Mode: 100},
			}
		})},
		{name: "ThinPayload", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = &enterprisev1.Notification_Spec_Webhook_Payload{
				Type: &enterprisev1.Notification_Spec_Webhook_Payload_Mode_{
					Mode: enterprisev1.Notification_Spec_Webhook_Payload_THIN,
				},
			}
		}), valid: true},
		{name: "EmptyPayload", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = &enterprisev1.Notification_Spec_Webhook_Payload{}
		}), valid: true},
		{name: "PayloadEval", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = evalPayload("{\n  \"text\": ctx.event.subject, // subject\n  \"n\": 1\n} // end")
		}), valid: true},
		{name: "PayloadEvalDyn", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = evalPayload(`ctx.event.data`)
		}), valid: true},
		{name: "PayloadEvalConditional", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = evalPayload(`ctx.event.type.endsWith(".deleted") ? {"a": 1} : {"b": 2}`)
		}), valid: true},
		{name: "EmptyPayloadEval", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = evalPayload(" ")
		})},
		{name: "InvalidPayloadEval", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = evalPayload(`{"text": ctx.event.subject`)
		})},
		{name: "UnknownVariablePayloadEval", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = evalPayload(`{"text": event.subject}`)
		})},
		{name: "StringPayloadEval", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = evalPayload(`"text"`)
		})},
		{name: "ListPayloadEval", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = evalPayload(`[ctx.event]`)
		})},
		{name: "UnbalancedPayloadEval", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = evalPayload(`{"a": 1}) || ({"b": 1}`)
		})},
		{name: "LongPayloadEval", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Payload = evalPayload(`{"a": "` + strings.Repeat("a", maxNotificationPayloadCELBytes) + `"}`)
		})},
		{name: "Headers", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Headers = []*enterprisev1.Notification_Spec_Webhook_Header{{Key: "X-Team", Value: "platform"}}
		}), valid: true},
		{name: "TooManyHeaders", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			for i := range maxNotificationHeaders + 1 {
				w.Headers = append(w.Headers, &enterprisev1.Notification_Spec_Webhook_Header{
					Key: fmt.Sprintf("X-H%d", i), Value: "v",
				})
			}
		})},
		{name: "LongHeaderValue", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Headers = []*enterprisev1.Notification_Spec_Webhook_Header{{Key: "X-A", Value: strings.Repeat("a", 1025)}}
		})},
		{name: "ReservedHeader", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Headers = []*enterprisev1.Notification_Spec_Webhook_Header{{Key: "Ce-Type", Value: "x"}}
		})},
		{name: "AuthorizationHeader", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Headers = []*enterprisev1.Notification_Spec_Webhook_Header{{Key: "Authorization", Value: "x"}}
		})},
		{name: "DuplicateHeader", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Headers = []*enterprisev1.Notification_Spec_Webhook_Header{{Key: "X-A", Value: "1"}, {Key: "x-a", Value: "2"}}
		})},
		{name: "CAPEM", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Tls = &enterprisev1.Notification_Spec_Webhook_TLS{CaPEM: validCAPEM}
		}), valid: true},
		{name: "InvalidCAPEM", spec: withWebhook("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Tls = &enterprisev1.Notification_Spec_Webhook_TLS{CaPEM: "invalid"}
		})},
		{name: "Delivery", spec: withDelivery(&enterprisev1.Notification_Spec_Delivery{
			Timeout:               &metav1.Duration{Type: &metav1.Duration_Seconds{Seconds: 30}},
			Retry:                 &enterprisev1.Notification_Spec_Delivery_Retry{MaxAttempts: 10},
			MaxConcurrentRequests: 16,
		}), valid: true},
		{name: "ShortTimeout", spec: withDelivery(&enterprisev1.Notification_Spec_Delivery{
			Timeout: &metav1.Duration{Type: &metav1.Duration_Milliseconds{Milliseconds: 500}},
		})},
		{name: "LongTimeout", spec: withDelivery(&enterprisev1.Notification_Spec_Delivery{
			Timeout: &metav1.Duration{Type: &metav1.Duration_Seconds{Seconds: 31}},
		})},
		{name: "MonthsTimeout", spec: withDelivery(&enterprisev1.Notification_Spec_Delivery{
			Timeout: &metav1.Duration{Type: &metav1.Duration_Months{Months: 1}},
		})},
		{name: "TooManyAttempts", spec: withDelivery(&enterprisev1.Notification_Spec_Delivery{
			Retry: &enterprisev1.Notification_Spec_Delivery_Retry{MaxAttempts: 11},
		})},
		{name: "TooManyConcurrentRequests", spec: withDelivery(&enterprisev1.Notification_Spec_Delivery{
			MaxConcurrentRequests: 17,
		})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := srv.CreateNotification(ctx, &enterprisev1.Notification{
				Metadata: &metav1.Metadata{
					Name: utilrand.GetRandomStringCanonical(8),
				},
				Spec: tc.spec,
			})
			if tc.valid {
				assert.Nil(t, err, "%+v", err)
			} else {
				assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
			}
		})
	}
}

func TestNotificationHTTPURL(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	srv, err := NewServer(ctx, tst.C.OcteliumC)
	assert.Nil(t, err)

	filter := &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_MatchAny{MatchAny: true},
	}

	create := func(url string) error {
		_, err := srv.CreateNotification(ctx, &enterprisev1.Notification{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: tstNotificationSpec(url, filter),
		})
		return err
	}

	assert.True(t, grpcerr.IsInvalidArg(create("http://10.1.2.3/hook")))
	assert.True(t, grpcerr.IsInvalidArg(create("http://hooks.internal/hook")))

	cc, err := srv.GetClusterConfig(ctx, &enterprisev1.GetClusterConfigRequest{})
	require.Nil(t, err)

	{
		arg := tstCloneClusterConfig(cc)
		arg.Spec.Notification = &enterprisev1.ClusterConfig_Spec_Notification{
			AllowedPrivateNetworks: []string{"10.0.0.0/8", "invalid"},
		}
		_, err = srv.UpdateClusterConfig(ctx, arg)
		assert.True(t, grpcerr.IsInvalidArg(err))
	}

	arg := tstCloneClusterConfig(cc)
	arg.Spec.Notification = &enterprisev1.ClusterConfig_Spec_Notification{
		AllowedPrivateNetworks: []string{"10.0.0.0/8", "fd00::/8"},
	}
	_, err = srv.UpdateClusterConfig(ctx, arg)
	require.Nil(t, err, "%+v", err)

	assert.Nil(t, create("http://10.1.2.3/hook"))
	assert.Nil(t, create("http://[fd00::1]:8080/hook"))
	assert.Nil(t, create("http://hooks.internal/hook"))
	assert.True(t, grpcerr.IsInvalidArg(create("http://192.168.1.1/hook")))
	assert.True(t, grpcerr.IsInvalidArg(create("http://[fe80::1]/hook")))
	assert.Nil(t, create("https://10.1.2.3/hook"))
	assert.True(t, grpcerr.IsInvalidArg(create("https://192.168.1.1/hook")))
	assert.True(t, grpcerr.IsInvalidArg(create("https://localhost/hook")))
}

func TestNotificationLimit(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	srv, err := NewServer(ctx, tst.C.OcteliumC)
	assert.Nil(t, err)

	spec := tstNotificationSpec("https://example.com", &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_MatchAny{MatchAny: true},
	})

	for range maxNotifications {
		_, err := tst.C.OcteliumC.EnterpriseC().CreateNotification(ctx, &enterprisev1.Notification{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec:   spec,
			Status: &enterprisev1.Notification_Status{},
		})
		require.Nil(t, err)
	}

	_, err = srv.CreateNotification(ctx, &enterprisev1.Notification{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: spec,
	})
	assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
}

type tstNotificationManServer struct {
	enterprisev1.UnimplementedMainServiceServer

	mu   sync.Mutex
	reqs []proto.Message
}

func (s *tstNotificationManServer) record(req proto.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.reqs = append(s.reqs, req)
}

func (s *tstNotificationManServer) ResumeNotification(ctx context.Context,
	req *enterprisev1.ResumeNotificationRequest) (*metav1.OperationResult, error) {
	s.record(req)
	return &metav1.OperationResult{}, nil
}

func (s *tstNotificationManServer) ListNotificationDelivery(ctx context.Context,
	req *enterprisev1.ListNotificationDeliveryOptions) (*enterprisev1.NotificationDeliveryList, error) {
	s.record(req)
	return &enterprisev1.NotificationDeliveryList{
		Items: []*enterprisev1.NotificationDelivery{
			{Id: "msg_1"},
		},
		NextCursor: "msg_1",
	}, nil
}

func (s *tstNotificationManServer) GetNotificationDelivery(ctx context.Context,
	req *enterprisev1.GetNotificationDeliveryRequest) (*enterprisev1.NotificationDelivery, error) {
	s.record(req)
	return nil, status.Error(codes.NotFound, "Delivery not found")
}

func TestNotificationProxy(t *testing.T) {
	ctx := context.Background()

	lis, err := net.Listen("tcp", "localhost:0")
	require.Nil(t, err)

	fakeSrv := &tstNotificationManServer{}
	grpcSrv := grpc.NewServer()
	enterprisev1.RegisterMainServiceServer(grpcSrv, fakeSrv)
	go grpcSrv.Serve(lis)
	t.Cleanup(grpcSrv.Stop)

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.Nil(t, err)
	t.Cleanup(func() {
		conn.Close()
	})

	srv, err := NewServer(ctx, nil)
	assert.Nil(t, err)
	srv.notificationC = enterprisev1.NewMainServiceClient(conn)

	resumeReq := &enterprisev1.ResumeNotificationRequest{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
	}
	_, err = srv.ResumeNotification(ctx, resumeReq)
	require.Nil(t, err)

	listReq := &enterprisev1.ListNotificationDeliveryOptions{
		NotificationRef: &metav1.ObjectReference{Name: "n1"},
		States:          []enterprisev1.NotificationDelivery_State{enterprisev1.NotificationDelivery_FAILED},
		Cursor:          "msg_2",
	}
	list, err := srv.ListNotificationDelivery(ctx, listReq)
	require.Nil(t, err)
	assert.Equal(t, "msg_1", list.NextCursor)
	require.Len(t, list.Items, 1)
	assert.Equal(t, "msg_1", list.Items[0].Id)

	_, err = srv.GetNotificationDelivery(ctx, &enterprisev1.GetNotificationDeliveryRequest{Id: "msg_3"})
	assert.True(t, grpcerr.IsNotFound(err))

	_, err = srv.GetNotificationSummary(ctx, &enterprisev1.GetNotificationSummaryRequest{})
	assert.Equal(t, codes.Unimplemented, status.Code(err))

	fakeSrv.mu.Lock()
	require.Len(t, fakeSrv.reqs, 3)
	assert.True(t, proto.Equal(resumeReq, fakeSrv.reqs[0]))
	assert.True(t, proto.Equal(listReq, fakeSrv.reqs[1]))
	assert.Equal(t, "msg_3", fakeSrv.reqs[2].(*enterprisev1.GetNotificationDeliveryRequest).Id)
	fakeSrv.mu.Unlock()

	eventTypes, err := srv.ListNotificationEventType(ctx, &enterprisev1.ListNotificationEventTypeRequest{})
	require.Nil(t, err)
	assert.Equal(t, len(notificationutils.GetEventTypes()), len(eventTypes.Items))
}

func TestGetNotificationState(t *testing.T) {
	enabled := &enterprisev1.Notification_Spec{}
	disabled := &enterprisev1.Notification_Spec{IsDisabled: true}

	for _, tc := range []struct {
		spec *enterprisev1.Notification_Spec
		cur  enterprisev1.Notification_Status_State
		want enterprisev1.Notification_Status_State
	}{
		{enabled, enterprisev1.Notification_Status_STATE_UNKNOWN, enterprisev1.Notification_Status_ACTIVE},
		{enabled, enterprisev1.Notification_Status_ACTIVE, enterprisev1.Notification_Status_ACTIVE},
		{enabled, enterprisev1.Notification_Status_FAILING, enterprisev1.Notification_Status_FAILING},
		{enabled, enterprisev1.Notification_Status_SUSPENDED, enterprisev1.Notification_Status_SUSPENDED},
		{enabled, enterprisev1.Notification_Status_DISABLED, enterprisev1.Notification_Status_ACTIVE},
		{enabled, enterprisev1.Notification_Status_ERROR, enterprisev1.Notification_Status_ACTIVE},
		{disabled, enterprisev1.Notification_Status_STATE_UNKNOWN, enterprisev1.Notification_Status_DISABLED},
		{disabled, enterprisev1.Notification_Status_SUSPENDED, enterprisev1.Notification_Status_DISABLED},
		{disabled, enterprisev1.Notification_Status_DISABLED, enterprisev1.Notification_Status_DISABLED},
	} {
		assert.Equal(t, tc.want, getNotificationState(tc.spec, tc.cur), "%s %v", tc.cur, tc.spec.IsDisabled)
	}
}

func tstNotificationEndpoint(url string) *enterprisev1.Notification_Spec_Webhook_Endpoint {
	return &enterprisev1.Notification_Spec_Webhook_Endpoint{
		Type: &enterprisev1.Notification_Spec_Webhook_Endpoint_Url{Url: url},
	}
}

func tstNotificationSpec(url string, filter *enterprisev1.Notification_Spec_Filter) *enterprisev1.Notification_Spec {
	return &enterprisev1.Notification_Spec{
		Filter: filter,
		Type: &enterprisev1.Notification_Spec_Webhook_{
			Webhook: &enterprisev1.Notification_Spec_Webhook{
				Endpoint: tstNotificationEndpoint(url),
			},
		},
	}
}

func TestNotificationServiceName(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	srv, err := NewServer(ctx, tst.C.OcteliumC)
	assert.Nil(t, err)

	create := func(name, namespace string) (*enterprisev1.Notification, error) {
		return srv.CreateNotification(ctx, &enterprisev1.Notification{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: tstNotificationSpec("https://example.com", &enterprisev1.Notification_Spec_Filter{
				Type: &enterprisev1.Notification_Spec_Filter_Not{
					Not: &enterprisev1.Notification_Spec_Filter{
						Type: &enterprisev1.Notification_Spec_Filter_Resource_{
							Resource: &enterprisev1.Notification_Spec_Filter_Resource{
								ApiVersion: "core/v1",
								Kind:       "Service",
								Name:       name,
								Namespace:  namespace,
							},
						},
					},
				},
			}),
		})
	}

	for _, tc := range []struct {
		name      string
		namespace string
		want      string
	}{
		{name: "my-api-1", want: "my-api-1.default"},
		{name: "my-api-1", namespace: "prod", want: "my-api-1.prod"},
		{name: "my-api-1.prod", namespace: "prod", want: "my-api-1.prod"},
		{name: "my-api-1.prod", want: "my-api-1.prod"},
	} {
		item, err := create(tc.name, tc.namespace)
		require.Nil(t, err, "%+v", err)
		assert.Equal(t, tc.want, item.Spec.Filter.GetNot().GetResource().Name)
		assert.Equal(t, tc.namespace, item.Spec.Filter.GetNot().GetResource().Namespace)
	}

	for _, tc := range []struct {
		name      string
		namespace string
	}{
		{name: "my-api-1.test.prod"},
		{name: "my-api-1.default", namespace: "prod"},
		{name: "My-Api-1"},
	} {
		_, err := create(tc.name, tc.namespace)
		assert.True(t, grpcerr.IsInvalidArg(err), "%s %s %+v", tc.name, tc.namespace, err)
	}
}

func TestNotificationDisableWithMissingRefs(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	srv, err := NewServer(ctx, tst.C.OcteliumC)
	assert.Nil(t, err)

	adminSrv, err := admin.NewServer(ctx, &admin.Opts{
		OcteliumC:  tst.C.OcteliumC,
		IsEmbedded: true,
	})
	assert.Nil(t, err)
	usr, err := tstuser.NewUser(tst.C.OcteliumC, adminSrv, user.NewServer(tst.C.OcteliumC), nil)
	require.Nil(t, err)

	sec := tstCreateDeviceManagerSecret(ctx, t, srv)

	spec := tstNotificationSpec("https://example.com", &enterprisev1.Notification_Spec_Filter{
		Type: &enterprisev1.Notification_Spec_Filter_Actor_{
			Actor: &enterprisev1.Notification_Spec_Filter_Actor{
				Type: &enterprisev1.Notification_Spec_Filter_Actor_SessionRef{
					SessionRef: &metav1.ObjectReference{
						Name: usr.Session.Metadata.Name,
					},
				},
			},
		},
	})
	spec.GetWebhook().Auth = &enterprisev1.Notification_Spec_Webhook_Auth{
		Type: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer_{
			Bearer: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer{
				Type: &enterprisev1.Notification_Spec_Webhook_Auth_Bearer_FromSecret{
					FromSecret: sec.Metadata.Name,
				},
			},
		},
	}

	item, err := srv.CreateNotification(ctx, &enterprisev1.Notification{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: spec,
	})
	require.Nil(t, err, "%+v", err)

	_, err = tst.C.OcteliumC.CoreC().DeleteSession(ctx, &rmetav1.DeleteOptions{Uid: usr.Session.Metadata.Uid})
	require.Nil(t, err)
	_, err = tst.C.OcteliumC.EnterpriseC().DeleteSecret(ctx, &rmetav1.DeleteOptions{Uid: sec.Metadata.Uid})
	require.Nil(t, err)

	{
		cur, err := srv.GetNotification(ctx, &metav1.GetOptions{Uid: item.Metadata.Uid})
		require.Nil(t, err)
		cur.Spec.Filter.GetActor().GetSessionRef().Uid = ""
		_, err = srv.UpdateNotification(ctx, cur)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}

	{
		cur, err := srv.GetNotification(ctx, &metav1.GetOptions{Uid: item.Metadata.Uid})
		require.Nil(t, err)
		cur.Spec.IsDisabled = true
		ret, err := srv.UpdateNotification(ctx, cur)
		require.Nil(t, err, "%+v", err)
		assert.Equal(t, enterprisev1.Notification_Status_DISABLED, ret.Status.State)
		assert.Equal(t, usr.Session.Metadata.Uid, ret.Spec.Filter.GetActor().GetSessionRef().Uid)
	}

	{
		cur, err := srv.GetNotification(ctx, &metav1.GetOptions{Uid: item.Metadata.Uid})
		require.Nil(t, err)
		cur.Spec.IsDisabled = false
		_, err = srv.UpdateNotification(ctx, cur)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}

	{
		cur, err := srv.GetNotification(ctx, &metav1.GetOptions{Uid: item.Metadata.Uid})
		require.Nil(t, err)
		cur.Spec.GetWebhook().GetAuth().GetBearer().Type = &enterprisev1.Notification_Spec_Webhook_Auth_Bearer_FromSecret{
			FromSecret: "Invalid Name",
		}
		_, err = srv.UpdateNotification(ctx, cur)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}
}

func TestNotificationFilterBudget(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	srv, err := NewServer(ctx, tst.C.OcteliumC)
	assert.Nil(t, err)

	create := func(cond *corev1.Condition) error {
		_, err := srv.CreateNotification(ctx, &enterprisev1.Notification{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: tstNotificationSpec("https://example.com", &enterprisev1.Notification_Spec_Filter{
				Type: &enterprisev1.Notification_Spec_Filter_Condition{
					Condition: cond,
				},
			}),
		})
		return err
	}

	anyOf := func(n int, leaf func(i int) *corev1.Condition) *corev1.Condition {
		ret := &corev1.Condition_Any{}
		for i := range n {
			ret.Of = append(ret.Of, leaf(i))
		}
		return &corev1.Condition{Type: &corev1.Condition_Any_{Any: ret}}
	}

	cel := func(i int) *corev1.Condition {
		return &corev1.Condition{
			Type: &corev1.Condition_Match{Match: fmt.Sprintf(`ctx.event.subject == "s%d"`, i)},
		}
	}

	matchAny := func(i int) *corev1.Condition {
		return &corev1.Condition{Type: &corev1.Condition_MatchAny{MatchAny: true}}
	}

	assert.Nil(t, create(anyOf(notificationutils.MaxFilterConditions, cel)))
	assert.True(t, grpcerr.IsInvalidArg(create(anyOf(notificationutils.MaxFilterConditions+1, cel))))
	assert.Nil(t, create(anyOf(notificationutils.MaxFilterNodes-1, matchAny)))
	assert.True(t, grpcerr.IsInvalidArg(create(anyOf(notificationutils.MaxFilterNodes, matchAny))))
	assert.True(t, grpcerr.IsInvalidArg(create(anyOf(2, func(i int) *corev1.Condition {
		return anyOf(notificationutils.MaxFilterNodes/2, matchAny)
	}))))
}

func TestNotificationWebhookHeaders(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	srv, err := NewServer(ctx, tst.C.OcteliumC)
	assert.Nil(t, err)

	sec := tstCreateDeviceManagerSecret(ctx, t, srv)

	create := func(url string, fn func(w *enterprisev1.Notification_Spec_Webhook)) error {
		spec := tstNotificationSpec(url, &enterprisev1.Notification_Spec_Filter{
			Type: &enterprisev1.Notification_Spec_Filter_MatchAny{MatchAny: true},
		})
		fn(spec.GetWebhook())
		_, err := srv.CreateNotification(ctx, &enterprisev1.Notification{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: spec,
		})
		return err
	}

	customAuth := func(header string) *enterprisev1.Notification_Spec_Webhook_Auth {
		return &enterprisev1.Notification_Spec_Webhook_Auth{
			Type: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_{
				Custom: &enterprisev1.Notification_Spec_Webhook_Auth_Custom{
					Header: header,
					Value: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_Value{
						Type: &enterprisev1.Notification_Spec_Webhook_Auth_Custom_Value_FromSecret{
							FromSecret: sec.Metadata.Name,
						},
					},
				},
			},
		}
	}

	noop := func(w *enterprisev1.Notification_Spec_Webhook) {}

	assert.Nil(t, create("https://example.com:8443/hook", noop))
	assert.Nil(t, create("https://example.com:65535/hook", noop))
	assert.True(t, grpcerr.IsInvalidArg(create("https://example.com:99999/hook", noop)))
	assert.True(t, grpcerr.IsInvalidArg(create("https://example.com:0/hook", noop)))

	assert.Nil(t, create("https://example.com", func(w *enterprisev1.Notification_Spec_Webhook) {
		w.Headers = []*enterprisev1.Notification_Spec_Webhook_Header{{Key: "X-Demo", Value: "v"}}
		w.Auth = customAuth("X-Token")
	}))

	for _, fn := range []func(w *enterprisev1.Notification_Spec_Webhook){
		func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Headers = []*enterprisev1.Notification_Spec_Webhook_Header{{Key: " X-Demo ", Value: "v"}}
		},
		func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Headers = []*enterprisev1.Notification_Spec_Webhook_Header{{Key: "x-token", Value: "v"}}
			w.Auth = customAuth("X-Token")
		},
		func(w *enterprisev1.Notification_Spec_Webhook) {
			w.Auth = customAuth(" X-Token")
		},
	} {
		assert.True(t, grpcerr.IsInvalidArg(create("https://example.com", fn)))
	}
}

func TestNotificationEndpointID(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	srv, err := NewServer(ctx, tst.C.OcteliumC)
	assert.Nil(t, err)

	item, err := srv.CreateNotification(ctx, &enterprisev1.Notification{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: tstNotificationSpec("https://example.com", &enterprisev1.Notification_Spec_Filter{
			Type: &enterprisev1.Notification_Spec_Filter_MatchAny{MatchAny: true},
		}),
	})
	require.Nil(t, err)
	assert.Equal(t, "ep_"+item.Metadata.Uid, item.Status.EndpointID)

	raw, err := tst.C.OcteliumC.EnterpriseC().GetNotification(ctx, &rmetav1.GetOptions{Uid: item.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, item.Metadata.ResourceVersion, raw.Metadata.ResourceVersion)

	ret, err := srv.GetNotification(ctx, &metav1.GetOptions{Uid: item.Metadata.Uid})
	require.Nil(t, err)
	assert.Equal(t, item.Status.EndpointID, ret.Status.EndpointID)

	itemList, err := srv.ListNotification(ctx, &enterprisev1.ListNotificationOptions{})
	require.Nil(t, err)
	require.Len(t, itemList.Items, 1)
	assert.Equal(t, item.Status.EndpointID, itemList.Items[0].Status.EndpointID)
}
