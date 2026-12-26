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
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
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
	maxStatusGaps       = 20
	maxQueryLength      = 100
	defaultStaleAfter   = 24 * time.Hour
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

func (s *srvMain) TriageDetection(ctx context.Context, req *riskv1.TriageDetectionRequest) (*riskv1.TriageDetectionResponse, error) {
	return s.s.triageDetection(ctx, req, time.Now().UTC())
}

func (s *srvMain) CreateDetectionComment(ctx context.Context, req *riskv1.CreateDetectionCommentRequest) (*riskv1.DetectionActivity, error) {
	return s.s.createDetectionComment(ctx, req, time.Now().UTC())
}

func (s *srvMain) ListDetectionActivity(ctx context.Context, req *riskv1.ListDetectionActivityOptions) (*riskv1.DetectionActivityList, error) {
	return s.s.listDetectionActivity(ctx, req)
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

type pageOptions interface {
	GetPage() uint32
	GetItemsPerPage() uint32
}

func getPage(common pageOptions) (uint32, uint32) {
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

	events := det.getEvents()
	s.setEventLogs(ctx, events)

	return &riskv1.EventList{
		ApiVersion: uriskv1.APIVersion,
		Kind:       "EventList",
		Items:      events,
		ListResponseMeta: &metav1.ListResponseMeta{
			TotalCount:   uint32(len(events)),
			ItemsPerPage: uint32(len(events)),
		},
	}, nil
}

const eventCols = `id, kind, ts, outcome, reason, mode, service_criticality, code,
	user_uid, user_name, session_uid, session_name, device_uid, device_name,
	service_uid, service_name, namespace_uid, namespace_name, source_ip, country, asn, flags,
	COALESCE(sent_bytes, 0), COALESCE(received_bytes, 0), COALESCE(tokens, 0)`

func scanEvent(row rowScanner, extra ...any) (*riskv1.Event, error) {
	var id string
	var kind, outcome, mode, serviceCriticality int32
	var ts time.Time
	var reason, sourceIP, country sql.NullString
	var code sql.NullInt32
	var asn sql.NullInt64
	var flags uint32
	var sentBytes, receivedBytes, tokens uint64
	refs := make([]sql.NullString, 10)

	dests := []any{&id, &kind, &ts, &outcome, &reason, &mode, &serviceCriticality, &code}
	for i := range refs {
		dests = append(dests, &refs[i])
	}
	dests = append(dests, &sourceIP, &country, &asn, &flags, &sentBytes, &receivedBytes, &tokens)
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
		SentBytes:          sentBytes,
		ReceivedBytes:      receivedBytes,
		Tokens:             tokens,
	}
	if code.Valid {
		ret.Code = &code.Int32
	}

	return ret, nil
}

const (
	confirmedExpr     = "detection_confirmed(triage_status, triage_verdict)"
	expiresAtExpr     = "detection_expires_at(triage_status, triage_verdict, expires_at)"
	decayIntervalExpr = "detection_decay_interval(triage_status, triage_verdict, decay_interval_us)"
)

var defaultStates = []riskv1.Detection_Status_State{
	riskv1.Detection_Status_ACTIVE, riskv1.Detection_Status_EXPIRED,
	riskv1.Detection_Status_CLOSED, riskv1.Detection_Status_RETIRED,
}

func stateExpr(b *builder, now time.Time) string {
	return fmt.Sprintf("detection_state(is_retracted, triage_status, triage_verdict, retired_reason, expires_at, %s)", b.p(now))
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

func getDetectionConds(b *builder, req *vriskv1.ListDetectionOptions, now time.Time) ([]string, error) {
	modes := req.Modes
	if len(modes) == 0 {
		modes = []riskv1.DetectionRule_Spec_Mode{riskv1.DetectionRule_Spec_ALERT}
	}
	modeCond, err := enumCond(b, "mode", modes, riskv1.DetectionRule_Spec_Mode_name)
	if err != nil {
		return nil, err
	}

	states := req.States
	if len(states) == 0 {
		states = defaultStates
	}
	stateCond, err := enumCond(b, stateExpr(b, now), states, riskv1.Detection_Status_State_name)
	if err != nil {
		return nil, err
	}
	conds := []string{modeCond, stateCond}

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

	if req.IsUnassigned {
		conds = append(conds, "triage_assignee_uid IS NULL")
	}
	switch req.Origin {
	case vriskv1.ListDetectionOptions_ORIGIN_UNSET:
	case vriskv1.ListDetectionOptions_DETECTION_RULE:
		conds = append(conds, fmt.Sprintf("origin = %d", originRule))
	case vriskv1.ListDetectionOptions_MANUAL:
		conds = append(conds, fmt.Sprintf("origin = %d", originManual))
	default:
		return nil, grpcutils.InvalidArg("Invalid origin: %d", req.Origin)
	}
	if req.MinLevel != corev1.RiskState_LEVEL_UNSET {
		if _, ok := corev1.RiskState_Level_name[int32(req.MinLevel)]; !ok {
			return nil, grpcutils.InvalidArg("Invalid minLevel: %d", req.MinLevel)
		}
		conds = append(conds, fmt.Sprintf("%s >= %s", scoreExpr(b, now), b.p(getMinScore(req.MinLevel))))
	}
	if req.MinConfidence > 0 {
		conds = append(conds, fmt.Sprintf("confidence >= %s", b.p(req.MinConfidence)))
	}
	if req.IsStale {
		conds = append(conds, staleCond(b, req.StaleAfter, now))
	}
	if req.IsResponded {
		conds = append(conds, "responses IS NOT NULL")
	}

	if cond, err := queryCond(b, req.Common.GetQuery(),
		"uid", "name", "rule_name", "user_name", "session_name", "service_name", "source_ip"); err != nil {
		return nil, err
	} else if cond != "" {
		conds = append(conds, cond)
	}

	timeConds, err := getTimeConds(b, req.Common.GetFrom(), req.Common.GetTo())
	if err != nil {
		return nil, err
	}

	return append(conds, timeConds...), nil
}

func getTimeConds(b *builder, fromArg, toArg *timestamppb.Timestamp) ([]string, error) {
	from, err := getTime(fromArg, time.Time{})
	if err != nil {
		return nil, err
	}
	to, err := getTime(toArg, time.Time{})
	if err != nil {
		return nil, err
	}
	if fromArg != nil && toArg != nil && !from.Before(to) {
		return nil, grpcutils.InvalidArg("from must be before to")
	}

	var ret []string
	if fromArg != nil {
		ret = append(ret, fmt.Sprintf("last_match_at >= %s", b.p(from)))
	}
	if toArg != nil {
		ret = append(ret, fmt.Sprintf("first_match_at < %s", b.p(to)))
	}

	return ret, nil
}

func queryCond(b *builder, arg string, cols ...string) (string, error) {
	query := strings.ToLower(strings.TrimSpace(arg))
	if query == "" {
		return "", nil
	}
	if len(query) > maxQueryLength {
		return "", grpcutils.InvalidArg("The query is too long")
	}

	return fmt.Sprintf("contains(lower(concat_ws(chr(10), %s)), %s)", strings.Join(cols, ", "), b.p(query)), nil
}

func scoreExpr(b *builder, now time.Time) string {
	return fmt.Sprintf(`CASE WHEN %s = %d THEN detection_score(base_score, last_match_at, %s, %s) ELSE 0 END`,
		stateExpr(b, now), riskv1.Detection_Status_ACTIVE, decayIntervalExpr, b.p(now))
}

func staleCond(b *builder, staleAfter *metav1.Duration, now time.Time) string {
	d := umetav1.ToDuration(staleAfter).ToGo()
	if d <= 0 {
		d = defaultStaleAfter
	}

	return fmt.Sprintf("(triage_status = %d AND created_at < %s)",
		riskv1.Detection_Status_Triage_OPEN, b.p(now.Add(-d)))
}

func getDetectionOrderBy(b *builder, req *vriskv1.ListDetectionOptions, now time.Time) (string, error) {
	mode := req.OrderBy.GetMode()
	var expr string

	switch req.OrderBy.GetType() {
	case vriskv1.ListDetectionOptions_OrderBy_LAST_MATCH_AT:
		expr = "last_match_at"
	case vriskv1.ListDetectionOptions_OrderBy_FIRST_MATCH_AT:
		expr = "first_match_at"
	case vriskv1.ListDetectionOptions_OrderBy_SCORE:
		expr = scoreExpr(b, now)
	case vriskv1.ListDetectionOptions_OrderBy_SEVERITY:
		expr = "severity"
	case vriskv1.ListDetectionOptions_OrderBy_MATCH_COUNT:
		expr = "match_count"
	case vriskv1.ListDetectionOptions_OrderBy_TYPE_UNSET:
		mode = req.Common.GetOrderBy().GetMode()
		switch req.Common.GetOrderBy().GetType() {
		case vmetav1.CommonListOptions_OrderBy_NAME:
			expr = "name"
		case vmetav1.CommonListOptions_OrderBy_CREATED_AT:
			expr = "created_at"
		default:
			return "last_match_at DESC, uid", nil
		}
	default:
		return "", grpcutils.InvalidArg("Invalid orderBy type: %d", req.OrderBy.GetType())
	}

	return fmt.Sprintf("%s %s, last_match_at DESC, uid", expr, getOrderMode(mode)), nil
}

func getOrderMode(mode vmetav1.CommonListOptions_OrderBy_Mode) string {
	if mode == vmetav1.CommonListOptions_OrderBy_DESC {
		return "DESC"
	}

	return "ASC"
}

func (s *Server) listDetection(ctx context.Context,
	req *riskv1.ListDetectionOptions, now time.Time) (*riskv1.DetectionList, error) {
	orderBy := req.Common.GetOrderBy()

	return s.doListDetection(ctx, &vriskv1.ListDetectionOptions{
		Common: &vmetav1.CommonListOptions{
			Page:         req.Common.GetPage(),
			ItemsPerPage: req.Common.GetItemsPerPage(),
			OrderBy: &vmetav1.CommonListOptions_OrderBy{
				Type: vmetav1.CommonListOptions_OrderBy_Type(orderBy.GetType()),
				Mode: vmetav1.CommonListOptions_OrderBy_Mode(orderBy.GetMode()),
			},
		},
	}, now)
}

func (s *Server) doListDetection(ctx context.Context,
	req *vriskv1.ListDetectionOptions, now time.Time) (*riskv1.DetectionList, error) {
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

	orderBy, err := getDetectionOrderBy(b, req, now)
	if err != nil {
		return nil, err
	}

	items, err := listDetections(ctx, tx, fmt.Sprintf(`%s ORDER BY %s LIMIT %d OFFSET %d`,
		where, orderBy, itemsPerPage, uint64(page)*uint64(itemsPerPage)), b.args)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	for _, item := range items {
		ret.Items = append(ret.Items, item.getProto(now))
	}

	ret.ListResponseMeta.HasMore = uint64(ret.ListResponseMeta.TotalCount) > (uint64(page)+1)*uint64(itemsPerPage)

	return ret, nil
}

func (s *Server) getStatus(ctx context.Context) (*riskv1.GetStatusResponse, error) {
	return s.doGetStatus(ctx, time.Now().UTC())
}

func (s *Server) doGetStatus(ctx context.Context, now time.Time) (*riskv1.GetStatusResponse, error) {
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

	exprs, err := listExprs(ctx, tx)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	for _, src := range sources {
		item, err := s.getSourceStatus(ctx, tx, src.kind)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
		ret.Sources = append(ret.Sources, item)
	}

	for _, rule := range ruleList.Items {
		matches := riskutils.GetMatches(rule.Spec)
		item := &riskv1.GetStatusResponse_DetectionRuleState{
			DetectionRuleRef: getRiskRef(uriskv1.KindDetectionRule, rule.Metadata.Uid, rule.Metadata.Name),
			MatchErrors:      s.getMatchErrors(matches),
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

			learningEndsAt, err := s.getRuleLearningEnd(ctx, tx, rule, newMatchCtx(matches, exprs), state, now)
			if err != nil {
				return nil, grpcutils.InternalWithErr(err)
			}
			if !learningEndsAt.IsZero() {
				item.LearningEndsAt = pbutils.Timestamp(learningEndsAt)
			}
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
		`SELECT COUNT(*), MIN(ts) FROM event WHERE kind = ?`, int32(kind)).Scan(&ret.EventCount, &oldest); err != nil {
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

	select {
	case s.previewCh <- struct{}{}:
	case <-ctx.Done():
		return nil, status.FromContextError(ctx.Err()).Err()
	}
	defer func() {
		<-s.previewCh
	}()

	runCtx, cancel := context.WithTimeout(ctx, s.maxPreviewDuration)
	defer cancel()

	ret, err := s.doPreviewDetectionRule(runCtx, req, now)
	if err != nil && runCtx.Err() != nil && ctx.Err() == nil {
		return nil, grpcutils.InvalidArg(
			"The preview takes more than %s. Narrow down the DetectionRule or the time range", s.maxPreviewDuration)
	}

	return ret, err
}

func (s *Server) doPreviewDetectionRule(ctx context.Context,
	req *riskv1.PreviewDetectionRuleRequest, now time.Time) (*riskv1.PreviewDetectionRuleResponse, error) {
	if usesUsers(req.Spec) && !s.isUsersSynced() {
		return nil, status.Error(codes.FailedPrecondition, "The Users are not synchronized yet")
	}

	watermark, err := s.getWatermark(ctx, s.db, riskutils.GetKinds(req.Spec))
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if watermark.IsZero() {
		return nil, status.Error(codes.FailedPrecondition, "The logs have not been read yet")
	}

	maxTo := now
	if watermark.Before(now) {
		maxTo = watermark
	}
	to, err := getTime(req.To, maxTo)
	if err != nil {
		return nil, err
	}
	isLimited := to.After(maxTo)
	if isLimited {
		to = maxTo
	}
	from, err := getTime(req.From, to.Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	if !from.Before(to) {
		if isLimited {
			return nil, grpcutils.InvalidArg("The logs have only been read through %s. from must be before it",
				to.Format(time.RFC3339))
		}
		return nil, grpcutils.InvalidArg("from must be before to")
	}
	if to.Sub(from) > maxPreviewRange {
		return nil, grpcutils.InvalidArg("The preview range must not exceed %s", maxPreviewRange)
	}

	var mc *matchCtx
	exprs := riskutils.GetMatches(req.Spec)
	if len(exprs) > 0 {
		mc, err = s.registerExprs(ctx, exprs, now, true)
		if err != nil {
			return nil, grpcutils.InvalidArgWithErr(err)
		}

		mc.from, err = s.backfillMatches(ctx, req.Spec, mc, from.Add(-getLookback(req.Spec)), to, maxPreviewBackfill)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	gaps, err := s.getRuleGaps(ctx, tx, req.Spec, mc, now)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	sw := newSweeper(&riskv1.DetectionRule{
		Metadata: &metav1.Metadata{
			Name: "preview",
		},
		Spec: req.Spec,
	}, "", from, maxPreviewDetections, to)

	var matches []*match
	for lo := from; lo.Before(to); {
		hi, err := s.getRunEnd(ctx, tx, req.Spec, lo, to)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}

		items, err := s.evaluate(ctx, tx, req.Spec, mc, gaps, lo, hi)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
		matches = append(matches, items...)
		if len(matches) > s.maxPreviewMatches {
			return nil, grpcutils.InvalidArg(
				"The preview has more than %d matches. Narrow down the DetectionRule or the time range",
				s.maxPreviewMatches)
		}
		lo = hi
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
		TotalCount:  uint32(len(items)),
		From:        pbutils.Timestamp(from),
		To:          pbutils.Timestamp(to),
		MatchErrors: s.getMatchErrors(exprs),
	}

	if nv := req.Spec.GetNewValue(); nv != nil {
		ret.IsPartial = hasGap(gaps, from, to)
		if end := getLearningEnd(gaps, riskutils.GetLearningPeriod(nv)); end.After(from) {
			ret.LearningEndsAt = pbutils.Timestamp(end)
		}
	} else {
		ret.IsPartial = hasGap(gaps, from.Add(-getLookback(req.Spec)), to)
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
