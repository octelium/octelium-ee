// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"context"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"go.uber.org/zap"
)

const (
	usersInterval = time.Minute
	usersPageSize = 200
)

func (s *Server) runUsers(ctx context.Context) {
	runLoop(ctx, usersInterval, func(ctx context.Context) {
		if err := s.syncUsers(ctx); err != nil {
			zap.L().Warn("Could not sync Users", zap.Error(err))
		}
	})
}

func (s *Server) listUsers(ctx context.Context) ([]*corev1.User, error) {
	var ret []*corev1.User
	for page := uint32(0); ; page++ {
		usrList, err := s.octeliumC.CoreC().ListUser(ctx, &rmetav1.ListOptions{
			Paginate:     true,
			Page:         page,
			ItemsPerPage: usersPageSize,
			OrderBy: []*rmetav1.ListOptions_OrderBy{
				{
					Type: rmetav1.ListOptions_OrderBy_TYPE_CREATED_AT,
				},
			},
		})
		if err != nil {
			return nil, err
		}

		ret = append(ret, usrList.Items...)
		if !usrList.ListResponseMeta.GetHasMore() {
			return ret, nil
		}
	}
}

func (s *Server) syncUsers(ctx context.Context) error {
	users, err := s.listUsers(ctx)
	if err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM dim_user`); err != nil {
		return err
	}

	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO dim_user (uid, name, type, groups, display_name, pic_url) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, usr := range users {
		groups := usr.GetSpec().GetGroups()
		if groups == nil {
			groups = []string{}
		}

		if _, err := stmt.ExecContext(ctx,
			usr.Metadata.Uid, usr.Metadata.Name, int32(usr.GetSpec().GetType()), groups,
			nullStr(usr.Metadata.DisplayName), nullStr(usr.Metadata.PicURL)); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	s.mu.Lock()
	s.usersSynced = true
	s.mu.Unlock()

	return nil
}

func (s *Server) isUsersSynced() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.usersSynced
}
