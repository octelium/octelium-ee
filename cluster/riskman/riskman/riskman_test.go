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
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/apis/rsc/rriskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

var testBase = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

type fakeRiskC struct {
	rriskv1.ResourceServiceClient
	items []*riskv1.Detection
}

func (c *fakeRiskC) ListDetection(ctx context.Context,
	req *rmetav1.ListOptions, opts ...grpc.CallOption) (*riskv1.DetectionList, error) {
	return &riskv1.DetectionList{Items: c.items}, nil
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
	fn func(req *criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error)
}

func (c *fakeTailC) ReadLogs(ctx context.Context,
	req *criskv1.ReadLogsRequest, opts ...grpc.CallOption) (*criskv1.ReadLogsResponse, error) {
	return c.fn(req)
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
	require.Nil(t, ts.srv.insertEvents(ts.ctx, conn, records))
	require.Nil(t, tx.Commit())
}

func (ts *testServer) evaluate(t *testing.T, spec *riskv1.Detection_Spec, lo, hi time.Time) []*match {
	t.Helper()

	ret, err := ts.srv.evaluate(ts.ctx, ts.srv.db, spec, lo, hi, 0)
	require.Nil(t, err, "%+v", err)
	return ret
}

func (ts *testServer) activate(t *testing.T, det *riskv1.Detection, from time.Time) {
	t.Helper()

	require.Nil(t, ts.srv.saveDetectionState(ts.ctx, ts.srv.db, &detectionState{
		uid:              det.Metadata.Uid,
		revision:         getRevision(det.Spec),
		activeFrom:       from,
		evaluatedThrough: from,
	}))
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

func newTestDetection(name string, spec *riskv1.Detection_Spec) *riskv1.Detection {
	return &riskv1.Detection{
		Metadata: &metav1.Metadata{
			Uid:  "uid-" + name,
			Name: name,
		},
		Spec: spec,
	}
}

func newFailureThresholdSpec(min uint64) *riskv1.Detection_Spec {
	return &riskv1.Detection_Spec{
		Severity: riskv1.Severity_HIGH,
		Category: riskv1.Detection_Spec_AUTHENTICATION,
		Interval: minutes(5),
		Filter: &riskv1.EventFilter{
			Kinds:    []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION},
			Outcomes: []riskv1.Event_Outcome{riskv1.Event_FAILURE},
		},
		Type: &riskv1.Detection_Spec_Threshold_{
			Threshold: &riskv1.Detection_Spec_Threshold{
				GroupBy: []riskv1.Event_Field{riskv1.Event_USER},
				Conditions: []*riskv1.Detection_Spec_Threshold_Condition{
					{
						Aggregation: riskv1.Detection_Spec_Threshold_Condition_COUNT,
						Min:         min,
					},
				},
			},
		},
	}
}
