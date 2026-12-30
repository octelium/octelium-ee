// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package sessioncontroller

import (
	"context"
	"testing"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/rsc/rpubsubv1"
	"github.com/octelium/octelium/cluster/common/authevents"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc"
)

type ackOnlyPubSub struct {
	rpubsubv1.MainServiceClient
}

func (c *ackOnlyPubSub) Acknowledge(ctx context.Context,
	req *rpubsubv1.AcknowledgeRequest, opts ...grpc.CallOption) (*rpubsubv1.AcknowledgeResponse, error) {
	return &rpubsubv1.AcknowledgeResponse{}, nil
}

func TestGetFailureLogID(t *testing.T) {
	id := getFailureLogID([]byte("1700000000000-0"))
	assert.Equal(t, id, getFailureLogID([]byte("1700000000000-0")))
	assert.NotEqual(t, id, getFailureLogID([]byte("1700000000000-1")))
	assert.Len(t, id, 44)
	assert.Regexp(t, `^[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{24}-[0-9a-f]{4}-[0-9a-f]{4}$`, id)
}

func TestHandleFailuresStableLogIDs(t *testing.T) {
	client := &fakeLogClient{}
	ctrl := &Controller{
		octeliumC: &fakeOcteliumC{
			pubSubC: &fakePubSub{
				MainServiceClient: &ackOnlyPubSub{},
			},
		},
		client: client,
	}

	newMsgs := func() []*rpubsubv1.Message {
		first := newFailureMessage(t, &authevents.Failure{
			Reason:    authevents.ReasonInvalidCredential,
			CreatedAt: time.Now(),
		})
		first.Id = []byte("1700000000000-0")

		second := newFailureMessage(t, &authevents.Failure{
			Reason:    authevents.ReasonUserNotFound,
			CreatedAt: time.Now(),
		})
		second.Id = []byte("1700000000000-1")

		third := newFailureMessage(t, &authevents.Failure{
			Reason:    authevents.ReasonUserNotFound,
			CreatedAt: time.Now(),
		})

		return []*rpubsubv1.Message{first, second, third}
	}

	assert.Nil(t, ctrl.handleFailures(t.Context(), newMsgs()))
	assert.Nil(t, ctrl.handleFailures(t.Context(), newMsgs()))

	logs := client.getLogs()
	assert.Len(t, logs, 6)
	assert.Equal(t, getFailureLogID([]byte("1700000000000-0")), logs[0].Metadata.Id)
	assert.Equal(t, getFailureLogID([]byte("1700000000000-1")), logs[1].Metadata.Id)
	assert.Equal(t, logs[0].Metadata.Id, logs[3].Metadata.Id)
	assert.Equal(t, logs[1].Metadata.Id, logs[4].Metadata.Id)
	assert.NotEmpty(t, logs[2].Metadata.Id)
	assert.NotEqual(t, logs[2].Metadata.Id, logs[5].Metadata.Id)
}

func TestExportFailureMetrics(t *testing.T) {
	m := metricstest.New(t)

	getCount := func(reason string) int {
		return int(m.GetValue(metricsee.AuthenticationEventExportFailures.Definition, metrics.AttrReason.String(reason)))
	}

	client := &fakeLogClient{}
	ctrl := &Controller{
		octeliumC: &fakeOcteliumC{
			pubSubC: &fakePubSub{
				MainServiceClient: &ackOnlyPubSub{},
			},
		},
		client: client,
	}

	msg := newFailureMessage(t, &authevents.Failure{
		Reason:    authevents.ReasonInvalidCredential,
		CreatedAt: time.Now(),
	})
	invalid := &rpubsubv1.Message{Type: &rpubsubv1.Message_Data{Data: []byte("invalid")}}

	assert.Nil(t, ctrl.handleFailures(t.Context(), []*rpubsubv1.Message{msg}))
	assert.Empty(t, m.ListPoints(metricsee.AuthenticationEventExportFailures.Definition))

	assert.Nil(t, ctrl.handleFailures(t.Context(), []*rpubsubv1.Message{msg, invalid}))
	assert.Equal(t, 1, getCount("DECODE"))

	client.err = errors.New("unavailable")
	assert.NotNil(t, ctrl.handleFailures(t.Context(), []*rpubsubv1.Message{msg}))
	assert.Equal(t, 1, getCount("EXPORT"))
	assert.Equal(t, 0, getCount("ACKNOWLEDGE"))

	client.err = nil
	ctrl.octeliumC = &fakeOcteliumC{
		pubSubC: &fakePubSub{
			MainServiceClient: &ackFailureClient{err: errors.New("unavailable")},
		},
	}
	assert.NotNil(t, ctrl.handleFailures(t.Context(), []*rpubsubv1.Message{msg}))
	assert.Equal(t, 1, getCount("ACKNOWLEDGE"))
	assert.Equal(t, 1, getCount("EXPORT"))
	assert.Equal(t, 1, getCount("DECODE"))
}
