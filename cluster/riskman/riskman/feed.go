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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	feedRetention = 24 * time.Hour
	feedPageSize  = 500
	feedInterval  = 10 * time.Second
	feedLastID    = "$"

	feedInsertBatch = 200
)

type srvDetectionWatch struct {
	criskv1.UnimplementedDetectionWatchServiceServer
	s *Server
}

func (s *srvDetectionWatch) WatchDetection(req *rmetav1.WatchOptions,
	stream grpc.ServerStreamingServer[rmetav1.WatchEvent]) error {
	return s.s.watchDetection(req, stream)
}

func getFeedCreate(item *riskv1.Detection) ([]byte, error) {
	return pbutils.Marshal(&rmetav1.WatchEvent_Event{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindDetection,
		Type: &rmetav1.WatchEvent_Event_Create_{
			Create: &rmetav1.WatchEvent_Event_Create{
				Item: pbutils.MessageToAnyMust(item),
			},
		},
	})
}

func isSameResponse(a, b *riskv1.Detection_Status_Response) bool {
	return isSameRef(a.ResponsePolicyRef, b.ResponsePolicyRef) && a.SkipReason == b.SkipReason &&
		len(a.ResponseActionRefs) == len(b.ResponseActionRefs)
}

func isFeedUpdate(newItem, oldItem *riskv1.Detection) bool {
	a, b := newItem.Status, oldItem.Status
	isRetracted := a.State == riskv1.Detection_Status_RETRACTED

	return !pbutils.IsEqual(a.Triage, b.Triage) || (a.Retirement == nil) != (b.Retirement == nil) ||
		isRetracted != (b.State == riskv1.Detection_Status_RETRACTED) ||
		!slices.EqualFunc(a.Responses, b.Responses, isSameResponse) ||
		slices.ContainsFunc(a.GetNewValue().GetValues(), func(item *riskv1.Detection_Status_NewValue_Value) bool {
			return !hasValue(b.GetNewValue().GetValues(), item)
		})
}

func getFeedUpdate(newItem, oldItem *riskv1.Detection) ([]byte, error) {
	return pbutils.Marshal(&rmetav1.WatchEvent_Event{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindDetection,
		Type: &rmetav1.WatchEvent_Event_Update_{
			Update: &rmetav1.WatchEvent_Event_Update{
				NewItem: pbutils.MessageToAnyMust(newItem),
				OldItem: pbutils.MessageToAnyMust(oldItem),
			},
		},
	})
}

func insertFeed(ctx context.Context, tx *sql.Tx, events [][]byte, now time.Time) error {
	if len(events) == 0 {
		return nil
	}

	var seq uint64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM detection_feed`).Scan(&seq); err != nil {
		return err
	}

	for batch := range slices.Chunk(events, feedInsertBatch) {
		rows := make([]string, 0, len(batch))
		args := make([]any, 0, 3*len(batch))
		for _, event := range batch {
			seq++
			rows = append(rows, "(?, ?, ?)")
			args = append(args, seq, now, event)
		}

		if _, err := tx.ExecContext(ctx, `INSERT INTO detection_feed (seq, created_at, event) VALUES `+
			strings.Join(rows, ", "), args...); err != nil {
			return err
		}
	}

	return nil
}

func (s *Server) getFeedID(seq uint64) string {
	return fmt.Sprintf("%s-%d", s.feedEpoch, seq)
}

func (s *Server) getFeedRange(ctx context.Context) (uint64, uint64, error) {
	var first, last sql.NullInt64
	if err := s.db.QueryRowContext(ctx,
		`SELECT MIN(seq), MAX(seq) FROM detection_feed`).Scan(&first, &last); err != nil {
		return 0, 0, grpcutils.InternalWithErr(err)
	}

	return uint64(first.Int64), uint64(last.Int64), nil
}

func (s *Server) getFeedStart(ctx context.Context, req *rmetav1.WatchOptions) (uint64, error) {
	first, last, err := s.getFeedRange(ctx)
	if err != nil {
		return 0, err
	}

	if req.AfterID == "" || req.AfterID == feedLastID {
		return last, nil
	}

	epoch, seqStr, ok := strings.Cut(req.AfterID, "-")
	if !ok {
		return 0, grpcutils.InvalidArg("Invalid afterID: %s", req.AfterID)
	}
	seq, err := strconv.ParseUint(seqStr, 10, 63)
	if err != nil {
		return 0, grpcutils.InvalidArg("Invalid afterID: %s", req.AfterID)
	}

	if epoch != s.feedEpoch || seq > last || seq+1 < first {
		return 0, status.Errorf(codes.OutOfRange, "The Watch stream does not contain the event %s", req.AfterID)
	}

	return seq, nil
}

func (s *Server) watchDetection(req *rmetav1.WatchOptions, stream grpc.ServerStreamingServer[rmetav1.WatchEvent]) error {
	ctx := stream.Context()

	if !req.SkipInitial && req.AfterID == "" {
		return status.Error(codes.Unimplemented, "Watching the Detections requires skipInitial")
	}

	seq, err := s.getFeedStart(ctx, req)
	if err != nil {
		return err
	}

	if req.AfterID == feedLastID {
		if err := stream.Send(&rmetav1.WatchEvent{
			Id: s.getFeedID(seq),
		}); err != nil {
			return err
		}
	}

	ticker := time.NewTicker(feedInterval)
	defer ticker.Stop()

	for {
		changedCh := s.getFeedCh()

		seq, err = s.sendFeedEvents(ctx, stream, seq)
		if err != nil {
			return err
		}

		select {
		case <-ctx.Done():
			return nil
		case <-s.doneCh:
			return status.Error(codes.Unavailable, "The server is shutting down")
		case <-changedCh:
		case <-ticker.C:
		}
	}
}

func (s *Server) sendFeedEvents(ctx context.Context,
	stream grpc.ServerStreamingServer[rmetav1.WatchEvent], seq uint64) (uint64, error) {
	for {
		var items []*rmetav1.WatchEvent
		if err := queryRows(ctx, s.db, fmt.Sprintf(
			`SELECT seq, event FROM detection_feed WHERE seq > $1 ORDER BY seq LIMIT %d`, feedPageSize),
			[]any{seq}, func(row rowScanner) error {
				var itemSeq uint64
				var eventBytes []byte
				if err := row.Scan(&itemSeq, &eventBytes); err != nil {
					return err
				}
				if itemSeq != seq+1 {
					return errFeedGap
				}

				event := &rmetav1.WatchEvent_Event{}
				if err := pbutils.Unmarshal(eventBytes, event); err != nil {
					return err
				}

				items = append(items, &rmetav1.WatchEvent{
					Id:    s.getFeedID(itemSeq),
					Event: event,
				})
				seq = itemSeq
				return nil
			}); err != nil {
			switch {
			case errors.Is(err, errFeedGap):
				return 0, status.Errorf(codes.OutOfRange,
					"The Watch stream does not contain the event %s", s.getFeedID(seq+1))
			case ctx.Err() != nil:
				return 0, ctx.Err()
			default:
				return 0, grpcutils.InternalWithErr(err)
			}
		}

		for _, item := range items {
			if err := stream.Send(item); err != nil {
				return 0, err
			}
		}

		if len(items) < feedPageSize {
			return seq, nil
		}
	}
}

var errFeedGap = errors.New("feed gap")

func (s *Server) getFeedCh() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.feedCh
}

func (s *Server) notifyFeed() {
	s.mu.Lock()
	defer s.mu.Unlock()

	close(s.feedCh)
	s.feedCh = make(chan struct{})
}
