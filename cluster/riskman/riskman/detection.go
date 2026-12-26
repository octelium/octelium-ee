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
	"math"
	"slices"
	"strings"
	"time"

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
	maxFirstEvents         = 10
	maxDetectionValues     = 20
	maxDetectionNamePrefix = 27
	detectionNameRandom    = 12
	maxRuleDetections      = 500
	ruleDetectionsPeriod   = time.Hour
	detectionEventsBatch   = 100
	maxEventIDs            = 2000
	detectionSaveBatch     = 50
	maxPreviewDetections   = 100000
	manualDetectionPrefix  = "manual"
	matchBucketInterval    = time.Hour
)

const (
	originRule   = 1
	originManual = 2
)

const (
	evidenceComplete  = 1
	evidencePartial   = 2
	evidenceRetracted = 3
)

type detection struct {
	item             *riskv1.Detection
	revision         string
	groupKey         string
	anchorAt         time.Time
	duration         time.Duration
	decayInterval    time.Duration
	isRetracted      bool
	respondedMatchAt time.Time
	actions          []*riskv1.ResponseAction
	firstEvents      []*riskv1.Event
	events           []*riskv1.Event

	oldItem     *riskv1.Detection
	rangeEnd    time.Time
	firstMatch  *match
	lastMatch   *match
	eventIDs    []string
	isNew       bool
	isRebuilt   bool
	rebuildFrom time.Time
	keptBuckets int
}

func (d *detection) isManual() bool {
	return d.item.Status.GetManual() != nil
}

func (d *detection) isAlert() bool {
	return d.item.Status.Mode == riskv1.DetectionRule_Spec_ALERT
}

func (d *detection) isSealed() bool {
	return d.item.Status.ClosedAt != nil
}

func (d *detection) isRetired() bool {
	return d.item.Status.Retirement != nil
}

func (d *detection) isConfirmed() bool {
	triage := d.item.Status.Triage
	return triage.GetVerdict() == riskv1.Detection_Status_Triage_TRUE_POSITIVE &&
		triage.GetStatus() != riskv1.Detection_Status_Triage_CLOSED
}

func (d *detection) getExpiresAt() time.Time {
	return d.item.Status.LastMatchAt.AsTime().Add(d.duration)
}

func (d *detection) getState(now time.Time) riskv1.Detection_Status_State {
	status := d.item.Status

	switch {
	case d.isConfirmed():
		return riskv1.Detection_Status_ACTIVE
	case d.isRetracted:
		return riskv1.Detection_Status_RETRACTED
	case status.Triage.GetStatus() == riskv1.Detection_Status_Triage_CLOSED:
		return riskv1.Detection_Status_CLOSED
	case status.Retirement != nil:
		return riskv1.Detection_Status_RETIRED
	case !now.Before(d.getExpiresAt()):
		return riskv1.Detection_Status_EXPIRED
	case status.IsPartial:
		return riskv1.Detection_Status_PARTIAL
	default:
		return riskv1.Detection_Status_ACTIVE
	}
}

func (d *detection) setComputed(now time.Time) {
	status := d.item.Status
	expiresAt := d.getExpiresAt()
	status.State = d.getState(now)
	status.Score = 0
	status.ScoreExpiresAt = nil
	status.ExpiresAt = pbutils.Timestamp(expiresAt)

	switch {
	case d.isConfirmed():
		status.Score = status.BaseScore
		status.ExpiresAt = nil
	case status.State == riskv1.Detection_Status_ACTIVE:
		lastMatchAt := status.LastMatchAt.AsTime()
		status.Score = riskutils.GetScore(status.BaseScore, lastMatchAt, d.decayInterval, now)
		status.ScoreExpiresAt = pbutils.Timestamp(riskutils.GetScoreExpiresAt(status.BaseScore, lastMatchAt,
			d.decayInterval, expiresAt, now))
	}

	status.Level = riskutils.GetScoreLevel(status.Score)
}

func (d *detection) getProto(now time.Time) *riskv1.Detection {
	d.setComputed(now)
	return d.item
}

func (d *detection) setActive(now time.Time) {
	if d.item.Status.ActiveAt == nil && d.getState(now) == riskv1.Detection_Status_ACTIVE {
		d.item.Status.ActiveAt = pbutils.Timestamp(now)
	}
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

func getRandomName(prefix string, maxPrefix int) string {
	if len(prefix) > maxPrefix {
		prefix = strings.TrimRight(prefix[:maxPrefix], "-")
	}

	return fmt.Sprintf("%s-%s", prefix, utilrand.GetRandomStringLowercase(detectionNameRandom))
}

func getDetectionName(ruleName string) string {
	return getRandomName(ruleName, maxDetectionNamePrefix)
}

func getEntityRef(status *riskv1.Detection_Status, kind riskv1.EntityRisk_Kind) *metav1.ObjectReference {
	switch kind {
	case riskv1.EntityRisk_USER:
		return status.UserRef
	case riskv1.EntityRisk_SESSION:
		return status.SessionRef
	default:
		return nil
	}
}

func getTargetRef(status *riskv1.Detection_Status, spec *riskv1.DetectionRule_Spec) *metav1.ObjectReference {
	if riskutils.GetMode(spec) == riskv1.DetectionRule_Spec_TEST {
		return nil
	}

	return getEntityRef(status, spec.GetRisk().GetTarget())
}

func getGroupColumn(status *riskv1.Detection_Status, field riskv1.Event_Field) (string, string) {
	for _, item := range status.GroupBy {
		if item.Field != field {
			continue
		}
		if item.Ref != nil {
			return item.Ref.Uid, item.Ref.Name
		}
		return item.Value, ""
	}

	return "", ""
}

const detectionCols = `uid, name, resource_version, last_resource_version, actor_ref, actor_operation,
	created_at, updated_at, origin, mode, rule_uid, rule_name, rule_version, revision, group_key,
	user_uid, user_name, session_uid, session_name, service_uid, service_name, source_ip,
	severity, base_score, confidence, entity_kind, mitre_techniques,
	anchor_at, first_match_at, last_match_at, match_count, active_at, expires_at, decay_interval_us,
	merge_expires_at, evidence, retired_reason, retired_at,
	triage_status, triage_verdict, triage_assignee_uid, triage_assignee_name, triage_reason,
	triage_user_uid, triage_user_name, triage_updated_at, triaged_at, closed_at, responded_match_at,
	responses, actions, body, first_events, events`

var detectionUpdateCols = []string{
	"resource_version", "last_resource_version", "actor_ref", "actor_operation", "updated_at",
	"first_match_at", "last_match_at", "match_count", "active_at", "expires_at", "evidence",
	"retired_reason", "retired_at", "triage_status", "triage_verdict", "triage_assignee_uid",
	"triage_assignee_name", "triage_reason", "triage_user_uid", "triage_user_name", "triage_updated_at",
	"triaged_at", "closed_at", "responded_match_at", "responses", "actions", "body", "first_events", "events",
}

var detectionUpsert = func() string {
	cols := strings.Split(strings.NewReplacer("\n", "", "\t", "", " ", "").Replace(detectionCols), ",")

	sets := make([]string, 0, len(detectionUpdateCols))
	for _, col := range detectionUpdateCols {
		sets = append(sets, fmt.Sprintf("%s = excluded.%s", col, col))
	}

	return fmt.Sprintf(`INSERT INTO detection (%s) VALUES %%s ON CONFLICT (uid) DO UPDATE SET %s`,
		strings.Join(cols, ", "), strings.Join(sets, ", "))
}()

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
	triage := &riskv1.Detection_Status_Triage{}

	var createdAt, anchorAt, firstMatchAt, lastMatchAt, expiresAt, mergeExpiresAt time.Time
	var updatedAt, activeAt, retiredAt, triageUpdatedAt, triagedAt, closedAt, respondedMatchAt sql.NullTime
	var lastVersion, actorRef, actorOperation sql.NullString
	var ruleUID, ruleName, ruleVersion, revision, groupKey sql.NullString
	var userUID, userName, sessionUID, sessionName, serviceUID, serviceName, sourceIP sql.NullString
	var assigneeUID, assigneeName, triageReason, triageUserUID, triageUserName sql.NullString
	var origin, mode, severity, baseScore, evidence, triageStatus int32
	var confidence, entityKind, retiredReason, triageVerdict sql.NullInt32
	var decayIntervalUs sql.NullInt64
	var matchCount uint32
	var mitreTechniques any
	var responses, actions, body, firstEvents, events []byte

	all := []any{
		&md.Uid, &md.Name, &md.ResourceVersion, &lastVersion, &actorRef, &actorOperation,
		&createdAt, &updatedAt, &origin, &mode, &ruleUID, &ruleName, &ruleVersion, &revision, &groupKey,
		&userUID, &userName, &sessionUID, &sessionName, &serviceUID, &serviceName, &sourceIP,
		&severity, &baseScore, &confidence, &entityKind, &mitreTechniques,
		&anchorAt, &firstMatchAt, &lastMatchAt, &matchCount, &activeAt, &expiresAt, &decayIntervalUs,
		&mergeExpiresAt, &evidence, &retiredReason, &retiredAt,
		&triageStatus, &triageVerdict, &assigneeUID, &assigneeName, &triageReason,
		&triageUserUID, &triageUserName, &triageUpdatedAt, &triagedAt, &closedAt, &respondedMatchAt,
		&responses, &actions, &body, &firstEvents, &events,
	}
	all = append(all, dests...)

	if err := row.Scan(all...); err != nil {
		return nil, err
	}

	if err := pbutils.Unmarshal(body, status); err != nil {
		return nil, err
	}

	if len(responses) > 0 {
		res := &riskv1.Detection_Status{}
		if err := pbutils.Unmarshal(responses, res); err != nil {
			return nil, err
		}
		status.Responses = res.Responses
	}

	if len(actions) > 0 {
		res := &riskv1.ResponseActionList{}
		if err := pbutils.Unmarshal(actions, res); err != nil {
			return nil, err
		}
		ret.actions = res.Items
	}

	var err error
	if ret.firstEvents, err = unmarshalEvents(firstEvents); err != nil {
		return nil, err
	}
	if ret.events, err = unmarshalEvents(events); err != nil {
		return nil, err
	}
	for _, ev := range ret.events {
		ret.eventIDs = append(ret.eventIDs, ev.Id)
	}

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

	if origin == originRule {
		status.DetectionRuleRef = getRiskRef(uriskv1.KindDetectionRule, ruleUID.String, ruleName.String)
		status.DetectionRuleRef.ResourceVersion = ruleVersion.String
	}

	status.Mode = riskv1.DetectionRule_Spec_Mode(mode)
	status.Severity = riskv1.Severity(severity)
	status.BaseScore = uint32(baseScore)
	status.Confidence = uint32(confidence.Int32)
	status.MitreTechniqueIDs = toStrings(mitreTechniques)
	status.UserRef = getRef(ucorev1.KindUser, userUID.String, userName.String)
	status.SessionRef = getRef(ucorev1.KindSession, sessionUID.String, sessionName.String)
	status.EntityRef = getEntityRef(status, riskv1.EntityRisk_Kind(entityKind.Int32))
	status.FirstMatchAt = pbutils.Timestamp(firstMatchAt)
	status.LastMatchAt = pbutils.Timestamp(lastMatchAt)
	status.MatchCount = matchCount
	status.ActiveAt = toTimestamp(activeAt)
	status.ExpiresAt = pbutils.Timestamp(expiresAt)
	status.MergeExpiresAt = pbutils.Timestamp(mergeExpiresAt)
	status.IsPartial = evidence == evidencePartial
	status.TriagedAt = toTimestamp(triagedAt)
	status.ClosedAt = toTimestamp(closedAt)

	if retiredReason.Valid {
		status.Retirement = &riskv1.Detection_Status_Retirement{
			Reason:    riskv1.Detection_Status_Retirement_Reason(retiredReason.Int32),
			CreatedAt: toTimestamp(retiredAt),
		}
	}

	triage.Status = riskv1.Detection_Status_Triage_Status(triageStatus)
	triage.Verdict = riskv1.Detection_Status_Triage_Verdict(triageVerdict.Int32)
	triage.AssigneeRef = getRef(ucorev1.KindUser, assigneeUID.String, assigneeName.String)
	triage.Reason = triageReason.String
	triage.UserRef = getRef(ucorev1.KindUser, triageUserUID.String, triageUserName.String)
	triage.UpdatedAt = toTimestamp(triageUpdatedAt)
	status.Triage = triage

	ret.revision = revision.String
	ret.groupKey = groupKey.String
	ret.anchorAt = anchorAt
	ret.duration = expiresAt.Sub(lastMatchAt)
	ret.decayInterval = time.Duration(decayIntervalUs.Int64) * time.Microsecond
	ret.isRetracted = evidence == evidenceRetracted
	ret.respondedMatchAt = respondedMatchAt.Time

	ret.item = &riskv1.Detection{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindDetection,
		Metadata:   md,
		Spec:       &riskv1.Detection_Spec{},
		Status:     status,
	}

	return ret, nil
}

func unmarshalEvents(arg []byte) ([]*riskv1.Event, error) {
	if len(arg) == 0 {
		return nil, nil
	}

	ret := &riskv1.EventList{}
	if err := pbutils.Unmarshal(arg, ret); err != nil {
		return nil, err
	}

	return ret.Items, nil
}

func marshalEvents(events []*riskv1.Event) (any, error) {
	if len(events) == 0 {
		return nil, nil
	}

	return pbutils.Marshal(&riskv1.EventList{Items: events})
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

func getTimeValue(arg *timestamppb.Timestamp) any {
	if arg == nil {
		return nil
	}

	return arg.AsTime()
}

func nullZeroTime(arg time.Time) any {
	if arg.IsZero() {
		return nil
	}

	return arg.UTC()
}

func nullUint(arg uint32) any {
	if arg == 0 {
		return nil
	}

	return arg
}

func (d *detection) getEvidence() int32 {
	switch {
	case d.isRetracted:
		return evidenceRetracted
	case d.item.Status.IsPartial:
		return evidencePartial
	default:
		return evidenceComplete
	}
}

func (d *detection) values() ([]any, error) {
	md, status := d.item.Metadata, d.item.Status

	body, err := pbutils.Marshal(&riskv1.Detection_Status{
		GroupBy:      status.GroupBy,
		MatchBuckets: status.MatchBuckets,
		Type:         status.Type,
	})
	if err != nil {
		return nil, err
	}

	var responses, actions any
	if len(status.Responses) > 0 {
		if responses, err = pbutils.Marshal(&riskv1.Detection_Status{Responses: status.Responses}); err != nil {
			return nil, err
		}
	}
	if len(d.actions) > 0 {
		if actions, err = pbutils.Marshal(&riskv1.ResponseActionList{Items: d.actions}); err != nil {
			return nil, err
		}
	}
	firstEvents, err := marshalEvents(d.firstEvents)
	if err != nil {
		return nil, err
	}
	events, err := marshalEvents(d.events)
	if err != nil {
		return nil, err
	}

	var actorRef any
	if md.ActorRef != nil {
		actorRefBytes, err := pbutils.MarshalJSON(md.ActorRef, false)
		if err != nil {
			return nil, err
		}
		actorRef = string(actorRefBytes)
	}

	origin := originRule
	var ruleUID, ruleName, ruleVersion, revision, groupKey any
	if d.isManual() {
		origin = originManual
	} else {
		ruleUID, ruleName = status.DetectionRuleRef.Uid, status.DetectionRuleRef.Name
		ruleVersion = nullStr(status.DetectionRuleRef.ResourceVersion)
		revision, groupKey = d.revision, d.groupKey
	}

	var entityKind any
	if status.EntityRef != nil {
		entityKind = int32(riskutils.GetEntityKind(status.EntityRef))
	}

	var decayInterval any
	if d.decayInterval > 0 {
		decayInterval = d.decayInterval.Microseconds()
	}

	var retiredReason, retiredAt any
	if retirement := status.Retirement; retirement != nil {
		retiredReason, retiredAt = int32(retirement.Reason), retirement.CreatedAt.AsTime()
	}

	serviceUID, serviceName := getGroupColumn(status, riskv1.Event_SERVICE)
	sourceIP, _ := getGroupColumn(status, riskv1.Event_SOURCE_IP)

	triage := status.Triage
	var triageVerdict any
	if triage.Verdict != riskv1.Detection_Status_Triage_VERDICT_UNSET {
		triageVerdict = int32(triage.Verdict)
	}

	return []any{
		md.Uid, md.Name, md.ResourceVersion, nullStr(md.LastResourceVersion), actorRef, nullStr(md.ActorOperation),
		md.CreatedAt.AsTime(), getTimeValue(md.UpdatedAt), origin, int32(status.Mode),
		ruleUID, ruleName, ruleVersion, revision, groupKey,
		nullStr(status.UserRef.GetUid()), nullStr(status.UserRef.GetName()),
		nullStr(status.SessionRef.GetUid()), nullStr(status.SessionRef.GetName()),
		nullStr(serviceUID), nullStr(serviceName), nullStr(sourceIP),
		int32(status.Severity), status.BaseScore, nullUint(status.Confidence), entityKind, status.MitreTechniqueIDs,
		d.anchorAt.UTC(), status.FirstMatchAt.AsTime(), status.LastMatchAt.AsTime(),
		max(status.MatchCount, 1), getTimeValue(status.ActiveAt), d.getExpiresAt(), decayInterval,
		status.MergeExpiresAt.AsTime(), d.getEvidence(), retiredReason, retiredAt,
		int32(triage.Status), triageVerdict,
		nullStr(triage.AssigneeRef.GetUid()), nullStr(triage.AssigneeRef.GetName()), nullStr(triage.Reason),
		nullStr(triage.UserRef.GetUid()), nullStr(triage.UserRef.GetName()), getTimeValue(triage.UpdatedAt),
		getTimeValue(status.TriagedAt), getTimeValue(status.ClosedAt), nullZeroTime(d.respondedMatchAt),
		responses, actions, body, firstEvents, events,
	}, nil
}

func addMatchCount(count uint32) uint32 {
	if count == math.MaxUint32 {
		return count
	}

	return count + 1
}

func addMatch(status *riskv1.Detection_Status, m *match) {
	status.MatchCount = addMatchCount(status.MatchCount)

	startAt := m.at.UTC().Truncate(matchBucketInterval)
	if n := len(status.MatchBuckets); n > 0 && status.MatchBuckets[n-1].StartAt.AsTime().Equal(startAt) {
		status.MatchBuckets[n-1].Count = addMatchCount(status.MatchBuckets[n-1].Count)
		return
	}

	status.MatchBuckets = append(status.MatchBuckets, &riskv1.Detection_Status_MatchBucket{
		StartAt: pbutils.Timestamp(startAt),
		Count:   1,
	})
}

type savedDetection struct {
	det       *detection
	actorRef  *metav1.ObjectReference
	operation string
}

func (s *Server) saveDetections(ctx context.Context, tx *sql.Tx, items []*savedDetection, now time.Time) error {
	feed := make([][]byte, 0, len(items))
	for _, item := range items {
		det := item.det
		var oldItem *riskv1.Detection
		if !det.isNew {
			oldItem = det.oldItem
			if oldItem == nil {
				oldItem = pbutils.Clone(det.getProto(now)).(*riskv1.Detection)
			}
		}

		det.touch(now, item.actorRef, item.operation)

		if !det.isAlert() {
			continue
		}

		var event []byte
		var err error
		if oldItem == nil {
			event, err = getFeedCreate(det.getProto(now))
		} else {
			event, err = getFeedUpdate(det.getProto(now), oldItem)
		}
		if err != nil {
			return err
		}
		feed = append(feed, event)
	}

	if err := insertFeed(ctx, tx, feed, now); err != nil {
		return err
	}

	for batch := range slices.Chunk(items, detectionSaveBatch) {
		var args []any
		rows := make([]string, 0, len(batch))
		for _, item := range batch {
			vals, err := item.det.values()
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

	for _, item := range items {
		item.det.isNew = false
		item.det.oldItem = nil
	}

	return nil
}

func (s *Server) saveDetection(ctx context.Context, tx *sql.Tx,
	det *detection, actorRef *metav1.ObjectReference, operation string, now time.Time) error {
	return s.saveDetections(ctx, tx, []*savedDetection{
		{
			det:       det,
			actorRef:  actorRef,
			operation: operation,
		},
	}, now)
}

func (d *detection) snapshot(now time.Time) {
	if d.oldItem == nil && !d.isNew {
		d.oldItem = pbutils.Clone(d.getProto(now)).(*riskv1.Detection)
	}
}
