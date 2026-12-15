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

	"github.com/pkg/errors"
)

const schemaVersion = "1"

var schemaQueries = []string{
	`CREATE TABLE IF NOT EXISTS source_cursor (
	stream VARCHAR PRIMARY KEY,
	last_id VARCHAR NOT NULL,
	updated_at TIMESTAMP NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS delivery (
	id VARCHAR PRIMARY KEY,
	notification_uid VARCHAR NOT NULL,
	event_id VARCHAR NOT NULL,
	event_type VARCHAR NOT NULL,
	event_subject VARCHAR NOT NULL,
	event_time TIMESTAMP NOT NULL,
	is_test BOOLEAN NOT NULL,
	state UTINYINT NOT NULL,
	payload BLOB NOT NULL,
	attempt_count UINTEGER NOT NULL,
	next_attempt_at TIMESTAMP,
	created_at TIMESTAMP NOT NULL,
	updated_at TIMESTAMP NOT NULL,
	UNIQUE (notification_uid, event_id)
)`,
	`CREATE TABLE IF NOT EXISTS attempt (
	delivery_id VARCHAR NOT NULL,
	attempt UINTEGER NOT NULL,
	started_at TIMESTAMP NOT NULL,
	duration_ms UINTEGER NOT NULL,
	status_code USMALLINT NOT NULL,
	error VARCHAR,
	response_body VARCHAR
)`,
	`CREATE TABLE IF NOT EXISTS notification_state (
	uid VARCHAR PRIMARY KEY,
	consecutive_failures UINTEGER NOT NULL,
	failing_since TIMESTAMP,
	dropped_count UBIGINT NOT NULL,
	dropped_reason UTINYINT NOT NULL,
	dropped_first_at TIMESTAMP,
	dropped_last_at TIMESTAMP,
	total_dropped UBIGINT NOT NULL,
	last_success_at TIMESTAMP,
	last_failure_at TIMESTAMP,
	last_error VARCHAR
)`,
}

var schemaTables = []string{
	"source_cursor", "delivery", "attempt", "notification_state",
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
		return errors.Errorf("Unsupported NotificationMan database schema version: %s", version)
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
