// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/pkg/errors"
)

type dbQuerier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type delivery struct {
	id              string
	notificationUID string
	eventID         string
	eventType       string
	eventSubject    string
	eventTime       time.Time
	isTest          bool
	state           enterprisev1.NotificationDelivery_State
	payload         []byte
	isCustom        bool
	event           []byte
	err             string
	attemptCount    uint32
	nextAttemptAt   time.Time
	createdAt       time.Time
	updatedAt       time.Time
}

type attemptRecord struct {
	deliveryID   string
	attempt      uint32
	startedAt    time.Time
	duration     time.Duration
	statusCode   int
	err          string
	responseBody string
}

type notificationState struct {
	uid                 string
	consecutiveFailures uint32
	failingSince        time.Time
	droppedCount        uint64
	droppedReason       enterprisev1.NotificationEvent_EventsDroppedData_Reason
	droppedFirstAt      time.Time
	droppedLastAt       time.Time
	totalDropped        uint64
	lastSuccessAt       time.Time
	lastFailureAt       time.Time
	lastError           string
}

var errDeliveryNotFound = errors.New("delivery not found")
var errDeliveryPending = errors.New("delivery is pending")

func (s *Server) withTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}

	return tx.Commit()
}

func toNullTime(t time.Time) sql.NullTime {
	if t.IsZero() {
		return sql.NullTime{}
	}

	return sql.NullTime{Time: t.UTC(), Valid: true}
}

func fromNullTime(t sql.NullTime) time.Time {
	if !t.Valid {
		return time.Time{}
	}

	return t.Time.UTC()
}

func getCursor(ctx context.Context, q dbQuerier, stream string) (string, error) {
	var ret string
	err := q.QueryRowContext(ctx, `SELECT last_id FROM source_cursor WHERE stream = ?`, stream).Scan(&ret)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	return ret, err
}

func listCursorStreams(ctx context.Context, q dbQuerier) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT stream FROM source_cursor`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ret []string
	for rows.Next() {
		var stream string
		if err := rows.Scan(&stream); err != nil {
			return nil, err
		}
		ret = append(ret, stream)
	}

	return ret, rows.Err()
}

func setCursor(ctx context.Context, q dbQuerier, stream, id string, now time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO source_cursor (stream, last_id, updated_at) VALUES (?, ?, ?)
ON CONFLICT (stream) DO UPDATE SET last_id = EXCLUDED.last_id, updated_at = EXCLUDED.updated_at`,
		stream, id, now.UTC())
	return err
}

func deleteCursor(ctx context.Context, q dbQuerier, stream string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM source_cursor WHERE stream = ?`, stream)
	return err
}

const deliveryColumns = `id, notification_uid, event_id, event_type, event_subject, event_time, is_test,
state, payload, is_custom, event, error, attempt_count, next_attempt_at, created_at, updated_at`

const deliveryInfoColumns = `id, notification_uid, event_id, event_type, event_subject, event_time, is_test,
state, NULL, is_custom, NULL, error, attempt_count, next_attempt_at, created_at, updated_at`

func insertDelivery(ctx context.Context, q dbQuerier, d *delivery) (bool, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO delivery (`+deliveryColumns+`)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		d.id, d.notificationUID, d.eventID, d.eventType, d.eventSubject, d.eventTime.UTC(), d.isTest,
		uint8(d.state), d.payload, d.isCustom, d.event, d.err,
		d.attemptCount, toNullTime(d.nextAttemptAt), d.createdAt.UTC(), d.updatedAt.UTC())
	if err != nil {
		return false, err
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}

	return affected > 0, nil
}

func scanDelivery(scan func(dest ...any) error) (*delivery, error) {
	ret := &delivery{}
	var state uint8
	var eventTime, createdAt, updatedAt time.Time
	var nextAttemptAt sql.NullTime
	var errStr sql.NullString

	if err := scan(&ret.id, &ret.notificationUID, &ret.eventID, &ret.eventType, &ret.eventSubject, &eventTime,
		&ret.isTest, &state, &ret.payload, &ret.isCustom, &ret.event, &errStr,
		&ret.attemptCount, &nextAttemptAt, &createdAt, &updatedAt); err != nil {
		return nil, err
	}

	ret.err = errStr.String
	ret.state = enterprisev1.NotificationDelivery_State(state)
	ret.eventTime = eventTime.UTC()
	ret.createdAt = createdAt.UTC()
	ret.updatedAt = updatedAt.UTC()
	ret.nextAttemptAt = fromNullTime(nextAttemptAt)

	return ret, nil
}

func queryDeliveries(ctx context.Context, q dbQuerier, columns, query string, args ...any) ([]*delivery, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+columns+` FROM delivery `+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ret []*delivery
	for rows.Next() {
		d, err := scanDelivery(rows.Scan)
		if err != nil {
			return nil, err
		}
		ret = append(ret, d)
	}

	return ret, rows.Err()
}

func getDelivery(ctx context.Context, q dbQuerier, id string) (*delivery, error) {
	ret, err := scanDelivery(q.QueryRowContext(ctx,
		`SELECT `+deliveryColumns+` FROM delivery WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errDeliveryNotFound
	}

	return ret, err
}

func getPlaceholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

func listDueDeliveries(ctx context.Context, q dbQuerier,
	now time.Time, uids []string, perNotification, limit int) ([]*delivery, error) {
	args := []any{uint8(enterprisev1.NotificationDelivery_PENDING), now.UTC()}
	for _, uid := range uids {
		args = append(args, uid)
	}
	args = append(args, perNotification, limit)

	rows, err := q.QueryContext(ctx, `SELECT id, notification_uid, attempt_count, next_attempt_at FROM delivery
WHERE state = ? AND next_attempt_at <= ? AND notification_uid IN (`+getPlaceholders(len(uids))+`)
QUALIFY row_number() OVER (PARTITION BY notification_uid ORDER BY next_attempt_at, id) <= ?
ORDER BY next_attempt_at, id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ret []*delivery
	for rows.Next() {
		d := &delivery{}
		var nextAttemptAt sql.NullTime
		if err := rows.Scan(&d.id, &d.notificationUID, &d.attemptCount, &nextAttemptAt); err != nil {
			return nil, err
		}
		d.nextAttemptAt = fromNullTime(nextAttemptAt)
		ret = append(ret, d)
	}

	return ret, rows.Err()
}

func listNotificationDeliveries(ctx context.Context, q dbQuerier, notificationUID, cursor string,
	states []enterprisev1.NotificationDelivery_State, limit int) ([]*delivery, error) {

	query := `WHERE notification_uid = ?`
	args := []any{notificationUID}

	if cursor != "" {
		query += ` AND id < ?`
		args = append(args, cursor)
	}

	if len(states) > 0 {
		for _, state := range states {
			args = append(args, uint8(state))
		}
		query += ` AND state IN (` + getPlaceholders(len(states)) + `)`
	}

	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)

	return queryDeliveries(ctx, q, deliveryInfoColumns, query, args...)
}

func updateDelivery(ctx context.Context, q dbQuerier, d *delivery) error {
	_, err := q.ExecContext(ctx,
		`UPDATE delivery SET state = ?, attempt_count = ?, next_attempt_at = ?, updated_at = ? WHERE id = ?`,
		uint8(d.state), d.attemptCount, toNullTime(d.nextAttemptAt), d.updatedAt.UTC(), d.id)
	return err
}

func updateDeliveryPayload(ctx context.Context, q dbQuerier, d *delivery) error {
	_, err := q.ExecContext(ctx,
		`UPDATE delivery SET payload = ?, is_custom = ?, event = ?, error = ? WHERE id = ?`,
		d.payload, d.isCustom, d.event, d.err, d.id)
	return err
}

func updatePendingDelivery(ctx context.Context, q dbQuerier, d *delivery) (bool, error) {
	res, err := q.ExecContext(ctx,
		`UPDATE delivery SET state = ?, attempt_count = ?, next_attempt_at = ?, updated_at = ? WHERE id = ? AND state = ?`,
		uint8(d.state), d.attemptCount, toNullTime(d.nextAttemptAt), d.updatedAt.UTC(), d.id,
		uint8(enterprisev1.NotificationDelivery_PENDING))
	if err != nil {
		return false, err
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}

	return affected > 0, nil
}

func failInterruptedDeliveries(ctx context.Context, q dbQuerier, now time.Time) error {
	_, err := q.ExecContext(ctx,
		`UPDATE delivery SET state = ?, updated_at = ? WHERE state = ? AND next_attempt_at IS NULL`,
		uint8(enterprisev1.NotificationDelivery_FAILED), now.UTC(), uint8(enterprisev1.NotificationDelivery_PENDING))
	return err
}

func cancelPendingDeliveries(ctx context.Context, q dbQuerier, notificationUID string, now time.Time) (int64, error) {
	res, err := q.ExecContext(ctx,
		`UPDATE delivery SET state = ?, next_attempt_at = NULL, updated_at = ? WHERE notification_uid = ? AND state = ?`,
		uint8(enterprisev1.NotificationDelivery_CANCELLED), now.UTC(), notificationUID,
		uint8(enterprisev1.NotificationDelivery_PENDING))
	if err != nil {
		return 0, err
	}

	return res.RowsAffected()
}

func countPendingDeliveries(ctx context.Context, q dbQuerier) (map[string]int, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT notification_uid, count(*) FROM delivery WHERE state = ? AND NOT is_test GROUP BY notification_uid`,
		uint8(enterprisev1.NotificationDelivery_PENDING))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ret := make(map[string]int)
	for rows.Next() {
		var uid string
		var count int
		if err := rows.Scan(&uid, &count); err != nil {
			return nil, err
		}
		ret[uid] = count
	}

	return ret, rows.Err()
}

func insertAttempt(ctx context.Context, q dbQuerier, a *attemptRecord) error {
	_, err := q.ExecContext(ctx, `INSERT INTO attempt
(delivery_id, attempt, started_at, duration_ms, status_code, error, response_body) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		a.deliveryID, a.attempt, a.startedAt.UTC(), uint32(a.duration.Milliseconds()), uint16(a.statusCode),
		a.err, a.responseBody)
	return err
}

func scanAttempt(scan func(dest ...any) error) (*attemptRecord, error) {
	ret := &attemptRecord{}
	var startedAt time.Time
	var durationMS uint32
	var statusCode uint16
	var errStr, responseBody sql.NullString

	if err := scan(&ret.deliveryID, &ret.attempt, &startedAt, &durationMS, &statusCode, &errStr, &responseBody); err != nil {
		return nil, err
	}

	ret.startedAt = startedAt.UTC()
	ret.duration = time.Duration(durationMS) * time.Millisecond
	ret.statusCode = int(statusCode)
	ret.err = errStr.String
	ret.responseBody = responseBody.String

	return ret, nil
}

const attemptColumns = `delivery_id, attempt, started_at, duration_ms, status_code, error, response_body`

func listAttempts(ctx context.Context, q dbQuerier, deliveryID string) ([]*attemptRecord, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT `+attemptColumns+` FROM attempt WHERE delivery_id = ? ORDER BY attempt`, deliveryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ret []*attemptRecord
	for rows.Next() {
		a, err := scanAttempt(rows.Scan)
		if err != nil {
			return nil, err
		}
		ret = append(ret, a)
	}

	return ret, rows.Err()
}

func getLastAttempts(ctx context.Context, q dbQuerier, ids []string) (map[string]*attemptRecord, error) {
	ret := make(map[string]*attemptRecord)
	if len(ids) == 0 {
		return ret, nil
	}

	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}

	rows, err := q.QueryContext(ctx, `SELECT `+attemptColumns+` FROM attempt WHERE delivery_id IN (`+
		getPlaceholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		a, err := scanAttempt(rows.Scan)
		if err != nil {
			return nil, err
		}
		if cur, ok := ret[a.deliveryID]; !ok || a.attempt > cur.attempt {
			ret[a.deliveryID] = a
		}
	}

	return ret, rows.Err()
}

func getNotificationState(ctx context.Context, q dbQuerier, uid string) (*notificationState, error) {
	ret := &notificationState{uid: uid}
	var failingSince, droppedFirstAt, droppedLastAt, lastSuccessAt, lastFailureAt sql.NullTime
	var droppedReason uint8
	var lastError sql.NullString

	err := q.QueryRowContext(ctx, `SELECT consecutive_failures, failing_since, dropped_count, dropped_reason,
dropped_first_at, dropped_last_at, total_dropped, last_success_at, last_failure_at, last_error
FROM notification_state WHERE uid = ?`, uid).Scan(
		&ret.consecutiveFailures, &failingSince, &ret.droppedCount, &droppedReason, &droppedFirstAt, &droppedLastAt,
		&ret.totalDropped, &lastSuccessAt, &lastFailureAt, &lastError)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ret, nil
	case err != nil:
		return nil, err
	}

	ret.failingSince = fromNullTime(failingSince)
	ret.droppedReason = enterprisev1.NotificationEvent_EventsDroppedData_Reason(droppedReason)
	ret.droppedFirstAt = fromNullTime(droppedFirstAt)
	ret.droppedLastAt = fromNullTime(droppedLastAt)
	ret.lastSuccessAt = fromNullTime(lastSuccessAt)
	ret.lastFailureAt = fromNullTime(lastFailureAt)
	ret.lastError = lastError.String

	return ret, nil
}

func saveNotificationState(ctx context.Context, q dbQuerier, st *notificationState) error {
	_, err := q.ExecContext(ctx, `INSERT INTO notification_state (uid, consecutive_failures, failing_since,
dropped_count, dropped_reason, dropped_first_at, dropped_last_at, total_dropped, last_success_at, last_failure_at,
last_error) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (uid) DO UPDATE SET consecutive_failures = EXCLUDED.consecutive_failures,
failing_since = EXCLUDED.failing_since, dropped_count = EXCLUDED.dropped_count,
dropped_reason = EXCLUDED.dropped_reason, dropped_first_at = EXCLUDED.dropped_first_at,
dropped_last_at = EXCLUDED.dropped_last_at, total_dropped = EXCLUDED.total_dropped,
last_success_at = EXCLUDED.last_success_at, last_failure_at = EXCLUDED.last_failure_at,
last_error = EXCLUDED.last_error`,
		st.uid, st.consecutiveFailures, toNullTime(st.failingSince), st.droppedCount, uint8(st.droppedReason),
		toNullTime(st.droppedFirstAt), toNullTime(st.droppedLastAt), st.totalDropped,
		toNullTime(st.lastSuccessAt), toNullTime(st.lastFailureAt), st.lastError)
	return err
}

func deleteNotificationState(ctx context.Context, q dbQuerier, uid string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM notification_state WHERE uid = ?`, uid)
	return err
}

func (st *notificationState) addDropped(reason enterprisev1.NotificationEvent_EventsDroppedData_Reason, at time.Time) {
	if st.droppedCount == 0 || at.Before(st.droppedFirstAt) {
		st.droppedFirstAt = at
	}
	if st.droppedCount == 0 || at.After(st.droppedLastAt) {
		st.droppedLastAt = at
	}
	st.droppedCount++
	st.droppedReason = reason
}

func (st *notificationState) resetDropped() {
	st.droppedCount = 0
	st.droppedReason = enterprisev1.NotificationEvent_EventsDroppedData_REASON_UNSET
	st.droppedFirstAt = time.Time{}
	st.droppedLastAt = time.Time{}
}

func countDeliveriesByState(ctx context.Context, q dbQuerier,
	notificationUID string) (map[enterprisev1.NotificationDelivery_State]uint64, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT state, count(*) FROM delivery WHERE notification_uid = ? AND NOT is_test GROUP BY state`, notificationUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ret := make(map[enterprisev1.NotificationDelivery_State]uint64)
	for rows.Next() {
		var state uint8
		var count uint64
		if err := rows.Scan(&state, &count); err != nil {
			return nil, err
		}
		ret[enterprisev1.NotificationDelivery_State(state)] = count
	}

	return ret, rows.Err()
}

func expirePendingDeliveries(ctx context.Context, q dbQuerier, notificationUID string, before, now time.Time) (int64, error) {
	res, err := q.ExecContext(ctx,
		`UPDATE delivery SET state = ?, next_attempt_at = NULL, updated_at = ?
WHERE notification_uid = ? AND state = ? AND created_at < ?`,
		uint8(enterprisev1.NotificationDelivery_CANCELLED), now.UTC(), notificationUID,
		uint8(enterprisev1.NotificationDelivery_PENDING), before.UTC())
	if err != nil {
		return 0, err
	}

	return res.RowsAffected()
}

func cancelOrphanDeliveries(ctx context.Context, q dbQuerier, uids []string, now time.Time) (int64, error) {
	query := `UPDATE delivery SET state = ?, next_attempt_at = NULL, updated_at = ? WHERE state = ?`
	args := []any{uint8(enterprisev1.NotificationDelivery_CANCELLED), now.UTC(),
		uint8(enterprisev1.NotificationDelivery_PENDING)}

	if len(uids) > 0 {
		query += ` AND notification_uid NOT IN (` + getPlaceholders(len(uids)) + `)`
		for _, uid := range uids {
			args = append(args, uid)
		}
	}

	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}

	return res.RowsAffected()
}

func deleteOldDeliveries(ctx context.Context, q dbQuerier, before time.Time) error {
	pending := uint8(enterprisev1.NotificationDelivery_PENDING)

	if _, err := q.ExecContext(ctx,
		`DELETE FROM attempt WHERE delivery_id IN (SELECT id FROM delivery WHERE created_at < ? AND state != ?)`,
		before.UTC(), pending); err != nil {
		return err
	}

	_, err := q.ExecContext(ctx, `DELETE FROM delivery WHERE created_at < ? AND state != ?`, before.UTC(), pending)
	return err
}

func deleteOrphanNotificationStates(ctx context.Context, q dbQuerier, uids []string) error {
	query := `DELETE FROM notification_state`
	var args []any

	if len(uids) > 0 {
		query += ` WHERE uid NOT IN (` + getPlaceholders(len(uids)) + `)`
		for _, uid := range uids {
			args = append(args, uid)
		}
	}

	_, err := q.ExecContext(ctx, query, args...)
	return err
}
