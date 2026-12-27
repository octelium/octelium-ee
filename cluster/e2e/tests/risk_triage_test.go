//go:build e2e

package tests

import (
	"context"
	"slices"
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
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func testRiskTriageAndAudit(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	user := umetav1.GetObjectReference(h.CreateWorkloadUser(t, nil))
	analyst := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{
		InlinePolicies: eeharness.APIPolicy("incident-response", riskv1.MainService_ServiceDesc.ServiceName),
	})
	reviewer := riskv1.NewMainServiceClient(h.UserConn(t, analyst))
	from := pbutils.Timestamp(time.Now().Add(-time.Minute))
	a := h.manual(t, user, riskv1.Severity_MEDIUM, 40, eeharness.Minutes(30))
	b := h.manual(t, user, riskv1.Severity_CRITICAL, 90, nil)
	ref := umetav1.GetObjectReference(b)
	require.Empty(t, h.events(t, b))

	t.Run("UnprivilegedActorCannotReadOrClose", func(t *testing.T) {
		actor := h.NewActor(t)
		client := riskv1.NewMainServiceClient(actor.Conn)
		_, err := client.GetDetection(t.Context(), &metav1.GetOptions{Uid: ref.Uid})
		assert.True(t, grpcerr.IsUnauthorized(err), "%+v", err)
		_, err = client.TriageDetection(t.Context(), closeRiskRequest(b))
		assert.True(t, grpcerr.IsUnauthorized(err), "%+v", err)
		_, err = vriskv1.NewResourceServiceClient(actor.Conn).ListEntityRisk(t.Context(), &vriskv1.ListEntityRiskOptions{UserRef: user})
		assert.True(t, grpcerr.IsUnauthorized(err), "%+v", err)
		assert.Equal(t, ref.ResourceVersion, h.detection(t, b).Metadata.ResourceVersion)
	})

	comment, err := reviewer.CreateDetectionComment(t.Context(), &riskv1.CreateDetectionCommentRequest{
		DetectionRef: ref, Text: "Owner contacted through the on-call rotation",
	})
	require.Nil(t, err)
	require.Equal(t, analyst.Metadata.Uid, comment.UserRef.Uid)
	res, err := reviewer.TriageDetection(t.Context(), &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{ref}, AssigneeRef: &metav1.ObjectReference{Name: analyst.Metadata.Name},
		Status: riskv1.Detection_Status_Triage_INVESTIGATING, Reason: "Taking over the investigation",
	})
	require.Nil(t, err)
	require.Len(t, res.DetectionRefs, 1)
	current := h.detection(t, b)
	require.Equal(t, res.DetectionRefs[0].ResourceVersion, current.Metadata.ResourceVersion)
	require.Equal(t, analyst.Metadata.Uid, current.Status.Triage.AssigneeRef.Uid)
	require.Equal(t, analyst.Metadata.Uid, current.Status.Triage.UserRef.Uid)

	t.Run("StaleBulkCloseIsAtomic", func(t *testing.T) {
		_, err := h.risk.TriageDetection(t.Context(), closeRiskRequest(a, b))
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
		require.Equal(t, a.Metadata.ResourceVersion, h.detection(t, a).Metadata.ResourceVersion)
		require.Equal(t, current.Metadata.ResourceVersion, h.detection(t, b).Metadata.ResourceVersion)
		summary, err := h.visibility.GetDetectionSummary(t.Context(), &vriskv1.GetDetectionSummaryRequest{UserRef: user})
		require.Nil(t, err)
		assert.Equal(t, uint64(2), summary.TotalActive)
		assert.Equal(t, uint64(2), summary.TotalManual)
		assert.Equal(t, uint64(1), summary.TotalConfirmed)
	})

	h.published(t, user, 90, corev1.RiskState_CRITICAL)
	h.closeDetections(t, a, current)
	h.clear(t, user)
	closed := h.detection(t, b)
	require.NotNil(t, closed.Status.ClosedAt)
	require.Equal(t, riskv1.Detection_Status_CLOSED, closed.Status.State)
	require.Zero(t, closed.Status.Score)

	h.Eventually(t, "the audit log to identify both incident responders", eeharness.IngestionBudget, func(ctx context.Context) error {
		logs, err := h.AuditLogC().ListAuditLog(ctx, &visibilityv1.ListAuditLogRequest{ResourceRef: ref, From: from})
		if err != nil {
			return err
		}
		var created, commented, assigned, resolved bool
		for _, item := range logs.Items {
			e := item.Entry
			if e.ResourceRef.GetUid() != ref.Uid || e.SessionRef.GetUid() == "" || e.Package != "octelium.api.main.risk.v1" {
				return errors.Errorf("incorrect audit entry for %s: %v", ref.Name, e)
			}
			switch e.Method {
			case "CreateDetection":
				created = e.UserRef.GetUid() == b.Status.GetManual().UserRef.Uid
			case "CreateDetectionComment":
				commented = e.UserRef.GetUid() == analyst.Metadata.Uid
			case "TriageDetection":
				if e.UserRef.GetUid() == analyst.Metadata.Uid {
					assigned = slices.Contains(e.ChangedPaths, "status.triage.assigneeRef")
				} else {
					resolved = e.UserRef.GetUid() == b.Status.GetManual().UserRef.Uid && slices.Contains(e.ChangedPaths, "status.triage.verdict")
				}
			}
		}
		if !created || !commented || !assigned || !resolved {
			return errors.Errorf("created=%v commented=%v assigned=%v resolved=%v", created, commented, assigned, resolved)
		}
		return nil
	})

	h.RestartEnterprise(t, "riskman")
	h.waitReady(t)
	t.Run("ActivitySurvivesRestart", func(t *testing.T) {
		var items []*riskv1.DetectionActivity
		for page := range uint32(2) {
			list, err := h.risk.ListDetectionActivity(t.Context(), &riskv1.ListDetectionActivityOptions{
				DetectionRef: ref, Common: &metav1.CommonListOptions{ItemsPerPage: 2, Page: page,
					OrderBy: &metav1.CommonListOptions_OrderBy{Mode: metav1.CommonListOptions_OrderBy_ASC}},
			})
			require.Nil(t, err)
			require.Equal(t, uint32(4), list.ListResponseMeta.TotalCount)
			require.Equal(t, page == 0, list.ListResponseMeta.HasMore)
			require.Len(t, list.Items, 2)
			items = append(items, list.Items...)
		}
		assert.Equal(t, b.Status.GetManual().UserRef.Uid, items[0].UserRef.Uid)
		assert.Equal(t, comment.Uid, items[1].Uid)
		assert.Equal(t, comment.GetComment().Text, items[1].GetComment().GetText())
		assert.Equal(t, analyst.Metadata.Uid, items[2].GetTriage().NewValue.AssigneeRef.Uid)
		assert.Equal(t, riskv1.Detection_Status_Triage_TRUE_POSITIVE, items[3].GetTriage().OldValue.Verdict)
		assert.Equal(t, riskv1.Detection_Status_Triage_FALSE_POSITIVE, items[3].GetTriage().NewValue.Verdict)
	})
	_, err = h.risk.TriageDetection(t.Context(), &riskv1.TriageDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{umetav1.GetObjectReference(closed)},
		Status:        riskv1.Detection_Status_Triage_OPEN, Unassign: true, Reason: "New evidence from the owner",
	})
	require.Nil(t, err)
	reopened := h.detection(t, b)
	assert.Equal(t, closed.Status.ClosedAt.AsTime(), reopened.Status.ClosedAt.AsTime())
	assert.Nil(t, reopened.Status.Triage.AssigneeRef)
	assert.Equal(t, riskv1.Detection_Status_Triage_VERDICT_UNSET, reopened.Status.Triage.Verdict)
	require.NotNil(t, reopened.Status.ExpiresAt)
	h.published(t, user, 90, corev1.RiskState_CRITICAL)
	h.closeDetections(t, reopened)
	h.clear(t, user)
}

func testRiskConcurrentTriage(t *testing.T, ch *harness.H) {
	h := newRiskCluster(t, ch)
	svc := h.NewPublicService(t, "default")
	policies := eeharness.ServicePolicy("payroll", svc)
	policies[0].Spec.Rules = append(policies[0].Spec.Rules, harness.MatchRule("session-risk", -2,
		corev1.Policy_Spec_Rule_DENY, `has(ctx.session.status.risk) && ctx.session.status.risk.score >= 51`))
	usr := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{InlinePolicies: policies})
	var tokens []string
	var items []*riskv1.Detection
	for range 3 {
		token, ref := h.session(t, usr)
		h.WaitAllowed(t, h.ServiceClient(svc, token))
		tokens = append(tokens, token)
		items = append(items, h.manual(t, ref, riskv1.Severity_HIGH, 65, nil))
	}
	for _, token := range tokens {
		h.WaitDenied(t, h.ServiceClient(svc, token))
	}

	type review struct {
		actor  *corev1.User
		client riskv1.MainServiceClient
		req    *riskv1.TriageDetectionRequest
		err    error
	}
	var reviews []*review
	for i := range 2 {
		actor := h.CreateWorkloadUser(t, &corev1.User_Spec_Authorization{
			InlinePolicies: eeharness.APIPolicy("incident-response", riskv1.MainService_ServiceDesc.ServiceName),
		})
		reviews = append(reviews, &review{
			actor: actor, client: riskv1.NewMainServiceClient(h.UserConn(t, actor)),
			req: closeRiskRequest(items[i], items[2]),
		})
	}
	reviews[1].req.Verdict = riskv1.Detection_Status_Triage_BENIGN_POSITIVE
	reviews[1].req.Reason = "The owner was testing a new deployment"
	start := make(chan struct{})
	done := make(chan int, len(reviews))
	ctx, cancel := h.Ctx(t)
	defer cancel()
	for i, r := range reviews {
		go func() {
			<-start
			_, r.err = r.client.TriageDetection(ctx, r.req)
			done <- i
		}()
	}
	close(start)
	winner, loser := <-done, <-done
	if reviews[winner].err != nil {
		winner, loser = loser, winner
	}
	require.Nil(t, reviews[winner].err)
	require.Equal(t, codes.FailedPrecondition, status.Code(reviews[loser].err))
	for _, i := range []int{winner, 2} {
		closed := h.detection(t, items[i])
		require.Equal(t, riskv1.Detection_Status_CLOSED, closed.Status.State)
		require.Equal(t, reviews[winner].actor.Metadata.Uid, closed.Status.Triage.UserRef.Uid)
		require.Equal(t, reviews[winner].req.Verdict, closed.Status.Triage.Verdict)
		h.clear(t, closed.Status.EntityRef)
		h.WaitAllowed(t, h.ServiceClient(svc, tokens[i]))
	}
	remaining := h.detection(t, items[loser])
	require.Equal(t, items[loser].Metadata.ResourceVersion, remaining.Metadata.ResourceVersion)
	h.published(t, remaining.Status.EntityRef, 65, corev1.RiskState_HIGH)
	h.WaitDenied(t, h.ServiceClient(svc, tokens[loser]))
	user := umetav1.GetObjectReference(usr)
	top, err := h.visibility.ListDetectionTop(t.Context(), &vriskv1.ListDetectionTopRequest{
		UserRef: user, Dimension: vriskv1.ListDetectionTopRequest_USER,
	})
	require.Nil(t, err)
	require.Len(t, top.Items, 1)
	require.Equal(t, user.Uid, top.Items[0].Key)
	require.Equal(t, uint64(3), top.Items[0].Count)
	require.Equal(t, uint64(1), top.Items[0].TotalActive)
	series, err := h.visibility.GetDetectionDataPoint(t.Context(), &vriskv1.GetDetectionDataPointRequest{
		UserRef: user, Basis: vriskv1.GetDetectionDataPointRequest_CLOSED_AT,
	})
	require.Nil(t, err)
	var count int64
	for _, point := range series.Datapoints {
		count += point.Count
	}
	require.Equal(t, int64(2), count)
	h.closeDetections(t, remaining)
	h.clear(t, remaining.Status.EntityRef)
	h.WaitAllowed(t, h.ServiceClient(svc, tokens[loser]))
}
