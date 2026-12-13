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
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
)

const (
	riskInterval       = 15 * time.Second
	approvalTimeout    = 24 * time.Hour
	maxActionPrefix    = 29
	actionPrefixRandom = 8
)

type responseEntity struct {
	key         string
	userUID     string
	userName    string
	sessionUID  string
	sessionName string
}

type responseEpisode struct {
	responseEntity
	policyUID      string
	policyRevision string
	prefix         string
	actionState    riskv1.Action_Status_State
}

type dimUser struct {
	name   string
	groups []string
}

func (s *Server) runRisk(ctx context.Context) {
	runLoop(ctx, riskInterval, func(ctx context.Context) {
		if err := s.syncCases(ctx); err != nil {
			zap.L().Warn("Could not sync Cases", zap.Error(err))
		}
		if err := s.syncResponses(ctx, time.Now().UTC()); err != nil {
			zap.L().Warn("Could not sync responses", zap.Error(err))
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

func isInResponseScope(spec *riskv1.ResponsePolicy_Spec, cfg *riskv1.ClusterConfig_Spec, usr *dimUser) bool {
	if usr == nil {
		return false
	}

	matches := func(users, groups []string) bool {
		return slices.Contains(users, usr.name) || slices.ContainsFunc(usr.groups, func(g string) bool {
			return slices.Contains(groups, g)
		})
	}

	switch {
	case matches(cfg.GetProtectedUsers(), cfg.GetProtectedGroups()),
		matches(spec.ExcludedUsers, spec.ExcludedGroups):
		return false
	case len(spec.Users) == 0 && len(spec.Groups) == 0:
		return true
	default:
		return matches(spec.Users, spec.Groups)
	}
}

func getPolicyEntities(policy *riskv1.ResponsePolicy, snap *riskSnapshot, now time.Time) []*responseEntity {
	var ret []*responseEntity

	switch trigger := policy.Spec.Trigger.GetType().(type) {
	case *riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_:
		kind := ucorev1.KindUser
		if trigger.RiskLevel.EntityKind == riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_SESSION {
			kind = ucorev1.KindSession
		}

		for _, ent := range snap.risks {
			if ent.EntityRef.Kind != kind || ent.Level < trigger.RiskLevel.MinLevel {
				continue
			}

			item := &responseEntity{key: getEntityKey(kind, ent.EntityRef.Uid)}
			if kind == ucorev1.KindUser {
				item.userUID, item.userName = ent.EntityRef.Uid, ent.EntityRef.Name
			} else {
				item.userUID, item.userName = ent.UserRef.GetUid(), ent.UserRef.GetName()
				item.sessionUID, item.sessionName = ent.EntityRef.Uid, ent.EntityRef.Name
			}
			ret = append(ret, item)
		}
	case *riskv1.ResponsePolicy_Spec_Trigger_Signal_:
		for _, sig := range snap.signals {
			det := snap.detections[sig.detectionUID]
			if !slices.Contains(trigger.Signal.Detections, det.name) ||
				sig.severity < trigger.Signal.MinSeverity ||
				sig.createdAt.Before(policy.Metadata.CreatedAt.AsTime()) ||
				!now.Before(sig.expiresAt()) {
				continue
			}

			item := &responseEntity{key: getEntityKey(uriskv1.KindSignal, sig.uid)}
			if det.hasUser {
				item.userUID, item.userName = sig.refs.userUID, sig.refs.userName
			}
			if det.hasSession {
				item.sessionUID, item.sessionName = sig.refs.sessionUID, sig.refs.sessionName
			}
			ret = append(ret, item)
		}
	}

	return ret
}

func getActionState(mode riskv1.ResponsePolicy_Spec_Mode, isRateLimited bool) riskv1.Action_Status_State {
	switch {
	case mode == riskv1.ResponsePolicy_Spec_REPORT_ONLY:
		return riskv1.Action_Status_SIMULATED
	case mode == riskv1.ResponsePolicy_Spec_AUTOMATIC && !isRateLimited:
		return riskv1.Action_Status_APPROVED
	default:
		return riskv1.Action_Status_PENDING_APPROVAL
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

func (s *Server) getActiveEpisodes(ctx context.Context) (map[string]map[string]bool, error) {
	ret := make(map[string]map[string]bool)
	if err := queryRows(ctx, s.db,
		`SELECT policy_uid, entity_key FROM response_episode WHERE ended_at IS NULL`, nil,
		func(row rowScanner) error {
			var policyUID, key string
			if err := row.Scan(&policyUID, &key); err != nil {
				return err
			}
			if ret[policyUID] == nil {
				ret[policyUID] = make(map[string]bool)
			}
			ret[policyUID][key] = true
			return nil
		}); err != nil {
		return nil, err
	}

	return ret, nil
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

	policies := make(map[string]*riskv1.ResponsePolicy)
	for _, policy := range policyList.Items {
		if !policy.Spec.IsDisabled {
			policies[policy.Metadata.Uid] = policy
		}
	}

	active, err := s.getActiveEpisodes(ctx)
	if err != nil {
		return err
	}

	if len(policies) == 0 && len(active) == 0 {
		return nil
	}

	detections, err := s.getRiskDetections(ctx)
	if err != nil {
		return err
	}

	snap, err := s.getRiskSnapshot(ctx, detections, now)
	if err != nil {
		return err
	}

	users, err := s.getDimUsers(ctx)
	if err != nil {
		return err
	}

	getEntities := func(policy *riskv1.ResponsePolicy) []*responseEntity {
		var ret []*responseEntity
		for _, ent := range getPolicyEntities(policy, snap, now) {
			if isInResponseScope(policy.Spec, cfg.Spec, users[ent.userUID]) {
				ret = append(ret, ent)
			}
		}
		return ret
	}

	for policyUID, keys := range active {
		desired := make(map[string]bool)
		if policy := policies[policyUID]; policy != nil {
			for _, ent := range getEntities(policy) {
				desired[ent.key] = true
			}
		}

		for key := range keys {
			if desired[key] {
				continue
			}
			if _, err := s.db.ExecContext(ctx,
				`UPDATE response_episode SET ended_at = ? WHERE policy_uid = ? AND entity_key = ? AND ended_at IS NULL`,
				now, policyUID, key); err != nil {
				return err
			}
		}
	}

	if cfg.Spec.GetResponses().GetIsDisabled() {
		return nil
	}

	for _, policy := range policies {
		if err := s.startEpisodes(ctx, policy, getEntities(policy), now); err != nil {
			return err
		}
	}

	return s.createEpisodeActions(ctx, policies, now)
}

func (s *Server) startEpisodes(ctx context.Context, policy *riskv1.ResponsePolicy,
	entities []*responseEntity, now time.Time) error {
	var count int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM response_episode WHERE policy_uid = ? AND started_at > ? AND action_state = ?`,
		policy.Metadata.Uid, now.Add(-time.Hour), int32(riskv1.Action_Status_APPROVED)).Scan(&count); err != nil {
		return err
	}

	skipped := make(map[string]bool)
	if err := queryRows(ctx, s.db, `
SELECT entity_key FROM response_episode
WHERE policy_uid = ? AND (ended_at IS NULL OR starts_with(entity_key, ?))`,
		[]any{policy.Metadata.Uid, uriskv1.KindSignal + ":"}, func(row rowScanner) error {
			var key string
			if err := row.Scan(&key); err != nil {
				return err
			}
			skipped[key] = true
			return nil
		}); err != nil {
		return err
	}

	revision := getPolicyRevision(policy.Spec)

	for _, ent := range entities {
		if skipped[ent.key] {
			continue
		}

		state := getActionState(policy.Spec.Mode, count >= riskutils.GetMaxActionsPerHour(policy.Spec))
		if state == riskv1.Action_Status_APPROVED {
			count++
		}

		if _, err := s.db.ExecContext(ctx, `
INSERT INTO response_episode (policy_uid, entity_key, prefix, user_uid, user_name, session_uid, session_name,
	action_state, started_at, is_done, policy_revision)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, false, ?)`,
			policy.Metadata.Uid, ent.key, getActionPrefix(policy.Metadata.Name),
			nullStr(ent.userUID), nullStr(ent.userName), nullStr(ent.sessionUID), nullStr(ent.sessionName),
			int32(state), now, revision); err != nil {
			return err
		}
	}

	return nil
}

func newEpisodeAction(policy *riskv1.ResponsePolicy, ep *responseEpisode,
	idx int, spec *riskv1.Action_Spec, now time.Time) *riskv1.Action {
	if riskutils.IsSessionAction(spec) && ep.sessionUID == "" {
		return nil
	}

	spec = pbutils.Clone(spec).(*riskv1.Action_Spec)
	spec.User = ep.userName
	spec.Session = ep.sessionName
	if spec.Reason == "" {
		spec.Reason = fmt.Sprintf("Created by the ResponsePolicy %s", policy.Metadata.Name)
	}

	ret := &riskv1.Action{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindAction,
		Metadata: &metav1.Metadata{
			Name: fmt.Sprintf("%s-%d", ep.prefix, idx),
		},
		Spec: spec,
		Status: &riskv1.Action_Status{
			State:             ep.actionState,
			ResponsePolicyRef: getRiskRef(uriskv1.KindResponsePolicy, policy.Metadata.Uid, policy.Metadata.Name),
			UserRef:           getRef(ucorev1.KindUser, ep.userUID, ep.userName),
			SessionRef:        getRef(ucorev1.KindSession, ep.sessionUID, ep.sessionName),
		},
	}

	if ep.actionState == riskv1.Action_Status_PENDING_APPROVAL {
		ret.Status.ApprovalExpiresAt = pbutils.Timestamp(now.Add(approvalTimeout))
	}

	return ret
}

func (s *Server) createActions(ctx context.Context,
	policy *riskv1.ResponsePolicy, ep *responseEpisode, now time.Time) error {
	for idx, spec := range policy.Spec.Actions {
		action := newEpisodeAction(policy, ep, idx, spec, now)
		if action == nil {
			continue
		}
		if _, err := s.octeliumC.RiskC().CreateAction(ctx, action); err != nil && !grpcerr.AlreadyExists(err) {
			return err
		}
	}

	return nil
}

func (s *Server) createEpisodeActions(ctx context.Context, policies map[string]*riskv1.ResponsePolicy, now time.Time) error {
	var episodes []*responseEpisode
	if err := queryRows(ctx, s.db, `
SELECT policy_uid, entity_key, prefix, user_uid, user_name, session_uid, session_name, action_state, policy_revision
FROM response_episode WHERE ended_at IS NULL AND NOT is_done`, nil, func(row rowScanner) error {
		ep := &responseEpisode{}
		var userUID, userName, sessionUID, sessionName, revision sql.NullString
		var state int32
		if err := row.Scan(&ep.policyUID, &ep.key, &ep.prefix,
			&userUID, &userName, &sessionUID, &sessionName, &state, &revision); err != nil {
			return err
		}
		ep.policyRevision = revision.String
		ep.userUID, ep.userName = userUID.String, userName.String
		ep.sessionUID, ep.sessionName = sessionUID.String, sessionName.String
		ep.actionState = riskv1.Action_Status_State(state)
		episodes = append(episodes, ep)
		return nil
	}); err != nil {
		return err
	}

	for _, ep := range episodes {
		policy, ok := policies[ep.policyUID]
		if !ok {
			continue
		}

		if ep.policyRevision != getPolicyRevision(policy.Spec) {
			if _, err := s.db.ExecContext(ctx,
				`DELETE FROM response_episode WHERE policy_uid = ? AND entity_key = ? AND ended_at IS NULL`,
				ep.policyUID, ep.key); err != nil {
				return err
			}
			continue
		}

		if err := s.createActions(ctx, policy, ep, now); err != nil {
			zap.L().Warn("Could not create the Actions of a ResponsePolicy",
				zap.String("policy", policy.Metadata.Name), zap.Error(err))
			continue
		}

		if _, err := s.db.ExecContext(ctx,
			`UPDATE response_episode SET is_done = true WHERE policy_uid = ? AND entity_key = ? AND ended_at IS NULL`,
			ep.policyUID, ep.key); err != nil {
			return err
		}
	}

	return nil
}
