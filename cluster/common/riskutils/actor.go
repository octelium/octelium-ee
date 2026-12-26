// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskutils

import (
	"context"
	"strings"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
)

func GetActorRef(ctx context.Context) *metav1.ObjectReference {
	vals := grpcutils.GetHeaderValueAll(ctx, "x-octelium-session-ref")
	if len(vals) != 1 {
		return nil
	}

	ret := &metav1.ObjectReference{}
	if err := pbutils.UnmarshalJSON([]byte(vals[0]), ret); err != nil {
		return nil
	}

	return ret
}

func GetActorOperation(ctx context.Context) string {
	return strings.TrimPrefix(grpcutils.GetHeaderValueMust(ctx, "x-octelium-req-path"), "/")
}

func GetActorSession(ctx context.Context, coreC rcorev1.ResourceServiceClient) (*corev1.Session, error) {
	ref := GetActorRef(ctx)
	if ref.GetUid() == "" {
		return nil, nil
	}

	sess, err := coreC.GetSession(ctx, &rmetav1.GetOptions{Uid: ref.Uid})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}

	return sess, nil
}

func GetActorUserRef(ctx context.Context, coreC rcorev1.ResourceServiceClient) (*metav1.ObjectReference, error) {
	sess, err := GetActorSession(ctx, coreC)
	if err != nil {
		return nil, err
	}

	return sess.GetStatus().GetUserRef(), nil
}
