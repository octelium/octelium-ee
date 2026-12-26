// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"fmt"
	"maps"
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSizeInfo(sent, received uint64) *corev1.AccessLog_Entry_Info_HTTP {
	return &corev1.AccessLog_Entry_Info_HTTP{
		Request:  &corev1.AccessLog_Entry_Info_HTTP_Request{BodyBytes: received},
		Response: &corev1.AccessLog_Entry_Info_HTTP_Response{Code: 200, BodyBytes: sent},
	}
}

func newTestSize(at time.Duration, user string, sent, received, tokens uint64) *eventRecord {
	ret := newTestEvent(riskv1.Event_ACCESS, testBase.Add(at), user, riskv1.Event_ALLOWED)
	ret.ev.SentBytes = sent
	ret.ev.ReceivedBytes = received
	ret.ev.Tokens = tokens
	return ret
}

func newSumSpec(measure riskv1.Event_Measure, min uint64) *riskv1.DetectionRule_Spec {
	return &riskv1.DetectionRule_Spec{
		Severity: riskv1.Severity_HIGH,
		Type: &riskv1.DetectionRule_Spec_Threshold_{
			Threshold: &riskv1.DetectionRule_Spec_Threshold{
				GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
				Window:  minutes(5),
				Sums:    []*riskv1.DetectionRule_Spec_Threshold_Sum{newTestSum(measure, min)},
			},
		},
	}
}

func newTestSum(measure riskv1.Event_Measure, min uint64) *riskv1.DetectionRule_Spec_Threshold_Sum {
	return &riskv1.DetectionRule_Spec_Threshold_Sum{
		Measure: measure,
		Min:     min,
	}
}

func (ts *testServer) getSizes(t *testing.T) map[string][3]uint64 {
	t.Helper()

	ret := make(map[string][3]uint64)
	require.Nil(t, queryRows(ts.ctx, ts.srv.db, `SELECT `+eventCols+` FROM event`, nil, func(row rowScanner) error {
		ev, err := scanEvent(row)
		if err != nil {
			return err
		}
		ret[ev.Id] = [3]uint64{ev.SentBytes, ev.ReceivedBytes, ev.Tokens}
		return nil
	}))

	return ret
}

func (ts *testServer) countConnections(t *testing.T) int {
	t.Helper()

	var ret int
	require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM connection_size`).Scan(&ret))
	return ret
}

func TestGetMeasures(t *testing.T) {
	newHTTP := func(sent, received uint64) *corev1.AccessLog_Entry_Info {
		return &corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Http{Http: newSizeInfo(sent, received)},
		}
	}
	newKubernetes := func(typ corev1.AccessLog_Entry_Info_Kubernetes_Type) *corev1.AccessLog_Entry_Info {
		return &corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Kubernetes_{
				Kubernetes: &corev1.AccessLog_Entry_Info_Kubernetes{Type: typ, Http: newSizeInfo(10, 2)},
			},
		}
	}
	newLLM := func(llm *corev1.AccessLog_Entry_Info_LLM) *corev1.AccessLog_Entry_Info {
		llm.Type = corev1.AccessLog_Entry_Info_LLM_COMPLETE
		llm.EstimatedInputTokens = 30
		if llm.Http == nil {
			llm.Http = newSizeInfo(10, 2)
		}
		return &corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Llm{Llm: llm},
		}
	}
	newUsage := func(state corev1.AccessLog_Entry_Info_LLM_Usage_State, total uint64) *corev1.AccessLog_Entry_Info_LLM_Usage {
		return &corev1.AccessLog_Entry_Info_LLM_Usage{State: state, TotalTokens: total}
	}

	for _, tc := range []struct {
		name         string
		info         *corev1.AccessLog_Entry_Info
		isDenied     bool
		expected     [3]uint64
		isCumulative bool
	}{
		{name: "none"},
		{name: "http", info: newHTTP(10, 2), expected: [3]uint64{10, 2, 0}, isCumulative: true},
		{name: "http denied", info: newHTTP(10, 2), isDenied: true},
		{
			name: "http too large", info: newHTTP(math.MaxUint64, riskutils.MaxMeasure+1),
			expected: [3]uint64{riskutils.MaxMeasure, riskutils.MaxMeasure, 0}, isCumulative: true,
		},
		{
			name: "grpc",
			info: &corev1.AccessLog_Entry_Info{
				Type: &corev1.AccessLog_Entry_Info_Grpc{Grpc: &corev1.AccessLog_Entry_Info_GRPC{Http: newSizeInfo(10, 2)}},
			},
			expected: [3]uint64{10, 2, 0}, isCumulative: true,
		},
		{
			name: "kubernetes complete", info: newKubernetes(corev1.AccessLog_Entry_Info_Kubernetes_COMPLETE),
			expected: [3]uint64{10, 2, 0},
		},
		{name: "kubernetes stream start", info: newKubernetes(corev1.AccessLog_Entry_Info_Kubernetes_STREAM_START)},
		{
			name: "kubernetes stream end", info: newKubernetes(corev1.AccessLog_Entry_Info_Kubernetes_STREAM_END),
			expected: [3]uint64{10, 2, 0},
		},
		{
			name: "mcp",
			info: &corev1.AccessLog_Entry_Info{
				Type: &corev1.AccessLog_Entry_Info_Mcp{Mcp: &corev1.AccessLog_Entry_Info_MCP{
					Type: corev1.AccessLog_Entry_Info_MCP_STREAM_END,
					Http: newSizeInfo(10, 2),
				}},
			},
			expected: [3]uint64{10, 2, 0},
		},
		{
			name: "tcp",
			info: &corev1.AccessLog_Entry_Info{
				Type: &corev1.AccessLog_Entry_Info_Tcp{Tcp: &corev1.AccessLog_Entry_Info_TCP{
					Type:      corev1.AccessLog_Entry_Info_TCP_END,
					SentBytes: 10, ReceivedBytes: 2,
				}},
			},
			expected: [3]uint64{10, 2, 0},
		},
		{
			name: "socks5",
			info: &corev1.AccessLog_Entry_Info{
				Type: &corev1.AccessLog_Entry_Info_Socks5{Socks5: &corev1.AccessLog_Entry_Info_SOCKS5{
					Type:      corev1.AccessLog_Entry_Info_SOCKS5_SESSION_END,
					SentBytes: 10, ReceivedBytes: 2,
				}},
			},
			expected: [3]uint64{10, 2, 0},
		},
		{
			name: "llm usage",
			info: newLLM(&corev1.AccessLog_Entry_Info_LLM{
				Source: corev1.AccessLog_Entry_Info_LLM_UPSTREAM, IsUpstreamInvoked: true,
				Usage: newUsage(corev1.AccessLog_Entry_Info_LLM_Usage_COMPLETE, 500),
			}),
			expected: [3]uint64{10, 2, 500},
		},
		{
			name: "llm partial usage",
			info: newLLM(&corev1.AccessLog_Entry_Info_LLM{
				Source: corev1.AccessLog_Entry_Info_LLM_UPSTREAM, IsUpstreamInvoked: true,
				Usage: newUsage(corev1.AccessLog_Entry_Info_LLM_Usage_PARTIAL, 400),
			}),
			expected: [3]uint64{10, 2, 400},
		},
		{
			name: "llm too large usage",
			info: newLLM(&corev1.AccessLog_Entry_Info_LLM{
				Usage: newUsage(corev1.AccessLog_Entry_Info_LLM_Usage_COMPLETE, math.MaxUint64),
			}),
			expected: [3]uint64{10, 2, riskutils.MaxMeasure},
		},
		{
			name: "llm no usage",
			info: newLLM(&corev1.AccessLog_Entry_Info_LLM{
				Source: corev1.AccessLog_Entry_Info_LLM_UPSTREAM, IsUpstreamInvoked: true,
			}),
			expected: [3]uint64{10, 2, 30},
		},
		{
			name: "llm response blocked by a guardrail",
			info: newLLM(&corev1.AccessLog_Entry_Info_LLM{
				Source: corev1.AccessLog_Entry_Info_LLM_OCTELIUM, IsUpstreamInvoked: true,
				Http: &corev1.AccessLog_Entry_Info_HTTP{
					Response: &corev1.AccessLog_Entry_Info_HTTP_Response{Code: 403},
				},
			}),
			expected: [3]uint64{0, 0, 30},
		},
		{
			name: "llm upstream error",
			info: newLLM(&corev1.AccessLog_Entry_Info_LLM{
				Source: corev1.AccessLog_Entry_Info_LLM_UPSTREAM, IsUpstreamInvoked: true,
				Http: &corev1.AccessLog_Entry_Info_HTTP{
					Response: &corev1.AccessLog_Entry_Info_HTTP_Response{Code: 429},
				},
			}),
		},
		{
			name:     "llm cached",
			info:     newLLM(&corev1.AccessLog_Entry_Info_LLM{Source: corev1.AccessLog_Entry_Info_LLM_SEMANTIC_CACHE}),
			expected: [3]uint64{10, 2, 0},
		},
	} {
		log := newTestAccessLog(tc.info)
		log.Entry.Common.ConnectionID = "conn-1"
		if !tc.isDenied {
			log.Entry.Common.Status = corev1.AccessLog_Entry_Common_ALLOWED
		}

		record := getAccessEvent(log)
		require.NotNil(t, record, tc.name)
		assert.Equal(t, tc.expected, [3]uint64{record.ev.SentBytes, record.ev.ReceivedBytes, record.ev.Tokens}, tc.name)
		assert.Equal(t, tc.isCumulative, record.connectionID != "", tc.name)
	}
}

func TestIngestConnectionSizes(t *testing.T) {
	ts := newTestServer(t)
	src := sources[1]

	var seq uint64
	newItem := func(id, connectionID string, sent, received uint64) *criskv1.ReadLogsResponse_Item {
		seq++
		ret := newTailAccessItem(seq, id, testBase.Add(time.Duration(seq)*time.Second), "sess-1")
		entry := ret.GetAccessLog().Entry
		entry.Common.ConnectionID = connectionID
		entry.Info = &corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Http{Http: newSizeInfo(sent, received)},
		}
		return ret
	}
	ingest := func(items ...*criskv1.ReadLogsResponse_Item) {
		t.Helper()
		ts.tailC.fn = func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
			return &criskv1.ReadLogsResponse{Epoch: "epoch", HeadSeq: seq, NextSeq: seq, Items: items}, nil
		}
		_, err := ts.srv.ingestSource(ts.ctx, src, testBase.Add(time.Hour))
		require.Nil(t, err)
	}

	replayed := newItem("stream-1", "conn-1", 100, 50)
	ingest(
		newItem("stream-0", "conn-1", 40, 50),
		replayed,
		newItem("stream-late", "conn-1", 70, 50),
		newItem("stream-2", "conn-1", 160, 50),
		newItem("other-0", "conn-2", 5, 0),
		newItem("plain-0", "", 1000, 10),
		newItem("plain-1", "", 1000, 10),
	)
	require.Nil(t, ts.srv.initDB(ts.ctx))
	ingest(
		replayed,
		newItem("stream-3", "conn-1", 160, 50),
		newItem("stream-4", "conn-1", 1000, 60),
		newItem("other-1", "conn-2", 25, 1),
	)

	assert.Equal(t, map[string][3]uint64{
		"stream-0":    {40, 50, 0},
		"stream-1":    {60, 0, 0},
		"stream-late": {0, 0, 0},
		"stream-2":    {60, 0, 0},
		"stream-3":    {0, 0, 0},
		"stream-4":    {840, 10, 0},
		"other-0":     {5, 0, 0},
		"other-1":     {20, 1, 0},
		"plain-0":     {1000, 10, 0},
		"plain-1":     {1000, 10, 0},
	}, ts.getSizes(t))
	assert.Equal(t, 2, ts.countConnections(t))

	var updatedAt time.Time
	require.Nil(t, ts.srv.db.QueryRow(
		`SELECT updated_at FROM connection_size WHERE connection_id = 'conn-1'`).Scan(&updatedAt))
	assert.Equal(t, testBase.Add(time.Duration(seq-1)*time.Second), updatedAt)

	require.Nil(t, ts.srv.cleanup(ts.ctx, updatedAt.Add(ts.srv.eventRetention)))
	assert.Equal(t, 2, ts.countConnections(t))
	require.Nil(t, ts.srv.cleanup(ts.ctx, updatedAt.Add(ts.srv.eventRetention).Add(time.Microsecond)))
	assert.Equal(t, 1, ts.countConnections(t))
}

func TestThresholdSums(t *testing.T) {
	ts := newTestServer(t)

	ts.insert(t,
		newTestSize(0, "alice", 40, 1, 0),
		newTestSize(time.Minute, "alice", 0, 0, 0),
		newTestSize(2*time.Minute, "alice", 60, 1, 0),
		newTestSize(5*time.Minute, "alice", 40, 1, 7),
		newTestSize(0, "bob", 99, 0, 0),
		newTestSize(5*time.Minute, "bob", 1, 0, 0),
		newTestSize(0, "carol", 0, 1000, 1000),
		newTestSize(time.Minute, "", 1000, 1000, 1000),
	)

	getResults := func(spec *riskv1.DetectionRule_Spec) []string {
		t.Helper()
		var ret []string
		for _, m := range ts.getMatches(t, spec, testBase, testBase.Add(10*time.Minute)) {
			res := m.status.GetThreshold()
			item := fmt.Sprintf("%s:%s:%d", m.refs.userName, m.at.Sub(testBase), res.Count)
			for _, sum := range res.Sums {
				item += fmt.Sprintf(":%s=%d", sum.Measure, sum.Value)
			}
			ret = append(ret, item)
		}
		return ret
	}

	assert.Equal(t, []string{"alice:2m0s:2:SENT_BYTES=100", "alice:5m0s:2:SENT_BYTES=100"},
		getResults(newSumSpec(riskv1.Event_SENT_BYTES, 100)))
	assert.Nil(t, getResults(newSumSpec(riskv1.Event_SENT_BYTES, 101)))
	assert.Equal(t, []string{"carol:0s:1:RECEIVED_BYTES=1000"}, getResults(newSumSpec(riskv1.Event_RECEIVED_BYTES, 4)))
	assert.Equal(t, []string{"carol:0s:1:TOKENS=1000", "alice:5m0s:1:TOKENS=7"},
		getResults(newSumSpec(riskv1.Event_TOKENS, 7)))

	{
		spec := newSumSpec(riskv1.Event_SENT_BYTES, 40)
		spec.GetThreshold().Sums = append(spec.GetThreshold().Sums, newTestSum(riskv1.Event_TOKENS, 7))
		assert.Equal(t, []string{"alice:5m0s:2:SENT_BYTES=100:TOKENS=7"}, getResults(spec))
	}

	{
		spec := newSumSpec(riskv1.Event_SENT_BYTES, 40)
		spec.GetThreshold().MinCount = 2
		assert.Equal(t, []string{"alice:2m0s:2:SENT_BYTES=100", "alice:5m0s:2:SENT_BYTES=100"}, getResults(spec))
		spec.GetThreshold().MinCount = 3
		assert.Nil(t, getResults(spec))
	}

	{
		record := newTestSize(3*time.Minute, "alice", 1, 0, 0)
		record.ev.ServiceRef = testRef("svc-1")
		other := newTestSize(4*time.Minute, "alice", 1, 0, 0)
		other.ev.ServiceRef = testRef("svc-2")
		ts.insert(t, record, other)

		spec := newSumSpec(riskv1.Event_SENT_BYTES, 100)
		spec.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{
			{
				Field: riskv1.Event_SERVICE,
				Min:   2,
			},
		}
		assert.Equal(t, []string{"alice:4m0s:4:SENT_BYTES=102", "alice:5m0s:4:SENT_BYTES=102"}, getResults(spec))
	}

	{
		ts.insert(t,
			newTestSize(8*time.Minute, "dave", riskutils.MaxMeasure, 0, 0),
			newTestSize(9*time.Minute, "dave", riskutils.MaxMeasure, 0, 0))
		assert.Equal(t, []string{
			fmt.Sprintf("dave:8m0s:1:SENT_BYTES=%d", uint64(riskutils.MaxMeasure)),
			fmt.Sprintf("dave:9m0s:2:SENT_BYTES=%d", uint64(riskutils.MaxMeasure)),
		}, getResults(newSumSpec(riskv1.Event_SENT_BYTES, riskutils.MaxMeasure)))
	}
}

func TestRandomSums(t *testing.T) {
	ts := newTestServer(t)
	r := rand.New(rand.NewSource(1))

	events := make(map[string][]*eventRecord)
	var records []*eventRecord
	for range 600 {
		user := fmt.Sprintf("user-%d", r.Intn(4))
		record := newTestSize(time.Duration(r.Intn(7200))*time.Second, user,
			uint64(r.Intn(3)*r.Intn(1000)), 0, uint64(r.Intn(2)*r.Intn(100)))
		records = append(records, record)
		if record.ev.SentBytes > 0 || record.ev.Tokens > 0 {
			events[user] = append(events[user], record)
		}
	}
	ts.insert(t, records...)

	lo, hi := testBase.Add(time.Hour), testBase.Add(2*time.Hour)
	for _, window := range []uint32{1, 5, 30} {
		spec := newSumSpec(riskv1.Event_SENT_BYTES, uint64(window)*500)
		spec.GetThreshold().Window = minutes(window)
		spec.GetThreshold().Sums = append(spec.GetThreshold().Sums, newTestSum(riskv1.Event_TOKENS, uint64(window)*20))

		var expected, actual []string
		for user, items := range events {
			for _, item := range items {
				at := item.ev.CreatedAt.AsTime()
				if at.Before(lo) {
					continue
				}
				var count, sent, tokens uint64
				for _, other := range items {
					if t := other.ev.CreatedAt.AsTime(); !t.After(at) && t.After(at.Add(-time.Duration(window)*time.Minute)) {
						count++
						sent += other.ev.SentBytes
						tokens += other.ev.Tokens
					}
				}
				if sent >= uint64(window)*500 && tokens >= uint64(window)*20 {
					expected = append(expected, fmt.Sprintf("%s:%s:%d:%d:%d", user, at, count, sent, tokens))
				}
			}
		}
		for _, m := range ts.getMatches(t, spec, lo, hi) {
			res := m.status.GetThreshold()
			actual = append(actual, fmt.Sprintf("%s:%s:%d:%d:%d", m.refs.userName, m.at, res.Count,
				res.Sums[0].Value, res.Sums[1].Value))
		}
		assert.NotEmpty(t, expected)
		assert.ElementsMatch(t, expected, actual)
	}
}

func TestSumEvidence(t *testing.T) {
	ts := newTestServer(t)

	var large []string
	var records []*eventRecord
	for i := range 100 {
		record := newTestSize(time.Duration(i)*time.Second, "alice", 1, 0, 0)
		if i%10 == 3 {
			record.ev.SentBytes = 1000
			large = append(large, record.ev.Id)
		}
		records = append(records, record)
	}
	ignored := newTestSize(50*time.Second, "alice", 0, 5000, 0)
	records = append(records, ignored)
	ts.insert(t, records...)

	spec := newSumSpec(riskv1.Event_SENT_BYTES, 10000)
	detections := ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute))
	require.Len(t, detections, 1)
	assert.Equal(t, uint64(10090), detections[0].Status.GetThreshold().Sums[0].Value)

	ids := ts.getEventIDs(detections[0])
	assert.Subset(t, ids, large)
	assert.Contains(t, ids, records[99].ev.Id)
	assert.NotContains(t, ids, ignored.ev.Id)
	assert.LessOrEqual(t, len(ids), maxDetectionEvents+maxFirstEvents)

	spec.GetThreshold().Sums = append(spec.GetThreshold().Sums, newTestSum(riskv1.Event_RECEIVED_BYTES, 1))
	detections = ts.evaluate(t, spec, testBase, testBase.Add(5*time.Minute))
	require.Len(t, detections, 1)
	assert.Contains(t, ts.getEventIDs(detections[0]), ignored.ev.Id)
}

func TestSumFirstEvidence(t *testing.T) {
	ts := newTestServer(t)

	var large []string
	var records []*eventRecord
	add := func(at time.Duration, sent uint64) string {
		record := newTestSize(at, "alice", sent, 0, 0)
		records = append(records, record)
		return record.ev.Id
	}
	for i := range 9 {
		large = append(large, add(time.Duration(i)*time.Second, 1000))
	}
	for i := range 30 {
		add(time.Duration(10+i)*time.Second, 1)
	}
	firstMatch := add(time.Minute, 970)
	for i := range 30 {
		add(30*time.Minute+time.Duration(i)*time.Second, 1000)
	}
	last := add(31*time.Minute, 1)
	ts.insert(t, records...)

	rule := newTestRule("downloads", newSumSpec(riskv1.Event_SENT_BYTES, 10000))
	ts.activate(t, rule, testBase.Add(-time.Minute))
	rows := ts.runUntil(t, rule, testBase.Add(time.Hour))
	require.Len(t, rows, 1)
	assert.Equal(t, testBase.Add(time.Minute), rows[0].item.Status.FirstMatchAt.AsTime())
	assert.Equal(t, testBase.Add(31*time.Minute), rows[0].item.Status.LastMatchAt.AsTime())

	ids := getIDs(rows[0].getEvents())
	assert.Len(t, ids, maxFirstEvents+maxDetectionEvents)
	assert.Equal(t, append(large, firstMatch), ids[:maxFirstEvents])
	assert.Equal(t, last, ids[len(ids)-1])
}

func TestSumLateGroups(t *testing.T) {
	ts := newTestServer(t)
	ts.insert(t, newTestSize(0, "alice", 1, 0, 0), newTestSize(0, "bob", 0, 1, 0), newTestSize(0, "carol", 0, 0, 1))

	spec := newSumSpec(riskv1.Event_SENT_BYTES, 100)
	getGroups := func() []string {
		groups, _, err := ts.srv.getLateGroups(ts.ctx, ts.srv.db, spec, nil,
			testBase.Add(-time.Hour), testBase.Add(time.Minute), testBase.Add(time.Minute))
		require.Nil(t, err)
		return slices.Sorted(maps.Keys(groups))
	}
	assert.Equal(t, []string{`["uid-alice"]`}, getGroups())

	spec.GetThreshold().Sums = append(spec.GetThreshold().Sums, newTestSum(riskv1.Event_TOKENS, 1))
	assert.Equal(t, []string{`["uid-alice"]`, `["uid-carol"]`}, getGroups())
}

func TestSumRuns(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("downloads", newSumSpec(riskv1.Event_SENT_BYTES, 100))
	ts.activate(t, rule, testBase)

	ts.insert(t, newTestSize(time.Minute, "alice", 60, 0, 0), newTestSize(2*time.Minute, "alice", 0, 500, 0))
	assert.Len(t, ts.runUntil(t, rule, testBase.Add(10*time.Minute)), 0)

	ts.insert(t, newTestSize(3*time.Minute, "alice", 40, 0, 0))
	rows := ts.runUntil(t, rule, testBase.Add(11*time.Minute))
	require.Len(t, rows, 1)
	assert.Equal(t, uint32(1), rows[0].item.Status.MatchCount)
	assert.Equal(t, uint64(100), rows[0].item.Status.GetThreshold().Sums[0].Value)
	assert.Equal(t, uint32(2), rows[0].item.Status.GetThreshold().Count)

	uid := rows[0].item.Metadata.Uid
	var sizes []uint64
	for _, ev := range ts.listEvents(t, uid) {
		sizes = append(sizes, ev.SentBytes)
	}
	assert.Equal(t, []uint64{60, 40}, sizes)
	assert.Equal(t, uint64(100), ts.getDetections(t, rule.Metadata.Uid)[0].item.Status.GetThreshold().Sums[0].Value)

	ts.insert(t, newTestSize(4*time.Minute, "alice", 900, 0, 0))
	rows = ts.runUntil(t, rule, testBase.Add(12*time.Minute))
	require.Len(t, rows, 1)
	assert.Equal(t, uid, rows[0].item.Metadata.Uid)
	assert.Equal(t, uint32(2), rows[0].item.Status.MatchCount)
	assert.Equal(t, uint64(1000), rows[0].item.Status.GetThreshold().Sums[0].Value)
}

func TestPreviewSums(t *testing.T) {
	ts := newTestServer(t)
	ts.insert(t, newTestSize(-3*time.Minute, "alice", 60, 0, 0), newTestSize(-2*time.Minute, "alice", 40, 0, 0))
	ts.setWatermarks(t, testBase)

	resp, err := ts.srv.previewDetectionRule(ts.ctx, &riskv1.PreviewDetectionRuleRequest{
		Spec: newSumSpec(riskv1.Event_SENT_BYTES, 100),
	}, testBase)
	require.Nil(t, err)
	require.Len(t, resp.Items, 1)
	assert.Equal(t, uint64(100), resp.Items[0].Status.GetThreshold().Sums[0].Value)
}
