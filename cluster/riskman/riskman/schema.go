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
	"slices"

	"github.com/octelium/octelium-ee/cluster/common/auditutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
)

const schemaVersion = "9"

var schemaQueries = []string{
	`CREATE TABLE IF NOT EXISTS event (
	id VARCHAR NOT NULL,
	kind UTINYINT NOT NULL,
	ts TIMESTAMP NOT NULL,
	ingested_at TIMESTAMP NOT NULL,
	outcome UTINYINT NOT NULL,
	reason VARCHAR,
	mode UTINYINT,
	code INTEGER,
	user_uid VARCHAR, user_name VARCHAR,
	session_uid VARCHAR, session_name VARCHAR,
	device_uid VARCHAR, device_name VARCHAR,
	service_uid VARCHAR, service_name VARCHAR,
	namespace_uid VARCHAR, namespace_name VARCHAR,
	source_ip VARCHAR,
	ip_key VARCHAR,
	country VARCHAR,
	asn BIGINT,
	lat DOUBLE,
	lon DOUBLE,
	radius DOUBLE,
	flags UINTEGER NOT NULL,
	seq UBIGINT,
	expr_through UINTEGER,
	service_criticality UTINYINT DEFAULT 0,
	sent_bytes UBIGINT,
	received_bytes UBIGINT,
	tokens UBIGINT
)`,
	`CREATE TABLE IF NOT EXISTS source_state (
	kind UTINYINT PRIMARY KEY,
	epoch VARCHAR NOT NULL,
	cursor_seq UBIGINT NOT NULL,
	deleted_seen UBIGINT NOT NULL,
	deleted_at_seen TIMESTAMP,
	head_seq UBIGINT NOT NULL,
	watermark TIMESTAMP,
	max_ts TIMESTAMP,
	last_read_at TIMESTAMP,
	event_count UBIGINT NOT NULL,
	late_count UBIGINT NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS coverage_gap (
	kind UTINYINT NOT NULL,
	reason UTINYINT NOT NULL,
	from_ts TIMESTAMP,
	to_ts TIMESTAMP,
	detected_at TIMESTAMP NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS session_location (
	session_uid VARCHAR PRIMARY KEY,
	source_ip VARCHAR,
	country VARCHAR,
	asn BIGINT,
	updated_at TIMESTAMP NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS connection_size (
	connection_id VARCHAR PRIMARY KEY,
	sent_bytes UBIGINT NOT NULL,
	received_bytes UBIGINT NOT NULL,
	updated_at TIMESTAMP NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS dim_user (
	uid VARCHAR NOT NULL,
	name VARCHAR,
	type UTINYINT,
	groups VARCHAR[],
	display_name VARCHAR,
	pic_url VARCHAR
)`,
	`CREATE TABLE IF NOT EXISTS rule_state (
	uid VARCHAR PRIMARY KEY,
	revision VARCHAR,
	active_from TIMESTAMP,
	evaluated_through TIMESTAMP,
	scanned_through TIMESTAMP,
	last_run_at TIMESTAMP,
	last_run_duration_ms UINTEGER,
	last_error VARCHAR,
	match_id UINTEGER,
	match_from TIMESTAMP,
	dropped_count UBIGINT NOT NULL DEFAULT 0,
	last_dropped_at TIMESTAMP
)`,
	`CREATE TABLE IF NOT EXISTS detection (
	uid VARCHAR PRIMARY KEY,
	name VARCHAR NOT NULL UNIQUE,
	resource_version VARCHAR NOT NULL,
	last_resource_version VARCHAR,
	actor_ref VARCHAR,
	actor_operation VARCHAR,
	created_at TIMESTAMP NOT NULL,
	updated_at TIMESTAMP,
	origin UTINYINT NOT NULL CHECK (origin IN (1, 2)),
	mode UTINYINT NOT NULL CHECK (mode IN (1, 2, 3)),
	rule_uid VARCHAR,
	rule_name VARCHAR,
	rule_version VARCHAR,
	revision VARCHAR,
	group_key VARCHAR,
	user_uid VARCHAR, user_name VARCHAR,
	session_uid VARCHAR, session_name VARCHAR,
	service_uid VARCHAR, service_name VARCHAR,
	source_ip VARCHAR,
	severity UTINYINT NOT NULL CHECK (severity BETWEEN 1 AND 4),
	base_score UTINYINT NOT NULL CHECK (base_score BETWEEN 1 AND 100),
	confidence UTINYINT CHECK (confidence BETWEEN 1 AND 100),
	entity_kind UTINYINT CHECK (entity_kind IN (1, 2)),
	mitre_techniques VARCHAR[],
	anchor_at TIMESTAMP NOT NULL,
	first_match_at TIMESTAMP NOT NULL,
	last_match_at TIMESTAMP NOT NULL,
	match_count UINTEGER NOT NULL CHECK (match_count > 0),
	active_at TIMESTAMP,
	expires_at TIMESTAMP NOT NULL,
	decay_interval_us UBIGINT CHECK (decay_interval_us > 0),
	merge_expires_at TIMESTAMP NOT NULL,
	is_retracted BOOLEAN NOT NULL,
	retired_reason UTINYINT CHECK (retired_reason IN (1, 2, 3)),
	retired_at TIMESTAMP,
	triage_status UTINYINT NOT NULL CHECK (triage_status IN (1, 2, 3)),
	triage_verdict UTINYINT CHECK (triage_verdict IN (1, 2, 3, 4)),
	triage_assignee_uid VARCHAR, triage_assignee_name VARCHAR,
	triage_reason VARCHAR,
	triage_user_uid VARCHAR, triage_user_name VARCHAR,
	triage_updated_at TIMESTAMP,
	triaged_at TIMESTAMP,
	closed_at TIMESTAMP,
	responded_match_at TIMESTAMP,
	responses BLOB,
	actions BLOB,
	body BLOB NOT NULL,
	first_events BLOB,
	events BLOB,
	CHECK ((retired_reason IS NULL) = (retired_at IS NULL)),
	CHECK (origin = 2 OR (rule_uid IS NOT NULL AND revision IS NOT NULL AND group_key IS NOT NULL)),
	CHECK (origin = 1 OR (rule_uid IS NULL AND entity_kind IS NOT NULL AND mode = 1)),
	CHECK (mode <> 3 OR entity_kind IS NULL),
	CHECK (first_match_at <= last_match_at),
	CHECK (expires_at > last_match_at),
	CHECK (entity_kind IS NULL OR (entity_kind = 1 AND user_uid IS NOT NULL) OR
		(entity_kind = 2 AND session_uid IS NOT NULL))
)`,
	`CREATE TABLE IF NOT EXISTS detection_feed (
	seq UBIGINT PRIMARY KEY,
	created_at TIMESTAMP NOT NULL,
	event BLOB NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS detection_activity (
	uid VARCHAR PRIMARY KEY,
	detection_uid VARCHAR NOT NULL,
	created_at TIMESTAMP NOT NULL,
	type UTINYINT NOT NULL CHECK (type IN (1, 2)),
	user_uid VARCHAR NOT NULL, user_name VARCHAR NOT NULL,
	old_status UTINYINT CHECK (old_status IN (1, 2, 3)),
	old_verdict UTINYINT CHECK (old_verdict IN (1, 2, 3, 4)),
	old_assignee_uid VARCHAR, old_assignee_name VARCHAR,
	new_status UTINYINT CHECK (new_status IN (1, 2, 3)),
	new_verdict UTINYINT CHECK (new_verdict IN (1, 2, 3, 4)),
	new_assignee_uid VARCHAR, new_assignee_name VARCHAR,
	text VARCHAR,
	CHECK ((type = 1) = (new_status IS NOT NULL)),
	CHECK (type = 1 OR (old_status IS NULL AND text IS NOT NULL))
)`,
	auditutils.PendingAuditLogTable,
	`CREATE TABLE IF NOT EXISTS match_expr (
	id UINTEGER PRIMARY KEY,
	expression VARCHAR NOT NULL,
	used_at TIMESTAMP NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS event_match (
	id VARCHAR NOT NULL,
	ts TIMESTAMP NOT NULL,
	expr UINTEGER NOT NULL
)`,
	`CREATE OR REPLACE MACRO detection_confirmed(triage_status, triage_verdict) AS
	triage_status <> 3 AND COALESCE(triage_verdict = 1, false)`,
	`CREATE OR REPLACE MACRO detection_state(is_retracted, triage_status, triage_verdict, retired_reason, expires_at, now) AS
	CASE
		WHEN detection_confirmed(triage_status, triage_verdict) THEN 1
		WHEN is_retracted THEN 4
		WHEN triage_status = 3 THEN 3
		WHEN retired_reason IS NOT NULL THEN 5
		WHEN now >= expires_at THEN 2
		ELSE 1
	END`,
	`CREATE OR REPLACE MACRO detection_expires_at(triage_status, triage_verdict, expires_at) AS
	CASE WHEN detection_confirmed(triage_status, triage_verdict) THEN TIMESTAMP 'infinity' ELSE expires_at END`,
	`CREATE OR REPLACE MACRO detection_decay_interval(triage_status, triage_verdict, decay_interval_us) AS
	CASE WHEN detection_confirmed(triage_status, triage_verdict) THEN NULL ELSE decay_interval_us END`,
	`CREATE OR REPLACE MACRO decay_steps(last_match_at, decay_interval_us, now) AS
	CASE WHEN decay_interval_us IS NULL THEN 0
	ELSE greatest(0, epoch_us(now) - epoch_us(last_match_at)) // CAST(decay_interval_us AS BIGINT) END`,
	`CREATE OR REPLACE MACRO detection_score(base_score, last_match_at, decay_interval_us, now) AS
	greatest(1, CAST(base_score AS BIGINT) - 25 * decay_steps(last_match_at, decay_interval_us, now))`,
	`CREATE OR REPLACE MACRO detection_score_expires_at(base_score, last_match_at, decay_interval_us, expires_at, now) AS
	CASE
		WHEN decay_interval_us IS NULL OR detection_score(base_score, last_match_at, decay_interval_us, now) <= 1
		THEN expires_at
		ELSE least(expires_at, make_timestamp(CAST(epoch_us(last_match_at) +
			CAST(decay_interval_us AS BIGINT) * (decay_steps(last_match_at, decay_interval_us, now) + 1) AS BIGINT)))
	END`,
}

var schemaTables = []string{
	"event", "source_state", "coverage_gap", "session_location", "connection_size", "dim_user", "rule_state",
	"detection", "detection_feed", "detection_activity", "pending_audit_log", "match_expr", "event_match",
}

var legacyTables = []string{"detection_state", "match", "signal", "entity_risk", "risk_override", "response_episode"}

func (s *Server) initDB(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS schema_meta (key VARCHAR PRIMARY KEY, value VARCHAR NOT NULL)`); err != nil {
		return err
	}

	version, err := getSchemaMeta(ctx, tx, "version")
	if err != nil {
		return err
	}

	switch version {
	case schemaVersion:
	case "":
		hasTables, err := hasSchemaTables(ctx, tx)
		if err != nil {
			return err
		}
		if hasTables {
			return errors.Errorf("The RiskMan database has tables but no schema version")
		}
		if err := resetDB(ctx, tx); err != nil {
			return err
		}
	case "1", "2", "3", "4", "5", "6", "7", "8":
		if err := resetDB(ctx, tx); err != nil {
			return err
		}
	default:
		return errors.Errorf("Unsupported RiskMan database schema version: %s", version)
	}

	for _, query := range schemaQueries {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}

	feedEpoch, err := getSchemaMeta(ctx, tx, "feed_epoch")
	if err != nil {
		return err
	}

	var lastIngestedAt sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT MAX(ingested_at) FROM event`).Scan(&lastIngestedAt); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	s.feedEpoch = feedEpoch

	s.exprMu.Lock()
	s.lastIngestedAt = lastIngestedAt.Time
	s.exprMu.Unlock()

	return s.loadExprs(ctx)
}

func hasSchemaTables(ctx context.Context, tx *sql.Tx) (bool, error) {
	var ret bool
	err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) > 0 FROM duckdb_tables() WHERE schema_name = 'main' AND list_contains(?, table_name)`,
		slices.Concat(schemaTables, legacyTables)).Scan(&ret)

	return ret, err
}

func resetDB(ctx context.Context, tx *sql.Tx) error {
	for _, table := range slices.Concat(schemaTables, legacyTables) {
		if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+table); err != nil {
			return err
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM schema_meta WHERE key = ?`, metaEventsTrimmedBefore); err != nil {
		return err
	}

	for key, value := range map[string]string{
		"version":    schemaVersion,
		"feed_epoch": utilrand.GetRandomStringCanonical(8),
	} {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
			key, value); err != nil {
			return err
		}
	}

	return nil
}

func getSchemaMeta(ctx context.Context, q querier, key string) (string, error) {
	var ret string
	err := q.QueryRowContext(ctx, `SELECT value FROM schema_meta WHERE key = ?`, key).Scan(&ret)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	return ret, err
}
