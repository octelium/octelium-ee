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

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/pkg/grpcerr"
	"go.uber.org/zap"
)

const itemsPerPage = 500

type Controller struct {
	octeliumC octeliumc.ClientInterface
}

func NewController(
	ctx context.Context,
	octeliumC octeliumc.ClientInterface,
) (*Controller, error) {
	return &Controller{
		octeliumC: octeliumC,
	}, nil
}

func (c *Controller) OnAdd(ctx context.Context, itm *enterprisev1.DirectoryProvider) error {
	if err := c.cleanupUsers(ctx, itm); err != nil {
		return err
	}

	return c.cleanupGroups(ctx, itm)
}

func (c *Controller) OnUpdate(ctx context.Context, new, old *enterprisev1.DirectoryProvider) error {

	return nil
}

func (c *Controller) OnDelete(ctx context.Context, itm *enterprisev1.DirectoryProvider) error {

	{
		userList, err := c.octeliumC.EnterpriseC().ListDirectoryProviderUser(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", itm.Metadata.Uid),
			},
		})
		if err != nil {
			return err
		}

		for _, itm := range userList.Items {
			if _, err := c.octeliumC.EnterpriseC().DeleteDirectoryProviderUser(ctx, &rmetav1.DeleteOptions{
				Uid: itm.Metadata.Uid,
			}); err != nil {
				zap.L().Warn("Could not deleteDirectoryProviderUser", zap.Error(err))
			}
		}
	}

	{
		grpList, err := c.octeliumC.EnterpriseC().ListDirectoryProviderGroup(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", itm.Metadata.Uid),
			},
		})
		if err != nil {
			return err
		}

		for _, itm := range grpList.Items {
			if _, err := c.octeliumC.EnterpriseC().DeleteDirectoryProviderGroup(ctx, &rmetav1.DeleteOptions{
				Uid: itm.Metadata.Uid,
			}); err != nil {
				zap.L().Warn("Could not deleteDirectoryProviderGroup", zap.Error(err))
			}
		}
	}

	if itm.Status.UserRef != nil {
		if _, err := c.octeliumC.CoreC().DeleteUser(ctx,
			apivalidation.ObjectReferenceToRDeleteOptions(itm.Status.UserRef)); err != nil {
			if !grpcerr.IsNotFound(err) {
				zap.L().Warn("Could not delete the directoryProvider User", zap.Error(err))
			}
		}
	}

	return nil
}

func (c *Controller) OnUserDelete(ctx context.Context, usr *corev1.User) error {
	userList, err := c.octeliumC.EnterpriseC().ListDirectoryProviderUser(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("status.userRef.uid", usr.Metadata.Uid),
		},
	})
	if err != nil {
		return err
	}

	for _, itm := range userList.Items {
		if _, err := c.octeliumC.EnterpriseC().DeleteDirectoryProviderUser(ctx, &rmetav1.DeleteOptions{
			Uid: itm.Metadata.Uid,
		}); err != nil && !grpcerr.IsNotFound(err) {
			return err
		}
	}

	return nil
}

func (c *Controller) OnGroupDelete(ctx context.Context, grp *corev1.Group) error {
	grpList, err := c.octeliumC.EnterpriseC().ListDirectoryProviderGroup(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("status.groupRef.uid", grp.Metadata.Uid),
		},
	})
	if err != nil {
		return err
	}

	for _, itm := range grpList.Items {
		if _, err := c.octeliumC.EnterpriseC().DeleteDirectoryProviderGroup(ctx, &rmetav1.DeleteOptions{
			Uid: itm.Metadata.Uid,
		}); err != nil && !grpcerr.IsNotFound(err) {
			return err
		}
	}

	return nil
}

func (c *Controller) cleanupUsers(ctx context.Context, dp *enterprisev1.DirectoryProvider) error {
	itmList, err := c.listDirectoryProviderUsers(ctx, dp)
	if err != nil {
		return err
	}

	for _, itm := range itmList {
		userUID := itm.Status.GetUserRef().GetUid()
		if userUID == "" {
			continue
		}

		_, err := c.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{
			Uid: userUID,
		})
		if err == nil {
			continue
		}
		if !grpcerr.IsNotFound(err) {
			return err
		}

		if _, err := c.octeliumC.EnterpriseC().DeleteDirectoryProviderUser(ctx, &rmetav1.DeleteOptions{
			Uid: itm.Metadata.Uid,
		}); err != nil && !grpcerr.IsNotFound(err) {
			return err
		}

		zap.L().Info("Removed a directoryProviderUser whose User was deleted",
			zap.String("name", itm.Metadata.Name), zap.String("userUID", userUID))
	}

	return nil
}

func (c *Controller) cleanupGroups(ctx context.Context, dp *enterprisev1.DirectoryProvider) error {
	itmList, err := c.listDirectoryProviderGroups(ctx, dp)
	if err != nil {
		return err
	}

	for _, itm := range itmList {
		groupUID := itm.Status.GetGroupRef().GetUid()
		if groupUID == "" {
			continue
		}

		_, err := c.octeliumC.CoreC().GetGroup(ctx, &rmetav1.GetOptions{
			Uid: groupUID,
		})
		if err == nil {
			continue
		}
		if !grpcerr.IsNotFound(err) {
			return err
		}

		if _, err := c.octeliumC.EnterpriseC().DeleteDirectoryProviderGroup(ctx, &rmetav1.DeleteOptions{
			Uid: itm.Metadata.Uid,
		}); err != nil && !grpcerr.IsNotFound(err) {
			return err
		}

		zap.L().Info("Removed a directoryProviderGroup whose Group was deleted",
			zap.String("name", itm.Metadata.Name), zap.String("groupUID", groupUID))
	}

	return nil
}

func (c *Controller) listDirectoryProviderUsers(ctx context.Context,
	dp *enterprisev1.DirectoryProvider) ([]*enterprisev1.DirectoryProviderUser, error) {
	var ret []*enterprisev1.DirectoryProviderUser
	var page uint32

	for {
		itmList, err := c.octeliumC.EnterpriseC().ListDirectoryProviderUser(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", dp.Metadata.Uid),
			},
			Paginate:     true,
			ItemsPerPage: itemsPerPage,
			Page:         page,
		})
		if err != nil {
			return nil, err
		}

		ret = append(ret, itmList.Items...)

		if itmList.ListResponseMeta == nil || !itmList.ListResponseMeta.HasMore {
			return ret, nil
		}

		page = page + 1
	}
}

func (c *Controller) listDirectoryProviderGroups(ctx context.Context,
	dp *enterprisev1.DirectoryProvider) ([]*enterprisev1.DirectoryProviderGroup, error) {
	var ret []*enterprisev1.DirectoryProviderGroup
	var page uint32

	for {
		itmList, err := c.octeliumC.EnterpriseC().ListDirectoryProviderGroup(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", dp.Metadata.Uid),
			},
			Paginate:     true,
			ItemsPerPage: itemsPerPage,
			Page:         page,
		})
		if err != nil {
			return nil, err
		}

		ret = append(ret, itmList.Items...)

		if itmList.ListResponseMeta == nil || !itmList.ListResponseMeta.HasMore {
			return ret, nil
		}

		page = page + 1
	}
}
