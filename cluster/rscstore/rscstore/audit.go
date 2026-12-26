// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package rscstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/doug-martin/goqu/v9"
	"github.com/octelium/octelium-ee/cluster/common/auditutils"
	"github.com/octelium/octelium-ee/cluster/common/diffutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *Server) startExportAuditLogLoop(ctx context.Context) {
	auditutils.RunExport(ctx, s.getAuditExportOpts())
}

func (s *Server) getAuditExportOpts() *auditutils.ExportOpts {
	return &auditutils.ExportOpts{
		DB:     s.db,
		Client: s.client,
		WithTx: s.withTx,
	}
}

func (s *Server) setAuditedVersions(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT resource_version FROM resources WHERE resource_version <> ''`)
	if err != nil {
		return err
	}
	defer rows.Close()

	s.auditedVersions = make(map[string]struct{})
	for rows.Next() {
		var resourceVersion string
		if err := rows.Scan(&resourceVersion); err != nil {
			return err
		}
		s.auditedVersions[resourceVersion] = struct{}{}
	}

	return rows.Err()
}

func (s *Server) getAuditLogs(ctx context.Context, rsc, oldRsc umetav1.ResourceObjectI) []*enterprisev1.AuditLog {
	if rsc == nil || rsc.GetMetadata() == nil || rsc.GetMetadata().ActorRef == nil {
		return nil
	}

	if _, ok := s.auditedVersions[rsc.GetMetadata().ResourceVersion]; ok {
		return nil
	}

	sess, err := s.getSessionFromActorRef(ctx, rsc.GetMetadata().ActorRef)
	if err != nil {
		zap.L().Warn("Could not getSessionFromActorRef", zap.Error(err))
	}

	ret := auditutils.NewAuditLog(&auditutils.Opts{
		Resource:  rsc,
		ActorRef:  rsc.GetMetadata().ActorRef,
		Session:   sess,
		Operation: rsc.GetMetadata().ActorOperation,
		CreatedAt: func() *timestamppb.Timestamp {
			if rsc.GetMetadata().UpdatedAt != nil {
				return rsc.GetMetadata().UpdatedAt
			}

			return rsc.GetMetadata().CreatedAt
		}(),
		ChangedPaths: diffutils.CollapseChangedPaths(diffutils.GetChangedPaths(oldRsc, rsc)),
	})

	if strings.HasPrefix(ret.Entry.Package, "octelium.api.main.user") {
		return nil
	}

	return []*enterprisev1.AuditLog{ret}
}

func (s *Server) getSessionFromActorRef(ctx context.Context, actorRef *metav1.ObjectReference) (*corev1.Session, error) {

	ds := goqu.From("resources").Where(goqu.L(`uid`).Eq(actorRef.Uid)).
		Select(
			goqu.L(fmt.Sprintf(`CAST(rsc AS %s)`, kindVarchar)),
		)
	sqln, sqlargs, err := ds.ToSQL()
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret := &corev1.Session{}

	var rscJSON []byte

	if err := s.db.QueryRowContext(ctx, sqln, sqlargs...).Scan(&rscJSON); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return s.octeliumC.CoreC().GetSession(ctx, &rmetav1.GetOptions{Uid: actorRef.Uid})
		}

		return nil, err
	}

	if err := pbutils.UnmarshalJSON(rscJSON, ret); err != nil {
		return nil, err
	}

	return ret, nil
}
