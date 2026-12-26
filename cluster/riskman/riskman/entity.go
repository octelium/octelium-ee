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
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
)

const maxEntityContributions = 20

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
	contributions     []string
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

func getEntityRiskQuery(b *builder, conds []string, ruleRef *metav1.ObjectReference, now time.Time) (string, error) {
	having := "true"
	if ruleRef != nil {
		cond, err := refCond(b, "rule_uid", "rule_name", ruleRef, uriskv1.KindDetectionRule)
		if err != nil {
			return "", err
		}
		having = fmt.Sprintf("bool_or(COALESCE(%s, false))", cond)
	}

	return fmt.Sprintf(`WITH c AS (
	SELECT entity_kind AS kind,
		CASE entity_kind WHEN %d THEN session_uid ELSE user_uid END AS entity_uid,
		CASE entity_kind WHEN %d THEN session_name ELSE user_name END AS entity_name,
		user_uid, user_name, rule_uid, rule_name, uid, last_match_at, %s AS expires_at,
		detection_score(base_score, last_match_at, %s, %s) AS score,
		detection_score_expires_at(base_score, last_match_at, %s, %s, %s) AS score_expires_at
	FROM detection
	WHERE entity_kind IS NOT NULL AND %s = %d AND %s
)
SELECT kind, entity_uid, arg_max(entity_name, last_match_at) AS entity_name,
	arg_max(user_uid, last_match_at), arg_max(user_name, last_match_at) AS entity_user_name,
	max(score) AS score, arg_max(score_expires_at, struct_pack(s := score, e := score_expires_at)) AS score_expires_at,
	max(expires_at) AS expires_at, count(*) AS contribution_count,
	arg_min(uid, struct_pack(s := -score, l := -epoch_us(last_match_at), u := uid), %d)
FROM c GROUP BY kind, entity_uid HAVING %s`,
		riskv1.EntityRisk_SESSION, riskv1.EntityRisk_SESSION, expiresAtExpr,
		decayIntervalExpr, b.p(now), decayIntervalExpr, expiresAtExpr, b.p(now),
		stateExpr(b, now), riskv1.Detection_Status_ACTIVE, strings.Join(conds, " AND "), maxEntityContributions, having), nil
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
	ret.contributions = toStrings(contributions)

	return ret, nil
}

type entityRiskReq struct {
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
	query, err := getEntityRiskQuery(b, req.conds, req.ruleRef, now)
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

	ret, err := s.getEntityRisksProto(ctx, q, rows, now)
	if err != nil {
		return nil, 0, grpcutils.InternalWithErr(err)
	}

	return ret, total, nil
}

func (s *Server) getEntityRisksProto(ctx context.Context, q queryer,
	rows []*entityRow, now time.Time) ([]*riskv1.EntityRisk, error) {
	ret := make([]*riskv1.EntityRisk, 0, len(rows))

	var uids []string
	for _, row := range rows {
		uids = append(uids, row.contributions...)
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
		for _, uid := range row.contributions {
			det, ok := byUID[uid]
			if !ok {
				continue
			}
			status := det.getProto(now).Status
			item.Contributions = append(item.Contributions, &riskv1.EntityRisk_Contribution{
				DetectionRef:     getRiskRef(uriskv1.KindDetection, uid, det.item.Metadata.Name),
				DetectionRuleRef: status.DetectionRuleRef,
				Mode:             status.Mode,
				Score:            status.Score,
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

	kind, col, entityRef := riskv1.EntityRisk_USER, "user_uid", userRef
	if sessRef != nil {
		kind, col, entityRef = riskv1.EntityRisk_SESSION, "session_uid", sessRef
	}

	b := &builder{}
	cond := fmt.Sprintf("entity_kind = %s AND %s = %s", b.p(int32(kind)), col, b.p(entityRef.Uid))

	items, _, err := s.queryEntityRisks(ctx, s.db, &entityRiskReq{
		conds: []string{cond},
		args:  b.args,
		limit: 1,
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
		Kind:     req.Kind,
		MinLevel: req.MinLevel,
		UserRef:  req.UserRef,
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
