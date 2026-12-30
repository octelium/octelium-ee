// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package ingress

import (
	"context"
	"testing"

	"github.com/octelium/octelium-ee/cluster/common/accessintg"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/attribute"
)

func TestCallbackMetrics(t *testing.T) {
	i := newIngressTest(t)
	m := metricstest.New(t)

	getCallbacks := func(attrs ...attribute.KeyValue) int {
		return int(m.GetValue(metricsee.IntegrationCallbacks.Definition, attrs...))
	}

	reviewer := i.createUser(t)
	req := i.createRequest(t, reviewer)
	binding := i.createBinding(t, req, accessv1.Policy_Spec_Rule_Surface_INTERACTIVE)
	slack := metricsee.AttrIntegrationType.String("SLACK")

	_, err := i.srv.Handle(i.ctx, i.integration.Status.Id,
		i.interaction(t, "octelium-access-approve", binding.Metadata.Name, "trig-1"))
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, 1, getCallbacks(slack, metrics.AttrOutcome.String(metrics.OutcomeRejected),
		metrics.AttrReason.String("NOT_ACCEPTED")))

	i.createIdentity(t, reviewer, tstSlackUserID)
	_, err = i.srv.Handle(i.ctx, i.integration.Status.Id,
		i.interaction(t, "octelium-access-approve", binding.Metadata.Name, "trig-2"))
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, 1, getCallbacks(slack, metrics.AttrOutcome.String(metrics.OutcomeSuccess)))

	in := i.interaction(t, "octelium-access-approve", binding.Metadata.Name, "trig-3")
	in.Header.Set("X-Slack-Signature", "v0=deadbeef")
	_, err = i.srv.Handle(i.ctx, i.integration.Status.Id, in)
	assert.True(t, IsAuthError(err))
	assert.Equal(t, 1, getCallbacks(slack, metrics.AttrOutcome.String(metrics.OutcomeRejected),
		metrics.AttrReason.String("UNAUTHENTICATED")))

	_, err = i.srv.Handle(i.ctx, utilrand.GetRandomStringCanonical(24), in)
	assert.True(t, IsAuthError(err))
	assert.Equal(t, 2, getCallbacks(metrics.AttrReason.String("UNAUTHENTICATED")))
	assert.Equal(t, 3, getCallbacks(slack))
	assert.Equal(t, 4, getCallbacks())
}

func TestGetCallbackOutcome(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	for _, tc := range []struct {
		ctx     context.Context
		res     *accessintg.ActionResult
		err     error
		outcome string
		reason  string
	}{
		{t.Context(), nil, nil, "SUCCESS", ""},
		{t.Context(), &accessintg.ActionResult{IsAccepted: true}, nil, "SUCCESS", ""},
		{t.Context(), &accessintg.ActionResult{}, nil, "REJECTED", "NOT_ACCEPTED"},
		{t.Context(), nil, authErrf("invalid signature"), "REJECTED", "UNAUTHENTICATED"},
		{t.Context(), nil, errors.New("unavailable"), "FAILURE", ""},
		{cancelled, nil, errors.New("unavailable"), "CANCELLED", ""},
	} {
		outcome, reason := getCallbackOutcome(tc.ctx, tc.res, tc.err)
		assert.Equal(t, tc.outcome, outcome)
		assert.Equal(t, tc.reason, reason)
	}
}
