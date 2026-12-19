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
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
)

const maxEntityContributions = 20

type entityRow struct {
	kind              riskv1.EntityRisk_Kind
	uid               string
	name              string
	userUID           string
	userName          string
	score             uint32
	scoreExpiresAt    time.Time
	expiresAt         time.Time
	contributionCount uint32
	contributions     []string
}

func (e *entityRow) toProto() *riskv1.EntityRisk {
	ret := &riskv1.EntityRisk{
		EntityRef:         getRef(ucorev1.KindUser, e.uid, e.name),
		UserRef:           getRef(ucorev1.KindUser, e.userUID, e.userName),
		Score:             e.score,
		Level:             riskutils.GetScoreLevel(e.score),
		ScoreExpiresAt:    pbutils.Timestamp(e.scoreExpiresAt),
		ExpiresAt:         pbutils.Timestamp(e.expiresAt),
		ContributionCount: e.contributionCount,
	}
	if e.kind == riskv1.EntityRisk_SESSION {
		ret.EntityRef = getRef(ucorev1.KindSession, e.uid, e.name)
	}

	return ret
}

func getEntityRiskQuery(b *builder, conds []string, now time.Time) string {
	return fmt.Sprintf(`WITH c AS (
	SELECT entity_kind AS kind,
		CASE entity_kind WHEN %d THEN session_uid ELSE user_uid END AS entity_uid,
		CASE entity_kind WHEN %d THEN session_name ELSE user_name END AS entity_name,
		user_uid, user_name, uid, last_match_at, expires_at,
		detection_score(base_score, last_match_at, decay_interval_us, %s) AS score,
		detection_score_expires_at(base_score, last_match_at, decay_interval_us, expires_at, %s) AS score_expires_at
	FROM detection
	WHERE entity_kind IS NOT NULL AND %s = %d AND %s
)
SELECT kind, entity_uid, arg_max(entity_name, last_match_at) AS entity_name,
	arg_max(user_uid, last_match_at), arg_max(user_name, last_match_at),
	max(struct_pack(s := score, e := score_expires_at)) AS top, max(expires_at), count(*),
	arg_min(uid, struct_pack(s := -score, l := -epoch_us(last_match_at), u := uid), %d)
FROM c GROUP BY kind, entity_uid`,
		riskv1.EntityRisk_SESSION, riskv1.EntityRisk_SESSION, b.p(now), b.p(now),
		stateExpr(b, now), riskv1.Detection_Status_ACTIVE, strings.Join(conds, " AND "), maxEntityContributions)
}

func scanEntityRow(row rowScanner) (*entityRow, error) {
	ret := &entityRow{}
	var name, userUID, userName sql.NullString
	var top map[string]any
	var contributions any

	if err := row.Scan(&ret.kind, &ret.uid, &name, &userUID, &userName, &top,
		&ret.expiresAt, &ret.contributionCount, &contributions); err != nil {
		return nil, err
	}

	ret.name, ret.userUID, ret.userName = name.String, userUID.String, userName.String
	if score, ok := top["s"].(int64); ok {
		ret.score = uint32(score)
	}
	if scoreExpiresAt, ok := top["e"].(time.Time); ok {
		ret.scoreExpiresAt = scoreExpiresAt
	}
	ret.contributions = toStrings(contributions)

	return ret, nil
}

func (s *Server) queryEntityRisks(ctx context.Context, q queryer, conds []string, args []any,
	minScore uint32, limit, offset uint64, now time.Time) ([]*riskv1.EntityRisk, uint32, error) {
	b := &builder{args: args}
	query := getEntityRiskQuery(b, conds, now)
	where := fmt.Sprintf("top.s >= %s", b.p(minScore))

	var total uint32
	if err := queryRows(ctx, q, fmt.Sprintf(`SELECT COUNT(*) FROM (%s) WHERE %s`, query, where), b.args,
		func(row rowScanner) error {
			return row.Scan(&total)
		}); err != nil {
		return nil, 0, err
	}

	var rows []*entityRow
	if err := queryRows(ctx, q, fmt.Sprintf(`SELECT * FROM (%s) WHERE %s
ORDER BY top.s DESC, kind, entity_uid LIMIT %d OFFSET %d`, query, where, limit, offset),
		b.args, func(row rowScanner) error {
			item, err := scanEntityRow(row)
			if err != nil {
				return err
			}
			rows = append(rows, item)
			return nil
		}); err != nil {
		return nil, 0, err
	}

	ret, err := s.getEntityRisksProto(ctx, q, rows, now)
	if err != nil {
		return nil, 0, err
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

	items, _, err := s.queryEntityRisks(ctx, s.db, []string{cond}, b.args, 0, 1, 0, now)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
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

	ret.Items, ret.ListResponseMeta.TotalCount, err = s.queryEntityRisks(ctx, tx, conds, b.args,
		getMinScore(req.MinLevel), uint64(itemsPerPage), uint64(page)*uint64(itemsPerPage), now)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret.ListResponseMeta.HasMore = uint64(ret.ListResponseMeta.TotalCount) > (uint64(page)+1)*uint64(itemsPerPage)

	return ret, nil
}
