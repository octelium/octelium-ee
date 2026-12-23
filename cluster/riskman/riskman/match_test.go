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
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

const testSessionMatch = `ctx.authenticationLog.entry.sessionRef.name == "sess-1"`

func matchOf(exp string) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_Match{
			Match: exp,
		},
	}
}

func newSessionMatchSpec() *riskv1.DetectionRule_Spec {
	return &riskv1.DetectionRule_Spec{
		Severity:  riskv1.Severity_HIGH,
		Condition: allOf(kindOf(riskv1.Event_AUTHENTICATION), matchOf(testSessionMatch)),
		Type: &riskv1.DetectionRule_Spec_Threshold_{
			Threshold: &riskv1.DetectionRule_Spec_Threshold{
				GroupBy:  []riskv1.Event_Field{riskv1.Event_USER},
				MinCount: 2,
				Window:   minutes(5),
			},
		},
	}
}

type testLogStore struct {
	epoch   string
	items   map[uint64]*criskv1.ReadLogsResponse_Item
	maxResp int
	err     error
}

func (ts *testServer) setLogStore(items ...*criskv1.ReadLogsResponse_Item) *testLogStore {
	ret := &testLogStore{
		epoch:   "epoch",
		items:   make(map[uint64]*criskv1.ReadLogsResponse_Item),
		maxResp: 2,
	}
	for _, item := range items {
		ret.items[item.Seq] = item
	}

	ts.tailC.getFn = func(req *criskv1.GetLogsRequest) (*criskv1.GetLogsResponse, error) {
		if ret.err != nil {
			return nil, ret.err
		}

		resp := &criskv1.GetLogsResponse{
			Epoch: ret.epoch,
		}
		if req.Epoch != ret.epoch {
			return resp, nil
		}

		for _, seq := range req.Seqs {
			if len(resp.Items) == ret.maxResp {
				break
			}
			resp.NextSeq = seq
			if item, ok := ret.items[seq]; ok {
				resp.Items = append(resp.Items, item)
			}
		}

		return resp, nil
	}

	return ret
}

func (ts *testServer) insertTailItems(t *testing.T, items ...*criskv1.ReadLogsResponse_Item) {
	t.Helper()

	for _, item := range items {
		ts.insert(t, getEventRecord(item))
	}
}

func (ts *testServer) getMatchHits(t *testing.T) []string {
	t.Helper()

	var ret []string
	require.Nil(t, queryRows(ts.ctx, ts.srv.db, `SELECT id || '/' || expr FROM event_match ORDER BY 1`, nil,
		func(row rowScanner) error {
			var item string
			if err := row.Scan(&item); err != nil {
				return err
			}
			ret = append(ret, item)
			return nil
		}))

	return ret
}

func newSessionMatchItems() []*criskv1.ReadLogsResponse_Item {
	return []*criskv1.ReadLogsResponse_Item{
		newTailAuthItem(1, "auth-1", testBase.Add(time.Minute), "sess-1", "fr"),
		newTailAuthItem(2, "auth-2", testBase.Add(2*time.Minute), "sess-1", "fr"),
		newTailAuthItem(3, "auth-3", testBase.Add(3*time.Minute), "sess-2", "fr"),
		newTailAuthItem(4, "auth-4", testBase.Add(4*time.Minute), "sess-1", "fr"),
	}
}

func TestIngestMatches(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(time.Hour)

	mc, err := ts.srv.registerExprs(ts.ctx, []string{
		testSessionMatch,
		`ctx.accessLog.entry.common.status == "DENIED"`,
	}, now, false)
	require.Nil(t, err)
	assert.Equal(t, uint32(2), mc.maxID)

	_, err = ts.srv.registerExprs(ts.ctx, []string{`ctx.(`}, now, false)
	assert.NotNil(t, err)

	ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
		return &criskv1.ReadLogsResponse{
			Epoch:   "epoch-1",
			HeadSeq: 12,
			NextSeq: 12,
			Items: []*criskv1.ReadLogsResponse_Item{
				newTailAuthItem(11, "auth-1", testBase, "sess-1", "fr"),
				newTailAuthItem(12, "auth-2", testBase.Add(time.Second), "sess-2", "fr"),
			},
		}, nil
	}

	_, err = ts.srv.ingestSource(ts.ctx, sources[0], now)
	require.Nil(t, err)
	assert.Equal(t, []string{"auth-1/1"}, ts.getMatchHits(t))

	type eventItem struct {
		id          string
		seq         uint64
		exprThrough uint32
	}

	var events []eventItem
	require.Nil(t, queryRows(ts.ctx, ts.srv.db, `SELECT id, seq, expr_through FROM event ORDER BY id`, nil,
		func(row rowScanner) error {
			var item eventItem
			if err := row.Scan(&item.id, &item.seq, &item.exprThrough); err != nil {
				return err
			}
			events = append(events, item)
			return nil
		}))
	assert.Equal(t, []eventItem{{"auth-1", 11, 2}, {"auth-2", 12, 2}}, events)
}

func TestMatchAuditLogChangedPaths(t *testing.T) {
	ts := newTestServer(t)

	newItem := func(paths ...string) *criskv1.ReadLogsResponse_Item {
		return &criskv1.ReadLogsResponse_Item{
			Type: &criskv1.ReadLogsResponse_Item_AuditLog{AuditLog: &enterprisev1.AuditLog{
				Metadata: &metav1.LogMetadata{Id: "audit-1", CreatedAt: pbutils.Timestamp(testBase)},
				Entry:    &enterprisev1.AuditLog_Entry{Method: "UpdateUser", ChangedPaths: paths},
			}},
		}
	}

	exp := `ctx.auditLog.entry.changedPaths.exists(p, p == "spec.groups" || p.startsWith("spec.authorization"))`
	assert.True(t, ts.srv.isMatched(ts.ctx, exp, getMatchInput(newItem("spec.groups"))))
	assert.True(t, ts.srv.isMatched(ts.ctx, exp, getMatchInput(newItem("metadata.labels", "spec.authorization.policies"))))
	assert.False(t, ts.srv.isMatched(ts.ctx, exp, getMatchInput(newItem("spec.info.firstName"))))
	assert.False(t, ts.srv.isMatched(ts.ctx, exp, getMatchInput(newItem())))
}

func TestRunRuleMatchBackfill(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(11 * time.Minute)

	items := newSessionMatchItems()
	ts.insertTailItems(t, items...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))
	store := ts.setLogStore(items[1:]...)

	rule := newTestRule("sessions", newSessionMatchSpec())
	uid := rule.Metadata.Uid
	ts.activate(t, rule, testBase)

	_, err := ts.srv.prepareAndRunRule(ts.ctx, rule, now)
	assert.NotNil(t, err)

	require.Nil(t, ts.srv.syncExprs(ts.ctx, []*riskv1.DetectionRule{rule}, now))

	store.err = errors.New("unavailable")
	_, err = ts.srv.prepareAndRunRule(ts.ctx, rule, now)
	assert.NotNil(t, err)
	assert.Equal(t, uint32(0), ts.getRuleState(t, uid).matchID)
	assert.Len(t, ts.getDetections(t, uid), 0)

	store.err = nil
	ts.tailC.getReq = nil
	ts.run(t, rule, now)
	assert.Greater(t, len(ts.tailC.getReq), 1)

	state := ts.getRuleState(t, uid)
	assert.Equal(t, uint32(1), state.matchID)
	assert.Equal(t, testBase.Add(time.Minute+time.Microsecond), state.matchFrom)
	assert.Equal(t, testBase.Add(10*time.Minute), state.evaluatedThrough)
	assert.Equal(t, []string{"auth-2/1", "auth-4/1"}, ts.getMatchHits(t))

	detections := ts.getDetections(t, uid)
	require.Len(t, detections, 1)
	assert.Equal(t, []string{"auth-2", "auth-4"}, getIDs(ts.listEvents(t, detections[0].item.Metadata.Uid)))

	ts.tailC.getReq = nil
	ts.run(t, rule, now.Add(time.Minute))
	assert.Len(t, ts.tailC.getReq, 0)
	assert.Len(t, ts.getDetections(t, uid), 1)
}

func TestRunRuleMatchWaiting(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(11 * time.Minute)

	ts.insertTailItems(t, newSessionMatchItems()...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))

	rule := newTestRule("sessions", newSessionMatchSpec())
	ts.activate(t, rule, testBase)

	mc, err := ts.srv.registerExprs(ts.ctx, []string{testSessionMatch}, now, false)
	require.Nil(t, err)

	isBehind, err := ts.srv.runRule(ts.ctx, rule, mc, now)
	require.Nil(t, err)
	assert.False(t, isBehind)
	assert.Equal(t, testBase, ts.getRuleState(t, rule.Metadata.Uid).evaluatedThrough)
	assert.Len(t, ts.getDetections(t, rule.Metadata.Uid), 0)
}

func TestBackfillMatches(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(time.Hour)

	items := newSessionMatchItems()
	ts.insertTailItems(t, items...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))
	store := ts.setLogStore(items...)

	spec := newSessionMatchSpec()
	mc, err := ts.srv.registerExprs(ts.ctx, []string{testSessionMatch}, now, false)
	require.Nil(t, err)

	from, err := ts.srv.backfillMatches(ts.ctx, spec, mc, testBase, time.Time{}, 2)
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(3*time.Minute+time.Microsecond), from)
	assert.Equal(t, []string{"auth-4/1"}, ts.getMatchHits(t))

	from, err = ts.srv.backfillMatches(ts.ctx, spec, mc, testBase, testBase.Add(3*time.Minute), 10)
	require.Nil(t, err)
	assert.Equal(t, testBase, from)
	assert.Equal(t, []string{"auth-1/1", "auth-2/1", "auth-4/1"}, ts.getMatchHits(t))

	from, err = ts.srv.backfillMatches(ts.ctx, spec, mc, testBase, time.Time{}, 10)
	require.Nil(t, err)
	assert.Equal(t, testBase, from)
	assert.Equal(t, []string{"auth-1/1", "auth-2/1", "auth-4/1"}, ts.getMatchHits(t))

	store.epoch = "epoch-2"
	from, err = ts.srv.backfillMatches(ts.ctx, spec, mc, testBase, time.Time{}, 10)
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(4*time.Minute+time.Microsecond), from)

	store.epoch = "epoch"
	store.items[4] = newTailAuthItem(4, "auth-0", testBase.Add(4*time.Minute), "sess-1", "fr")
	from, err = ts.srv.backfillMatches(ts.ctx, spec, mc, testBase, time.Time{}, 10)
	require.Nil(t, err)
	assert.Equal(t, testBase.Add(4*time.Minute+time.Microsecond), from)
}

func TestBackfillMatchesRequiredFields(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(time.Hour)

	items := newSessionMatchItems()
	items[3].GetAuthenticationLog().Entry.UserRef = nil
	ts.insertTailItems(t, items...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))
	ts.setLogStore(items[:3]...)

	spec := newSessionMatchSpec()
	mc, err := ts.srv.registerExprs(ts.ctx, []string{testSessionMatch}, now, false)
	require.Nil(t, err)

	from, err := ts.srv.backfillMatches(ts.ctx, spec, mc, testBase, time.Time{}, 3)
	require.Nil(t, err)
	assert.Equal(t, testBase, from)
	assert.Equal(t, []string{"auth-1/1", "auth-2/1"}, ts.getMatchHits(t))

	resp, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: spec,
		From: pbutils.Timestamp(testBase),
		To:   pbutils.Timestamp(testBase.Add(10 * time.Minute)),
	}, now)
	require.Nil(t, err)
	assert.False(t, resp.IsPartial)
	assert.Len(t, resp.Items, 1)
}

func TestBackfillMatchesReset(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(11 * time.Minute)

	items := []*criskv1.ReadLogsResponse_Item{
		newTailAuthItem(1, "auth-3", testBase.Add(6*time.Minute), "sess-1", "fr"),
		newTailAuthItem(2, "auth-4", testBase.Add(7*time.Minute), "sess-1", "fr"),
	}
	ts.insertTailItems(t,
		newTailAuthItem(1, "auth-1", testBase.Add(time.Minute), "sess-1", "fr"),
		newTailAuthItem(2, "auth-2", testBase.Add(2*time.Minute), "sess-1", "fr"))
	ts.insertTailItems(t, items...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))
	ts.setLogStore(items...)

	rule := newTestRule("sessions", newSessionMatchSpec())
	ts.activate(t, rule, testBase)
	require.Nil(t, ts.srv.syncExprs(ts.ctx, []*riskv1.DetectionRule{rule}, now))
	ts.run(t, rule, now)

	assert.Equal(t, testBase.Add(2*time.Minute+time.Microsecond), ts.getRuleState(t, rule.Metadata.Uid).matchFrom)
	assert.Equal(t, []string{"auth-3/1", "auth-4/1"}, ts.getMatchHits(t))

	detections := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, detections, 1)
	events := ts.listEvents(t, detections[0].item.Metadata.Uid)
	require.Len(t, events, 2)
	for _, ev := range events {
		assert.Equal(t, ev.Id, ev.GetAuthenticationLog().GetMetadata().GetId())
	}
}

func TestRunRuleMatchUsers(t *testing.T) {
	now := testBase.Add(11 * time.Minute)
	items := newSessionMatchItems()

	for _, tc := range []struct {
		name   string
		filter *riskv1.DetectionRule_Spec_Condition
		count  int
	}{
		{"match", matchOf(testSessionMatch), 1},
		{"not", notOf(matchOf(testSessionMatch)), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServer(t)
			ts.insertTailItems(t, items...)
			ts.setWatermarks(t, testBase.Add(10*time.Minute))
			ts.setLogStore(items...)

			spec := newSessionMatchSpec()
			spec.Condition = allOf(kindOf(riskv1.Event_AUTHENTICATION), groupOf("devs"), tc.filter)
			rule := newTestRule("sessions", spec)
			ts.activate(t, rule, testBase)
			require.Nil(t, ts.srv.syncExprs(ts.ctx, []*riskv1.DetectionRule{rule}, now))

			ts.run(t, rule, now)
			assert.Equal(t, testBase, ts.getRuleState(t, rule.Metadata.Uid).evaluatedThrough)
			assert.Equal(t, []string{"auth-1/1", "auth-2/1", "auth-4/1"}, ts.getMatchHits(t))

			ts.coreC.users = []*corev1.User{
				{
					Metadata: &metav1.Metadata{
						Uid:  "uid-alice",
						Name: "alice",
					},
					Spec: &corev1.User_Spec{
						Type:   corev1.User_Spec_HUMAN,
						Groups: []string{"devs"},
					},
				},
			}
			require.Nil(t, ts.srv.syncUsers(ts.ctx))

			ts.run(t, rule, now)
			assert.Len(t, ts.getDetections(t, rule.Metadata.Uid), tc.count)
		})
	}
}

func TestPreviewDetectionRuleMatch(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(11 * time.Minute)

	items := newSessionMatchItems()
	ts.insertTailItems(t, items...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))
	store := ts.setLogStore(items[1:]...)

	{
		spec := newSessionMatchSpec()
		spec.Condition = matchOf(`ctx.(`)
		_, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
			Spec: spec,
		}, now)
		assert.True(t, grpcerr.IsInvalidArg(err))
	}

	req := &riskv1.PreviewDetectionRuleRequest{
		Spec: newSessionMatchSpec(),
		From: pbutils.Timestamp(testBase),
		To:   pbutils.Timestamp(testBase.Add(10 * time.Minute)),
	}

	resp, err := ts.srv.previewDetectionRule(ts.ctx, req, now)
	require.Nil(t, err)
	assert.True(t, resp.IsPartial)
	require.Len(t, resp.Items, 1)
	assert.Equal(t, uint32(2), resp.Items[0].Status.GetThreshold().Count)

	store.items[1] = items[0]
	resp, err = ts.srv.previewDetectionRule(ts.ctx, req, now)
	require.Nil(t, err)
	assert.False(t, resp.IsPartial)
	require.Len(t, resp.Items, 1)
	assert.Equal(t, uint32(3), resp.Items[0].Status.GetThreshold().Count)

	require.Nil(t, ts.srv.syncExprs(ts.ctx, nil, now.Add(30*time.Minute)))
	assert.Len(t, ts.srv.exprs, 1)
	assert.Len(t, ts.getMatchHits(t), 3)

	require.Nil(t, ts.srv.syncExprs(ts.ctx, nil, now.Add(2*time.Hour)))
	assert.Len(t, ts.srv.exprs, 0)
	assert.Len(t, ts.getMatchHits(t), 0)

	require.Nil(t, ts.srv.loadExprs(ts.ctx))
	assert.Len(t, ts.srv.exprs, 0)
	mc, err := ts.srv.registerExprs(ts.ctx, []string{testSessionMatch}, now, false)
	require.Nil(t, err)
	assert.Equal(t, uint32(2), mc.maxID)

	require.Nil(t, ts.srv.loadExprs(ts.ctx))
	assert.Equal(t, uint32(2), ts.srv.lastExprID)
	assert.Equal(t, uint32(2), ts.srv.exprs[testSessionMatch].id)
}

func TestGetDetectionEventLogs(t *testing.T) {
	ts := newTestServer(t)
	now := testBase.Add(11 * time.Minute)

	items := newSessionMatchItems()
	ts.insertTailItems(t, items...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))
	store := ts.setLogStore(items...)

	rule := newTestRule("sessions", newSessionMatchSpec())
	ts.activate(t, rule, testBase)
	require.Nil(t, ts.srv.syncExprs(ts.ctx, []*riskv1.DetectionRule{rule}, now))
	ts.run(t, rule, now)

	detections := ts.getDetections(t, rule.Metadata.Uid)
	require.Len(t, detections, 1)
	uid := detections[0].item.Metadata.Uid

	events := ts.listEvents(t, uid)
	require.Len(t, events, 3)
	assert.Equal(t, []string{"auth-1", "auth-2", "auth-4"}, getIDs(events))
	for _, ev := range events {
		assert.Equal(t, ev.Id, ev.GetAuthenticationLog().GetMetadata().GetId())
		assert.Equal(t, "sess-1", ev.GetAuthenticationLog().Entry.SessionRef.Name)
	}

	delete(store.items, 1)
	store.items[2] = newTailAuthItem(2, "auth-0", testBase.Add(2*time.Minute), "sess-1", "fr")
	events = ts.listEvents(t, uid)
	require.Len(t, events, 3)
	assert.Nil(t, events[0].Log)
	assert.Nil(t, events[1].Log)
	assert.NotNil(t, events[2].GetAuthenticationLog())

	store.err = errors.New("unavailable")
	events = ts.listEvents(t, uid)
	require.Len(t, events, 3)
	for _, ev := range events {
		assert.Nil(t, ev.Log)
	}
}

type deadlineTailC struct {
	*fakeTailC
	deadline time.Time
}

func (c *deadlineTailC) GetLogs(ctx context.Context,
	req *criskv1.GetLogsRequest, opts ...grpc.CallOption) (*criskv1.GetLogsResponse, error) {
	c.deadline, _ = ctx.Deadline()
	return c.fakeTailC.GetLogs(ctx, req, opts...)
}

func TestSetEventLogsTimeout(t *testing.T) {
	ts := newTestServer(t)

	items := newSessionMatchItems()
	ts.insertTailItems(t, items...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))
	ts.setLogStore(items...)
	tailC := &deadlineTailC{fakeTailC: ts.tailC}
	ts.srv.tailC = tailC

	events := []*riskv1.Event{getEventRecord(items[0]).ev, getEventRecord(items[3]).ev}
	ts.srv.setEventLogs(ts.ctx, events)
	for _, ev := range events {
		assert.Equal(t, ev.Id, ev.GetAuthenticationLog().GetMetadata().GetId())
	}
	assert.WithinDuration(t, time.Now().Add(eventLogsTimeout), tailC.deadline, 2*time.Second)
}

func TestSetEventLogsByteBudget(t *testing.T) {
	ts := newTestServer(t)

	var items []*criskv1.ReadLogsResponse_Item
	var events []*riskv1.Event
	for i := range 5 {
		item := newTailAccessItem(uint64(i+1), fmt.Sprintf("access-%d", i+1),
			testBase.Add(time.Duration(i)*time.Second), "sess-1")
		item.GetAccessLog().Entry.Info = &corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Mcp{
				Mcp: &corev1.AccessLog_Entry_Info_MCP{
					Name: strings.Repeat("x", 900<<10),
				},
			},
		}
		items = append(items, item)
		events = append(events, getEventRecord(item).ev)
	}
	ts.insertTailItems(t, items...)
	ts.setWatermarks(t, testBase.Add(10*time.Minute))
	ts.setLogStore(items...)

	ts.srv.setEventLogs(ts.ctx, events)

	size, count := 0, 0
	for _, ev := range events {
		size += proto.Size(ev)
		if ev.GetAccessLog() != nil {
			count++
		}
	}
	assert.Equal(t, 3, count)
	assert.Less(t, size, 4<<20)
}
