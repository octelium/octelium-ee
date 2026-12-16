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
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
)

const (
	riskInterval            = 15 * time.Second
	approvalTimeout         = 24 * time.Hour
	detectionTriggerHorizon = time.Hour
	maxActionPrefix         = 29
	actionPrefixRandom      = 8
)

type responseEntity struct {
	key       string
	userRef   *metav1.ObjectReference
	sessRef   *metav1.ObjectReference
	risk      *entityRisk
	detection *riskv1.Detection
}

type responseEpisode struct {
	key         string
	prefix      string
	userRef     *metav1.ObjectReference
	sessRef     *metav1.ObjectReference
	actionState riskv1.ResponseAction_Status_State
	effectMask  uint32
}

type dimUser struct {
	name   string
	groups []string
}

func (s *Server) runRisk(ctx context.Context) {
	runLoop(ctx, riskInterval, func(ctx context.Context) {
		now := time.Now().UTC()
		if err := s.withTx(ctx, func(tx *sql.Tx) error {
			return s.refreshEntityRisks(ctx, tx, now)
		}); err != nil {
			zap.L().Warn("Could not refresh entity risks", zap.Error(err))
			return
		}
		if err := s.syncResponses(ctx, now); err != nil {
			zap.L().Warn("Could not sync ResponsePolicies", zap.Error(err))
		}
	})
}

func (s *Server) getDimUsers(ctx context.Context) (map[string]*dimUser, error) {
	ret := make(map[string]*dimUser)
	if err := queryRows(ctx, s.db, `SELECT uid, name, groups FROM dim_user`, nil, func(row rowScanner) error {
		var uid string
		var name sql.NullString
		var groups any
		if err := row.Scan(&uid, &name, &groups); err != nil {
			return err
		}
		ret[uid] = &dimUser{name: name.String, groups: toStrings(groups)}
		return nil
	}); err != nil {
		return nil, err
	}

	return ret, nil
}

func isProtectedUser(cfg *riskv1.ClusterConfig_Spec, uid string, usr *dimUser) bool {
	return slices.ContainsFunc(cfg.GetResponse().GetProtectedUserRefs(), func(ref *metav1.ObjectReference) bool {
		return ref.Uid == uid
	}) || slices.ContainsFunc(cfg.GetResponse().GetProtectedGroupRefs(), func(ref *metav1.ObjectReference) bool {
		return slices.Contains(usr.groups, ref.Name)
	})
}

func getEntityKey(kind, uid string) string {
	return kind + ":" + uid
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

func getDetectionSession(det *riskv1.Detection) *metav1.ObjectReference {
	if det.Status.GetThreshold() != nil &&
		!slices.ContainsFunc(det.Status.GroupBy, func(itm *riskv1.Detection_Status_FieldValue) bool {
			return itm.Field == riskv1.Event_SESSION
		}) {
		return nil
	}

	return det.Status.SessionRef
}

func (s *Server) getPolicyEntities(ctx context.Context,
	policy *riskv1.ResponsePolicy, now time.Time) ([]*responseEntity, error) {
	trigger := policy.Spec.Trigger

	if riskLevel := trigger.GetRiskLevel(); riskLevel != nil {
		items, err := listEntityRisks(ctx, s.db, `kind = $1 AND level >= $2 AND expires_at > $3`,
			[]any{int32(riskLevel.Kind), int32(riskLevel.MinLevel), now})
		if err != nil {
			return nil, err
		}

		ret := make([]*responseEntity, 0, len(items))
		for _, item := range items {
			ref := item.entityRef()
			ent := &responseEntity{
				key:     getEntityKey(ref.Kind, ref.Uid),
				userRef: item.userRef(),
				risk:    item,
			}
			if item.kind == riskv1.EntityRisk_SESSION {
				ent.sessRef = ref
			}
			ret = append(ret, ent)
		}

		return ret, nil
	}

	createdAfter := now.Add(-detectionTriggerHorizon)
	if createdAt := policy.Metadata.CreatedAt.AsTime(); createdAt.After(createdAfter) {
		createdAfter = createdAt
	}

	b := &builder{}
	conds := []string{
		fmt.Sprintf("created_at >= %s", b.p(createdAfter)),
		fmt.Sprintf("severity >= %s", b.p(int32(trigger.GetDetection().GetMinSeverity()))),
		"NOT is_partial", "user_uid IS NOT NULL", "rule_uid IN (SELECT uid FROM rule_state)",
		fmt.Sprintf("review_state NOT IN (%d, %d)",
			riskv1.Detection_Status_Review_BENIGN_POSITIVE, riskv1.Detection_Status_Review_FALSE_POSITIVE),
	}
	if refs := trigger.GetDetection().GetDetectionRuleRefs(); len(refs) > 0 {
		uids := make([]any, 0, len(refs))
		for _, ref := range refs {
			uids = append(uids, ref.Uid)
		}
		conds = append(conds, b.in("rule_uid", uids))
	}

	detections, err := listDetections(ctx, s.db,
		strings.Join(conds, " AND ")+" ORDER BY created_at, uid", b.args)
	if err != nil {
		return nil, err
	}

	ret := make([]*responseEntity, 0, len(detections))
	for _, det := range detections {
		ret = append(ret, &responseEntity{
			key:       getEntityKey(uriskv1.KindDetection, det.item.Metadata.Uid),
			userRef:   det.item.Status.UserRef,
			sessRef:   getDetectionSession(det.item),
			detection: det.item,
		})
	}

	return ret, nil
}

func (s *Server) matchesCondition(ctx context.Context,
	policy *riskv1.ResponsePolicy, ent *responseEntity, now time.Time) (bool, error) {
	if policy.Spec.Condition == nil {
		return true, nil
	}

	usr, err := s.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{Uid: ent.userRef.GetUid()})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	ctxMap := map[string]any{
		"user": pbutils.MustConvertToMap(ucorev1.GetEffectiveUser(usr, now)),
	}

	if ent.sessRef != nil {
		sess, err := s.octeliumC.CoreC().GetSession(ctx, &rmetav1.GetOptions{Uid: ent.sessRef.Uid})
		switch {
		case err == nil:
			ctxMap["session"] = pbutils.MustConvertToMap(ucorev1.GetEffectiveSession(sess, now))
		case !grpcerr.IsNotFound(err):
			return false, err
		}
	}

	if ent.detection != nil {
		ctxMap["detection"] = pbutils.MustConvertToMap(ent.detection)
	}

	if ent.risk != nil {
		risks, err := getEntityRisksProto(ctx, s.db, []*entityRisk{ent.risk}, now)
		if err != nil {
			return false, err
		}
		ctxMap["entityRisk"] = pbutils.MustConvertToMap(risks[0])
	}

	return s.celEngine.EvalCondition(ctx, policy.Spec.Condition, map[string]any{
		"ctx": ctxMap,
	})
}

func getActionState(mode riskv1.ResponsePolicy_Spec_Mode, isRateLimited bool) riskv1.ResponseAction_Status_State {
	switch {
	case mode == riskv1.ResponsePolicy_Spec_REPORT_ONLY:
		return riskv1.ResponseAction_Status_SIMULATED
	case mode == riskv1.ResponsePolicy_Spec_AUTOMATIC && !isRateLimited:
		return riskv1.ResponseAction_Status_APPROVED
	default:
		return riskv1.ResponseAction_Status_PENDING_APPROVAL
	}
}

func getActionPrefix(policyName string) string {
	prefix := policyName
	if len(prefix) > maxActionPrefix {
		prefix = strings.TrimRight(prefix[:maxActionPrefix], "-")
	}

	return fmt.Sprintf("%s-%s", prefix, utilrand.GetRandomStringLowercase(actionPrefixRandom))
}

func getPolicyRevision(spec *riskv1.ResponsePolicy_Spec) string {
	specBytes, _ := proto.MarshalOptions{Deterministic: true}.Marshal(spec)

	return vutils.Sha256SumHex(specBytes)[:32]
}

func getTargetRef(policy *riskv1.ResponsePolicy, userRef, sessRef *metav1.ObjectReference) *metav1.ObjectReference {
	if policy.Spec.Target == riskv1.EntityRisk_SESSION {
		return sessRef
	}

	return userRef
}

func (s *Server) syncResponses(ctx context.Context, now time.Time) error {
	if !s.isUsersSynced() {
		return nil
	}

	cfg, err := s.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return err
	}

	policyList, err := s.octeliumC.RiskC().ListResponsePolicy(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return err
	}

	var policies []*riskv1.ResponsePolicy
	active := make(map[string]bool)
	for _, policy := range policyList.Items {
		if policy.Spec == nil || policy.Spec.IsDisabled {
			continue
		}
		policies = append(policies, policy)
		active[policy.Metadata.Uid] = true
	}

	if err := s.endStaleEpisodes(ctx, active, now); err != nil {
		return err
	}

	if len(policies) == 0 {
		s.setPolicyErrors(nil)
		return nil
	}

	if _, err := s.listActiveRules(ctx, now); err != nil {
		return err
	}

	users, err := s.getDimUsers(ctx)
	if err != nil {
		return err
	}

	errs := make(map[string]string)
	for _, policy := range policies {
		if err := s.syncResponsePolicy(ctx, policy, cfg.Spec, users, now); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			zap.L().Warn("Could not sync ResponsePolicy",
				zap.String("name", policy.Metadata.Name), zap.Error(err))
			errs[policy.Metadata.Uid] = err.Error()
		}
	}
	s.setPolicyErrors(errs)

	return nil
}

func (s *Server) endStaleEpisodes(ctx context.Context, active map[string]bool, now time.Time) error {
	var stale []string
	if err := queryRows(ctx, s.db, `SELECT DISTINCT policy_uid FROM response_episode WHERE ended_at IS NULL`, nil,
		func(row rowScanner) error {
			var uid string
			if err := row.Scan(&uid); err != nil {
				return err
			}
			if !active[uid] {
				stale = append(stale, uid)
			}
			return nil
		}); err != nil {
		return err
	}

	for _, uid := range stale {
		if err := s.execTx(ctx,
			`UPDATE response_episode SET ended_at = ? WHERE policy_uid = ? AND ended_at IS NULL`, now, uid); err != nil {
			return err
		}
	}

	return nil
}

func (s *Server) syncResponsePolicy(ctx context.Context, policy *riskv1.ResponsePolicy,
	cfg *riskv1.ClusterConfig_Spec, users map[string]*dimUser, now time.Time) error {
	if err := riskutils.ValidateResponsePolicySpec(policy.Spec); err != nil {
		return err
	}

	uid := policy.Metadata.Uid
	revision := getPolicyRevision(policy.Spec)

	if err := s.execTx(ctx, `
DELETE FROM response_episode
WHERE policy_uid = ? AND ended_at IS NULL AND policy_revision <> ? AND (NOT is_done OR action_state = 0)`,
		uid, revision); err != nil {
		return err
	}

	items, err := s.getPolicyEntities(ctx, policy, now)
	if err != nil {
		return err
	}

	entities := make(map[string]*responseEntity)
	var keys []string
	for _, ent := range items {
		usr := users[ent.userRef.GetUid()]
		if usr == nil || isProtectedUser(cfg, ent.userRef.Uid, usr) ||
			getTargetRef(policy, ent.userRef, ent.sessRef) == nil {
			continue
		}
		entities[ent.key] = ent
		keys = append(keys, ent.key)
	}

	seen := make(map[string]bool)
	if err := queryRows(ctx, s.db, `SELECT entity_key, ended_at IS NULL FROM response_episode WHERE policy_uid = $1`,
		[]any{uid}, func(row rowScanner) error {
			var key string
			var isActive bool
			if err := row.Scan(&key, &isActive); err != nil {
				return err
			}
			if isActive || strings.HasPrefix(key, uriskv1.KindDetection+":") {
				seen[key] = isActive
			}
			return nil
		}); err != nil {
		return err
	}

	for key, isActive := range seen {
		if !isActive || entities[key] != nil {
			continue
		}
		if err := s.execTx(ctx,
			`UPDATE response_episode SET ended_at = ? WHERE policy_uid = ? AND entity_key = ? AND ended_at IS NULL`,
			now, uid, key); err != nil {
			return err
		}
	}

	if cfg.GetResponse().GetIsDisabled() {
		return nil
	}

	var retErr error
	for _, key := range keys {
		if _, ok := seen[key]; ok {
			continue
		}
		if err := s.startEpisode(ctx, policy, revision, entities[key], now); err != nil {
			retErr = err
		}
	}

	if err := s.createEpisodeActions(ctx, policy, entities, now); err != nil {
		retErr = err
	}

	return retErr
}

func (s *Server) execTx(ctx context.Context, query string, args ...any) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	})
}

func isActiveAction(state riskv1.ResponseAction_Status_State) bool {
	switch state {
	case riskv1.ResponseAction_Status_PENDING_APPROVAL, riskv1.ResponseAction_Status_APPROVED,
		riskv1.ResponseAction_Status_APPLIED:
		return true
	default:
		return false
	}
}

func getEffectName(effect *riskv1.ResponseAction_Spec_Effect) string {
	switch effect.GetType().(type) {
	case *riskv1.ResponseAction_Spec_Effect_RestrictAccess_:
		return "restrictAccess"
	case *riskv1.ResponseAction_Spec_Effect_RevokeSessions_:
		return "revokeSessions"
	case *riskv1.ResponseAction_Spec_Effect_RequireReauthentication_:
		return "requireReauthentication"
	default:
		return ""
	}
}

func (s *Server) getPolicyEffects(ctx context.Context, policy *riskv1.ResponsePolicy,
	targetRef *metav1.ObjectReference, prefix string) ([]int, error) {
	actionList, err := s.octeliumC.RiskC().ListResponseAction(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("spec.entityRef.uid", targetRef.Uid),
			urscsrv.FilterFieldEQValStr("status.responsePolicyRef.uid", policy.Metadata.Uid),
		},
	})
	if err != nil {
		return nil, err
	}

	current := make(map[string]bool)
	for _, action := range actionList.Items {
		if isActiveAction(action.GetStatus().GetState()) &&
			(prefix == "" || !strings.HasPrefix(action.Metadata.Name, prefix+"-")) {
			current[getEffectName(action.Spec.Effect)] = true
		}
	}

	var ret []int
	for idx, effect := range policy.Spec.Effects {
		if !current[getEffectName(effect)] {
			ret = append(ret, idx)
		}
	}

	return ret, nil
}

func (s *Server) startEpisode(ctx context.Context, policy *riskv1.ResponsePolicy,
	revision string, ent *responseEntity, now time.Time) error {
	isMatched, err := s.matchesCondition(ctx, policy, ent, now)
	if err != nil {
		return err
	}

	var state riskv1.ResponseAction_Status_State
	var count int
	var effectMask uint32
	if isMatched {
		effects, err := s.getPolicyEffects(ctx, policy, getTargetRef(policy, ent.userRef, ent.sessRef), "")
		if err != nil {
			return err
		}
		count = len(effects)
		for _, idx := range effects {
			effectMask |= 1 << idx
		}
	}

	return s.withTx(ctx, func(tx *sql.Tx) error {
		if count > 0 {
			var recentCount int
			if err := tx.QueryRowContext(ctx, `
SELECT COALESCE(SUM(action_count), 0) FROM response_episode
WHERE policy_uid = ? AND started_at > ? AND action_state = ?`,
				policy.Metadata.Uid, now.Add(-time.Hour),
				int32(riskv1.ResponseAction_Status_APPROVED)).Scan(&recentCount); err != nil {
				return err
			}

			state = getActionState(policy.Spec.Mode,
				recentCount+count > riskutils.GetMaxActionsPerHour(policy.Spec))
		}

		_, err := tx.ExecContext(ctx, `
INSERT INTO response_episode (policy_uid, policy_revision, entity_key, prefix,
	user_uid, user_name, session_uid, session_name, action_state, action_count, effect_mask, started_at, is_done)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			policy.Metadata.Uid, revision, ent.key, getActionPrefix(policy.Metadata.Name),
			nullStr(ent.userRef.GetUid()), nullStr(ent.userRef.GetName()),
			nullStr(ent.sessRef.GetUid()), nullStr(ent.sessRef.GetName()),
			int32(state), count, effectMask, now, count == 0)
		return err
	})
}

func (s *Server) createEpisodeActions(ctx context.Context, policy *riskv1.ResponsePolicy,
	entities map[string]*responseEntity, now time.Time) error {
	var episodes []*responseEpisode
	if err := queryRows(ctx, s.db, `
SELECT entity_key, prefix, user_uid, user_name, session_uid, session_name, action_state, COALESCE(effect_mask, 255)
FROM response_episode WHERE policy_uid = $1 AND ended_at IS NULL AND NOT is_done ORDER BY started_at`,
		[]any{policy.Metadata.Uid}, func(row rowScanner) error {
			ep := &responseEpisode{}
			var userUID, userName, sessionUID, sessionName sql.NullString
			if err := row.Scan(&ep.key, &ep.prefix,
				&userUID, &userName, &sessionUID, &sessionName, &ep.actionState, &ep.effectMask); err != nil {
				return err
			}
			ep.userRef = getRef(ucorev1.KindUser, userUID.String, userName.String)
			ep.sessRef = getRef(ucorev1.KindSession, sessionUID.String, sessionName.String)
			episodes = append(episodes, ep)
			return nil
		}); err != nil {
		return err
	}

	var retErr error
	for _, ep := range episodes {
		ent, ok := entities[ep.key]
		if !ok {
			continue
		}

		if err := s.createActions(ctx, policy, ep, ent, now); err != nil {
			retErr = err
			continue
		}

		if err := s.execTx(ctx,
			`UPDATE response_episode SET is_done = true WHERE policy_uid = ? AND entity_key = ? AND ended_at IS NULL`,
			policy.Metadata.Uid, ep.key); err != nil {
			return err
		}
	}

	return retErr
}

func (s *Server) createActions(ctx context.Context, policy *riskv1.ResponsePolicy,
	ep *responseEpisode, ent *responseEntity, now time.Time) error {
	effects, err := s.getPolicyEffects(ctx, policy, getTargetRef(policy, ep.userRef, ep.sessRef), ep.prefix)
	if err != nil {
		return err
	}

	var detectionRefs []*metav1.ObjectReference
	var reason string
	switch {
	case ent.detection != nil:
		detectionRefs = append(detectionRefs, getRiskRef(uriskv1.KindDetection,
			ent.detection.Metadata.Uid, ent.detection.Metadata.Name))
		reason = fmt.Sprintf("The %s Detection %s has been raised",
			ent.detection.Status.Severity, ent.detection.Metadata.Name)
	case ent.risk != nil:
		risks, err := getEntityRisksProto(ctx, s.db, []*entityRisk{ent.risk}, now)
		if err != nil {
			return err
		}
		for _, contribution := range risks[0].Contributions {
			detectionRefs = append(detectionRefs, contribution.DetectionRef)
		}
		reason = fmt.Sprintf("The risk of the %s %s has reached %s",
			risks[0].EntityRef.Kind, risks[0].EntityRef.Name, risks[0].Level)
	}

	for _, idx := range effects {
		if ep.effectMask&(1<<idx) == 0 {
			continue
		}

		action := newEpisodeAction(policy, ep, idx, now)
		action.Spec.Reason = reason
		action.Spec.DetectionRefs = detectionRefs
		if _, err := s.octeliumC.RiskC().CreateResponseAction(ctx, action); err != nil && !grpcerr.AlreadyExists(err) {
			return err
		}
	}

	return nil
}

func newEpisodeAction(policy *riskv1.ResponsePolicy, ep *responseEpisode, idx int, now time.Time) *riskv1.ResponseAction {
	ret := &riskv1.ResponseAction{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindResponseAction,
		Metadata: &metav1.Metadata{
			Name: fmt.Sprintf("%s-%d", ep.prefix, idx),
		},
		Spec: &riskv1.ResponseAction_Spec{
			EntityRef: getTargetRef(policy, ep.userRef, ep.sessRef),
			Effect:    pbutils.Clone(policy.Spec.Effects[idx]).(*riskv1.ResponseAction_Spec_Effect),
		},
		Status: &riskv1.ResponseAction_Status{
			State:             ep.actionState,
			UserRef:           ep.userRef,
			ResponsePolicyRef: getRiskRef(uriskv1.KindResponsePolicy, policy.Metadata.Uid, policy.Metadata.Name),
		},
	}

	ret.Status.ResponsePolicyRef.ResourceVersion = policy.Metadata.ResourceVersion

	if ep.actionState == riskv1.ResponseAction_Status_PENDING_APPROVAL {
		ret.Status.ApprovalExpiresAt = pbutils.Timestamp(now.Add(approvalTimeout))
	}

	return ret
}
