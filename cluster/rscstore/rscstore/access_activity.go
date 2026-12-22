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
	"math"
	"sort"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/octelium/octelium-ee/pkg/apiutils/uaccessv1"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vaccessv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	accessDataPointMaxBuckets    = 1000
	accessDataPointAutoBuckets   = 120
	accessDataPointDefaultSeries = 8
	accessDataPointMaxSeries     = 25
	accessDataPointDefaultWindow = 24 * time.Hour

	accessTopDefaultLimit = 10
	accessTopMaxLimit     = 100
)

var accessDataPointAutoIntervals = []time.Duration{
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

func getAccessWindow(from, to *timestamppb.Timestamp) (time.Time, time.Time, error) {
	if from != nil {
		if err := from.CheckValid(); err != nil {
			return time.Time{}, time.Time{}, grpcutils.InvalidArg("Invalid from timestamp: %s", err.Error())
		}
	}

	if to != nil {
		if err := to.CheckValid(); err != nil {
			return time.Time{}, time.Time{}, grpcutils.InvalidArg("Invalid to timestamp: %s", err.Error())
		}
	}

	end := time.Now().UTC()
	if to != nil {
		end = to.AsTime().UTC()
	}

	start := end.Add(-accessDataPointDefaultWindow)
	if from != nil {
		start = from.AsTime().UTC()
	}

	if start.After(end) {
		return time.Time{}, time.Time{}, grpcutils.InvalidArg("The from timestamp must not be after the to timestamp")
	}

	return start, end, nil
}

func getAccessDataPointInterval(from, to time.Time, interval *metav1.Duration) (time.Duration, error) {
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

		if getAccessDataPointBucketCount(from, to, d) > accessDataPointMaxBuckets {
			return 0, grpcutils.InvalidArg(
				"The time range and the interval produce more than %d buckets", accessDataPointMaxBuckets)
		}

		return d, nil
	}

	for _, d := range accessDataPointAutoIntervals {
		if to.Sub(from)/d <= accessDataPointAutoBuckets {
			return d, nil
		}
	}

	d := accessDataPointAutoIntervals[len(accessDataPointAutoIntervals)-1]
	if getAccessDataPointBucketCount(from, to, d) > accessDataPointMaxBuckets {
		return 0, grpcutils.InvalidArg("The time range is too large")
	}

	return d, nil
}

func getAccessDataPointBucket(t time.Time, d time.Duration) int64 {
	secs := int64(d / time.Second)
	value := t.Unix()
	bucket := value / secs
	if value%secs < 0 {
		bucket--
	}
	return bucket * secs
}

func getAccessDataPointBucketCount(from, to time.Time, d time.Duration) int64 {
	return (getAccessDataPointBucket(to, d)-getAccessDataPointBucket(from, d))/int64(d/time.Second) + 1
}

func getAccessDataPointBuckets(from, to time.Time, d time.Duration) []int64 {
	secs := int64(d / time.Second)

	var ret []int64
	for cur := getAccessDataPointBucket(from, d); cur <= to.Unix(); cur += secs {
		ret = append(ret, cur)
	}

	return ret
}

type accessDataPointGroup struct {
	key  string
	name string
}

func getRequestDataPointGroup(groupBy vaccessv1.GetRequestDataPointRequest_GroupBy) (*accessDataPointGroup, error) {
	switch groupBy {
	case vaccessv1.GetRequestDataPointRequest_GROUP_BY_UNSET:
		return &accessDataPointGroup{key: `''`, name: `''`}, nil
	case vaccessv1.GetRequestDataPointRequest_STATE:
		return &accessDataPointGroup{
			key:  fmt.Sprintf(`COALESCE(%s, '%s')`, colStatusStateStatus, accessv1.Request_Status_State_STATUS_UNKNOWN.String()),
			name: `''`,
		}, nil
	case vaccessv1.GetRequestDataPointRequest_URGENCY:
		return &accessDataPointGroup{
			key:  fmt.Sprintf(`COALESCE(%s, '%s')`, colSpecUrgency, accessv1.Request_Spec_URGENCY_UNSET.String()),
			name: `''`,
		}, nil
	case vaccessv1.GetRequestDataPointRequest_EFFECT:
		return &accessDataPointGroup{
			key:  fmt.Sprintf(`COALESCE(%s, '%s')`, colStatusRuleEffect, accessv1.Policy_Spec_Rule_EFFECT_UNSET.String()),
			name: `''`,
		}, nil
	case vaccessv1.GetRequestDataPointRequest_ORIGIN:
		return &accessDataPointGroup{
			key:  fmt.Sprintf(`COALESCE(%s, '%s')`, colStatusOriginType, accessv1.Origin_TYPE_UNSET.String()),
			name: `''`,
		}, nil
	case vaccessv1.GetRequestDataPointRequest_POLICY:
		return &accessDataPointGroup{
			key:  fmt.Sprintf(`COALESCE(%s, '')`, colPolicyUID),
			name: fmt.Sprintf(`COALESCE(%s, '')`, colPolicyName),
		}, nil
	case vaccessv1.GetRequestDataPointRequest_REASON:
		return &accessDataPointGroup{
			key:  fmt.Sprintf(`COALESCE(%s, '%s')`, colStatusStateReason, accessv1.Request_Status_State_REASON_UNSET.String()),
			name: `''`,
		}, nil
	case vaccessv1.GetRequestDataPointRequest_CATALOG:
		return &accessDataPointGroup{
			key:  fmt.Sprintf(`COALESCE(%s, '')`, colSpecCatalogUID),
			name: fmt.Sprintf(`COALESCE(%s, '')`, colSpecCatalogName),
		}, nil
	case vaccessv1.GetRequestDataPointRequest_ACCESS_LEVEL:
		return &accessDataPointGroup{
			key:  fmt.Sprintf(`COALESCE(%s, '')`, colSpecAccessLevel),
			name: `''`,
		}, nil
	default:
		return nil, grpcutils.InvalidArg("Invalid groupBy")
	}
}

func getRequestDataPointTimeColumn(basis vaccessv1.GetRequestDataPointRequest_TimeBasis) (string, error) {
	switch basis {
	case vaccessv1.GetRequestDataPointRequest_TIME_BASIS_UNSET,
		vaccessv1.GetRequestDataPointRequest_CREATED_AT:
		return colCreatedAt, nil
	case vaccessv1.GetRequestDataPointRequest_DECIDED_AT:
		return colStatusApprovalEndAt, nil
	case vaccessv1.GetRequestDataPointRequest_ACTIVATED_AT:
		return colStatusGrantActivatedAt, nil
	case vaccessv1.GetRequestDataPointRequest_ENDED_AT:
		return colStatusGrantEndedAt, nil
	default:
		return "", grpcutils.InvalidArg("Invalid basis")
	}
}

type accessDataPointRow struct {
	bucket int64
	key    string
	name   string
	count  int64
}

func (s *Server) getRequestDataPoint(ctx context.Context,
	req *vaccessv1.GetRequestDataPointRequest) (*vaccessv1.GetRequestDataPointResponse, error) {

	from, to, err := getAccessWindow(req.From, req.To)
	if err != nil {
		return nil, err
	}

	interval, err := getAccessDataPointInterval(from, to, req.Interval)
	if err != nil {
		return nil, err
	}

	group, err := getRequestDataPointGroup(req.GroupBy)
	if err != nil {
		return nil, err
	}

	timeColumn, err := getRequestDataPointTimeColumn(req.Basis)
	if err != nil {
		return nil, err
	}

	filters, err := getSummaryFilters(uaccessv1.API, uaccessv1.Version, uaccessv1.KindRequest, nil)
	if err != nil {
		return nil, err
	}

	filters = append(filters,
		goqu.L(timeColumn).Gte(from.UTC()),
		goqu.L(timeColumn).Lte(to.UTC()))

	refFilters, err := getAccessRefFilters([]*accessRefFilter{
		{ref: req.PolicyRef, pth: "status.policyRef"},
		{ref: req.CatalogRef, pth: "spec.resource.catalog.catalogRef"},
		{ref: req.UserRef, pth: "status.userRef"},
	})
	if err != nil {
		return nil, err
	}
	filters = append(filters, refFilters...)

	filters, err = appendRequestScopeServiceFilter(filters, req.ServiceRef)
	if err != nil {
		return nil, err
	}

	items, err := s.queryAccessDataPoints(ctx, filters, timeColumn, interval, group)
	if err != nil {
		return nil, err
	}

	buckets := getAccessDataPointBuckets(from, to, interval)

	ret := &vaccessv1.GetRequestDataPointResponse{
		Datapoints: toRequestDataPoints(buckets, items, nil),
	}

	if req.GroupBy == vaccessv1.GetRequestDataPointRequest_GROUP_BY_UNSET {
		return ret, nil
	}

	for _, itm := range getAccessDataPointSeries(items, req.LimitSeries) {
		ret.Series = append(ret.Series, &vaccessv1.GetRequestDataPointResponse_Series{
			Key:         itm.key,
			DisplayName: itm.name,
			Total:       itm.total,
			Datapoints:  toRequestDataPoints(buckets, items, &itm.key),
		})
	}

	return ret, nil
}

func (s *Server) queryAccessDataPoints(ctx context.Context, filters []exp.Expression,
	timeColumn string, interval time.Duration, group *accessDataPointGroup) ([]*accessDataPointRow, error) {

	secs := int64(interval / time.Second)

	ds := goqu.From("resources").Where(filters...).
		Select(
			goqu.L(fmt.Sprintf(`CAST(floor(epoch(%s) / %d) AS BIGINT) * %d`, timeColumn, secs, secs)).As("bucket"),
			goqu.L(group.key).As("key"),
			goqu.L(fmt.Sprintf(`any_value(%s)`, group.name)).As("name"),
			goqu.L(`COUNT(*)`).As("count"),
		).
		GroupBy(goqu.L("bucket"), goqu.L("key"))

	sqln, sqlargs, err := ds.ToSQL()
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	rows, err := s.db.QueryContext(ctx, sqln, sqlargs...)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer rows.Close()

	var ret []*accessDataPointRow
	for rows.Next() {
		itm := &accessDataPointRow{}
		if err := rows.Scan(&itm.bucket, &itm.key, &itm.name, &itm.count); err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
		ret = append(ret, itm)
	}
	if err := rows.Err(); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

type accessDataPointSeries struct {
	key   string
	name  string
	total int64
}

func getAccessDataPointSeries(items []*accessDataPointRow, limitSeries uint32) []*accessDataPointSeries {
	limit := int(limitSeries)
	switch {
	case limit == 0:
		limit = accessDataPointDefaultSeries
	case limit > accessDataPointMaxSeries:
		limit = accessDataPointMaxSeries
	}

	totals := make(map[string]*accessDataPointSeries)
	for _, itm := range items {
		if itm.key == "" {
			continue
		}
		if _, ok := totals[itm.key]; !ok {
			totals[itm.key] = &accessDataPointSeries{key: itm.key, name: itm.name}
		}
		totals[itm.key].total += itm.count
	}

	var ret []*accessDataPointSeries
	for _, itm := range totals {
		ret = append(ret, itm)
	}

	sort.Slice(ret, func(i, j int) bool {
		if ret[i].total != ret[j].total {
			return ret[i].total > ret[j].total
		}
		return ret[i].key < ret[j].key
	})

	if len(ret) > limit {
		ret = ret[:limit]
	}

	return ret
}

func getAccessDataPointCounts(items []*accessDataPointRow, key *string) map[int64]int64 {
	ret := make(map[int64]int64)
	for _, itm := range items {
		if key != nil && itm.key != *key {
			continue
		}
		ret[itm.bucket] += itm.count
	}

	return ret
}

func toRequestDataPoints(buckets []int64, items []*accessDataPointRow,
	key *string) []*vaccessv1.GetRequestDataPointResponse_DataPoint {

	counts := getAccessDataPointCounts(items, key)

	ret := make([]*vaccessv1.GetRequestDataPointResponse_DataPoint, 0, len(buckets))
	for _, bucket := range buckets {
		ret = append(ret, &vaccessv1.GetRequestDataPointResponse_DataPoint{
			Count:     counts[bucket],
			Timestamp: timestamppb.New(time.Unix(bucket, 0).UTC()),
		})
	}

	return ret
}

type accessTopDimension struct {
	key  string
	name string
	kind string

	unnestKey  string
	unnestName string
}

func getRequestTopDimension(dim vaccessv1.ListRequestTopRequest_Dimension) (*accessTopDimension, error) {
	switch dim {
	case vaccessv1.ListRequestTopRequest_REQUESTER:
		return &accessTopDimension{key: colUserUID, name: colUserName, kind: `'User'`}, nil
	case vaccessv1.ListRequestTopRequest_SUBJECT:
		return &accessTopDimension{key: colSpecSubjectUserUID, name: colSpecSubjectUserName, kind: `'User'`}, nil
	case vaccessv1.ListRequestTopRequest_RESOURCE:
		return &accessTopDimension{
			key:  fmt.Sprintf(`COALESCE(%s, %s)`, colSpecCatalogUID, colSpecServiceUID),
			name: fmt.Sprintf(`COALESCE(%s, %s)`, colSpecCatalogName, colSpecServiceName),
			kind: fmt.Sprintf(`CASE WHEN %s IS NOT NULL THEN 'Catalog' ELSE 'Service' END`, colSpecCatalogUID),
		}, nil
	case vaccessv1.ListRequestTopRequest_SERVICE:
		return &accessTopDimension{
			key:        "top_key",
			name:       "top_name",
			kind:       `'Service'`,
			unnestKey:  colStatusScopeServiceUIDs,
			unnestName: colStatusScopeServiceNames,
		}, nil
	case vaccessv1.ListRequestTopRequest_POLICY:
		return &accessTopDimension{key: colPolicyUID, name: colPolicyName, kind: `'Policy'`}, nil
	case vaccessv1.ListRequestTopRequest_DIMENSION_UNSET:
		return nil, grpcutils.InvalidArg("The dimension must be set")
	default:
		return nil, grpcutils.InvalidArg("Invalid dimension")
	}
}

func getReviewTopDimension(dim vaccessv1.ListReviewTopRequest_Dimension) (*accessTopDimension, error) {
	switch dim {
	case vaccessv1.ListReviewTopRequest_REVIEWER:
		return &accessTopDimension{key: colUserUID, name: colUserName, kind: `'User'`}, nil
	case vaccessv1.ListReviewTopRequest_DIMENSION_UNSET:
		return nil, grpcutils.InvalidArg("The dimension must be set")
	default:
		return nil, grpcutils.InvalidArg("Invalid dimension")
	}
}

func getAccessTopLimit(limit uint32) uint32 {
	switch {
	case limit == 0:
		return accessTopDefaultLimit
	case limit > accessTopMaxLimit:
		return accessTopMaxLimit
	default:
		return limit
	}
}

func (s *Server) listRequestTop(ctx context.Context,
	req *vaccessv1.ListRequestTopRequest) (*vaccessv1.ListTopResponse, error) {

	dim, err := getRequestTopDimension(req.Dimension)
	if err != nil {
		return nil, err
	}

	filters, err := getSummaryFilters(uaccessv1.API, uaccessv1.Version, uaccessv1.KindRequest,
		&vmetav1.CommonSummaryOptions{
			From: req.From,
			To:   req.To,
		})
	if err != nil {
		return nil, err
	}

	refFilters, err := getAccessRefFilters([]*accessRefFilter{
		{ref: req.PolicyRef, pth: "status.policyRef"},
		{ref: req.CatalogRef, pth: "spec.resource.catalog.catalogRef"},
	})
	if err != nil {
		return nil, err
	}
	filters = append(filters, refFilters...)

	filters, err = appendRequestScopeServiceFilter(filters, req.ServiceRef)
	if err != nil {
		return nil, err
	}

	if req.State != accessv1.Request_Status_State_STATUS_UNKNOWN {
		filters = append(filters, goqu.L(colStatusStateStatus).Eq(req.State.String()))
	}

	return s.listAccessTop(ctx, filters, dim, getAccessTopLimit(req.Limit))
}

func (s *Server) listReviewTop(ctx context.Context,
	req *vaccessv1.ListReviewTopRequest) (*vaccessv1.ListTopResponse, error) {

	dim, err := getReviewTopDimension(req.Dimension)
	if err != nil {
		return nil, err
	}

	filters, err := getSummaryFilters(uaccessv1.API, uaccessv1.Version, uaccessv1.KindReview,
		&vmetav1.CommonSummaryOptions{
			From: req.From,
			To:   req.To,
		})
	if err != nil {
		return nil, err
	}

	if req.Decision != accessv1.Review_Spec_DECISION_UNSET {
		filters = append(filters, goqu.L(colSpecDecision).Eq(req.Decision.String()))
	}

	return s.listAccessTop(ctx, filters, dim, getAccessTopLimit(req.Limit))
}

func (s *Server) listAccessTop(ctx context.Context, filters []exp.Expression,
	dim *accessTopDimension, limit uint32) (*vaccessv1.ListTopResponse, error) {

	top, err := s.queryAccessTop(ctx, filters, dim, limit)
	if err != nil {
		return nil, err
	}

	ret := &vaccessv1.ListTopResponse{
		TotalCount: top.totalCount,
		TotalOther: top.totalOther,
	}
	for _, itm := range top.items {
		ret.Items = append(ret.Items, &vaccessv1.ListTopResponse_Item{
			Ref:         itm.ref,
			DisplayName: itm.displayName,
			PicURL:      itm.picURL,
			Count:       itm.count,
		})
	}

	return ret, nil
}

type accessTopItem struct {
	ref         *metav1.ObjectReference
	displayName string
	picURL      string
	count       uint64
}

type accessTop struct {
	items      []*accessTopItem
	totalCount uint64
	totalOther uint64
}

func (s *Server) queryAccessTop(ctx context.Context, filters []exp.Expression,
	dim *accessTopDimension, limit uint32) (*accessTop, error) {

	source := goqu.From("resources").Where(filters...)
	if dim.unnestKey != "" {
		source = goqu.From(goqu.From("resources").Where(filters...).Select(
			goqu.L(fmt.Sprintf(`unnest(COALESCE(%s, []))`, dim.unnestKey)).As(dim.key),
			goqu.L(fmt.Sprintf(`unnest(COALESCE(%s, []))`, dim.unnestName)).As(dim.name),
		).As("top"))
	}

	source = source.Where(goqu.L(fmt.Sprintf(`(%s IS NOT NULL AND %s != '')`, dim.key, dim.key)))

	ds := source.
		Select(
			goqu.L(dim.key).As("key"),
			goqu.L(fmt.Sprintf(`COALESCE(any_value(%s), '')`, dim.name)).As("name"),
			goqu.L(fmt.Sprintf(`any_value(%s)`, dim.kind)).As("kind"),
			goqu.L(`COUNT(*)`).As("count"),
		).
		GroupBy(goqu.L("key")).
		Order(goqu.L("count").Desc(), goqu.L("key").Asc()).
		Limit(uint(limit))

	sqln, sqlargs, err := ds.ToSQL()
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	rows, err := s.db.QueryContext(ctx, sqln, sqlargs...)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer rows.Close()

	ret := &accessTop{}
	var sum uint64

	for rows.Next() {
		var uid, name, kind string
		var count int64
		if err := rows.Scan(&uid, &name, &kind, &count); err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}

		ret.items = append(ret.items, &accessTopItem{
			ref: &metav1.ObjectReference{
				ApiVersion: getAccessTopAPIVersion(kind),
				Kind:       kind,
				Uid:        uid,
				Name:       name,
			},
			count: uint64(count),
		})
		sum += uint64(count)
	}
	if err := rows.Err(); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	{
		ds := source.
			Select(
				goqu.L(fmt.Sprintf(`COUNT(DISTINCT %s)`, dim.key)),
				goqu.L(`COUNT(*)`),
			)

		sqln, sqlargs, err := ds.ToSQL()
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}

		var totalCount, total int64
		if err := s.db.QueryRowContext(ctx, sqln, sqlargs...).Scan(&totalCount, &total); err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}

		ret.totalCount = uint64(totalCount)
		if uint64(total) > sum {
			ret.totalOther = uint64(total) - sum
		}
	}

	if err := s.setAccessTopDisplayInfo(ctx, ret.items); err != nil {
		return nil, err
	}

	return ret, nil
}

func getAccessTopAPIVersion(kind string) string {
	switch kind {
	case ucorev1.KindUser, ucorev1.KindService:
		return ucorev1.APIVersion
	case uriskv1.KindDetectionRule, uriskv1.KindResponsePolicy:
		return uriskv1.APIVersion
	default:
		return uaccessv1.APIVersion
	}
}

func (s *Server) setAccessTopDisplayInfo(ctx context.Context, items []*accessTopItem) error {
	if len(items) == 0 {
		return nil
	}

	itemsByUID := make(map[string]*accessTopItem)
	uids := make([]string, 0, len(items))
	for _, itm := range items {
		itemsByUID[itm.ref.Uid] = itm
		uids = append(uids, itm.ref.Uid)
	}

	ds := goqu.From("resources").
		Where(goqu.L(`uid`).In(uids)).
		Select(
			goqu.L(`uid`),
			goqu.L(fmt.Sprintf(`COALESCE(%s, '')`, colDisplayName)),
			goqu.L(`COALESCE(json_extract_string(rsc, '$.metadata.picURL'), '')`),
		)

	sqln, sqlargs, err := ds.ToSQL()
	if err != nil {
		return grpcutils.InternalWithErr(err)
	}

	rows, err := s.db.QueryContext(ctx, sqln, sqlargs...)
	if err != nil {
		return grpcutils.InternalWithErr(err)
	}
	defer rows.Close()

	for rows.Next() {
		var uid, displayName, picURL string
		if err := rows.Scan(&uid, &displayName, &picURL); err != nil {
			return grpcutils.InternalWithErr(err)
		}

		itm := itemsByUID[uid]
		itm.displayName = displayName
		itm.picURL = picURL
	}
	if err := rows.Err(); err != nil {
		return grpcutils.InternalWithErr(err)
	}

	return nil
}
