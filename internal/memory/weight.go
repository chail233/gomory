package memory

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"

	"github.com/chail233/gomory/internal/graph"
)

// DecayContext fixes a single evaluation time for a query batch or write transaction.
type DecayContext struct {
	Now             int64
	HalfLifeSeconds float64 // Zero disables decay.
}

// Bind ?1 to Now and ?2 to HalfLifeSeconds in every statement using this expression.
// A future timestamp (e.g. after a clock correction) must never increase a weight.
const effectiveWeightSQL = `CASE
	WHEN ?2 > 0 AND edge.weight_updated_at > 0 AND edge.weight_updated_at < ?1
	THEN edge.weight * POWER(2.0, (edge.weight_updated_at - ?1) / ?2)
	ELSE edge.weight END`

func reinforceEdges(ctx context.Context, tx *sql.Tx, edges []StoredEdge, targets map[int]int, rate float64, decay DecayContext) error {
	// rate + (1 - rate) * w is equivalent to w + rate * (1 - w).
	const reinforce = `UPDATE edge SET weight = ?3 + (1.0 - ?3) * (` + effectiveWeightSQL + `),
		weight_updated_at = ?1`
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
			if err := changeEdge(tx, ctx, edge, reinforce, decay.Now, decay.HalfLifeSeconds, rate); err != nil {
				return err
			}
			continue
		}
		// The survivor may have a different ID and source. Apply the rate once
		// to the maximum weight already chosen by mergeNodes.
		const merged = reinforce + ` WHERE from_id = ? AND to_id = ? AND relation = ?`
		result, err := tx.ExecContext(ctx, merged, decay.Now, decay.HalfLifeSeconds, rate, key.from, key.to, key.relation)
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
