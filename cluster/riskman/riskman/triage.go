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
	"database/sql"
	"fmt"

	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/auditutils"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *Server) resolveUser(ctx context.Context, ref *metav1.ObjectReference) (*metav1.ObjectReference, error) {
	opts := &rmetav1.GetOptions{Uid: ref.Uid}
	if ref.Uid == "" {
		opts.Name = ref.Name
	}

	usr, err := s.octeliumC.CoreC().GetUser(ctx, opts)
	if err != nil {
		return nil, getEntityErr(ucorev1.KindUser, err)
	}
	if ref.Name != "" && ref.Name != usr.Metadata.Name {
		return nil, grpcutils.InvalidArg("The uid and the name of the User do not match")
	}

	return getRef(ucorev1.KindUser, usr.Metadata.Uid, usr.Metadata.Name), nil
}

func getEntityErr(kind string, err error) error {
	switch {
	case grpcerr.IsNotFound(err):
		return grpcutils.NotFound("The %s does not exist", kind)
	case grpcerr.IsInvalidArg(err):
		return grpcutils.InvalidArg("Invalid %s reference", kind)
	default:
		return grpcutils.InternalWithErr(err)
	}
}

func isSameRef(a, b *metav1.ObjectReference) bool {
	return a.GetUid() == b.GetUid()
}

func getTriage(cur *riskv1.Detection_Status_Triage, req *riskv1.TriageDetectionRequest,
	userRef, assigneeRef *metav1.ObjectReference, now time.Time) (*riskv1.Detection_Status_Triage, error) {
	ret := &riskv1.Detection_Status_Triage{
		Status:      cur.Status,
		Verdict:     cur.Verdict,
		AssigneeRef: cur.AssigneeRef,
		Reason:      cur.Reason,
		UserRef:     cur.UserRef,
		UpdatedAt:   cur.UpdatedAt,
	}

	isClosed := cur.Status == riskv1.Detection_Status_Triage_CLOSED

	if req.Status != riskv1.Detection_Status_Triage_STATUS_UNSET {
		ret.Status = req.Status
	}

	switch {
	case req.Verdict != riskv1.Detection_Status_Triage_VERDICT_UNSET:
		ret.Verdict = req.Verdict
	case isClosed && ret.Status != riskv1.Detection_Status_Triage_CLOSED && riskutils.IsClosingVerdict(ret.Verdict):
		ret.Verdict = riskv1.Detection_Status_Triage_VERDICT_UNSET
	}

	switch {
	case req.Unassign:
		ret.AssigneeRef = nil
	case assigneeRef != nil:
		ret.AssigneeRef = assigneeRef
	}

	if ret.Status == riskv1.Detection_Status_Triage_CLOSED {
		if ret.Verdict == riskv1.Detection_Status_Triage_VERDICT_UNSET {
			return nil, grpcutils.InvalidArg("Closing a Detection requires a verdict")
		}
		if (!isClosed || ret.Verdict != cur.Verdict) && req.Reason == "" {
			return nil, grpcutils.InvalidArg("Closing a Detection or changing its verdict requires a reason")
		}
	}

	isSet := req.Status != riskv1.Detection_Status_Triage_STATUS_UNSET ||
		req.Verdict != riskv1.Detection_Status_Triage_VERDICT_UNSET
	if ret.Status != cur.Status || ret.Verdict != cur.Verdict || (isSet && isNewReason(cur, req)) {
		ret.Reason = req.Reason
		ret.UserRef = userRef
		ret.UpdatedAt = pbutils.Timestamp(now)
	}

	return ret, nil
}

func isNewReason(cur *riskv1.Detection_Status_Triage, req *riskv1.TriageDetectionRequest) bool {
	return req.Reason != "" && req.Reason != cur.Reason
}

func isTriageChanged(a, b *riskv1.Detection_Status_Triage) bool {
	return a.Status != b.Status || a.Verdict != b.Verdict || !isSameRef(a.AssigneeRef, b.AssigneeRef) ||
		a.Reason != b.Reason
}

func (s *Server) triageDetection(ctx context.Context,
	req *riskv1.TriageDetectionRequest, now time.Time) (*riskv1.TriageDetectionResponse, error) {
	if err := riskutils.ValidateTriageDetection(req); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	actor, err := s.getActor(ctx, "Triaging Detections")
	if err != nil {
		return nil, err
	}

	var assigneeRef *metav1.ObjectReference
	if req.AssigneeRef != nil {
		assigneeRef, err = s.resolveUser(ctx, req.AssigneeRef)
		if err != nil {
			return nil, err
		}
	}

	ret := &riskv1.TriageDetectionResponse{}

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		return s.doTriageDetection(ctx, tx, req, ret, actor, assigneeRef, now)
	}); err != nil {
		if _, ok := status.FromError(err); ok {
			return nil, err
		}
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

func (s *Server) doTriageDetection(ctx context.Context, tx *sql.Tx, req *riskv1.TriageDetectionRequest,
	ret *riskv1.TriageDetectionResponse, actor *actor, assigneeRef *metav1.ObjectReference, now time.Time) error {
	uids := make([]string, 0, len(req.DetectionRefs))
	for _, ref := range req.DetectionRefs {
		uids = append(uids, ref.Uid)
	}

	detections, err := listDetections(ctx, tx, `uid IN (SELECT unnest(?))`, []any{uids})
	if err != nil {
		return err
	}

	byUID := make(map[string]*detection)
	for _, det := range detections {
		byUID[det.item.Metadata.Uid] = det
	}

	lastTriages, err := getLastTriages(ctx, tx, uids)
	if err != nil {
		return err
	}

	var changed []*savedDetection
	var activities []*activity
	var changedPaths [][]string
	for _, ref := range req.DetectionRefs {
		det, ok := byUID[ref.Uid]
		if !ok {
			return grpcutils.NotFound("The Detection %s does not exist", ref.Uid)
		}

		md := det.item.Metadata
		if ref.Name != "" && ref.Name != md.Name {
			return grpcutils.InvalidArg("The uid and the name of the Detection do not match")
		}
		if last := lastTriages[ref.Uid]; last.isAfter(ref.ResourceVersion) {
			if last.uid == "" {
				return status.Errorf(codes.FailedPrecondition,
					"Invalid resourceVersion for the Detection %s. Please try again", md.Name)
			}
			return status.Errorf(codes.FailedPrecondition,
				"The User %s has already changed the triage of the Detection %s. Please try again", last.userName, md.Name)
		}

		cur := det.item.Status.Triage
		triage, err := getTriage(cur, req, actor.userRef, assigneeRef, now)
		if err != nil {
			return err
		}

		if isTriageChanged(cur, triage) || isNewReason(cur, req) {
			det.snapshot(now)

			activities = append(activities, newTriageActivity(md.Uid, actor.userRef, triage, cur, req.Reason, now))
			changedPaths = append(changedPaths, getTriageChangedPaths(triage, cur))

			if cur.Status == riskv1.Detection_Status_Triage_OPEN &&
				triage.Status != cur.Status && det.item.Status.TriagedAt == nil {
				det.item.Status.TriagedAt = pbutils.Timestamp(now)
			}

			det.item.Status.Triage = triage
			det.setActive(now)

			if triage.Status == riskv1.Detection_Status_Triage_CLOSED && det.item.Status.ClosedAt == nil {
				det.item.Status.ClosedAt = pbutils.Timestamp(now)
			}

			changed = append(changed, &savedDetection{
				det:       det,
				actorRef:  actor.sessionRef,
				operation: actor.operation,
			})
		}
	}

	if err := s.saveDetections(ctx, tx, changed, now); err != nil {
		return err
	}

	if err := insertActivities(ctx, tx, activities); err != nil {
		return err
	}

	auditLogs := make([]*enterprisev1.AuditLog, 0, len(changed))
	for i, item := range changed {
		auditLogs = append(auditLogs, actor.newAuditLog(item.det, changedPaths[i], now))
	}
	if err := auditutils.InsertAuditLogs(ctx, tx, auditLogs...); err != nil {
		return err
	}

	for _, ref := range req.DetectionRefs {
		md := byUID[ref.Uid].item.Metadata
		ret.DetectionRefs = append(ret.DetectionRefs, &metav1.ObjectReference{
			ApiVersion:      uriskv1.APIVersion,
			Kind:            uriskv1.KindDetection,
			Uid:             md.Uid,
			Name:            md.Name,
			ResourceVersion: md.ResourceVersion,
		})
	}

	return nil
}

func (s *Server) resolveEntity(ctx context.Context,
	ref *metav1.ObjectReference) (*metav1.ObjectReference, *metav1.ObjectReference, error) {
	if err := riskutils.ValidateEntityRef(ref); err != nil {
		return nil, nil, grpcutils.InvalidArgWithErr(err)
	}

	if riskutils.GetEntityKind(ref) == riskv1.EntityRisk_USER {
		userRef, err := s.resolveUser(ctx, ref)
		if err != nil {
			return nil, nil, err
		}
		return userRef, nil, nil
	}

	opts := &rmetav1.GetOptions{Uid: ref.Uid}
	if ref.Uid == "" {
		opts.Name = ref.Name
	}

	sess, err := s.octeliumC.CoreC().GetSession(ctx, opts)
	if err != nil {
		return nil, nil, getEntityErr(ucorev1.KindSession, err)
	}
	if ref.Name != "" && ref.Name != sess.Metadata.Name {
		return nil, nil, grpcutils.InvalidArg("The uid and the name of the Session do not match")
	}

	owner := sess.GetStatus().GetUserRef()
	if owner.GetUid() == "" {
		return nil, nil, grpcutils.InvalidArg("The Session has no User")
	}

	return getRef(ucorev1.KindUser, owner.Uid, owner.Name),
		getRef(ucorev1.KindSession, sess.Metadata.Uid, sess.Metadata.Name), nil
}

func (s *Server) createDetection(ctx context.Context,
	req *riskv1.CreateDetectionRequest, now time.Time) (*riskv1.Detection, error) {
	if err := riskutils.ValidateCreateDetection(req); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	actor, err := s.getActor(ctx, "Creating a Detection")
	if err != nil {
		return nil, err
	}

	userRef, sessRef, err := s.resolveEntity(ctx, req.EntityRef)
	if err != nil {
		return nil, err
	}

	duration := riskutils.GetManualDuration(req)
	verdict := riskv1.Detection_Status_Triage_TRUE_POSITIVE
	if req.Duration != nil {
		verdict = riskv1.Detection_Status_Triage_VERDICT_UNSET
	}

	status := &riskv1.Detection_Status{
		Mode:           riskv1.DetectionRule_Spec_ALERT,
		Severity:       req.Severity,
		BaseScore:      riskutils.GetBaseScore(req.Severity, req.BaseScore),
		UserRef:        userRef,
		SessionRef:     sessRef,
		FirstMatchAt:   pbutils.Timestamp(now),
		LastMatchAt:    pbutils.Timestamp(now),
		MatchCount:     1,
		ActiveAt:       pbutils.Timestamp(now),
		MergeExpiresAt: pbutils.Timestamp(now),
		Triage: &riskv1.Detection_Status_Triage{
			Status:      riskv1.Detection_Status_Triage_INVESTIGATING,
			Verdict:     verdict,
			AssigneeRef: actor.userRef,
			Reason:      req.Reason,
			UserRef:     actor.userRef,
			UpdatedAt:   pbutils.Timestamp(now),
		},
		TriagedAt: pbutils.Timestamp(now),
		Type: &riskv1.Detection_Status_Manual_{
			Manual: &riskv1.Detection_Status_Manual{
				UserRef: actor.userRef,
				Reason:  req.Reason,
			},
		},
	}
	status.EntityRef = getEntityRef(status, riskutils.GetEntityKind(req.EntityRef))

	det := &detection{
		item: &riskv1.Detection{
			ApiVersion: uriskv1.APIVersion,
			Kind:       uriskv1.KindDetection,
			Metadata: &metav1.Metadata{
				Uid:  uuid.New().String(),
				Name: getRandomName(manualDetectionPrefix, maxDetectionNamePrefix),
			},
			Spec:   &riskv1.Detection_Spec{},
			Status: status,
		},
		anchorAt: now,
		duration: duration,
		isNew:    true,
	}

	act := newTriageActivity(det.item.Metadata.Uid, actor.userRef, status.Triage, nil, req.Reason, now)

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.saveDetection(ctx, tx, det, actor.sessionRef, actor.operation, now); err != nil {
			return err
		}
		if err := insertActivities(ctx, tx, []*activity{act}); err != nil {
			return err
		}
		return auditutils.InsertAuditLogs(ctx, tx, actor.newAuditLog(det, nil, now))
	}); err != nil {
		return nil, grpcutils.InternalWithErr(fmt.Errorf("Could not create the Detection: %w", err))
	}

	addDetections(ctx, []*riskv1.Detection{det.item})

	return det.getProto(now), nil
}
