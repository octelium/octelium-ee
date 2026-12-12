// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package accesscmd

import (
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestBuildCELContextRisk(t *testing.T) {
	getUser := func(expiresAt time.Time) *corev1.User {
		return &corev1.User{
			Status: &corev1.User_Status{
				Risk: &corev1.RiskState{
					Level:     corev1.RiskState_HIGH,
					ExpiresAt: timestamppb.New(expiresAt),
				},
			},
		}
	}

	hasRisk := func(ctx map[string]any, key string) bool {
		status, _ := ctx[key].(map[string]any)["status"].(map[string]any)
		_, ok := status["risk"]
		return ok
	}

	requester := getUser(time.Now().Add(-time.Second))
	subject := getUser(time.Now().Add(time.Hour))

	ret := BuildCELContext(&EvalInput{
		Requester: requester,
		Subject:   subject,
	})

	assert.False(t, hasRisk(ret, "requester"))
	assert.False(t, hasRisk(ret, "user"))
	assert.True(t, hasRisk(ret, "subject"))
	assert.NotNil(t, requester.Status.Risk)
}
