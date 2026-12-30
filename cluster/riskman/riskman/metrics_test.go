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

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func getGapCount(m *metricstest.Reader, logType, reason string) int {
	return int(m.GetValue(metricsee.RiskSourceGaps.Definition,
		metrics.AttrLogType.String(logType), metrics.AttrReason.String(reason)))
}

func getDetectionCount(m *metricstest.Reader, severity string) int {
	return int(m.GetValue(metricsee.RiskDetections.Definition, metricsee.AttrRiskSeverity.String(severity)))
}

func getDecisionCount(m *metricstest.Reader, reason string) int {
	return int(m.GetValue(metricsee.RiskResponseDecisions.Definition, metrics.AttrReason.String(reason)))
}

func getRunCount(m *metricstest.Reader, outcome string) int {
	return int(m.GetValue(metricsee.RiskRuleRuns.Definition, metrics.AttrOutcome.String(outcome)))
}

func TestSourceMetrics(t *testing.T) {
	ts := newTestServer(t)
	m := metricstest.New(t)
	ts.srv.observeMetrics()
	assert.Empty(t, m.ListPoints(metricsee.RiskSourceLag.Definition))

	resp := &criskv1.ReadLogsResponse{Epoch: "epoch-1", HeadSeq: 12, NextSeq: 12, MaxDeletedSeq: 10}
	var respErr error
	ts.tailC.fn = func(*criskv1.ReadLogsRequest) (*criskv1.ReadLogsResponse, error) {
		return resp, respErr
	}

	now := time.Now().UTC()
	_, err := ts.srv.ingestSource(ts.ctx, sources[0], now)
	require.Nil(t, err)
	assert.Equal(t, 1, getGapCount(m, "AUTHENTICATION", "RETENTION"))
	require.Len(t, m.ListPoints(metricsee.RiskSourceLag.Definition), 1)
	assert.InDelta(t, ts.srv.lateness.Seconds(), m.GetValue(metricsee.RiskSourceLag.Definition,
		metrics.AttrLogType.String("AUTHENTICATION")), 10)

	_, err = ts.srv.ingestSource(ts.ctx, sources[0], now)
	require.Nil(t, err)
	assert.Equal(t, 1, getGapCount(m, "AUTHENTICATION", "RETENTION"))

	resp = &criskv1.ReadLogsResponse{Epoch: "epoch-2", HeadSeq: 5, NextSeq: 5}
	_, err = ts.srv.ingestSource(ts.ctx, sources[0], now)
	require.Nil(t, err)
	assert.Equal(t, 1, getGapCount(m, "AUTHENTICATION", "RESET"))

	restarted := newTestServer(t)
	restarted.srv.db = ts.srv.db
	restarted.srv.observeMetrics()
	respErr = errors.New("unavailable")
	restarted.tailC.fn = ts.tailC.fn
	_, err = restarted.srv.ingestSource(ts.ctx, sources[0], now)
	require.NotNil(t, err)
	assert.InDelta(t, ts.srv.lateness.Seconds(), m.GetValue(metricsee.RiskSourceLag.Definition,
		metrics.AttrLogType.String("AUTHENTICATION")), 10)
}

func TestRuleMetrics(t *testing.T) {
	ts := newTestServer(t)
	m := metricstest.New(t)
	ts.srv.observeMetrics()
	assert.Len(t, m.ListPoints(metricsee.RiskRuleBehindCount.Definition), 1)
	assert.EqualValues(t, 0, m.GetValue(metricsee.RiskRuleBehindCount.Definition))

	rule := newTestRule("rule", newFailureThresholdSpec(1))
	signal := newTestRule("signal", newFailureThresholdSpec(1))
	signal.Spec.Mode = riskv1.DetectionRule_Spec_SIGNAL
	invalid := newTestRule("invalid", &riskv1.DetectionRule_Spec{Severity: riskv1.Severity_LOW})
	ts.riskC.items = []*riskv1.DetectionRule{rule, signal, invalid}
	ts.activate(t, rule, testBase)
	ts.activate(t, signal, testBase)

	for day := range 2 {
		ts.insert(t, newTestAuth(testBase.Add(time.Duration(day)*24*time.Hour+time.Hour),
			"alice", riskv1.Event_FAILURE, ""))
	}

	now := testBase.Add(2 * 24 * time.Hour)
	ts.setWatermarks(t, now)

	require.Nil(t, ts.srv.schedule(ts.ctx, now))
	assert.Equal(t, 2, getRunCount(m, metrics.OutcomeSuccess))
	assert.Equal(t, 1, getRunCount(m, metrics.OutcomeFailure))
	assert.EqualValues(t, 3, m.GetCount(metricsee.RiskRuleDuration.Definition))
	assert.EqualValues(t, 3, m.GetValue(metricsee.RiskRuleBehindCount.Definition))
	assert.Equal(t, 1, getDetectionCount(m, rule.Spec.Severity.String()))

	require.Nil(t, ts.srv.schedule(ts.ctx, now))
	assert.Equal(t, 4, getRunCount(m, metrics.OutcomeSuccess))
	assert.EqualValues(t, 1, m.GetValue(metricsee.RiskRuleBehindCount.Definition))
	assert.Equal(t, 2, getDetectionCount(m, rule.Spec.Severity.String()))
	assert.Len(t, ts.getDetections(t, signal.Metadata.Uid), 2)

	ts.riskC.items = []*riskv1.DetectionRule{rule}
	require.Nil(t, ts.srv.schedule(ts.ctx, now.Add(time.Hour)))
	assert.EqualValues(t, 0, m.GetValue(metricsee.RiskRuleBehindCount.Definition))
	assert.Equal(t, 2, getDetectionCount(m, rule.Spec.Severity.String()))
}

func TestManualDetectionMetrics(t *testing.T) {
	ts := newTestServer(t)
	m := metricstest.New(t)
	ts.coreC.users = []*corev1.User{
		{Metadata: &metav1.Metadata{Uid: "uid-alice", Name: "alice"}, Spec: &corev1.User_Spec{}},
	}

	req := &riskv1.CreateDetectionRequest{
		EntityRef: &metav1.ObjectReference{Kind: ucorev1.KindUser, Name: "alice"},
		Severity:  riskv1.Severity_CRITICAL,
	}
	_, err := ts.srv.createDetection(ts.newActorCtx(t), req, testBase)
	require.NotNil(t, err)
	assert.Empty(t, m.ListPoints(metricsee.RiskDetections.Definition))

	req.Reason = "suspicious"
	_, err = ts.srv.createDetection(ts.newActorCtx(t), req, testBase)
	require.Nil(t, err)
	assert.Equal(t, 1, getDetectionCount(m, "CRITICAL"))
}

func TestResponseMetrics(t *testing.T) {
	ts := newRiskTestServer(t)
	m := metricstest.New(t)

	rule := ts.createRule(t, newResponseRuleSpec())
	usr := ts.createUser(t)
	admin := ts.createUser(t, "admins")
	ts.updateClusterConfig(t, &riskv1.ClusterConfig_Spec_Response{
		ProtectedGroupRefs: []*metav1.ObjectReference{{Name: "admins"}},
	})

	for _, spec := range []*riskv1.ResponsePolicy_Spec{
		{
			Mode:    riskv1.ResponsePolicy_Spec_REQUIRE_APPROVAL,
			Target:  riskv1.EntityRisk_USER,
			Effects: []*riskv1.ResponseAction_Spec_Effect{newRestrictEffect(), newRevokeEffect()},
		},
		{
			Mode:    riskv1.ResponsePolicy_Spec_REPORT_ONLY,
			Target:  riskv1.EntityRisk_USER,
			Effects: []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
		},
		{
			Mode:              riskv1.ResponsePolicy_Spec_AUTOMATIC,
			Target:            riskv1.EntityRisk_USER,
			Effects:           []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
			MaxActionsPerHour: 1,
		},
		{
			Mode:    riskv1.ResponsePolicy_Spec_AUTOMATIC,
			Target:  riskv1.EntityRisk_SESSION,
			Effects: []*riskv1.ResponseAction_Spec_Effect{newRevokeEffect()},
		},
	} {
		spec.Condition = policyRule(rule.Metadata.Uid)
		ts.createPolicy(t, spec)
	}

	now := time.Now().UTC().Add(time.Second).Truncate(time.Microsecond)
	ts.insertActive(t, rule, usr, nil, now)
	ts.respond(t, now)
	assert.Equal(t, 1, getDecisionCount(m, "PENDING_APPROVAL"))
	assert.Equal(t, 1, getDecisionCount(m, "SIMULATED"))
	assert.Equal(t, 1, getDecisionCount(m, "APPROVED"))
	assert.Equal(t, 1, getDecisionCount(m, "NO_TARGET"))

	ts.respond(t, now.Add(time.Minute))
	assert.EqualValues(t, 4, m.GetValue(metricsee.RiskResponseDecisions.Definition))

	ts.insertActive(t, rule, admin, nil, now)
	ts.respond(t, now)
	assert.Equal(t, 3, getDecisionCount(m, "PROTECTED"))
	assert.Equal(t, 2, getDecisionCount(m, "NO_TARGET"))

	ts.insertActive(t, rule, usr, nil, now)
	ts.respond(t, now)
	assert.Equal(t, 2, getDecisionCount(m, "ALREADY_RESPONDED"))
	assert.Equal(t, 2, getDecisionCount(m, "SIMULATED"))

	ts.insertActive(t, rule, ts.createUser(t), nil, now)
	ts.respond(t, now)
	assert.Equal(t, 1, getDecisionCount(m, "RATE_LIMITED"))
	assert.Equal(t, 2, getDecisionCount(m, "PENDING_APPROVAL"))

	ts.updateClusterConfig(t, &riskv1.ClusterConfig_Spec_Response{IsDisabled: true})
	ts.insertActive(t, rule, usr, nil, now)
	ts.respond(t, now)
	assert.Equal(t, 4, getDecisionCount(m, "DISABLED"))
	assert.Zero(t, getDecisionCount(m, "STATE_UNSET"))
}
