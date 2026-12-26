// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package auditutils

import (
	"testing"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/stretchr/testify/assert"
)

func TestNewAuditLog(t *testing.T) {
	for _, tc := range []struct {
		operation string
		pkg       string
		svc       string
		method    string
	}{
		{operation: "octelium.api.main.core.v1.MainService/CreateUser",
			pkg: "octelium.api.main.core.v1", svc: "MainService", method: "CreateUser"},
		{operation: "MainService/CreateUser", method: "CreateUser"},
		{operation: "octelium./CreateUser", method: "CreateUser"},
		{operation: "CreateUser"},
		{},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			ret := NewAuditLog(&Opts{
				Resource:  &corev1.User{Metadata: &metav1.Metadata{Uid: "uid-user"}},
				Operation: tc.operation,
			})
			assert.NotEmpty(t, ret.Metadata.Id)
			assert.Equal(t, "uid-user", ret.Metadata.TargetRef.Uid)
			assert.Equal(t, tc.operation, ret.Entry.Operation)
			assert.Equal(t, tc.pkg, ret.Entry.Package)
			assert.Equal(t, tc.svc, ret.Entry.Service)
			assert.Equal(t, tc.method, ret.Entry.Method)
			assert.Nil(t, ret.Entry.UserRef)
			assert.Nil(t, ret.Entry.DeviceRef)
		})
	}
}
