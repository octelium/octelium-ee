// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"testing"
	"time"

	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type testVisibility struct {
	*testServer
	now      time.Time
	high     *riskv1.DetectionRule
	critical *riskv1.DetectionRule
	low      *riskv1.DetectionRule
	items    map[string]*detection
	names    map[string]string
}

func newTestVisibility(t *testing.T) *testVisibility {
	t.Helper()

	ret := &testVisibility{
		testServer: newTestServer(t),
		now:        testBase.Add(48 * time.Hour),
		high:       newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil),
		critical:   newEntityRule("critical", riskv1.Severity_CRITICAL, riskv1.EntityRisk_USER, nil),
		low:        newTestRule("low", newFailureThresholdSpec(3)),
		items:      make(map[string]*detection),
		names:      make(map[string]string),
	}

	ret.high.Metadata.DisplayName = "High rule"
	ret.high.Spec.MitreTechniqueIDs = []string{"T1110.001", "T1078"}
	ret.critical.Spec.MitreTechniqueIDs = []string{"T1078"}
	ret.low.Spec.Severity = riskv1.Severity_LOW
	ret.low.Spec.MitreTechniqueIDs = nil
	ret.riskC.items = []*riskv1.DetectionRule{ret.high, ret.critical, ret.low}

	alice := &corev1.User{
		Metadata: &metav1.Metadata{
			Uid: "uid-alice", Name: "alice", DisplayName: "Alice Smith", PicURL: "https://example.com/alice.png",
		},
		Spec: &corev1.User_Spec{},
	}
	ret.coreC.users = []*corev1.User{alice, {Metadata: &metav1.Metadata{Uid: "uid-bob", Name: "bob"}, Spec: &corev1.User_Spec{}}}
	require.Nil(t, ret.srv.syncUsers(ret.ctx))

	add := func(name string, arg *testDetection) *detection {
		det := ret.insertDetection(t, arg)
		ret.items[name] = det
		ret.names[det.item.Metadata.Uid] = name
		return det
	}

	add("stale", &testDetection{rule: ret.high, userUID: "uid-alice", userName: "alice", at: testBase})
	add("fresh", &testDetection{rule: ret.critical, userUID: "uid-alice", userName: "alice", at: ret.now.Add(-time.Hour)})
	add("low", &testDetection{rule: ret.low, userUID: "uid-bob", userName: "bob", at: ret.now.Add(-2 * time.Hour)})
	add("retired", &testDetection{
		rule: ret.high, userUID: "uid-bob", userName: "bob", at: ret.now.Add(-3 * time.Hour), isRetired: true,
	})
	add("closed", &testDetection{rule: ret.high, userUID: "uid-bob", userName: "bob", at: ret.now.Add(-4 * time.Hour)})

	ctx := ret.newActorCtx(t)
	triage := func(name string, at time.Time, req *riskv1.TriageDetectionRequest) {
		req.DetectionRefs = []*metav1.ObjectReference{getDetectionRef(ret.getRow(t, ret.items[name].item.Metadata.Uid))}
		_, err := ret.srv.triageDetection(ctx, req, at)
		require.Nil(t, err, "%+v", err)
	}

	triage("closed", ret.now.Add(-4*time.Hour).Add(10*time.Minute), &riskv1.TriageDetectionRequest{
		Status:      riskv1.Detection_Status_Triage_INVESTIGATING,
		AssigneeRef: &metav1.ObjectReference{Name: "alice"},
	})
	triage("closed", ret.now.Add(-4*time.Hour).Add(30*time.Minute), &riskv1.TriageDetectionRequest{
		Status:  riskv1.Detection_Status_Triage_CLOSED,
		Verdict: riskv1.Detection_Status_Triage_FALSE_POSITIVE,
		Reason:  "noise",
	})
	triage("low", ret.now.Add(-2*time.Hour).Add(30*time.Minute), &riskv1.TriageDetectionRequest{
		Status: riskv1.Detection_Status_Triage_INVESTIGATING,
	})

	manual, err := ret.srv.createDetection(ctx, &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"},
		Severity:  riskv1.Severity_MEDIUM,
		Reason:    "suspicious",
	}, ret.now.Add(-30*time.Minute))
	require.Nil(t, err, "%+v", err)
	ret.items["manual"] = ret.getRow(t, manual.Metadata.Uid)
	ret.names[manual.Metadata.Uid] = "manual"

	for _, query := range []string{
		`UPDATE detection SET service_uid = 'uid-svc', service_name = 'svc.default', source_ip = '203.0.113.7' WHERE rule_uid = $1`,
		`UPDATE detection SET match_count = 5 WHERE rule_uid = $1 AND triage_status = 3`,
		`UPDATE detection SET responses = ''::BLOB WHERE rule_uid = $1 AND triage_status = 3`,
	} {
		_, err := ret.srv.db.Exec(query, ret.high.Metadata.Uid)
		require.Nil(t, err, "%+v", err)
	}

	return ret
}

func (ts *testVisibility) getNames(items []*riskv1.Detection) []string {
	ret := []string{}
	for _, item := range items {
		ret = append(ret, ts.names[item.Metadata.Uid])
	}

	return ret
}

func TestGetDetectionSummary(t *testing.T) {
	ts := newTestVisibility(t)

	resp, err := ts.srv.getDetectionSummary(ts.ctx, &vriskv1.GetDetectionSummaryRequest{}, ts.now)
	require.Nil(t, err, "%+v", err)
	assert.True(t, pbutils.IsEqual(&vriskv1.GetDetectionSummaryResponse{
		TotalNumber:              6,
		TotalActive:              3,
		TotalExpired:             1,
		TotalClosed:              1,
		TotalRetired:             1,
		TotalSeverityLow:         1,
		TotalSeverityMedium:      1,
		TotalSeverityHigh:        3,
		TotalSeverityCritical:    1,
		TotalTriageOpen:          3,
		TotalTriageInvestigating: 2,
		TotalTriageClosed:        1,
		TotalTruePositive:        1,
		TotalFalsePositive:       1,
		TotalConfirmed:           1,
		TotalOpenHigh:            2,
		TotalOpenCritical:        1,
		TotalUnassigned:          4,
		TotalStale:               1,
		OldestOpenAt:             pbutils.Timestamp(testBase),
		TotalManual:              1,
		TotalResponded:           1,
		TotalMatch:               10,
		TotalDetectionRule:       3,
		TotalUser:                2,
		TotalService:             1,
		TotalSourceIP:            1,
		TotalMitreTechnique:      2,
		TriageTime: &vriskv1.TimeDistribution{
			Count: 2, AverageSeconds: 1200, P50Seconds: 1200, P90Seconds: 1680, MaxSeconds: 1800,
		},
		CloseTime: &vriskv1.TimeDistribution{
			Count: 1, AverageSeconds: 1800, P50Seconds: 1800, P90Seconds: 1800, MaxSeconds: 1800,
		},
	}, resp), "%+v", resp)

	resp, err = ts.srv.getDetectionSummary(ts.ctx, &vriskv1.GetDetectionSummaryRequest{
		Common: &vmetav1.CommonSummaryOptions{
			From:        pbutils.Timestamp(ts.now.Add(-24 * time.Hour)),
			To:          pbutils.Timestamp(ts.now),
			CompareFrom: pbutils.Timestamp(ts.now.Add(-48 * time.Hour)),
			CompareTo:   pbutils.Timestamp(ts.now.Add(-24 * time.Hour)),
		},
		StaleAfter: minutes(90),
	}, ts.now)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, uint64(5), resp.TotalNumber)
	assert.Equal(t, uint64(1), resp.TotalStale)
	require.NotNil(t, resp.Previous)
	assert.Equal(t, uint64(1), resp.Previous.TotalNumber)
	assert.Equal(t, uint64(1), resp.Previous.TotalSeverityHigh)
	assert.Nil(t, resp.Previous.TriageTime)
	assert.Nil(t, resp.Previous.Previous)

	for _, tc := range []struct {
		req   *vriskv1.GetDetectionSummaryRequest
		count uint64
	}{
		{req: &vriskv1.GetDetectionSummaryRequest{DetectionRuleRef: &metav1.ObjectReference{Name: "high"}}, count: 3},
		{req: &vriskv1.GetDetectionSummaryRequest{UserRef: testRef("alice")}, count: 3},
		{req: &vriskv1.GetDetectionSummaryRequest{ServiceRef: testRef("svc")}, count: 3},
		{req: &vriskv1.GetDetectionSummaryRequest{SessionRef: testRef("sess")}, count: 0},
		{req: &vriskv1.GetDetectionSummaryRequest{Severities: []riskv1.Severity{riskv1.Severity_LOW}}, count: 1},
		{req: &vriskv1.GetDetectionSummaryRequest{
			TriageStatuses: []riskv1.Detection_Status_Triage_Status{riskv1.Detection_Status_Triage_OPEN},
		}, count: 3},
	} {
		resp, err := ts.srv.getDetectionSummary(ts.ctx, tc.req, ts.now)
		require.Nil(t, err, "%+v", err)
		assert.Equal(t, tc.count, resp.TotalNumber, "%+v", tc.req)
	}

	for _, req := range []*vriskv1.GetDetectionSummaryRequest{
		{Common: &vmetav1.CommonSummaryOptions{From: pbutils.Timestamp(ts.now), To: pbutils.Timestamp(testBase)}},
		{Common: &vmetav1.CommonSummaryOptions{To: &timestamppb.Timestamp{Nanos: -1}}},
		{Common: &vmetav1.CommonSummaryOptions{CompareTo: &timestamppb.Timestamp{Nanos: -1}}},
		{UserRef: &metav1.ObjectReference{Kind: ucorev1.KindSession, Name: "alice"}},
		{Severities: []riskv1.Severity{100}},
	} {
		_, err := ts.srv.getDetectionSummary(ts.ctx, req, ts.now)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", req)
	}
}

func TestGetDetectionSummaryEmpty(t *testing.T) {
	ts := newTestServer(t)

	resp, err := ts.srv.getDetectionSummary(ts.ctx, &vriskv1.GetDetectionSummaryRequest{}, testBase)
	require.Nil(t, err, "%+v", err)
	assert.True(t, pbutils.IsEqual(&vriskv1.GetDetectionSummaryResponse{}, resp), "%+v", resp)

	riskResp, err := ts.srv.getEntityRiskSummary(ts.ctx, testBase)
	require.Nil(t, err, "%+v", err)
	assert.True(t, pbutils.IsEqual(&vriskv1.GetEntityRiskSummaryResponse{}, riskResp), "%+v", riskResp)
}

func TestVisibilityListDetection(t *testing.T) {
	ts := newTestVisibility(t)

	for _, tc := range []struct {
		name  string
		req   *vriskv1.ListDetectionOptions
		names []string
	}{
		{name: "all", req: &vriskv1.ListDetectionOptions{},
			names: []string{"manual", "fresh", "low", "retired", "closed", "stale"}},
		{name: "query user", req: &vriskv1.ListDetectionOptions{Common: &vmetav1.CommonListOptions{Query: " BOB "}},
			names: []string{"low", "retired", "closed"}},
		{name: "query rule", req: &vriskv1.ListDetectionOptions{Common: &vmetav1.CommonListOptions{Query: "critical"}},
			names: []string{"fresh"}},
		{name: "query IP", req: &vriskv1.ListDetectionOptions{Common: &vmetav1.CommonListOptions{Query: "203.0.113"}},
			names: []string{"retired", "closed", "stale"}},
		{name: "query wildcard", req: &vriskv1.ListDetectionOptions{Common: &vmetav1.CommonListOptions{Query: "%"}},
			names: []string{}},
		{name: "query uid", req: &vriskv1.ListDetectionOptions{
			Common: &vmetav1.CommonListOptions{Query: ts.items["fresh"].item.Metadata.Uid},
		}, names: []string{"fresh"}},
		{name: "window", req: &vriskv1.ListDetectionOptions{Common: &vmetav1.CommonListOptions{
			From: pbutils.Timestamp(ts.now.Add(-3 * time.Hour)),
			To:   pbutils.Timestamp(ts.now.Add(-time.Hour)),
		}}, names: []string{"low", "retired"}},
		{name: "assignee", req: &vriskv1.ListDetectionOptions{AssigneeRef: testRef("alice")}, names: []string{"closed"}},
		{name: "unassigned", req: &vriskv1.ListDetectionOptions{IsUnassigned: true},
			names: []string{"fresh", "low", "retired", "stale"}},
		{name: "manual", req: &vriskv1.ListDetectionOptions{Origin: vriskv1.ListDetectionOptions_MANUAL},
			names: []string{"manual"}},
		{name: "from rule", req: &vriskv1.ListDetectionOptions{Origin: vriskv1.ListDetectionOptions_DETECTION_RULE},
			names: []string{"fresh", "low", "retired", "closed", "stale"}},
		{name: "level", req: &vriskv1.ListDetectionOptions{MinLevel: corev1.RiskState_HIGH}, names: []string{"fresh"}},
		{name: "stale", req: &vriskv1.ListDetectionOptions{IsStale: true}, names: []string{"stale"}},
		{name: "stale after", req: &vriskv1.ListDetectionOptions{IsStale: true, StaleAfter: minutes(90)},
			names: []string{"retired", "stale"}},
		{name: "responded", req: &vriskv1.ListDetectionOptions{
			IsResponded: true, States: []riskv1.Detection_Status_State{riskv1.Detection_Status_ACTIVE},
		}, names: []string{}},
		{name: "confidence", req: &vriskv1.ListDetectionOptions{MinConfidence: 1}, names: []string{}},
		{name: "page", req: &vriskv1.ListDetectionOptions{Common: &vmetav1.CommonListOptions{ItemsPerPage: 4, Page: 1}},
			names: []string{"closed", "stale"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			itemList, err := ts.srv.doListDetection(ts.ctx, tc.req, ts.now)
			require.Nil(t, err, "%+v", err)
			assert.Equal(t, tc.names, ts.getNames(itemList.Items))
		})
	}

	for _, tc := range []struct {
		name  string
		req   *vriskv1.ListDetectionOptions
		first string
	}{
		{name: "score", first: "fresh", req: &vriskv1.ListDetectionOptions{OrderBy: &vriskv1.ListDetectionOptions_OrderBy{
			Type: vriskv1.ListDetectionOptions_OrderBy_SCORE, Mode: vmetav1.CommonListOptions_OrderBy_DESC,
		}}},
		{name: "severity", first: "low", req: &vriskv1.ListDetectionOptions{OrderBy: &vriskv1.ListDetectionOptions_OrderBy{
			Type: vriskv1.ListDetectionOptions_OrderBy_SEVERITY,
		}}},
		{name: "matches", first: "closed", req: &vriskv1.ListDetectionOptions{OrderBy: &vriskv1.ListDetectionOptions_OrderBy{
			Type: vriskv1.ListDetectionOptions_OrderBy_MATCH_COUNT, Mode: vmetav1.CommonListOptions_OrderBy_DESC,
		}}},
		{name: "first match", first: "stale", req: &vriskv1.ListDetectionOptions{OrderBy: &vriskv1.ListDetectionOptions_OrderBy{
			Type: vriskv1.ListDetectionOptions_OrderBy_FIRST_MATCH_AT, Mode: vmetav1.CommonListOptions_OrderBy_ASC,
		}}},
		{name: "name", first: "fresh", req: &vriskv1.ListDetectionOptions{Common: &vmetav1.CommonListOptions{
			OrderBy: &vmetav1.CommonListOptions_OrderBy{Type: vmetav1.CommonListOptions_OrderBy_NAME},
		}}},
	} {
		t.Run("order by "+tc.name, func(t *testing.T) {
			itemList, err := ts.srv.doListDetection(ts.ctx, tc.req, ts.now)
			require.Nil(t, err, "%+v", err)
			require.Len(t, itemList.Items, 6)
			assert.Equal(t, tc.first, ts.getNames(itemList.Items)[0])
		})
	}

	for _, req := range []*vriskv1.ListDetectionOptions{
		{Origin: 100},
		{MinLevel: 100},
		{OrderBy: &vriskv1.ListDetectionOptions_OrderBy{Type: 100}},
		{Common: &vmetav1.CommonListOptions{Query: string(make([]byte, 101))}},
	} {
		_, err := ts.srv.doListDetection(ts.ctx, req, ts.now)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", req)
	}
}

func TestVisibilityEntityRisk(t *testing.T) {
	ts := newTestServer(t)

	high := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	critical := newEntityRule("critical", riskv1.Severity_CRITICAL, riskv1.EntityRisk_USER, nil)
	medium := newEntityRule("medium", riskv1.Severity_MEDIUM, riskv1.EntityRisk_SESSION, nil)

	for _, arg := range []*testDetection{
		{rule: high, userUID: "uid-alice", userName: "alice", at: testBase},
		{rule: critical, userUID: "uid-alice", userName: "alice", at: testBase.Add(time.Minute)},
		{rule: high, userUID: "uid-bob", userName: "bob", at: testBase},
		{rule: medium, userUID: "uid-alice", userName: "alice", sessUID: "uid-sess", sessName: "sess", at: testBase},
	} {
		ts.insertDetection(t, arg)
	}

	now := testBase.Add(time.Hour)

	resp, err := ts.srv.getEntityRiskSummary(ts.ctx, now)
	require.Nil(t, err, "%+v", err)
	assert.True(t, pbutils.IsEqual(&vriskv1.GetEntityRiskSummaryResponse{
		TotalNumber:        3,
		TotalUser:          2,
		TotalSession:       1,
		TotalLevelMedium:   1,
		TotalLevelHigh:     1,
		TotalLevelCritical: 1,
		MaxScore:           99,
		TotalDetection:     4,
	}, resp), "%+v", resp)

	for _, tc := range []struct {
		name string
		req  *vriskv1.ListEntityRiskOptions
		uids []string
	}{
		{name: "all", req: &vriskv1.ListEntityRiskOptions{}, uids: []string{"uid-alice", "uid-bob", "uid-sess"}},
		{name: "kind", req: &vriskv1.ListEntityRiskOptions{Kind: riskv1.EntityRisk_SESSION}, uids: []string{"uid-sess"}},
		{name: "level", req: &vriskv1.ListEntityRiskOptions{MinLevel: corev1.RiskState_HIGH}, uids: []string{"uid-alice", "uid-bob"}},
		{name: "query entity", req: &vriskv1.ListEntityRiskOptions{Common: &vmetav1.CommonListOptions{Query: "BOB"}},
			uids: []string{"uid-bob"}},
		{name: "query user", req: &vriskv1.ListEntityRiskOptions{Common: &vmetav1.CommonListOptions{Query: "alice"}},
			uids: []string{"uid-alice", "uid-sess"}},
		{name: "rule", req: &vriskv1.ListEntityRiskOptions{DetectionRuleRef: &metav1.ObjectReference{Name: "high"}},
			uids: []string{"uid-alice", "uid-bob"}},
		{name: "rule and kind", req: &vriskv1.ListEntityRiskOptions{
			DetectionRuleRef: &metav1.ObjectReference{Name: "high"}, Kind: riskv1.EntityRisk_SESSION,
		}, uids: nil},
		{name: "lowest scores", req: &vriskv1.ListEntityRiskOptions{OrderBy: &vriskv1.ListEntityRiskOptions_OrderBy{
			Type: vriskv1.ListEntityRiskOptions_OrderBy_SCORE,
		}}, uids: []string{"uid-sess", "uid-bob", "uid-alice"}},
		{name: "contributions", req: &vriskv1.ListEntityRiskOptions{OrderBy: &vriskv1.ListEntityRiskOptions_OrderBy{
			Type: vriskv1.ListEntityRiskOptions_OrderBy_CONTRIBUTION_COUNT, Mode: vmetav1.CommonListOptions_OrderBy_DESC,
		}}, uids: []string{"uid-alice", "uid-bob", "uid-sess"}},
		{name: "page", req: &vriskv1.ListEntityRiskOptions{Common: &vmetav1.CommonListOptions{Page: 1, ItemsPerPage: 2}},
			uids: []string{"uid-sess"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			itemList, err := ts.srv.doListEntityRisk(ts.ctx, tc.req, now)
			require.Nil(t, err, "%+v", err)

			var uids []string
			for _, item := range itemList.Items {
				uids = append(uids, item.EntityRef.Uid)
			}
			assert.Equal(t, tc.uids, uids)
		})
	}

	itemList, err := ts.srv.doListEntityRisk(ts.ctx, &vriskv1.ListEntityRiskOptions{
		DetectionRuleRef: &metav1.ObjectReference{Name: "high"},
	}, now)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, uint32(99), itemList.Items[0].Score)
	assert.Equal(t, uint32(2), itemList.Items[0].ContributionCount)

	for _, req := range []*vriskv1.ListEntityRiskOptions{
		{DetectionRuleRef: &metav1.ObjectReference{}},
		{Kind: 100},
		{MinLevel: 100},
		{OrderBy: &vriskv1.ListEntityRiskOptions_OrderBy{Type: 100}},
	} {
		_, err := ts.srv.doListEntityRisk(ts.ctx, req, now)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", req)
	}
}

func getDataPointSum(items []*vriskv1.GetDataPointResponse_DataPoint) int64 {
	var ret int64
	for _, item := range items {
		ret += item.Count
	}

	return ret
}

func TestGetDetectionDataPoint(t *testing.T) {
	ts := newTestVisibility(t)

	from := pbutils.Timestamp(testBase.Add(-time.Hour))
	to := pbutils.Timestamp(ts.now)

	resp, err := ts.srv.getDetectionDataPoint(ts.ctx, &vriskv1.GetDetectionDataPointRequest{}, ts.now)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, int64(5), getDataPointSum(resp.Datapoints))
	assert.Empty(t, resp.Series)
	for i := 1; i < len(resp.Datapoints); i++ {
		assert.Equal(t, 15*time.Minute, resp.Datapoints[i].Timestamp.AsTime().Sub(resp.Datapoints[i-1].Timestamp.AsTime()))
	}

	for _, tc := range []struct {
		name   string
		req    *vriskv1.GetDetectionDataPointRequest
		total  int64
		series map[string]int64
	}{
		{name: "severity", req: &vriskv1.GetDetectionDataPointRequest{GroupBy: vriskv1.GetDetectionDataPointRequest_SEVERITY},
			total: 6, series: map[string]int64{"HIGH": 3, "CRITICAL": 1, "MEDIUM": 1, "LOW": 1}},
		{name: "state", req: &vriskv1.GetDetectionDataPointRequest{GroupBy: vriskv1.GetDetectionDataPointRequest_STATE},
			total: 6, series: map[string]int64{"ACTIVE": 3, "RETIRED": 1, "EXPIRED": 1, "CLOSED": 1}},
		{name: "triage", req: &vriskv1.GetDetectionDataPointRequest{GroupBy: vriskv1.GetDetectionDataPointRequest_TRIAGE_STATUS},
			total: 6, series: map[string]int64{"OPEN": 3, "INVESTIGATING": 2, "CLOSED": 1}},
		{name: "verdict", req: &vriskv1.GetDetectionDataPointRequest{GroupBy: vriskv1.GetDetectionDataPointRequest_VERDICT},
			total: 6, series: map[string]int64{"VERDICT_UNSET": 4, "FALSE_POSITIVE": 1, "TRUE_POSITIVE": 1}},
		{name: "rule", req: &vriskv1.GetDetectionDataPointRequest{GroupBy: vriskv1.GetDetectionDataPointRequest_DETECTION_RULE},
			total: 6, series: map[string]int64{ts.high.Metadata.Uid: 3, ts.critical.Metadata.Uid: 1, ts.low.Metadata.Uid: 1}},
		{name: "user", req: &vriskv1.GetDetectionDataPointRequest{GroupBy: vriskv1.GetDetectionDataPointRequest_USER},
			total: 6, series: map[string]int64{"uid-alice": 3, "uid-bob": 3}},
		{name: "technique", req: &vriskv1.GetDetectionDataPointRequest{GroupBy: vriskv1.GetDetectionDataPointRequest_MITRE_TECHNIQUE},
			total: 6, series: map[string]int64{"T1078": 4, "T1110.001": 3}},
		{name: "triaged", req: &vriskv1.GetDetectionDataPointRequest{
			GroupBy: vriskv1.GetDetectionDataPointRequest_SEVERITY, Basis: vriskv1.GetDetectionDataPointRequest_TRIAGED_AT,
		}, total: 3, series: map[string]int64{"HIGH": 1, "LOW": 1, "MEDIUM": 1}},
		{name: "closed", req: &vriskv1.GetDetectionDataPointRequest{
			GroupBy: vriskv1.GetDetectionDataPointRequest_VERDICT, Basis: vriskv1.GetDetectionDataPointRequest_CLOSED_AT,
		}, total: 1, series: map[string]int64{"FALSE_POSITIVE": 1}},
		{name: "filtered", req: &vriskv1.GetDetectionDataPointRequest{
			GroupBy: vriskv1.GetDetectionDataPointRequest_USER, DetectionRuleRef: &metav1.ObjectReference{Name: "high"},
		}, total: 3, series: map[string]int64{"uid-alice": 1, "uid-bob": 2}},
		{name: "limited", req: &vriskv1.GetDetectionDataPointRequest{
			GroupBy: vriskv1.GetDetectionDataPointRequest_SEVERITY, LimitSeries: 1,
		}, total: 6, series: map[string]int64{"HIGH": 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.req.From, tc.req.To = from, to
			resp, err := ts.srv.getDetectionDataPoint(ts.ctx, tc.req, ts.now)
			require.Nil(t, err, "%+v", err)
			assert.Equal(t, tc.total, getDataPointSum(resp.Datapoints))

			series := make(map[string]int64)
			for _, item := range resp.Series {
				series[item.Key] = item.Total
				assert.Equal(t, item.Total, getDataPointSum(item.Datapoints))
				assert.Len(t, item.Datapoints, len(resp.Datapoints))
			}
			assert.Equal(t, tc.series, series)
		})
	}

	resp, err = ts.srv.getDetectionDataPoint(ts.ctx, &vriskv1.GetDetectionDataPointRequest{
		From: from, To: to, GroupBy: vriskv1.GetDetectionDataPointRequest_DETECTION_RULE,
	}, ts.now)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, "high", resp.Series[0].DisplayName)

	for _, req := range []*vriskv1.GetDetectionDataPointRequest{
		{GroupBy: 100},
		{Basis: 100},
		{From: to, To: from},
		{From: from, To: to, Interval: &metav1.Duration{Type: &metav1.Duration_Seconds{Seconds: 1}}},
		{Interval: &metav1.Duration{Type: &metav1.Duration_Milliseconds{Milliseconds: 1}}},
		{Interval: &metav1.Duration{Type: &metav1.Duration_Months{Months: 4294967295}}},
		{From: pbutils.Timestamp(time.Unix(-1<<33, 0)), To: to},
	} {
		_, err := ts.srv.getDetectionDataPoint(ts.ctx, req, ts.now)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", req)
	}
}

func TestListDetectionTop(t *testing.T) {
	ts := newTestVisibility(t)

	resp, err := ts.srv.listDetectionTop(ts.ctx, &vriskv1.ListDetectionTopRequest{
		Dimension: vriskv1.ListDetectionTopRequest_DETECTION_RULE,
		Limit:     1,
	}, ts.now)
	require.Nil(t, err, "%+v", err)
	assert.True(t, pbutils.IsEqual(&vriskv1.ListDetectionTopResponse{
		Items: []*vriskv1.ListDetectionTopResponse_Item{
			{
				Key:                ts.high.Metadata.Uid,
				Ref:                getRiskRef(uriskv1.KindDetectionRule, ts.high.Metadata.Uid, "high"),
				DisplayName:        "High rule",
				Count:              3,
				TotalOpen:          2,
				TotalFalsePositive: 1,
				MaxSeverity:        riskv1.Severity_HIGH,
				LastMatchAt:        pbutils.Timestamp(ts.now.Add(-3 * time.Hour)),
			},
		},
		TotalCount: 3,
		TotalOther: 2,
	}, resp), "%+v", resp)

	resp, err = ts.srv.listDetectionTop(ts.ctx, &vriskv1.ListDetectionTopRequest{
		Dimension: vriskv1.ListDetectionTopRequest_USER,
	}, ts.now)
	require.Nil(t, err, "%+v", err)
	require.Len(t, resp.Items, 2)
	assert.True(t, pbutils.IsEqual(&vriskv1.ListDetectionTopResponse_Item{
		Key:               "uid-alice",
		Ref:               getRef(ucorev1.KindUser, "uid-alice", "alice"),
		DisplayName:       "Alice Smith",
		PicURL:            "https://example.com/alice.png",
		Count:             3,
		TotalActive:       2,
		TotalOpen:         2,
		TotalTruePositive: 1,
		MaxSeverity:       riskv1.Severity_CRITICAL,
		LastMatchAt:       pbutils.Timestamp(ts.now.Add(-30 * time.Minute)),
	}, resp.Items[0]), "%+v", resp.Items[0])
	assert.Empty(t, resp.Items[1].DisplayName)

	for _, tc := range []struct {
		name  string
		req   *vriskv1.ListDetectionTopRequest
		items map[string]uint64
	}{
		{name: "session", req: &vriskv1.ListDetectionTopRequest{Dimension: vriskv1.ListDetectionTopRequest_SESSION},
			items: map[string]uint64{}},
		{name: "service", req: &vriskv1.ListDetectionTopRequest{Dimension: vriskv1.ListDetectionTopRequest_SERVICE},
			items: map[string]uint64{"uid-svc": 3}},
		{name: "source IP", req: &vriskv1.ListDetectionTopRequest{Dimension: vriskv1.ListDetectionTopRequest_SOURCE_IP},
			items: map[string]uint64{"203.0.113.7": 3}},
		{name: "technique", req: &vriskv1.ListDetectionTopRequest{Dimension: vriskv1.ListDetectionTopRequest_MITRE_TECHNIQUE},
			items: map[string]uint64{"T1078": 4, "T1110.001": 3}},
		{name: "assignee", req: &vriskv1.ListDetectionTopRequest{Dimension: vriskv1.ListDetectionTopRequest_ASSIGNEE},
			items: map[string]uint64{"uid-alice": 1, "uid-actor": 1}},
		{name: "triage", req: &vriskv1.ListDetectionTopRequest{
			Dimension:      vriskv1.ListDetectionTopRequest_USER,
			TriageStatuses: []riskv1.Detection_Status_Triage_Status{riskv1.Detection_Status_Triage_OPEN},
		}, items: map[string]uint64{"uid-alice": 2, "uid-bob": 1}},
		{name: "state", req: &vriskv1.ListDetectionTopRequest{
			Dimension: vriskv1.ListDetectionTopRequest_USER,
			States:    []riskv1.Detection_Status_State{riskv1.Detection_Status_ACTIVE},
		}, items: map[string]uint64{"uid-alice": 2, "uid-bob": 1}},
		{name: "verdict", req: &vriskv1.ListDetectionTopRequest{
			Dimension: vriskv1.ListDetectionTopRequest_USER,
			Verdicts:  []riskv1.Detection_Status_Triage_Verdict{riskv1.Detection_Status_Triage_FALSE_POSITIVE},
		}, items: map[string]uint64{"uid-bob": 1}},
		{name: "window", req: &vriskv1.ListDetectionTopRequest{
			Dimension: vriskv1.ListDetectionTopRequest_USER,
			To:        pbutils.Timestamp(testBase.Add(time.Hour)),
		}, items: map[string]uint64{"uid-alice": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := ts.srv.listDetectionTop(ts.ctx, tc.req, ts.now)
			require.Nil(t, err, "%+v", err)

			items := make(map[string]uint64)
			for _, item := range resp.Items {
				items[item.Key] = item.Count
			}
			assert.Equal(t, tc.items, items)
			assert.Equal(t, uint64(len(items)), resp.TotalCount)
			assert.Equal(t, uint64(0), resp.TotalOther)
		})
	}

	for _, req := range []*vriskv1.ListDetectionTopRequest{
		{},
		{Dimension: 100},
		{Dimension: vriskv1.ListDetectionTopRequest_USER, States: []riskv1.Detection_Status_State{100}},
	} {
		_, err := ts.srv.listDetectionTop(ts.ctx, req, ts.now)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", req)
	}
}

func TestTriagedAt(t *testing.T) {
	ts := newTestServer(t)
	ctx := ts.newActorCtx(t)

	rule := newEntityRule("high", riskv1.Severity_HIGH, riskv1.EntityRisk_USER, nil)
	uid := ts.insertDetection(t, &testDetection{
		rule: rule, userUID: "uid-alice", userName: "alice", at: testBase,
	}).item.Metadata.Uid

	for _, itm := range []struct {
		at     time.Duration
		status riskv1.Detection_Status_Triage_Status
		want   time.Duration
	}{
		{at: time.Minute, status: riskv1.Detection_Status_Triage_OPEN},
		{at: 2 * time.Minute, status: riskv1.Detection_Status_Triage_INVESTIGATING, want: 2 * time.Minute},
		{at: 3 * time.Minute, status: riskv1.Detection_Status_Triage_OPEN, want: 2 * time.Minute},
		{at: 4 * time.Minute, status: riskv1.Detection_Status_Triage_INVESTIGATING, want: 2 * time.Minute},
	} {
		now := testBase.Add(itm.at)
		_, err := ts.srv.triageDetection(ctx, &riskv1.TriageDetectionRequest{
			DetectionRefs: []*metav1.ObjectReference{getDetectionRef(ts.getRow(t, uid))},
			Status:        itm.status,
			Reason:        itm.at.String(),
		}, now)
		require.Nil(t, err, "%+v", err)

		det, err := ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Uid: uid}, now)
		require.Nil(t, err, "%+v", err)
		if itm.want == 0 {
			assert.Nil(t, det.Status.TriagedAt)
			continue
		}
		assert.Equal(t, testBase.Add(itm.want), det.Status.TriagedAt.AsTime(), "%s", itm.at)
	}

	ts.coreC.users = []*corev1.User{{Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"}, Spec: &corev1.User_Spec{}}}
	det, err := ts.srv.createDetection(ctx, &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"},
		Severity:  riskv1.Severity_HIGH,
		Reason:    "suspicious",
	}, testBase)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, testBase, det.Status.TriagedAt.AsTime())
}

func TestRetractedHidden(t *testing.T) {
	ts := newTestVisibility(t)
	retracted := []riskv1.Detection_Status_State{riskv1.Detection_Status_RETRACTED}
	from, to := pbutils.Timestamp(testBase.Add(-time.Hour)), pbutils.Timestamp(ts.now)

	det := ts.getRow(t, ts.items["fresh"].item.Metadata.Uid)
	uid := det.item.Metadata.Uid
	det.snapshot(ts.now)
	det.isRetracted = true
	ts.saveRows(t, []*detection{det}, ts.now)

	getCounts := func(states []riskv1.Detection_Status_State) []int64 {
		list, err := ts.srv.doListDetection(ts.ctx, &vriskv1.ListDetectionOptions{States: states}, ts.now)
		require.Nil(t, err, "%+v", err)
		top, err := ts.srv.listDetectionTop(ts.ctx, &vriskv1.ListDetectionTopRequest{
			Dimension: vriskv1.ListDetectionTopRequest_DETECTION_RULE,
			States:    states,
		}, ts.now)
		require.Nil(t, err, "%+v", err)

		ret := []int64{int64(len(list.Items)), 0}
		for _, item := range top.Items {
			ret[1] += int64(item.Count)
		}

		return ret
	}
	assert.Equal(t, []int64{5, 4}, getCounts(nil))
	assert.Equal(t, []int64{1, 1}, getCounts(retracted))

	list, err := ts.srv.listDetection(ts.ctx, &riskv1.ListDetectionOptions{}, ts.now)
	require.Nil(t, err, "%+v", err)
	assert.Len(t, list.Items, 5)

	summary, err := ts.srv.getDetectionSummary(ts.ctx, &vriskv1.GetDetectionSummaryRequest{}, ts.now)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, uint64(5), summary.TotalNumber)
	assert.Equal(t, uint64(0), summary.TotalSeverityCritical)
	assert.Equal(t, uint64(0), summary.TotalOpenCritical)
	assert.Equal(t, uint64(2), summary.TotalDetectionRule)

	points, err := ts.srv.getDetectionDataPoint(ts.ctx, &vriskv1.GetDetectionDataPointRequest{
		From: from, To: to, GroupBy: vriskv1.GetDetectionDataPointRequest_STATE,
	}, ts.now)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, int64(5), getDataPointSum(points.Datapoints))
	for _, item := range points.Series {
		assert.NotEqual(t, "RETRACTED", item.Key)
	}

	item, err := ts.srv.getDetection(ts.ctx, &metav1.GetOptions{Uid: uid}, ts.now)
	require.Nil(t, err, "%+v", err)
	assert.Equal(t, riskv1.Detection_Status_RETRACTED, item.Status.State)
}
