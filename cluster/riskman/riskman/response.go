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
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

const (
	responseInterval = 15 * time.Second
	responseBudget   = 10 * time.Second
	responseBatch    = 500
	responseHorizon  = time.Hour
	responseRepeat   = time.Hour
	approvalTimeout  = 24 * time.Hour
	maxActionPrefix  = 23
	maxRecentActions = 100
)

type responseCtx struct {
	cfg      *riskv1.ClusterConfig
	policies []*riskv1.ResponsePolicy
	rules    map[string]*riskv1.DetectionRule
	counts   map[string]int
	errs     map[string]string
	now      time.Time
}

type decision struct {
	responses []*riskv1.Detection_Status_Response
	actions   []*riskv1.ResponseAction
}

func (s *Server) runResponses(ctx context.Context) {
	runLoop(ctx, responseInterval, func(ctx context.Context) {
		if err := s.respond(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
			zap.L().Warn("Could not evaluate the ResponsePolicies", zap.Error(err))
		}
	})
}

func (s *Server) setResponseRun(now time.Time, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.responseRunAt = now
	s.responseError = ""
	if err != nil {
		s.responseError = err.Error()
	}
}

func (s *Server) getResponseState(ctx context.Context, q queryer) (*riskv1.GetStatusResponse_ResponseState, error) {
	now := time.Now().UTC()
	ret := &riskv1.GetStatusResponse_ResponseState{}

	s.mu.Lock()
	if !s.responseRunAt.IsZero() {
		ret.LastRunAt = pbutils.Timestamp(s.responseRunAt)
	}
	ret.LastError = s.responseError
	s.mu.Unlock()

	b := &builder{}
	var oldest sql.NullTime
	if err := queryRows(ctx, q, fmt.Sprintf(`SELECT COUNT(*), MIN(%s) FROM detection WHERE %s`,
		triggerExpr, getCandidateCond(b, now)), b.args, func(row rowScanner) error {
		return row.Scan(&ret.PendingCount, &oldest)
	}); err != nil {
		return nil, err
	}
	ret.OldestPendingAt = toTimestamp(oldest)

	return ret, nil
}

func (s *Server) getPolicyError(uid string) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.policyErrors[uid]
}

func (s *Server) setPolicyErrors(errs map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.policyErrors = errs
}

const triggerExpr = `greatest(active_at, last_match_at)`

func getCandidateCond(b *builder, now time.Time) string {
	return fmt.Sprintf(`origin = %d AND mode = %d AND closed_at IS NULL AND %s >= %s
AND (responded_match_at IS NULL OR last_match_at > responded_match_at) AND %s = %d`,
		originRule, riskv1.DetectionRule_Spec_ALERT, triggerExpr, b.p(now.Add(-responseHorizon)),
		stateExpr(b, now), riskv1.Detection_Status_ACTIVE)
}

func getTriggerAt(det *detection) time.Time {
	activeAt, lastMatchAt := det.item.Status.ActiveAt.AsTime(), det.item.Status.LastMatchAt.AsTime()
	if lastMatchAt.After(activeAt) {
		return lastMatchAt
	}

	return activeAt
}

func getPolicyTime(md *metav1.Metadata) time.Time {
	ret := md.GetCreatedAt().AsTime()
	if md.GetUpdatedAt() != nil && md.UpdatedAt.AsTime().After(ret) {
		ret = md.UpdatedAt.AsTime()
	}

	return ret
}

func getRuleTime(rule *riskv1.DetectionRule) time.Time {
	if at := rule.GetStatus().GetSpecUpdatedAt(); at != nil {
		return at.AsTime()
	}

	return getPolicyTime(rule.Metadata)
}

func getActionState(policy *riskv1.ResponsePolicy, rule *riskv1.DetectionRule) riskv1.ResponseAction_Status_State {
	switch policy.Spec.Mode {
	case riskv1.ResponsePolicy_Spec_REPORT_ONLY:
		return riskv1.ResponseAction_Status_SIMULATED
	case riskv1.ResponsePolicy_Spec_AUTOMATIC:
		if rule != nil && !getRuleTime(rule).After(getPolicyTime(policy.Metadata)) {
			return riskv1.ResponseAction_Status_APPROVED
		}
		return riskv1.ResponseAction_Status_PENDING_APPROVAL
	default:
		return riskv1.ResponseAction_Status_PENDING_APPROVAL
	}
}

func isProtected(cfg *riskv1.ClusterConfig, usr *corev1.User) bool {
	response := cfg.GetSpec().GetResponse()

	return slices.ContainsFunc(response.GetProtectedUserRefs(), func(ref *metav1.ObjectReference) bool {
		return ref.Uid == usr.Metadata.Uid
	}) || slices.ContainsFunc(response.GetProtectedGroupRefs(), func(ref *metav1.ObjectReference) bool {
		return slices.Contains(usr.GetSpec().GetGroups(), ref.Name)
	})
}

func isResponseDisabled(cfg *riskv1.ClusterConfig, at time.Time) bool {
	enabledAt := cfg.GetStatus().GetResponseEnabledAt()

	return cfg.GetSpec().GetResponse().GetIsDisabled() || (enabledAt != nil && at.Before(enabledAt.AsTime()))
}

func (s *Server) getResponseCtx(ctx context.Context, now time.Time) (*responseCtx, error) {
	cfg, err := s.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return nil, err
	}

	policyList, err := s.octeliumC.RiskC().ListResponsePolicy(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	rules, err := s.listRules(ctx)
	if err != nil {
		return nil, err
	}

	ret := &responseCtx{
		cfg:   cfg,
		rules: make(map[string]*riskv1.DetectionRule),
		errs:  make(map[string]string),
		now:   now,
	}

	for _, rule := range rules {
		ret.rules[rule.Metadata.Uid] = rule
	}

	for _, policy := range policyList.Items {
		if policy.Spec == nil || policy.Spec.IsDisabled {
			continue
		}
		if err := riskutils.ValidateResponsePolicySpec(policy.Spec); err != nil {
			ret.errs[policy.Metadata.Uid] = err.Error()
			continue
		}
		ret.policies = append(ret.policies, policy)
	}

	slices.SortStableFunc(ret.policies, func(a, b *riskv1.ResponsePolicy) int {
		return strings.Compare(a.Metadata.Name, b.Metadata.Name)
	})

	return ret, nil
}

func (s *Server) respond(ctx context.Context, now time.Time) error {
	if !s.isUsersSynced() {
		return nil
	}

	err := s.doRespond(ctx, now)
	s.setResponseRun(now, err)

	return err
}

func (s *Server) doRespond(ctx context.Context, now time.Time) error {
	rc, err := s.getResponseCtx(ctx, now)
	if err != nil {
		return err
	}
	defer s.setPolicyErrors(rc.errs)

	if err := s.dispatchPending(ctx, rc); err != nil {
		return err
	}

	startedAt := time.Now()
	for {
		isFull, err := s.respondBatch(ctx, rc)
		if err != nil {
			return err
		}
		if !isFull || time.Since(startedAt) > responseBudget {
			return nil
		}
	}
}

func (s *Server) getPolicyCounts(ctx context.Context, since time.Time) (map[string]int, error) {
	ret := make(map[string]int)
	err := queryRows(ctx, s.db, `SELECT responses FROM detection WHERE updated_at >= ? AND responses IS NOT NULL`,
		[]any{since}, func(row rowScanner) error {
			var responses []byte
			if err := row.Scan(&responses); err != nil {
				return err
			}
			status := &riskv1.Detection_Status{}
			if err := pbutils.Unmarshal(responses, status); err != nil {
				return err
			}
			for _, response := range status.Responses {
				if response.SkipReason == riskv1.Detection_Status_Response_SKIP_REASON_UNSET &&
					!response.CreatedAt.AsTime().Before(since) {
					ret[response.ResponsePolicyRef.GetUid()] += len(response.ResponseActionRefs)
				}
			}
			return nil
		})

	return ret, err
}

func (s *Server) respondBatch(ctx context.Context, rc *responseCtx) (bool, error) {
	b := &builder{}
	candidates, err := listDetections(ctx, s.db, fmt.Sprintf(`%s ORDER BY %s, uid LIMIT %d`,
		getCandidateCond(b, rc.now), triggerExpr, responseBatch), b.args)
	if err != nil {
		return false, err
	}

	if len(candidates) == 0 {
		return false, nil
	}

	rc.counts, err = s.getPolicyCounts(ctx, rc.now.Add(-time.Hour))
	if err != nil {
		return false, err
	}

	progress := false
	var retErr error
	for _, det := range candidates {
		dec, err := s.decide(ctx, rc, det)
		if err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			retErr = err
			continue
		}

		isWritten, err := s.saveDecision(ctx, det, dec, rc.now)
		if err != nil {
			return false, err
		}
		if !isWritten {
			continue
		}
		progress = true
		dec.addMetrics(ctx)

		for _, action := range dec.actions {
			rc.counts[action.Status.ResponsePolicyRef.Uid]++
		}

		if len(dec.actions) > 0 {
			if err := s.dispatchDetection(ctx, rc, det.item.Metadata.Uid); err != nil {
				return false, err
			}
		}
	}

	if retErr != nil {
		return false, retErr
	}

	return progress && len(candidates) == responseBatch, nil
}

func (s *Server) getCondInput(ctx context.Context, det *detection, now time.Time) (*condInput, error) {
	ret := &condInput{
		det: det.getProto(now),
		now: now,
	}

	status := det.item.Status
	if uid := status.UserRef.GetUid(); uid != "" {
		usr, err := s.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{Uid: uid})
		switch {
		case err == nil:
			ret.usr = usr
		case !grpcerr.IsNotFound(err):
			return nil, err
		}
	}

	if uid := status.SessionRef.GetUid(); uid != "" {
		sess, err := s.octeliumC.CoreC().GetSession(ctx, &rmetav1.GetOptions{Uid: uid})
		switch {
		case err == nil:
			ret.sess = sess
		case !grpcerr.IsNotFound(err):
			return nil, err
		}
	}

	return ret, nil
}

func (s *Server) decide(ctx context.Context, rc *responseCtx, det *detection) (*decision, error) {
	ret := &decision{}
	triggerAt := getTriggerAt(det)

	var in *condInput
	for _, policy := range rc.policies {
		if getPolicyTime(policy.Metadata).After(triggerAt) {
			continue
		}

		if in == nil {
			var err error
			in, err = s.getCondInput(ctx, det, rc.now)
			if err != nil {
				return nil, err
			}
		}

		isMatched, err := s.matchCondition(ctx, policy.Spec.Condition, in)
		if err != nil {
			rc.errs[policy.Metadata.Uid] = err.Error()
		}
		if !isMatched {
			continue
		}

		last := getLastResponse(det, policy)
		if isOver, err := s.isResponseOver(ctx, last, rc.now); err != nil {
			return nil, err
		} else if !isOver {
			continue
		}

		response := &riskv1.Detection_Status_Response{
			ResponsePolicyRef: &metav1.ObjectReference{
				ApiVersion:      uriskv1.APIVersion,
				Kind:            uriskv1.KindResponsePolicy,
				Uid:             policy.Metadata.Uid,
				Name:            policy.Metadata.Name,
				ResourceVersion: policy.Metadata.ResourceVersion,
			},
			CreatedAt: pbutils.Timestamp(rc.now),
		}

		targetRef, isTargetFound := getTarget(policy, in)
		var curRefs []*metav1.ObjectReference
		var effects []*riskv1.ResponseAction_Spec_Effect
		if isTargetFound {
			curRefs, effects, err = s.getCurrentActionRefs(ctx, policy, targetRef, in.usr, rc.now)
			if err != nil {
				return nil, err
			}
		}

		switch {
		case isResponseDisabled(rc.cfg, triggerAt):
			response.SkipReason = riskv1.Detection_Status_Response_DISABLED
		case !isTargetFound:
			response.SkipReason = riskv1.Detection_Status_Response_NO_TARGET
		case isProtected(rc.cfg, in.usr):
			response.SkipReason = riskv1.Detection_Status_Response_PROTECTED
		case len(effects) == 0:
			response.SkipReason = riskv1.Detection_Status_Response_ALREADY_RESPONDED
			response.ResponseActionRefs = curRefs
		case rc.counts[policy.Metadata.Uid]+len(effects) > riskutils.GetMaxActionsPerHour(policy.Spec):
			response.SkipReason = riskv1.Detection_Status_Response_RATE_LIMITED
		default:
			state := getActionState(policy, rc.rules[det.item.Status.DetectionRuleRef.GetUid()])
			for _, effect := range effects {
				action := newAction(policy, det, effect, state, targetRef, in.usr, rc.now)
				response.ResponseActionRefs = append(response.ResponseActionRefs, &metav1.ObjectReference{
					ApiVersion: uriskv1.APIVersion,
					Kind:       uriskv1.KindResponseAction,
					Name:       action.Metadata.Name,
				})
				ret.actions = append(ret.actions, action)
			}
		}

		if !isSameSkip(last, response) {
			ret.responses = append(ret.responses, response)
		}
	}

	return ret, nil
}

func getLastResponse(det *detection, policy *riskv1.ResponsePolicy) *riskv1.Detection_Status_Response {
	for _, response := range slices.Backward(det.item.Status.Responses) {
		if isSameVersion(response.ResponsePolicyRef, policy.Metadata) {
			return response
		}
	}

	return nil
}

func isSameVersion(ref *metav1.ObjectReference, md *metav1.Metadata) bool {
	return ref.GetUid() == md.Uid && ref.GetResourceVersion() == md.ResourceVersion
}

func isSameSkip(last, response *riskv1.Detection_Status_Response) bool {
	return last != nil && response.SkipReason != riskv1.Detection_Status_Response_SKIP_REASON_UNSET &&
		last.SkipReason == response.SkipReason &&
		slices.EqualFunc(last.ResponseActionRefs, response.ResponseActionRefs, isSameRef)
}

func (s *Server) isResponseOver(ctx context.Context,
	response *riskv1.Detection_Status_Response, now time.Time) (bool, error) {
	for _, ref := range response.GetResponseActionRefs() {
		action, err := s.octeliumC.RiskC().GetResponseAction(ctx, &rmetav1.GetOptions{Uid: ref.Uid, Name: ref.Name})
		if err != nil {
			if grpcerr.IsNotFound(err) {
				continue
			}
			return false, err
		}

		switch action.Status.State {
		case riskv1.ResponseAction_Status_CANCELLED:
		case riskv1.ResponseAction_Status_COMPLETED, riskv1.ResponseAction_Status_SIMULATED:
			startedAt := action.Metadata.CreatedAt.AsTime()
			if action.Status.StartedAt != nil {
				startedAt = action.Status.StartedAt.AsTime()
			}
			if isActionCurrent(action, now) || now.Before(startedAt.Add(responseRepeat)) {
				return false, nil
			}
		default:
			return false, nil
		}
	}

	return true, nil
}

func isActionCurrent(action *riskv1.ResponseAction, now time.Time) bool {
	switch action.Status.State {
	case riskv1.ResponseAction_Status_PENDING_APPROVAL, riskv1.ResponseAction_Status_APPROVED,
		riskv1.ResponseAction_Status_APPLYING, riskv1.ResponseAction_Status_APPLIED,
		riskv1.ResponseAction_Status_REVERTING:
		return true
	case riskv1.ResponseAction_Status_SIMULATED:
		return now.Before(action.Metadata.CreatedAt.AsTime().Add(riskutils.GetEffectDuration(action.Spec.Effect)))
	default:
		return false
	}
}

func (s *Server) getCurrentActionRefs(ctx context.Context, policy *riskv1.ResponsePolicy,
	targetRef *metav1.ObjectReference, usr *corev1.User,
	now time.Time) ([]*metav1.ObjectReference, []*riskv1.ResponseAction_Spec_Effect, error) {
	itemList, err := s.octeliumC.RiskC().ListResponseAction(ctx, &rmetav1.ListOptions{
		Paginate:     true,
		ItemsPerPage: maxRecentActions,
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("status.responsePolicyRef.uid", policy.Metadata.Uid),
			urscsrv.FilterFieldEQValStr("status.userRef.uid", usr.Metadata.Uid),
		},
		OrderBy: []*rmetav1.ListOptions_OrderBy{
			{
				Type: rmetav1.ListOptions_OrderBy_TYPE_CREATED_AT,
				Mode: rmetav1.ListOptions_OrderBy_MODE_DESC,
			},
		},
	})
	if err != nil {
		return nil, nil, err
	}

	var ret []*metav1.ObjectReference
	var effects []*riskv1.ResponseAction_Spec_Effect
	for _, effect := range policy.Spec.Effects {
		idx := slices.IndexFunc(itemList.Items, func(action *riskv1.ResponseAction) bool {
			return isActionCurrent(action, now) && isSameRef(action.Spec.EntityRef, targetRef) &&
				pbutils.IsEqual(action.Spec.Effect, effect) && !isActionOutdated(action, policy)
		})
		if idx < 0 {
			effects = append(effects, effect)
			continue
		}

		md := itemList.Items[idx].Metadata
		ret = append(ret, getRiskRef(uriskv1.KindResponseAction, md.Uid, md.Name))
	}

	return ret, effects, nil
}

func isActionOutdated(action *riskv1.ResponseAction, policy *riskv1.ResponsePolicy) bool {
	switch action.Status.State {
	case riskv1.ResponseAction_Status_PENDING_APPROVAL, riskv1.ResponseAction_Status_APPROVED:
		return !isSameVersion(action.Status.ResponsePolicyRef, policy.Metadata)
	default:
		return false
	}
}

func getTarget(policy *riskv1.ResponsePolicy, in *condInput) (*metav1.ObjectReference, bool) {
	if in.usr == nil {
		return nil, false
	}

	switch policy.Spec.Target {
	case riskv1.EntityRisk_SESSION:
		if in.sess == nil || in.sess.GetStatus().GetUserRef().GetUid() != in.usr.Metadata.Uid {
			return nil, false
		}
		return getRef(in.det.Status.SessionRef.Kind, in.sess.Metadata.Uid, in.sess.Metadata.Name), true
	default:
		return getRef(in.det.Status.UserRef.Kind, in.usr.Metadata.Uid, in.usr.Metadata.Name), true
	}
}

func newAction(policy *riskv1.ResponsePolicy, det *detection, effect *riskv1.ResponseAction_Spec_Effect,
	state riskv1.ResponseAction_Status_State, targetRef *metav1.ObjectReference,
	usr *corev1.User, now time.Time) *riskv1.ResponseAction {
	md := det.item.Metadata

	ret := &riskv1.ResponseAction{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindResponseAction,
		Metadata: &metav1.Metadata{
			Name: getRandomName(policy.Metadata.Name, maxActionPrefix),
		},
		Spec: &riskv1.ResponseAction_Spec{
			EntityRef: targetRef,
			Effect:    pbutils.Clone(effect).(*riskv1.ResponseAction_Spec_Effect),
			Reason: fmt.Sprintf("The %s Detection %s matched the ResponsePolicy %s",
				det.item.Status.Severity, md.Name, policy.Metadata.Name),
			DetectionRef: getRiskRef(uriskv1.KindDetection, md.Uid, md.Name),
		},
		Status: &riskv1.ResponseAction_Status{
			State:   state,
			UserRef: getRef(det.item.Status.UserRef.Kind, usr.Metadata.Uid, usr.Metadata.Name),
			ResponsePolicyRef: &metav1.ObjectReference{
				ApiVersion:      uriskv1.APIVersion,
				Kind:            uriskv1.KindResponsePolicy,
				Uid:             policy.Metadata.Uid,
				Name:            policy.Metadata.Name,
				ResourceVersion: policy.Metadata.ResourceVersion,
			},
			Severity: det.item.Status.Severity,
		},
	}

	if ruleRef := det.item.Status.DetectionRuleRef; ruleRef != nil {
		ret.Status.DetectionRuleRef = getRiskRef(uriskv1.KindDetectionRule, ruleRef.Uid, ruleRef.Name)
	}

	if state == riskv1.ResponseAction_Status_PENDING_APPROVAL {
		ret.Status.ApprovalExpiresAt = pbutils.Timestamp(now.Add(approvalTimeout))
	}

	return ret
}

func (s *Server) saveDecision(ctx context.Context, det *detection, dec *decision, now time.Time) (bool, error) {
	isWritten := false
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		items, err := listDetections(ctx, tx, `uid = ?`, []any{det.item.Metadata.Uid})
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}

		cur := items[0]
		if cur.item.Metadata.ResourceVersion != det.item.Metadata.ResourceVersion {
			return nil
		}
		isWritten = true

		if len(dec.responses) == 0 {
			_, err := tx.ExecContext(ctx, `UPDATE detection SET responded_match_at = last_match_at WHERE uid = ?`,
				cur.item.Metadata.Uid)
			return err
		}

		cur.snapshot(now)
		cur.item.Status.Responses = append(cur.item.Status.Responses, dec.responses...)
		cur.actions = append(cur.actions, dec.actions...)
		cur.respondedMatchAt = cur.item.Status.LastMatchAt.AsTime()

		return s.saveDetection(ctx, tx, cur, nil, "", now)
	})

	return isWritten, err
}

func (s *Server) dispatchPending(ctx context.Context, rc *responseCtx) error {
	var uids []string
	if err := queryRows(ctx, s.db, fmt.Sprintf(`SELECT uid FROM detection
WHERE actions IS NOT NULL ORDER BY updated_at, uid LIMIT %d`, responseBatch), nil,
		func(row rowScanner) error {
			var uid string
			if err := row.Scan(&uid); err != nil {
				return err
			}
			uids = append(uids, uid)
			return nil
		}); err != nil {
		return err
	}

	var retErr error
	for _, uid := range uids {
		if err := s.dispatchDetection(ctx, rc, uid); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			retErr = err
		}
	}

	return retErr
}

func getActionResponse(det *detection, action *riskv1.ResponseAction) *riskv1.Detection_Status_Response {
	for _, response := range det.item.Status.Responses {
		if slices.ContainsFunc(response.ResponseActionRefs, func(ref *metav1.ObjectReference) bool {
			return ref.Name == action.Metadata.Name
		}) {
			return response
		}
	}

	return nil
}

func (s *Server) createAction(ctx context.Context, action *riskv1.ResponseAction) (string, error) {
	created, err := s.octeliumC.RiskC().CreateResponseAction(ctx, action)
	if err == nil {
		return created.Metadata.Uid, nil
	}
	if !grpcerr.AlreadyExists(err) {
		return "", err
	}

	existing, err := s.octeliumC.RiskC().GetResponseAction(ctx, &rmetav1.GetOptions{Name: action.Metadata.Name})
	if err != nil {
		return "", err
	}

	if existing.GetStatus().GetResponsePolicyRef().GetUid() != action.Status.ResponsePolicyRef.Uid ||
		!pbutils.IsEqual(existing.Spec, action.Spec) {
		return "", errActionConflict
	}

	return existing.Metadata.Uid, nil
}

var errActionConflict = errors.New("A different ResponseAction with the same name already exists")

func (s *Server) dispatchDetection(ctx context.Context, rc *responseCtx, uid string) error {
	items, err := listDetections(ctx, s.db, `uid = ?`, []any{uid})
	if err != nil || len(items) == 0 {
		return err
	}
	det := items[0]

	var retErr error
	var pending []*riskv1.ResponseAction
	for _, action := range det.actions {
		response := getActionResponse(det, action)
		if response == nil {
			continue
		}

		if isResponseDisabled(rc.cfg, response.CreatedAt.AsTime()) {
			response.ResponseActionRefs = slices.DeleteFunc(response.ResponseActionRefs,
				func(ref *metav1.ObjectReference) bool {
					return ref.Name == action.Metadata.Name
				})
			if len(response.ResponseActionRefs) == 0 {
				response.SkipReason = riskv1.Detection_Status_Response_DISABLED
			}
			continue
		}

		actionUID, err := s.createAction(ctx, action)
		switch {
		case err == nil:
			for _, ref := range response.ResponseActionRefs {
				if ref.Name == action.Metadata.Name {
					ref.Uid = actionUID
				}
			}
		case errors.Is(err, errActionConflict):
			rc.errs[action.Status.ResponsePolicyRef.Uid] = fmt.Sprintf("%s: %s", err.Error(), action.Metadata.Name)
		default:
			pending = append(pending, action)
			retErr = err
		}
	}

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		items, err := listDetections(ctx, tx, `uid = ?`, []any{uid})
		if err != nil || len(items) == 0 {
			return err
		}

		cur := items[0]
		if len(cur.actions) == 0 {
			return nil
		}

		cur.snapshot(rc.now)
		cur.item.Status.Responses = det.item.Status.Responses
		cur.actions = pending

		return s.saveDetection(ctx, tx, cur, nil, "", rc.now)
	}); err != nil {
		return err
	}

	return retErr
}
