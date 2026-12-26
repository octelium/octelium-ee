// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package rscstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	_ "github.com/duckdb/duckdb-go/v2"
	"github.com/octelium/octelium-ee/cluster/common/auditutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
)

func (s *Server) insertResource(ctx context.Context, rsc umetav1.ResourceObjectI) error {
	return s.updateResource(ctx, rsc, nil)
}

func (s *Server) updateResource(ctx context.Context, rsc, oldRsc umetav1.ResourceObjectI) error {
	auditLogs := s.getAuditLogs(ctx, rsc, oldRsc)

	return s.withTx(ctx, func(tx *sql.Tx) error {
		if err := auditutils.InsertAuditLogs(ctx, tx, auditLogs...); err != nil {
			return err
		}

		if s.isRemovedResource(rsc) {
			return nil
		}

		return s.upsertResourceTx(ctx, tx, rsc)
	})
}

func (s *Server) updateClusterConfig(ctx context.Context, rsc, oldRsc umetav1.ResourceObjectI) error {
	auditLogs := s.getAuditLogs(ctx, rsc, oldRsc)
	if len(auditLogs) == 0 {
		return nil
	}

	return s.withTx(ctx, func(tx *sql.Tx) error {
		return auditutils.InsertAuditLogs(ctx, tx, auditLogs...)
	})
}

func (s *Server) removeResource(ctx context.Context, rsc umetav1.ResourceObjectI) error {
	if rsc == nil || rsc.GetMetadata() == nil || rsc.GetMetadata().GetUid() == "" {
		return nil
	}

	auditLogs := s.getAuditLogs(ctx, rsc, nil)

	return s.withTx(ctx, func(tx *sql.Tx) error {
		if err := auditutils.InsertAuditLogs(ctx, tx, auditLogs...); err != nil {
			return err
		}

		s.removedUIDs.SetDefault(rsc.GetMetadata().GetUid(), struct{}{})

		_, err := tx.ExecContext(ctx, `DELETE FROM resources WHERE uid = ?`, rsc.GetMetadata().GetUid())
		return err
	})
}

func (s *Server) withTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := fn(tx); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *Server) isRemovedResource(rsc umetav1.ResourceObjectI) bool {
	if rsc == nil || rsc.GetMetadata() == nil {
		return false
	}

	_, ok := s.removedUIDs.Get(rsc.GetMetadata().GetUid())
	return ok
}

func (s *Server) getRSCStr(rscJSON []byte) (string, error) {
	rscMap := make(map[string]any)
	if err := json.Unmarshal(rscJSON, &rscMap); err != nil {
		return "", err
	}

	var parts []string

	var add func(any)
	add = func(v any) {
		switch t := v.(type) {
		case nil:
			return
		case string:
			if t != "" {
				parts = append(parts, t)
			}
		case []any:
			for _, x := range t {
				add(x)
			}
		case map[string]any:
			for _, x := range t {
				add(x)
			}
		case bool:
			if t {
				parts = append(parts, "true")
			} else {
				parts = append(parts, "false")
			}
		case float64:
			parts = append(parts, fmt.Sprintf("%v", t))
		default:
			parts = append(parts, fmt.Sprintf("%v", t))
		}
	}

	add(rscMap["metadata"])
	add(rscMap["spec"])
	add(rscMap["status"])

	return strings.ToLower(strings.Join(parts, " ")), nil
}
