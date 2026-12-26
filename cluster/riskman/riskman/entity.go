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
	"maps"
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
)

const (
	behaviorPointsPercent  = 15
	maxBehaviorPoints      = riskutils.ScoreStep
	maxEntityContributions = 30

	contributionOrder = "score DESC, score_expires_at DESC, last_match_at DESC, uid"
)

type entityScoring struct {
	behaviorPercent int
	behaviors       map[string]string
}

func (s *Server) getEntityScoring(ctx context.Context) (*entityScoring, error) {
	cfg, err := s.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	rules, err := s.listRules(ctx)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret := &entityScoring{
		behaviorPercent: behaviorPointsPercent,
		behaviors:       make(map[string]string),
	}
	if cfg.GetSpec().GetScoring().GetIsHighestOnly() {
		ret.behaviorPercent = 0
	}

	for _, rule := range rules {
		if behavior := rule.GetSpec().GetRisk().GetBehavior(); behavior != "" {
			ret.behaviors[rule.Metadata.Uid] = behavior
		}
	}

	return ret, nil
}

type entityContribution struct {
	uid    string
	points uint32
}

type entityRow struct {
	kind              riskv1.EntityRisk_Kind
	uid               string
	name              string
	userUID           string
	userName          string
	score             uint32
	scoreExpiresAt    sql.NullTime
	expiresAt         sql.NullTime
	contributionCount uint32
	contributions     []*entityContribution
}

func (e *entityRow) toProto() *riskv1.EntityRisk {
	ret := &riskv1.EntityRisk{
		EntityRef:         getRef(ucorev1.KindUser, e.uid, e.name),
		UserRef:           getRef(ucorev1.KindUser, e.userUID, e.userName),
		Score:             e.score,
		Level:             riskutils.GetScoreLevel(e.score),
		ScoreExpiresAt:    toTimestamp(e.scoreExpiresAt),
		ExpiresAt:         toTimestamp(e.expiresAt),
		ContributionCount: e.contributionCount,
	}
	if e.kind == riskv1.EntityRisk_SESSION {
		ret.EntityRef = getRef(ucorev1.KindSession, e.uid, e.name)
	}

	return ret
}

func getEntityRiskQuery(b *builder, scoring *entityScoring, conds []string,
	ruleRef *metav1.ObjectReference, now time.Time) (string, error) {
	having := "true"
	if ruleRef != nil {
		cond, err := refCond(b, "rule_uid", "rule_name", ruleRef, uriskv1.KindDetectionRule)
		if err != nil {
			return "", err
		}
		having = fmt.Sprintf("bool_or(COALESCE(%s, false))", cond)
	}

	ruleUIDs := slices.Sorted(maps.Keys(scoring.behaviors))
	behaviors := make([]string, 0, len(ruleUIDs))
	for _, uid := range ruleUIDs {
		behaviors = append(behaviors, scoring.behaviors[uid])
	}

	return fmt.Sprintf(`WITH b AS (
	SELECT unnest(CAST(%s AS VARCHAR[])) AS behavior_rule_uid, unnest(CAST(%s AS VARCHAR[])) AS behavior
), c AS (
	SELECT entity_kind AS kind,
		CASE entity_kind WHEN %d THEN session_uid ELSE user_uid END AS entity_uid,
		CASE entity_kind WHEN %d THEN session_name ELSE user_name END AS entity_name,
		user_uid, user_name, rule_uid, rule_name, uid, last_match_at, %s AS expires_at,
		COALESCE(behavior, rule_uid, '') AS behavior,
		detection_score(base_score, last_match_at, %s, %s) AS score,
		detection_score_expires_at(base_score, last_match_at, %s, %s, %s) AS score_expires_at
	FROM detection LEFT JOIN b ON behavior_rule_uid = rule_uid
	WHERE entity_kind IS NOT NULL AND %s = %d AND %s
), d AS (
	SELECT *, ROW_NUMBER() OVER (PARTITION BY kind, entity_uid, behavior ORDER BY %s) = 1 AS is_counted FROM c
), e AS (
	SELECT *, CASE WHEN is_counted THEN score * %d // 100 ELSE 0 END AS share FROM d
), f AS (
	SELECT *, ROW_NUMBER() OVER w AS n, least(%d, %d - first_value(score) OVER w) AS max_added,
		sum(share) OVER w - first_value(share) OVER w AS added
	FROM e WINDOW w AS (PARTITION BY kind, entity_uid ORDER BY is_counted DESC, %s ROWS UNBOUNDED PRECEDING)
), g AS (
	SELECT *, CASE WHEN n = 1 THEN score ELSE least(added, max_added) - least(added - share, max_added) END AS points FROM f
)
SELECT kind, entity_uid, arg_max(entity_name, last_match_at) AS entity_name,
	arg_max(user_uid, last_match_at), arg_max(user_name, last_match_at) AS entity_user_name,
	CAST(sum(points) AS BIGINT) AS score, min(score_expires_at) FILTER (points > 0) AS score_expires_at,
	max(expires_at) AS expires_at, count(*) AS contribution_count,
	list(struct_pack(uid := uid, points := CAST(points AS BIGINT)) ORDER BY points DESC, %s)[:%d]
FROM g GROUP BY kind, entity_uid HAVING %s`,
		b.p(ruleUIDs), b.p(behaviors), riskv1.EntityRisk_SESSION, riskv1.EntityRisk_SESSION, expiresAtExpr,
		decayIntervalExpr, b.p(now), decayIntervalExpr, expiresAtExpr, b.p(now),
		stateExpr(b, now), riskv1.Detection_Status_ACTIVE, strings.Join(conds, " AND "),
		contributionOrder, scoring.behaviorPercent, maxBehaviorPoints, riskutils.MaxScore, contributionOrder,
		contributionOrder, maxEntityContributions, having), nil
}

func toEntityContributions(arg any) []*entityContribution {
	items, _ := arg.([]any)

	ret := make([]*entityContribution, 0, len(items))
	for _, item := range items {
		vals, _ := item.(map[string]any)
		uid, _ := vals["uid"].(string)
		points, _ := vals["points"].(int64)
		ret = append(ret, &entityContribution{
			uid:    uid,
			points: uint32(points),
		})
	}

	return ret
}

func scanEntityRow(row rowScanner) (*entityRow, error) {
	ret := &entityRow{}
	var name, userUID, userName sql.NullString
	var contributions any

	if err := row.Scan(&ret.kind, &ret.uid, &name, &userUID, &userName, &ret.score, &ret.scoreExpiresAt,
		&ret.expiresAt, &ret.contributionCount, &contributions); err != nil {
		return nil, err
	}

	ret.name, ret.userUID, ret.userName = name.String, userUID.String, userName.String
	ret.contributions = toEntityContributions(contributions)

	return ret, nil
}

type entityRiskReq struct {
	scoring  *entityScoring
	conds    []string
	args     []any
	ruleRef  *metav1.ObjectReference
	minScore uint32
	query    string
	orderBy  *vriskv1.ListEntityRiskOptions_OrderBy
	limit    uint64
	offset   uint64
}

func getEntityRiskOrderBy(orderBy *vriskv1.ListEntityRiskOptions_OrderBy) (string, error) {
	var expr string
	switch orderBy.GetType() {
	case vriskv1.ListEntityRiskOptions_OrderBy_TYPE_UNSET:
		return "score DESC, kind, entity_uid", nil
	case vriskv1.ListEntityRiskOptions_OrderBy_SCORE:
		expr = "score"
	case vriskv1.ListEntityRiskOptions_OrderBy_SCORE_EXPIRES_AT:
		expr = "COALESCE(score_expires_at, 'infinity')"
	case vriskv1.ListEntityRiskOptions_OrderBy_CONTRIBUTION_COUNT:
		expr = "contribution_count"
	default:
		return "", grpcutils.InvalidArg("Invalid orderBy type: %d", orderBy.GetType())
	}

	return fmt.Sprintf("%s %s, score DESC, kind, entity_uid", expr, getOrderMode(orderBy.GetMode())), nil
}

func (s *Server) queryEntityRisks(ctx context.Context, q queryer, req *entityRiskReq,
	now time.Time) ([]*riskv1.EntityRisk, uint32, error) {
	b := &builder{args: req.args}
	query, err := getEntityRiskQuery(b, req.scoring, req.conds, req.ruleRef, now)
	if err != nil {
		return nil, 0, err
	}

	where := fmt.Sprintf("score >= %s", b.p(req.minScore))
	if cond, err := queryCond(b, req.query, "entity_uid", "entity_name", "entity_user_name"); err != nil {
		return nil, 0, err
	} else if cond != "" {
		where = fmt.Sprintf("%s AND %s", where, cond)
	}

	orderBy, err := getEntityRiskOrderBy(req.orderBy)
	if err != nil {
		return nil, 0, err
	}

	var total uint32
	if err := queryRows(ctx, q, fmt.Sprintf(`SELECT COUNT(*) FROM (%s) WHERE %s`, query, where), b.args,
		func(row rowScanner) error {
			return row.Scan(&total)
		}); err != nil {
		return nil, 0, grpcutils.InternalWithErr(err)
	}

	var rows []*entityRow
	if err := queryRows(ctx, q, fmt.Sprintf(`SELECT * REPLACE (NULLIF(score_expires_at, 'infinity') AS score_expires_at,
	NULLIF(expires_at, 'infinity') AS expires_at) FROM (%s) WHERE %s
ORDER BY %s LIMIT %d OFFSET %d`, query, where, orderBy, req.limit, req.offset),
		b.args, func(row rowScanner) error {
			item, err := scanEntityRow(row)
			if err != nil {
				return err
			}
			rows = append(rows, item)
			return nil
		}); err != nil {
		return nil, 0, grpcutils.InternalWithErr(err)
	}

	ret, err := s.getEntityRisksProto(ctx, q, req.scoring, rows, now)
	if err != nil {
		return nil, 0, grpcutils.InternalWithErr(err)
	}

	return ret, total, nil
}

func (s *Server) getEntityRisksProto(ctx context.Context, q queryer, scoring *entityScoring,
	rows []*entityRow, now time.Time) ([]*riskv1.EntityRisk, error) {
	ret := make([]*riskv1.EntityRisk, 0, len(rows))

	var uids []string
	for _, row := range rows {
		for _, contribution := range row.contributions {
			uids = append(uids, contribution.uid)
		}
	}

	byUID := make(map[string]*detection)
	if len(uids) > 0 {
		detections, err := listDetections(ctx, q, `uid IN (SELECT unnest(?))`, []any{uids})
		if err != nil {
			return nil, err
		}
		for _, det := range detections {
			byUID[det.item.Metadata.Uid] = det
		}
	}

	for _, row := range rows {
		item := row.toProto()
		for _, contribution := range row.contributions {
			det, ok := byUID[contribution.uid]
			if !ok {
				continue
			}
			status := det.getProto(now).Status
			item.Contributions = append(item.Contributions, &riskv1.EntityRisk_Contribution{
				DetectionRef:     getRiskRef(uriskv1.KindDetection, contribution.uid, det.item.Metadata.Name),
				DetectionRuleRef: status.DetectionRuleRef,
				Mode:             status.Mode,
				Behavior:         scoring.behaviors[status.DetectionRuleRef.GetUid()],
				Score:            status.Score,
				Points:           contribution.points,
				Level:            status.Level,
				ScoreExpiresAt:   status.ScoreExpiresAt,
				ExpiresAt:        status.ExpiresAt,
			})
		}
		ret = append(ret, item)
	}

	return ret, nil
}

func (s *Server) getEntityRisk(ctx context.Context,
	req *riskv1.GetEntityRiskRequest, now time.Time) (*riskv1.EntityRisk, error) {
	userRef, sessRef, err := s.resolveEntity(ctx, req.EntityRef)
	if err != nil {
		return nil, err
	}

	scoring, err := s.getEntityScoring(ctx)
	if err != nil {
		return nil, err
	}

	kind, col, entityRef := riskv1.EntityRisk_USER, "user_uid", userRef
	if sessRef != nil {
		kind, col, entityRef = riskv1.EntityRisk_SESSION, "session_uid", sessRef
	}

	b := &builder{}
	cond := fmt.Sprintf("entity_kind = %s AND %s = %s", b.p(int32(kind)), col, b.p(entityRef.Uid))

	items, _, err := s.queryEntityRisks(ctx, s.db, &entityRiskReq{
		scoring: scoring,
		conds:   []string{cond},
		args:    b.args,
		limit:   1,
	}, now)
	if err != nil {
		return nil, err
	}

	if len(items) == 0 {
		return &riskv1.EntityRisk{
			EntityRef: entityRef,
			UserRef:   userRef,
		}, nil
	}

	items[0].EntityRef = entityRef
	items[0].UserRef = userRef

	return items[0], nil
}

func getMinScore(level corev1.RiskState_Level) uint32 {
	if level == corev1.RiskState_LEVEL_UNSET {
		return 0
	}

	return 1 + riskutils.ScoreStep*(uint32(level)-1)
}

func (s *Server) listEntityRisk(ctx context.Context,
	req *riskv1.ListEntityRiskOptions, now time.Time) (*riskv1.EntityRiskList, error) {
	return s.doListEntityRisk(ctx, &vriskv1.ListEntityRiskOptions{
		Common: &vmetav1.CommonListOptions{
			Page:         req.Common.GetPage(),
			ItemsPerPage: req.Common.GetItemsPerPage(),
		},
	}, now)
}

func (s *Server) doListEntityRisk(ctx context.Context,
	req *vriskv1.ListEntityRiskOptions, now time.Time) (*riskv1.EntityRiskList, error) {
	if _, ok := riskv1.EntityRisk_Kind_name[int32(req.Kind)]; !ok {
		return nil, grpcutils.InvalidArg("Invalid kind: %d", req.Kind)
	}
	if _, ok := corev1.RiskState_Level_name[int32(req.MinLevel)]; !ok {
		return nil, grpcutils.InvalidArg("Invalid minLevel: %d", req.MinLevel)
	}

	b := &builder{}
	conds := []string{"true"}
	if req.Kind != riskv1.EntityRisk_KIND_UNSET {
		conds = append(conds, fmt.Sprintf("entity_kind = %s", b.p(int32(req.Kind))))
	}
	if req.UserRef != nil {
		cond, err := refCond(b, "user_uid", "user_name", req.UserRef, ucorev1.KindUser)
		if err != nil {
			return nil, err
		}
		conds = append(conds, cond)
	}

	scoring, err := s.getEntityScoring(ctx)
	if err != nil {
		return nil, err
	}

	page, itemsPerPage := getPage(req.Common)
	ret := &riskv1.EntityRiskList{
		ApiVersion: uriskv1.APIVersion,
		Kind:       "EntityRiskList",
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

	ret.Items, ret.ListResponseMeta.TotalCount, err = s.queryEntityRisks(ctx, tx, &entityRiskReq{
		scoring:  scoring,
		conds:    conds,
		args:     b.args,
		ruleRef:  req.DetectionRuleRef,
		minScore: getMinScore(req.MinLevel),
		query:    req.Common.GetQuery(),
		orderBy:  req.OrderBy,
		limit:    uint64(itemsPerPage),
		offset:   uint64(page) * uint64(itemsPerPage),
	}, now)
	if err != nil {
		return nil, err
	}

	ret.ListResponseMeta.HasMore = uint64(ret.ListResponseMeta.TotalCount) > (uint64(page)+1)*uint64(itemsPerPage)

	return ret, nil
}
