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

	"github.com/octelium/octelium-ee/cluster/common/auditutils"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type actor struct {
	sessionRef *metav1.ObjectReference
	userRef    *metav1.ObjectReference
	sess       *corev1.Session
	operation  string
}

func (s *Server) getActor(ctx context.Context, action string) (*actor, error) {
	sess, err := riskutils.GetActorSession(ctx, s.octeliumC.CoreC())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	userRef := sess.GetStatus().GetUserRef()
	if userRef.GetUid() == "" {
		return nil, status.Errorf(codes.PermissionDenied, "%s requires an authenticated User", action)
	}

	return &actor{
		sessionRef: riskutils.GetActorRef(ctx),
		userRef:    getRef(ucorev1.KindUser, userRef.Uid, userRef.Name),
		sess:       sess,
		operation:  riskutils.GetActorOperation(ctx),
	}, nil
}

func (a *actor) newAuditLog(det *detection, changedPaths []string, now time.Time) *enterprisev1.AuditLog {
	return auditutils.NewAuditLog(&auditutils.Opts{
		Resource:     det.item,
		ActorRef:     a.sessionRef,
		Session:      a.sess,
		Operation:    a.operation,
		CreatedAt:    pbutils.Timestamp(now),
		ChangedPaths: changedPaths,
	})
}

func getTriageChangedPaths(newTriage, oldTriage *riskv1.Detection_Status_Triage) []string {
	var ret []string
	if newTriage.Status != oldTriage.Status {
		ret = append(ret, "status.triage.status")
	}
	if newTriage.Verdict != oldTriage.Verdict {
		ret = append(ret, "status.triage.verdict")
	}
	if !isSameRef(newTriage.AssigneeRef, oldTriage.AssigneeRef) {
		ret = append(ret, "status.triage.assigneeRef")
	}
	if newTriage.Reason != oldTriage.Reason {
		ret = append(ret, "status.triage.reason")
	}

	return ret
}

func (s *Server) getAuditExportOpts() *auditutils.ExportOpts {
	return &auditutils.ExportOpts{
		DB:     s.db,
		Client: s.logC,
		WithTx: s.withTx,
	}
}

func (s *Server) runAuditLogs(ctx context.Context) {
	auditutils.RunExport(ctx, s.getAuditExportOpts())
}

func (s *Server) exportAuditLogs(ctx context.Context) error {
	return auditutils.ExportAuditLogs(ctx, s.getAuditExportOpts())
}
