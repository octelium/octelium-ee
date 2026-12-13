// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
)

const (
	maxEntitySignalRefs = 20
	maxSignalLifetime   = 72 * time.Hour
)

type riskSignal struct {
	uid           string
	name          string
	detectionUID  string
	detectionName string
	revision      string
	severity      riskv1.Severity
	refs          matchRefs
	lastAt        time.Time
	createdAt     time.Time
	updatedAt     time.Time
}

func (s *riskSignal) expiresAt() time.Time {
	return s.lastAt.Add(riskutils.GetSignalLifetime(s.severity))
}

type riskOverride struct {
	kind      string
	uid       string
	name      string
	userUID   string
	userName  string
	level     riskv1.Severity
	reason    string
	createdAt time.Time
	expiresAt time.Time
}

func getEntityKey(kind, uid string) string {
	return kind + ":" + uid
}

func computeEntityRisks(signals []*riskSignal, overrides []*riskOverride,
	targets map[string]riskv1.Detection_Spec_RiskTarget, now time.Time) []*riskv1.EntityRisk {
	entities := make(map[string]*riskv1.EntityRisk)

	get := func(kind, uid, name, userUID, userName string) *riskv1.EntityRisk {
		key := getEntityKey(kind, uid)
		if ret, ok := entities[key]; ok {
			return ret
		}

		ret := &riskv1.EntityRisk{
			EntityRef: getRef(kind, uid, name),
		}
		if kind == ucorev1.KindSession {
			ret.UserRef = getRef(ucorev1.KindUser, userUID, userName)
		}
		entities[key] = ret
		return ret
	}

	contribute := func(ent *riskv1.EntityRisk, level riskv1.Severity, sig *riskSignal, expiresAt time.Time) {
		switch {
		case level > ent.ComputedLevel:
			ent.ComputedLevel = level
			ent.ExpiresAt = pbutils.Timestamp(expiresAt)
		case level == ent.ComputedLevel && expiresAt.After(ent.ExpiresAt.AsTime()):
			ent.ExpiresAt = pbutils.Timestamp(expiresAt)
		}

		if len(ent.SignalRefs) < maxEntitySignalRefs {
			ent.SignalRefs = append(ent.SignalRefs, getRiskRef(uriskv1.KindSignal, sig.uid, sig.name))
		}

		if ent.UpdatedAt == nil || sig.updatedAt.After(ent.UpdatedAt.AsTime()) {
			ent.UpdatedAt = pbutils.Timestamp(sig.updatedAt)
		}
	}

	slices.SortStableFunc(signals, func(a, b *riskSignal) int {
		if ret := cmp.Compare(b.severity, a.severity); ret != 0 {
			return ret
		}
		if ret := b.lastAt.Compare(a.lastAt); ret != 0 {
			return ret
		}
		return cmp.Compare(a.uid, b.uid)
	})

	for _, sig := range signals {
		expiresAt := sig.expiresAt()
		if !now.Before(expiresAt) {
			continue
		}

		refs := sig.refs
		switch targets[sig.detectionUID] {
		case riskv1.Detection_Spec_USER:
			if refs.userUID != "" {
				contribute(get(ucorev1.KindUser, refs.userUID, refs.userName, "", ""), sig.severity, sig, expiresAt)
			}
		case riskv1.Detection_Spec_SESSION:
			if refs.sessionUID == "" {
				continue
			}
			contribute(get(ucorev1.KindSession, refs.sessionUID, refs.sessionName, refs.userUID, refs.userName),
				sig.severity, sig, expiresAt)
			if refs.userUID != "" && sig.severity > riskv1.Severity_LOW {
				contribute(get(ucorev1.KindUser, refs.userUID, refs.userName, "", ""), sig.severity-1, sig, expiresAt)
			}
		}
	}

	for _, o := range overrides {
		if !now.Before(o.expiresAt) {
			continue
		}

		ent := get(o.kind, o.uid, o.name, o.userUID, o.userName)
		ent.Override = &riskv1.EntityRisk_Override{
			Level:     o.level,
			Reason:    o.reason,
			CreatedAt: pbutils.Timestamp(o.createdAt),
			ExpiresAt: pbutils.Timestamp(o.expiresAt),
		}
		if ent.UpdatedAt == nil || o.createdAt.After(ent.UpdatedAt.AsTime()) {
			ent.UpdatedAt = pbutils.Timestamp(o.createdAt)
		}
	}

	ret := make([]*riskv1.EntityRisk, 0, len(entities))
	for _, ent := range entities {
		ent.Level = ent.ComputedLevel
		if ent.Override != nil {
			ent.Level = ent.Override.Level
			ent.ExpiresAt = ent.Override.ExpiresAt
		}
		ret = append(ret, ent)
	}

	slices.SortFunc(ret, func(a, b *riskv1.EntityRisk) int {
		if ret := cmp.Compare(b.Level, a.Level); ret != 0 {
			return ret
		}
		if ret := b.UpdatedAt.AsTime().Compare(a.UpdatedAt.AsTime()); ret != 0 {
			return ret
		}
		return cmp.Compare(getEntityKey(a.EntityRef.Kind, a.EntityRef.Uid), getEntityKey(b.EntityRef.Kind, b.EntityRef.Uid))
	})

	return ret
}

type riskDetection struct {
	name       string
	revision   string
	target     riskv1.Detection_Spec_RiskTarget
	hasUser    bool
	hasSession bool
}

func (s *Server) getRiskDetections(ctx context.Context) (map[string]*riskDetection, error) {
	detList, err := s.octeliumC.RiskC().ListDetection(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	ret := make(map[string]*riskDetection)
	for _, det := range detList.Items {
		if det.Spec == nil || det.Spec.IsDisabled {
			continue
		}
		ret[det.Metadata.Uid] = &riskDetection{
			name:       det.Metadata.Name,
			revision:   getRevision(det.Spec),
			target:     det.Spec.RiskTarget,
			hasUser:    riskutils.HasUserSubject(det.Spec),
			hasSession: riskutils.HasSessionSubject(det.Spec),
		}
	}

	return ret, nil
}

var eligibleSignalCond = fmt.Sprintf(`state = %d AND coverage = %d AND dismissed_at IS NULL AND case_dismissed IS NOT TRUE`,
	riskv1.Signal_Status_ACTIVE, riskv1.Signal_Status_COMPLETE)

func (s *Server) getRiskSignals(ctx context.Context, q queryer, now time.Time) ([]*riskSignal, error) {
	var ret []*riskSignal
	if err := queryRows(ctx, q, `
SELECT uid, name, detection_uid, detection_name, revision, severity,
	user_uid, user_name, session_uid, session_name, device_uid, device_name, service_uid, service_name, source_ip,
	last_at, created_at, updated_at
FROM signal WHERE `+eligibleSignalCond+` AND last_at >= $1`, []any{now.Add(-maxSignalLifetime)},
		func(row rowScanner) error {
			sig := &riskSignal{}
			var severity int32
			refDests, setRefs := scanRefs(&sig.refs)
			dests := []any{&sig.uid, &sig.name, &sig.detectionUID, &sig.detectionName, &sig.revision, &severity}
			dests = append(dests, refDests...)
			dests = append(dests, &sig.lastAt, &sig.createdAt, &sig.updatedAt)
			if err := row.Scan(dests...); err != nil {
				return err
			}
			setRefs()
			sig.severity = riskv1.Severity(severity)
			ret = append(ret, sig)
			return nil
		}); err != nil {
		return nil, err
	}

	return ret, nil
}

func (s *Server) getRiskOverrides(ctx context.Context, q queryer, now time.Time) ([]*riskOverride, error) {
	var ret []*riskOverride
	if err := queryRows(ctx, q, `
SELECT kind, uid, name, user_uid, user_name, level, reason, created_at, expires_at
FROM risk_override WHERE expires_at > $1`, []any{now}, func(row rowScanner) error {
		o := &riskOverride{}
		var userUID, userName sql.NullString
		var level int32
		if err := row.Scan(&o.kind, &o.uid, &o.name, &userUID, &userName,
			&level, &o.reason, &o.createdAt, &o.expiresAt); err != nil {
			return err
		}
		o.userUID, o.userName, o.level = userUID.String, userName.String, riskv1.Severity(level)
		ret = append(ret, o)
		return nil
	}); err != nil {
		return nil, err
	}

	return ret, nil
}

type riskSnapshot struct {
	detections map[string]*riskDetection
	signals    []*riskSignal
	risks      []*riskv1.EntityRisk
}

func (s *Server) getEntityRisks(ctx context.Context, now time.Time) ([]*riskv1.EntityRisk, error) {
	detections, err := s.getRiskDetections(ctx)
	if err != nil {
		return nil, err
	}

	snap, err := s.getRiskSnapshot(ctx, detections, now)
	if err != nil {
		return nil, err
	}

	return snap.risks, nil
}

func (s *Server) getRiskSnapshot(ctx context.Context,
	detections map[string]*riskDetection, now time.Time) (*riskSnapshot, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	signals, err := s.getRiskSignals(ctx, tx, now)
	if err != nil {
		return nil, err
	}

	overrides, err := s.getRiskOverrides(ctx, tx, now)
	if err != nil {
		return nil, err
	}

	ret := &riskSnapshot{
		detections: detections,
	}

	targets := make(map[string]riskv1.Detection_Spec_RiskTarget)
	for uid, det := range detections {
		targets[uid] = det.target
	}

	for _, sig := range signals {
		if det, ok := detections[sig.detectionUID]; ok && det.revision == sig.revision {
			ret.signals = append(ret.signals, sig)
		}
	}

	ret.risks = computeEntityRisks(ret.signals, overrides, targets, now)

	return ret, nil
}
