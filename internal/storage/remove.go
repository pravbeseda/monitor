package storage

import (
	"context"
	"database/sql"
	"fmt"
)

// nodeTables is every table that names a node: what DeleteNode empties of one (ADR 0061).
var nodeTables = []string{
	"nodes", "series", "measurements", "thresholds", "anomaly_exclusions", "seeded",
	"states", "events", "anomalies",
}

// DeleteNode removes a node and everything stored under its name in one transaction, and says
// whether there was such a node, which means nothing beside an error. It asks nothing about the configuration: that only a node
// the file no longer names may go is its caller's to hold (docs/specs/node-removal.md).
func (s *SQLite) DeleteNode(ctx context.Context, node string) (deleted bool, err error) {
	err = s.inTransaction(ctx, "the deletion of "+node, func(tx *sql.Tx) error {
		for _, table := range nodeTables {
			result, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE node = ?`, node)
			if err != nil {
				return fmt.Errorf("delete %s from %s: %w", node, table, err)
			}
			count, err := result.RowsAffected()
			if err != nil {
				return fmt.Errorf("delete %s from %s: %w", node, table, err)
			}
			deleted = deleted || count > 0
		}
		return nil
	})
	return deleted, err
}
