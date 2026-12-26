// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTailAuthItem(seq uint64, id string, ts time.Time, session, country string) *criskv1.ReadLogsResponse_Item {
	return &criskv1.ReadLogsResponse_Item{
		Seq: seq,
		Type: &criskv1.ReadLogsResponse_Item_AuthenticationLog{
			AuthenticationLog: &enterprisev1.AuthenticationLog{
				Metadata: &metav1.LogMetadata{
					Id:        id,
					CreatedAt: pbutils.Timestamp(ts),
				},
				Entry: &enterprisev1.AuthenticationLog_Entry{
					UserRef:    testRef("alice"),
					SessionRef: testRef(session),
					Status:     enterprisev1.AuthenticationLog_Entry_SUCCESS,
					Authentication: &corev1.Session_Status_Authentication{
						Info: &corev1.Session_Status_Authentication_Info{
							Downstream: &corev1.Session_Status_Authentication_Info_Downstream{
								IpAddress: "203.0.113.7",
							},
							Geoip: &corev1.GeoIP{
								Country: &corev1.GeoIP_Country{Code: country},
							},
						},
					},
				},
			},
		},
	}
}

func newTailAccessItem(seq uint64, id string, ts time.Time, session string) *criskv1.ReadLogsResponse_Item {
	return &criskv1.ReadLogsResponse_Item{
		Seq: seq,
		Type: &criskv1.ReadLogsResponse_Item_AccessLog{
			AccessLog: &corev1.AccessLog{
				Metadata: &metav1.LogMetadata{
					Id:        id,
					CreatedAt: pbutils.Timestamp(ts),
				},
				Entry: &corev1.AccessLog_Entry{
					Common: &corev1.AccessLog_Entry_Common{
						Status:     corev1.AccessLog_Entry_Common_ALLOWED,
						UserRef:    testRef("alice"),
						SessionRef: testRef(session),
						Network: &corev1.AccessLog_Entry_Common_Network{
							Downstream: &corev1.AccessLog_Entry_Common_Network_Endpoint{
								Ip: "203.0.113.7",
							},
						},
					},
				},
			},
		},
	}
}

func (ts *testServer) getGapRanges(t *testing.T) []*gapRange {
	t.Helper()

	rows, err := ts.srv.db.Query(`SELECT from_ts, to_ts FROM coverage_gap ORDER BY detected_at, reason`)
	require.Nil(t, err)
	defer rows.Close()

	var ret []*gapRange
	for rows.Next() {
		var from, to sql.NullTime
		require.Nil(t, rows.Scan(&from, &to))
		ret = append(ret, &gapRange{
			from: from.Time,
			to:   to.Time,
		})
	}

	return ret
}

func (ts *testServer) getGaps(t *testing.T) []riskv1.GetStatusResponse_Source_Gap_Reason {
	t.Helper()

	rows, err := ts.srv.db.Query(`SELECT reason FROM coverage_gap ORDER BY detected_at, reason`)
	require.Nil(t, err)
	defer rows.Close()

	var ret []riskv1.GetStatusResponse_Source_Gap_Reason
	for rows.Next() {
		var reason int32
		require.Nil(t, rows.Scan(&reason))
		ret = append(ret, riskv1.GetStatusResponse_Source_Gap_Reason(reason))
	}

	return ret
}

func (ts *testServer) countEvents(t *testing.T) int {
	t.Helper()

	var ret int
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM event`).Scan(&ret))
	return ret
}

func TestIngestSource(t *testing.T) {
	ts := newTestServer(t)
	src := sources[0]
	now := testBase.Add(time.Hour)

	var lastReq *criskv1.ReadLogsRequest
	resp := &criskv1.ReadLogsResponse{}
	ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
		lastReq = req
		return resp, nil
	}

	resp = &criskv1.ReadLogsResponse{
		Epoch:         "epoch-1",
		HeadSeq:       12,
		NextSeq:       12,
		MaxDeletedSeq: 10,
		Items: []*criskv1.ReadLogsResponse_Item{
			newTailAuthItem(11, "auth-1", testBase, "sess-1", "fr"),
			newTailAuthItem(12, "auth-2", testBase.Add(time.Second), "sess-2", "de"),
		},
	}

	caughtUp, err := ts.srv.ingestSource(ts.ctx, src, now)
	require.Nil(t, err)
	assert.True(t, caughtUp)
	assert.Equal(t, criskv1.ReadLogsRequest_AUTHENTICATION, lastReq.Table)
	assert.Equal(t, uint64(0), lastReq.AfterSeq)
	assert.Equal(t, 2, ts.countEvents(t))
	assert.Equal(t, []riskv1.GetStatusResponse_Source_Gap_Reason{riskv1.GetStatusResponse_Source_Gap_RETENTION}, ts.getGaps(t))
	assert.Equal(t, []*gapRange{{to: now}}, ts.getGapRanges(t))

	state, err := ts.srv.getSourceState(ts.ctx, ts.srv.db, src.kind)
	require.Nil(t, err)
	assert.Equal(t, "epoch-1", state.epoch)
	assert.Equal(t, uint64(12), state.cursor)
	assert.Equal(t, uint64(10), state.deletedSeen)
	assert.Equal(t, uint64(2), state.eventCount)
	assert.Equal(t, now.Add(-ts.srv.lateness), state.watermark)
	assert.Equal(t, testBase.Add(time.Second), state.maxTs)

	resp = &criskv1.ReadLogsResponse{
		Epoch:         "epoch-1",
		HeadSeq:       100,
		NextSeq:       14,
		MaxDeletedSeq: 10,
		Items: []*criskv1.ReadLogsResponse_Item{
			newTailAuthItem(13, "auth-2", testBase.Add(time.Second), "sess-2", "de"),
			newTailAuthItem(14, "auth-3", testBase.Add(2*time.Second), "sess-3", "us"),
		},
	}

	caughtUp, err = ts.srv.ingestSource(ts.ctx, src, now.Add(time.Minute))
	require.Nil(t, err)
	assert.False(t, caughtUp)
	assert.Equal(t, uint64(12), lastReq.AfterSeq)
	assert.Equal(t, 3, ts.countEvents(t))

	state, err = ts.srv.getSourceState(ts.ctx, ts.srv.db, src.kind)
	require.Nil(t, err)
	assert.Equal(t, uint64(14), state.cursor)
	assert.Equal(t, uint64(3), state.eventCount)
	assert.Equal(t, uint64(1), state.lateCount)
	assert.Equal(t, now.Add(-ts.srv.lateness), state.watermark)

	resp = &criskv1.ReadLogsResponse{
		Epoch:         "epoch-1",
		HeadSeq:       100,
		NextSeq:       60,
		MaxDeletedSeq: 50,
		MaxDeletedAt:  pbutils.Timestamp(testBase.Add(-24 * time.Hour)),
	}

	_, err = ts.srv.ingestSource(ts.ctx, src, now.Add(2*time.Minute))
	require.Nil(t, err)
	assert.Len(t, ts.getGaps(t), 2)
	assert.Equal(t, testBase.Add(-24*time.Hour), ts.getGapRanges(t)[1].to)

	_, err = ts.srv.ingestSource(ts.ctx, src, now.Add(3*time.Minute))
	require.Nil(t, err)
	assert.Len(t, ts.getGaps(t), 2)

	resp = &criskv1.ReadLogsResponse{
		Epoch:   "epoch-2",
		HeadSeq: 5,
		NextSeq: 5,
	}

	caughtUp, err = ts.srv.ingestSource(ts.ctx, src, now.Add(4*time.Minute))
	require.Nil(t, err)
	assert.False(t, caughtUp)
	assert.Equal(t, []riskv1.GetStatusResponse_Source_Gap_Reason{
		riskv1.GetStatusResponse_Source_Gap_RETENTION, riskv1.GetStatusResponse_Source_Gap_RETENTION,
		riskv1.GetStatusResponse_Source_Gap_RESET,
	}, ts.getGaps(t))

	state, err = ts.srv.getSourceState(ts.ctx, ts.srv.db, src.kind)
	require.Nil(t, err)
	assert.Equal(t, "epoch-2", state.epoch)
	assert.Equal(t, uint64(0), state.cursor)

	caughtUp, err = ts.srv.ingestSource(ts.ctx, src, now.Add(5*time.Minute))
	require.Nil(t, err)
	assert.True(t, caughtUp)
	assert.Equal(t, uint64(0), lastReq.AfterSeq)
	assert.Equal(t, now.Add(5*time.Minute-ts.srv.lateness), func() time.Time {
		state, err := ts.srv.getSourceState(ts.ctx, ts.srv.db, src.kind)
		require.Nil(t, err)
		return state.watermark
	}())

	ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
		return nil, errors.New("unavailable")
	}
	ts.srv.doIngest(ts.ctx)
	assert.Equal(t, "unavailable", ts.srv.getSourceError(riskv1.Event_ACCESS))
}

func TestIngestRestoredLogStore(t *testing.T) {
	ts := newTestServer(t)
	src := sources[0]
	now := testBase.Add(time.Hour)
	old := testBase.Add(-5 * 24 * time.Hour)

	var lastReq *criskv1.ReadLogsRequest
	var resp *criskv1.ReadLogsResponse
	ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
		lastReq = req
		return resp, nil
	}

	resp = &criskv1.ReadLogsResponse{
		Epoch:   "epoch-1",
		HeadSeq: 3,
		NextSeq: 3,
		Items: []*criskv1.ReadLogsResponse_Item{
			newTailAuthItem(1, "auth-1", old, "sess-1", "fr"),
			newTailAuthItem(2, "auth-2", old.Add(time.Second), "sess-1", "fr"),
			newTailAuthItem(3, "auth-3", old.Add(2*time.Second), "sess-1", "fr"),
		},
	}

	_, err := ts.srv.ingestSource(ts.ctx, src, now)
	require.Nil(t, err)
	assert.Equal(t, 3, ts.countEvents(t))

	resp = &criskv1.ReadLogsResponse{
		Epoch:         "epoch-1",
		HeadSeq:       0,
		NextSeq:       3,
		MaxDeletedSeq: 3,
	}

	_, err = ts.srv.ingestSource(ts.ctx, src, now.Add(time.Minute))
	require.Nil(t, err)
	assert.Len(t, ts.getGaps(t), 0)

	resp = &criskv1.ReadLogsResponse{
		Epoch:   "epoch-1",
		HeadSeq: 2,
		NextSeq: 3,
	}

	_, err = ts.srv.ingestSource(ts.ctx, src, now.Add(2*time.Minute))
	require.Nil(t, err)
	assert.Equal(t, []riskv1.GetStatusResponse_Source_Gap_Reason{riskv1.GetStatusResponse_Source_Gap_RESET}, ts.getGaps(t))

	state, err := ts.srv.getSourceState(ts.ctx, ts.srv.db, src.kind)
	require.Nil(t, err)
	assert.Equal(t, uint64(0), state.cursor)

	resp = &criskv1.ReadLogsResponse{
		Epoch:   "epoch-1",
		HeadSeq: 3,
		NextSeq: 3,
		Items: []*criskv1.ReadLogsResponse_Item{
			newTailAuthItem(1, "auth-1", old, "sess-1", "fr"),
			newTailAuthItem(2, "auth-2", old.Add(time.Second), "sess-1", "fr"),
			newTailAuthItem(3, "auth-4", now, "sess-2", "de"),
		},
	}

	_, err = ts.srv.ingestSource(ts.ctx, src, now.Add(3*time.Minute))
	require.Nil(t, err)
	assert.Equal(t, uint64(0), lastReq.AfterSeq)
	assert.Equal(t, 4, ts.countEvents(t))

	state, err = ts.srv.getSourceState(ts.ctx, ts.srv.db, src.kind)
	require.Nil(t, err)
	assert.Equal(t, uint64(3), state.cursor)
	assert.Equal(t, uint64(4), state.eventCount)
}

func TestIngestWatermarkBehind(t *testing.T) {
	ts := newTestServer(t)
	src := sources[1]
	now := testBase.Add(time.Hour)

	head := uint64(5)
	ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
		if req.AfterSeq >= head {
			return &criskv1.ReadLogsResponse{
				Epoch:   "epoch",
				HeadSeq: head,
				NextSeq: req.AfterSeq,
			}, nil
		}

		seq := req.AfterSeq + 1
		createdAt := testBase.Add(-time.Duration(seq) * time.Minute)
		if seq == 1 {
			createdAt = testBase.Add(24 * time.Hour)
		}

		return &criskv1.ReadLogsResponse{
			Epoch:   "epoch",
			HeadSeq: head,
			NextSeq: seq,
			Items: []*criskv1.ReadLogsResponse_Item{
				newTailAccessItem(seq, fmt.Sprintf("access-%d", seq), createdAt, "sess-1"),
			},
		}, nil
	}

	getWatermark := func() time.Time {
		watermark, err := ts.srv.getWatermark(ts.ctx, ts.srv.db, []riskv1.Event_Kind{src.kind})
		require.Nil(t, err)
		return watermark
	}

	caughtUp, err := ts.srv.ingestSource(ts.ctx, src, now)
	require.Nil(t, err)
	assert.False(t, caughtUp)
	assert.True(t, getWatermark().IsZero())

	head = 8
	for i := range 3 {
		_, err := ts.srv.ingestSource(ts.ctx, src, now.Add(time.Duration(i+1)*time.Minute))
		require.Nil(t, err)
		assert.True(t, getWatermark().IsZero())
	}

	caughtUp, err = ts.srv.ingestSource(ts.ctx, src, now.Add(4*time.Minute))
	require.Nil(t, err)
	assert.False(t, caughtUp)
	assert.Equal(t, now.Add(-ts.srv.lateness), getWatermark())

	for i := range 3 {
		_, err := ts.srv.ingestSource(ts.ctx, src, now.Add(time.Duration(i+5)*time.Minute))
		require.Nil(t, err)
	}
	assert.Equal(t, now.Add(5*time.Minute-ts.srv.lateness), getWatermark())

	state, err := ts.srv.getSourceState(ts.ctx, ts.srv.db, src.kind)
	require.Nil(t, err)
	assert.Equal(t, uint64(8), state.cursor)
	assert.Equal(t, uint64(3), state.lateCount)
	assert.Equal(t, testBase.Add(24*time.Hour), state.maxTs)

	caughtUp, err = ts.srv.ingestSource(ts.ctx, src, now.Add(20*time.Minute))
	require.Nil(t, err)
	assert.True(t, caughtUp)
	assert.Equal(t, now.Add(20*time.Minute-ts.srv.lateness), getWatermark())

	watermark, err := ts.srv.getWatermark(ts.ctx, ts.srv.db, []riskv1.Event_Kind{src.kind, riskv1.Event_AUDIT})
	require.Nil(t, err)
	assert.True(t, watermark.IsZero())
}

func TestIngestRetention(t *testing.T) {
	ts := newTestServer(t)
	src := sources[0]
	now := testBase.Add(time.Hour)

	var resp *criskv1.ReadLogsResponse
	ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
		return resp, nil
	}

	resp = &criskv1.ReadLogsResponse{
		Epoch:   "epoch",
		HeadSeq: 101,
		NextSeq: 49,
	}
	_, err := ts.srv.ingestSource(ts.ctx, src, now)
	require.Nil(t, err)
	assert.Len(t, ts.getGaps(t), 0)

	resp = &criskv1.ReadLogsResponse{
		Epoch:         "epoch",
		HeadSeq:       101,
		NextSeq:       50,
		MaxDeletedSeq: 100,
		MaxDeletedAt:  pbutils.Timestamp(testBase),
	}
	_, err = ts.srv.ingestSource(ts.ctx, src, now)
	require.Nil(t, err)

	resp = &criskv1.ReadLogsResponse{
		Epoch:         "epoch",
		HeadSeq:       101,
		NextSeq:       51,
		MaxDeletedSeq: 100,
		MaxDeletedAt:  pbutils.Timestamp(testBase.Add(15 * time.Minute)),
	}
	_, err = ts.srv.ingestSource(ts.ctx, src, now)
	require.Nil(t, err)

	assert.Equal(t, []*gapRange{{to: testBase}, {to: testBase.Add(15 * time.Minute)}}, ts.getGapRanges(t))

	gaps, err := ts.srv.getGaps(ts.ctx, ts.srv.db, []riskv1.Event_Kind{src.kind}, now)
	require.Nil(t, err)
	assert.True(t, hasGap(gaps, testBase.Add(5*time.Minute), testBase.Add(20*time.Minute)))

	_, err = ts.srv.ingestSource(ts.ctx, src, now)
	require.Nil(t, err)
	assert.Len(t, ts.getGaps(t), 2)
}

func TestIngestRetentionFrom(t *testing.T) {
	for _, tc := range []struct {
		name      string
		deletedAt time.Duration
		from, to  time.Duration
	}{
		{name: "after", deletedAt: 50, from: 10, to: 50},
		{name: "before", deletedAt: 5, from: 5, to: 5},
		{name: "unknown", from: 10, to: 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServer(t)
			src := sources[0]
			now := testBase.Add(time.Hour)

			resp := &criskv1.ReadLogsResponse{
				Epoch:   "epoch",
				HeadSeq: 101,
				NextSeq: 1,
				Items: []*criskv1.ReadLogsResponse_Item{
					newTailAuthItem(1, "auth-1", testBase.Add(10*time.Minute), "sess-1", "fr"),
				},
			}
			ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
				return resp, nil
			}
			_, err := ts.srv.ingestSource(ts.ctx, src, now)
			require.Nil(t, err)

			resp = &criskv1.ReadLogsResponse{
				Epoch:   "epoch",
				HeadSeq: 101,
				NextSeq: 101,
				Items: []*criskv1.ReadLogsResponse_Item{
					newTailAuthItem(101, "auth-101", testBase.Add(55*time.Minute), "sess-1", "fr"),
				},
				MaxDeletedSeq: 100,
			}
			if tc.deletedAt > 0 {
				resp.MaxDeletedAt = pbutils.Timestamp(testBase.Add(tc.deletedAt * time.Minute))
			}
			_, err = ts.srv.ingestSource(ts.ctx, src, now)
			require.Nil(t, err)

			assert.Equal(t, []*gapRange{
				{from: testBase.Add(tc.from * time.Minute), to: testBase.Add(tc.to * time.Minute)},
			}, ts.getGapRanges(t))
		})
	}
}

func TestIngestSessionLocation(t *testing.T) {
	ts := newTestServer(t)

	ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
		switch req.Table {
		case criskv1.ReadLogsRequest_AUTHENTICATION:
			return &criskv1.ReadLogsResponse{
				Epoch:   "epoch",
				HeadSeq: 1,
				NextSeq: 1,
				Items: []*criskv1.ReadLogsResponse_Item{
					newTailAuthItem(1, "auth-1", testBase, "sess-1", "fr"),
				},
			}, nil
		case criskv1.ReadLogsRequest_ACCESS:
			otherIP := newTailAccessItem(3, "access-3", testBase.Add(time.Second), "sess-1")
			otherIP.GetAccessLog().Entry.Common.Network.Downstream.Ip = "198.51.100.1"
			return &criskv1.ReadLogsResponse{
				Epoch:   "epoch",
				HeadSeq: 4,
				NextSeq: 4,
				Items: []*criskv1.ReadLogsResponse_Item{
					newTailAccessItem(1, "access-1", testBase.Add(time.Second), "sess-1"),
					newTailAccessItem(2, "access-2", testBase.Add(time.Second), "sess-2"),
					otherIP,
					newTailAccessItem(4, "access-4", testBase.Add(-time.Second), "sess-1"),
				},
			}, nil
		default:
			return &criskv1.ReadLogsResponse{Epoch: "epoch"}, nil
		}
	}

	ts.srv.doIngest(ts.ctx)

	var country string
	require.Nil(t, ts.srv.db.QueryRow(`SELECT country FROM event WHERE id = 'access-1'`).Scan(&country))
	assert.Equal(t, "FR", country)

	var count int
	require.Nil(t, ts.srv.db.QueryRow(
		`SELECT COUNT(*) FROM event WHERE id IN ('access-2', 'access-3', 'access-4') AND country IS NULL`).Scan(&count))
	assert.Equal(t, 3, count)

	watermark, err := ts.srv.getWatermark(ts.ctx, ts.srv.db, []riskv1.Event_Kind{
		riskv1.Event_AUTHENTICATION, riskv1.Event_ACCESS, riskv1.Event_AUDIT,
	})
	require.Nil(t, err)
	assert.False(t, watermark.IsZero())
}

func TestIngestShrinkingHead(t *testing.T) {
	ts := newTestServer(t)
	src := sources[0]
	now := testBase.Add(time.Hour)

	var resp *criskv1.ReadLogsResponse
	ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
		return resp, nil
	}

	resp = &criskv1.ReadLogsResponse{
		Epoch:   "epoch",
		HeadSeq: 12,
		NextSeq: 11,
	}
	caughtUp, err := ts.srv.ingestSource(ts.ctx, src, now)
	require.Nil(t, err)
	assert.False(t, caughtUp)

	resp = &criskv1.ReadLogsResponse{
		Epoch:         "epoch",
		NextSeq:       11,
		MaxDeletedSeq: 12,
		MaxDeletedAt:  pbutils.Timestamp(testBase),
	}
	caughtUp, err = ts.srv.ingestSource(ts.ctx, src, now.Add(time.Minute))
	require.Nil(t, err)
	assert.True(t, caughtUp)

	state, err := ts.srv.getSourceState(ts.ctx, ts.srv.db, src.kind)
	require.Nil(t, err)
	assert.Equal(t, now.Add(-ts.srv.lateness), state.watermark)
	assert.Equal(t, []riskv1.GetStatusResponse_Source_Gap_Reason{riskv1.GetStatusResponse_Source_Gap_RETENTION}, ts.getGaps(t))
}
