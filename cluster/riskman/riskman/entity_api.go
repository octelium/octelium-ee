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
	"fmt"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/grpcerr"
)

func checkEntityRef(ref *metav1.ObjectReference) error {
	if ref == nil || (ref.Uid == "" && ref.Name == "") {
		return grpcutils.InvalidArg("Either the uid or the name of the entity must be set")
	}

	switch ref.Kind {
	case ucorev1.KindUser, ucorev1.KindSession:
		return nil
	default:
		return grpcutils.InvalidArg("The entity kind must be either User or Session")
	}
}

func matchesRef(ref, arg *metav1.ObjectReference) bool {
	if ref == nil || arg == nil || (arg.Kind != "" && ref.Kind != arg.Kind) {
		return false
	}

	if arg.Uid != "" {
		return ref.Uid == arg.Uid
	}

	return arg.Name != "" && ref.Name == arg.Name
}

func (s *Server) getEntityRisk(ctx context.Context, ref *metav1.ObjectReference) (*riskv1.EntityRisk, error) {
	if err := checkEntityRef(ref); err != nil {
		return nil, err
	}

	items, err := s.getEntityRisks(ctx, time.Now().UTC())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	for _, item := range items {
		if matchesRef(item.EntityRef, ref) {
			return item, nil
		}
	}

	return nil, grpcutils.NotFound("The entity has no risk")
}

func (s *Server) listEntityRisk(ctx context.Context, req *riskv1.ListEntityRiskOptions) (*riskv1.EntityRiskList, error) {
	items, err := s.getEntityRisks(ctx, time.Now().UTC())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	var filtered []*riskv1.EntityRisk
	for _, item := range items {
		switch {
		case req.EntityKind == riskv1.ListEntityRiskOptions_USER && item.EntityRef.Kind != ucorev1.KindUser,
			req.EntityKind == riskv1.ListEntityRiskOptions_SESSION && item.EntityRef.Kind != ucorev1.KindSession,
			item.Level < req.MinLevel,
			req.UserRef != nil && !matchesRef(item.EntityRef, req.UserRef) && !matchesRef(item.UserRef, req.UserRef):
			continue
		}
		filtered = append(filtered, item)
	}

	page, itemsPerPage := getPage(req.Common)
	ret := &riskv1.EntityRiskList{
		ApiVersion: uriskv1.APIVersion,
		Kind:       "EntityRiskList",
		ListResponseMeta: &metav1.ListResponseMeta{
			Page:         page,
			ItemsPerPage: itemsPerPage,
			TotalCount:   uint32(len(filtered)),
		},
	}

	start := min(uint64(page)*uint64(itemsPerPage), uint64(len(filtered)))
	end := min(start+uint64(itemsPerPage), uint64(len(filtered)))
	ret.Items = filtered[start:end]
	ret.ListResponseMeta.HasMore = end < uint64(len(filtered))

	return ret, nil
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

func (s *Server) resolveEntity(ctx context.Context, ref *metav1.ObjectReference) (*riskOverride, error) {
	opts := &rmetav1.GetOptions{Uid: ref.Uid, Name: ref.Name}

	if ref.Kind == ucorev1.KindUser {
		usr, err := s.octeliumC.CoreC().GetUser(ctx, opts)
		if err != nil {
			return nil, err
		}
		return &riskOverride{
			kind: ucorev1.KindUser,
			uid:  usr.Metadata.Uid,
			name: usr.Metadata.Name,
		}, nil
	}

	sess, err := s.octeliumC.CoreC().GetSession(ctx, opts)
	if err != nil {
		return nil, err
	}

	return &riskOverride{
		kind:     ucorev1.KindSession,
		uid:      sess.Metadata.Uid,
		name:     sess.Metadata.Name,
		userUID:  sess.Status.GetUserRef().GetUid(),
		userName: sess.Status.GetUserRef().GetName(),
	}, nil
}

func (s *Server) setEntityRisk(ctx context.Context, req *riskv1.SetEntityRiskRequest, now time.Time) (*riskv1.EntityRisk, error) {
	if err := checkEntityRef(req.EntityRef); err != nil {
		return nil, err
	}
	if err := riskutils.ValidateSetEntityRisk(req); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	o, err := s.resolveEntity(ctx, req.EntityRef)
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return nil, grpcutils.NotFound("The %s does not exist", req.EntityRef.Kind)
		}
		return nil, grpcutils.InternalWithErr(err)
	}

	if _, err := s.db.ExecContext(ctx, `
INSERT INTO risk_override (kind, uid, name, user_uid, user_name, level, reason, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (kind, uid) DO UPDATE SET level = excluded.level, reason = excluded.reason,
	created_at = excluded.created_at, expires_at = excluded.expires_at`,
		o.kind, o.uid, o.name, o.userUID, o.userName, int32(req.Level), req.Reason,
		now, now.Add(riskutils.GetOverrideDuration(req))); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return s.getEntityRisk(ctx, getRef(o.kind, o.uid, o.name))
}

func (s *Server) clearEntityRisk(ctx context.Context, req *riskv1.ClearEntityRiskRequest) (*riskv1.EntityRisk, error) {
	if err := checkEntityRef(req.EntityRef); err != nil {
		return nil, err
	}

	b := &builder{}
	cond, err := refCond(b, "uid", "name", req.EntityRef)
	if err != nil {
		return nil, err
	}

	if _, err := s.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM risk_override WHERE kind = %s AND %s`, b.p(req.EntityRef.Kind), cond),
		b.args...); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret, err := s.getEntityRisk(ctx, req.EntityRef)
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return &riskv1.EntityRisk{EntityRef: req.EntityRef}, nil
		}
		return nil, err
	}

	return ret, nil
}

func (s *Server) dismissSignal(ctx context.Context, req *riskv1.DismissSignalRequest, now time.Time) (*riskv1.Signal, error) {
	if req.SignalRef == nil {
		return nil, grpcutils.InvalidArg("The signalRef must be set")
	}
	if len(req.Reason) > riskutils.MaxReason {
		return nil, grpcutils.InvalidArg("The reason must not exceed %d characters", riskutils.MaxReason)
	}

	b := &builder{}
	cond, err := refCond(b, "uid", "name", req.SignalRef)
	if err != nil {
		return nil, err
	}

	res, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE signal SET dismissed_at = COALESCE(dismissed_at, %s), dismiss_reason = %s WHERE %s`,
		b.p(now), b.p(req.Reason), cond), b.args...)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, grpcutils.NotFound("Signal not found")
	}

	return s.getSignal(ctx, &metav1.GetOptions{Uid: req.SignalRef.Uid, Name: req.SignalRef.Name})
}
