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
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/apis/rsc/rriskv1"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

var testBase = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

type fakeRiskC struct {
	rriskv1.ResourceServiceClient
	items    []*riskv1.DetectionRule
	policies []*riskv1.ResponsePolicy
}

func (c *fakeRiskC) ListDetectionRule(ctx context.Context,
	req *rmetav1.ListOptions, opts ...grpc.CallOption) (*riskv1.DetectionRuleList, error) {
	return &riskv1.DetectionRuleList{Items: c.items}, nil
}

func (c *fakeRiskC) ListResponsePolicy(ctx context.Context,
	req *rmetav1.ListOptions, opts ...grpc.CallOption) (*riskv1.ResponsePolicyList, error) {
	return &riskv1.ResponsePolicyList{Items: c.policies}, nil
}

type fakeCoreC struct {
	rcorev1.ResourceServiceClient
	users []*corev1.User
}

func (c *fakeCoreC) ListUser(ctx context.Context,
	req *rmetav1.ListOptions, opts ...grpc.CallOption) (*corev1.UserList, error) {
	return &corev1.UserList{Items: c.users}, nil
}

type fakeOcteliumC struct {
	octeliumc.ClientInterface
	riskC *fakeRiskC
	coreC *fakeCoreC
}

func (c *fakeOcteliumC) RiskC() rriskv1.ResourceServiceClient {
	return c.riskC
}

func (c *fakeOcteliumC) CoreC() rcorev1.ResourceServiceClient {
	return c.coreC
}

type fakeTailC struct {
	fn     func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error)
	getFn  func(req *criskv1.GetLogsRequest) (*criskv1.GetLogsResponse, error)
	getReq []*criskv1.GetLogsRequest
}

func (c *fakeTailC) ReadLogs(ctx context.Context,
	req *criskv1.ReadLogsRequest, opts ...grpc.CallOption) (*criskv1.ReadLogsResponse, error) {
	return c.fn(req)
}

func (c *fakeTailC) GetLogs(ctx context.Context,
	req *criskv1.GetLogsRequest, opts ...grpc.CallOption) (*criskv1.GetLogsResponse, error) {
	c.getReq = append(c.getReq, req)
	return c.getFn(req)
}

type testServer struct {
	ctx   context.Context
	srv   *Server
	riskC *fakeRiskC
	coreC *fakeCoreC
	tailC *fakeTailC
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()

	db, err := sql.Open("duckdb", "")
	require.Nil(t, err)
	t.Cleanup(func() {
		db.Close()
	})

	ret := &testServer{
		ctx:   context.Background(),
		riskC: &fakeRiskC{},
		coreC: &fakeCoreC{},
		tailC: &fakeTailC{},
	}

	ret.srv = newServer(&fakeOcteliumC{
		riskC: ret.riskC,
		coreC: ret.coreC,
	}, ret.tailC, db)

	ret.srv.celEngine, err = celengine.New(ret.ctx, &celengine.Opts{})
	require.Nil(t, err)
	require.Nil(t, ret.srv.initDB(ret.ctx))

	return ret
}

func testRef(name string) *metav1.ObjectReference {
	return &metav1.ObjectReference{
		Uid:  "uid-" + name,
		Name: name,
	}
}

func newTestEvent(kind riskv1.Event_Kind, ts time.Time, user string, outcome riskv1.Event_Outcome) *eventRecord {
	ev := &riskv1.Event{
		Kind:      kind,
		Id:        utilrand.GetRandomStringCanonical(16),
		CreatedAt: pbutils.Timestamp(ts),
		Outcome:   outcome,
	}

	if user != "" {
		ev.UserRef = testRef(user)
	}

	return &eventRecord{
		ev: ev,
	}
}

func newTestAuth(ts time.Time, user string, outcome riskv1.Event_Outcome, ip string) *eventRecord {
	ret := newTestEvent(riskv1.Event_AUTHENTICATION, ts, user, outcome)
	ret.ev.SourceIP = ip
	return ret
}

func newTestLocatedAuth(ts time.Time, user, country string, lat, lon float64) *eventRecord {
	ret := newTestAuth(ts, user, riskv1.Event_SUCCESS, "203.0.113.1")
	ret.ev.Country = country
	ret.coordinates = &corev1.GeoIP_Coordinates{
		Latitude:  lat,
		Longitude: lon,
	}
	return ret
}

func (ts *testServer) insert(t *testing.T, records ...*eventRecord) {
	t.Helper()

	conn, err := ts.srv.db.Conn(ts.ctx)
	require.Nil(t, err)
	defer conn.Close()

	tx, err := conn.BeginTx(ts.ctx, nil)
	require.Nil(t, err)
	require.Nil(t, ts.srv.insertEvents(ts.ctx, conn, records, ts.srv.lastExprID))
	require.Nil(t, tx.Commit())
}

func (ts *testServer) getMatches(t *testing.T, spec *riskv1.DetectionRule_Spec, lo, hi time.Time) []*match {
	t.Helper()

	require.Nil(t, riskutils.ValidateDetectionRuleSpec(spec))

	c, err := compile(spec, nil, lo, hi)
	require.Nil(t, err)

	rows, err := ts.srv.db.QueryContext(ts.ctx, c.query, c.args...)
	require.Nil(t, err, "%+v", err)
	defer rows.Close()

	var ret []*match
	for rows.Next() {
		m, err := c.scan(rows)
		require.Nil(t, err, "%+v", err)
		ret = append(ret, m)
	}
	require.Nil(t, rows.Err())

	return ret
}

func (ts *testServer) evaluate(t *testing.T, spec *riskv1.DetectionRule_Spec, lo, hi time.Time) []*riskv1.Detection {
	t.Helper()

	require.Nil(t, riskutils.ValidateDetectionRuleSpec(spec))

	m := newMerger(newTestRule("rule", spec), "", maxPreviewDetections, nil)
	require.Nil(t, ts.srv.evaluate(ts.ctx, ts.srv.db, spec, nil, nil, lo, hi, m))
	require.Nil(t, ts.srv.setEvents(ts.ctx, ts.srv.db, spec, nil, m.changed))

	var ret []*riskv1.Detection
	for _, det := range m.changed {
		ret = append(ret, det.item)
	}

	return ret
}

func (ts *testServer) activate(t *testing.T, rule *riskv1.DetectionRule, from time.Time) {
	t.Helper()

	require.Nil(t, ts.srv.withTx(ts.ctx, func(tx *sql.Tx) error {
		return saveRuleState(ts.ctx, tx, &ruleState{
			uid:              rule.Metadata.Uid,
			revision:         getRevision(rule.Spec),
			activeFrom:       from,
			evaluatedThrough: from,
		})
	}))
}

func (ts *testServer) run(t *testing.T, rule *riskv1.DetectionRule, now time.Time) {
	t.Helper()

	_, err := ts.srv.prepareAndRunRule(ts.ctx, rule, now)
	require.Nil(t, err, "%+v", err)
}

func (ts *testServer) getRuleState(t *testing.T, uid string) *ruleState {
	t.Helper()

	ret, err := getRuleState(ts.ctx, ts.srv.db, uid)
	require.Nil(t, err)
	return ret
}

func (ts *testServer) getDetections(t *testing.T, ruleUID string) []*detection {
	t.Helper()

	ret, err := listDetections(ts.ctx, ts.srv.db, `rule_uid = ? ORDER BY first_match_at, uid`, []any{ruleUID})
	require.Nil(t, err)
	return ret
}

func getDetectionRef(det *detection) *metav1.ObjectReference {
	return &metav1.ObjectReference{
		Uid:             det.item.Metadata.Uid,
		ResourceVersion: det.item.Metadata.ResourceVersion,
	}
}

func getEventIDs(det *riskv1.Detection) []string {
	var ret []string
	for _, ev := range det.Status.Events {
		ret = append(ret, ev.Id)
	}

	return ret
}

func getGroupBy(det *riskv1.Detection, field riskv1.Event_Field) string {
	for _, item := range det.Status.GroupBy {
		if item.Field == field {
			return item.Value
		}
	}

	return ""
}

func (ts *testServer) setWatermarks(t *testing.T, watermark time.Time) {
	t.Helper()

	tx, err := ts.srv.db.BeginTx(ts.ctx, nil)
	require.Nil(t, err)
	for _, src := range sources {
		require.Nil(t, ts.srv.saveSourceState(ts.ctx, tx, &sourceState{
			kind:      src.kind,
			exists:    true,
			epoch:     "epoch",
			watermark: watermark,
		}))
	}
	require.Nil(t, tx.Commit())
}

func minutes(arg uint32) *metav1.Duration {
	return &metav1.Duration{
		Type: &metav1.Duration_Minutes{
			Minutes: arg,
		},
	}
}

func newTestRule(name string, spec *riskv1.DetectionRule_Spec) *riskv1.DetectionRule {
	return &riskv1.DetectionRule{
		Metadata: &metav1.Metadata{
			Uid:             "uid-" + name,
			Name:            name,
			ResourceVersion: "version-" + name,
		},
		Spec: spec,
	}
}

func allOf(items ...*riskv1.EventFilter) *riskv1.EventFilter {
	return &riskv1.EventFilter{
		Type: &riskv1.EventFilter_All_{
			All: &riskv1.EventFilter_All{Of: items},
		},
	}
}

func anyOf(items ...*riskv1.EventFilter) *riskv1.EventFilter {
	return &riskv1.EventFilter{
		Type: &riskv1.EventFilter_Any_{
			Any: &riskv1.EventFilter_Any{Of: items},
		},
	}
}

func notOf(item *riskv1.EventFilter) *riskv1.EventFilter {
	return &riskv1.EventFilter{
		Type: &riskv1.EventFilter_Not{Not: item},
	}
}

func kindOf(arg riskv1.Event_Kind) *riskv1.EventFilter {
	return &riskv1.EventFilter{
		Type: &riskv1.EventFilter_Kind{Kind: arg},
	}
}

func outcomeOf(arg riskv1.Event_Outcome) *riskv1.EventFilter {
	return &riskv1.EventFilter{
		Type: &riskv1.EventFilter_Outcome{Outcome: arg},
	}
}

func networkOf(arg string) *riskv1.EventFilter {
	return &riskv1.EventFilter{
		Type: &riskv1.EventFilter_SourceNetwork{SourceNetwork: arg},
	}
}

func userOf(name string) *riskv1.EventFilter {
	return &riskv1.EventFilter{
		Type: &riskv1.EventFilter_UserRef{UserRef: testRef(name)},
	}
}

func groupOf(name string) *riskv1.EventFilter {
	return &riskv1.EventFilter{
		Type: &riskv1.EventFilter_GroupRef{GroupRef: testRef(name)},
	}
}

func newAuthFilter(outcome riskv1.Event_Outcome) *riskv1.EventFilter {
	return allOf(kindOf(riskv1.Event_AUTHENTICATION), outcomeOf(outcome))
}

func newFailureThresholdSpec(min uint32) *riskv1.DetectionRule_Spec {
	return &riskv1.DetectionRule_Spec{
		Severity:          riskv1.Severity_HIGH,
		MitreTechniqueIDs: []string{"T1110.001"},
		Filter:            newAuthFilter(riskv1.Event_FAILURE),
		Type: &riskv1.DetectionRule_Spec_Threshold_{
			Threshold: &riskv1.DetectionRule_Spec_Threshold{
				GroupBy:  []riskv1.Event_Field{riskv1.Event_USER},
				MinCount: min,
				Window:   minutes(5),
			},
		},
	}
}
