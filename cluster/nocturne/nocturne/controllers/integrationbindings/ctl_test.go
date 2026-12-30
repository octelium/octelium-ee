// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package integrationbindings

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/accessintg"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type slackFake struct {
	postMessages atomic.Int64
	updates      atomic.Int64
	fail         atomic.Bool
	lastChannel  atomic.Value
	beforeUpdate atomic.Value
}

func (f *slackFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if f.fail.Load() {
		fmt.Fprint(w, `{"ok":false,"error":"internal_error"}`)
		return
	}

	switch r.URL.Path {
	case "/auth.test":
		fmt.Fprint(w, `{"ok":true,"team_id":"T00000001","team":"Example"}`)
	case "/chat.postMessage":
		f.postMessages.Add(1)
		f.lastChannel.Store(tstRequestChannel(r))
		fmt.Fprint(w, `{"ok":true,"ts":"1700000000.000100","channel":"C12345678"}`)
	case "/chat.update":
		f.updates.Add(1)
		if fn, ok := f.beforeUpdate.Load().(func()); ok {
			fn()
		}
		fmt.Fprint(w, `{"ok":true,"ts":"1700000000.000100","channel":"C12345678"}`)
	case "/chat.getPermalink":
		fmt.Fprint(w, `{"ok":true,"permalink":"https://example.slack.com/archives/C12345678/p1"}`)
	default:
		fmt.Fprint(w, `{"ok":false,"error":"not_implemented"}`)
	}
}

func tstRequestChannel(r *http.Request) string {
	body := map[string]any{}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return ""
	}

	channel, _ := body["channel"].(string)
	return channel
}

type bindingTest struct {
	ctx       context.Context
	ctrl      *Controller
	octeliumC octeliumc.ClientInterface
	slack     *slackFake

	integration *accessv1.Integration
}

func newBindingTest(t *testing.T) *bindingTest {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	assert.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	slack := &slackFake{}
	slackSrv := httptest.NewServer(slack)
	t.Cleanup(slackSrv.Close)

	ctrl, err := NewController(ctx, tst.C.OcteliumC)
	assert.Nil(t, err, "%+v", err)

	ret := &bindingTest{
		ctx:       ctx,
		ctrl:      ctrl,
		octeliumC: tst.C.OcteliumC,
		slack:     slack,
	}

	ret.integration = ret.createIntegration(t, slackSrv.URL)

	return ret
}

func (b *bindingTest) createSecret(t *testing.T) string {
	sec, err := b.octeliumC.AccessC().CreateSecret(b.ctx, &accessv1.Secret{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &accessv1.Secret_Spec{},
		Data: &accessv1.Secret_Data{
			Type: &accessv1.Secret_Data_Value{
				Value: utilrand.GetRandomString(24),
			},
		},
	})
	assert.Nil(t, err, "%+v", err)

	return sec.Metadata.Name
}

func (b *bindingTest) createIntegration(t *testing.T, baseURL string) *accessv1.Integration {
	item, err := b.octeliumC.AccessC().CreateIntegration(b.ctx, &accessv1.Integration{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &accessv1.Integration_Spec{
			Type: &accessv1.Integration_Spec_Slack_{
				Slack: &accessv1.Integration_Spec_Slack{
					BotToken: &accessv1.Integration_Spec_Slack_BotToken{
						Type: &accessv1.Integration_Spec_Slack_BotToken_FromSecret{
							FromSecret: b.createSecret(t),
						},
					},
					SigningSecret: &accessv1.Integration_Spec_Slack_SigningSecret{
						Type: &accessv1.Integration_Spec_Slack_SigningSecret_FromSecret{
							FromSecret: b.createSecret(t),
						},
					},
					BaseURL:   baseURL,
					ChannelID: "C12345678",
				},
			},
		},
		Status: &accessv1.Integration_Status{
			Id:   utilrand.GetRandomStringCanonical(24),
			Type: accessv1.Integration_Status_SLACK,
			Capabilities: []accessv1.Integration_Status_Capability{
				accessv1.Integration_Status_NOTIFICATION,
				accessv1.Integration_Status_PRESENTATION_UPDATE,
			},
		},
	})
	assert.Nil(t, err, "%+v", err)

	return item
}

func (b *bindingTest) createUser(t *testing.T) *corev1.User {
	usr, err := b.octeliumC.CoreC().CreateUser(b.ctx, &corev1.User{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &corev1.User_Spec{
			Type: corev1.User_Spec_HUMAN,
		},
		Status: &corev1.User_Status{},
	})
	assert.Nil(t, err, "%+v", err)

	return usr
}

func (b *bindingTest) createRequest(t *testing.T) *accessv1.Request {
	reviewer := b.createUser(t)
	requester := b.createUser(t)

	req, err := b.octeliumC.AccessC().CreateRequest(b.ctx, &accessv1.Request{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &accessv1.Request_Spec{
			Urgency: accessv1.Request_Spec_NORMAL,
			Subject: &accessv1.Request_Spec_Subject{
				Type: &accessv1.Request_Spec_Subject_UserRef{
					UserRef: umetav1.GetObjectReference(requester),
				},
			},
		},
		Status: &accessv1.Request_Status{
			UserRef: umetav1.GetObjectReference(requester),
			State: &accessv1.Request_Status_State{
				CreatedAt: pbutils.Now(),
				Status:    accessv1.Request_Status_State_PENDING,
			},
			SpecRevision: 1,
			Rule: &accessv1.Policy_Spec_Rule{
				Name:          utilrand.GetRandomStringCanonical(6),
				Effect:        accessv1.Policy_Spec_Rule_REVIEW,
				Notifications: []*accessv1.Policy_Spec_Rule_Surface{b.surface(accessv1.Policy_Spec_Rule_Surface_DEEP_LINK_ONLY)},
				Action: &accessv1.Policy_Spec_Rule_Action{
					Type: &accessv1.Policy_Spec_Rule_Action_Review_{
						Review: &accessv1.Policy_Spec_Rule_Action_Review{
							Steps: []*accessv1.Policy_Spec_Rule_Action_Review_Step{
								{
									Name:                "first",
									Surfaces:            []*accessv1.Policy_Spec_Rule_Surface{b.surface(accessv1.Policy_Spec_Rule_Surface_DEEP_LINK_ONLY)},
									ApprovalRequirement: accessv1.Policy_Spec_Rule_Action_Review_Step_ANY,
									Reviewers: []*accessv1.Policy_Spec_Rule_Action_Review_Step_Reviewer{
										{
											Type: &accessv1.Policy_Spec_Rule_Action_Review_Step_Reviewer_User_{
												User: &accessv1.Policy_Spec_Rule_Action_Review_Step_Reviewer_User{
													UserRef: umetav1.GetObjectReference(reviewer),
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			Review: &accessv1.Request_Status_Review{
				CurrentStep: 0,
			},
		},
	})
	assert.Nil(t, err, "%+v", err)

	return req
}

func (b *bindingTest) surface(mode accessv1.Policy_Spec_Rule_Surface_InteractionMode) *accessv1.Policy_Spec_Rule_Surface {
	return &accessv1.Policy_Spec_Rule_Surface{
		Destination: &accessv1.Policy_Spec_Rule_Surface_Destination{
			IntegrationRef: umetav1.GetObjectReference(b.integration),
			Audience:       accessv1.Policy_Spec_Rule_Surface_Destination_SHARED,
		},
		InteractionMode: mode,
	}
}

func (b *bindingTest) createNotificationBinding(t *testing.T,
	req *accessv1.Request) *accessv1.IntegrationBinding {
	status := &accessv1.IntegrationBinding_Status{
		IntegrationRef:  umetav1.GetObjectReference(b.integration),
		RequestRef:      umetav1.GetObjectReference(req),
		Audience:        accessv1.Policy_Spec_Rule_Surface_Destination_SHARED,
		Purpose:         accessv1.IntegrationBinding_Status_NOTIFICATION,
		InteractionMode: accessv1.Policy_Spec_Rule_Surface_DEEP_LINK_ONLY,
		State:           accessv1.IntegrationBinding_Status_PENDING,
	}

	item, err := b.octeliumC.AccessC().CreateIntegrationBinding(b.ctx,
		&accessv1.IntegrationBinding{
			Metadata: &metav1.Metadata{
				Name:     accessintg.BindingName(req.Metadata.Uid, status, 0),
				IsSystem: true,
			},
			Spec:   &accessv1.IntegrationBinding_Spec{},
			Status: status,
		})
	assert.Nil(t, err, "%+v", err)

	return item
}

func (b *bindingTest) createBinding(t *testing.T,
	req *accessv1.Request) *accessv1.IntegrationBinding {
	status := &accessv1.IntegrationBinding_Status{
		IntegrationRef:  umetav1.GetObjectReference(b.integration),
		RequestRef:      umetav1.GetObjectReference(req),
		Audience:        accessv1.Policy_Spec_Rule_Surface_Destination_SHARED,
		StepIndex:       0,
		StepName:        "first",
		Purpose:         accessv1.IntegrationBinding_Status_REVIEW_SURFACE,
		InteractionMode: accessv1.Policy_Spec_Rule_Surface_DEEP_LINK_ONLY,
		State:           accessv1.IntegrationBinding_Status_PENDING,
		SpecRevision:    req.Status.SpecRevision,
	}

	item, err := b.octeliumC.AccessC().CreateIntegrationBinding(b.ctx,
		&accessv1.IntegrationBinding{
			Metadata: &metav1.Metadata{
				Name:     accessintg.BindingName(req.Metadata.Uid, status, 0),
				IsSystem: true,
			},
			Spec:   &accessv1.IntegrationBinding_Spec{},
			Status: status,
		})
	assert.Nil(t, err, "%+v", err)

	return item
}

func (b *bindingTest) getBinding(t *testing.T, uid string) *accessv1.IntegrationBinding {
	item, err := b.octeliumC.AccessC().GetIntegrationBinding(b.ctx, &rmetav1.GetOptions{
		Uid: uid,
	})
	assert.Nil(t, err, "%+v", err)

	return item
}

func TestBindingReconcileCreatesPresentationOnce(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	binding := b.createBinding(t, req)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))

	binding = b.getBinding(t, binding.Metadata.Uid)
	assert.Equal(t, accessv1.IntegrationBinding_Status_READY, binding.Status.State)
	assert.Equal(t, "1700000000.000100", binding.Status.ExternalID)
	assert.Equal(t, "C12345678", binding.Status.ExternalRecipientID)
	assert.NotEmpty(t, binding.Status.AppliedRevision)
	assert.Equal(t, binding.Status.DesiredRevision, binding.Status.AppliedRevision)
	assert.Equal(t, int64(1), b.slack.postMessages.Load())

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))
	assert.Equal(t, int64(1), b.slack.postMessages.Load())
	assert.Equal(t, int64(0), b.slack.updates.Load())
}

func TestBindingReconcileUpdatesOnRequestChange(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	binding := b.createBinding(t, req)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))
	binding = b.getBinding(t, binding.Metadata.Uid)

	req.Status.State.Status = accessv1.Request_Status_State_APPROVED
	_, err := b.octeliumC.AccessC().UpdateRequest(b.ctx, req)
	assert.Nil(t, err, "%+v", err)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))

	binding = b.getBinding(t, binding.Metadata.Uid)
	assert.Equal(t, accessv1.IntegrationBinding_Status_CLOSED, binding.Status.State)
	assert.Equal(t, int64(1), b.slack.postMessages.Load())
	assert.Equal(t, int64(1), b.slack.updates.Load())
}

func TestBindingReconcileClosesOnStepChange(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	binding := b.createBinding(t, req)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))
	binding = b.getBinding(t, binding.Metadata.Uid)

	req.Status.Review.CurrentStep = 1
	_, err := b.octeliumC.AccessC().UpdateRequest(b.ctx, req)
	assert.Nil(t, err, "%+v", err)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))

	binding = b.getBinding(t, binding.Metadata.Uid)
	assert.Equal(t, accessv1.IntegrationBinding_Status_CLOSED, binding.Status.State)
}

func TestBindingReconcileBacksOffOnFailure(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	binding := b.createBinding(t, req)

	b.slack.fail.Store(true)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))

	binding = b.getBinding(t, binding.Metadata.Uid)
	assert.Equal(t, accessv1.IntegrationBinding_Status_PENDING, binding.Status.State)
	assert.Equal(t, uint32(1), binding.Status.Attempts)
	assert.NotEmpty(t, binding.Status.LastError)
	assert.NotNil(t, binding.Status.NextAttemptAt)
	assert.Empty(t, binding.Status.ExternalID)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))
	assert.Equal(t, uint32(1), b.getBinding(t, binding.Metadata.Uid).Status.Attempts)

	b.slack.fail.Store(false)

	binding.Status.NextAttemptAt = nil
	binding, err := b.octeliumC.AccessC().UpdateIntegrationBinding(b.ctx, binding)
	assert.Nil(t, err, "%+v", err)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))

	binding = b.getBinding(t, binding.Metadata.Uid)
	assert.Equal(t, accessv1.IntegrationBinding_Status_READY, binding.Status.State)
	assert.Equal(t, uint32(0), binding.Status.Attempts)
	assert.Empty(t, binding.Status.LastError)
	assert.Equal(t, int64(1), b.slack.postMessages.Load())
}

func TestBindingReconcileSkipsDisabledIntegration(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	binding := b.createBinding(t, req)

	b.integration.Spec.IsDisabled = true
	_, err := b.octeliumC.AccessC().UpdateIntegration(b.ctx, b.integration)
	assert.Nil(t, err, "%+v", err)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))
	assert.Equal(t, int64(0), b.slack.postMessages.Load())
}

func TestBindingDeleteBindingsOf(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	binding := b.createBinding(t, req)

	assert.Nil(t, b.ctrl.DeleteBindingsOf(b.ctx, req))

	_, err := b.octeliumC.AccessC().GetIntegrationBinding(b.ctx, &rmetav1.GetOptions{
		Uid: binding.Metadata.Uid,
	})
	assert.NotNil(t, err)
}

func TestBindingNotificationIsDeliveredForTerminalRequest(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)

	req.Status.State.Status = accessv1.Request_Status_State_APPROVED
	req, err := b.octeliumC.AccessC().UpdateRequest(b.ctx, req)
	assert.Nil(t, err, "%+v", err)

	binding := b.createNotificationBinding(t, req)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))

	binding = b.getBinding(t, binding.Metadata.Uid)
	assert.Equal(t, accessv1.IntegrationBinding_Status_CLOSED, binding.Status.State)
	assert.Equal(t, "1700000000.000100", binding.Status.ExternalID)
	assert.Equal(t, int64(1), b.slack.postMessages.Load())
}

func TestBindingReviewSurfaceIsNotDeliveredForTerminalRequest(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)

	req.Status.State.Status = accessv1.Request_Status_State_REJECTED
	req, err := b.octeliumC.AccessC().UpdateRequest(b.ctx, req)
	assert.Nil(t, err, "%+v", err)

	binding := b.createBinding(t, req)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))

	binding = b.getBinding(t, binding.Metadata.Uid)
	assert.Equal(t, accessv1.IntegrationBinding_Status_CLOSED, binding.Status.State)
	assert.Empty(t, binding.Status.ExternalID)
	assert.Equal(t, int64(0), b.slack.postMessages.Load())
}

func TestBindingIsNotDeliveredWithoutAnySharedDestination(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	binding := b.createBinding(t, req)

	b.integration.Spec.GetSlack().ChannelID = ""
	_, err := b.octeliumC.AccessC().UpdateIntegration(b.ctx, b.integration)
	assert.Nil(t, err, "%+v", err)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))
	assert.Equal(t, int64(0), b.slack.postMessages.Load())

	itemG := b.getBinding(t, binding.Metadata.Uid)
	assert.Equal(t, accessv1.IntegrationBinding_Status_PENDING, itemG.Status.State)
	assert.NotEmpty(t, itemG.Status.LastError)
}

func TestBindingIsDeliveredToTheIntegrationChannel(t *testing.T) {
	b := newBindingTest(t)

	b.integration.Spec.GetSlack().ChannelID = "C87654321"
	_, err := b.octeliumC.AccessC().UpdateIntegration(b.ctx, b.integration)
	assert.Nil(t, err, "%+v", err)

	req := b.createRequest(t)
	binding := b.createBinding(t, req)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))

	assert.Equal(t, int64(1), b.slack.postMessages.Load())
	assert.Equal(t, "C87654321", b.slack.lastChannel.Load())
}

func TestBindingReconcileStaleWatchEvent(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	event := b.createBinding(t, req)

	latest := b.getBinding(t, event.Metadata.Uid)
	latest.Status.LastExternalEventIDs = []string{"slack-approval"}
	_, err := b.octeliumC.AccessC().UpdateIntegrationBinding(b.ctx, latest)
	assert.Nil(t, err, "%+v", err)

	for range 5 {
		assert.Nil(t, b.ctrl.Reconcile(b.ctx, event))
	}

	current := b.getBinding(t, event.Metadata.Uid)
	assert.Equal(t, accessv1.IntegrationBinding_Status_READY, current.Status.State)
	assert.Equal(t, []string{"slack-approval"}, current.Status.LastExternalEventIDs)
	assert.Equal(t, int64(1), b.slack.postMessages.Load())
}

func TestBindingReconcileStaleWatchEventAfterApproval(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	event := b.createBinding(t, req)
	assert.Nil(t, b.ctrl.Reconcile(b.ctx, event))
	event = b.getBinding(t, event.Metadata.Uid)

	req.Status.State.Status = accessv1.Request_Status_State_APPROVED
	_, err := b.octeliumC.AccessC().UpdateRequest(b.ctx, req)
	assert.Nil(t, err, "%+v", err)

	latest := b.getBinding(t, event.Metadata.Uid)
	latest.Status.LastExternalEventIDs = []string{"slack-approval"}
	_, err = b.octeliumC.AccessC().UpdateIntegrationBinding(b.ctx, latest)
	assert.Nil(t, err, "%+v", err)

	for range 5 {
		assert.Nil(t, b.ctrl.Reconcile(b.ctx, event))
	}

	current := b.getBinding(t, event.Metadata.Uid)
	assert.Equal(t, accessv1.IntegrationBinding_Status_CLOSED, current.Status.State)
	assert.Equal(t, []string{"slack-approval"}, current.Status.LastExternalEventIDs)
	assert.Equal(t, int64(1), b.slack.postMessages.Load())
	assert.Equal(t, int64(1), b.slack.updates.Load())
}

func TestBindingReconcileDeletedBinding(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	event := b.createBinding(t, req)

	_, err := b.octeliumC.AccessC().DeleteIntegrationBinding(b.ctx, &rmetav1.DeleteOptions{
		Uid: event.Metadata.Uid,
	})
	assert.Nil(t, err, "%+v", err)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, event))
	assert.Equal(t, int64(0), b.slack.postMessages.Load())
}

func TestBindingReconcileUsesCurrentBackoff(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	event := b.createBinding(t, req)

	latest := b.getBinding(t, event.Metadata.Uid)
	latest.Status.NextAttemptAt = pbutils.Timestamp(time.Now().Add(time.Hour))
	_, err := b.octeliumC.AccessC().UpdateIntegrationBinding(b.ctx, latest)
	assert.Nil(t, err, "%+v", err)

	assert.Nil(t, b.ctrl.Reconcile(b.ctx, event))
	assert.Equal(t, int64(0), b.slack.postMessages.Load())
}

func TestBindingReconcileConflictDuringDelivery(t *testing.T) {
	b := newBindingTest(t)

	req := b.createRequest(t)
	event := b.createBinding(t, req)
	assert.Nil(t, b.ctrl.Reconcile(b.ctx, event))
	event = b.getBinding(t, event.Metadata.Uid)

	req.Status.State.Status = accessv1.Request_Status_State_APPROVED
	_, err := b.octeliumC.AccessC().UpdateRequest(b.ctx, req)
	assert.Nil(t, err, "%+v", err)

	var recorded atomic.Bool
	b.slack.beforeUpdate.Store(func() {
		if !recorded.CompareAndSwap(false, true) {
			return
		}

		latest := b.getBinding(t, event.Metadata.Uid)
		latest.Status.LastExternalEventIDs = []string{"slack-approval"}
		_, err := b.octeliumC.AccessC().UpdateIntegrationBinding(b.ctx, latest)
		assert.Nil(t, err, "%+v", err)
	})

	err = b.ctrl.Reconcile(b.ctx, event)
	assert.True(t, grpcerr.IsResourceChanged(err), "%+v", err)
	assert.Nil(t, b.ctrl.Reconcile(b.ctx, event))

	current := b.getBinding(t, event.Metadata.Uid)
	assert.Equal(t, accessv1.IntegrationBinding_Status_CLOSED, current.Status.State)
	assert.Equal(t, []string{"slack-approval"}, current.Status.LastExternalEventIDs)
	assert.Equal(t, int64(1), b.slack.postMessages.Load())
	assert.Equal(t, int64(2), b.slack.updates.Load())

	req, err = b.octeliumC.AccessC().GetRequest(b.ctx, &rmetav1.GetOptions{
		Uid: req.Metadata.Uid,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, accessv1.Request_Status_State_APPROVED, req.Status.State.Status)
}

func TestBindingRetryBoundsAndClosedState(t *testing.T) {
	assert.Equal(t, baseBackoff, backoff(0))
	assert.Equal(t, baseBackoff, backoff(1))
	assert.Equal(t, 2*baseBackoff, backoff(2))
	assert.Equal(t, maxBackoff, backoff(^uint32(0)))
	integrationRef := &metav1.ObjectReference{Name: "slack", Uid: "uid-slack"}
	surface := func(mode accessv1.Policy_Spec_Rule_Surface_InteractionMode) *accessv1.Policy_Spec_Rule_Surface {
		return &accessv1.Policy_Spec_Rule_Surface{
			Destination: &accessv1.Policy_Spec_Rule_Surface_Destination{
				IntegrationRef: integrationRef,
				Audience:       accessv1.Policy_Spec_Rule_Surface_Destination_SHARED,
			},
			InteractionMode: mode,
		}
	}
	step := func(name string) *accessv1.Policy_Spec_Rule_Action_Review_Step {
		return &accessv1.Policy_Spec_Rule_Action_Review_Step{
			Name:     name,
			Surfaces: []*accessv1.Policy_Spec_Rule_Surface{surface(accessv1.Policy_Spec_Rule_Surface_INTERACTIVE)},
		}
	}
	req := &accessv1.Request{Spec: &accessv1.Request_Spec{}, Status: &accessv1.Request_Status{
		State:        &accessv1.Request_Status_State{Status: accessv1.Request_Status_State_PENDING},
		Review:       &accessv1.Request_Status_Review{CurrentStep: 1},
		SpecRevision: 2,
		Rule: &accessv1.Policy_Spec_Rule{
			Notifications: []*accessv1.Policy_Spec_Rule_Surface{surface(accessv1.Policy_Spec_Rule_Surface_DEEP_LINK_ONLY)},
			Action: &accessv1.Policy_Spec_Rule_Action{
				Type: &accessv1.Policy_Spec_Rule_Action_Review_{
					Review: &accessv1.Policy_Spec_Rule_Action_Review{
						Steps: []*accessv1.Policy_Spec_Rule_Action_Review_Step{step("first"), step("second")},
					},
				},
			},
		},
	}}
	binding := &accessv1.IntegrationBinding{Status: &accessv1.IntegrationBinding_Status{
		Purpose:         accessv1.IntegrationBinding_Status_REVIEW_SURFACE,
		StepIndex:       1,
		SpecRevision:    2,
		IntegrationRef:  integrationRef,
		Audience:        accessv1.Policy_Spec_Rule_Surface_Destination_SHARED,
		InteractionMode: accessv1.Policy_Spec_Rule_Surface_INTERACTIVE,
	}}
	isClosed := func(binding *accessv1.IntegrationBinding, req *accessv1.Request) bool {
		isCurrent, err := accessintg.IsBindingCurrent(context.Background(), nil, binding, req)
		require.NoError(t, err)
		return !isCurrent
	}
	assert.False(t, isClosed(binding, req))
	binding.Status.SpecRevision = 1
	assert.True(t, isClosed(binding, req))
	binding.Status.SpecRevision = 2
	binding.Status.InteractionMode = accessv1.Policy_Spec_Rule_Surface_DEEP_LINK_ONLY
	assert.True(t, isClosed(binding, req))
	binding.Status.InteractionMode = accessv1.Policy_Spec_Rule_Surface_INTERACTIVE
	binding.Status.IntegrationRef = &metav1.ObjectReference{Name: "jira", Uid: "uid-jira"}
	assert.True(t, isClosed(binding, req))
	binding.Status.IntegrationRef = integrationRef
	binding.Status.StepIndex = 0
	assert.True(t, isClosed(binding, req))
	binding.Status.Purpose = accessv1.IntegrationBinding_Status_NOTIFICATION
	binding.Status.InteractionMode = accessv1.Policy_Spec_Rule_Surface_DEEP_LINK_ONLY
	assert.False(t, isClosed(binding, req))
	req.Status.Rule.Notifications = nil
	assert.True(t, isClosed(binding, req))
	req.Status.Rule = nil
	assert.False(t, isClosed(binding, req))
	req.Status.State = nil
	assert.True(t, isClosed(binding, req))
}

func TestBindingDesiredRevisionUpdateIsIsolated(t *testing.T) {
	b := newBindingTest(t)
	req := b.createRequest(t)
	binding := b.createBinding(t, req)
	require.NoError(t, b.ctrl.setDesiredRevision(b.ctx, binding, "new-revision"))
	assert.Empty(t, binding.Status.DesiredRevision)
	current, err := b.octeliumC.AccessC().GetIntegrationBinding(b.ctx, &rmetav1.GetOptions{Uid: binding.Metadata.Uid})
	require.NoError(t, err)
	assert.Equal(t, "new-revision", current.Status.DesiredRevision)
	before := current.Metadata.ResourceVersion
	require.NoError(t, b.ctrl.setDesiredRevision(b.ctx, current, "new-revision"))
	current, err = b.octeliumC.AccessC().GetIntegrationBinding(b.ctx, &rmetav1.GetOptions{Uid: binding.Metadata.Uid})
	require.NoError(t, err)
	assert.Equal(t, before, current.Metadata.ResourceVersion)
	_, err = b.octeliumC.AccessC().DeleteIntegrationBinding(b.ctx, &rmetav1.DeleteOptions{Uid: binding.Metadata.Uid})
	require.NoError(t, err)
	require.NoError(t, b.ctrl.setDesiredRevision(b.ctx, binding, "later-revision"))
	require.NoError(t, b.ctrl.OnDelete(b.ctx, binding))
}

func TestBindingRecipientCacheAndMissingUser(t *testing.T) {
	b := newBindingTest(t)
	binding := &accessv1.IntegrationBinding{Metadata: &metav1.Metadata{Name: "recipient"}, Status: &accessv1.IntegrationBinding_Status{}}
	recipient, err := b.ctrl.getRecipientID(b.ctx, b.integration, nil, binding)
	require.NoError(t, err)
	assert.Empty(t, recipient)
	binding.Status.UserRef = &metav1.ObjectReference{Uid: vutils.UUIDv4()}
	binding.Status.ExternalRecipientID = "cached-recipient"
	recipient, err = b.ctrl.getRecipientID(b.ctx, b.integration, nil, binding)
	require.NoError(t, err)
	assert.Equal(t, "cached-recipient", recipient)
	binding.Status.ExternalRecipientID = ""
	_, err = b.ctrl.getRecipientID(b.ctx, b.integration, nil, binding)
	assert.ErrorContains(t, err, "no longer exists")
}

func TestBindingDeliveryMetrics(t *testing.T) {
	b := newBindingTest(t)
	m := metricstest.New(t)

	getCount := func(outcome string) int {
		return int(m.GetValue(metricsee.IntegrationDeliveries.Definition,
			metricsee.AttrIntegrationType.String("SLACK"), metrics.AttrOutcome.String(outcome)))
	}

	req := b.createRequest(t)
	binding := b.createBinding(t, req)

	b.slack.fail.Store(true)
	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))
	assert.Equal(t, 1, getCount("FAILURE"))

	b.slack.fail.Store(false)
	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))
	assert.Equal(t, 1, getCount("FAILURE"))
	assert.Equal(t, 0, getCount("SUCCESS"))

	binding = b.getBinding(t, binding.Metadata.Uid)
	binding.Status.NextAttemptAt = nil
	binding, err := b.octeliumC.AccessC().UpdateIntegrationBinding(b.ctx, binding)
	assert.Nil(t, err, "%+v", err)
	for range 2 {
		assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))
	}
	assert.Equal(t, 1, getCount("SUCCESS"))

	closed := b.createRequest(t)
	closed.Status.State.Status = accessv1.Request_Status_State_REJECTED
	closed, err = b.octeliumC.AccessC().UpdateRequest(b.ctx, closed)
	assert.Nil(t, err, "%+v", err)
	binding = b.createBinding(t, closed)
	assert.Nil(t, b.ctrl.Reconcile(b.ctx, binding))
	assert.Equal(t, accessv1.IntegrationBinding_Status_CLOSED, b.getBinding(t, binding.Metadata.Uid).Status.State)
	assert.Equal(t, 1, getCount("SUCCESS"))
	assert.Equal(t, 1, getCount("FAILURE"))
}
