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
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/auditutils"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"google.golang.org/grpc/status"
)

const activityInsertBatch = 100

const (
	activityTriage  = 1
	activityComment = 2
)

const activityCols = `uid, detection_uid, created_at, type, user_uid, user_name,
	old_status, old_verdict, old_assignee_uid, old_assignee_name,
	new_status, new_verdict, new_assignee_uid, new_assignee_name, text`

type activity struct {
	item         *riskv1.DetectionActivity
	detectionUID string
}

func newActivity(detectionUID string, userRef *metav1.ObjectReference, now time.Time) *activity {
	return &activity{
		item: &riskv1.DetectionActivity{
			Uid:       vutils.UUIDv7(),
			CreatedAt: pbutils.Timestamp(now),
			UserRef:   userRef,
		},
		detectionUID: detectionUID,
	}
}

func getActivityValue(triage *riskv1.Detection_Status_Triage) *riskv1.DetectionActivity_Triage_Value {
	if triage == nil {
		return nil
	}

	return &riskv1.DetectionActivity_Triage_Value{
		Status:      triage.Status,
		Verdict:     triage.Verdict,
		AssigneeRef: triage.AssigneeRef,
	}
}

func newTriageActivity(detectionUID string, userRef *metav1.ObjectReference,
	newTriage, oldTriage *riskv1.Detection_Status_Triage, reason string, now time.Time) *activity {
	ret := newActivity(detectionUID, userRef, now)
	ret.item.Type = &riskv1.DetectionActivity_Triage_{
		Triage: &riskv1.DetectionActivity_Triage{
			OldValue: getActivityValue(oldTriage),
			NewValue: getActivityValue(newTriage),
			Reason:   reason,
		},
	}

	return ret
}

func (a *activity) values() []any {
	item := a.item
	kind, text := activityComment, item.GetComment().GetText()
	if triage := item.GetTriage(); triage != nil {
		kind, text = activityTriage, triage.Reason
	}

	ret := []any{
		item.Uid, a.detectionUID, item.CreatedAt.AsTime(), kind, item.UserRef.Uid, item.UserRef.Name,
	}
	for _, val := range []*riskv1.DetectionActivity_Triage_Value{
		item.GetTriage().GetOldValue(), item.GetTriage().GetNewValue(),
	} {
		ret = append(ret, nullUint(uint32(val.GetStatus())), nullUint(uint32(val.GetVerdict())),
			nullStr(val.GetAssigneeRef().GetUid()), nullStr(val.GetAssigneeRef().GetName()))
	}

	return append(ret, nullStr(text))
}

type activityValueRow struct {
	status, verdict           sql.NullInt32
	assigneeUID, assigneeName sql.NullString
}

func (r *activityValueRow) toProto() *riskv1.DetectionActivity_Triage_Value {
	if !r.status.Valid {
		return nil
	}

	return &riskv1.DetectionActivity_Triage_Value{
		Status:      riskv1.Detection_Status_Triage_Status(r.status.Int32),
		Verdict:     riskv1.Detection_Status_Triage_Verdict(r.verdict.Int32),
		AssigneeRef: getRef(ucorev1.KindUser, r.assigneeUID.String, r.assigneeName.String),
	}
}

func scanActivity(row rowScanner) (*riskv1.DetectionActivity, error) {
	var uid, detectionUID, userUID, userName string
	var createdAt time.Time
	var kind int32
	var oldValue, newValue activityValueRow
	var text sql.NullString

	if err := row.Scan(&uid, &detectionUID, &createdAt, &kind, &userUID, &userName,
		&oldValue.status, &oldValue.verdict, &oldValue.assigneeUID, &oldValue.assigneeName,
		&newValue.status, &newValue.verdict, &newValue.assigneeUID, &newValue.assigneeName, &text); err != nil {
		return nil, err
	}

	ret := &riskv1.DetectionActivity{
		Uid:       uid,
		CreatedAt: pbutils.Timestamp(createdAt),
		UserRef:   getRef(ucorev1.KindUser, userUID, userName),
	}

	if kind == activityComment {
		ret.Type = &riskv1.DetectionActivity_Comment_{
			Comment: &riskv1.DetectionActivity_Comment{
				Text: text.String,
			},
		}
		return ret, nil
	}

	ret.Type = &riskv1.DetectionActivity_Triage_{
		Triage: &riskv1.DetectionActivity_Triage{
			OldValue: oldValue.toProto(),
			NewValue: newValue.toProto(),
			Reason:   text.String,
		},
	}

	return ret, nil
}

func insertActivities(ctx context.Context, tx *sql.Tx, items []*activity) error {
	for batch := range slices.Chunk(items, activityInsertBatch) {
		var args []any
		rows := make([]string, 0, len(batch))
		for _, item := range batch {
			vals := item.values()
			rows = append(rows, fmt.Sprintf("(%s)", placeholders(len(vals))))
			args = append(args, vals...)
		}

		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`INSERT INTO detection_activity (%s) VALUES %s`,
			activityCols, strings.Join(rows, ", ")), args...); err != nil {
			return err
		}
	}

	return nil
}

type lastTriage struct {
	uid      string
	userName string
}

func getLastTriages(ctx context.Context, q queryer, detectionUIDs []string) (map[string]lastTriage, error) {
	ret := make(map[string]lastTriage)
	err := queryRows(ctx, q, `SELECT detection_uid, MAX(uid), arg_max(user_name, uid) FROM detection_activity
	WHERE type = ? AND detection_uid IN (SELECT unnest(?)) GROUP BY detection_uid`,
		[]any{activityTriage, detectionUIDs}, func(row rowScanner) error {
			var detectionUID string
			var item lastTriage
			if err := row.Scan(&detectionUID, &item.uid, &item.userName); err != nil {
				return err
			}
			ret[detectionUID] = item
			return nil
		})

	return ret, err
}

func (l lastTriage) isAfter(resourceVersion string) bool {
	version, err := uuid.Parse(resourceVersion)

	return err != nil || version.Version() != 7 || version.String() < l.uid
}

func (s *Server) listDetectionActivity(ctx context.Context,
	req *riskv1.ListDetectionActivityOptions) (*riskv1.DetectionActivityList, error) {
	b := &builder{}
	cond, err := getDetectionCond(b, req.DetectionRef)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	var detectionUID string
	switch err := tx.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT uid FROM detection WHERE %s`, cond), b.args...).Scan(&detectionUID); err {
	case nil:
	case sql.ErrNoRows:
		return nil, grpcutils.NotFound("The Detection does not exist")
	default:
		return nil, grpcutils.InternalWithErr(err)
	}

	page, itemsPerPage := getPage(req.Common)
	ret := &riskv1.DetectionActivityList{
		ApiVersion: uriskv1.APIVersion,
		Kind:       "DetectionActivityList",
		ListResponseMeta: &metav1.ListResponseMeta{
			Page:         page,
			ItemsPerPage: itemsPerPage,
		},
	}

	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM detection_activity WHERE detection_uid = ?`,
		detectionUID).Scan(&ret.ListResponseMeta.TotalCount); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	mode := "DESC"
	if req.Common.GetOrderBy().GetMode() == metav1.CommonListOptions_OrderBy_ASC {
		mode = "ASC"
	}

	if err := queryRows(ctx, tx, fmt.Sprintf(
		`SELECT %s FROM detection_activity WHERE detection_uid = ? ORDER BY uid %s LIMIT %d OFFSET %d`,
		activityCols, mode, itemsPerPage, uint64(page)*uint64(itemsPerPage)),
		[]any{detectionUID}, func(row rowScanner) error {
			item, err := scanActivity(row)
			if err != nil {
				return err
			}
			ret.Items = append(ret.Items, item)
			return nil
		}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret.ListResponseMeta.HasMore = uint64(ret.ListResponseMeta.TotalCount) > (uint64(page)+1)*uint64(itemsPerPage)

	return ret, nil
}

func (s *Server) createDetectionComment(ctx context.Context,
	req *riskv1.CreateDetectionCommentRequest, now time.Time) (*riskv1.DetectionActivity, error) {
	if err := riskutils.ValidateComment(req.Text); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	actor, err := s.getActor(ctx, "Commenting on a Detection")
	if err != nil {
		return nil, err
	}

	var ret *riskv1.DetectionActivity
	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		det, err := s.getDetectionRow(ctx, tx, req.DetectionRef)
		if err != nil {
			return err
		}

		act := newActivity(det.item.Metadata.Uid, actor.userRef, now)
		act.item.Type = &riskv1.DetectionActivity_Comment_{
			Comment: &riskv1.DetectionActivity_Comment{
				Text: req.Text,
			},
		}
		ret = act.item

		if err := insertActivities(ctx, tx, []*activity{act}); err != nil {
			return err
		}

		return auditutils.InsertAuditLogs(ctx, tx, actor.newAuditLog(det, nil, now))
	}); err != nil {
		if _, ok := status.FromError(err); ok {
			return nil, err
		}
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}
