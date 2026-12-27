//go:build e2e

package tests

import (
	"context"
	"net/http"
	"testing"
	"time"

	eeharness "github.com/octelium/octelium-ee/cluster/e2e/harness"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func riskAll(of ...*riskv1.DetectionRule_Spec_Condition) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_All_{
		All: &riskv1.DetectionRule_Spec_Condition_All{Of: of},
	}}
}

func riskKind(kind riskv1.Event_Kind) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Kind{Kind: kind}}
}

func riskOutcome(outcome riskv1.Event_Outcome) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Outcome{Outcome: outcome}}
}

func riskUser(usr *corev1.User) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_UserRef{
		UserRef: &metav1.ObjectReference{Name: usr.Metadata.Name},
	}}
}

func riskService(svc *corev1.Service) *riskv1.DetectionRule_Spec_Condition {
	return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_ServiceRef{
		ServiceRef: &metav1.ObjectReference{Name: svc.Metadata.Name},
	}}
}

func riskThreshold(condition *riskv1.DetectionRule_Spec_Condition, minCount uint32) *riskv1.DetectionRule_Spec {
	return &riskv1.DetectionRule_Spec{
		Mode: riskv1.DetectionRule_Spec_ALERT, Severity: riskv1.Severity_HIGH, Confidence: 85,
		Condition: condition,
		Risk:      &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_USER},
		Type: &riskv1.DetectionRule_Spec_Threshold_{Threshold: &riskv1.DetectionRule_Spec_Threshold{
			GroupBy: []riskv1.Event_Field{riskv1.Event_USER}, MinCount: minCount,
		}},
	}
}

func (h *riskCluster) preview(t *testing.T, spec *riskv1.DetectionRule_Spec, from time.Time) *riskv1.PreviewDetectionRuleResponse {
	t.Helper()
	res, err := h.risk.PreviewDetectionRule(t.Context(), &riskv1.PreviewDetectionRuleRequest{
		Spec: spec, From: pbutils.Timestamp(from),
	})
	require.Nil(t, err)
	require.Empty(t, res.MatchErrors)
	require.Equal(t, uint32(len(res.Items)), res.TotalCount)
	return res
}

func testRiskAccessSignals(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	svc := h.NewPublicService(t, "default")
	usr := h.CreateWorkloadUser(t, nil)
	user := umetav1.GetObjectReference(usr)
	token, session := h.session(t, usr)
	client := h.ServiceClient(svc, token)
	scanner := h.CreateWorkloadUser(t, nil)
	spec := riskThreshold(riskAll(riskKind(riskv1.Event_ACCESS), riskService(svc), riskOutcome(riskv1.Event_DENIED)), 2)
	spec.Risk.BaseScore = 70
	spec.Risk.Behavior = "access-denied"
	spec.MitreTechniqueIDs = []string{"T1078"}
	spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{{
		Condition: riskUser(scanner), Reason: "Scheduled access review",
	}}
	alert := h.createRule(t, spec)
	require.Equal(t, svc.Metadata.Uid, alert.Spec.Condition.GetAll().Of[1].GetServiceRef().Uid)
	require.Equal(t, scanner.Metadata.Uid, alert.Spec.Exceptions[0].Condition.GetUserRef().Uid)
	spec.Mode = riskv1.DetectionRule_Spec_SIGNAL
	spec.Severity = riskv1.Severity_MEDIUM
	spec.Risk.BaseScore = 40
	spec.GetThreshold().MinCount = 3
	duplicate := h.createRule(t, spec)
	spec.Risk.Behavior = "repeated-probes"
	spec.GetThreshold().MinCount = 4
	signal := h.createRule(t, spec)
	spec.Mode = riskv1.DetectionRule_Spec_TEST
	spec.Severity = riskv1.Severity_CRITICAL
	spec.Risk.BaseScore = 100
	trial := h.createRule(t, spec)
	rules := []*riskv1.DetectionRule{alert, signal, duplicate, trial}
	h.waitRules(t, time.Time{}, rules...)

	restore := h.StopEnterprise(t, "riskman")
	from := time.Now().Add(-time.Second)
	scannerProbe := h.Probe(t, scanner, svc)
	for range 4 {
		scannerProbe.MustBeDenied(t)
		got, err := h.StatusOf(t.Context(), client, "/")
		require.Nil(t, err)
		require.Equal(t, http.StatusForbidden, got)
	}
	through := time.Now()
	ids := map[string]bool{}
	h.Eventually(t, "logstore to retain the denied requests while riskman is down", eeharness.IngestionBudget, func(ctx context.Context) error {
		logs, err := h.AccessLogC().ListAccessLog(ctx, &visibilityv1.ListAccessLogRequest{
			UserRef: user, ServiceRef: umetav1.GetObjectReference(svc), From: pbutils.Timestamp(from),
		})
		if err != nil {
			return err
		}
		for _, log := range logs.Items {
			if log.Entry.Common.Status == corev1.AccessLog_Entry_Common_DENIED && log.Entry.Common.SessionRef.GetUid() == session.Uid {
				ids[log.Metadata.Id] = true
			}
		}
		if len(ids) != 4 {
			return errors.Errorf("got %d distinct denials, want 4", len(ids))
		}
		return nil
	})
	restore()
	h.waitReady(t)
	h.waitRules(t, through, rules...)
	det := h.oneDetection(t, alert)
	require.Equal(t, uint32(3), det.Status.MatchCount)
	require.Equal(t, uint32(4), det.Status.GetThreshold().GetCount())
	require.Equal(t, user.Uid, det.Status.UserRef.GetUid())
	require.Nil(t, det.Status.SessionRef)
	require.Equal(t, alert.Metadata.ResourceVersion, det.Status.DetectionRuleRef.ResourceVersion)
	var count uint32
	for _, bucket := range det.Status.MatchBuckets {
		count += bucket.Count
	}
	require.Equal(t, det.Status.MatchCount, count)
	evidence := h.events(t, det)
	require.Len(t, evidence, 4)
	for _, ev := range evidence {
		require.True(t, ids[ev.Id])
		delete(ids, ev.Id)
		require.Equal(t, ev.Id, ev.GetAccessLog().GetMetadata().GetId())
		assert.Equal(t, riskv1.Event_DENIED, ev.Outcome)
		assert.Equal(t, session.Uid, ev.SessionRef.GetUid())
		assert.Equal(t, svc.Metadata.Uid, ev.ServiceRef.GetUid())
		assert.Zero(t, ev.SentBytes)
	}
	require.Empty(t, ids)
	require.Nil(t, h.oneDetection(t, trial).Status.EntityRef)
	require.Equal(t, uint32(2), h.oneDetection(t, duplicate).Status.MatchCount)
	require.Equal(t, uint32(1), h.oneDetection(t, signal).Status.MatchCount)
	h.clear(t, umetav1.GetObjectReference(scanner))
	h.clear(t, session)

	t.Run("OnlyAlertsEnterTheInbox", func(t *testing.T) {
		list, err := h.visibility.ListDetection(t.Context(), &vriskv1.ListDetectionOptions{UserRef: user})
		require.Nil(t, err)
		require.Len(t, list.Items, 1)
		require.Equal(t, det.Metadata.Uid, list.Items[0].Metadata.Uid)
		summary, err := h.visibility.GetDetectionSummary(t.Context(), &vriskv1.GetDetectionSummaryRequest{UserRef: user})
		require.Nil(t, err)
		assert.Equal(t, uint64(3), summary.TotalMatch)
		assert.Equal(t, uint64(1), summary.TotalOpenHigh)
		assert.Equal(t, uint64(1), summary.TotalMitreTechnique)
	})

	t.Run("PreviewWithoutTheExceptionDoesNotChangeRisk", func(t *testing.T) {
		candidate := proto.CloneOf(alert.Spec)
		preview := h.preview(t, candidate, from)
		require.Len(t, preview.Items, 1)
		assert.Equal(t, det.Status.MatchCount, preview.Items[0].Status.MatchCount)
		candidate.Exceptions = nil
		preview = h.preview(t, candidate, from)
		require.Len(t, preview.Items, 2)
		h.clear(t, umetav1.GetObjectReference(scanner))
		require.Equal(t, det.Metadata.Uid, h.oneDetection(t, alert).Metadata.Uid)
	})

	cfg := h.config(t)
	risk := h.entity(t, user, 76, corev1.RiskState_CRITICAL)
	require.Len(t, risk.Contributions, 3)
	require.Equal(t, uint32(70), risk.Contributions[0].Points)
	require.Equal(t, signal.Metadata.Uid, risk.Contributions[1].DetectionRuleRef.Uid)
	require.Equal(t, uint32(6), risk.Contributions[1].Points)
	require.Equal(t, duplicate.Metadata.Uid, risk.Contributions[2].DetectionRuleRef.Uid)
	require.Zero(t, risk.Contributions[2].Points)
	h.published(t, user, 76, corev1.RiskState_CRITICAL)
	incident := h.manual(t, user, riskv1.Severity_CRITICAL, 95, nil)
	capped := h.entity(t, user, 100, corev1.RiskState_CRITICAL)
	require.Len(t, capped.Contributions, 4)
	require.Equal(t, incident.Metadata.Uid, capped.Contributions[0].DetectionRef.Uid)
	require.Equal(t, uint32(95), capped.Contributions[0].Points)
	require.Equal(t, uint32(5), capped.Contributions[1].Points)
	h.published(t, user, 100, corev1.RiskState_CRITICAL)
	list, err := h.visibility.ListEntityRisk(t.Context(), &vriskv1.ListEntityRiskOptions{
		DetectionRuleRef: umetav1.GetObjectReference(alert), MinLevel: corev1.RiskState_CRITICAL,
	})
	require.Nil(t, err)
	require.Len(t, list.Items, 1)
	require.Equal(t, user.Uid, list.Items[0].EntityRef.Uid)
	require.Equal(t, capped.Score, list.Items[0].Score)
	h.closeDetections(t, incident)
	h.published(t, user, 76, corev1.RiskState_CRITICAL)
	cfg.Spec.Scoring = &riskv1.ClusterConfig_Spec_Scoring{IsHighestOnly: true}
	cfg = h.updateConfig(t, cfg)
	h.published(t, user, 70, corev1.RiskState_HIGH)
	require.Equal(t, uint32(3), h.entity(t, user, 70, corev1.RiskState_HIGH).ContributionCount)
	cfg.Spec.Scoring.IsHighestOnly = false
	h.updateConfig(t, cfg)
	h.published(t, user, 76, corev1.RiskState_CRITICAL)

	signal.Spec.Risk.Behavior = "access-denied"
	changed, err := h.risk.UpdateDetectionRule(t.Context(), signal)
	require.Nil(t, err)
	require.Equal(t, signal.Status.Revision, changed.Status.Revision)
	h.published(t, user, 70, corev1.RiskState_HIGH)
	_, err = h.risk.UpdateDetectionRule(t.Context(), signal)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	alert.Spec.GetThreshold().MinCount = 20
	revised, err := h.risk.UpdateDetectionRule(t.Context(), alert)
	require.Nil(t, err)
	require.NotEqual(t, alert.Status.Revision, revised.Status.Revision)
	h.waitRetired(t, det, riskv1.Detection_Status_Retirement_REVISED)
	h.published(t, user, 40, corev1.RiskState_MEDIUM)
	remaining := h.oneDetection(t, changed)
	duplicateDet := h.oneDetection(t, duplicate)
	changed.Spec.IsDisabled = true
	_, err = h.risk.UpdateDetectionRule(t.Context(), changed)
	require.Nil(t, err)
	_, err = h.risk.DeleteDetectionRule(t.Context(), &metav1.DeleteOptions{Uid: duplicate.Metadata.Uid})
	require.Nil(t, err)
	h.waitRetired(t, remaining, riskv1.Detection_Status_Retirement_DISABLED)
	h.waitRetired(t, duplicateDet, riskv1.Detection_Status_Retirement_DELETED)
	h.clear(t, user)
}

func testRiskAuthenticationSequence(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	svc := h.NewPublicService(t, "default")
	other := h.NewPublicService(t, "default")
	usr := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{InlinePolicies: harness.InlineAllowAny("allow")})
	user := umetav1.GetObjectReference(usr)
	spec := &riskv1.DetectionRule_Spec{
		Mode: riskv1.DetectionRule_Spec_ALERT, Severity: riskv1.Severity_HIGH, Condition: riskUser(usr),
		Risk: &riskv1.DetectionRule_Spec_Risk{Target: riskv1.EntityRisk_SESSION, DecayInterval: eeharness.Minutes(15)},
		Type: &riskv1.DetectionRule_Spec_Sequence_{Sequence: &riskv1.DetectionRule_Spec_Sequence{
			GroupBy: []riskv1.Event_Field{riskv1.Event_SESSION},
			First:   riskAll(riskKind(riskv1.Event_AUTHENTICATION), riskOutcome(riskv1.Event_SUCCESS)),
			Last:    riskAll(riskKind(riskv1.Event_ACCESS), riskService(svc), riskOutcome(riskv1.Event_ALLOWED)),
		}},
	}
	rule := h.createRule(t, spec)
	volume := riskThreshold(riskAll(riskUser(usr), riskOutcome(riskv1.Event_ALLOWED)), 2)
	volume.Mode = riskv1.DetectionRule_Spec_TEST
	volume.GetThreshold().GroupBy = []riskv1.Event_Field{riskv1.Event_SESSION}
	volume.GetThreshold().DistinctCounts = []*riskv1.DetectionRule_Spec_Threshold_DistinctCount{{Field: riskv1.Event_SERVICE, Min: 2}}
	volume.GetThreshold().Sums = []*riskv1.DetectionRule_Spec_Threshold_Sum{{Measure: riskv1.Event_SENT_BYTES, Min: 1}}
	downloads := h.createRule(t, volume)
	firstAccess := riskThreshold(riskAll(riskUser(usr), riskOutcome(riskv1.Event_ALLOWED)), 1)
	firstAccess.Type = &riskv1.DetectionRule_Spec_NewValue_{NewValue: &riskv1.DetectionRule_Spec_NewValue{
		GroupBy: []riskv1.Event_Field{riskv1.Event_USER}, Fields: []riskv1.Event_Field{riskv1.Event_SERVICE},
	}}
	learning := h.createRule(t, firstAccess)
	h.waitRules(t, time.Time{}, rule, downloads, learning)
	from := time.Now().Add(-time.Second)
	first, session := h.session(t, usr)
	second, control := h.session(t, usr)
	h.WaitAllowed(t, h.ServiceClient(other, second))
	h.WaitAllowed(t, h.ServiceClient(other, first))
	client := h.ServiceClient(svc, first)
	h.WaitAllowed(t, client)
	h.WaitAllowed(t, client)
	h.waitRules(t, time.Now(), rule, downloads, learning)
	require.Empty(t, h.detections(t, learning))
	require.Empty(t, h.preview(t, learning.Spec, from).Items)
	det := h.oneDetection(t, rule)
	require.Equal(t, uint32(1), det.Status.MatchCount)
	require.Equal(t, uint32(1), det.Status.GetSequence().GetFirstCount())
	require.Equal(t, session.Uid, det.Status.EntityRef.GetUid())
	require.Equal(t, user.Uid, det.Status.UserRef.GetUid())
	events := h.events(t, det)
	require.Len(t, events, 2)
	auth, access := events[0], events[1]
	require.Equal(t, riskv1.Event_AUTHENTICATION, auth.Kind)
	require.Equal(t, riskv1.Event_SUCCESS, auth.Outcome)
	require.Equal(t, session.Uid, auth.GetAuthenticationLog().GetEntry().GetSessionRef().GetUid())
	require.Equal(t, auth.Id, auth.GetAuthenticationLog().Metadata.Id)
	require.Equal(t, svc.Metadata.Uid, access.ServiceRef.GetUid())
	require.Equal(t, session.Uid, access.SessionRef.GetUid())
	require.Equal(t, access.Id, access.GetAccessLog().GetMetadata().GetId())
	require.Equal(t, int32(http.StatusOK), access.GetCode())
	require.True(t, auth.CreatedAt.AsTime().Before(access.CreatedAt.AsTime()))
	logs, err := h.AuthenticationLogC().ListAuthenticationLog(t.Context(), &visibilityv1.ListAuthenticationLogRequest{
		UserRef: user, From: pbutils.Timestamp(from),
	})
	require.Nil(t, err)
	var ids []string
	for _, item := range logs.Items {
		ids = append(ids, item.Metadata.Id)
	}
	require.Contains(t, ids, auth.Id)
	state := h.published(t, session, 65, corev1.RiskState_HIGH)
	require.WithinDuration(t, det.Status.LastMatchAt.AsTime().Add(25*time.Minute), state.ExpiresAt.AsTime(), time.Second)
	h.clear(t, user)
	h.clear(t, control)

	download := h.oneDetection(t, downloads)
	require.Equal(t, session.Uid, download.Status.SessionRef.Uid)
	threshold := download.Status.GetThreshold()
	require.Len(t, threshold.DistinctCounts, 1)
	require.Equal(t, uint32(2), threshold.DistinctCounts[0].Count)
	require.Len(t, threshold.Sums, 1)
	var bytes uint64
	for _, ev := range h.events(t, download) {
		require.Equal(t, session.Uid, ev.SessionRef.Uid)
		bytes += ev.GetAccessLog().GetEntry().GetInfo().GetHttp().GetResponse().GetBodyBytes()
	}
	require.Positive(t, bytes)
	require.Equal(t, bytes, threshold.Sums[0].Value)
	h.closeDetections(t, det)
	h.clear(t, session)
}

func testRiskAuditRule(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	analyst := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{
		InlinePolicies: eeharness.APIPolicy("risk-api", riskv1.MainService_ServiceDesc.ServiceName),
	})
	client := riskv1.NewMainServiceClient(h.UserConn(t, analyst))
	subject := umetav1.GetObjectReference(h.CreateWorkloadUser(t, nil))
	manual := h.manual(t, subject, riskv1.Severity_MEDIUM, 40, nil)
	spec := riskThreshold(riskAll(riskKind(riskv1.Event_AUDIT), riskUser(analyst),
		&riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Match{
			Match: `has(ctx.auditLog) && ctx.auditLog.entry.method == "TriageDetection" && ` +
				`has(ctx.auditLog.entry.changedPaths) && "status.triage.verdict" in ctx.auditLog.entry.changedPaths`,
		}}), 1)
	rule := h.createRule(t, spec)
	h.waitRules(t, time.Time{}, rule)
	from := time.Now().Add(-time.Second)
	_, err := client.CreateDetectionComment(t.Context(), &riskv1.CreateDetectionCommentRequest{
		DetectionRef: umetav1.GetObjectReference(manual), Text: "Reviewing the supporting evidence",
	})
	require.Nil(t, err)
	_, err = client.TriageDetection(t.Context(), closeRiskRequest(manual))
	require.Nil(t, err)
	h.waitRules(t, time.Now(), rule)
	det := h.oneDetection(t, rule)
	require.Equal(t, analyst.Metadata.Uid, det.Status.EntityRef.GetUid())
	events := h.events(t, det)
	require.Len(t, events, 1)
	log := events[0].GetAuditLog()
	require.NotNil(t, log)
	assert.Equal(t, "TriageDetection", log.Entry.Method)
	assert.Equal(t, manual.Metadata.Uid, log.Entry.ResourceRef.Uid)
	assert.Equal(t, analyst.Metadata.Uid, log.Entry.UserRef.Uid)
	assert.Equal(t, events[0].Id, log.Metadata.Id)
	require.Len(t, h.preview(t, spec, from).Items, 1)
	h.published(t, umetav1.GetObjectReference(analyst), 65, corev1.RiskState_HIGH)
	h.clear(t, subject)
	h.closeDetections(t, det)
	h.clear(t, umetav1.GetObjectReference(analyst))
}

func testRiskGroupMembership(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	group := h.CreateGroup(t, nil)
	svc := h.NewPublicService(t, "default")
	outgoing := h.CreateUser(t, &corev1.User{Spec: &corev1.User_Spec{
		Type: corev1.User_Spec_WORKLOAD, Groups: []string{group.Metadata.Name},
	}})
	incoming := h.CreateWorkloadUser(t, nil)
	first := h.Probe(t, outgoing, svc)
	second := h.Probe(t, incoming, svc)
	filter := riskAll(riskService(svc), riskOutcome(riskv1.Event_DENIED))
	baseline := riskThreshold(filter, 1)
	baseline.Mode = riskv1.DetectionRule_Spec_TEST
	trial := h.createRule(t, baseline)
	h.waitRules(t, time.Time{}, trial)
	from := time.Now().Add(-time.Second)
	first.MustBeDenied(t)
	second.MustBeDenied(t)
	through := time.Now()
	h.waitRules(t, through, trial)
	require.Len(t, h.detections(t, trial), 2)

	spec := riskThreshold(riskAll(filter, &riskv1.DetectionRule_Spec_Condition{
		Type: &riskv1.DetectionRule_Spec_Condition_GroupRef{GroupRef: &metav1.ObjectReference{Name: group.Metadata.Name}},
	}), 1)
	preview := func(usr *corev1.User) {
		t.Helper()
		h.Eventually(t, "the preview of the same access logs to match "+usr.Metadata.Name, eeharness.SyncBudget, func(ctx context.Context) error {
			res, err := h.risk.PreviewDetectionRule(ctx, &riskv1.PreviewDetectionRuleRequest{
				Spec: spec, From: pbutils.Timestamp(from), To: pbutils.Timestamp(through),
			})
			if err != nil {
				return err
			}
			if len(res.Items) != 1 || res.Items[0].Status.UserRef.GetUid() != usr.Metadata.Uid {
				return errors.Errorf("got %d matches for Group %s, want only %s", len(res.Items), group.Metadata.Name, usr.Metadata.Name)
			}
			return nil
		})
	}
	preview(outgoing)
	rule := h.createRule(t, spec)
	require.Equal(t, group.Metadata.Uid, rule.Spec.Condition.GetAll().Of[1].GetGroupRef().Uid)
	h.waitRules(t, time.Time{}, rule)
	first.MustBeDenied(t)
	second.MustBeDenied(t)
	h.waitRules(t, time.Now(), rule)
	original := h.oneDetection(t, rule)
	require.Equal(t, outgoing.Metadata.Uid, original.Status.UserRef.GetUid())
	h.published(t, umetav1.GetObjectReference(outgoing), 65, corev1.RiskState_HIGH)
	h.clear(t, umetav1.GetObjectReference(incoming))

	outgoing.Spec.Groups = nil
	h.UpdateUser(t, outgoing)
	incoming.Spec.Groups = []string{group.Metadata.Name}
	h.UpdateUser(t, incoming)
	preview(incoming)
	require.Equal(t, original.Metadata.Uid, h.oneDetection(t, rule).Metadata.Uid)
	h.clear(t, umetav1.GetObjectReference(incoming))
	first.MustBeDenied(t)
	second.MustBeDenied(t)
	h.waitRules(t, time.Now(), rule)
	items := h.detections(t, rule)
	require.Len(t, items, 2)
	unchanged := h.detection(t, original)
	require.Equal(t, original.Status.MatchCount, unchanged.Status.MatchCount)
	require.Equal(t, original.Status.LastMatchAt.AsTime(), unchanged.Status.LastMatchAt.AsTime())
	h.published(t, umetav1.GetObjectReference(incoming), 65, corev1.RiskState_HIGH)
	h.closeDetections(t, original)
	h.clear(t, umetav1.GetObjectReference(outgoing))
	h.entity(t, umetav1.GetObjectReference(incoming), 65, corev1.RiskState_HIGH)
}
