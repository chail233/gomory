package memory

import (
	"context"
	"fmt"

	"gomory/internal/storage/sqlite"
)

// ForgetWeakMemories removes weak edges and their newly isolated endpoints atomically.
// SQLite's edge deletion trigger drops source messages on their last reference.
func ForgetWeakMemories(ctx context.Context, store *sqlite.Store, decay DecayContext, threshold float64) (int64, error) {
	if decay.HalfLifeSeconds <= 0 || threshold <= 0 {
		return 0, nil
	}
	tx, err := store.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	const forget = `DELETE FROM edge WHERE (` + effectiveWeightSQL + `) < ?3
		RETURNING from_id, to_id`
	rows, err := tx.QueryContext(ctx, forget, decay.Now, decay.HalfLifeSeconds, threshold)
	if err != nil {
		return 0, fmt.Errorf("delete weak edges: %w", err)
	}
	defer rows.Close()
	candidates := make(map[int]bool)
	var count int64
	for rows.Next() {
		var from, to int
		if err := rows.Scan(&from, &to); err != nil {
			return 0, err
		}
		candidates[from], candidates[to] = true, true
		count++
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if err := cleanupIsolatedNodes(ctx, tx, candidates); err != nil {
		return 0, fmt.Errorf("cleanup isolated nodes: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}
