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

	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
)

const schemaVersion = "2"

const refColumns = `user_uid VARCHAR, user_name VARCHAR,
	session_uid VARCHAR, session_name VARCHAR,
	device_uid VARCHAR, device_name VARCHAR,
	service_uid VARCHAR, service_name VARCHAR,
	source_ip VARCHAR`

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
	expr_through UINTEGER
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
	`CREATE TABLE IF NOT EXISTS dim_user (uid VARCHAR NOT NULL, name VARCHAR, type UTINYINT, groups VARCHAR[])`,
	`CREATE TABLE IF NOT EXISTS rule_state (
	uid VARCHAR PRIMARY KEY,
	revision VARCHAR,
	active_from TIMESTAMP,
	evaluated_through TIMESTAMP,
	scanned_through TIMESTAMP,
	last_run_at TIMESTAMP,
	last_run_duration_ms UINTEGER,
	last_error VARCHAR
)`,
	`CREATE TABLE IF NOT EXISTS detection (
	uid VARCHAR PRIMARY KEY,
	name VARCHAR NOT NULL,
	resource_version VARCHAR NOT NULL,
	last_resource_version VARCHAR,
	created_at TIMESTAMP NOT NULL,
	updated_at TIMESTAMP,
	actor_ref VARCHAR,
	actor_operation VARCHAR,
	rule_uid VARCHAR NOT NULL,
	rule_name VARCHAR NOT NULL,
	rule_version VARCHAR,
	revision VARCHAR NOT NULL,
	group_key VARCHAR NOT NULL,
	severity UTINYINT NOT NULL,
	mitre_techniques VARCHAR[],
	` + refColumns + `,
	first_event_at TIMESTAMP NOT NULL,
	last_event_at TIMESTAMP NOT NULL,
	first_match_at TIMESTAMP NOT NULL,
	last_match_at TIMESTAMP NOT NULL,
	is_partial BOOLEAN NOT NULL,
	risk_kind UTINYINT,
	risk_uid VARCHAR,
	risk_name VARCHAR,
	risk_expires_at TIMESTAMP,
	review_state UTINYINT NOT NULL,
	review_reason VARCHAR,
	review_user_uid VARCHAR,
	review_user_name VARCHAR,
	review_updated_at TIMESTAMP,
	body BLOB NOT NULL,
	events BLOB,
	event_count UTINYINT NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS detection_feed (
	seq UBIGINT PRIMARY KEY,
	created_at TIMESTAMP NOT NULL,
	event BLOB NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS entity_risk (
	kind UTINYINT NOT NULL,
	uid VARCHAR NOT NULL,
	name VARCHAR,
	user_uid VARCHAR, user_name VARCHAR,
	level UTINYINT NOT NULL,
	computed_level UTINYINT NOT NULL,
	expires_at TIMESTAMP NOT NULL,
	updated_at TIMESTAMP NOT NULL,
	PRIMARY KEY (kind, uid)
)`,
	`CREATE TABLE IF NOT EXISTS risk_override (
	kind UTINYINT NOT NULL,
	uid VARCHAR NOT NULL,
	name VARCHAR,
	user_uid VARCHAR, user_name VARCHAR,
	level UTINYINT NOT NULL,
	reason VARCHAR NOT NULL,
	actor_uid VARCHAR, actor_name VARCHAR,
	created_at TIMESTAMP NOT NULL,
	expires_at TIMESTAMP NOT NULL,
	PRIMARY KEY (kind, uid)
)`,
	`CREATE TABLE IF NOT EXISTS response_episode (
	policy_uid VARCHAR NOT NULL,
	policy_revision VARCHAR NOT NULL,
	entity_key VARCHAR NOT NULL,
	prefix VARCHAR NOT NULL,
	user_uid VARCHAR, user_name VARCHAR,
	session_uid VARCHAR, session_name VARCHAR,
	action_state UTINYINT NOT NULL,
	action_count UINTEGER NOT NULL,
	started_at TIMESTAMP NOT NULL,
	ended_at TIMESTAMP,
	is_done BOOLEAN NOT NULL
)`,
	`ALTER TABLE detection ADD COLUMN IF NOT EXISTS risk_duration_ms UBIGINT`,
	`ALTER TABLE response_episode ADD COLUMN IF NOT EXISTS effect_mask UTINYINT`,
	`ALTER TABLE detection ADD COLUMN IF NOT EXISTS is_retracted BOOLEAN DEFAULT false`,
	`ALTER TABLE risk_override ADD COLUMN IF NOT EXISTS resource_version VARCHAR DEFAULT '0'`,
	`ALTER TABLE detection ADD COLUMN IF NOT EXISTS mitre_techniques VARCHAR[]`,
	`ALTER TABLE detection DROP COLUMN IF EXISTS category`,
	`ALTER TABLE event DROP COLUMN IF EXISTS action`,
	`ALTER TABLE event DROP COLUMN IF EXISTS target`,
	`ALTER TABLE event ADD COLUMN IF NOT EXISTS seq UBIGINT`,
	`ALTER TABLE event ADD COLUMN IF NOT EXISTS expr_through UINTEGER`,
	`ALTER TABLE rule_state ADD COLUMN IF NOT EXISTS match_id UINTEGER`,
	`ALTER TABLE rule_state ADD COLUMN IF NOT EXISTS match_from TIMESTAMP`,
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
}

var schemaTables = []string{
	"event", "source_state", "coverage_gap", "session_location", "dim_user", "rule_state", "detection",
	"detection_feed", "entity_risk", "risk_override", "response_episode", "match_expr", "event_match",
}

var legacyTables = []string{"detection_state", "match", "signal"}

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
	case "", "1":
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

	if err := tx.Commit(); err != nil {
		return err
	}
	s.feedEpoch = feedEpoch

	return s.loadExprs(ctx)
}

func resetDB(ctx context.Context, tx *sql.Tx) error {
	for _, table := range slices.Concat(schemaTables, legacyTables) {
		if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+table); err != nil {
			return err
		}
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
