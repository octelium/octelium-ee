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
	"strings"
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

const (
	maxLabels            = 20
	maxSignalNamePrefix  = 31
	signalNameRandomSize = 8
)

type signalRange struct {
	uid      string
	groupKey string
	firstAt  time.Time
	lastAt   time.Time
	isNew    bool
}

func compareMatches(a, b *match) int {
	if ret := a.triggerAt.Compare(b.triggerAt); ret != 0 {
		return ret
	}

	return strings.Compare(a.occurrence, b.occurrence)
}

func assignMatches(ranges []*signalRange, prev map[string]string, matches []*match,
	suppression time.Duration, newUID func() string) []*signalRange {
	byUID := make(map[string]*signalRange)
	byGroup := make(map[string][]*signalRange)
	for _, r := range ranges {
		byUID[r.uid] = r
		byGroup[r.groupKey] = append(byGroup[r.groupKey], r)
	}

	extend := func(r *signalRange, m *match) {
		if m.firstAt.Before(r.firstAt) {
			r.firstAt = m.firstAt
		}
		if m.lastAt.After(r.lastAt) {
			r.lastAt = m.lastAt
		}
	}

	slices.SortStableFunc(matches, func(a, b *match) int {
		if ret := a.firstAt.Compare(b.firstAt); ret != 0 {
			return ret
		}
		return compareMatches(a, b)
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
		for _, r := range byGroup[m.groupKey] {
			if m.firstAt.After(r.lastAt.Add(suppression)) || m.lastAt.Before(r.firstAt.Add(-suppression)) {
				continue
			}
			if best == nil || r.lastAt.After(best.lastAt) {
				best = r
			}
		}

		if best == nil {
			best = &signalRange{
				uid:      newUID(),
				groupKey: m.groupKey,
				firstAt:  m.firstAt,
				lastAt:   m.lastAt,
				isNew:    true,
			}
			ranges = append(ranges, best)
			byUID[best.uid] = best
			byGroup[best.groupKey] = append(byGroup[best.groupKey], best)
		}

		m.signalUID = best.uid
		extend(best, m)
	}

	return ranges
}

func getSignalName(detectionName string) string {
	prefix := detectionName
	if len(prefix) > maxSignalNamePrefix {
		prefix = strings.TrimRight(prefix[:maxSignalNamePrefix], "-")
	}

	return fmt.Sprintf("%s-%s", prefix, utilrand.GetRandomStringLowercase(signalNameRandomSize))
}

func newSignal(det *riskv1.Detection, uid string) *riskv1.Signal {
	return &riskv1.Signal{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindSignal,
		Metadata: &metav1.Metadata{
			Uid:  uid,
			Name: getSignalName(det.Metadata.Name),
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
	return getRiskRef(uriskv1.KindDetection, uid, name)
}

func getRiskRef(kind, uid, name string) *metav1.ObjectReference {
	return &metav1.ObjectReference{
		ApiVersion: uriskv1.APIVersion,
		Kind:       kind,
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

	slices.SortStableFunc(matches, compareMatches)

	first := matches[0]

	firstAt, lastAt := first.firstAt, first.lastAt
	coverage := riskv1.Signal_Status_COMPLETE
	var measures []*riskv1.Signal_Spec_Measure
	var labels []*riskv1.Signal_Spec_Label
	var evidence []string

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

		for _, measure := range m.measures {
			idx := slices.IndexFunc(measures, func(item *riskv1.Signal_Spec_Measure) bool {
				return item.Name == measure.Name
			})
			switch {
			case idx < 0:
				measures = append(measures, &riskv1.Signal_Spec_Measure{
					Name:  measure.Name,
					Value: measure.Value,
				})
			case measure.Value > measures[idx].Value:
				measures[idx].Value = measure.Value
			}
		}

		for _, label := range m.labels {
			if len(labels) < maxLabels && !slices.ContainsFunc(labels, func(item *riskv1.Signal_Spec_Label) bool {
				return item.Name == label.Name && item.Value == label.Value
			}) {
				labels = append(labels, label)
			}
		}

		for _, id := range m.evidence {
			if len(evidence) < maxEvidence && !slices.Contains(evidence, id) {
				evidence = append(evidence, id)
			}
		}
	}

	refs := first.refs
	spec.UserRef = getRef(ucorev1.KindUser, refs.userUID, refs.userName)
	spec.SessionRef = getRef(ucorev1.KindSession, refs.sessionUID, refs.sessionName)
	spec.DeviceRef = getRef(ucorev1.KindDevice, refs.deviceUID, refs.deviceName)
	spec.ServiceRef = getRef(ucorev1.KindService, refs.serviceUID, refs.serviceName)
	spec.SourceIP = refs.sourceIP
	spec.FirstEventAt = pbutils.Timestamp(firstAt)
	spec.LastEventAt = pbutils.Timestamp(lastAt)
	spec.Measures = measures
	spec.Labels = labels
	spec.MatchCount = uint32(len(matches))
	spec.Evidence = nil
	for _, id := range evidence {
		spec.Evidence = append(spec.Evidence, &riskv1.Event{Id: id})
	}

	sig.Status.State = riskv1.Signal_Status_ACTIVE
	sig.Status.Coverage = coverage
}

func (s *Server) applyMatches(ctx context.Context, det *riskv1.Detection, revision string,
	lo, hi time.Time, matches []*match, state *detectionState, startedAt time.Time) error {
	uid := det.Metadata.Uid
	now := time.Now().UTC()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	prev := make(map[string]string)
	touched := make(map[string]bool)

	if err := queryRows(ctx, tx, `
SELECT occurrence, signal_uid FROM match
WHERE detection_uid = $1 AND revision = $2 AND trigger_at >= $3 AND trigger_at < $4`,
		[]any{uid, revision, lo, hi}, func(row rowScanner) error {
			var occurrence, signalUID string
			if err := row.Scan(&occurrence, &signalUID); err != nil {
				return err
			}
			prev[occurrence] = signalUID
			touched[signalUID] = true
			return nil
		}); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM match WHERE detection_uid = ? AND revision = ? AND trigger_at >= ? AND trigger_at < ?`,
		uid, revision, lo, hi); err != nil {
		return err
	}

	suppression := riskutils.GetSuppression(det.Spec)

	var ranges []*signalRange
	if err := queryRows(ctx, tx, `
SELECT uid, group_key, first_at, last_at FROM signal
WHERE detection_uid = $1 AND revision = $2 AND state = $3 AND last_at >= $4 AND last_at >= $5
	AND dismissed_at IS NULL AND case_dismissed IS NOT TRUE AND case_resolved IS NOT TRUE`,
		[]any{uid, revision, int32(riskv1.Signal_Status_ACTIVE),
			lo.Add(-suppression - riskutils.GetLookback(det.Spec)), state.activeFrom},
		func(row rowScanner) error {
			r := &signalRange{}
			if err := row.Scan(&r.uid, &r.groupKey, &r.firstAt, &r.lastAt); err != nil {
				return err
			}
			ranges = append(ranges, r)
			return nil
		}); err != nil {
		return err
	}

	ranges = assignMatches(ranges, prev, matches, suppression, func() string {
		return uuid.New().String()
	})

	for _, r := range ranges {
		if !r.isNew {
			continue
		}

		sig := newSignal(det, r.uid)
		if _, err := tx.ExecContext(ctx, `
INSERT INTO signal (uid, name, detection_uid, detection_name, revision, group_key, severity, category,
	first_at, last_at, match_count, state, coverage, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?)`,
			r.uid, sig.Metadata.Name, uid, det.Metadata.Name, revision, r.groupKey,
			int32(det.Spec.Severity), int32(det.Spec.Category), r.firstAt.UTC(), r.lastAt.UTC(),
			int32(riskv1.Signal_Status_ACTIVE), int32(riskv1.Signal_Status_COMPLETE), now, now); err != nil {
			return err
		}
	}

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO match (detection_uid, revision, occurrence, group_key, trigger_at, first_at, last_at, signal_uid,
	user_uid, user_name, session_uid, session_name, device_uid, device_name, service_uid, service_name, source_ip,
	measures, labels, evidence, is_partial)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, m := range matches {
		measures, _ := json.Marshal(m.measures)
		labels, _ := json.Marshal(m.labels)

		args := []any{uid, revision, m.occurrence, m.groupKey, m.triggerAt, m.firstAt.UTC(), m.lastAt.UTC(), m.signalUID}
		args = append(args, m.refs.values()...)
		args = append(args, string(measures), string(labels), getStringList(m.evidence), m.isPartial)

		if _, err := stmt.ExecContext(ctx, args...); err != nil {
			return err
		}
		touched[m.signalUID] = true
	}

	if err := s.refreshSignals(ctx, tx, det, touched, now); err != nil {
		return err
	}

	state.lastRunDurationMs = uint32(time.Since(startedAt).Milliseconds())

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

	if err := queryRows(ctx, tx, `
SELECT signal_uid, occurrence, trigger_at, first_at, last_at,
	user_uid, user_name, session_uid, session_name, device_uid, device_name, service_uid, service_name, source_ip,
	measures, labels, evidence, is_partial
FROM match WHERE signal_uid IN (`+placeholders(len(args))+`)`, args, func(row rowScanner) error {
		m, err := scanMatch(row)
		if err != nil {
			return err
		}
		grouped[m.signalUID] = append(grouped[m.signalUID], m)
		return nil
	}); err != nil {
		return err
	}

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

		args := []any{int32(det.Spec.Severity), int32(det.Spec.Category)}
		args = append(args, matches[0].refs.values()...)
		args = append(args,
			spec.FirstEventAt.AsTime(), spec.LastEventAt.AsTime(), spec.MatchCount,
			string(measures), string(labels), getStringList(evidence),
			int32(sig.Status.State), int32(sig.Status.Coverage), now, uid)

		if _, err := tx.ExecContext(ctx, `
UPDATE signal SET severity = ?, category = ?,
	user_uid = ?, user_name = ?, session_uid = ?, session_name = ?, device_uid = ?, device_name = ?,
	service_uid = ?, service_name = ?, source_ip = ?,
	first_at = ?, last_at = ?, match_count = ?,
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

	dests := []any{&ret.signalUID, &ret.occurrence, &ret.triggerAt, &ret.firstAt, &ret.lastAt}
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
