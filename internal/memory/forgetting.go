package memory

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/chail233/gomory/internal/storage/sqlite"
)

// ForgetWeakMemories applies the threshold before trimming the remaining edges
// to maxMemories. A zero limit leaves the number of memories unrestricted.
// SQLite's edge deletion trigger drops source messages on their last reference.
func ForgetWeakMemories(ctx context.Context, store *sqlite.Store, decay DecayContext, threshold float64, maxMemories int) (int64, error) {
	if decay.HalfLifeSeconds <= 0 || (threshold <= 0 && maxMemories <= 0) {
		return 0, nil
	}
	tx, err := store.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	candidates := make(map[int]bool)
	var count int64
	if threshold > 0 {
		const weak = `DELETE FROM edge WHERE (` + effectiveWeightSQL + `) < ?3 RETURNING from_id, to_id`
		count, err = deleteEdges(ctx, tx, candidates, weak, decay.Now, decay.HalfLifeSeconds, threshold)
		if err != nil {
			return 0, fmt.Errorf("delete weak edges: %w", err)
		}
	}
	if maxMemories > 0 {
		// Reverse the recall order so ties favor newer facts and larger IDs.
		// LIMIT 0 avoids sorting when the remaining edges fit the budget.
		const excess = `DELETE FROM edge WHERE id IN (
			SELECT id FROM edge
			ORDER BY (` + effectiveWeightSQL + `) ASC, update_at ASC, id ASC
			LIMIT (SELECT MAX(0, COUNT(*) - ?3) FROM edge)
		) RETURNING from_id, to_id`
		removed, err := deleteEdges(ctx, tx, candidates, excess, decay.Now, decay.HalfLifeSeconds, maxMemories)
		if err != nil {
			return 0, fmt.Errorf("delete excess edges: %w", err)
		}
		count += removed
	}
	if err := cleanupIsolatedNodes(ctx, tx, candidates); err != nil {
		return 0, fmt.Errorf("cleanup isolated nodes: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}

func deleteEdges(ctx context.Context, tx *sql.Tx, candidates map[int]bool, query string, args ...any) (int64, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var count int64
	for rows.Next() {
		var from, to int
		if err := rows.Scan(&from, &to); err != nil {
			return 0, err
		}
		candidates[from], candidates[to] = true, true
		count++
	}
	return count, rows.Err()
}
