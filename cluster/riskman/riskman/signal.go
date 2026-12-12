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
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
)

type signalRange struct {
	uid          string
	groupKey     string
	firstTrigger time.Time
	lastTrigger  time.Time
	isNew        bool
}

func assignMatches(ranges []*signalRange, prev map[string]string, matches []*match,
	suppression time.Duration, newUID func() string) []*signalRange {
	byUID := make(map[string]*signalRange)
	for _, r := range ranges {
		byUID[r.uid] = r
	}

	extend := func(r *signalRange, m *match) {
		if m.triggerAt.Before(r.firstTrigger) {
			r.firstTrigger = m.triggerAt
		}
		if m.triggerAt.After(r.lastTrigger) {
			r.lastTrigger = m.triggerAt
		}
	}

	slices.SortStableFunc(matches, func(a, b *match) int {
		return a.triggerAt.Compare(b.triggerAt)
	})

	for _, m := range matches {
		if uid, ok := prev[m.occurrence]; ok {
			m.signalUID = uid
			if r, ok := byUID[uid]; ok {
				extend(r, m)
			}
			continue
		}

		var best *signalRange
		for _, r := range ranges {
			if r.groupKey != m.groupKey ||
				m.triggerAt.Before(r.firstTrigger.Add(-suppression)) ||
				m.triggerAt.After(r.lastTrigger.Add(suppression)) {
				continue
			}
			if best == nil || r.lastTrigger.After(best.lastTrigger) {
				best = r
			}
		}

		if best == nil {
			best = &signalRange{
				uid:          newUID(),
				groupKey:     m.groupKey,
				firstTrigger: m.triggerAt,
				lastTrigger:  m.triggerAt,
				isNew:        true,
			}
			ranges = append(ranges, best)
			byUID[best.uid] = best
		}

		m.signalUID = best.uid
		extend(best, m)
	}

	return ranges
}

func newSignal(det *riskv1.Detection, uid string) *riskv1.Signal {
	return &riskv1.Signal{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindSignal,
		Metadata: &metav1.Metadata{
			Uid:  uid,
			Name: fmt.Sprintf("%s-%s", det.Metadata.Name, utilrand.GetRandomStringCanonical(8)),
		},
		Spec: &riskv1.Signal_Spec{
			DetectionRef: getDetectionRef(det.Metadata.Uid, det.Metadata.Name),
			Severity:     det.Spec.Severity,
			Category:     det.Spec.Category,
		},
		Status: &riskv1.Signal_Status{},
	}
}

func getDetectionRef(uid, name string) *metav1.ObjectReference {
	return &metav1.ObjectReference{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindDetection,
		Uid:        uid,
		Name:       name,
	}
}

func getRef(kind, uid, name string) *metav1.ObjectReference {
	if uid == "" {
		return nil
	}

	return &metav1.ObjectReference{
		ApiVersion: ucorev1.APIVersion,
		Kind:       kind,
		Uid:        uid,
		Name:       name,
	}
}

func aggregateSignal(sig *riskv1.Signal, matches []*match) {
	spec := sig.Spec

	if len(matches) == 0 {
		sig.Status.State = riskv1.Signal_Status_RETRACTED
		spec.MatchCount = 0
		return
	}

	slices.SortStableFunc(matches, func(a, b *match) int {
		return a.triggerAt.Compare(b.triggerAt)
	})

	latest := matches[len(matches)-1]

	firstAt, lastAt := matches[0].firstAt, matches[0].lastAt
	coverage := riskv1.Signal_Status_COMPLETE
	for _, m := range matches {
		if m.firstAt.Before(firstAt) {
			firstAt = m.firstAt
		}
		if m.lastAt.After(lastAt) {
			lastAt = m.lastAt
		}
		if m.isPartial {
			coverage = riskv1.Signal_Status_PARTIAL
		}
	}

	var evidence []string
	for i := len(matches) - 1; i >= 0 && len(evidence) < maxEvidence; i-- {
		for _, id := range matches[i].evidence {
			if len(evidence) >= maxEvidence {
				break
			}
			if !slices.Contains(evidence, id) {
				evidence = append(evidence, id)
			}
		}
	}

	refs := latest.refs
	spec.UserRef = getRef(ucorev1.KindUser, refs.userUID, refs.userName)
	spec.SessionRef = getRef(ucorev1.KindSession, refs.sessionUID, refs.sessionName)
	spec.DeviceRef = getRef(ucorev1.KindDevice, refs.deviceUID, refs.deviceName)
	spec.ServiceRef = getRef(ucorev1.KindService, refs.serviceUID, refs.serviceName)
	spec.SourceIP = refs.sourceIP
	spec.FirstEventAt = pbutils.Timestamp(firstAt)
	spec.LastEventAt = pbutils.Timestamp(lastAt)
	spec.Measures = latest.measures
	spec.Labels = latest.labels
	spec.MatchCount = uint32(len(matches))
	spec.Evidence = nil
	for _, id := range evidence {
		spec.Evidence = append(spec.Evidence, &riskv1.Event{Id: id})
	}

	sig.Status.State = riskv1.Signal_Status_ACTIVE
	sig.Status.Coverage = coverage
}

func (s *Server) applyMatches(ctx context.Context, det *riskv1.Detection,
	lo, hi time.Time, matches []*match, isPartial bool, state *detectionState) error {
	uid := det.Metadata.Uid
	now := time.Now().UTC()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	prev := make(map[string]string)
	touched := make(map[string]bool)

	rows, err := tx.QueryContext(ctx,
		`SELECT occurrence, signal_uid FROM match WHERE detection_uid = ? AND trigger_at >= ? AND trigger_at < ?`,
		uid, lo, hi)
	if err != nil {
		return err
	}
	for rows.Next() {
		var occurrence, signalUID string
		if err := rows.Scan(&occurrence, &signalUID); err != nil {
			rows.Close()
			return err
		}
		prev[occurrence] = signalUID
		touched[signalUID] = true
	}
	rows.Close()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM match WHERE detection_uid = ? AND trigger_at >= ? AND trigger_at < ?`, uid, lo, hi); err != nil {
		return err
	}

	suppression := riskutils.GetSuppression(det.Spec)

	var ranges []*signalRange
	rows, err = tx.QueryContext(ctx, `
SELECT uid, group_key, first_trigger_at, last_trigger_at FROM signal
WHERE detection_uid = ? AND state = ? AND last_trigger_at >= ?`,
		uid, int32(riskv1.Signal_Status_ACTIVE), lo.Add(-suppression))
	if err != nil {
		return err
	}
	for rows.Next() {
		r := &signalRange{}
		if err := rows.Scan(&r.uid, &r.groupKey, &r.firstTrigger, &r.lastTrigger); err != nil {
			rows.Close()
			return err
		}
		ranges = append(ranges, r)
	}
	rows.Close()

	ranges = assignMatches(ranges, prev, matches, suppression, func() string {
		return uuid.New().String()
	})

	for _, r := range ranges {
		if !r.isNew {
			continue
		}

		sig := newSignal(det, r.uid)
		if _, err := tx.ExecContext(ctx, `
INSERT INTO signal (uid, name, detection_uid, detection_name, group_key, severity, category,
	first_at, last_at, first_trigger_at, last_trigger_at, match_count, state, coverage, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?)`,
			r.uid, sig.Metadata.Name, uid, det.Metadata.Name, r.groupKey,
			int32(det.Spec.Severity), int32(det.Spec.Category),
			r.firstTrigger, r.lastTrigger, r.firstTrigger, r.lastTrigger,
			int32(riskv1.Signal_Status_ACTIVE), int32(riskv1.Signal_Status_COMPLETE), now, now); err != nil {
			return err
		}
	}

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO match (detection_uid, occurrence, group_key, trigger_at, first_at, last_at, signal_uid,
	user_uid, user_name, session_uid, session_name, device_uid, device_name, service_uid, service_name, source_ip,
	measures, labels, evidence, is_partial)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, m := range matches {
		measures, _ := json.Marshal(m.measures)
		labels, _ := json.Marshal(m.labels)

		args := []any{uid, m.occurrence, m.groupKey, m.triggerAt, m.firstAt.UTC(), m.lastAt.UTC(), m.signalUID}
		args = append(args, m.refs.values()...)
		args = append(args, string(measures), string(labels), getStringList(m.evidence), isPartial)

		if _, err := stmt.ExecContext(ctx, args...); err != nil {
			return err
		}
		touched[m.signalUID] = true
	}

	if err := s.refreshSignals(ctx, tx, det, touched, now); err != nil {
		return err
	}

	if err := s.saveDetectionState(ctx, tx, state); err != nil {
		return err
	}

	return tx.Commit()
}

func getStringList(arg []string) []string {
	if arg == nil {
		return []string{}
	}

	return arg
}

func (s *Server) refreshSignals(ctx context.Context, tx *sql.Tx, det *riskv1.Detection,
	uids map[string]bool, now time.Time) error {
	if len(uids) == 0 {
		return nil
	}

	args := make([]any, 0, len(uids))
	grouped := make(map[string][]*match)
	for uid := range uids {
		args = append(args, uid)
		grouped[uid] = nil
	}

	rows, err := tx.QueryContext(ctx, `
SELECT signal_uid, trigger_at, first_at, last_at,
	user_uid, user_name, session_uid, session_name, device_uid, device_name, service_uid, service_name, source_ip,
	measures, labels, evidence, is_partial
FROM match WHERE signal_uid IN (`+placeholders(len(args))+`)`, args...)
	if err != nil {
		return err
	}

	for rows.Next() {
		m, err := scanMatch(rows)
		if err != nil {
			rows.Close()
			return err
		}
		grouped[m.signalUID] = append(grouped[m.signalUID], m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for uid, matches := range grouped {
		sig := newSignal(det, uid)
		aggregateSignal(sig, matches)

		if len(matches) == 0 {
			if _, err := tx.ExecContext(ctx,
				`UPDATE signal SET state = ?, match_count = 0, updated_at = ? WHERE uid = ?`,
				int32(riskv1.Signal_Status_RETRACTED), now, uid); err != nil {
				return err
			}
			continue
		}

		spec := sig.Spec
		measures, _ := json.Marshal(spec.Measures)
		labels, _ := json.Marshal(spec.Labels)

		var evidence []string
		for _, ev := range spec.Evidence {
			evidence = append(evidence, ev.Id)
		}

		firstTrigger, lastTrigger := matches[0].triggerAt, matches[len(matches)-1].triggerAt
		latest := matches[len(matches)-1]

		args := []any{int32(det.Spec.Severity), int32(det.Spec.Category)}
		args = append(args, latest.refs.values()...)
		args = append(args,
			spec.FirstEventAt.AsTime(), spec.LastEventAt.AsTime(), firstTrigger, lastTrigger, spec.MatchCount,
			string(measures), string(labels), getStringList(evidence),
			int32(sig.Status.State), int32(sig.Status.Coverage), now, uid)

		if _, err := tx.ExecContext(ctx, `
UPDATE signal SET severity = ?, category = ?,
	user_uid = ?, user_name = ?, session_uid = ?, session_name = ?, device_uid = ?, device_name = ?,
	service_uid = ?, service_name = ?, source_ip = ?,
	first_at = ?, last_at = ?, first_trigger_at = ?, last_trigger_at = ?, match_count = ?,
	measures = ?, labels = ?, evidence = ?, state = ?, coverage = ?, updated_at = ?
WHERE uid = ?`, args...); err != nil {
			return err
		}
	}

	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanMatch(rows rowScanner) (*match, error) {
	ret := &match{}
	var measures, labels sql.NullString
	var evidence any

	refDests, setRefs := scanRefs(&ret.refs)

	dests := []any{&ret.signalUID, &ret.triggerAt, &ret.firstAt, &ret.lastAt}
	dests = append(dests, refDests...)
	dests = append(dests, &measures, &labels, &evidence, &ret.isPartial)

	if err := rows.Scan(dests...); err != nil {
		return nil, err
	}

	setRefs()
	ret.evidence = toStrings(evidence)

	if measures.Valid {
		if err := json.Unmarshal([]byte(measures.String), &ret.measures); err != nil {
			return nil, err
		}
	}
	if labels.Valid {
		if err := json.Unmarshal([]byte(labels.String), &ret.labels); err != nil {
			return nil, err
		}
	}

	return ret, nil
}
