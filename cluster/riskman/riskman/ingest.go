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
	"database/sql/driver"
	"errors"
	"strings"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"go.uber.org/zap"
)

const (
	ingestInterval    = 2 * time.Second
	maxReadsPerSource = 20
	readTimeout       = 30 * time.Second
)

type source struct {
	kind  riskv1.Event_Kind
	table criskv1.ReadLogsRequest_Table
}

var sources = []source{
	{kind: riskv1.Event_AUTHENTICATION, table: criskv1.ReadLogsRequest_AUTHENTICATION},
	{kind: riskv1.Event_ACCESS, table: criskv1.ReadLogsRequest_ACCESS},
	{kind: riskv1.Event_AUDIT, table: criskv1.ReadLogsRequest_AUDIT},
}

type sourceState struct {
	kind          riskv1.Event_Kind
	exists        bool
	epoch         string
	cursor        uint64
	deletedSeen   uint64
	deletedAtSeen time.Time
	headSeq       uint64
	watermark     time.Time
	maxTs         time.Time
	lastReadAt    time.Time
	eventCount    uint64
	lateCount     uint64
}

type coverageGap struct {
	kind   riskv1.Event_Kind
	reason riskv1.GetStatusResponse_Source_Gap_Reason
	from   time.Time
	to     time.Time
}

type sweep struct {
	head uint64
	at   time.Time
}

func (s *Server) runIngest(ctx context.Context) {
	runLoop(ctx, ingestInterval, s.doIngest)
}

func (s *Server) doIngest(ctx context.Context) {
	for _, src := range sources {
		for range maxReadsPerSource {
			caughtUp, err := s.ingestSource(ctx, src, time.Now().UTC())
			s.setSourceError(src.kind, err)
			if err != nil {
				zap.L().Warn("Could not ingest logs", zap.String("kind", src.kind.String()), zap.Error(err))
				break
			}
			if caughtUp {
				break
			}
		}
	}
}

func (s *Server) setSourceError(kind riskv1.Event_Kind, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err == nil {
		delete(s.sourceErrors, kind)
	} else {
		s.sourceErrors[kind] = err.Error()
	}
}

func (s *Server) getSourceError(kind riskv1.Event_Kind) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.sourceErrors[kind]
}

func (s *Server) ingestSource(ctx context.Context, src source, now time.Time) (bool, error) {
	state, err := s.getSourceState(ctx, s.db, src.kind)
	if err != nil {
		return false, err
	}
	s.setWatermark(src.kind, state.watermark)

	readCtx, cancel := context.WithTimeout(ctx, readTimeout)
	resp, err := s.tailC.ReadLogs(readCtx, &criskv1.ReadLogsRequest{
		Table:    src.table,
		AfterSeq: state.cursor,
		Limit:    s.tailLimit,
	})
	cancel()
	if err != nil {
		return false, err
	}

	var gaps []*coverageGap

	var deletedAt time.Time
	if resp.MaxDeletedAt != nil {
		deletedAt = resp.MaxDeletedAt.AsTime()
	}

	switch {
	case !state.exists:
		state.exists = true
		state.epoch = resp.Epoch
	case state.epoch != resp.Epoch || state.cursor > max(resp.HeadSeq, resp.MaxDeletedSeq):
		gaps = append(gaps, &coverageGap{
			kind:   src.kind,
			reason: riskv1.GetStatusResponse_Source_Gap_RESET,
			from:   state.maxTs,
			to:     now,
		})
		state.epoch = resp.Epoch
		state.cursor = 0
		state.deletedSeen = resp.MaxDeletedSeq
		state.deletedAtSeen = deletedAt
		delete(s.sweeps, src.kind)
		return false, s.commitIngest(ctx, state, nil, gaps, time.Time{})
	}

	if resp.MaxDeletedSeq > state.cursor &&
		(resp.MaxDeletedSeq > state.deletedSeen || deletedAt.After(state.deletedAtSeen)) {
		from, to := state.maxTs, deletedAt
		if to.IsZero() {
			to = now
		}
		if from.After(to) {
			from = to
		}
		gaps = append(gaps, &coverageGap{
			kind:   src.kind,
			reason: riskv1.GetStatusResponse_Source_Gap_RETENTION,
			from:   from,
			to:     to,
		})
		state.deletedSeen = max(state.deletedSeen, resp.MaxDeletedSeq)
		if deletedAt.After(state.deletedAtSeen) {
			state.deletedAtSeen = deletedAt
		}
	}

	var records []*eventRecord
	var batchMaxTs time.Time
	for _, item := range resp.Items {
		record := getEventRecord(item)
		if record == nil {
			continue
		}

		if ts := record.ev.CreatedAt.AsTime(); ts.After(batchMaxTs) {
			batchMaxTs = ts
		}

		records = append(records, record)
	}

	lateBefore := state.watermark

	sw, ok := s.sweeps[src.kind]
	if !ok {
		sw = &sweep{
			head: resp.HeadSeq,
			at:   now,
		}
	}

	swept := resp.NextSeq >= sw.head || (resp.HeadSeq < sw.head && resp.NextSeq >= resp.HeadSeq)
	if watermark := sw.at.Add(-s.lateness); swept && watermark.After(state.watermark) {
		state.watermark = watermark
	}
	if batchMaxTs.After(state.maxTs) {
		state.maxTs = batchMaxTs
	}

	if resp.NextSeq > state.cursor {
		state.cursor = resp.NextSeq
	}
	state.headSeq = resp.HeadSeq
	state.lastReadAt = now

	if err := s.commitIngest(ctx, state, records, gaps, lateBefore); err != nil {
		return false, err
	}

	if swept {
		delete(s.sweeps, src.kind)
	} else {
		s.sweeps[src.kind] = sw
	}

	return resp.NextSeq >= resp.HeadSeq, nil
}

func (s *Server) commitIngest(ctx context.Context, state *sourceState,
	records []*eventRecord, gaps []*coverageGap, lateBefore time.Time) error {
	s.exprMu.Lock()
	defer s.exprMu.Unlock()

	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	records, err = s.filterNewRecords(ctx, tx, records)
	if err != nil {
		return err
	}

	if err := s.setSessionLocations(ctx, tx, records); err != nil {
		return err
	}

	if err := s.setConnectionSizes(ctx, tx, records); err != nil {
		return err
	}

	if err := s.insertEvents(ctx, conn, records, s.lastExprID, s.getIngestedAtLocked()); err != nil {
		return err
	}

	if err := s.insertMatchHits(ctx, conn, s.evalMatches(ctx, records, s.getActiveExprsLocked())); err != nil {
		return err
	}

	state.eventCount += uint64(len(records))
	for _, record := range records {
		if record.ev.CreatedAt.AsTime().Before(lateBefore) {
			state.lateCount++
		}
	}

	if err := s.saveSourceState(ctx, tx, state); err != nil {
		return err
	}

	for _, gap := range gaps {
		zap.L().Warn("Detected a coverage gap",
			zap.String("kind", gap.kind.String()), zap.String("reason", gap.reason.String()))

		if _, err := tx.ExecContext(ctx,
			`INSERT INTO coverage_gap (kind, reason, from_ts, to_ts, detected_at) VALUES (?, ?, ?, ?, ?)`,
			int32(gap.kind), int32(gap.reason), nullTime(gap.from), nullTime(gap.to), time.Now().UTC()); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	s.setWatermark(state.kind, state.watermark)
	addGaps(ctx, gaps)

	return nil
}

func (s *Server) filterNewRecords(ctx context.Context, tx *sql.Tx, records []*eventRecord) ([]*eventRecord, error) {
	if len(records) == 0 {
		return nil, nil
	}

	minTs := records[0].ev.CreatedAt.AsTime()
	maxTs := minTs
	args := make([]any, 2, len(records)+2)
	for _, record := range records {
		ts := record.ev.CreatedAt.AsTime()
		if ts.Before(minTs) {
			minTs = ts
		}
		if ts.After(maxTs) {
			maxTs = ts
		}
		args = append(args, record.ev.Id)
	}
	args[0], args[1] = minTs, maxTs

	rows, err := tx.QueryContext(ctx,
		`SELECT id FROM event WHERE ts >= ? AND ts <= ? AND id IN (`+placeholders(len(records))+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		seen[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var ret []*eventRecord
	for _, record := range records {
		if seen[record.ev.Id] {
			continue
		}
		seen[record.ev.Id] = true
		ret = append(ret, record)
	}

	return ret, nil
}

func (s *Server) setSessionLocations(ctx context.Context, tx *sql.Tx, records []*eventRecord) error {
	var sessionUIDs []any
	for _, record := range records {
		ev := record.ev
		switch {
		case ev.Kind == riskv1.Event_AUTHENTICATION && ev.Outcome == riskv1.Event_SUCCESS &&
			ev.GetSessionRef().GetUid() != "" && ev.Country != "":
			if _, err := tx.ExecContext(ctx, `
INSERT INTO session_location (session_uid, source_ip, country, asn, updated_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (session_uid) DO UPDATE SET source_ip = excluded.source_ip, country = excluded.country,
	asn = excluded.asn, updated_at = excluded.updated_at
WHERE excluded.updated_at >= session_location.updated_at`,
				ev.SessionRef.Uid, nullStr(ev.SourceIP), ev.Country, nullInt(ev.Asn), ev.CreatedAt.AsTime()); err != nil {
				return err
			}
		case ev.Kind == riskv1.Event_ACCESS && ev.Country == "" && ev.SourceIP != "" && ev.GetSessionRef().GetUid() != "":
			sessionUIDs = append(sessionUIDs, ev.SessionRef.Uid)
		}
	}

	if len(sessionUIDs) == 0 {
		return nil
	}

	rows, err := tx.QueryContext(ctx,
		`SELECT session_uid, source_ip, country, asn, updated_at FROM session_location WHERE session_uid IN (`+
			placeholders(len(sessionUIDs))+`)`,
		sessionUIDs...)
	if err != nil {
		return err
	}
	defer rows.Close()

	type location struct {
		sourceIP  string
		country   string
		asn       int64
		updatedAt time.Time
	}

	locations := make(map[string]location)
	for rows.Next() {
		var uid string
		var sourceIP, country sql.NullString
		var asn sql.NullInt64
		var updatedAt time.Time
		if err := rows.Scan(&uid, &sourceIP, &country, &asn, &updatedAt); err != nil {
			return err
		}
		locations[uid] = location{
			sourceIP:  sourceIP.String,
			country:   country.String,
			asn:       asn.Int64,
			updatedAt: updatedAt,
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, record := range records {
		ev := record.ev
		if ev.Kind != riskv1.Event_ACCESS || ev.Country != "" {
			continue
		}
		loc, ok := locations[ev.GetSessionRef().GetUid()]
		if ok && loc.sourceIP == ev.SourceIP && !loc.updatedAt.After(ev.CreatedAt.AsTime()) {
			ev.Country = loc.country
			ev.Asn = loc.asn
		}
	}

	return nil
}

func (s *Server) setConnectionSizes(ctx context.Context, tx *sql.Tx, records []*eventRecord) error {
	type size struct {
		sent      uint64
		received  uint64
		updatedAt time.Time
	}

	sizes := make(map[string]*size)
	var ids []string
	for _, record := range records {
		if id := record.connectionID; id != "" && sizes[id] == nil {
			sizes[id] = &size{}
			ids = append(ids, id)
		}
	}

	if len(ids) == 0 {
		return nil
	}

	if err := queryRows(ctx, tx, `SELECT connection_id, sent_bytes, received_bytes, updated_at FROM connection_size
WHERE connection_id IN (SELECT unnest(?))`, []any{ids}, func(row rowScanner) error {
		var id string
		item := &size{}
		if err := row.Scan(&id, &item.sent, &item.received, &item.updatedAt); err != nil {
			return err
		}
		sizes[id] = item
		return nil
	}); err != nil {
		return err
	}

	for _, record := range records {
		cur := sizes[record.connectionID]
		if cur == nil {
			continue
		}

		ev := record.ev
		sent, received := max(cur.sent, ev.SentBytes), max(cur.received, ev.ReceivedBytes)
		ev.SentBytes, ev.ReceivedBytes = sent-cur.sent, received-cur.received
		cur.sent, cur.received = sent, received
		if t := ev.CreatedAt.AsTime(); t.After(cur.updatedAt) {
			cur.updatedAt = t
		}
	}

	var sent, received []uint64
	var updatedAt []time.Time
	for _, id := range ids {
		sent = append(sent, sizes[id].sent)
		received = append(received, sizes[id].received)
		updatedAt = append(updatedAt, sizes[id].updatedAt.UTC())
	}

	_, err := tx.ExecContext(ctx, `
INSERT INTO connection_size (connection_id, sent_bytes, received_bytes, updated_at)
SELECT unnest(?), unnest(?), unnest(?), unnest(?)
ON CONFLICT (connection_id) DO UPDATE SET sent_bytes = excluded.sent_bytes,
	received_bytes = excluded.received_bytes, updated_at = excluded.updated_at`,
		ids, sent, received, updatedAt)

	return err
}

func (s *Server) getIngestedAtLocked() time.Time {
	ret := time.Now().UTC().Truncate(time.Microsecond)
	if !ret.After(s.lastIngestedAt) {
		ret = s.lastIngestedAt.Add(time.Microsecond)
	}
	s.lastIngestedAt = ret

	return ret
}

func (s *Server) insertEvents(ctx context.Context, conn *sql.Conn,
	records []*eventRecord, exprThrough uint32, ingestedAt time.Time) error {
	if len(records) == 0 {
		return nil
	}

	return conn.Raw(func(driverConn any) error {
		appender, err := duckdb.NewAppenderFromConn(driverConn.(driver.Conn), "", "event")
		if err != nil {
			return err
		}

		for _, record := range records {
			ev := record.ev

			var lat, lon, radius any
			if c := record.coordinates; c != nil {
				lat, lon, radius = c.Latitude, c.Longitude, c.AccuracyRadius
			}

			if err := appender.AppendRow(
				ev.Id, uint8(ev.Kind), ev.CreatedAt.AsTime().UTC(), ingestedAt, uint8(ev.Outcome),
				nullStr(ev.Reason), uint8(ev.Mode), nullCode(ev.Code),
				nullStr(ev.GetUserRef().GetUid()), nullStr(ev.GetUserRef().GetName()),
				nullStr(ev.GetSessionRef().GetUid()), nullStr(ev.GetSessionRef().GetName()),
				nullStr(ev.GetDeviceRef().GetUid()), nullStr(ev.GetDeviceRef().GetName()),
				nullStr(ev.GetServiceRef().GetUid()), nullStr(ev.GetServiceRef().GetName()),
				nullStr(ev.GetNamespaceRef().GetUid()), nullStr(ev.GetNamespaceRef().GetName()),
				nullStr(ev.SourceIP), nullStr(getIPKey(ev.SourceIP)), nullStr(ev.Country), nullInt(ev.Asn),
				lat, lon, radius, getFlagsMask(ev.Flags), nullUint(record.seq), exprThrough, uint8(ev.ServiceCriticality),
				nullUint(ev.SentBytes), nullUint(ev.ReceivedBytes), nullUint(ev.Tokens)); err != nil {
				appender.Close()
				return err
			}
		}

		return appender.Close()
	})
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Server) getSourceState(ctx context.Context, q querier, kind riskv1.Event_Kind) (*sourceState, error) {
	ret := &sourceState{
		kind: kind,
	}

	var deletedAtSeen, watermark, maxTs, lastReadAt sql.NullTime

	err := q.QueryRowContext(ctx, `
SELECT epoch, cursor_seq, deleted_seen, deleted_at_seen, head_seq, watermark, max_ts, last_read_at, event_count, late_count
FROM source_state WHERE kind = ?`, int32(kind)).Scan(
		&ret.epoch, &ret.cursor, &ret.deletedSeen, &deletedAtSeen, &ret.headSeq,
		&watermark, &maxTs, &lastReadAt, &ret.eventCount, &ret.lateCount)
	switch {
	case err == nil:
		ret.exists = true
		ret.deletedAtSeen = deletedAtSeen.Time
		ret.watermark = watermark.Time
		ret.maxTs = maxTs.Time
		ret.lastReadAt = lastReadAt.Time
	case errors.Is(err, sql.ErrNoRows):
	default:
		return nil, err
	}

	return ret, nil
}

func (s *Server) saveSourceState(ctx context.Context, tx *sql.Tx, state *sourceState) error {
	_, err := tx.ExecContext(ctx, `
INSERT OR REPLACE INTO source_state
	(kind, epoch, cursor_seq, deleted_seen, deleted_at_seen, head_seq, watermark, max_ts, last_read_at, event_count, late_count)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		int32(state.kind), state.epoch, state.cursor, state.deletedSeen, nullTime(state.deletedAtSeen), state.headSeq,
		nullTime(state.watermark), nullTime(state.maxTs), nullTime(state.lastReadAt),
		state.eventCount, state.lateCount)

	return err
}

func (s *Server) getWatermark(ctx context.Context, q querier, kinds []riskv1.Event_Kind) (time.Time, error) {
	var ret time.Time
	for _, kind := range kinds {
		state, err := s.getSourceState(ctx, q, kind)
		if err != nil {
			return time.Time{}, err
		}
		if !state.exists || state.watermark.IsZero() {
			return time.Time{}, nil
		}
		if ret.IsZero() || state.watermark.Before(ret) {
			ret = state.watermark
		}
	}

	return ret, nil
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}

	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

func nullStr(arg string) any {
	if arg == "" {
		return nil
	}

	return arg
}

func nullInt(arg int64) any {
	if arg == 0 {
		return nil
	}

	return arg
}

func nullCode(arg *int32) any {
	if arg == nil {
		return nil
	}

	return *arg
}

func nullTime(arg time.Time) any {
	if arg.IsZero() {
		return nil
	}

	return arg.UTC()
}
