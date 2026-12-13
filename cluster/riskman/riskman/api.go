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
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	defaultItemsPerPage = 50
	maxItemsPerPage     = 500
	maxPreviewRange     = 7 * 24 * time.Hour
	maxPreviewItems     = 100
	maxPreviewMatches   = 100000
	maxPreviewBytes     = 3 << 20
	maxTopItems         = 10
	maxStatusGaps       = 20
)

type srvMain struct {
	riskv1.UnimplementedMainServiceServer
	s *Server
}

func (s *srvMain) GetSignal(ctx context.Context, req *metav1.GetOptions) (*riskv1.Signal, error) {
	return s.s.getSignal(ctx, req)
}

func (s *srvMain) ListSignal(ctx context.Context, req *riskv1.ListSignalOptions) (*riskv1.SignalList, error) {
	return s.s.listSignal(ctx, req)
}

func (s *srvMain) GetSignalSummary(ctx context.Context, req *riskv1.GetSignalSummaryRequest) (*riskv1.GetSignalSummaryResponse, error) {
	return s.s.getSignalSummary(ctx, req, time.Now().UTC())
}

func (s *srvMain) GetStatus(ctx context.Context, req *riskv1.GetStatusRequest) (*riskv1.GetStatusResponse, error) {
	return s.s.getStatus(ctx)
}

func (s *srvMain) DismissSignal(ctx context.Context, req *riskv1.DismissSignalRequest) (*riskv1.Signal, error) {
	return s.s.dismissSignal(ctx, req, time.Now().UTC())
}

func (s *srvMain) GetEntityRisk(ctx context.Context, req *riskv1.GetEntityRiskRequest) (*riskv1.EntityRisk, error) {
	return s.s.getEntityRisk(ctx, req.EntityRef)
}

func (s *srvMain) ListEntityRisk(ctx context.Context, req *riskv1.ListEntityRiskOptions) (*riskv1.EntityRiskList, error) {
	return s.s.listEntityRisk(ctx, req)
}

func (s *srvMain) SetEntityRisk(ctx context.Context, req *riskv1.SetEntityRiskRequest) (*riskv1.EntityRisk, error) {
	return s.s.setEntityRisk(ctx, req, time.Now().UTC())
}

func (s *srvMain) ClearEntityRisk(ctx context.Context, req *riskv1.ClearEntityRiskRequest) (*riskv1.EntityRisk, error) {
	return s.s.clearEntityRisk(ctx, req)
}

func (s *srvMain) AcknowledgeCase(ctx context.Context, req *riskv1.AcknowledgeCaseRequest) (*riskv1.Case, error) {
	return s.s.acknowledgeCase(ctx, req)
}

func (s *srvMain) ResolveCase(ctx context.Context, req *riskv1.ResolveCaseRequest) (*riskv1.Case, error) {
	return s.s.resolveCase(ctx, req, time.Now().UTC())
}

func (s *srvMain) ReopenCase(ctx context.Context, req *riskv1.ReopenCaseRequest) (*riskv1.Case, error) {
	return s.s.reopenCase(ctx, req)
}

func (s *srvMain) PreviewDetection(ctx context.Context, req *riskv1.PreviewDetectionRequest) (*riskv1.PreviewDetectionResponse, error) {
	return s.s.previewDetection(ctx, req, time.Now().UTC())
}

const signalCols = `uid, name, detection_uid, detection_name, severity, category,
	user_uid, user_name, session_uid, session_name, device_uid, device_name, service_uid, service_name, source_ip,
	first_at, last_at, match_count, measures, labels, evidence, state, coverage, created_at, updated_at,
	dismissed_at, dismiss_reason, case_uid, case_name, case_dismissed`

func scanSignal(row rowScanner) (*riskv1.Signal, error) {
	var uid, name, detectionUID, detectionName string
	var severity, category, state, coverage int32
	var refs matchRefs
	var firstAt, lastAt, createdAt, updatedAt time.Time
	var matchCount uint32
	var measures, labels sql.NullString
	var evidence any
	var dismissedAt sql.NullTime
	var dismissReason, caseUID, caseName sql.NullString
	var caseDismissed sql.NullBool

	refDests, setRefs := scanRefs(&refs)

	dests := []any{&uid, &name, &detectionUID, &detectionName, &severity, &category}
	dests = append(dests, refDests...)
	dests = append(dests, &firstAt, &lastAt, &matchCount, &measures, &labels, &evidence,
		&state, &coverage, &createdAt, &updatedAt,
		&dismissedAt, &dismissReason, &caseUID, &caseName, &caseDismissed)

	if err := row.Scan(dests...); err != nil {
		return nil, err
	}

	setRefs()

	ret := &riskv1.Signal{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindSignal,
		Metadata: &metav1.Metadata{
			Uid:       uid,
			Name:      name,
			CreatedAt: pbutils.Timestamp(createdAt),
			UpdatedAt: pbutils.Timestamp(updatedAt),
		},
		Spec: &riskv1.Signal_Spec{
			DetectionRef: getDetectionRef(detectionUID, detectionName),
			Severity:     riskv1.Severity(severity),
			Category:     riskv1.Detection_Spec_Category(category),
			UserRef:      getRef(ucorev1.KindUser, refs.userUID, refs.userName),
			SessionRef:   getRef(ucorev1.KindSession, refs.sessionUID, refs.sessionName),
			DeviceRef:    getRef(ucorev1.KindDevice, refs.deviceUID, refs.deviceName),
			ServiceRef:   getRef(ucorev1.KindService, refs.serviceUID, refs.serviceName),
			SourceIP:     refs.sourceIP,
			FirstEventAt: pbutils.Timestamp(firstAt),
			LastEventAt:  pbutils.Timestamp(lastAt),
			MatchCount:   matchCount,
		},
		Status: &riskv1.Signal_Status{
			State:     riskv1.Signal_Status_State(state),
			Coverage:  riskv1.Signal_Status_Coverage(coverage),
			ExpiresAt: pbutils.Timestamp(lastAt.Add(riskutils.GetSignalLifetime(riskv1.Severity(severity)))),
		},
	}

	if caseUID.Valid {
		ret.Status.CaseRef = getRiskRef(uriskv1.KindCase, caseUID.String, caseName.String)
	}

	switch {
	case dismissedAt.Valid:
		ret.Status.Dismissal = &riskv1.Signal_Status_Dismissal{
			CreatedAt: pbutils.Timestamp(dismissedAt.Time),
			Reason:    dismissReason.String,
		}
	case caseDismissed.Bool:
		ret.Status.Dismissal = &riskv1.Signal_Status_Dismissal{
			Reason: "Dismissed by its Case resolution",
		}
	}

	if measures.Valid {
		if err := json.Unmarshal([]byte(measures.String), &ret.Spec.Measures); err != nil {
			return nil, err
		}
	}
	if labels.Valid {
		if err := json.Unmarshal([]byte(labels.String), &ret.Spec.Labels); err != nil {
			return nil, err
		}
	}

	for _, id := range toStrings(evidence) {
		ret.Spec.Evidence = append(ret.Spec.Evidence, &riskv1.Event{Id: id})
	}

	return ret, nil
}

func refCond(b *builder, uidCol, nameCol string, ref *metav1.ObjectReference) (string, error) {
	switch {
	case ref.Uid != "":
		return fmt.Sprintf("%s = %s", uidCol, b.p(ref.Uid)), nil
	case ref.Name != "":
		return fmt.Sprintf("%s = %s", nameCol, b.p(ref.Name)), nil
	default:
		return "", grpcutils.InvalidArg("Either the uid or the name of the reference must be set")
	}
}

func getTime(arg *timestamppb.Timestamp, def time.Time) (time.Time, error) {
	if arg == nil {
		return def, nil
	}

	if err := arg.CheckValid(); err != nil {
		return time.Time{}, grpcutils.InvalidArg("Invalid timestamp: %s", err)
	}

	return arg.AsTime(), nil
}

func (s *Server) getSignal(ctx context.Context, req *metav1.GetOptions) (*riskv1.Signal, error) {
	b := &builder{}
	cond, err := refCond(b, "uid", "name", &metav1.ObjectReference{Uid: req.Uid, Name: req.Name})
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	ret, err := scanSignal(tx.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT %s FROM signal WHERE %s`, signalCols, cond), b.args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, grpcutils.NotFound("Signal not found")
		}
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := s.setEvidence(ctx, tx, ret); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

const eventCols = `id, kind, ts, outcome, reason, mode, action, target, code,
	user_uid, user_name, session_uid, session_name, device_uid, device_name,
	service_uid, service_name, namespace_uid, namespace_name, source_ip, country, asn, flags`

func scanEvent(row rowScanner) (*riskv1.Event, error) {
	var id string
	var kind, outcome, mode int32
	var ts time.Time
	var reason, action, target, sourceIP, country sql.NullString
	var code sql.NullInt32
	var asn sql.NullInt64
	var flags uint32
	refs := make([]sql.NullString, 10)

	dests := []any{&id, &kind, &ts, &outcome, &reason, &mode, &action, &target, &code}
	for i := range refs {
		dests = append(dests, &refs[i])
	}
	dests = append(dests, &sourceIP, &country, &asn, &flags)

	if err := row.Scan(dests...); err != nil {
		return nil, err
	}

	return &riskv1.Event{
		Kind:         riskv1.Event_Kind(kind),
		Id:           id,
		CreatedAt:    pbutils.Timestamp(ts),
		Outcome:      riskv1.Event_Outcome(outcome),
		Reason:       reason.String,
		Mode:         corev1.Service_Spec_Mode(mode),
		Action:       action.String,
		Target:       target.String,
		Code:         code.Int32,
		UserRef:      getRef(ucorev1.KindUser, refs[0].String, refs[1].String),
		SessionRef:   getRef(ucorev1.KindSession, refs[2].String, refs[3].String),
		DeviceRef:    getRef(ucorev1.KindDevice, refs[4].String, refs[5].String),
		ServiceRef:   getRef(ucorev1.KindService, refs[6].String, refs[7].String),
		NamespaceRef: getRef(ucorev1.KindNamespace, refs[8].String, refs[9].String),
		SourceIP:     sourceIP.String,
		Country:      country.String,
		Asn:          asn.Int64,
		Flags:        getFlagsFromMask(flags),
	}, nil
}

func (s *Server) setEvidence(ctx context.Context, q queryer, sigs ...*riskv1.Signal) error {
	var args []any
	for _, sig := range sigs {
		for _, ev := range sig.Spec.Evidence {
			args = append(args, ev.Id)
		}
	}

	if len(args) == 0 {
		return nil
	}

	rows, err := q.QueryContext(ctx,
		fmt.Sprintf(`SELECT %s FROM event WHERE id IN (%s)`, eventCols, placeholders(len(args))), args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	events := make(map[string]*riskv1.Event)
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return err
		}
		events[ev.Id] = ev
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, sig := range sigs {
		for i, ev := range sig.Spec.Evidence {
			if full, ok := events[ev.Id]; ok {
				sig.Spec.Evidence[i] = full
			}
		}
	}

	return nil
}

func (s *Server) listSignal(ctx context.Context, req *riskv1.ListSignalOptions) (*riskv1.SignalList, error) {
	b := &builder{}
	var conds []string

	if !req.IncludeRetracted {
		conds = append(conds, fmt.Sprintf("state = %s", b.p(int32(riskv1.Signal_Status_ACTIVE))))
	}

	for _, item := range []struct {
		ref     *metav1.ObjectReference
		uidCol  string
		nameCol string
	}{
		{ref: req.DetectionRef, uidCol: "detection_uid", nameCol: "detection_name"},
		{ref: req.UserRef, uidCol: "user_uid", nameCol: "user_name"},
		{ref: req.SessionRef, uidCol: "session_uid", nameCol: "session_name"},
		{ref: req.ServiceRef, uidCol: "service_uid", nameCol: "service_name"},
	} {
		if item.ref == nil {
			continue
		}
		cond, err := refCond(b, item.uidCol, item.nameCol, item.ref)
		if err != nil {
			return nil, err
		}
		conds = append(conds, cond)
	}

	if len(req.Severities) > 0 {
		conds = append(conds, b.in("severity", enumArgs(req.Severities)))
	}
	if len(req.Categories) > 0 {
		conds = append(conds, b.in("category", enumArgs(req.Categories)))
	}
	from, err := getTime(req.From, time.Time{})
	if err != nil {
		return nil, err
	}
	to, err := getTime(req.To, time.Time{})
	if err != nil {
		return nil, err
	}
	if req.From != nil && req.To != nil && !from.Before(to) {
		return nil, grpcutils.InvalidArg("from must be before to")
	}

	if req.From != nil {
		conds = append(conds, fmt.Sprintf("last_at >= %s", b.p(from)))
	}
	if req.To != nil {
		conds = append(conds, fmt.Sprintf("first_at < %s", b.p(to)))
	}

	where := "true"
	if len(conds) > 0 {
		where = strings.Join(conds, " AND ")
	}

	page := req.GetCommon().GetPage()
	itemsPerPage := req.GetCommon().GetItemsPerPage()
	switch {
	case itemsPerPage == 0:
		itemsPerPage = defaultItemsPerPage
	case itemsPerPage > maxItemsPerPage:
		itemsPerPage = maxItemsPerPage
	}

	ret := &riskv1.SignalList{
		ApiVersion: uriskv1.APIVersion,
		Kind:       "SignalList",
		ListResponseMeta: &metav1.ListResponseMeta{
			Page:         page,
			ItemsPerPage: itemsPerPage,
		},
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	if err := tx.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT COUNT(*) FROM signal WHERE %s`, where), b.args...).
		Scan(&ret.ListResponseMeta.TotalCount); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := queryRows(ctx, tx, fmt.Sprintf(
		`SELECT %s FROM signal WHERE %s ORDER BY last_at DESC, uid LIMIT %d OFFSET %d`,
		signalCols, where, itemsPerPage, uint64(page)*uint64(itemsPerPage)), b.args, func(row rowScanner) error {
		sig, err := scanSignal(row)
		if err != nil {
			return err
		}
		ret.Items = append(ret.Items, sig)
		return nil
	}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret.ListResponseMeta.HasMore = uint64(ret.ListResponseMeta.TotalCount) > (uint64(page)+1)*uint64(itemsPerPage)

	return ret, nil
}

func (s *Server) getSignalSummary(ctx context.Context,
	req *riskv1.GetSignalSummaryRequest, now time.Time) (*riskv1.GetSignalSummaryResponse, error) {
	to, err := getTime(req.To, now)
	if err != nil {
		return nil, err
	}
	from, err := getTime(req.From, to.Add(-7*24*time.Hour))
	if err != nil {
		return nil, err
	}
	if !from.Before(to) {
		return nil, grpcutils.InvalidArg("from must be before to")
	}

	bucket := time.Hour
	if to.Sub(from) > 2*24*time.Hour {
		bucket = 24 * time.Hour
	}

	where := `state = $1 AND first_at >= $2 AND first_at < $3`
	args := []any{int32(riskv1.Signal_Status_ACTIVE), from.UTC(), to.UTC()}

	ret := &riskv1.GetSignalSummaryResponse{}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM signal WHERE `+where, args...).Scan(&ret.TotalCount); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := queryRows(ctx, tx, `SELECT severity, COUNT(*) FROM signal WHERE `+where+
		` GROUP BY severity ORDER BY severity`, args, func(row rowScanner) error {
		item := &riskv1.GetSignalSummaryResponse_SeverityCount{}
		var severity int32
		if err := row.Scan(&severity, &item.Count); err != nil {
			return err
		}
		item.Severity = riskv1.Severity(severity)
		ret.Severities = append(ret.Severities, item)
		return nil
	}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := queryRows(ctx, tx, `SELECT category, COUNT(*) FROM signal WHERE `+where+
		` GROUP BY category ORDER BY category`, args, func(row rowScanner) error {
		item := &riskv1.GetSignalSummaryResponse_CategoryCount{}
		var category int32
		if err := row.Scan(&category, &item.Count); err != nil {
			return err
		}
		item.Category = riskv1.Detection_Spec_Category(category)
		ret.Categories = append(ret.Categories, item)
		return nil
	}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := queryRows(ctx, tx, fmt.Sprintf(`SELECT detection_uid, any_value(detection_name), COUNT(*) AS c
FROM signal WHERE %s GROUP BY detection_uid ORDER BY c DESC, detection_uid LIMIT %d`, where, maxTopItems),
		args, func(row rowScanner) error {
			var uid, name string
			item := &riskv1.GetSignalSummaryResponse_RefCount{}
			if err := row.Scan(&uid, &name, &item.Count); err != nil {
				return err
			}
			item.Ref = getDetectionRef(uid, name)
			ret.TopDetections = append(ret.TopDetections, item)
			return nil
		}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := queryRows(ctx, tx, fmt.Sprintf(`SELECT user_uid, any_value(user_name), COUNT(*) AS c
FROM signal WHERE %s AND user_uid IS NOT NULL GROUP BY user_uid ORDER BY c DESC, user_uid LIMIT %d`, where, maxTopItems),
		args, func(row rowScanner) error {
			var uid string
			var name sql.NullString
			item := &riskv1.GetSignalSummaryResponse_RefCount{}
			if err := row.Scan(&uid, &name, &item.Count); err != nil {
				return err
			}
			item.Ref = getRef(ucorev1.KindUser, uid, name.String)
			ret.TopUsers = append(ret.TopUsers, item)
			return nil
		}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := queryRows(ctx, tx, fmt.Sprintf(`SELECT epoch_us(first_at) // %d AS b,
	COUNT(*) FILTER (WHERE severity = %d), COUNT(*) FILTER (WHERE severity = %d),
	COUNT(*) FILTER (WHERE severity = %d), COUNT(*) FILTER (WHERE severity = %d)
FROM signal WHERE %s GROUP BY b ORDER BY b`, bucket.Microseconds(),
		riskv1.Severity_LOW, riskv1.Severity_MEDIUM, riskv1.Severity_HIGH, riskv1.Severity_CRITICAL, where),
		args, func(row rowScanner) error {
			var b int64
			item := &riskv1.GetSignalSummaryResponse_DataPoint{}
			if err := row.Scan(&b, &item.Low, &item.Medium, &item.High, &item.Critical); err != nil {
				return err
			}
			item.Timestamp = pbutils.Timestamp(time.UnixMicro(b * bucket.Microseconds()))
			ret.DataPoints = append(ret.DataPoints, item)
			return nil
		}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

func queryRows(ctx context.Context, q queryer, query string, args []any, fn func(row rowScanner) error) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}

	return rows.Err()
}

func (s *Server) getStatus(ctx context.Context) (*riskv1.GetStatusResponse, error) {
	ret := &riskv1.GetStatusResponse{}

	detList, err := s.octeliumC.RiskC().ListDetection(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	for _, src := range sources {
		state, err := s.getSourceState(ctx, tx, src.kind)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}

		item := &riskv1.GetStatusResponse_Source{
			Kind:       src.kind,
			IsCaughtUp: state.exists && state.cursor >= state.headSeq,
			EventCount: state.eventCount,
			LateCount:  state.lateCount,
			LastError:  s.getSourceError(src.kind),
		}
		if !state.watermark.IsZero() {
			item.Watermark = pbutils.Timestamp(state.watermark)
		}
		if !state.lastReadAt.IsZero() {
			item.LastReadAt = pbutils.Timestamp(state.lastReadAt)
		}
		if state.headSeq > state.cursor {
			item.PendingCount = state.headSeq - state.cursor
		}

		if err := queryRows(ctx, tx, fmt.Sprintf(`SELECT reason, from_ts, to_ts, detected_at
FROM coverage_gap WHERE kind = $1 ORDER BY detected_at DESC LIMIT %d`, maxStatusGaps),
			[]any{int32(src.kind)}, func(row rowScanner) error {
				var reason int32
				var from, to sql.NullTime
				var detectedAt time.Time
				if err := row.Scan(&reason, &from, &to, &detectedAt); err != nil {
					return err
				}
				gap := &riskv1.GetStatusResponse_Gap{
					Reason:     riskv1.GetStatusResponse_Gap_Reason(reason),
					DetectedAt: pbutils.Timestamp(detectedAt),
				}
				if from.Valid {
					gap.From = pbutils.Timestamp(from.Time)
				}
				if to.Valid {
					gap.To = pbutils.Timestamp(to.Time)
				}
				item.Gaps = append(item.Gaps, gap)
				return nil
			}); err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}

		ret.Sources = append(ret.Sources, item)
	}

	activeCounts := make(map[string]uint64)
	if err := queryRows(ctx, tx,
		`SELECT detection_uid, COUNT(*) FROM signal WHERE state = $1 GROUP BY detection_uid`,
		[]any{int32(riskv1.Signal_Status_ACTIVE)}, func(row rowScanner) error {
			var uid string
			var count uint64
			if err := row.Scan(&uid, &count); err != nil {
				return err
			}
			activeCounts[uid] = count
			return nil
		}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	for _, det := range detList.Items {
		item := &riskv1.GetStatusResponse_DetectionState{
			DetectionRef:      getDetectionRef(det.Metadata.Uid, det.Metadata.Name),
			ActiveSignalCount: activeCounts[det.Metadata.Uid],
		}

		state, err := s.getDetectionState(ctx, tx, det.Metadata.Uid)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
		if state != nil {
			if !state.activeFrom.IsZero() {
				item.ActiveFrom = pbutils.Timestamp(state.activeFrom)
			}
			if state.evaluatedThrough.After(state.activeFrom) {
				item.EvaluatedThrough = pbutils.Timestamp(state.evaluatedThrough)
			}
			if !state.lastRunAt.IsZero() {
				item.LastRunAt = pbutils.Timestamp(state.lastRunAt)
			}
			item.LastRunDurationMs = state.lastRunDurationMs
			item.LastError = state.lastError
			item.ConsecutiveFailures = state.consecutiveFailures
		}

		ret.Detections = append(ret.Detections, item)
	}

	var oldest sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT MIN(ts) FROM event`).Scan(&oldest); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	if oldest.Valid {
		ret.OldestEventAt = pbutils.Timestamp(oldest.Time)
	}

	return ret, nil
}

func (s *Server) previewDetection(ctx context.Context,
	req *riskv1.PreviewDetectionRequest, now time.Time) (*riskv1.PreviewDetectionResponse, error) {
	if err := riskutils.ValidateSpec(req.Spec); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	if usesUsers(req.Spec) && !s.isUsersSynced() {
		return nil, status.Error(codes.FailedPrecondition, "The Users are not synchronized yet")
	}

	interval := riskutils.GetInterval(req.Spec)
	kinds := riskutils.GetKinds(req.Spec)
	lookback := riskutils.GetLookback(req.Spec)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	watermark, err := s.getWatermark(ctx, tx, kinds)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	defaultTo := now
	if !watermark.IsZero() && watermark.Before(now) {
		defaultTo = alignDown(watermark, interval)
	}

	to, err := getTime(req.To, defaultTo)
	if err != nil {
		return nil, err
	}
	from, err := getTime(req.From, to.Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	if !from.Before(to) {
		return nil, grpcutils.InvalidArg("from must be before to")
	}
	if to.Sub(from) > maxPreviewRange {
		return nil, grpcutils.InvalidArg("The preview range must not exceed %s", maxPreviewRange)
	}

	lo := alignDown(from, interval)
	hi := alignUp(to, interval)

	matches, err := s.evaluate(ctx, tx, req.Spec, lo, hi, maxPreviewMatches)
	if err != nil {
		if errors.Is(err, errTooManyMatches) {
			return nil, grpcutils.InvalidArg(
				"The preview has more than %d matches. Narrow down the Detection or the time range", maxPreviewMatches)
		}
		return nil, grpcutils.InternalWithErr(err)
	}

	gaps, err := s.getGaps(ctx, tx, kinds, now)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	for _, m := range matches {
		bucket := alignDown(m.triggerAt, interval)
		m.isPartial = hasGap(gaps, bucket.Add(-lookback), bucket.Add(interval)) ||
			watermark.Before(bucket.Add(interval))
	}

	idx := 0
	ranges := assignMatches(nil, nil, matches, riskutils.GetSuppression(req.Spec), func() string {
		idx++
		return fmt.Sprintf("preview-%d", idx)
	})

	grouped := make(map[string][]*match)
	for _, m := range matches {
		grouped[m.signalUID] = append(grouped[m.signalUID], m)
	}

	det := &riskv1.Detection{
		Metadata: &metav1.Metadata{
			Name: "preview",
		},
		Spec: req.Spec,
	}

	var items []*riskv1.Signal
	for _, r := range ranges {
		sig := newSignal(det, r.uid)
		sig.Metadata.Name = r.uid
		aggregateSignal(sig, grouped[r.uid])
		items = append(items, sig)
	}

	slices.SortStableFunc(items, func(a, b *riskv1.Signal) int {
		return b.Spec.LastEventAt.AsTime().Compare(a.Spec.LastEventAt.AsTime())
	})

	ret := &riskv1.PreviewDetectionResponse{
		TotalCount: uint32(len(items)),
		MatchCount: uint32(len(matches)),
		From:       pbutils.Timestamp(lo),
		To:         pbutils.Timestamp(hi),
		IsPartial:  hasGap(gaps, lo.Add(-lookback), hi) || watermark.Before(hi),
	}

	if len(items) > maxPreviewItems {
		items = items[:maxPreviewItems]
	}

	if err := s.setEvidence(ctx, tx, items...); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret.Items = limitSignalBytes(items, maxPreviewBytes)

	return ret, nil
}

func limitSignalBytes(items []*riskv1.Signal, maxBytes int) []*riskv1.Signal {
	size := 0
	for i, item := range items {
		size += proto.Size(item)
		if size > maxBytes {
			return items[:i]
		}
	}

	return items
}
