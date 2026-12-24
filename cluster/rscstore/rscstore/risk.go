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
	"fmt"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const responseActionApprovalExpiringSoonDuration = time.Hour

func (s *Server) doSummaryRiskDetectionRule(ctx context.Context, common *vmetav1.CommonSummaryOptions) (*vriskv1.GetDetectionRuleSummaryResponse, error) {

	ret := &vriskv1.GetDetectionRuleSummaryResponse{}
	filters, err := getSummaryFilters(uriskv1.API, uriskv1.Version, uriskv1.KindDetectionRule, common)
	if err != nil {
		return nil, err
	}

	ds := goqu.From("resources").Where(filters...).
		Select(
			goqu.L(`COUNT(*) AS count_total`),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = true) AS count_disabled`, colSpecIsDisabled)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'ALERT') AS count_alert`, getDetectionRuleModeExpr())),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'SIGNAL') AS count_signal`, getDetectionRuleModeExpr())),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'TEST') AS count_test`, getDetectionRuleModeExpr())),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE list_contains(%s, 'threshold')) AS count_threshold`, colSpecKeys)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE list_contains(%s, 'newValue')) AS count_new_value`, colSpecKeys)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE list_contains(%s, 'sequence')) AS count_sequence`, colSpecKeys)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE list_contains(%s, 'impossibleTravel')) AS count_impossible_travel`, colSpecKeys)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'LOW') AS count_severity_low`, colSpecSeverity)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'MEDIUM') AS count_severity_medium`, colSpecSeverity)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'HIGH') AS count_severity_high`, colSpecSeverity)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'CRITICAL') AS count_severity_critical`, colSpecSeverity)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'USER') AS count_target_user`, colSpecRiskTarget)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'SESSION') AS count_target_session`, colSpecRiskTarget)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s) AS count_no_target`, getDetectionRuleNoTargetExpr())),
			goqu.L(fmt.Sprintf(`COALESCE(len(list_distinct(flatten(list(COALESCE(%s, [])) FILTER (WHERE %s IS NOT TRUE)))), 0) AS count_mitre_technique`,
				colSpecMitreTechniques, colSpecIsDisabled)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s) AS count_no_mitre_technique`, getDetectionRuleNoMitreTechniqueExpr())),
		)

	sqln, sqlargs, err := ds.ToSQL()
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := s.db.QueryRowContext(ctx, sqln, sqlargs...).Scan(&ret.TotalNumber, &ret.TotalDisabled,
		&ret.TotalAlert, &ret.TotalSignal, &ret.TotalTest,
		&ret.TotalThreshold, &ret.TotalNewValue, &ret.TotalSequence, &ret.TotalImpossibleTravel,
		&ret.TotalSeverityLow, &ret.TotalSeverityMedium, &ret.TotalSeverityHigh, &ret.TotalSeverityCritical,
		&ret.TotalTargetUser, &ret.TotalTargetSession, &ret.TotalNoTarget,
		&ret.TotalMitreTechnique, &ret.TotalNoMitreTechnique); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

func (s *Server) doSummaryRiskResponsePolicy(ctx context.Context, common *vmetav1.CommonSummaryOptions) (*vriskv1.GetResponsePolicySummaryResponse, error) {

	ret := &vriskv1.GetResponsePolicySummaryResponse{}
	filters, err := getSummaryFilters(uriskv1.API, uriskv1.Version, uriskv1.KindResponsePolicy, common)
	if err != nil {
		return nil, err
	}

	ds := goqu.From("resources").Where(filters...).
		Select(
			goqu.L(`COUNT(*) AS count_total`),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = true) AS count_disabled`, colSpecIsDisabled)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'REPORT_ONLY') AS count_report_only`, colSpecMode)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'REQUIRE_APPROVAL') AS count_require_approval`, colSpecMode)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'AUTOMATIC') AS count_automatic`, colSpecMode)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s IS NOT TRUE AND %s IN ('REQUIRE_APPROVAL', 'AUTOMATIC')) AS count_enforced`,
				colSpecIsDisabled, colSpecMode)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'USER') AS count_target_user`, colSpecTarget)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'SESSION') AS count_target_session`, colSpecTarget)),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s) AS count_restrict_access`, getResponsePolicyEffectExpr("restrictAccess"))),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s) AS count_revoke_sessions`, getResponsePolicyEffectExpr("revokeSessions"))),
			goqu.L(fmt.Sprintf(`COUNT(*) FILTER (WHERE %s) AS count_require_reauthentication`,
				getResponsePolicyEffectExpr("requireReauthentication"))),
		)

	sqln, sqlargs, err := ds.ToSQL()
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := s.db.QueryRowContext(ctx, sqln, sqlargs...).Scan(&ret.TotalNumber, &ret.TotalDisabled,
		&ret.TotalReportOnly, &ret.TotalRequireApproval, &ret.TotalAutomatic, &ret.TotalEnforced,
		&ret.TotalTargetUser, &ret.TotalTargetSession,
		&ret.TotalRestrictAccess, &ret.TotalRevokeSessions, &ret.TotalRequireReauthentication); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

type responseActionSummaryOpts struct {
	refFilters     []exp.Expression
	expiringWithin time.Duration
}

func (s *Server) doSummaryRiskResponseAction(ctx context.Context, common *vmetav1.CommonSummaryOptions,
	o *responseActionSummaryOpts) (*vriskv1.GetResponseActionSummaryResponse, error) {

	ret := &vriskv1.GetResponseActionSummaryResponse{}
	filters, err := getSummaryFilters(uriskv1.API, uriskv1.Version, uriskv1.KindResponseAction, common)
	if err != nil {
		return nil, err
	}
	filters = append(filters, o.refFilters...)

	now := time.Now().UTC()

	columns := []any{
		goqu.L(`COUNT(*) AS count_total`),
	}
	vals := []any{&ret.TotalNumber}

	appendColumn := func(val any, sql string, args ...any) {
		columns = append(columns, goqu.L(sql, args...))
		vals = append(vals, val)
	}

	for _, itm := range []struct {
		state riskv1.ResponseAction_Status_State
		val   *uint64
	}{
		{state: riskv1.ResponseAction_Status_SIMULATED, val: &ret.TotalSimulated},
		{state: riskv1.ResponseAction_Status_PENDING_APPROVAL, val: &ret.TotalPendingApproval},
		{state: riskv1.ResponseAction_Status_APPROVED, val: &ret.TotalApproved},
		{state: riskv1.ResponseAction_Status_APPLYING, val: &ret.TotalApplying},
		{state: riskv1.ResponseAction_Status_APPLIED, val: &ret.TotalApplied},
		{state: riskv1.ResponseAction_Status_COMPLETED, val: &ret.TotalCompleted},
		{state: riskv1.ResponseAction_Status_REJECTED, val: &ret.TotalRejected},
		{state: riskv1.ResponseAction_Status_EXPIRED, val: &ret.TotalExpired},
		{state: riskv1.ResponseAction_Status_REVERTING, val: &ret.TotalReverting},
		{state: riskv1.ResponseAction_Status_REVERTED, val: &ret.TotalReverted},
		{state: riskv1.ResponseAction_Status_FAILED, val: &ret.TotalFailed},
		{state: riskv1.ResponseAction_Status_CANCELLED, val: &ret.TotalCancelled},
	} {
		appendColumn(itm.val, fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = '%s')`, colStatusState, itm.state.String()))
	}

	appendColumn(&ret.TotalRestrictAccess, fmt.Sprintf(`COUNT(*) FILTER (WHERE list_contains(%s, 'restrictAccess'))`, colSpecEffectKeys))
	appendColumn(&ret.TotalRevokeSessions, fmt.Sprintf(`COUNT(*) FILTER (WHERE list_contains(%s, 'revokeSessions'))`, colSpecEffectKeys))
	appendColumn(&ret.TotalRequireReauthentication,
		fmt.Sprintf(`COUNT(*) FILTER (WHERE list_contains(%s, 'requireReauthentication'))`, colSpecEffectKeys))

	appendColumn(&ret.TotalTargetUser, fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'User')`, colSpecEntityKind))
	appendColumn(&ret.TotalTargetSession, fmt.Sprintf(`COUNT(*) FILTER (WHERE %s = 'Session')`, colSpecEntityKind))

	appendColumn(&ret.TotalFromPolicy, fmt.Sprintf(`COUNT(*) FILTER (WHERE %s IS NOT NULL)`, colResponsePolicyUID))
	appendColumn(&ret.TotalFromUser, fmt.Sprintf(`COUNT(*) FILTER (WHERE %s IS NULL)`, colResponsePolicyUID))

	appendColumn(&ret.TotalUser, fmt.Sprintf(`COUNT(DISTINCT %s)`, colUserUID))
	appendColumn(&ret.TotalResponsePolicy, fmt.Sprintf(`COUNT(DISTINCT %s)`, colResponsePolicyUID))
	appendColumn(&ret.TotalDetectionRule, fmt.Sprintf(`COUNT(DISTINCT %s)`, colDetectionRuleUID))
	appendColumn(&ret.TotalDetection, fmt.Sprintf(`COUNT(DISTINCT %s)`, colSpecDetectionUID))

	appendColumn(&ret.TotalWasApplied, fmt.Sprintf(`COUNT(*) FILTER (WHERE %s IS NOT NULL)`, colStatusAppliedAt))
	appendColumn(&ret.TotalApprovalExpiringSoon,
		fmt.Sprintf(`COUNT(*) FILTER (WHERE %s)`, getResponseActionApprovalExpiringSoonExpr()), now, now.Add(o.expiringWithin))

	var oldestPendingApprovalAt sql.NullTime
	appendColumn(&oldestPendingApprovalAt,
		fmt.Sprintf(`MIN(%s) FILTER (WHERE %s = 'PENDING_APPROVAL')`, colCreatedAt, colStatusState))

	approvalTime := &vriskv1.TimeDistribution{}
	applyTime := &vriskv1.TimeDistribution{}
	for _, itm := range []struct {
		column string
		val    *vriskv1.TimeDistribution
	}{
		{column: colStatusApprovalAt, val: approvalTime},
		{column: colStatusAppliedAt, val: applyTime},
	} {
		seconds := fmt.Sprintf(`(epoch(%s) - epoch(%s))`, itm.column, colCreatedAt)
		appendColumn(&itm.val.Count, fmt.Sprintf(`COUNT(%s)`, seconds))
		appendColumn(&itm.val.AverageSeconds, fmt.Sprintf(`COALESCE(AVG(%s), 0)`, seconds))
		appendColumn(&itm.val.P50Seconds, fmt.Sprintf(`COALESCE(quantile_cont(%s, 0.5), 0)`, seconds))
		appendColumn(&itm.val.P90Seconds, fmt.Sprintf(`COALESCE(quantile_cont(%s, 0.9), 0)`, seconds))
		appendColumn(&itm.val.MaxSeconds, fmt.Sprintf(`COALESCE(MAX(%s), 0)`, seconds))
	}

	sqln, sqlargs, err := goqu.From("resources").Where(filters...).Select(columns...).ToSQL()
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := s.db.QueryRowContext(ctx, sqln, sqlargs...).Scan(vals...); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if oldestPendingApprovalAt.Valid {
		ret.OldestPendingApprovalAt = timestamppb.New(oldestPendingApprovalAt.Time)
	}
	if approvalTime.Count > 0 {
		ret.ApprovalTime = approvalTime
	}
	if applyTime.Count > 0 {
		ret.ApplyTime = applyTime
	}

	return ret, nil
}

func (s *Server) getSummaryRiskDetectionRule(ctx context.Context, req *vriskv1.GetDetectionRuleSummaryRequest) (*vriskv1.GetDetectionRuleSummaryResponse, error) {
	return withSummaryComparison(ctx, req.Common, s.doSummaryRiskDetectionRule)
}

func (s *Server) getSummaryRiskResponsePolicy(ctx context.Context, req *vriskv1.GetResponsePolicySummaryRequest) (*vriskv1.GetResponsePolicySummaryResponse, error) {
	return withSummaryComparison(ctx, req.Common, s.doSummaryRiskResponsePolicy)
}

func (s *Server) getSummaryRiskResponseAction(ctx context.Context, req *vriskv1.GetResponseActionSummaryRequest) (*vriskv1.GetResponseActionSummaryResponse, error) {
	refFilters, err := getAccessRefFilters([]*accessRefFilter{
		{ref: req.ResponsePolicyRef, pth: "status.responsePolicyRef"},
		{ref: req.DetectionRuleRef, pth: "status.detectionRuleRef"},
		{ref: req.UserRef, pth: "status.userRef"},
	})
	if err != nil {
		return nil, err
	}

	o := &responseActionSummaryOpts{
		refFilters:     refFilters,
		expiringWithin: getDurationOr(req.ExpiringWithin, responseActionApprovalExpiringSoonDuration),
	}

	return withSummaryComparison(ctx, req.Common,
		func(ctx context.Context, common *vmetav1.CommonSummaryOptions) (*vriskv1.GetResponseActionSummaryResponse, error) {
			return s.doSummaryRiskResponseAction(ctx, common, o)
		})
}

func getDetectionRuleModeExpr() string {
	return fmt.Sprintf(`COALESCE(NULLIF(%s, 'MODE_UNSET'), 'ALERT')`, colSpecMode)
}

func getDetectionRuleNoTargetExpr() string {
	return fmt.Sprintf(`COALESCE(%s, 'KIND_UNSET') = 'KIND_UNSET'`, colSpecRiskTarget)
}

func getDetectionRuleNoMitreTechniqueExpr() string {
	return fmt.Sprintf(`len(COALESCE(%s, [])) = 0`, colSpecMitreTechniques)
}

func getDetectionRuleTypeKey(typ vriskv1.ListDetectionRuleOptions_Type) (string, error) {
	switch typ {
	case vriskv1.ListDetectionRuleOptions_THRESHOLD:
		return "threshold", nil
	case vriskv1.ListDetectionRuleOptions_NEW_VALUE:
		return "newValue", nil
	case vriskv1.ListDetectionRuleOptions_SEQUENCE:
		return "sequence", nil
	case vriskv1.ListDetectionRuleOptions_IMPOSSIBLE_TRAVEL:
		return "impossibleTravel", nil
	default:
		return "", grpcutils.InvalidArg("Invalid type")
	}
}

func getMitreTechniqueFilter(id string) (exp.Expression, error) {
	if err := riskutils.ValidateMitreTechniqueIDs([]string{id}); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	return goqu.L(fmt.Sprintf(`len(list_filter(COALESCE(%s, []), lambda x : x = ? OR starts_with(x, ?))) > 0`,
		colSpecMitreTechniques), id, fmt.Sprintf("%s.", id)), nil
}

func getEffectTypeKey(typ vriskv1.EffectType) (string, error) {
	switch typ {
	case vriskv1.EffectType_RESTRICT_ACCESS:
		return "restrictAccess", nil
	case vriskv1.EffectType_REVOKE_SESSIONS:
		return "revokeSessions", nil
	case vriskv1.EffectType_REQUIRE_REAUTHENTICATION:
		return "requireReauthentication", nil
	default:
		return "", grpcutils.InvalidArg("Invalid effectType")
	}
}

func getResponsePolicyEffectExpr(key string) string {
	return fmt.Sprintf(`COALESCE(len(json_extract(rsc, '$.spec.effects[*].%s')), 0) > 0`, key)
}

func getResponsePolicyDetectionRuleFilter(ref *metav1.ObjectReference) (exp.Expression, error) {
	if err := apivalidation.CheckObjectRef(ref, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	key, val := "uid", ref.Uid
	if val == "" {
		key, val = "name", ref.Name
	}

	return goqu.L(fmt.Sprintf(
		`COALESCE(list_contains(json_extract_string(rsc, '$.spec.condition..detectionRuleRef.%s'), ?), false)`, key), val), nil
}

func getResponseActionApprovalExpiringSoonExpr() string {
	return fmt.Sprintf(`(%s = 'PENDING_APPROVAL' AND %s > ? AND %s <= ?)`,
		colStatusState, colStatusApprovalExpiresAt, colStatusApprovalExpiresAt)
}

func getEntityKind(kind riskv1.EntityRisk_Kind) (string, error) {
	switch kind {
	case riskv1.EntityRisk_USER:
		return ucorev1.KindUser, nil
	case riskv1.EntityRisk_SESSION:
		return ucorev1.KindSession, nil
	default:
		return "", grpcutils.InvalidArg("Invalid target")
	}
}

func getResponseActionOrderByExpr(orderBy *vriskv1.ListResponseActionOptions_OrderBy) exp.OrderedExpression {
	var expr string
	switch orderBy.GetType() {
	case vriskv1.ListResponseActionOptions_OrderBy_APPROVAL_EXPIRES_AT:
		expr = colStatusApprovalExpiresAt
	case vriskv1.ListResponseActionOptions_OrderBy_APPLIED_AT:
		expr = colStatusAppliedAt
	case vriskv1.ListResponseActionOptions_OrderBy_EXPIRES_AT:
		expr = colStatusExpiresAt
	case vriskv1.ListResponseActionOptions_OrderBy_SEVERITY:
		expr = fmt.Sprintf(`list_position(['LOW', 'MEDIUM', 'HIGH', 'CRITICAL'], %s)`, colStatusSeverity)
	default:
		return nil
	}

	if orderBy.GetMode() == vmetav1.CommonListOptions_OrderBy_DESC {
		return goqu.L(expr).Desc().NullsLast()
	}

	return goqu.L(expr).Asc().NullsLast()
}

func getResponseActionDataPointGroup(
	groupBy vriskv1.GetResponseActionDataPointRequest_GroupBy) (*accessDataPointGroup, error) {
	switch groupBy {
	case vriskv1.GetResponseActionDataPointRequest_GROUP_BY_UNSET:
		return &accessDataPointGroup{key: `''`, name: `''`}, nil
	case vriskv1.GetResponseActionDataPointRequest_STATE:
		return &accessDataPointGroup{
			key:  fmt.Sprintf(`COALESCE(%s, '%s')`, colStatusState, riskv1.ResponseAction_Status_STATE_UNSET.String()),
			name: `''`,
		}, nil
	case vriskv1.GetResponseActionDataPointRequest_EFFECT_TYPE:
		return &accessDataPointGroup{
			key: fmt.Sprintf(`CASE WHEN list_contains(%s, 'restrictAccess') THEN '%s'
				WHEN list_contains(%s, 'revokeSessions') THEN '%s'
				WHEN list_contains(%s, 'requireReauthentication') THEN '%s' ELSE '%s' END`,
				colSpecEffectKeys, vriskv1.EffectType_RESTRICT_ACCESS.String(),
				colSpecEffectKeys, vriskv1.EffectType_REVOKE_SESSIONS.String(),
				colSpecEffectKeys, vriskv1.EffectType_REQUIRE_REAUTHENTICATION.String(),
				vriskv1.EffectType_EFFECT_TYPE_UNSET.String()),
			name: `''`,
		}, nil
	case vriskv1.GetResponseActionDataPointRequest_RESPONSE_POLICY:
		return &accessDataPointGroup{
			key:  fmt.Sprintf(`COALESCE(%s, '')`, colResponsePolicyUID),
			name: fmt.Sprintf(`COALESCE(%s, '')`, colResponsePolicyName),
		}, nil
	case vriskv1.GetResponseActionDataPointRequest_DETECTION_RULE:
		return &accessDataPointGroup{
			key:  fmt.Sprintf(`COALESCE(%s, '')`, colDetectionRuleUID),
			name: fmt.Sprintf(`COALESCE(%s, '')`, colDetectionRuleName),
		}, nil
	default:
		return nil, grpcutils.InvalidArg("Invalid groupBy")
	}
}

func getResponseActionDataPointTimeColumn(basis vriskv1.GetResponseActionDataPointRequest_TimeBasis) (string, error) {
	switch basis {
	case vriskv1.GetResponseActionDataPointRequest_TIME_BASIS_UNSET,
		vriskv1.GetResponseActionDataPointRequest_CREATED_AT:
		return colCreatedAt, nil
	case vriskv1.GetResponseActionDataPointRequest_DECIDED_AT:
		return colStatusApprovalAt, nil
	case vriskv1.GetResponseActionDataPointRequest_APPLIED_AT:
		return colStatusAppliedAt, nil
	default:
		return "", grpcutils.InvalidArg("Invalid basis")
	}
}

func (s *Server) getResponseActionDataPoint(ctx context.Context,
	req *vriskv1.GetResponseActionDataPointRequest) (*vriskv1.GetDataPointResponse, error) {

	from, to, err := getAccessWindow(req.From, req.To)
	if err != nil {
		return nil, err
	}

	interval, err := getAccessDataPointInterval(from, to, req.Interval)
	if err != nil {
		return nil, err
	}

	group, err := getResponseActionDataPointGroup(req.GroupBy)
	if err != nil {
		return nil, err
	}

	timeColumn, err := getResponseActionDataPointTimeColumn(req.Basis)
	if err != nil {
		return nil, err
	}

	filters, err := getSummaryFilters(uriskv1.API, uriskv1.Version, uriskv1.KindResponseAction, nil)
	if err != nil {
		return nil, err
	}

	filters = append(filters,
		goqu.L(timeColumn).Gte(from.UTC()),
		goqu.L(timeColumn).Lte(to.UTC()))

	refFilters, err := getAccessRefFilters([]*accessRefFilter{
		{ref: req.ResponsePolicyRef, pth: "status.responsePolicyRef"},
		{ref: req.DetectionRuleRef, pth: "status.detectionRuleRef"},
		{ref: req.UserRef, pth: "status.userRef"},
	})
	if err != nil {
		return nil, err
	}
	filters = append(filters, refFilters...)

	items, err := s.queryAccessDataPoints(ctx, filters, timeColumn, interval, group)
	if err != nil {
		return nil, err
	}

	buckets := getAccessDataPointBuckets(from, to, interval)

	ret := &vriskv1.GetDataPointResponse{
		Datapoints: toRiskDataPoints(buckets, items, nil),
	}

	if req.GroupBy == vriskv1.GetResponseActionDataPointRequest_GROUP_BY_UNSET {
		return ret, nil
	}

	for _, itm := range getAccessDataPointSeries(items, req.LimitSeries) {
		ret.Series = append(ret.Series, &vriskv1.GetDataPointResponse_Series{
			Key:         itm.key,
			DisplayName: itm.name,
			Total:       itm.total,
			Datapoints:  toRiskDataPoints(buckets, items, &itm.key),
		})
	}

	return ret, nil
}

func toRiskDataPoints(buckets []int64, items []*accessDataPointRow,
	key *string) []*vriskv1.GetDataPointResponse_DataPoint {

	counts := getAccessDataPointCounts(items, key)

	ret := make([]*vriskv1.GetDataPointResponse_DataPoint, 0, len(buckets))
	for _, bucket := range buckets {
		ret = append(ret, &vriskv1.GetDataPointResponse_DataPoint{
			Count:     counts[bucket],
			Timestamp: timestamppb.New(time.Unix(bucket, 0).UTC()),
		})
	}

	return ret
}

func getResponseActionTopDimension(dim vriskv1.ListResponseActionTopRequest_Dimension) (*accessTopDimension, error) {
	switch dim {
	case vriskv1.ListResponseActionTopRequest_USER:
		return &accessTopDimension{key: colUserUID, name: colUserName, kind: `'User'`}, nil
	case vriskv1.ListResponseActionTopRequest_RESPONSE_POLICY:
		return &accessTopDimension{key: colResponsePolicyUID, name: colResponsePolicyName, kind: `'ResponsePolicy'`}, nil
	case vriskv1.ListResponseActionTopRequest_DETECTION_RULE:
		return &accessTopDimension{key: colDetectionRuleUID, name: colDetectionRuleName, kind: `'DetectionRule'`}, nil
	case vriskv1.ListResponseActionTopRequest_APPROVER:
		return &accessTopDimension{key: colStatusApprovalUserUID, name: colStatusApprovalUserName, kind: `'User'`}, nil
	case vriskv1.ListResponseActionTopRequest_DIMENSION_UNSET:
		return nil, grpcutils.InvalidArg("The dimension must be set")
	default:
		return nil, grpcutils.InvalidArg("Invalid dimension")
	}
}

func (s *Server) listResponseActionTop(ctx context.Context,
	req *vriskv1.ListResponseActionTopRequest) (*vriskv1.ListResponseActionTopResponse, error) {

	dim, err := getResponseActionTopDimension(req.Dimension)
	if err != nil {
		return nil, err
	}

	filters, err := getSummaryFilters(uriskv1.API, uriskv1.Version, uriskv1.KindResponseAction,
		&vmetav1.CommonSummaryOptions{
			From: req.From,
			To:   req.To,
		})
	if err != nil {
		return nil, err
	}

	refFilters, err := getAccessRefFilters([]*accessRefFilter{
		{ref: req.ResponsePolicyRef, pth: "status.responsePolicyRef"},
		{ref: req.DetectionRuleRef, pth: "status.detectionRuleRef"},
		{ref: req.UserRef, pth: "status.userRef"},
	})
	if err != nil {
		return nil, err
	}
	filters = append(filters, refFilters...)

	if req.State != riskv1.ResponseAction_Status_STATE_UNSET {
		filters = append(filters, goqu.L(colStatusState).Eq(req.State.String()))
	}

	top, err := s.queryAccessTop(ctx, filters, dim, getAccessTopLimit(req.Limit))
	if err != nil {
		return nil, err
	}

	ret := &vriskv1.ListResponseActionTopResponse{
		TotalCount: top.totalCount,
		TotalOther: top.totalOther,
	}
	for _, itm := range top.items {
		ret.Items = append(ret.Items, &vriskv1.ListResponseActionTopResponse_Item{
			Ref:         itm.ref,
			DisplayName: itm.displayName,
			PicURL:      itm.picURL,
			Count:       itm.count,
		})
	}

	return ret, nil
}
