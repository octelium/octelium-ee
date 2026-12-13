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

	"github.com/pkg/errors"
)

const schemaVersion = "1"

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
	action VARCHAR,
	target VARCHAR,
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
	flags UINTEGER NOT NULL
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
	`CREATE TABLE IF NOT EXISTS detection_state (
	uid VARCHAR PRIMARY KEY,
	revision VARCHAR,
	active_from TIMESTAMP,
	evaluated_through TIMESTAMP,
	scanned_through TIMESTAMP,
	last_run_at TIMESTAMP,
	last_run_duration_ms UINTEGER,
	last_error VARCHAR,
	consecutive_failures UINTEGER NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS match (
	detection_uid VARCHAR NOT NULL,
	revision VARCHAR NOT NULL,
	occurrence VARCHAR NOT NULL,
	group_key VARCHAR NOT NULL,
	trigger_at TIMESTAMP NOT NULL,
	first_at TIMESTAMP NOT NULL,
	last_at TIMESTAMP NOT NULL,
	signal_uid VARCHAR NOT NULL,
	` + refColumns + `,
	measures VARCHAR,
	labels VARCHAR,
	evidence VARCHAR[],
	is_partial BOOLEAN NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS signal (
	uid VARCHAR PRIMARY KEY,
	name VARCHAR NOT NULL,
	detection_uid VARCHAR NOT NULL,
	detection_name VARCHAR NOT NULL,
	revision VARCHAR NOT NULL,
	group_key VARCHAR NOT NULL,
	severity UTINYINT NOT NULL,
	category UTINYINT NOT NULL,
	` + refColumns + `,
	first_at TIMESTAMP NOT NULL,
	last_at TIMESTAMP NOT NULL,
	match_count UINTEGER NOT NULL,
	measures VARCHAR,
	labels VARCHAR,
	evidence VARCHAR[],
	state UTINYINT NOT NULL,
	coverage UTINYINT NOT NULL,
	created_at TIMESTAMP NOT NULL,
	updated_at TIMESTAMP NOT NULL
)`,
	`ALTER TABLE signal ADD COLUMN IF NOT EXISTS dismissed_at TIMESTAMP`,
	`ALTER TABLE signal ADD COLUMN IF NOT EXISTS dismiss_reason VARCHAR`,
	`ALTER TABLE signal ADD COLUMN IF NOT EXISTS case_uid VARCHAR`,
	`ALTER TABLE signal ADD COLUMN IF NOT EXISTS case_name VARCHAR`,
	`ALTER TABLE signal ADD COLUMN IF NOT EXISTS case_dismissed BOOLEAN`,
	`ALTER TABLE signal ADD COLUMN IF NOT EXISTS case_resolved BOOLEAN`,
	`CREATE TABLE IF NOT EXISTS risk_override (
	kind VARCHAR NOT NULL,
	uid VARCHAR NOT NULL,
	name VARCHAR NOT NULL,
	user_uid VARCHAR, user_name VARCHAR,
	level UTINYINT NOT NULL,
	reason VARCHAR NOT NULL,
	created_at TIMESTAMP NOT NULL,
	expires_at TIMESTAMP NOT NULL,
	PRIMARY KEY (kind, uid)
)`,
	`CREATE TABLE IF NOT EXISTS response_episode (
	policy_uid VARCHAR NOT NULL,
	entity_key VARCHAR NOT NULL,
	prefix VARCHAR NOT NULL,
	user_uid VARCHAR, user_name VARCHAR,
	session_uid VARCHAR, session_name VARCHAR,
	action_state UTINYINT NOT NULL,
	started_at TIMESTAMP NOT NULL,
	ended_at TIMESTAMP,
	is_done BOOLEAN NOT NULL
)`,
	`ALTER TABLE response_episode ADD COLUMN IF NOT EXISTS policy_revision VARCHAR`,
}

var schemaTables = []string{
	"event", "source_state", "coverage_gap", "session_location", "dim_user", "detection_state", "match", "signal",
	"risk_override", "response_episode",
}

func (s *Server) initDB(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS schema_meta (key VARCHAR PRIMARY KEY, value VARCHAR NOT NULL)`); err != nil {
		return err
	}

	var version string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM schema_meta WHERE key = 'version'`).Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		for _, table := range schemaTables {
			if _, err := s.db.ExecContext(ctx, `DROP TABLE IF EXISTS `+table); err != nil {
				return err
			}
		}
	case err != nil:
		return err
	case version != schemaVersion:
		return errors.Errorf("Unsupported RiskMan database schema version: %s", version)
	}

	for _, query := range schemaQueries {
		if _, err := s.db.ExecContext(ctx, query); err != nil {
			return err
		}
	}

	_, err = s.db.ExecContext(ctx,
		`INSERT INTO schema_meta (key, value) VALUES ('version', ?) ON CONFLICT (key) DO NOTHING`, schemaVersion)

	return err
}
