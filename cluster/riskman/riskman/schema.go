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
)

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
	country VARCHAR,
	asn BIGINT,
	updated_at TIMESTAMP NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS dim_user (uid VARCHAR NOT NULL, name VARCHAR, type UTINYINT, groups VARCHAR[])`,
	`CREATE TABLE IF NOT EXISTS detection_state (
	uid VARCHAR PRIMARY KEY,
	evaluated_through TIMESTAMP NOT NULL,
	last_run_at TIMESTAMP,
	last_run_duration_ms UINTEGER,
	last_error VARCHAR,
	consecutive_failures UINTEGER NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS match (
	detection_uid VARCHAR NOT NULL,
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
	group_key VARCHAR NOT NULL,
	severity UTINYINT NOT NULL,
	category UTINYINT NOT NULL,
	` + refColumns + `,
	first_at TIMESTAMP NOT NULL,
	last_at TIMESTAMP NOT NULL,
	first_trigger_at TIMESTAMP NOT NULL,
	last_trigger_at TIMESTAMP NOT NULL,
	match_count UINTEGER NOT NULL,
	measures VARCHAR,
	labels VARCHAR,
	evidence VARCHAR[],
	state UTINYINT NOT NULL,
	coverage UTINYINT NOT NULL,
	created_at TIMESTAMP NOT NULL,
	updated_at TIMESTAMP NOT NULL
)`,
}

func (s *Server) initDB(ctx context.Context) error {
	for _, query := range schemaQueries {
		if _, err := s.db.ExecContext(ctx, query); err != nil {
			return err
		}
	}

	return nil
}
