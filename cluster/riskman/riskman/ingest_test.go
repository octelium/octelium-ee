// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"errors"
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
					},
				},
			},
		},
	}
}

func (ts *testServer) getGaps(t *testing.T) []riskv1.GetStatusResponse_Gap_Reason {
	t.Helper()

	rows, err := ts.srv.db.Query(`SELECT reason FROM coverage_gap ORDER BY detected_at, reason`)
	require.Nil(t, err)
	defer rows.Close()

	var ret []riskv1.GetStatusResponse_Gap_Reason
	for rows.Next() {
		var reason int32
		require.Nil(t, rows.Scan(&reason))
		ret = append(ret, riskv1.GetStatusResponse_Gap_Reason(reason))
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
	assert.Len(t, ts.getGaps(t), 0)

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
	assert.Equal(t, []riskv1.GetStatusResponse_Gap_Reason{riskv1.GetStatusResponse_Gap_RETENTION}, ts.getGaps(t))

	_, err = ts.srv.ingestSource(ts.ctx, src, now.Add(3*time.Minute))
	require.Nil(t, err)
	assert.Len(t, ts.getGaps(t), 1)

	resp = &criskv1.ReadLogsResponse{
		Epoch:   "epoch-2",
		HeadSeq: 5,
		NextSeq: 5,
	}

	caughtUp, err = ts.srv.ingestSource(ts.ctx, src, now.Add(4*time.Minute))
	require.Nil(t, err)
	assert.False(t, caughtUp)
	assert.Equal(t, []riskv1.GetStatusResponse_Gap_Reason{
		riskv1.GetStatusResponse_Gap_RETENTION, riskv1.GetStatusResponse_Gap_RESET,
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
	assert.Equal(t, []riskv1.GetStatusResponse_Gap_Reason{riskv1.GetStatusResponse_Gap_RESET}, ts.getGaps(t))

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

	ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
		return &criskv1.ReadLogsResponse{
			Epoch:   "epoch",
			HeadSeq: 100,
			NextSeq: req.AfterSeq + 1,
			Items: []*criskv1.ReadLogsResponse_Item{
				newTailAccessItem(req.AfterSeq+1, "access-1", testBase, "sess-1"),
			},
		}, nil
	}

	caughtUp, err := ts.srv.ingestSource(ts.ctx, src, testBase.Add(time.Hour))
	require.Nil(t, err)
	assert.False(t, caughtUp)

	state, err := ts.srv.getSourceState(ts.ctx, ts.srv.db, src.kind)
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(-ts.srv.lateness), state.watermark)

	ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
		return &criskv1.ReadLogsResponse{
			Epoch:   "epoch",
			HeadSeq: 100,
			NextSeq: 50,
			Items: []*criskv1.ReadLogsResponse_Item{
				newTailAccessItem(50, "access-2", testBase.Add(-time.Hour), "sess-1"),
			},
		}, nil
	}

	_, err = ts.srv.ingestSource(ts.ctx, src, testBase.Add(time.Hour))
	require.Nil(t, err)

	state, err = ts.srv.getSourceState(ts.ctx, ts.srv.db, src.kind)
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(-ts.srv.lateness), state.watermark)
	assert.Equal(t, uint64(1), state.lateCount)

	watermark, err := ts.srv.getWatermark(ts.ctx)
	require.Nil(t, err)
	assert.True(t, watermark.IsZero())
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
			return &criskv1.ReadLogsResponse{
				Epoch:   "epoch",
				HeadSeq: 2,
				NextSeq: 2,
				Items: []*criskv1.ReadLogsResponse_Item{
					newTailAccessItem(1, "access-1", testBase.Add(time.Second), "sess-1"),
					newTailAccessItem(2, "access-2", testBase.Add(time.Second), "sess-2"),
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
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM event WHERE id = 'access-2' AND country IS NULL`).Scan(&count))
	assert.Equal(t, 1, count)

	watermark, err := ts.srv.getWatermark(ts.ctx)
	require.Nil(t, err)
	assert.False(t, watermark.IsZero())
}
