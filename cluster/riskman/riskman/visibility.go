// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	dataPointMaxBuckets    = 1000
	dataPointAutoBuckets   = 120
	dataPointDefaultSeries = 8
	dataPointMaxSeries     = 25
	dataPointDefaultWindow = 24 * time.Hour

	topDefaultLimit = 10
	topMaxLimit     = 100
)

var dataPointAutoIntervals = []time.Duration{
	time.Minute,
	5 * time.Minute,
	15 * time.Minute,
	30 * time.Minute,
	time.Hour,
	3 * time.Hour,
	6 * time.Hour,
	12 * time.Hour,
	24 * time.Hour,
	7 * 24 * time.Hour,
}

type srvVisibility struct {
	vriskv1.UnimplementedResourceServiceServer
	s *Server
}

func (s *srvVisibility) GetDetectionSummary(ctx context.Context, req *vriskv1.GetDetectionSummaryRequest) (*vriskv1.GetDetectionSummaryResponse, error) {
	return s.s.getDetectionSummary(ctx, req, time.Now().UTC())
}

func (s *srvVisibility) GetEntityRiskSummary(ctx context.Context, req *vriskv1.GetEntityRiskSummaryRequest) (*vriskv1.GetEntityRiskSummaryResponse, error) {
	return s.s.getEntityRiskSummary(ctx, time.Now().UTC())
}

func (s *srvVisibility) ListDetection(ctx context.Context, req *vriskv1.ListDetectionOptions) (*riskv1.DetectionList, error) {
	return s.s.doListDetection(ctx, req, time.Now().UTC())
}

func (s *srvVisibility) ListEntityRisk(ctx context.Context, req *vriskv1.ListEntityRiskOptions) (*riskv1.EntityRiskList, error) {
	return s.s.doListEntityRisk(ctx, req, time.Now().UTC())
}

func (s *srvVisibility) GetDetectionDataPoint(ctx context.Context, req *vriskv1.GetDetectionDataPointRequest) (*vriskv1.GetDataPointResponse, error) {
	return s.s.getDetectionDataPoint(ctx, req, time.Now().UTC())
}

func (s *srvVisibility) ListDetectionTop(ctx context.Context, req *vriskv1.ListDetectionTopRequest) (*vriskv1.ListDetectionTopResponse, error) {
	return s.s.listDetectionTop(ctx, req, time.Now().UTC())
}

func (s *Server) getDetectionSummary(ctx context.Context,
	req *vriskv1.GetDetectionSummaryRequest, now time.Time) (*vriskv1.GetDetectionSummaryResponse, error) {
	common := req.Common

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	ret, err := s.doDetectionSummary(ctx, tx, req, common.GetFrom(), common.GetTo(), now)
	if err != nil {
		return nil, err
	}

	if common.GetCompareFrom() != nil || common.GetCompareTo() != nil {
		ret.Previous, err = s.doDetectionSummary(ctx, tx, req, common.GetCompareFrom(), common.GetCompareTo(), now)
		if err != nil {
			return nil, err
		}
	}

	return ret, nil
}

func (s *Server) doDetectionSummary(ctx context.Context, q queryer, req *vriskv1.GetDetectionSummaryRequest,
	from, to *timestamppb.Timestamp, now time.Time) (*vriskv1.GetDetectionSummaryResponse, error) {
	b := &builder{}
	conds, err := getDetectionConds(b, &vriskv1.ListDetectionOptions{
		Common: &vmetav1.CommonListOptions{
			From: from,
			To:   to,
		},
		DetectionRuleRef: req.DetectionRuleRef,
		UserRef:          req.UserRef,
		SessionRef:       req.SessionRef,
		ServiceRef:       req.ServiceRef,
		Modes:            req.Modes,
		Severities:       req.Severities,
		TriageStatuses:   req.TriageStatuses,
	}, now)
	if err != nil {
		return nil, err
	}

	ret := &vriskv1.GetDetectionSummaryResponse{}

	var cols []string
	var vals []any
	add := func(val any, col string) {
		cols = append(cols, col)
		vals = append(vals, val)
	}
	addCount := func(val *uint64, cond string) {
		add(val, fmt.Sprintf("COUNT(*) FILTER (WHERE %s)", cond))
	}

	add(&ret.TotalNumber, "COUNT(*)")

	for state, val := range map[riskv1.Detection_Status_State]*uint64{
		riskv1.Detection_Status_ACTIVE:    &ret.TotalActive,
		riskv1.Detection_Status_PARTIAL:   &ret.TotalPartial,
		riskv1.Detection_Status_EXPIRED:   &ret.TotalExpired,
		riskv1.Detection_Status_CLOSED:    &ret.TotalClosed,
		riskv1.Detection_Status_RETRACTED: &ret.TotalRetracted,
		riskv1.Detection_Status_RETIRED:   &ret.TotalRetired,
	} {
		addCount(val, fmt.Sprintf("state = %d", state))
	}

	for severity, val := range map[riskv1.Severity]*uint64{
		riskv1.Severity_LOW:      &ret.TotalSeverityLow,
		riskv1.Severity_MEDIUM:   &ret.TotalSeverityMedium,
		riskv1.Severity_HIGH:     &ret.TotalSeverityHigh,
		riskv1.Severity_CRITICAL: &ret.TotalSeverityCritical,
	} {
		addCount(val, fmt.Sprintf("severity = %d", severity))
	}

	for triageStatus, val := range map[riskv1.Detection_Status_Triage_Status]*uint64{
		riskv1.Detection_Status_Triage_OPEN:          &ret.TotalTriageOpen,
		riskv1.Detection_Status_Triage_INVESTIGATING: &ret.TotalTriageInvestigating,
		riskv1.Detection_Status_Triage_CLOSED:        &ret.TotalTriageClosed,
	} {
		addCount(val, fmt.Sprintf("triage_status = %d", triageStatus))
	}

	for verdict, val := range map[riskv1.Detection_Status_Triage_Verdict]*uint64{
		riskv1.Detection_Status_Triage_TRUE_POSITIVE:   &ret.TotalTruePositive,
		riskv1.Detection_Status_Triage_BENIGN_POSITIVE: &ret.TotalBenignPositive,
		riskv1.Detection_Status_Triage_FALSE_POSITIVE:  &ret.TotalFalsePositive,
		riskv1.Detection_Status_Triage_UNDETERMINED:    &ret.TotalUndetermined,
	} {
		addCount(val, fmt.Sprintf("triage_verdict = %d", verdict))
	}

	addCount(&ret.TotalConfirmed, confirmedExpr)

	isOpen := fmt.Sprintf("triage_status = %d", riskv1.Detection_Status_Triage_OPEN)
	addCount(&ret.TotalOpenHigh, fmt.Sprintf("%s AND severity = %d", isOpen, riskv1.Severity_HIGH))
	addCount(&ret.TotalOpenCritical, fmt.Sprintf("%s AND severity = %d", isOpen, riskv1.Severity_CRITICAL))
	addCount(&ret.TotalUnassigned, fmt.Sprintf("triage_status != %d AND triage_assignee_uid IS NULL",
		riskv1.Detection_Status_Triage_CLOSED))
	addCount(&ret.TotalStale, staleCond(b, req.StaleAfter, now))

	var oldestOpenAt sql.NullTime
	add(&oldestOpenAt, fmt.Sprintf("MIN(created_at) FILTER (WHERE %s)", isOpen))

	addCount(&ret.TotalManual, fmt.Sprintf("origin = %d", originManual))
	addCount(&ret.TotalResponded, "responses IS NOT NULL")
	add(&ret.TotalMatch, "CAST(COALESCE(SUM(match_count), 0) AS UBIGINT)")

	add(&ret.TotalDetectionRule, "COUNT(DISTINCT rule_uid)")
	add(&ret.TotalUser, "COUNT(DISTINCT user_uid)")
	add(&ret.TotalSession, "COUNT(DISTINCT session_uid)")
	add(&ret.TotalService, "COUNT(DISTINCT service_uid)")
	add(&ret.TotalSourceIP, "COUNT(DISTINCT source_ip)")
	add(&ret.TotalMitreTechnique,
		"COALESCE(len(list_distinct(flatten(list(COALESCE(mitre_techniques, []))))), 0)")

	triageTime := &vriskv1.TimeDistribution{}
	closeTime := &vriskv1.TimeDistribution{}
	for _, item := range []struct {
		val  *vriskv1.TimeDistribution
		expr string
	}{
		{val: triageTime, expr: fmt.Sprintf("CASE WHEN origin = %d THEN epoch(triaged_at) - epoch(created_at) END", originRule)},
		{val: closeTime, expr: "epoch(closed_at) - epoch(created_at)"},
	} {
		add(&item.val.Count, fmt.Sprintf("COUNT(%s)", item.expr))
		add(&item.val.AverageSeconds, fmt.Sprintf("COALESCE(AVG(%s), 0)", item.expr))
		add(&item.val.P50Seconds, fmt.Sprintf("COALESCE(quantile_cont(%s, 0.5), 0)", item.expr))
		add(&item.val.P90Seconds, fmt.Sprintf("COALESCE(quantile_cont(%s, 0.9), 0)", item.expr))
		add(&item.val.MaxSeconds, fmt.Sprintf("COALESCE(MAX(%s), 0)", item.expr))
	}

	if err := queryRows(ctx, q, fmt.Sprintf(`SELECT %s FROM (SELECT *, %s AS state FROM detection WHERE %s)`,
		strings.Join(cols, ", "), stateExpr(b, now), strings.Join(conds, " AND ")), b.args,
		func(row rowScanner) error {
			return row.Scan(vals...)
		}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret.OldestOpenAt = toTimestamp(oldestOpenAt)
	if triageTime.Count > 0 {
		ret.TriageTime = triageTime
	}
	if closeTime.Count > 0 {
		ret.CloseTime = closeTime
	}

	return ret, nil
}

func (s *Server) getEntityRiskSummary(ctx context.Context, now time.Time) (*vriskv1.GetEntityRiskSummaryResponse, error) {
	scoring, err := s.getEntityScoring(ctx)
	if err != nil {
		return nil, err
	}

	b := &builder{}
	query, err := getEntityRiskQuery(b, scoring, []string{"true"}, nil, now)
	if err != nil {
		return nil, err
	}

	levelCond := func(level corev1.RiskState_Level) string {
		cond := fmt.Sprintf("score >= %d", getMinScore(level))
		if level == corev1.RiskState_CRITICAL {
			return cond
		}
		return fmt.Sprintf("%s AND score < %d", cond, getMinScore(level+1))
	}

	ret := &vriskv1.GetEntityRiskSummaryResponse{}

	if err := queryRows(ctx, s.db, fmt.Sprintf(`SELECT COUNT(*),
	COUNT(*) FILTER (WHERE kind = %d), COUNT(*) FILTER (WHERE kind = %d),
	COUNT(*) FILTER (WHERE %s), COUNT(*) FILTER (WHERE %s), COUNT(*) FILTER (WHERE %s), COUNT(*) FILTER (WHERE %s),
	COALESCE(MAX(score), 0), CAST(COALESCE(SUM(contribution_count), 0) AS UBIGINT)
FROM (%s)`, riskv1.EntityRisk_USER, riskv1.EntityRisk_SESSION,
		levelCond(corev1.RiskState_LOW), levelCond(corev1.RiskState_MEDIUM),
		levelCond(corev1.RiskState_HIGH), levelCond(corev1.RiskState_CRITICAL), query), b.args,
		func(row rowScanner) error {
			return row.Scan(&ret.TotalNumber, &ret.TotalUser, &ret.TotalSession,
				&ret.TotalLevelLow, &ret.TotalLevelMedium, &ret.TotalLevelHigh, &ret.TotalLevelCritical,
				&ret.MaxScore, &ret.TotalDetection)
		}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

func getDataPointWindow(fromArg, toArg *timestamppb.Timestamp, now time.Time) (time.Time, time.Time, error) {
	to, err := getTime(toArg, now)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}

	from, err := getTime(fromArg, to.Add(-dataPointDefaultWindow))
	if err != nil {
		return time.Time{}, time.Time{}, err
	}

	if from.After(to) {
		return time.Time{}, time.Time{}, grpcutils.InvalidArg("The from timestamp must not be after the to timestamp")
	}

	return from, to, nil
}

func getDataPointInterval(from, to time.Time, interval *metav1.Duration) (time.Duration, error) {
	if interval != nil && interval.Type != nil {
		var value uint32
		var unit time.Duration
		switch interval.Type.(type) {
		case *metav1.Duration_Milliseconds:
			value, unit = interval.GetMilliseconds(), time.Millisecond
		case *metav1.Duration_Seconds:
			value, unit = interval.GetSeconds(), time.Second
		case *metav1.Duration_Minutes:
			value, unit = interval.GetMinutes(), time.Minute
		case *metav1.Duration_Hours:
			value, unit = interval.GetHours(), time.Hour
		case *metav1.Duration_Days:
			value, unit = interval.GetDays(), 24*time.Hour
		case *metav1.Duration_Weeks:
			value, unit = interval.GetWeeks(), 7*24*time.Hour
		case *metav1.Duration_Months:
			value, unit = interval.GetMonths(), 30*24*time.Hour
		default:
			return 0, grpcutils.InvalidArg("Invalid interval")
		}

		if uint64(value) > uint64(math.MaxInt64)/uint64(unit) {
			return 0, grpcutils.InvalidArg("The interval is too large")
		}
		d := (time.Duration(value) * unit).Truncate(time.Second)
		if d < time.Second {
			return 0, grpcutils.InvalidArg("Invalid interval")
		}

		if getDataPointBucketCount(from, to, d) > dataPointMaxBuckets {
			return 0, grpcutils.InvalidArg(
				"The time range and the interval produce more than %d buckets", dataPointMaxBuckets)
		}

		return d, nil
	}

	for _, d := range dataPointAutoIntervals {
		if to.Sub(from)/d <= dataPointAutoBuckets {
			return d, nil
		}
	}

	d := dataPointAutoIntervals[len(dataPointAutoIntervals)-1]
	if getDataPointBucketCount(from, to, d) > dataPointMaxBuckets {
		return 0, grpcutils.InvalidArg("The time range is too large")
	}

	return d, nil
}

func getDataPointBucket(t time.Time, d time.Duration) int64 {
	secs := int64(d / time.Second)
	value := t.Unix()
	bucket := value / secs
	if value%secs < 0 {
		bucket--
	}

	return bucket * secs
}

func getDataPointBucketCount(from, to time.Time, d time.Duration) int64 {
	return (getDataPointBucket(to, d)-getDataPointBucket(from, d))/int64(d/time.Second) + 1
}

type dataPointGroup struct {
	key      string
	name     string
	enumName map[int32]string
}

func (g *dataPointGroup) getKey(key string) string {
	if g.enumName == nil {
		return key
	}

	val, err := strconv.ParseInt(key, 10, 32)
	if err != nil {
		return key
	}

	return g.enumName[int32(val)]
}

func getDetectionDataPointGroup(b *builder,
	groupBy vriskv1.GetDetectionDataPointRequest_GroupBy, now time.Time) (*dataPointGroup, error) {
	switch groupBy {
	case vriskv1.GetDetectionDataPointRequest_SEVERITY:
		return &dataPointGroup{key: "severity", name: "''", enumName: riskv1.Severity_name}, nil
	case vriskv1.GetDetectionDataPointRequest_STATE:
		return &dataPointGroup{key: stateExpr(b, now), name: "''", enumName: riskv1.Detection_Status_State_name}, nil
	case vriskv1.GetDetectionDataPointRequest_TRIAGE_STATUS:
		return &dataPointGroup{key: "triage_status", name: "''", enumName: riskv1.Detection_Status_Triage_Status_name}, nil
	case vriskv1.GetDetectionDataPointRequest_VERDICT:
		return &dataPointGroup{
			key: "COALESCE(triage_verdict, 0)", name: "''", enumName: riskv1.Detection_Status_Triage_Verdict_name}, nil
	case vriskv1.GetDetectionDataPointRequest_DETECTION_RULE:
		return &dataPointGroup{key: "rule_uid", name: "rule_name"}, nil
	case vriskv1.GetDetectionDataPointRequest_USER:
		return &dataPointGroup{key: "user_uid", name: "user_name"}, nil
	case vriskv1.GetDetectionDataPointRequest_MITRE_TECHNIQUE:
		return &dataPointGroup{key: "unnest(mitre_techniques)", name: "''"}, nil
	default:
		return nil, grpcutils.InvalidArg("Invalid groupBy")
	}
}

func getDetectionDataPointColumn(basis vriskv1.GetDetectionDataPointRequest_TimeBasis) (string, error) {
	switch basis {
	case vriskv1.GetDetectionDataPointRequest_TIME_BASIS_UNSET,
		vriskv1.GetDetectionDataPointRequest_FIRST_MATCH_AT:
		return "first_match_at", nil
	case vriskv1.GetDetectionDataPointRequest_TRIAGED_AT:
		return "triaged_at", nil
	case vriskv1.GetDetectionDataPointRequest_CLOSED_AT:
		return "closed_at", nil
	default:
		return "", grpcutils.InvalidArg("Invalid basis")
	}
}

type dataPointSeries struct {
	key    string
	name   string
	total  int64
	counts map[int64]int64
}

func (d *dataPointSeries) toDataPoints(from, to time.Time, interval time.Duration) []*vriskv1.GetDataPointResponse_DataPoint {
	secs := int64(interval / time.Second)

	var ret []*vriskv1.GetDataPointResponse_DataPoint
	for bucket := getDataPointBucket(from, interval); bucket <= to.Unix(); bucket += secs {
		ret = append(ret, &vriskv1.GetDataPointResponse_DataPoint{
			Count:     d.counts[bucket],
			Timestamp: pbutils.Timestamp(time.Unix(bucket, 0).UTC()),
		})
	}

	return ret
}

func getTopDataPointSeries(seriesMap map[string]*dataPointSeries, limitSeries uint32) []*dataPointSeries {
	limit := int(limitSeries)
	switch {
	case limit == 0:
		limit = dataPointDefaultSeries
	case limit > dataPointMaxSeries:
		limit = dataPointMaxSeries
	}

	ret := slices.SortedFunc(maps.Values(seriesMap), func(a, b *dataPointSeries) int {
		return cmp.Or(cmp.Compare(b.total, a.total), cmp.Compare(a.key, b.key))
	})

	return ret[:min(limit, len(ret))]
}

func (s *Server) getDetectionDataPoint(ctx context.Context,
	req *vriskv1.GetDetectionDataPointRequest, now time.Time) (*vriskv1.GetDataPointResponse, error) {
	from, to, err := getDataPointWindow(req.From, req.To, now)
	if err != nil {
		return nil, err
	}

	interval, err := getDataPointInterval(from, to, req.Interval)
	if err != nil {
		return nil, err
	}

	col, err := getDetectionDataPointColumn(req.Basis)
	if err != nil {
		return nil, err
	}

	b := &builder{}
	conds, err := getDetectionConds(b, &vriskv1.ListDetectionOptions{
		DetectionRuleRef: req.DetectionRuleRef,
		UserRef:          req.UserRef,
		SessionRef:       req.SessionRef,
		ServiceRef:       req.ServiceRef,
		Modes:            req.Modes,
		Severities:       req.Severities,
	}, now)
	if err != nil {
		return nil, err
	}

	where := fmt.Sprintf("%s AND %s >= %s AND %s <= %s", strings.Join(conds, " AND "), col, b.p(from), col, b.p(to))
	secs := int64(interval / time.Second)
	bucket := fmt.Sprintf("CAST(floor(epoch(%s) / %d) AS BIGINT) * %d", col, secs, secs)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	total := &dataPointSeries{counts: make(map[int64]int64)}
	if err := queryRows(ctx, tx, fmt.Sprintf(`SELECT %s AS bucket, COUNT(*) FROM detection WHERE %s GROUP BY bucket`,
		bucket, where), b.args, func(row rowScanner) error {
		var bucket, count int64
		if err := row.Scan(&bucket, &count); err != nil {
			return err
		}
		total.counts[bucket] = count
		return nil
	}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret := &vriskv1.GetDataPointResponse{
		Datapoints: total.toDataPoints(from, to, interval),
	}

	if req.GroupBy == vriskv1.GetDetectionDataPointRequest_GROUP_BY_UNSET {
		return ret, nil
	}

	group, err := getDetectionDataPointGroup(b, req.GroupBy, now)
	if err != nil {
		return nil, err
	}

	seriesMap := make(map[string]*dataPointSeries)
	if err := queryRows(ctx, tx, fmt.Sprintf(`SELECT bucket, key, arg_max(name, created_at), COUNT(*) FROM (
	SELECT %s AS bucket, CAST(%s AS VARCHAR) AS key, COALESCE(%s, '') AS name, created_at FROM detection WHERE %s
) WHERE key IS NOT NULL GROUP BY bucket, key ORDER BY bucket`, bucket, group.key, group.name, where), b.args,
		func(row rowScanner) error {
			var bucket, count int64
			var key, name string
			if err := row.Scan(&bucket, &key, &name, &count); err != nil {
				return err
			}

			key = group.getKey(key)
			series, ok := seriesMap[key]
			if !ok {
				series = &dataPointSeries{key: key, counts: make(map[int64]int64)}
				seriesMap[key] = series
			}
			series.name = name
			series.total += count
			series.counts[bucket] = count

			return nil
		}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	for _, series := range getTopDataPointSeries(seriesMap, req.LimitSeries) {
		ret.Series = append(ret.Series, &vriskv1.GetDataPointResponse_Series{
			Key:         series.key,
			DisplayName: series.name,
			Total:       series.total,
			Datapoints:  series.toDataPoints(from, to, interval),
		})
	}

	return ret, nil
}

type topDimension struct {
	key    string
	name   string
	getRef func(uid, name string) *metav1.ObjectReference
}

func getDetectionTopDimension(dim vriskv1.ListDetectionTopRequest_Dimension) (*topDimension, error) {
	getCoreRef := func(kind string) func(uid, name string) *metav1.ObjectReference {
		return func(uid, name string) *metav1.ObjectReference {
			return getRef(kind, uid, name)
		}
	}

	switch dim {
	case vriskv1.ListDetectionTopRequest_DETECTION_RULE:
		return &topDimension{key: "rule_uid", name: "rule_name", getRef: func(uid, name string) *metav1.ObjectReference {
			return getRiskRef(uriskv1.KindDetectionRule, uid, name)
		}}, nil
	case vriskv1.ListDetectionTopRequest_USER:
		return &topDimension{key: "user_uid", name: "user_name", getRef: getCoreRef(ucorev1.KindUser)}, nil
	case vriskv1.ListDetectionTopRequest_SESSION:
		return &topDimension{key: "session_uid", name: "session_name", getRef: getCoreRef(ucorev1.KindSession)}, nil
	case vriskv1.ListDetectionTopRequest_SERVICE:
		return &topDimension{key: "service_uid", name: "service_name", getRef: getCoreRef(ucorev1.KindService)}, nil
	case vriskv1.ListDetectionTopRequest_SOURCE_IP:
		return &topDimension{key: "source_ip", name: "''"}, nil
	case vriskv1.ListDetectionTopRequest_MITRE_TECHNIQUE:
		return &topDimension{key: "unnest(mitre_techniques)", name: "''"}, nil
	case vriskv1.ListDetectionTopRequest_ASSIGNEE:
		return &topDimension{key: "triage_assignee_uid", name: "triage_assignee_name", getRef: getCoreRef(ucorev1.KindUser)}, nil
	case vriskv1.ListDetectionTopRequest_DIMENSION_UNSET:
		return nil, grpcutils.InvalidArg("The dimension must be set")
	default:
		return nil, grpcutils.InvalidArg("Invalid dimension")
	}
}

func (s *Server) listDetectionTop(ctx context.Context,
	req *vriskv1.ListDetectionTopRequest, now time.Time) (*vriskv1.ListDetectionTopResponse, error) {
	dim, err := getDetectionTopDimension(req.Dimension)
	if err != nil {
		return nil, err
	}

	b := &builder{}
	conds, err := getDetectionConds(b, &vriskv1.ListDetectionOptions{
		Common: &vmetav1.CommonListOptions{
			From: req.From,
			To:   req.To,
		},
		DetectionRuleRef: req.DetectionRuleRef,
		UserRef:          req.UserRef,
		SessionRef:       req.SessionRef,
		ServiceRef:       req.ServiceRef,
		Modes:            req.Modes,
		States:           req.States,
		Severities:       req.Severities,
		TriageStatuses:   req.TriageStatuses,
		Verdicts:         req.Verdicts,
	}, now)
	if err != nil {
		return nil, err
	}

	limit := req.Limit
	switch {
	case limit == 0:
		limit = topDefaultLimit
	case limit > topMaxLimit:
		limit = topMaxLimit
	}

	ret := &vriskv1.ListDetectionTopResponse{}
	var total, sum uint64

	if err := queryRows(ctx, s.db, fmt.Sprintf(`SELECT key, arg_max(name, created_at), COUNT(*) AS c,
	COUNT(*) FILTER (WHERE state = %d), COUNT(*) FILTER (WHERE triage_status = %d),
	COUNT(*) FILTER (WHERE triage_verdict = %d), COUNT(*) FILTER (WHERE triage_verdict = %d),
	COUNT(*) FILTER (WHERE triage_verdict = %d), MAX(severity), MAX(last_match_at),
	COUNT(*) OVER (), CAST(SUM(COUNT(*)) OVER () AS UBIGINT)
FROM (
	SELECT %s AS key, COALESCE(%s, '') AS name, %s AS state, created_at, severity, last_match_at, triage_status, triage_verdict
	FROM detection WHERE %s
) WHERE key IS NOT NULL GROUP BY key ORDER BY c DESC, key LIMIT %d`,
		riskv1.Detection_Status_ACTIVE, riskv1.Detection_Status_Triage_OPEN,
		riskv1.Detection_Status_Triage_TRUE_POSITIVE, riskv1.Detection_Status_Triage_BENIGN_POSITIVE,
		riskv1.Detection_Status_Triage_FALSE_POSITIVE,
		dim.key, dim.name, stateExpr(b, now), strings.Join(conds, " AND "), limit), b.args,
		func(row rowScanner) error {
			var name string
			var lastMatchAt time.Time
			item := &vriskv1.ListDetectionTopResponse_Item{}
			if err := row.Scan(&item.Key, &name, &item.Count, &item.TotalActive, &item.TotalOpen,
				&item.TotalTruePositive, &item.TotalBenignPositive, &item.TotalFalsePositive,
				&item.MaxSeverity, &lastMatchAt, &ret.TotalCount, &total); err != nil {
				return err
			}

			if dim.getRef != nil {
				item.Ref = dim.getRef(item.Key, name)
			}
			item.LastMatchAt = pbutils.Timestamp(lastMatchAt)
			sum += item.Count
			ret.Items = append(ret.Items, item)

			return nil
		}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret.TotalOther = total - sum

	if err := s.setDetectionTopDisplayInfo(ctx, req.Dimension, ret.Items); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

func (s *Server) setDetectionTopDisplayInfo(ctx context.Context,
	dim vriskv1.ListDetectionTopRequest_Dimension, items []*vriskv1.ListDetectionTopResponse_Item) error {
	if len(items) == 0 {
		return nil
	}

	byUID := make(map[string]*vriskv1.ListDetectionTopResponse_Item)
	for _, item := range items {
		byUID[item.Key] = item
	}

	switch dim {
	case vriskv1.ListDetectionTopRequest_DETECTION_RULE:
		ruleList, err := s.octeliumC.RiskC().ListDetectionRule(ctx, &rmetav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, rule := range ruleList.Items {
			if item, ok := byUID[rule.Metadata.Uid]; ok {
				item.DisplayName = rule.Metadata.DisplayName
			}
		}

		return nil
	case vriskv1.ListDetectionTopRequest_USER, vriskv1.ListDetectionTopRequest_ASSIGNEE:
		return queryRows(ctx, s.db, `SELECT uid, display_name, pic_url FROM dim_user WHERE uid IN (SELECT unnest(?))`,
			[]any{slices.Collect(maps.Keys(byUID))}, func(row rowScanner) error {
				var uid string
				var displayName, picURL sql.NullString
				if err := row.Scan(&uid, &displayName, &picURL); err != nil {
					return err
				}
				byUID[uid].DisplayName, byUID[uid].PicURL = displayName.String, picURL.String

				return nil
			})
	default:
		return nil
	}
}
