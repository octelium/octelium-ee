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
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"go.uber.org/zap"
)

const (
	riskInterval       = 15 * time.Second
	approvalTimeout    = 24 * time.Hour
	maxActionPrefix    = 40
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
	policyUID   string
	prefix      string
	actionState riskv1.Action_Status_State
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

func getPolicyEntities(policy *riskv1.ResponsePolicy, risks []*riskv1.EntityRisk,
	signals []*riskSignal, now time.Time) []*responseEntity {
	var ret []*responseEntity

	switch trigger := policy.Spec.Trigger.GetType().(type) {
	case *riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_:
		kind := ucorev1.KindUser
		if trigger.RiskLevel.EntityKind == riskv1.ResponsePolicy_Spec_Trigger_RiskLevel_SESSION {
			kind = ucorev1.KindSession
		}

		for _, ent := range risks {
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
		for _, sig := range signals {
			if !slices.Contains(trigger.Signal.Detections, sig.detectionName) ||
				sig.severity < trigger.Signal.MinSeverity ||
				sig.createdAt.Before(policy.Metadata.CreatedAt.AsTime()) ||
				!now.Before(sig.expiresAt()) {
				continue
			}

			ret = append(ret, &responseEntity{
				key:         getEntityKey(uriskv1.KindSignal, sig.uid),
				userUID:     sig.refs.userUID,
				userName:    sig.refs.userName,
				sessionUID:  sig.refs.sessionUID,
				sessionName: sig.refs.sessionName,
			})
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
		prefix = prefix[:maxActionPrefix]
	}

	return fmt.Sprintf("%s-%s", prefix, utilrand.GetRandomStringLowercase(actionPrefixRandom))
}

func (s *Server) syncResponses(ctx context.Context, now time.Time) error {
	cfg, err := s.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return err
	}

	policyList, err := s.octeliumC.RiskC().ListResponsePolicy(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return err
	}

	risks, err := s.getEntityRisks(ctx, now)
	if err != nil {
		return err
	}

	signals, err := s.getRiskSignals(ctx, s.db, now)
	if err != nil {
		return err
	}

	users, err := s.getDimUsers(ctx)
	if err != nil {
		return err
	}

	active := make(map[string]map[string]bool)
	if err := queryRows(ctx, s.db,
		`SELECT policy_uid, entity_key FROM response_episode WHERE ended_at IS NULL`, nil,
		func(row rowScanner) error {
			var policyUID, key string
			if err := row.Scan(&policyUID, &key); err != nil {
				return err
			}
			if active[policyUID] == nil {
				active[policyUID] = make(map[string]bool)
			}
			active[policyUID][key] = true
			return nil
		}); err != nil {
		return err
	}

	policies := make(map[string]*riskv1.ResponsePolicy)
	for _, policy := range policyList.Items {
		if !policy.Spec.IsDisabled {
			policies[policy.Metadata.Uid] = policy
		}
	}

	for policyUID, keys := range active {
		policy := policies[policyUID]
		desired := make(map[string]bool)
		if policy != nil {
			for _, ent := range getPolicyEntities(policy, risks, signals, now) {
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
		if err := s.startEpisodes(ctx, policy, cfg.Spec,
			getPolicyEntities(policy, risks, signals, now), active[policy.Metadata.Uid], users, now); err != nil {
			return err
		}
	}

	return s.createEpisodeActions(ctx, policies, now)
}

func (s *Server) startEpisodes(ctx context.Context, policy *riskv1.ResponsePolicy, cfg *riskv1.ClusterConfig_Spec,
	entities []*responseEntity, active map[string]bool, users map[string]*dimUser, now time.Time) error {
	var count int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM response_episode WHERE policy_uid = ? AND started_at > ?`,
		policy.Metadata.Uid, now.Add(-time.Hour)).Scan(&count); err != nil {
		return err
	}

	for _, ent := range entities {
		if active[ent.key] || !isInResponseScope(policy.Spec, cfg, users[ent.userUID]) {
			continue
		}

		state := getActionState(policy.Spec.Mode, count >= riskutils.GetMaxActionsPerHour(policy.Spec))
		count++

		if _, err := s.db.ExecContext(ctx, `
INSERT INTO response_episode (policy_uid, entity_key, prefix, user_uid, user_name, session_uid, session_name,
	action_state, started_at, is_done)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, false)`,
			policy.Metadata.Uid, ent.key, getActionPrefix(policy.Metadata.Name),
			nullStr(ent.userUID), nullStr(ent.userName), nullStr(ent.sessionUID), nullStr(ent.sessionName),
			int32(state), now); err != nil {
			return err
		}
	}

	return nil
}

func newEpisodeAction(policy *riskv1.ResponsePolicy, ep *responseEpisode,
	idx int, spec *riskv1.Action_Spec, now time.Time) *riskv1.Action {
	switch spec.Type.(type) {
	case *riskv1.Action_Spec_RevokeSession_, *riskv1.Action_Spec_RequireReauthentication_:
		if ep.sessionUID == "" {
			return nil
		}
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

func (s *Server) createEpisodeActions(ctx context.Context, policies map[string]*riskv1.ResponsePolicy, now time.Time) error {
	var episodes []*responseEpisode
	if err := queryRows(ctx, s.db, `
SELECT policy_uid, entity_key, prefix, user_uid, user_name, session_uid, session_name, action_state
FROM response_episode WHERE ended_at IS NULL AND NOT is_done`, nil, func(row rowScanner) error {
		ep := &responseEpisode{}
		var userUID, userName, sessionUID, sessionName sql.NullString
		var state int32
		if err := row.Scan(&ep.policyUID, &ep.key, &ep.prefix,
			&userUID, &userName, &sessionUID, &sessionName, &state); err != nil {
			return err
		}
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

		for idx, spec := range policy.Spec.Actions {
			action := newEpisodeAction(policy, ep, idx, spec, now)
			if action == nil {
				continue
			}
			if _, err := s.octeliumC.RiskC().CreateAction(ctx, action); err != nil && !grpcerr.AlreadyExists(err) {
				return err
			}
		}

		if _, err := s.db.ExecContext(ctx,
			`UPDATE response_episode SET is_done = true WHERE policy_uid = ? AND entity_key = ? AND ended_at IS NULL`,
			ep.policyUID, ep.key); err != nil {
			return err
		}
	}

	return nil
}
