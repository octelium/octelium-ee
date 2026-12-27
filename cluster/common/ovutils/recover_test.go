// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package ovutils

import (
	"fmt"
	"testing"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRecoverErr(t *testing.T) {
	for _, tc := range []struct {
		name string
		fn   func()
		msg  string
	}{
		{
			name: "string",
			fn: func() {
				panic("secret-value")
			},
			msg: "secret-value",
		},
		{
			name: "status",
			fn: func() {
				panic(status.Error(codes.NotFound, "secret-value"))
			},
			msg: "secret-value",
		},
		{
			name: "nil-pointer",
			fn: func() {
				var gw *corev1.Gateway
				_ = gw.Status.Id
			},
			msg: "nil pointer dereference",
		},
		{
			name: "nil-map",
			fn: func() {
				var arg map[string]string
				arg["key"] = "val"
			},
			msg: "assignment to entry in nil map",
		},
		{
			name: "nil",
			fn: func() {
				panic(nil)
			},
			msg: "panic called with nil argument",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core, logs := observer.New(zap.ErrorLevel)
			defer zap.ReplaceGlobals(zap.New(core))()

			err := func() (err error) {
				defer RecoverErr(&err, zap.String("key", "val"))
				tc.fn()
				return nil
			}()
			assert.Equal(t, codes.Internal, status.Code(err))
			assert.Equal(t, "Internal error", status.Convert(err).Message())

			entries := logs.All()
			assert.Equal(t, 1, len(entries))
			fields := entries[0].ContextMap()
			assert.Equal(t, "val", fields["key"])
			assert.Contains(t, fmt.Sprint(fields["panic"]), tc.msg)
			assert.Contains(t, fields["stack"], "TestRecoverErr")
		})
	}
}

func TestRecoverErrNoPanic(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	defer zap.ReplaceGlobals(zap.New(core))()

	for _, arg := range []error{nil, errors.New("failed")} {
		err := func() (err error) {
			defer RecoverErr(&err)
			return arg
		}()
		assert.Equal(t, arg, err)
	}

	assert.Equal(t, 0, logs.Len())
}
