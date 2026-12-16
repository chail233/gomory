package memory

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"

	"gomory/internal/graph"
)

func reinforceEdges(ctx context.Context, tx *sql.Tx, edges []StoredEdge, targets map[int]int, rate float64) error {
	const reinforce = `UPDATE edge SET weight = weight + ? * (1.0 - weight)`
	type triple struct {
		from, to int
		relation graph.Relation
	}
	seen := make(map[triple]bool)
	for _, edge := range edges {
		key := triple{
			from:     cmp.Or(targets[edge.FromID], edge.FromID),
			to:       cmp.Or(targets[edge.ToID], edge.ToID),
			relation: edge.Relation,
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(targets) == 0 {
			if err := changeEdge(tx, ctx, edge, reinforce, rate); err != nil {
				return err
			}
			continue
		}
		// The survivor may have a different ID and source. Apply the rate once
		// to the maximum weight already chosen by mergeNodes.
		const merged = reinforce + ` WHERE from_id = ? AND to_id = ? AND relation = ?`
		result, err := tx.ExecContext(ctx, merged, rate, key.from, key.to, key.relation)
		if err != nil {
			return fmt.Errorf("reinforce merged edge %d: %w", edge.ID, err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("expected one merged edge for reinforcement %d, got %d", edge.ID, n)
		}
	}
	return nil
}
