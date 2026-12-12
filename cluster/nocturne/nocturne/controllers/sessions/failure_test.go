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

	"github.com/octelium/octelium/apis/rsc/rpubsubv1"
	"github.com/octelium/octelium/cluster/common/authevents"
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
