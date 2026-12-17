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
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *Server) resolveEntity(ctx context.Context, ref *metav1.ObjectReference) (*entityRisk, error) {
	if err := riskutils.ValidateEntityRef(ref); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	ret := &entityRisk{
		entityKey: entityKey{
			kind: riskutils.GetEntityKind(ref),
		},
	}

	opts := &rmetav1.GetOptions{Uid: ref.Uid}
	if ref.Uid == "" {
		opts.Name = ref.Name
	}

	if ret.kind == riskv1.EntityRisk_USER {
		usr, err := s.octeliumC.CoreC().GetUser(ctx, opts)
		if err != nil {
			return nil, getEntityErr(ref, err)
		}
		ret.uid, ret.name = usr.Metadata.Uid, usr.Metadata.Name
		ret.userUID, ret.userName = ret.uid, ret.name
	} else {
		sess, err := s.octeliumC.CoreC().GetSession(ctx, opts)
		if err != nil {
			return nil, getEntityErr(ref, err)
		}
		ret.uid, ret.name = sess.Metadata.Uid, sess.Metadata.Name
		ret.userUID, ret.userName = sess.GetStatus().GetUserRef().GetUid(), sess.GetStatus().GetUserRef().GetName()
	}

	if ref.Name != "" && ref.Name != ret.name {
		return nil, grpcutils.InvalidArg("The uid and the name of the %s do not match", ref.Kind)
	}

	return ret, nil
}

func getEntityErr(ref *metav1.ObjectReference, err error) error {
	switch {
	case grpcerr.IsNotFound(err):
		return grpcutils.NotFound("The %s does not exist", ref.Kind)
	case grpcerr.IsInvalidArg(err):
		return grpcutils.InvalidArg("Invalid %s reference", ref.Kind)
	default:
		return grpcutils.InternalWithErr(err)
	}
}

func (s *Server) getEntityRisk(ctx context.Context,
	req *riskv1.GetEntityRiskRequest, now time.Time) (*riskv1.EntityRisk, error) {
	entity, err := s.resolveEntity(ctx, req.EntityRef)
	if err != nil {
		return nil, err
	}

	return s.doGetEntityRisk(ctx, s.db, entity, now)
}

func (s *Server) doGetEntityRisk(ctx context.Context, q queryer,
	entity *entityRisk, now time.Time) (*riskv1.EntityRisk, error) {
	items, err := listEntityRisks(ctx, q, `kind = $1 AND uid = $2`, []any{int32(entity.kind), entity.uid})
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if len(items) > 0 && !items[0].expiresAt.After(now) {
		items, err = getNextEntityRisks(ctx, q, items[0], now)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
	}

	if len(items) == 0 {
		return &riskv1.EntityRisk{
			EntityRef: entity.entityRef(),
			UserRef:   entity.userRef(),
		}, nil
	}

	ret, err := getEntityRisksProto(ctx, q, items, now)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret[0], nil
}

func getNextEntityRisks(ctx context.Context, q queryer, cur *entityRisk, now time.Time) ([]*entityRisk, error) {
	contributions, err := getRiskContributions(ctx, q, now)
	if err != nil {
		return nil, err
	}

	overrides, err := getRiskOverrides(ctx, q, now)
	if err != nil {
		return nil, err
	}

	item, ok := computeEntityRisks(contributions, overrides)[cur.entityKey]
	if !ok {
		return nil, nil
	}
	item.updatedAt = cur.expiresAt

	return []*entityRisk{item}, nil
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
	conds := []string{
		fmt.Sprintf("expires_at > %s", b.p(now)),
		fmt.Sprintf("level >= %s", b.p(int32(req.MinLevel))),
	}
	if req.Kind != riskv1.EntityRisk_KIND_UNSET {
		conds = append(conds, fmt.Sprintf("kind = %s", b.p(int32(req.Kind))))
	}
	if req.UserRef != nil {
		cond, err := refCond(b, "user_uid", "user_name", req.UserRef, ucorev1.KindUser)
		if err != nil {
			return nil, err
		}
		conds = append(conds, cond)
	}
	where := strings.Join(conds, " AND ")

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

	if err := tx.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM entity_risk WHERE %s`, where), b.args...).
		Scan(&ret.ListResponseMeta.TotalCount); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	items, err := listEntityRisks(ctx, tx, fmt.Sprintf(
		`%s ORDER BY level DESC, updated_at DESC, kind, uid LIMIT %d OFFSET %d`,
		where, itemsPerPage, uint64(page)*uint64(itemsPerPage)), b.args)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret.Items, err = getEntityRisksProto(ctx, tx, items, now)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret.ListResponseMeta.HasMore = uint64(ret.ListResponseMeta.TotalCount) > (uint64(page)+1)*uint64(itemsPerPage)

	return ret, nil
}

func (s *Server) updateRiskOverride(ctx context.Context, entity *entityRisk,
	fn func(tx *sql.Tx) error, now time.Time) (*riskv1.EntityRisk, error) {
	var ret *riskv1.EntityRisk
	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := fn(tx); err != nil {
			return err
		}

		if err := s.refreshEntityRisks(ctx, tx, now); err != nil {
			return err
		}

		var err error
		ret, err = s.doGetEntityRisk(ctx, tx, entity, now)
		return err
	}); err != nil {
		if _, ok := status.FromError(err); ok {
			return nil, err
		}
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

func getOverrideVersion(ctx context.Context, tx *sql.Tx, entity *entityRisk, now time.Time) (string, error) {
	var ret string
	err := tx.QueryRowContext(ctx,
		`SELECT resource_version FROM risk_override WHERE kind = ? AND uid = ? AND expires_at > ?`,
		int32(entity.kind), entity.uid, now).Scan(&ret)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	return ret, err
}

func errOverrideChanged(entity *entityRisk) error {
	return status.Errorf(codes.FailedPrecondition,
		"The risk Override of the %s %s has changed. Please try again", entity.entityRef().Kind, entity.name)
}

func (s *Server) setRiskOverride(ctx context.Context,
	req *riskv1.SetRiskOverrideRequest, now time.Time) (*riskv1.EntityRisk, error) {
	if err := riskutils.ValidateSetRiskOverride(req); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	entity, err := s.resolveEntity(ctx, req.EntityRef)
	if err != nil {
		return nil, err
	}

	actor, err := riskutils.GetActorUserRef(ctx, s.octeliumC.CoreC())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return s.updateRiskOverride(ctx, entity, func(tx *sql.Tx) error {
		version, err := getOverrideVersion(ctx, tx, entity, now)
		if err != nil {
			return err
		}
		if req.ResourceVersion != version {
			return errOverrideChanged(entity)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO risk_override
	(kind, uid, name, user_uid, user_name, level, reason, actor_uid, actor_name, created_at, expires_at, resource_version)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (kind, uid) DO UPDATE SET level = excluded.level, reason = excluded.reason,
	actor_uid = excluded.actor_uid, actor_name = excluded.actor_name,
	created_at = excluded.created_at, expires_at = excluded.expires_at, resource_version = excluded.resource_version`,
			int32(entity.kind), entity.uid, entity.name, nullStr(entity.userUID), nullStr(entity.userName),
			int32(req.Level), req.Reason, nullStr(actor.GetUid()), nullStr(actor.GetName()),
			now, now.Add(riskutils.GetOverrideDuration(req)), vutils.UUIDv7())
		return err
	}, now)
}

func (s *Server) clearRiskOverride(ctx context.Context,
	req *riskv1.ClearRiskOverrideRequest, now time.Time) (*riskv1.EntityRisk, error) {
	if err := riskutils.ValidateClearRiskOverride(req); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	entity, err := s.resolveEntity(ctx, req.EntityRef)
	if err != nil {
		return nil, err
	}

	return s.updateRiskOverride(ctx, entity, func(tx *sql.Tx) error {
		version, err := getOverrideVersion(ctx, tx, entity, now)
		if err != nil {
			return err
		}
		if version != "" && req.ResourceVersion != version {
			return errOverrideChanged(entity)
		}

		_, err = tx.ExecContext(ctx,
			`DELETE FROM risk_override WHERE kind = ? AND uid = ?`, int32(entity.kind), entity.uid)
		return err
	}, now)
}
