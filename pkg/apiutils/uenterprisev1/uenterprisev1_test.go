// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package uenterprisev1

import (
	"testing"

	"github.com/octelium/octelium-ee/pkg/apiutils/uaccessv1"
	"github.com/octelium/octelium-ee/pkg/apiutils/ucordiumv1"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/cordiumv1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourceFactoriesReturnIndependentObjects(t *testing.T) {
	for _, kind := range []string{KindSecret, KindCertificate, KindCertificateIssuer, KindCollectorExporter, KindDNSProvider, KindDirectoryProvider, KindDirectoryProviderUser, KindDirectoryProviderGroup, KindSecretStore, KindDeviceManager, KindNotification} {
		t.Run(kind, func(t *testing.T) {
			first, err := NewObject(kind)
			require.NoError(t, err)
			second, err := NewObject(kind)
			require.NoError(t, err)
			assert.Equal(t, kind, string(first.ProtoReflect().Descriptor().Name()))
			assert.NotSame(t, first, second)
			list, err := NewObjectList(kind)
			require.NoError(t, err)
			assert.Equal(t, kind+"List", string(list.ProtoReflect().Descriptor().Name()))
			options, err := NewObjectListOptions(kind)
			require.NoError(t, err)
			assert.Equal(t, "List"+kind+"Options", string(options.ProtoReflect().Descriptor().Name()))
		})
	}
	for _, kind := range []string{"", "secret", "Unknown"} {
		object, err := NewObject(kind)
		require.Error(t, err)
		assert.Nil(t, object)
		list, err := NewObjectList(kind)
		require.Error(t, err)
		assert.Nil(t, list)
		options, err := NewObjectListOptions(kind)
		require.Error(t, err)
		assert.Nil(t, options)
	}
}

func TestSecretBinaryValuesAreCopied(t *testing.T) {
	value := []byte{0, 0xff, 0x80, 'a', '\n'}
	secret := ToSecret(&enterprisev1.Secret{Data: &enterprisev1.Secret_Data{
		Type: &enterprisev1.Secret_Data_ValueBytes{ValueBytes: append([]byte(nil), value...)},
	}})
	assert.Equal(t, string(value), secret.GetValueStr())
	first := secret.GetValueBytes()
	require.Equal(t, value, first)
	first[0] = 1
	assert.Equal(t, value, secret.GetValueBytes())
	assert.Equal(t, value, secret.Data.GetValueBytes())
	secret.Data = &enterprisev1.Secret_Data{Type: &enterprisev1.Secret_Data_Value{Value: "secret\x00value"}}
	assert.Equal(t, []byte("secret\x00value"), secret.GetValueBytes())
	secret.Data = nil
	assert.Empty(t, secret.GetValueBytes())
}

func TestAccessSecretBinaryValuesAreCopied(t *testing.T) {
	value := []byte{0, 0xff, 'a'}
	secret := uaccessv1.ToSecret(&accessv1.Secret{Data: &accessv1.Secret_Data{
		Type: &accessv1.Secret_Data_ValueBytes{ValueBytes: append([]byte(nil), value...)},
	}})
	first := secret.GetValueBytes()
	require.Equal(t, value, first)
	first[0] = 1
	assert.Equal(t, string(value), secret.GetValueStr())
	assert.Equal(t, value, secret.GetValueBytes())
}

func TestWorkspaceStateTransitions(t *testing.T) {
	workspace := ucordiumv1.ToWorkspace(&cordiumv1.Workspace{})
	assert.False(t, workspace.IsRunning())
	assert.False(t, workspace.IsStopped())
	workspace.Status = &cordiumv1.Workspace_Status{State: cordiumv1.Workspace_Status_RUNNING}
	assert.True(t, workspace.IsRunning())
	assert.False(t, workspace.IsStopped())
	workspace.Status.State = cordiumv1.Workspace_Status_STOPPED
	assert.False(t, workspace.IsRunning())
	assert.True(t, workspace.IsStopped())
	workspace.Status.State = cordiumv1.Workspace_Status_State(99)
	assert.False(t, workspace.IsRunning())
	assert.False(t, workspace.IsStopped())
}
