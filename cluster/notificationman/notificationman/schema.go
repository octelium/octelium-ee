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

const schemaVersion = "2"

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
	is_custom BOOLEAN NOT NULL,
	event BLOB,
	error VARCHAR,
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

var schemaV2Queries = []string{
	`ALTER TABLE delivery ADD COLUMN is_custom BOOLEAN DEFAULT false`,
	`ALTER TABLE delivery ADD COLUMN event BLOB`,
	`ALTER TABLE delivery ADD COLUMN error VARCHAR`,
}

var schemaTables = []string{
	"source_cursor", "delivery", "attempt", "notification_state",
}

func (s *Server) initDB(ctx context.Context) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`CREATE TABLE IF NOT EXISTS schema_meta (key VARCHAR PRIMARY KEY, value VARCHAR NOT NULL)`); err != nil {
			return err
		}

		tables, err := countSchemaTables(ctx, tx)
		if err != nil {
			return err
		}

		var version string
		err = tx.QueryRowContext(ctx, `SELECT value FROM schema_meta WHERE key = 'version'`).Scan(&version)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if tables > 0 {
				return errors.Errorf("The NotificationMan database has tables but no schema version")
			}
		case err != nil:
			return err
		case version != "1" && version != schemaVersion:
			return errors.Errorf("Unsupported NotificationMan database schema version: %s", version)
		case tables != len(schemaTables):
			return errors.Errorf("The NotificationMan database schema is incomplete")
		case version == "1":
			for _, query := range schemaV2Queries {
				if _, err := tx.ExecContext(ctx, query); err != nil {
					return err
				}
			}

			_, err := tx.ExecContext(ctx, `UPDATE schema_meta SET value = ? WHERE key = 'version'`, schemaVersion)

			return err
		default:
			return nil
		}

		for _, query := range schemaQueries {
			if _, err := tx.ExecContext(ctx, query); err != nil {
				return err
			}
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO schema_meta (key, value) VALUES ('version', ?)`, schemaVersion)

		return err
	})
}

func countSchemaTables(ctx context.Context, q dbQuerier) (int, error) {
	args := make([]any, 0, len(schemaTables))
	for _, table := range schemaTables {
		args = append(args, table)
	}

	var ret int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM duckdb_tables()
WHERE database_name = current_database() AND schema_name = current_schema() AND table_name IN (`+
		getPlaceholders(len(schemaTables))+`)`, args...).Scan(&ret)

	return ret, err
}
