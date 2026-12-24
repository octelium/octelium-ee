// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package directoryproviders

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/renterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/cluster/common/watchers"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDirectoryDeletionCleansOnlyOwnedProviderLinks(t *testing.T) {
	tst, err := tests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })
	client := tst.C.OcteliumC
	actor, err := client.CoreC().CreateUser(t.Context(), &corev1.User{
		Metadata: &metav1.Metadata{Name: "directory-actor"}, Spec: &corev1.User_Spec{Type: corev1.User_Spec_WORKLOAD}, Status: &corev1.User_Status{},
	})
	require.NoError(t, err)
	protected, err := client.CoreC().CreateUser(t.Context(), &corev1.User{
		Metadata: &metav1.Metadata{Name: "local-user"}, Spec: &corev1.User_Spec{Type: corev1.User_Spec_HUMAN}, Status: &corev1.User_Status{},
	})
	require.NoError(t, err)
	group, err := client.CoreC().CreateGroup(t.Context(), &corev1.Group{
		Metadata: &metav1.Metadata{Name: "local-group"}, Spec: &corev1.Group_Spec{}, Status: &corev1.Group_Status{},
	})
	require.NoError(t, err)
	provider := &enterprisev1.DirectoryProvider{Metadata: &metav1.Metadata{Uid: vutils.UUIDv4()}, Status: &enterprisev1.DirectoryProvider_Status{UserRef: umetav1.GetObjectReference(actor)}}
	other := &metav1.ObjectReference{Uid: vutils.UUIDv4()}
	for i := range 4 {
		ref := umetav1.GetObjectReference(provider)
		if i == 3 {
			ref = other
		}
		_, err = client.EnterpriseC().CreateDirectoryProviderUser(t.Context(), &enterprisev1.DirectoryProviderUser{
			Metadata: &metav1.Metadata{Name: fmt.Sprintf("user-link-%d", i)}, Spec: &enterprisev1.DirectoryProviderUser_Spec{},
			Status: &enterprisev1.DirectoryProviderUser_Status{DirectoryProviderRef: ref, UserRef: umetav1.GetObjectReference(protected)},
		})
		require.NoError(t, err)
		_, err = client.EnterpriseC().CreateDirectoryProviderGroup(t.Context(), &enterprisev1.DirectoryProviderGroup{
			Metadata: &metav1.Metadata{Name: fmt.Sprintf("group-link-%d", i)}, Spec: &enterprisev1.DirectoryProviderGroup_Spec{},
			Status: &enterprisev1.DirectoryProviderGroup_Status{DirectoryProviderRef: ref, GroupRef: umetav1.GetObjectReference(group)},
		})
		require.NoError(t, err)
	}
	ctl, err := NewController(t.Context(), client)
	require.NoError(t, err)
	require.NoError(t, ctl.OnAdd(t.Context(), provider))
	require.NoError(t, ctl.OnUpdate(t.Context(), provider, provider))
	require.NoError(t, ctl.OnDelete(t.Context(), provider))
	users, err := client.EnterpriseC().ListDirectoryProviderUser(t.Context(), &rmetav1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, users.Items, 1)
	assert.Equal(t, other.Uid, users.Items[0].Status.DirectoryProviderRef.Uid)
	groups, err := client.EnterpriseC().ListDirectoryProviderGroup(t.Context(), &rmetav1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, groups.Items, 1)
	assert.Equal(t, other.Uid, groups.Items[0].Status.DirectoryProviderRef.Uid)
	_, err = client.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: actor.Metadata.Uid})
	assert.True(t, grpcerr.IsNotFound(err), "%+v", err)
	_, err = client.CoreC().GetUser(t.Context(), &rmetav1.GetOptions{Uid: protected.Metadata.Uid})
	require.NoError(t, err)
	_, err = client.CoreC().GetGroup(t.Context(), &rmetav1.GetOptions{Uid: group.Metadata.Uid})
	require.NoError(t, err)
	require.NoError(t, ctl.OnDelete(t.Context(), provider))
}

type cleanupListTestClient struct {
	octeliumc.ClientInterface
	resources *cleanupListTestResources
}

func (c *cleanupListTestClient) EnterpriseC() renterprisev1.ResourceServiceClient { return c.resources }

type cleanupListTestResources struct {
	renterprisev1.ResourceServiceClient
	usersErr, groupsErr error
	groupCalls          int
}

func (c *cleanupListTestResources) ListDirectoryProviderUser(context.Context, *rmetav1.ListOptions, ...grpc.CallOption) (*enterprisev1.DirectoryProviderUserList, error) {
	return &enterprisev1.DirectoryProviderUserList{}, c.usersErr
}
func (c *cleanupListTestResources) ListDirectoryProviderGroup(context.Context, *rmetav1.ListOptions, ...grpc.CallOption) (*enterprisev1.DirectoryProviderGroupList, error) {
	c.groupCalls++
	return &enterprisev1.DirectoryProviderGroupList{}, c.groupsErr
}
func TestDirectoryCleanupListFailuresAreReturned(t *testing.T) {
	failure := errors.New("directory list unavailable")
	for _, resources := range []*cleanupListTestResources{{usersErr: failure}, {groupsErr: failure}} {
		ctl, err := NewController(t.Context(), &cleanupListTestClient{resources: resources})
		require.NoError(t, err)
		err = ctl.OnDelete(t.Context(), &enterprisev1.DirectoryProvider{Metadata: &metav1.Metadata{Uid: vutils.UUIDv4()}, Status: &enterprisev1.DirectoryProvider_Status{}})
		assert.ErrorIs(t, err, failure)
		if resources.usersErr != nil {
			assert.Zero(t, resources.groupCalls)
		} else {
			assert.Equal(t, 1, resources.groupCalls)
		}
	}
}

type linkDeleteTestClient struct {
	octeliumc.ClientInterface
	resources *linkDeleteTestResources
}

func (c *linkDeleteTestClient) EnterpriseC() renterprisev1.ResourceServiceClient { return c.resources }

type linkDeleteTestResources struct {
	renterprisev1.ResourceServiceClient
	err error
}

func (c *linkDeleteTestResources) DeleteDirectoryProviderUser(ctx context.Context, in *rmetav1.DeleteOptions, opts ...grpc.CallOption) (*rmetav1.OperationResult, error) {
	if c.err != nil {
		return nil, c.err
	}
	return c.ResourceServiceClient.DeleteDirectoryProviderUser(ctx, in, opts...)
}

func (c *linkDeleteTestResources) DeleteDirectoryProviderGroup(ctx context.Context, in *rmetav1.DeleteOptions, opts ...grpc.CallOption) (*rmetav1.OperationResult, error) {
	if c.err != nil {
		return nil, c.err
	}
	return c.ResourceServiceClient.DeleteDirectoryProviderGroup(ctx, in, opts...)
}

func TestDirectoryLinksOfDeletedResources(t *testing.T) {
	tst, err := tests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })
	client := tst.C.OcteliumC
	providers := []*metav1.ObjectReference{{Uid: vutils.UUIDv4()}, {Uid: vutils.UUIDv4()}}

	createUser := func(t *testing.T, name string) *corev1.User {
		t.Helper()
		usr, err := client.CoreC().CreateUser(t.Context(), &corev1.User{
			Metadata: &metav1.Metadata{Name: name}, Spec: &corev1.User_Spec{Type: corev1.User_Spec_HUMAN}, Status: &corev1.User_Status{},
		})
		require.NoError(t, err)
		for i, ref := range providers {
			_, err = client.EnterpriseC().CreateDirectoryProviderUser(t.Context(), &enterprisev1.DirectoryProviderUser{
				Metadata: &metav1.Metadata{Name: fmt.Sprintf("%s-%d", name, i)}, Spec: &enterprisev1.DirectoryProviderUser_Spec{},
				Status: &enterprisev1.DirectoryProviderUser_Status{DirectoryProviderRef: ref, UserRef: umetav1.GetObjectReference(usr)},
			})
			require.NoError(t, err)
		}
		return usr
	}
	createGroup := func(t *testing.T, name string) *corev1.Group {
		t.Helper()
		grp, err := client.CoreC().CreateGroup(t.Context(), &corev1.Group{
			Metadata: &metav1.Metadata{Name: name}, Spec: &corev1.Group_Spec{}, Status: &corev1.Group_Status{},
		})
		require.NoError(t, err)
		for i, ref := range providers {
			_, err = client.EnterpriseC().CreateDirectoryProviderGroup(t.Context(), &enterprisev1.DirectoryProviderGroup{
				Metadata: &metav1.Metadata{Name: fmt.Sprintf("%s-%d", name, i)}, Spec: &enterprisev1.DirectoryProviderGroup_Spec{},
				Status: &enterprisev1.DirectoryProviderGroup_Status{DirectoryProviderRef: ref, GroupRef: umetav1.GetObjectReference(grp)},
			})
			require.NoError(t, err)
		}
		return grp
	}
	getUserLinks := func(t *testing.T, usr *corev1.User) int {
		t.Helper()
		links, err := client.EnterpriseC().ListDirectoryProviderUser(t.Context(), &rmetav1.ListOptions{})
		require.NoError(t, err)
		count := 0
		for _, link := range links.Items {
			if link.Status.UserRef.Uid == usr.Metadata.Uid {
				count++
			}
		}
		return count
	}
	getGroupLinks := func(t *testing.T, grp *corev1.Group) int {
		t.Helper()
		links, err := client.EnterpriseC().ListDirectoryProviderGroup(t.Context(), &rmetav1.ListOptions{})
		require.NoError(t, err)
		count := 0
		for _, link := range links.Items {
			if link.Status.GroupRef.Uid == grp.Metadata.Uid {
				count++
			}
		}
		return count
	}
	deleteCore := func(t *testing.T, usr *corev1.User, grp *corev1.Group) {
		t.Helper()
		_, err := client.CoreC().DeleteUser(t.Context(), &rmetav1.DeleteOptions{Uid: usr.Metadata.Uid})
		require.NoError(t, err)
		_, err = client.CoreC().DeleteGroup(t.Context(), &rmetav1.DeleteOptions{Uid: grp.Metadata.Uid})
		require.NoError(t, err)
	}

	keptUsr := createUser(t, "kept-user")
	keptGrp := createGroup(t, "kept-group")

	t.Run("Controller", func(t *testing.T) {
		ctl, err := NewController(t.Context(), client)
		require.NoError(t, err)
		usr := createUser(t, "deleted-user")
		grp := createGroup(t, "deleted-group")
		deleteCore(t, usr, grp)
		for range 2 {
			require.NoError(t, ctl.OnUserDelete(t.Context(), usr))
			require.NoError(t, ctl.OnGroupDelete(t.Context(), grp))
			assert.Equal(t, 0, getUserLinks(t, usr))
			assert.Equal(t, 0, getGroupLinks(t, grp))
		}
	})

	t.Run("Errors", func(t *testing.T) {
		resources := &linkDeleteTestResources{ResourceServiceClient: client.EnterpriseC()}
		ctl, err := NewController(t.Context(), &linkDeleteTestClient{ClientInterface: client, resources: resources})
		require.NoError(t, err)
		usr := createUser(t, "errors-user")
		grp := createGroup(t, "errors-group")
		deleteCore(t, usr, grp)

		resources.err = status.Error(codes.Unavailable, "unavailable")
		assert.ErrorIs(t, ctl.OnUserDelete(t.Context(), usr), resources.err)
		assert.ErrorIs(t, ctl.OnGroupDelete(t.Context(), grp), resources.err)
		resources.err = status.Error(codes.NotFound, "not found")
		assert.NoError(t, ctl.OnUserDelete(t.Context(), usr))
		assert.NoError(t, ctl.OnGroupDelete(t.Context(), grp))
		assert.Equal(t, 2, getUserLinks(t, usr))
		assert.Equal(t, 2, getGroupLinks(t, grp))

		resources.err = nil
		assert.NoError(t, ctl.OnUserDelete(t.Context(), usr))
		assert.NoError(t, ctl.OnGroupDelete(t.Context(), grp))
		assert.Equal(t, 0, getUserLinks(t, usr))
		assert.Equal(t, 0, getGroupLinks(t, grp))

		failure := errors.New("directory list unavailable")
		ctl, err = NewController(t.Context(), &cleanupListTestClient{resources: &cleanupListTestResources{usersErr: failure, groupsErr: failure}})
		require.NoError(t, err)
		assert.ErrorIs(t, ctl.OnUserDelete(t.Context(), usr), failure)
		assert.ErrorIs(t, ctl.OnGroupDelete(t.Context(), grp), failure)
	})

	t.Run("Watcher", func(t *testing.T) {
		ctl, err := NewController(t.Context(), client)
		require.NoError(t, err)
		watcher := watchers.NewCoreV1(client)
		require.NoError(t, watcher.User(t.Context(), nil, nil, nil, ctl.OnUserDelete))
		require.NoError(t, watcher.Group(t.Context(), nil, nil, nil, ctl.OnGroupDelete))
		time.Sleep(1 * time.Second)

		usr := createUser(t, "watched-user")
		grp := createGroup(t, "watched-group")
		usr.Metadata.DisplayName = "Watched"
		usr, err = client.CoreC().UpdateUser(t.Context(), usr)
		require.NoError(t, err)
		assert.Equal(t, 2, getUserLinks(t, usr))
		assert.Equal(t, 2, getGroupLinks(t, grp))
		deleteCore(t, usr, grp)
		assert.Eventually(t, func() bool {
			return getUserLinks(t, usr) == 0 && getGroupLinks(t, grp) == 0
		}, 10*time.Second, 50*time.Millisecond)
	})

	assert.Equal(t, 2, getUserLinks(t, keptUsr))
	assert.Equal(t, 2, getGroupLinks(t, keptGrp))
}
