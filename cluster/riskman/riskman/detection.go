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

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	maxDetectionEvents     = 20
	maxDetectionValues     = 20
	maxDetectionNamePrefix = 31
	detectionNameRandom    = 8
	maxRuleDetections      = 500
	ruleDetectionsPeriod   = time.Hour
	detectionEventsBatch   = 100
	detectionSaveBatch     = 50
	maxPreviewDetections   = 100000
)

type detection struct {
	item         *riskv1.Detection
	revision     string
	groupKey     string
	firstMatchAt time.Time
	lastMatchAt  time.Time
	riskDuration time.Duration
	eventCount   int

	eventIDs  []string
	oldItem   *riskv1.Detection
	isNew     bool
	isMatched bool
	isChanged bool
}

func (d *detection) isFinal() bool {
	return riskutils.IsReviewFinal(d.item.Status.Review.State)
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

func getEntityRef(kind riskv1.EntityRisk_Kind, uid, name string) *metav1.ObjectReference {
	if kind == riskv1.EntityRisk_SESSION {
		return getRef(ucorev1.KindSession, uid, name)
	}

	return getRef(ucorev1.KindUser, uid, name)
}

func getDetectionName(ruleName string) string {
	prefix := ruleName
	if len(prefix) > maxDetectionNamePrefix {
		prefix = strings.TrimRight(prefix[:maxDetectionNamePrefix], "-")
	}

	return fmt.Sprintf("%s-%s", prefix, utilrand.GetRandomStringLowercase(detectionNameRandom))
}

type merger struct {
	rule        *riskv1.DetectionRule
	revision    string
	mergePeriod time.Duration
	groups      map[string][]*detection
	changed     []*detection
	limit       int
	dropped     int
}

func newMerger(rule *riskv1.DetectionRule, revision string, limit int, detections []*detection) *merger {
	ret := &merger{
		rule:        rule,
		revision:    revision,
		mergePeriod: riskutils.GetMergePeriod(rule.Spec),
		groups:      make(map[string][]*detection),
		limit:       limit,
	}

	slices.SortStableFunc(detections, func(a, b *detection) int {
		return a.firstMatchAt.Compare(b.firstMatchAt)
	})
	for _, det := range detections {
		ret.groups[det.groupKey] = append(ret.groups[det.groupKey], det)
	}

	return ret
}

func (m *merger) find(arg *match) (*detection, bool) {
	group := m.groups[arg.groupKey]

	for _, det := range slices.Backward(group) {
		if arg.at.Before(det.firstMatchAt) {
			continue
		}

		isSeen := !arg.at.After(det.lastMatchAt)
		isWithin := det.item.Status.Severity == m.rule.Spec.Severity &&
			arg.at.Sub(det.firstMatchAt) < m.mergePeriod
		switch {
		case det.isFinal() && isSeen:
			return nil, true
		case !det.isFinal() && (isSeen || isWithin):
			return det, true
		}
		break
	}

	for _, det := range group {
		if !arg.at.Before(det.firstMatchAt) {
			continue
		}

		if det.item.Status.Severity == m.rule.Spec.Severity && det.firstMatchAt.Sub(arg.at) < m.mergePeriod {
			if det.isFinal() {
				return nil, true
			}
			return det, true
		}
		break
	}

	return nil, false
}

func (m *merger) add(arg *match) {
	det, isFound := m.find(arg)
	switch {
	case det != nil:
		m.merge(det, arg)
	case isFound:
	case m.limit <= 0:
		m.dropped++
	default:
		m.limit--
		m.raise(arg)
	}
}

func (m *merger) raise(arg *match) {
	spec := m.rule.Spec
	status := arg.status

	status.DetectionRuleRef = getRiskRef(uriskv1.KindDetectionRule, m.rule.Metadata.Uid, m.rule.Metadata.Name)
	status.DetectionRuleRef.ResourceVersion = m.rule.Metadata.ResourceVersion
	status.Severity = spec.Severity
	status.MitreTechniqueIDs = spec.MitreTechniqueIDs
	status.SessionRef = getRef(ucorev1.KindSession, arg.refs.sessionUID, arg.refs.sessionName)
	status.DeviceRef = getRef(ucorev1.KindDevice, arg.refs.deviceUID, arg.refs.deviceName)
	status.ServiceRef = getRef(ucorev1.KindService, arg.refs.serviceUID, arg.refs.serviceName)
	status.SourceIP = arg.refs.sourceIP
	status.FirstEventAt = pbutils.Timestamp(arg.firstAt)
	status.LastEventAt = pbutils.Timestamp(arg.at)
	status.IsPartial = arg.isPartial
	status.Review = &riskv1.Detection_Status_Review{
		State: riskv1.Detection_Status_Review_OPEN,
	}

	if riskutils.HasUser(spec) {
		status.UserRef = getRef(ucorev1.KindUser, arg.refs.userUID, arg.refs.userName)
	}

	riskDuration := riskutils.GetRiskDuration(spec)
	if spec.Risk != nil {
		ref := status.UserRef
		if spec.Risk.Target == riskv1.EntityRisk_SESSION {
			ref = status.SessionRef
		}
		if ref != nil {
			status.Risk = &riskv1.Detection_Status_Risk{
				EntityRef: ref,
				ExpiresAt: pbutils.Timestamp(arg.at.Add(riskDuration)),
			}
		}
	}

	det := &detection{
		item: &riskv1.Detection{
			ApiVersion: uriskv1.APIVersion,
			Kind:       uriskv1.KindDetection,
			Metadata: &metav1.Metadata{
				Uid:  uuid.New().String(),
				Name: getDetectionName(m.rule.Metadata.Name),
			},
			Spec:   &riskv1.Detection_Spec{},
			Status: status,
		},
		revision:     m.revision,
		groupKey:     arg.groupKey,
		firstMatchAt: arg.at,
		lastMatchAt:  arg.at,
		riskDuration: riskDuration,
		eventIDs:     arg.eventIDs,
		isNew:        true,
		isChanged:    true,
	}

	group := m.groups[arg.groupKey]
	idx, _ := slices.BinarySearchFunc(group, arg.at, func(det *detection, at time.Time) int {
		if det.firstMatchAt.After(at) {
			return 1
		}
		return -1
	})
	m.groups[arg.groupKey] = slices.Insert(group, idx, det)
	m.changed = append(m.changed, det)
}

func (m *merger) getUnmatched(lo, hi time.Time) []*detection {
	var ret []*detection
	for _, group := range m.groups {
		for _, det := range group {
			if !det.isNew && !det.isMatched && !det.isFinal() &&
				!det.firstMatchAt.Before(lo) && det.lastMatchAt.Before(hi) {
				ret = append(ret, det)
			}
		}
	}

	return ret
}

func (m *merger) retract(det *detection) {
	det.oldItem = pbutils.Clone(det.item).(*riskv1.Detection)
	det.item.Status.IsRetracted = true
	det.isChanged = true
	m.changed = append(m.changed, det)
}

func (m *merger) merge(det *detection, arg *match) {
	det.isMatched = true
	status := det.item.Status
	isChanged := mergeResult(status, arg.status)

	if arg.firstAt.Before(status.FirstEventAt.AsTime()) {
		status.FirstEventAt = pbutils.Timestamp(arg.firstAt)
		det.eventCount = 0
		isChanged = true
	}
	if arg.at.After(status.LastEventAt.AsTime()) {
		status.LastEventAt = pbutils.Timestamp(arg.at)
		isChanged = true
	}
	if arg.at.After(det.lastMatchAt) {
		det.lastMatchAt = arg.at
		isChanged = true
	}
	expiresAt := arg.at.Add(det.riskDuration)
	if status.IsPartial && !arg.isPartial {
		status.IsPartial = false
		if status.Risk != nil {
			status.Risk.ExpiresAt = pbutils.Timestamp(expiresAt)
		}
		isChanged = true
	}
	if status.Risk != nil && status.IsPartial == arg.isPartial {
		if expiresAt.After(status.Risk.ExpiresAt.AsTime()) {
			status.Risk.ExpiresAt = pbutils.Timestamp(expiresAt)
			isChanged = true
		}
	}

	if !isChanged {
		return
	}

	for _, id := range arg.eventIDs {
		if len(det.eventIDs) < maxDetectionEvents && !slices.Contains(det.eventIDs, id) {
			det.eventIDs = append(det.eventIDs, id)
		}
	}
	if !det.isChanged {
		det.isChanged = true
		m.changed = append(m.changed, det)
	}
}

func mergeResult(status, arg *riskv1.Detection_Status) bool {
	ret := false
	setMax := func(dst *uint32, val uint32) {
		if val > *dst {
			*dst = val
			ret = true
		}
	}

	switch status.Type.(type) {
	case *riskv1.Detection_Status_Threshold_:
		threshold := status.GetThreshold()
		setMax(&threshold.Count, arg.GetThreshold().GetCount())
		for i, item := range arg.GetThreshold().GetDistinctCounts() {
			if i < len(threshold.DistinctCounts) {
				setMax(&threshold.DistinctCounts[i].Count, item.Count)
			}
		}
	case *riskv1.Detection_Status_Sequence_:
		setMax(&status.GetSequence().FirstCount, arg.GetSequence().GetFirstCount())
	case *riskv1.Detection_Status_NewValue_:
		newValue := status.GetNewValue()
		for _, item := range arg.GetNewValue().GetValues() {
			if len(newValue.Values) >= maxDetectionValues ||
				slices.ContainsFunc(newValue.Values, func(o *riskv1.Detection_Status_NewValue_Value) bool {
					return pbutils.IsEqual(o, item)
				}) {
				continue
			}
			newValue.Values = append(newValue.Values, item)
			ret = true
		}
	}

	return ret
}

const detectionCols = `uid, name, resource_version, last_resource_version, created_at, updated_at,
	actor_ref, actor_operation, rule_uid, rule_name, rule_version, revision, group_key, severity, mitre_techniques,
	user_uid, user_name, session_uid, session_name, device_uid, device_name, service_uid, service_name, source_ip,
	first_event_at, last_event_at, first_match_at, last_match_at, is_partial, is_retracted,
	risk_kind, risk_uid, risk_name, risk_expires_at, risk_duration_ms,
	review_state, review_reason, review_user_uid, review_user_name, review_updated_at, body, event_count`

func toTimestamp(arg sql.NullTime) *timestamppb.Timestamp {
	if !arg.Valid {
		return nil
	}

	return pbutils.Timestamp(arg.Time)
}

func scanDetection(row rowScanner, dests ...any) (*detection, error) {
	ret := &detection{}
	md := &metav1.Metadata{}
	status := &riskv1.Detection_Status{}

	var createdAt, firstEventAt, lastEventAt time.Time
	var updatedAt, riskExpiresAt, reviewUpdatedAt sql.NullTime
	var lastVersion, actorRef, actorOperation, ruleVersion sql.NullString
	var riskUID, riskName, reviewReason, reviewUserUID, reviewUserName sql.NullString
	var ruleUID, ruleName string
	var severity, reviewState int32
	var riskKind sql.NullInt32
	var riskDurationMs sql.NullInt64
	var isPartial, isRetracted bool
	var refs matchRefs
	var mitreTechniques any
	var body []byte

	refDests, setRefs := scanRefs(&refs)

	all := []any{
		&md.Uid, &md.Name, &md.ResourceVersion, &lastVersion, &createdAt, &updatedAt,
		&actorRef, &actorOperation, &ruleUID, &ruleName, &ruleVersion, &ret.revision, &ret.groupKey,
		&severity, &mitreTechniques,
	}
	all = append(all, refDests...)
	all = append(all,
		&firstEventAt, &lastEventAt, &ret.firstMatchAt, &ret.lastMatchAt, &isPartial, &isRetracted,
		&riskKind, &riskUID, &riskName, &riskExpiresAt, &riskDurationMs,
		&reviewState, &reviewReason, &reviewUserUID, &reviewUserName, &reviewUpdatedAt, &body, &ret.eventCount)
	all = append(all, dests...)

	if err := row.Scan(all...); err != nil {
		return nil, err
	}

	if err := pbutils.Unmarshal(body, status); err != nil {
		return nil, err
	}

	setRefs()

	md.CreatedAt = pbutils.Timestamp(createdAt)
	md.UpdatedAt = toTimestamp(updatedAt)
	md.LastResourceVersion = lastVersion.String
	md.ActorOperation = actorOperation.String
	if actorRef.Valid {
		md.ActorRef = &metav1.ObjectReference{}
		if err := pbutils.UnmarshalJSON([]byte(actorRef.String), md.ActorRef); err != nil {
			return nil, err
		}
	}

	status.DetectionRuleRef = getRiskRef(uriskv1.KindDetectionRule, ruleUID, ruleName)
	status.DetectionRuleRef.ResourceVersion = ruleVersion.String
	status.Severity = riskv1.Severity(severity)
	status.MitreTechniqueIDs = toStrings(mitreTechniques)
	status.UserRef = getRef(ucorev1.KindUser, refs.userUID, refs.userName)
	status.SessionRef = getRef(ucorev1.KindSession, refs.sessionUID, refs.sessionName)
	status.DeviceRef = getRef(ucorev1.KindDevice, refs.deviceUID, refs.deviceName)
	status.ServiceRef = getRef(ucorev1.KindService, refs.serviceUID, refs.serviceName)
	status.SourceIP = refs.sourceIP
	status.FirstEventAt = pbutils.Timestamp(firstEventAt)
	status.LastEventAt = pbutils.Timestamp(lastEventAt)
	status.IsPartial = isPartial
	status.IsRetracted = isRetracted
	status.Review = &riskv1.Detection_Status_Review{
		State:     riskv1.Detection_Status_Review_State(reviewState),
		Reason:    reviewReason.String,
		UserRef:   getRef(ucorev1.KindUser, reviewUserUID.String, reviewUserName.String),
		UpdatedAt: toTimestamp(reviewUpdatedAt),
	}
	if riskKind.Valid {
		status.Risk = &riskv1.Detection_Status_Risk{
			EntityRef: getEntityRef(riskv1.EntityRisk_Kind(riskKind.Int32), riskUID.String, riskName.String),
			ExpiresAt: toTimestamp(riskExpiresAt),
		}
		ret.riskDuration = riskExpiresAt.Time.Sub(ret.lastMatchAt)
		if riskDurationMs.Valid {
			ret.riskDuration = time.Duration(riskDurationMs.Int64) * time.Millisecond
		}
	}

	ret.item = &riskv1.Detection{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindDetection,
		Metadata:   md,
		Spec:       &riskv1.Detection_Spec{},
		Status:     status,
	}

	return ret, nil
}

func listDetections(ctx context.Context, q queryer, cond string, args []any) ([]*detection, error) {
	var ret []*detection
	err := queryRows(ctx, q, fmt.Sprintf(`SELECT %s FROM detection WHERE %s`, detectionCols, cond), args,
		func(row rowScanner) error {
			det, err := scanDetection(row)
			if err != nil {
				return err
			}
			ret = append(ret, det)
			return nil
		})

	return ret, err
}

var detectionUpsert = func() string {
	cols := strings.Split(strings.NewReplacer("\n", "", "\t", "", " ", "").Replace(detectionCols), ",")
	cols = append(cols, "events")

	var sets []string
	for _, col := range []string{
		"resource_version", "last_resource_version", "updated_at", "actor_ref", "actor_operation",
		"first_event_at", "last_event_at", "last_match_at", "is_partial", "is_retracted", "risk_expires_at",
		"review_state", "review_reason", "review_user_uid", "review_user_name", "review_updated_at",
		"body", "event_count",
	} {
		sets = append(sets, fmt.Sprintf("%s = excluded.%s", col, col))
	}
	sets = append(sets, "events = COALESCE(excluded.events, detection.events)")

	return fmt.Sprintf(`INSERT INTO detection (%s) VALUES %%s ON CONFLICT (uid) DO UPDATE SET %s`,
		strings.Join(cols, ", "), strings.Join(sets, ", "))
}()

func (d *detection) touch(now time.Time, actorRef *metav1.ObjectReference, operation string) {
	md := d.item.Metadata
	if d.isNew {
		md.CreatedAt = pbutils.Timestamp(now)
	} else {
		md.UpdatedAt = pbutils.Timestamp(now)
		md.LastResourceVersion = md.ResourceVersion
	}

	md.ResourceVersion = vutils.UUIDv7()
	md.ActorRef = actorRef
	md.ActorOperation = operation
}

func (d *detection) values() ([]any, error) {
	md, status := d.item.Metadata, d.item.Status

	body, err := pbutils.Marshal(&riskv1.Detection_Status{
		GroupBy: status.GroupBy,
		Type:    status.Type,
	})
	if err != nil {
		return nil, err
	}

	var events any
	if len(status.Events) > 0 {
		eventsBytes, err := pbutils.Marshal(&riskv1.Detection_Status{
			Events: status.Events,
		})
		if err != nil {
			return nil, err
		}
		events = eventsBytes
	}

	var actorRef any
	if md.ActorRef != nil {
		actorRefBytes, err := pbutils.MarshalJSON(md.ActorRef, false)
		if err != nil {
			return nil, err
		}
		actorRef = string(actorRefBytes)
	}

	getTime := func(arg *timestamppb.Timestamp) any {
		if arg == nil {
			return nil
		}
		return arg.AsTime()
	}
	getRefValues := func(ref *metav1.ObjectReference) []any {
		return []any{nullStr(ref.GetUid()), nullStr(ref.GetName())}
	}

	ret := []any{
		md.Uid, md.Name, md.ResourceVersion, nullStr(md.LastResourceVersion),
		md.CreatedAt.AsTime(), getTime(md.UpdatedAt), actorRef, nullStr(md.ActorOperation),
		status.DetectionRuleRef.Uid, status.DetectionRuleRef.Name, nullStr(status.DetectionRuleRef.ResourceVersion),
		d.revision, d.groupKey, int32(status.Severity), status.MitreTechniqueIDs,
	}
	for _, ref := range []*metav1.ObjectReference{
		status.UserRef, status.SessionRef, status.DeviceRef, status.ServiceRef,
	} {
		ret = append(ret, getRefValues(ref)...)
	}
	ret = append(ret, nullStr(status.SourceIP),
		status.FirstEventAt.AsTime(), status.LastEventAt.AsTime(), d.firstMatchAt.UTC(), d.lastMatchAt.UTC(),
		status.IsPartial, status.IsRetracted)

	if risk := status.Risk; risk != nil {
		ret = append(ret, int32(riskutils.GetEntityKind(risk.EntityRef)),
			risk.EntityRef.Uid, risk.EntityRef.Name, risk.ExpiresAt.AsTime(), d.riskDuration.Milliseconds())
	} else {
		ret = append(ret, nil, nil, nil, nil, nil)
	}

	ret = append(ret, int32(status.Review.State), nullStr(status.Review.Reason))
	ret = append(ret, getRefValues(status.Review.UserRef)...)

	return append(ret, getTime(status.Review.UpdatedAt), body, d.eventCount, events), nil
}

func (s *Server) saveDetections(ctx context.Context, tx *sql.Tx, detections []*detection) error {
	for batch := range slices.Chunk(detections, detectionSaveBatch) {
		var args []any
		rows := make([]string, 0, len(batch))
		for _, det := range batch {
			vals, err := det.values()
			if err != nil {
				return err
			}
			rows = append(rows, fmt.Sprintf("(%s)", placeholders(len(vals))))
			args = append(args, vals...)
		}

		if _, err := tx.ExecContext(ctx, fmt.Sprintf(detectionUpsert, strings.Join(rows, ", ")), args...); err != nil {
			return err
		}
	}

	return nil
}

func (s *Server) setEvents(ctx context.Context, q queryer, spec *riskv1.DetectionRule_Spec,
	mc *matchCtx, detections []*detection) error {
	var items []*detection
	for _, det := range detections {
		if det.eventCount < maxDetectionEvents {
			items = append(items, det)
		}
	}

	fn := s.setEventsByRange
	if spec.GetNewValue() != nil || spec.GetImpossibleTravel() != nil {
		fn = s.setEventsByID
	}

	for batch := range slices.Chunk(items, detectionEventsBatch) {
		if err := fn(ctx, q, spec, mc, batch); err != nil {
			return err
		}
	}

	return nil
}

func (s *Server) setEventsByRange(ctx context.Context, q queryer,
	spec *riskv1.DetectionRule_Spec, mc *matchCtx, detections []*detection) error {
	from := detections[0].item.Status.FirstEventAt.AsTime()
	to := detections[0].item.Status.LastEventAt.AsTime()
	for _, det := range detections[1:] {
		if t := det.item.Status.FirstEventAt.AsTime(); t.Before(from) {
			from = t
		}
		if t := det.item.Status.LastEventAt.AsTime(); t.After(to) {
			to = t
		}
	}

	groupBy := riskutils.GetGroupBy(spec)

	rq, err := newRuleQuery(spec, mc, from, to.Add(time.Microsecond), 0, groupBy)
	if err != nil {
		return err
	}

	where := rq.where
	if seq := spec.GetSequence(); seq != nil {
		first, err := rq.filter(seq.First)
		if err != nil {
			return err
		}
		last, err := rq.filter(seq.Last)
		if err != nil {
			return err
		}
		where = fmt.Sprintf("%s AND (%s OR %s)", where, first, last)
	}

	var rows []string
	for i, det := range detections {
		vals := []string{
			fmt.Sprintf("%d", i),
			fmt.Sprintf("CAST(%s AS TIMESTAMP)", rq.p(det.item.Status.FirstEventAt.AsTime())),
			fmt.Sprintf("CAST(%s AS TIMESTAMP)", rq.p(det.item.Status.LastEventAt.AsTime())),
		}
		for _, val := range getGroupValues(det.groupKey) {
			vals = append(vals, fmt.Sprintf("CAST(%s AS VARCHAR)", rq.p(val)))
		}
		rows = append(rows, "("+strings.Join(vals, ", ")+")")
	}

	conds := []string{fmt.Sprintf("e.ts >= %s", rq.lo), "e.ts >= d.first_at", "e.ts <= d.last_at"}
	for i, field := range groupBy {
		conds = append(conds, fmt.Sprintf("CAST(e.%s AS VARCHAR) = d.g%d", fieldCols[field].col, i))
	}

	query := fmt.Sprintf(`SELECT %s, idx FROM (
	SELECT e.*, d.idx FROM %s JOIN (VALUES %s) d(%s) ON %s WHERE %s
	QUALIFY row_number() OVER (PARTITION BY d.idx ORDER BY e.ts, e.id) <= %d
) ORDER BY idx, ts, id`, eventCols, rq.from(),
		strings.Join(rows, ", "), joinCols([]string{"idx", "first_at", "last_at"}, fieldKeys("g", len(groupBy))),
		strings.Join(conds, " AND "), where, maxDetectionEvents)

	for _, det := range detections {
		det.item.Status.Events = nil
	}

	if err := queryRows(ctx, q, query, rq.args, func(row rowScanner) error {
		var idx int
		ev, err := scanEvent(row, &idx)
		if err != nil {
			return err
		}
		detections[idx].item.Status.Events = append(detections[idx].item.Status.Events, ev)
		return nil
	}); err != nil {
		return err
	}

	for _, det := range detections {
		det.eventCount = len(det.item.Status.Events)
	}

	return nil
}

func (s *Server) setEventsByID(ctx context.Context, q queryer,
	_ *riskv1.DetectionRule_Spec, _ *matchCtx, detections []*detection) error {
	var ids, uids []any
	byUID := make(map[string]*detection)
	for _, det := range detections {
		for _, id := range det.eventIDs {
			ids = append(ids, id)
		}
		if !det.isNew {
			uids = append(uids, det.item.Metadata.Uid)
			byUID[det.item.Metadata.Uid] = det
		}
	}

	if len(uids) > 0 {
		if err := queryRows(ctx, q, fmt.Sprintf(`SELECT uid, events FROM detection WHERE uid IN (%s)`,
			placeholders(len(uids))), uids, func(row rowScanner) error {
			var uid string
			var events []byte
			if err := row.Scan(&uid, &events); err != nil {
				return err
			}
			return byUID[uid].setStoredEvents(events)
		}); err != nil {
			return err
		}
	}

	events := make(map[string]*riskv1.Event)
	if len(ids) > 0 {
		if err := queryRows(ctx, q, fmt.Sprintf(`SELECT %s FROM event WHERE id IN (%s)`,
			eventCols, placeholders(len(ids))), ids, func(row rowScanner) error {
			ev, err := scanEvent(row)
			if err != nil {
				return err
			}
			events[ev.Id] = ev
			return nil
		}); err != nil {
			return err
		}
	}

	for _, det := range detections {
		status := det.item.Status
		for _, id := range det.eventIDs {
			if ev, ok := events[id]; ok && !slices.ContainsFunc(status.Events, func(o *riskv1.Event) bool {
				return o.Id == id
			}) {
				status.Events = append(status.Events, ev)
			}
		}

		slices.SortStableFunc(status.Events, func(a, b *riskv1.Event) int {
			return a.CreatedAt.AsTime().Compare(b.CreatedAt.AsTime())
		})
		if len(status.Events) > maxDetectionEvents {
			status.Events = status.Events[:maxDetectionEvents]
		}
		det.eventCount = len(status.Events)
	}

	return nil
}

func (d *detection) setStoredEvents(arg []byte) error {
	ret := &riskv1.Detection_Status{}
	if err := pbutils.Unmarshal(arg, ret); err != nil {
		return err
	}

	d.item.Status.Events = ret.Events

	return nil
}
