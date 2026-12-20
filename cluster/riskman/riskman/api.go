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
	maxPreviewBytes     = 3 << 20
	maxTopItems         = 10
	maxStatusGaps       = 20
)

type srvMain struct {
	riskv1.UnimplementedMainServiceServer
	s *Server
}

func (s *srvMain) GetDetection(ctx context.Context, req *metav1.GetOptions) (*riskv1.Detection, error) {
	return s.s.getDetection(ctx, req, time.Now().UTC())
}

func (s *srvMain) ListDetection(ctx context.Context, req *riskv1.ListDetectionOptions) (*riskv1.DetectionList, error) {
	return s.s.listDetection(ctx, req, time.Now().UTC())
}

func (s *srvMain) ListDetectionEvent(ctx context.Context, req *riskv1.ListDetectionEventOptions) (*riskv1.EventList, error) {
	return s.s.listDetectionEvent(ctx, req)
}

func (s *srvMain) GetDetectionSummary(ctx context.Context, req *riskv1.GetDetectionSummaryRequest) (*riskv1.GetDetectionSummaryResponse, error) {
	return s.s.getDetectionSummary(ctx, req, time.Now().UTC())
}

func (s *srvMain) TriageDetection(ctx context.Context, req *riskv1.TriageDetectionRequest) (*riskv1.TriageDetectionResponse, error) {
	return s.s.triageDetection(ctx, req, time.Now().UTC())
}

func (s *srvMain) CreateDetection(ctx context.Context, req *riskv1.CreateDetectionRequest) (*riskv1.Detection, error) {
	return s.s.createDetection(ctx, req, time.Now().UTC())
}

func (s *srvMain) GetEntityRisk(ctx context.Context, req *riskv1.GetEntityRiskRequest) (*riskv1.EntityRisk, error) {
	return s.s.getEntityRisk(ctx, req, time.Now().UTC())
}

func (s *srvMain) ListEntityRisk(ctx context.Context, req *riskv1.ListEntityRiskOptions) (*riskv1.EntityRiskList, error) {
	return s.s.listEntityRisk(ctx, req, time.Now().UTC())
}

func (s *srvMain) GetStatus(ctx context.Context, req *riskv1.GetStatusRequest) (*riskv1.GetStatusResponse, error) {
	return s.s.getStatus(ctx)
}

func (s *srvMain) PreviewDetectionRule(ctx context.Context, req *riskv1.PreviewDetectionRuleRequest) (*riskv1.PreviewDetectionRuleResponse, error) {
	return s.s.previewDetectionRule(ctx, req, time.Now().UTC())
}

func refCond(b *builder, uidCol, nameCol string, ref *metav1.ObjectReference, kind string) (string, error) {
	if err := riskutils.ValidateRef(kind, ref, kind); err != nil {
		return "", grpcutils.InvalidArgWithErr(err)
	}

	if ref.Uid != "" {
		return fmt.Sprintf("%s = %s", uidCol, b.p(ref.Uid)), nil
	}

	return fmt.Sprintf("%s = %s", nameCol, b.p(ref.Name)), nil
}

func enumCond[T ~int32](b *builder, col string, vals []T, names map[int32]string) (string, error) {
	for _, val := range vals {
		if _, ok := names[int32(val)]; !ok || val == 0 {
			return "", grpcutils.InvalidArg("Invalid %s: %d", col, val)
		}
	}

	return b.in(col, enumArgs(vals)), nil
}

func mitreCond(b *builder, ids []string) string {
	conds := make([]string, 0, len(ids))
	for _, id := range ids {
		conds = append(conds, fmt.Sprintf("id = %s OR starts_with(id, %s)", b.p(id), b.p(id+".")))
	}

	return fmt.Sprintf("EXISTS (SELECT 1 FROM unnest(mitre_techniques) AS t(id) WHERE %s)", strings.Join(conds, " OR "))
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

func getPage(common *metav1.CommonListOptions) (uint32, uint32) {
	itemsPerPage := common.GetItemsPerPage()
	switch {
	case itemsPerPage == 0:
		itemsPerPage = defaultItemsPerPage
	case itemsPerPage > maxItemsPerPage:
		itemsPerPage = maxItemsPerPage
	}

	return common.GetPage(), itemsPerPage
}

func getDetectionCond(b *builder, ref *metav1.ObjectReference) (string, error) {
	if ref == nil || (ref.Uid == "" && ref.Name == "") {
		return "", grpcutils.InvalidArg("The Detection reference must be set")
	}

	conds := []string{}
	if ref.Uid != "" {
		conds = append(conds, fmt.Sprintf("uid = %s", b.p(ref.Uid)))
	}
	if ref.Name != "" {
		conds = append(conds, fmt.Sprintf("name = %s", b.p(ref.Name)))
	}

	return strings.Join(conds, " AND "), nil
}

func (s *Server) getDetectionRow(ctx context.Context, q queryer, ref *metav1.ObjectReference) (*detection, error) {
	b := &builder{}
	cond, err := getDetectionCond(b, ref)
	if err != nil {
		return nil, err
	}

	items, err := listDetections(ctx, q, cond, b.args)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	if len(items) == 0 {
		return nil, grpcutils.NotFound("The Detection does not exist")
	}

	return items[0], nil
}

func (s *Server) getDetection(ctx context.Context, req *metav1.GetOptions, now time.Time) (*riskv1.Detection, error) {
	det, err := s.getDetectionRow(ctx, s.db, &metav1.ObjectReference{Uid: req.Uid, Name: req.Name})
	if err != nil {
		return nil, err
	}

	return det.getProto(now), nil
}

func (s *Server) listDetectionEvent(ctx context.Context, req *riskv1.ListDetectionEventOptions) (*riskv1.EventList, error) {
	det, err := s.getDetectionRow(ctx, s.db, req.DetectionRef)
	if err != nil {
		return nil, err
	}

	s.setEventLogs(ctx, det.events)

	return &riskv1.EventList{
		ApiVersion: uriskv1.APIVersion,
		Kind:       "EventList",
		Items:      det.events,
		ListResponseMeta: &metav1.ListResponseMeta{
			TotalCount:   uint32(len(det.events)),
			ItemsPerPage: uint32(len(det.events)),
		},
	}, nil
}

const eventCols = `id, kind, ts, outcome, reason, mode, service_criticality, code,
	user_uid, user_name, session_uid, session_name, device_uid, device_name,
	service_uid, service_name, namespace_uid, namespace_name, source_ip, country, asn, flags`

func scanEvent(row rowScanner, extra ...any) (*riskv1.Event, error) {
	var id string
	var kind, outcome, mode, serviceCriticality int32
	var ts time.Time
	var reason, sourceIP, country sql.NullString
	var code sql.NullInt32
	var asn sql.NullInt64
	var flags uint32
	refs := make([]sql.NullString, 10)

	dests := []any{&id, &kind, &ts, &outcome, &reason, &mode, &serviceCriticality, &code}
	for i := range refs {
		dests = append(dests, &refs[i])
	}
	dests = append(dests, &sourceIP, &country, &asn, &flags)
	dests = append(dests, extra...)

	if err := row.Scan(dests...); err != nil {
		return nil, err
	}

	ret := &riskv1.Event{
		Kind:               riskv1.Event_Kind(kind),
		Id:                 id,
		CreatedAt:          pbutils.Timestamp(ts),
		Outcome:            riskv1.Event_Outcome(outcome),
		Reason:             reason.String,
		Mode:               corev1.Service_Spec_Mode(mode),
		ServiceCriticality: corev1.Service_Spec_Criticality(serviceCriticality),
		UserRef:            getRef(ucorev1.KindUser, refs[0].String, refs[1].String),
		SessionRef:         getRef(ucorev1.KindSession, refs[2].String, refs[3].String),
		DeviceRef:          getRef(ucorev1.KindDevice, refs[4].String, refs[5].String),
		ServiceRef:         getRef(ucorev1.KindService, refs[6].String, refs[7].String),
		NamespaceRef:       getRef(ucorev1.KindNamespace, refs[8].String, refs[9].String),
		SourceIP:           sourceIP.String,
		Country:            country.String,
		Asn:                asn.Int64,
		Flags:              getFlagsFromMask(flags),
	}
	if code.Valid {
		ret.Code = &code.Int32
	}

	return ret, nil
}

func stateExpr(b *builder, now time.Time) string {
	return fmt.Sprintf("detection_state(evidence, triage_status, retired_reason, expires_at, %s)", b.p(now))
}

func verdictCond(b *builder, vals []riskv1.Detection_Status_Triage_Verdict) (string, error) {
	for _, val := range vals {
		if _, ok := riskv1.Detection_Status_Triage_Verdict_name[int32(val)]; !ok {
			return "", grpcutils.InvalidArg("Invalid verdict: %d", val)
		}
	}

	return b.in("COALESCE(triage_verdict, 0)", enumArgs(vals)), nil
}

func entityCond(b *builder, ref *metav1.ObjectReference) (string, error) {
	if err := riskutils.ValidateEntityRef(ref); err != nil {
		return "", grpcutils.InvalidArgWithErr(err)
	}

	kind := riskutils.GetEntityKind(ref)
	uidCol, nameCol := "user_uid", "user_name"
	if kind == riskv1.EntityRisk_SESSION {
		uidCol, nameCol = "session_uid", "session_name"
	}

	cond, err := refCond(b, uidCol, nameCol, ref, ref.Kind)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("entity_kind = %s AND %s", b.p(int32(kind)), cond), nil
}

func getDetectionConds(b *builder, req *riskv1.ListDetectionOptions, now time.Time) ([]string, error) {
	conds := []string{"true"}

	for _, item := range []struct {
		ref     *metav1.ObjectReference
		uidCol  string
		nameCol string
		kind    string
	}{
		{ref: req.DetectionRuleRef, uidCol: "rule_uid", nameCol: "rule_name", kind: uriskv1.KindDetectionRule},
		{ref: req.UserRef, uidCol: "user_uid", nameCol: "user_name", kind: ucorev1.KindUser},
		{ref: req.SessionRef, uidCol: "session_uid", nameCol: "session_name", kind: ucorev1.KindSession},
		{ref: req.ServiceRef, uidCol: "service_uid", nameCol: "service_name", kind: ucorev1.KindService},
		{ref: req.AssigneeRef, uidCol: "triage_assignee_uid", nameCol: "triage_assignee_name", kind: ucorev1.KindUser},
	} {
		if item.ref == nil {
			continue
		}
		cond, err := refCond(b, item.uidCol, item.nameCol, item.ref, item.kind)
		if err != nil {
			return nil, err
		}
		conds = append(conds, cond)
	}

	if req.EntityRef != nil {
		cond, err := entityCond(b, req.EntityRef)
		if err != nil {
			return nil, err
		}
		conds = append(conds, cond)
	}

	if req.SourceIP != "" {
		conds = append(conds, fmt.Sprintf("source_ip = %s", b.p(req.SourceIP)))
	}
	if len(req.States) > 0 {
		cond, err := enumCond(b, stateExpr(b, now), req.States, riskv1.Detection_Status_State_name)
		if err != nil {
			return nil, err
		}
		conds = append(conds, cond)
	}
	if len(req.Severities) > 0 {
		cond, err := enumCond(b, "severity", req.Severities, riskv1.Severity_name)
		if err != nil {
			return nil, err
		}
		conds = append(conds, cond)
	}
	if len(req.MitreTechniqueIDs) > 0 {
		if err := riskutils.ValidateMitreTechniqueIDs(req.MitreTechniqueIDs); err != nil {
			return nil, grpcutils.InvalidArgWithErr(err)
		}
		conds = append(conds, mitreCond(b, req.MitreTechniqueIDs))
	}
	if len(req.TriageStatuses) > 0 {
		cond, err := enumCond(b, "triage_status", req.TriageStatuses, riskv1.Detection_Status_Triage_Status_name)
		if err != nil {
			return nil, err
		}
		conds = append(conds, cond)
	}
	if len(req.Verdicts) > 0 {
		cond, err := verdictCond(b, req.Verdicts)
		if err != nil {
			return nil, err
		}
		conds = append(conds, cond)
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
		conds = append(conds, fmt.Sprintf("first_match_at >= %s", b.p(from)))
	}
	if req.To != nil {
		conds = append(conds, fmt.Sprintf("first_match_at < %s", b.p(to)))
	}

	return conds, nil
}

func (s *Server) listDetection(ctx context.Context,
	req *riskv1.ListDetectionOptions, now time.Time) (*riskv1.DetectionList, error) {
	b := &builder{}
	conds, err := getDetectionConds(b, req, now)
	if err != nil {
		return nil, err
	}

	where := strings.Join(conds, " AND ")

	page, itemsPerPage := getPage(req.Common)
	ret := &riskv1.DetectionList{
		ApiVersion: uriskv1.APIVersion,
		Kind:       "DetectionList",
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
		fmt.Sprintf(`SELECT COUNT(*) FROM detection WHERE %s`, where), b.args...).
		Scan(&ret.ListResponseMeta.TotalCount); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	items, err := listDetections(ctx, tx, fmt.Sprintf(`%s ORDER BY last_match_at DESC, uid LIMIT %d OFFSET %d`,
		where, itemsPerPage, uint64(page)*uint64(itemsPerPage)), b.args)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	for _, item := range items {
		ret.Items = append(ret.Items, item.getProto(now))
	}

	ret.ListResponseMeta.HasMore = uint64(ret.ListResponseMeta.TotalCount) > (uint64(page)+1)*uint64(itemsPerPage)

	return ret, nil
}

func (s *Server) getDetectionSummary(ctx context.Context,
	req *riskv1.GetDetectionSummaryRequest, now time.Time) (*riskv1.GetDetectionSummaryResponse, error) {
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

	b := &builder{}
	where := fmt.Sprintf("first_match_at >= %s AND first_match_at < %s", b.p(from.UTC()), b.p(to.UTC()))
	if len(req.TriageStatuses) > 0 {
		cond, err := enumCond(b, "triage_status", req.TriageStatuses, riskv1.Detection_Status_Triage_Status_name)
		if err != nil {
			return nil, err
		}
		where = fmt.Sprintf("%s AND %s", where, cond)
	}
	state := stateExpr(b, now)

	ret := &riskv1.GetDetectionSummaryResponse{}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	for _, item := range []struct {
		query string
		scan  func(row rowScanner) error
	}{
		{
			query: fmt.Sprintf(`SELECT COUNT(*), COUNT(*) FILTER (WHERE %s = %d) FROM detection WHERE %%s`,
				state, riskv1.Detection_Status_ACTIVE),
			scan: func(row rowScanner) error {
				return row.Scan(&ret.TotalCount, &ret.ActiveCount)
			},
		},
		{
			query: `SELECT severity, COUNT(*) FROM detection WHERE %s GROUP BY severity ORDER BY severity`,
			scan: func(row rowScanner) error {
				item := &riskv1.GetDetectionSummaryResponse_SeverityCount{}
				ret.Severities = append(ret.Severities, item)
				return row.Scan(&item.Severity, &item.Count)
			},
		},
		{
			query: `SELECT triage_status, COUNT(*) FROM detection WHERE %s GROUP BY triage_status ORDER BY triage_status`,
			scan: func(row rowScanner) error {
				item := &riskv1.GetDetectionSummaryResponse_TriageStatusCount{}
				ret.TriageStatuses = append(ret.TriageStatuses, item)
				return row.Scan(&item.Status, &item.Count)
			},
		},
		{
			query: `SELECT COALESCE(triage_verdict, 0) AS v, COUNT(*) FROM detection WHERE %s GROUP BY v ORDER BY v`,
			scan: func(row rowScanner) error {
				item := &riskv1.GetDetectionSummaryResponse_VerdictCount{}
				ret.Verdicts = append(ret.Verdicts, item)
				return row.Scan(&item.Verdict, &item.Count)
			},
		},
		{
			query: fmt.Sprintf(`SELECT rule_uid, arg_max(rule_name, created_at), COUNT(*) AS c, MAX(severity)
FROM detection WHERE %%s AND origin = %d GROUP BY rule_uid ORDER BY c DESC, rule_uid LIMIT %d`,
				originRule, maxTopItems),
			scan: func(row rowScanner) error {
				var uid, name string
				item := &riskv1.GetDetectionSummaryResponse_RefCount{}
				if err := row.Scan(&uid, &name, &item.Count, &item.MaxSeverity); err != nil {
					return err
				}
				item.Ref = getRiskRef(uriskv1.KindDetectionRule, uid, name)
				ret.TopDetectionRules = append(ret.TopDetectionRules, item)
				return nil
			},
		},
		{
			query: fmt.Sprintf(`SELECT user_uid, arg_max(user_name, created_at), COUNT(*) AS c, MAX(severity)
FROM detection WHERE %%s AND user_uid IS NOT NULL GROUP BY user_uid ORDER BY c DESC, user_uid LIMIT %d`, maxTopItems),
			scan: func(row rowScanner) error {
				var uid string
				var name sql.NullString
				item := &riskv1.GetDetectionSummaryResponse_RefCount{}
				if err := row.Scan(&uid, &name, &item.Count, &item.MaxSeverity); err != nil {
					return err
				}
				item.Ref = getRef(ucorev1.KindUser, uid, name.String)
				ret.TopUsers = append(ret.TopUsers, item)
				return nil
			},
		},
		{
			query: fmt.Sprintf(`SELECT epoch_us(first_match_at) // %d AS b,
	COUNT(*) FILTER (WHERE severity = %d), COUNT(*) FILTER (WHERE severity = %d),
	COUNT(*) FILTER (WHERE severity = %d), COUNT(*) FILTER (WHERE severity = %d)
FROM detection WHERE %%s GROUP BY b ORDER BY b`, bucket.Microseconds(),
				riskv1.Severity_LOW, riskv1.Severity_MEDIUM, riskv1.Severity_HIGH, riskv1.Severity_CRITICAL),
			scan: func(row rowScanner) error {
				var b int64
				item := &riskv1.GetDetectionSummaryResponse_DataPoint{}
				if err := row.Scan(&b, &item.Low, &item.Medium, &item.High, &item.Critical); err != nil {
					return err
				}
				item.Timestamp = pbutils.Timestamp(time.UnixMicro(b * bucket.Microseconds()))
				ret.DataPoints = append(ret.DataPoints, item)
				return nil
			},
		},
	} {
		if err := queryRows(ctx, tx, fmt.Sprintf(item.query, where), b.args, item.scan); err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
	}

	return ret, nil
}

func (s *Server) getStatus(ctx context.Context) (*riskv1.GetStatusResponse, error) {
	ret := &riskv1.GetStatusResponse{}

	ruleList, err := s.octeliumC.RiskC().ListDetectionRule(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	policyList, err := s.octeliumC.RiskC().ListResponsePolicy(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	for _, src := range sources {
		item, err := s.getSourceStatus(ctx, tx, src.kind)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
		ret.Sources = append(ret.Sources, item)
	}

	for _, rule := range ruleList.Items {
		item := &riskv1.GetStatusResponse_DetectionRuleState{
			DetectionRuleRef: getRiskRef(uriskv1.KindDetectionRule, rule.Metadata.Uid, rule.Metadata.Name),
		}

		state, err := getRuleState(ctx, tx, rule.Metadata.Uid)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
		if state != nil {
			if !state.evaluatedThrough.IsZero() {
				item.EvaluatedThrough = pbutils.Timestamp(state.evaluatedThrough)
			}
			if !state.lastRunAt.IsZero() {
				item.LastRunAt = pbutils.Timestamp(state.lastRunAt)
				item.LastRunDuration = &metav1.Duration{
					Type: &metav1.Duration_Milliseconds{
						Milliseconds: state.lastRunDurationMs,
					},
				}
			}
			if !state.lastDroppedAt.IsZero() {
				item.LastDroppedAt = pbutils.Timestamp(state.lastDroppedAt)
			}
			item.LastError = state.lastError
			item.DroppedCount = state.droppedCount
		}

		ret.DetectionRules = append(ret.DetectionRules, item)
	}

	for _, policy := range policyList.Items {
		ret.ResponsePolicies = append(ret.ResponsePolicies, &riskv1.GetStatusResponse_ResponsePolicyState{
			ResponsePolicyRef: getRiskRef(uriskv1.KindResponsePolicy, policy.Metadata.Uid, policy.Metadata.Name),
			LastError:         s.getPolicyError(policy.Metadata.Uid),
		})
	}

	ret.ResponseState, err = s.getResponseState(ctx, tx)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

func (s *Server) getSourceStatus(ctx context.Context, tx *sql.Tx, kind riskv1.Event_Kind) (*riskv1.GetStatusResponse_Source, error) {
	state, err := s.getSourceState(ctx, tx, kind)
	if err != nil {
		return nil, err
	}

	ret := &riskv1.GetStatusResponse_Source{
		Kind:       kind,
		IsCaughtUp: state.exists && state.cursor >= state.headSeq,
		EventCount: state.eventCount,
		LastError:  s.getSourceError(kind),
	}
	if !state.watermark.IsZero() {
		ret.ReadThrough = pbutils.Timestamp(state.watermark)
	}
	if state.headSeq > state.cursor {
		ret.PendingCount = state.headSeq - state.cursor
	}

	var oldest sql.NullTime
	if err := tx.QueryRowContext(ctx,
		`SELECT MIN(ts) FROM event WHERE kind = ?`, int32(kind)).Scan(&oldest); err != nil {
		return nil, err
	}
	ret.OldestEventAt = toTimestamp(oldest)

	if err := queryRows(ctx, tx, fmt.Sprintf(`SELECT reason, from_ts, to_ts
FROM coverage_gap WHERE kind = $1 ORDER BY detected_at DESC LIMIT %d`, maxStatusGaps),
		[]any{int32(kind)}, func(row rowScanner) error {
			gap := &riskv1.GetStatusResponse_Source_Gap{}
			var from, to sql.NullTime
			if err := row.Scan(&gap.Reason, &from, &to); err != nil {
				return err
			}
			gap.From, gap.To = toTimestamp(from), toTimestamp(to)
			ret.Gaps = append(ret.Gaps, gap)
			return nil
		}); err != nil {
		return nil, err
	}

	return ret, nil
}

func (s *Server) previewDetectionRule(ctx context.Context,
	req *riskv1.PreviewDetectionRuleRequest, now time.Time) (*riskv1.PreviewDetectionRuleResponse, error) {
	if err := riskutils.ValidateDetectionRuleSpec(req.Spec); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	if usesUsers(req.Spec) && !s.isUsersSynced() {
		return nil, status.Error(codes.FailedPrecondition, "The Users are not synchronized yet")
	}

	kinds := riskutils.GetKinds(req.Spec)

	watermark, err := s.getWatermark(ctx, s.db, kinds)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	defaultTo := now
	if !watermark.IsZero() && watermark.Before(now) {
		defaultTo = watermark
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

	var mc *matchCtx
	isMatchPartial := false
	if exprs := riskutils.GetMatches(req.Spec); len(exprs) > 0 {
		mc, err = s.registerExprs(ctx, exprs, now, true)
		if err != nil {
			return nil, grpcutils.InvalidArgWithErr(err)
		}

		lo := from.Add(-getLookback(req.Spec))
		mc.from, err = s.backfillMatches(ctx, req.Spec, mc, lo, to, maxPreviewBackfill)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
		isMatchPartial = mc.from.After(lo)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	gaps, err := s.getGaps(ctx, tx, kinds, now)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	if gap := mc.getGap(); gap != nil {
		gaps = append(gaps, gap)
	}

	sw := newSweeper(&riskv1.DetectionRule{
		Metadata: &metav1.Metadata{
			Name: "preview",
		},
		Spec: req.Spec,
	}, "", from, maxPreviewDetections, to)

	var matches []*match
	for lo := from; lo.Before(to); lo = lo.Add(maxRunRange) {
		hi := lo.Add(maxRunRange)
		if hi.After(to) {
			hi = to
		}

		items, err := s.evaluate(ctx, tx, req.Spec, mc, gaps, lo, hi)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
		matches = append(matches, items...)
	}

	sw.run(matches)
	if sw.dropped > 0 {
		return nil, grpcutils.InvalidArg(
			"The preview has more than %d Detections. Narrow down the DetectionRule or the time range",
			maxPreviewDetections)
	}

	items := sw.touched
	slices.SortStableFunc(items, func(a, b *detection) int {
		return b.anchorAt.Compare(a.anchorAt)
	})

	ret := &riskv1.PreviewDetectionRuleResponse{
		TotalCount: uint32(len(items)),
		From:       pbutils.Timestamp(from),
		To:         pbutils.Timestamp(to),
		IsPartial:  hasGap(gaps, from.Add(-getLookback(req.Spec)), to) || watermark.Before(to) || isMatchPartial,
	}

	if len(items) > maxPreviewItems {
		items = items[:maxPreviewItems]
	}

	for _, item := range items {
		item.item.Metadata.CreatedAt = pbutils.Timestamp(item.anchorAt)
		item.item.Status.DetectionRuleRef = nil
		item.item.Status.ActiveAt = nil
		ret.Items = append(ret.Items, item.getProto(to))
	}
	ret.Items = limitDetectionBytes(ret.Items, maxPreviewBytes)

	return ret, nil
}

func limitDetectionBytes(items []*riskv1.Detection, maxBytes int) []*riskv1.Detection {
	size := 0
	for i, item := range items {
		size += proto.Size(item)
		if size > maxBytes {
			return items[:i]
		}
	}

	return items
}
