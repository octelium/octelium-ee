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
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
)

const (
	maxEntityContributions = 20
	entityRiskSaveBatch    = 200
)

type entityKey struct {
	kind riskv1.EntityRisk_Kind
	uid  string
}

type entityRisk struct {
	entityKey
	name          string
	userUID       string
	userName      string
	level         corev1.RiskState_Level
	computedLevel corev1.RiskState_Level
	expiresAt     time.Time
	updatedAt     time.Time
}

func (e *entityRisk) entityRef() *metav1.ObjectReference {
	return getEntityRef(e.kind, e.uid, e.name)
}

func (e *entityRisk) userRef() *metav1.ObjectReference {
	if e.kind == riskv1.EntityRisk_USER {
		return e.entityRef()
	}

	return getEntityRef(riskv1.EntityRisk_USER, e.userUID, e.userName)
}

type riskOverride struct {
	entityKey
	name      string
	userUID   string
	userName  string
	level     corev1.RiskState_Level
	reason    string
	actorUID  string
	actorName string
	createdAt time.Time
	expiresAt time.Time
	version   string
}

type riskContribution struct {
	entityKey
	name      string
	userUID   string
	userName  string
	level     corev1.RiskState_Level
	isAfter   bool
	expiresAt time.Time
}

func getContributionCond(b *builder, now time.Time) string {
	return fmt.Sprintf(`d.risk_expires_at > %s AND NOT d.is_partial AND NOT d.is_retracted AND d.review_state NOT IN (%d, %d)
	AND d.rule_uid IN (SELECT uid FROM rule_state)`, b.p(now),
		riskv1.Detection_Status_Review_BENIGN_POSITIVE, riskv1.Detection_Status_Review_FALSE_POSITIVE)
}

func getRiskContributions(ctx context.Context, q queryer, now time.Time) ([]*riskContribution, error) {
	b := &builder{}
	query := fmt.Sprintf(`
SELECT d.risk_kind, d.risk_uid, d.severity, COALESCE(d.created_at > o.created_at, false) AS is_after,
	MAX(d.risk_name), MAX(d.user_uid), MAX(d.user_name), MAX(d.risk_expires_at)
FROM detection d LEFT JOIN risk_override o
	ON o.kind = d.risk_kind AND o.uid = d.risk_uid AND o.expires_at > %s
WHERE %s GROUP BY 1, 2, 3, 4`, b.p(now), getContributionCond(b, now))

	var ret []*riskContribution
	err := queryRows(ctx, q, query, b.args, func(row rowScanner) error {
		item := &riskContribution{}
		var name, userUID, userName sql.NullString
		var severity int32
		if err := row.Scan(&item.kind, &item.uid, &severity, &item.isAfter,
			&name, &userUID, &userName, &item.expiresAt); err != nil {
			return err
		}
		item.name, item.userUID, item.userName = name.String, userUID.String, userName.String
		item.level = riskutils.ToRiskLevel(riskv1.Severity(severity))
		ret = append(ret, item)
		return nil
	})

	return ret, err
}

func getRiskOverrides(ctx context.Context, q queryer, now time.Time) ([]*riskOverride, error) {
	var ret []*riskOverride
	err := queryRows(ctx, q, `
SELECT kind, uid, name, user_uid, user_name, level, reason, actor_uid, actor_name, created_at, expires_at, resource_version
FROM risk_override WHERE expires_at > $1`, []any{now}, func(row rowScanner) error {
		item := &riskOverride{}
		var name, userUID, userName, actorUID, actorName, version sql.NullString
		if err := row.Scan(&item.kind, &item.uid, &name, &userUID, &userName, &item.level, &item.reason,
			&actorUID, &actorName, &item.createdAt, &item.expiresAt, &version); err != nil {
			return err
		}
		item.name, item.userUID, item.userName = name.String, userUID.String, userName.String
		item.actorUID, item.actorName = actorUID.String, actorName.String
		item.version = version.String
		ret = append(ret, item)
		return nil
	})

	return ret, err
}

func computeEntityRisks(contributions []*riskContribution, overrides []*riskOverride) map[entityKey]*entityRisk {
	ret := make(map[entityKey]*entityRisk)
	overrideMap := make(map[entityKey]*riskOverride)

	for _, o := range overrides {
		overrideMap[o.entityKey] = o
		ret[o.entityKey] = &entityRisk{
			entityKey: o.entityKey,
			name:      o.name,
			userUID:   o.userUID,
			userName:  o.userName,
			level:     o.level,
		}
	}

	for _, c := range contributions {
		item, ok := ret[c.entityKey]
		if !ok {
			item = &entityRisk{
				entityKey: c.entityKey,
				name:      c.name,
				userUID:   c.userUID,
				userName:  c.userName,
			}
			ret[c.entityKey] = item
		}

		item.computedLevel = max(item.computedLevel, c.level)
		if overrideMap[c.entityKey] == nil || c.isAfter {
			item.level = max(item.level, c.level)
		}
	}

	for _, o := range overrides {
		if item := ret[o.entityKey]; item.level == o.level {
			item.expiresAt = o.expiresAt
		}
	}

	for _, c := range contributions {
		item, o := ret[c.entityKey], overrideMap[c.entityKey]
		isActive := o == nil || c.isAfter || o.level == item.level
		if isActive && c.level == item.level && c.expiresAt.After(item.expiresAt) {
			item.expiresAt = c.expiresAt
		}
	}

	for _, o := range overrides {
		if item := ret[o.entityKey]; item.computedLevel > item.level && item.expiresAt.After(o.expiresAt) {
			item.expiresAt = o.expiresAt
		}
	}

	return ret
}

const entityRiskCols = `kind, uid, name, user_uid, user_name, level, computed_level, expires_at, updated_at`

func listEntityRisks(ctx context.Context, q queryer, cond string, args []any) ([]*entityRisk, error) {
	var ret []*entityRisk
	err := queryRows(ctx, q, fmt.Sprintf(`SELECT %s FROM entity_risk WHERE %s`, entityRiskCols, cond), args,
		func(row rowScanner) error {
			item := &entityRisk{}
			var name, userUID, userName sql.NullString
			if err := row.Scan(&item.kind, &item.uid, &name, &userUID, &userName,
				&item.level, &item.computedLevel, &item.expiresAt, &item.updatedAt); err != nil {
				return err
			}
			item.name, item.userUID, item.userName = name.String, userUID.String, userName.String
			ret = append(ret, item)
			return nil
		})

	return ret, err
}

func (s *Server) refreshEntityRisks(ctx context.Context, tx *sql.Tx, now time.Time) error {
	contributions, err := getRiskContributions(ctx, tx, now)
	if err != nil {
		return err
	}

	overrides, err := getRiskOverrides(ctx, tx, now)
	if err != nil {
		return err
	}

	current, err := listEntityRisks(ctx, tx, "true", nil)
	if err != nil {
		return err
	}

	desired := computeEntityRisks(contributions, overrides)
	stale := make(map[riskv1.EntityRisk_Kind][]any)

	for _, cur := range current {
		item, ok := desired[cur.entityKey]
		if !ok {
			stale[cur.kind] = append(stale[cur.kind], cur.uid)
			continue
		}

		item.updatedAt = now
		if cur.level == item.level {
			item.updatedAt = cur.updatedAt
		}
		if cur.level == item.level && cur.computedLevel == item.computedLevel && cur.expiresAt.Equal(item.expiresAt) {
			delete(desired, cur.entityKey)
		}
	}

	for kind, uids := range stale {
		for batch := range slices.Chunk(uids, entityRiskSaveBatch) {
			b := &builder{}
			query := fmt.Sprintf(`DELETE FROM entity_risk WHERE kind = %s AND %s`, b.p(int32(kind)), b.in("uid", batch))
			if _, err := tx.ExecContext(ctx, query, b.args...); err != nil {
				return err
			}
		}
	}

	for batch := range slices.Chunk(slices.Collect(maps.Values(desired)), entityRiskSaveBatch) {
		var args []any
		rows := make([]string, 0, len(batch))
		for _, item := range batch {
			if item.updatedAt.IsZero() {
				item.updatedAt = now
			}

			vals := []any{
				int32(item.kind), item.uid, nullStr(item.name), nullStr(item.userUID), nullStr(item.userName),
				int32(item.level), int32(item.computedLevel), item.expiresAt.UTC(), item.updatedAt.UTC(),
			}
			rows = append(rows, fmt.Sprintf("(%s)", placeholders(len(vals))))
			args = append(args, vals...)
		}

		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`
INSERT INTO entity_risk (%s) VALUES %s
ON CONFLICT (kind, uid) DO UPDATE SET level = excluded.level, computed_level = excluded.computed_level,
	expires_at = excluded.expires_at, updated_at = excluded.updated_at`,
			entityRiskCols, strings.Join(rows, ", ")), args...); err != nil {
			return err
		}
	}

	return nil
}

func getEntityRisksProto(ctx context.Context, q queryer, items []*entityRisk, now time.Time) ([]*riskv1.EntityRisk, error) {
	ret := make([]*riskv1.EntityRisk, 0, len(items))
	if len(items) == 0 {
		return ret, nil
	}

	byKey := make(map[entityKey]*riskv1.EntityRisk)
	for _, item := range items {
		ent := &riskv1.EntityRisk{
			EntityRef:     item.entityRef(),
			UserRef:       item.userRef(),
			Level:         item.level,
			ComputedLevel: item.computedLevel,
			ExpiresAt:     pbutils.Timestamp(item.expiresAt),
			UpdatedAt:     pbutils.Timestamp(item.updatedAt),
		}
		byKey[item.entityKey] = ent
		ret = append(ret, ent)
	}

	overrides, err := getRiskOverrides(ctx, q, now)
	if err != nil {
		return nil, err
	}
	for _, o := range overrides {
		if ent, ok := byKey[o.entityKey]; ok {
			ent.Override = &riskv1.EntityRisk_Override{
				Level:           o.level,
				Reason:          o.reason,
				UserRef:         getRef(ucorev1.KindUser, o.actorUID, o.actorName),
				CreatedAt:       pbutils.Timestamp(o.createdAt),
				ExpiresAt:       pbutils.Timestamp(o.expiresAt),
				ResourceVersion: o.version,
			}
		}
	}

	b := &builder{}
	cond := getContributionCond(b, now)
	uids := make([]any, 0, len(items))
	for _, item := range items {
		uids = append(uids, item.uid)
	}

	query := fmt.Sprintf(`
SELECT d.risk_kind, d.risk_uid, d.uid, d.name, d.rule_uid, d.rule_name, d.severity, d.risk_expires_at
FROM detection d WHERE %s AND %s
QUALIFY row_number() OVER (PARTITION BY d.risk_kind, d.risk_uid ORDER BY d.severity DESC, d.risk_expires_at DESC, d.uid) <= %d
ORDER BY d.severity DESC, d.risk_expires_at DESC, d.uid`, cond, b.in("d.risk_uid", uids), maxEntityContributions)

	if err := queryRows(ctx, q, query, b.args, func(row rowScanner) error {
		var key entityKey
		var uid, name, ruleUID, ruleName string
		var severity int32
		var expiresAt time.Time
		if err := row.Scan(&key.kind, &key.uid, &uid, &name, &ruleUID, &ruleName, &severity, &expiresAt); err != nil {
			return err
		}
		if ent, ok := byKey[key]; ok {
			ent.Contributions = append(ent.Contributions, &riskv1.EntityRisk_Contribution{
				DetectionRef:     getRiskRef(uriskv1.KindDetection, uid, name),
				DetectionRuleRef: getRiskRef(uriskv1.KindDetectionRule, ruleUID, ruleName),
				Level:            riskutils.ToRiskLevel(riskv1.Severity(severity)),
				ExpiresAt:        pbutils.Timestamp(expiresAt),
			})
		}
		return nil
	}); err != nil {
		return nil, err
	}

	return ret, nil
}
