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
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *Server) reviewDetection(ctx context.Context,
	req *riskv1.ReviewDetectionRequest, now time.Time) (*riskv1.DetectionList, error) {
	if err := riskutils.ValidateReviewDetection(req); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	userRef, err := riskutils.GetActorUserRef(ctx, s.octeliumC.CoreC())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret := &riskv1.DetectionList{
		ApiVersion: uriskv1.APIVersion,
		Kind:       "DetectionList",
		ListResponseMeta: &metav1.ListResponseMeta{
			TotalCount:   uint32(len(req.DetectionRefs)),
			ItemsPerPage: uint32(len(req.DetectionRefs)),
		},
	}

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		return s.doReviewDetection(ctx, tx, req, ret, userRef, now)
	}); err != nil {
		if _, ok := status.FromError(err); ok {
			return nil, err
		}
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

func (s *Server) doReviewDetection(ctx context.Context, tx *sql.Tx, req *riskv1.ReviewDetectionRequest,
	ret *riskv1.DetectionList, userRef *metav1.ObjectReference, now time.Time) error {
	uids := make([]any, 0, len(req.DetectionRefs))
	for _, ref := range req.DetectionRefs {
		uids = append(uids, ref.Uid)
	}

	detections, err := listDetections(ctx, tx, fmt.Sprintf(`uid IN (%s)`, placeholders(len(uids))), uids)
	if err != nil {
		return err
	}

	byUID := make(map[string]*detection)
	for _, det := range detections {
		byUID[det.item.Metadata.Uid] = det
	}

	actorRef := riskutils.GetActorRef(ctx)
	operation := grpcutils.GetHeaderValueMust(ctx, "x-octelium-req-path")

	var changed []*detection
	for _, ref := range req.DetectionRefs {
		det, ok := byUID[ref.Uid]
		if !ok {
			return grpcutils.NotFound("The Detection %s does not exist", ref.Uid)
		}

		md := det.item.Metadata
		if ref.Name != "" && ref.Name != md.Name {
			return grpcutils.InvalidArg("The uid and the name of the Detection do not match")
		}
		if ref.ResourceVersion != md.ResourceVersion {
			return status.Errorf(codes.FailedPrecondition, "The Detection %s has changed. Please try again", md.Name)
		}

		ret.Items = append(ret.Items, det.item)

		review := det.item.Status.Review
		if review.State == req.State && review.Reason == req.Reason {
			continue
		}

		oldItem := pbutils.Clone(det.item).(*riskv1.Detection)
		det.item.Status.Review = &riskv1.Detection_Status_Review{
			State:     req.State,
			Reason:    req.Reason,
			UserRef:   userRef,
			UpdatedAt: pbutils.Timestamp(now),
		}
		det.touch(now, actorRef, operation)
		changed = append(changed, det)

		if err := s.addFeedUpdate(ctx, tx, det.item, oldItem, now); err != nil {
			return err
		}
	}

	if len(changed) == 0 {
		return nil
	}

	if err := s.saveDetections(ctx, tx, changed); err != nil {
		return err
	}

	return s.refreshEntityRisks(ctx, tx, now)
}
