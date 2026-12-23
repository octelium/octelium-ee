// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/pkg/errors"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	listDeliveryPageSize = 50
	maxStateFilters      = 8
)

type srvMain struct {
	enterprisev1.UnimplementedMainServiceServer
	s *Server
}

func isNotificationRef(ref *metav1.ObjectReference, n *enterprisev1.Notification) bool {
	return (ref.GetUid() == "" || n.Metadata.Uid == ref.GetUid()) &&
		(ref.GetName() == "" || n.Metadata.Name == ref.GetName())
}

func (s *Server) resolveNotification(ctx context.Context,
	ref *metav1.ObjectReference, isFresh bool) (*notification, error) {
	if ref.GetUid() == "" && ref.GetName() == "" {
		return nil, grpcutils.InvalidArg("Either the uid or the name of the Notification must be set")
	}

	if !isFresh {
		for _, n := range s.getNotifications() {
			if isNotificationRef(ref, n.n) {
				return n, nil
			}
		}
	}

	item, err := s.octeliumC.EnterpriseC().GetNotification(ctx, &rmetav1.GetOptions{
		Uid:  ref.GetUid(),
		Name: ref.GetName(),
	})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return nil, grpcutils.NotFound("Notification not found")
		}
		return nil, grpcutils.InternalWithErr(err)
	}

	if !isNotificationRef(ref, item) {
		return nil, grpcutils.NotFound("Notification not found")
	}

	return newNotification(item), nil
}

func (s *Server) checkKeysReady() error {
	if !s.keys.isReady(s.now()) {
		return status.Errorf(codes.Unavailable, "The Notification signing keys are not ready yet")
	}

	return nil
}

func toDeliveryPB(n *enterprisev1.Notification, d *delivery, lastAttempt *attemptRecord) *enterprisev1.NotificationDelivery {
	ret := &enterprisev1.NotificationDelivery{
		Id:           d.id,
		State:        d.state,
		IsTest:       d.isTest,
		CreatedAt:    pbutils.Timestamp(d.createdAt),
		AttemptCount: d.attemptCount,
		Error:        d.err,
		Events: []*enterprisev1.NotificationDelivery_Event{
			{
				Id:      d.eventID,
				Type:    d.eventType,
				Subject: d.eventSubject,
				Time:    pbutils.Timestamp(d.eventTime),
			},
		},
	}

	if n != nil {
		ret.NotificationRef = umetav1.GetObjectReference(n)
	}

	if d.state == enterprisev1.NotificationDelivery_PENDING && !d.nextAttemptAt.IsZero() {
		ret.NextAttemptAt = pbutils.Timestamp(d.nextAttemptAt)
	}

	if lastAttempt != nil {
		ret.LastAttempt = toAttemptPB(lastAttempt)
	}

	return ret
}

func toAttemptPB(a *attemptRecord) *enterprisev1.NotificationDelivery_Attempt {
	return &enterprisev1.NotificationDelivery_Attempt{
		Attempt:   a.attempt,
		StartedAt: pbutils.Timestamp(a.startedAt),
		Duration: &metav1.Duration{
			Type: &metav1.Duration_Milliseconds{
				Milliseconds: uint32(a.duration.Milliseconds()),
			},
		},
		StatusCode:   uint32(a.statusCode),
		Error:        a.err,
		ResponseBody: a.responseBody,
	}
}

func (s *srvMain) TestNotification(ctx context.Context,
	req *enterprisev1.TestNotificationRequest) (*enterprisev1.NotificationDelivery, error) {
	n, err := s.s.resolveNotification(ctx, req.NotificationRef, true)
	if err != nil {
		return nil, err
	}

	if err := s.s.checkKeysReady(); err != nil {
		return nil, err
	}

	now := s.s.now()
	info := newSystemEventInfo(n.n, notificationutils.ActionTest, now)

	payload, err := getTestPayload(info, getSource(s.s.getClusterConfig().domain), n.n)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	d, err := s.s.newSystemDelivery(ctx, n, info, payload, true, now)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	d.nextAttemptAt = time.Time{}

	if err := s.s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := insertDelivery(ctx, tx, d)
		return err
	}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if d.err != "" {
		return toDeliveryPB(n.n, d, nil), nil
	}

	a, err := s.s.attemptDelivery(context.WithoutCancel(ctx), n, d)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return toDeliveryPB(n.n, d, a), nil
}

func (s *srvMain) ResumeNotification(ctx context.Context,
	req *enterprisev1.ResumeNotificationRequest) (*metav1.OperationResult, error) {
	n, err := s.s.resolveNotification(ctx, req.NotificationRef, true)
	if err != nil {
		return nil, err
	}

	if !n.isSuspended() {
		return nil, grpcutils.InvalidArg("Only SUSPENDED Notifications can be resumed")
	}

	if err := s.s.withTx(ctx, func(tx *sql.Tx) error {
		st, err := getNotificationState(ctx, tx, n.uid())
		if err != nil {
			return err
		}

		st.consecutiveFailures = 0
		st.failingSince = time.Time{}

		return saveNotificationState(ctx, tx, st)
	}); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := s.s.flushDropped(ctx, n); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if err := s.s.setStatus(ctx, n.uid(), enterprisev1.Notification_Status_ACTIVE, "",
		enterprisev1.Notification_Status_SUSPENDED); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	s.s.triggerDispatch()

	return &metav1.OperationResult{}, nil
}

func (s *srvMain) ListNotificationDelivery(ctx context.Context,
	req *enterprisev1.ListNotificationDeliveryOptions) (*enterprisev1.NotificationDeliveryList, error) {
	n, err := s.s.resolveNotification(ctx, req.NotificationRef, false)
	if err != nil {
		return nil, err
	}

	if len(req.States) > maxStateFilters {
		return nil, grpcutils.InvalidArg("Too many states")
	}

	for _, state := range req.States {
		if _, ok := enterprisev1.NotificationDelivery_State_name[int32(state)]; !ok ||
			state == enterprisev1.NotificationDelivery_STATE_UNKNOWN {
			return nil, grpcutils.InvalidArg("Invalid state: %d", state)
		}
	}

	if req.Cursor != "" && !strings.HasPrefix(req.Cursor, "msg_") {
		return nil, grpcutils.InvalidArg("Invalid cursor")
	}

	items, err := listNotificationDeliveries(ctx, s.s.db, n.uid(), req.Cursor, req.States, listDeliveryPageSize+1)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret := &enterprisev1.NotificationDeliveryList{}

	if len(items) > listDeliveryPageSize {
		items = items[:listDeliveryPageSize]
		ret.NextCursor = items[len(items)-1].id
	}

	ids := make([]string, 0, len(items))
	for _, d := range items {
		ids = append(ids, d.id)
	}

	lastAttempts, err := getLastAttempts(ctx, s.s.db, ids)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	for _, d := range items {
		ret.Items = append(ret.Items, toDeliveryPB(n.n, d, lastAttempts[d.id]))
	}

	return ret, nil
}

func (s *srvMain) GetNotificationDelivery(ctx context.Context,
	req *enterprisev1.GetNotificationDeliveryRequest) (*enterprisev1.NotificationDelivery, error) {
	d, err := s.s.getDeliveryPB(ctx, req.Id)
	if err != nil {
		return nil, err
	}

	return d, nil
}

func (s *Server) getDeliveryPB(ctx context.Context, id string) (*enterprisev1.NotificationDelivery, error) {
	if id == "" {
		return nil, grpcutils.InvalidArg("The delivery id must be set")
	}

	d, err := getDelivery(ctx, s.db, id)
	if err != nil {
		if errors.Is(err, errDeliveryNotFound) {
			return nil, grpcutils.NotFound("Delivery not found")
		}
		return nil, grpcutils.InternalWithErr(err)
	}

	attempts, err := listAttempts(ctx, s.db, id)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	var n *enterprisev1.Notification
	if cur := s.getNotification(d.notificationUID); cur != nil {
		n = cur.n
	}

	var lastAttempt *attemptRecord
	if len(attempts) > 0 {
		lastAttempt = attempts[len(attempts)-1]
	}

	ret := toDeliveryPB(n, d, lastAttempt)
	ret.Payload = string(d.payload)
	for _, a := range attempts {
		ret.Attempts = append(ret.Attempts, toAttemptPB(a))
	}

	return ret, nil
}

func (s *srvMain) RedeliverNotificationDelivery(ctx context.Context,
	req *enterprisev1.RedeliverNotificationDeliveryRequest) (*enterprisev1.NotificationDelivery, error) {
	if req.Id == "" {
		return nil, grpcutils.InvalidArg("The delivery id must be set")
	}

	d, err := getDelivery(ctx, s.s.db, req.Id)
	if err != nil {
		if errors.Is(err, errDeliveryNotFound) {
			return nil, grpcutils.NotFound("Delivery not found")
		}
		return nil, grpcutils.InternalWithErr(err)
	}

	n := s.s.getNotification(d.notificationUID)
	if d.err != "" {
		n, err = s.s.resolveNotification(ctx, &metav1.ObjectReference{Uid: d.notificationUID}, true)
		if err != nil {
			return nil, err
		}
	}

	if err := s.s.withTx(ctx, func(tx *sql.Tx) error {
		d, err := getDelivery(ctx, tx, req.Id)
		if err != nil {
			return err
		}

		if n == nil {
			return errDeliveryNotFound
		}

		if d.state == enterprisev1.NotificationDelivery_PENDING {
			return errDeliveryPending
		}

		d.state = enterprisev1.NotificationDelivery_PENDING
		d.nextAttemptAt = s.s.now()
		d.updatedAt = s.s.now()

		if d.err != "" {
			if err := s.s.reevaluatePayload(ctx, n, d); err != nil {
				return err
			}
			if err := updateDeliveryPayload(ctx, tx, d); err != nil {
				return err
			}
		}

		return updateDelivery(ctx, tx, d)
	}); err != nil {
		switch {
		case errors.Is(err, errDeliveryNotFound):
			return nil, grpcutils.NotFound("Delivery not found")
		case errors.Is(err, errDeliveryPending):
			return nil, grpcutils.InvalidArg("The delivery is already PENDING")
		default:
			return nil, grpcutils.InternalWithErr(err)
		}
	}

	s.s.triggerDispatch()

	return s.s.getDeliveryPB(ctx, req.Id)
}

func (s *srvMain) GetNotificationSummary(ctx context.Context,
	req *enterprisev1.GetNotificationSummaryRequest) (*enterprisev1.GetNotificationSummaryResponse, error) {
	n, err := s.s.resolveNotification(ctx, req.NotificationRef, false)
	if err != nil {
		return nil, err
	}

	counts, err := countDeliveriesByState(ctx, s.s.db, n.uid())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	st, err := getNotificationState(ctx, s.s.db, n.uid())
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret := &enterprisev1.GetNotificationSummaryResponse{
		TotalPending:   counts[enterprisev1.NotificationDelivery_PENDING],
		TotalSucceeded: counts[enterprisev1.NotificationDelivery_SUCCEEDED],
		TotalFailed:    counts[enterprisev1.NotificationDelivery_FAILED],
		TotalCancelled: counts[enterprisev1.NotificationDelivery_CANCELLED],
		TotalDropped:   st.totalDropped + st.droppedCount,
		FilterErrors:   s.s.getFilterErrors(n.uid()),
		LastError:      st.lastError,
		Verification: &enterprisev1.GetNotificationSummaryResponse_Verification{
			EndpointID: getEndpointID(n.uid()),
			JwksURL:    s.s.getJWKSURL(),
		},
	}

	if !st.lastSuccessAt.IsZero() {
		ret.LastSuccessAt = pbutils.Timestamp(st.lastSuccessAt)
	}

	if !st.lastFailureAt.IsZero() {
		ret.LastFailureAt = pbutils.Timestamp(st.lastFailureAt)
	}

	return ret, nil
}

func (s *srvMain) ListNotificationEventType(ctx context.Context,
	req *enterprisev1.ListNotificationEventTypeRequest) (*enterprisev1.NotificationEventTypeList, error) {
	return &enterprisev1.NotificationEventTypeList{
		Items: notificationutils.GetEventTypes(),
	}, nil
}

func (s *srvMain) ListNotificationSigningKey(ctx context.Context,
	req *enterprisev1.ListNotificationSigningKeyRequest) (*enterprisev1.NotificationSigningKeyList, error) {
	return &enterprisev1.NotificationSigningKeyList{
		Items:   s.s.keys.list(s.s.now()),
		JwksURL: s.s.getJWKSURL(),
	}, nil
}

func (s *Server) getJWKSURL() string {
	return fmt.Sprintf("https://public.octelium.%s/.well-known/notifications/jwks", s.getClusterConfig().domain)
}
