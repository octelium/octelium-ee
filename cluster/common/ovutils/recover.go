// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package ovutils

import (
	"context"
	"runtime/debug"

	"github.com/octelium/octelium/cluster/common/metrics"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func RecoverErr(err *error, fields ...zap.Field) {
	r := recover()
	if r == nil {
		return
	}

	zap.L().Error("Recovered from a panic",
		append(fields,
			zap.Any("panic", r),
			zap.ByteString("stack", debug.Stack()))...)
	metrics.PanicRecoveries.Add(context.Background(), 1)

	*err = status.Error(codes.Internal, "Internal error")
}
