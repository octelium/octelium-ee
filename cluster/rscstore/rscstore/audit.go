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
	"fmt"
	"strings"

	"github.com/doug-martin/goqu/v9"
	"github.com/octelium/octelium-ee/cluster/common/auditutils"
	"github.com/octelium/octelium-ee/cluster/common/diffutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type auditLogResource struct {
	rsc    umetav1.ResourceObjectI
	oldRsc umetav1.ResourceObjectI
}

func (s *Server) startProcessAuditLogLoop(ctx context.Context) {
	defer zap.L().Debug("Exiting process loop")

	for {
		select {
		case <-ctx.Done():
			return
		case lr := <-s.auditLogItem:
			s.processAuditLog(ctx, lr.rsc, lr.oldRsc)
		}
	}
}

func (s *Server) processAuditLog(ctx context.Context, rsc, oldRsc umetav1.ResourceObjectI) error {

	if rsc == nil || rsc.GetMetadata() == nil || rsc.GetMetadata().ActorRef == nil {
		return nil
	}

	sess, err := s.getSessionFromActorRef(ctx, rsc.GetMetadata().ActorRef)
	if err != nil {
		zap.L().Warn("Could not getSessionFromActorRef")
	}

	lg := auditutils.NewAuditLog(&auditutils.Opts{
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

	switch {
	case strings.HasPrefix(lg.Entry.Package, "octelium.api.main.user"):
		return nil
	}

	lgs := plog.NewLogs()
	lgs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty()
	logRecords := lgs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
	lr := logRecords.AppendEmpty()

	convertLogRecord(lg, lr)

	_, err = s.client.Export(ctx, plogotlp.NewExportRequestFromLogs(lgs))
	return err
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
		return nil, err
	}

	if err := pbutils.UnmarshalJSON(rscJSON, ret); err != nil {
		return nil, err
	}

	return ret, nil
}

func convertLogRecord(in *enterprisev1.AuditLog, ret plog.LogRecord) {
	inMap := pbutils.MustConvertToMap(in)

	ret.SetTimestamp(pcommon.NewTimestampFromTime(in.Metadata.CreatedAt.AsTime()))
	ret.SetObservedTimestamp(pcommon.NewTimestampFromTime(in.Metadata.CreatedAt.AsTime()))
	ret.SetSeverityNumber(plog.SeverityNumberInfo)
	ret.SetSeverityText(plog.SeverityNumberInfo.String())
	ret.Body().SetEmptyMap().FromRaw(inMap)
}
