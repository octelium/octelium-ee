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

func findEntityRisk(items []*riskv1.EntityRisk, kind, uid string) *riskv1.EntityRisk {
	for _, item := range items {
		if item.EntityRef.Kind == kind && item.EntityRef.Uid == uid {
			return item
		}
	}

	return nil
}

func (s *Server) getEntityUID(ctx context.Context, ref *metav1.ObjectReference) (string, error) {
	if ref.Uid != "" && ref.Name == "" {
		return ref.Uid, nil
	}

	o, err := s.resolveEntity(ctx, ref)
	if err != nil {
		return "", err
	}

	return o.uid, nil
}

func (s *Server) getEntityRisk(ctx context.Context, ref *metav1.ObjectReference) (*riskv1.EntityRisk, error) {
	if err := checkEntityRef(ref); err != nil {
		return nil, err
	}

	uid, err := s.getEntityUID(ctx, ref)
	if err != nil {
		return nil, err
	}

	items, err := s.getEntityRisks(ctx, time.Now().UTC())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if ret := findEntityRisk(items, ref.Kind, uid); ret != nil {
		return ret, nil
	}

	return nil, grpcutils.NotFound("The entity has no risk")
}

func (s *Server) listEntityRisk(ctx context.Context, req *riskv1.ListEntityRiskOptions) (*riskv1.EntityRiskList, error) {
	if _, ok := riskv1.ListEntityRiskOptions_EntityKind_name[int32(req.EntityKind)]; !ok {
		return nil, grpcutils.InvalidArg("Invalid entityKind: %d", req.EntityKind)
	}

	var userRef *metav1.ObjectReference
	if req.UserRef != nil {
		if req.UserRef.Kind != "" && req.UserRef.Kind != ucorev1.KindUser {
			return nil, grpcutils.InvalidArg("The userRef must refer to a User")
		}
		userRef = &metav1.ObjectReference{Kind: ucorev1.KindUser, Uid: req.UserRef.Uid, Name: req.UserRef.Name}
	}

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
			userRef != nil && !matchesRef(item.EntityRef, userRef) && !matchesRef(item.UserRef, userRef):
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
	opts := &rmetav1.GetOptions{Uid: ref.Uid}
	if ref.Uid == "" {
		opts.Name = ref.Name
	}

	var ret *riskOverride
	if ref.Kind == ucorev1.KindUser {
		usr, err := s.octeliumC.CoreC().GetUser(ctx, opts)
		if err != nil {
			return nil, getEntityErr(ref, err)
		}
		ret = &riskOverride{
			kind: ucorev1.KindUser,
			uid:  usr.Metadata.Uid,
			name: usr.Metadata.Name,
		}
	} else {
		sess, err := s.octeliumC.CoreC().GetSession(ctx, opts)
		if err != nil {
			return nil, getEntityErr(ref, err)
		}
		ret = &riskOverride{
			kind:     ucorev1.KindSession,
			uid:      sess.Metadata.Uid,
			name:     sess.Metadata.Name,
			userUID:  sess.Status.GetUserRef().GetUid(),
			userName: sess.Status.GetUserRef().GetName(),
		}
	}

	if ref.Name != "" && ref.Name != ret.name {
		return nil, grpcutils.InvalidArg("The uid and the name of the %s do not match", ref.Kind)
	}

	return ret, nil
}

func getEntityErr(ref *metav1.ObjectReference, err error) error {
	if grpcerr.IsNotFound(err) {
		return grpcutils.NotFound("The %s does not exist", ref.Kind)
	}

	return grpcutils.InternalWithErr(err)
}

func (s *Server) getEntityRiskAfterWrite(ctx context.Context,
	detections map[string]*riskDetection, kind, uid string, now time.Time) (*riskv1.EntityRisk, error) {
	snap, err := s.getRiskSnapshot(ctx, detections, now)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return findEntityRisk(snap.risks, kind, uid), nil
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
		return nil, err
	}

	detections, err := s.getRiskDetections(ctx)
	if err != nil {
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

	ret, err := s.getEntityRiskAfterWrite(ctx, detections, o.kind, o.uid, now)
	if err != nil {
		return nil, err
	}
	if ret == nil {
		return nil, grpcutils.Internal("Could not find the entity risk")
	}

	return ret, nil
}

func (s *Server) clearEntityRisk(ctx context.Context, req *riskv1.ClearEntityRiskRequest) (*riskv1.EntityRisk, error) {
	if err := checkEntityRef(req.EntityRef); err != nil {
		return nil, err
	}

	uid, err := s.getEntityUID(ctx, req.EntityRef)
	if err != nil {
		return nil, err
	}

	detections, err := s.getRiskDetections(ctx)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM risk_override WHERE kind = ? AND uid = ?`, req.EntityRef.Kind, uid); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret, err := s.getEntityRiskAfterWrite(ctx, detections, req.EntityRef.Kind, uid, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if ret == nil {
		return &riskv1.EntityRisk{EntityRef: req.EntityRef}, nil
	}

	return ret, nil
}

func (s *Server) dismissSignal(ctx context.Context, req *riskv1.DismissSignalRequest, now time.Time) (*riskv1.Signal, error) {
	if req.SignalRef == nil {
		return nil, grpcutils.InvalidArg("The signalRef must be set")
	}
	if err := riskutils.ValidateReason(req.Reason, false); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	b := &builder{}
	cond, err := refCond(b, "uid", "name", req.SignalRef)
	if err != nil {
		return nil, err
	}

	type dismissTarget struct {
		uid           string
		name          string
		dismissedAt   sql.NullTime
		dismissReason sql.NullString
	}

	var items []*dismissTarget
	if err := queryRows(ctx, s.db, `SELECT uid, name, dismissed_at, dismiss_reason FROM signal WHERE `+cond,
		b.args, func(row rowScanner) error {
			item := &dismissTarget{}
			if err := row.Scan(&item.uid, &item.name, &item.dismissedAt, &item.dismissReason); err != nil {
				return err
			}
			items = append(items, item)
			return nil
		}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	switch {
	case len(items) == 0:
		return nil, grpcutils.NotFound("Signal not found")
	case len(items) > 1:
		return nil, grpcutils.InvalidArg("More than one Signal has this name. Use its uid instead")
	case req.SignalRef.Name != "" && req.SignalRef.Name != items[0].name:
		return nil, grpcutils.InvalidArg("The uid and the name of the Signal do not match")
	}

	item := items[0]
	switch {
	case !item.dismissedAt.Valid:
		if _, err := s.db.ExecContext(ctx,
			`UPDATE signal SET dismissed_at = ?, dismiss_reason = ? WHERE uid = ?`,
			now, req.Reason, item.uid); err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
	case item.dismissReason.String != req.Reason:
		return nil, grpcutils.InvalidArg("The Signal is already dismissed with a different reason")
	}

	return s.getSignal(ctx, &metav1.GetOptions{Uid: item.uid})
}
