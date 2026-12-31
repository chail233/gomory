package memory

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/storage/sqlite"
)

type StoredEdge struct {
	ID              int
	FromID          int
	ToID            int
	WeightUpdatedAt int64
	Memory
}

type MemoryUpdate struct {
	Edge        StoredEdge
	Replacement Memory
}

type Changes struct {
	Types             map[graph.Entity]graph.EntityType
	Additions         []Memory
	Updates           []MemoryUpdate
	Deletions         []StoredEdge
	Reinforcements    []StoredEdge
	ReinforcementRate float64
	HalfLifeSeconds   float64
	Merges            []EntityMerge
}

// QueryRelatedMemories returns each incident edge once, even if both endpoints match.
func QueryRelatedMemories(store *sqlite.Store, ctx context.Context, facts []Memory) ([]StoredEdge, error) {
	const query = `
		WITH names AS (
			SELECT DISTINCT value AS name FROM json_each(?)
		),
		matches AS (
			SELECT names.name, node.id AS node_id
			FROM names JOIN node ON node.entity = names.name
			UNION
			SELECT names.name, node_alias.node_id
			FROM names JOIN node_alias ON node_alias.alias = names.name
		),
		resolved AS (
			SELECT MIN(node_id) AS node_id FROM matches
			GROUP BY name HAVING COUNT(*) = 1
		)
		SELECT e.id, e.from_id, e.to_id, s.entity, e.relation, o.entity,
		       e.source_message_id, e.update_at, e.weight, e.weight_updated_at
		FROM edge e
		JOIN node s ON s.id = e.from_id
		JOIN node o ON o.id = e.to_id
		WHERE e.from_id IN (SELECT node_id FROM resolved)
		   OR e.to_id IN (SELECT node_id FROM resolved)
		ORDER BY e.id
	`
	names := make([]graph.Entity, 0, 2*len(facts))
	for _, fact := range facts {
		names = append(names, fact.Subject, fact.Object)
	}
	requested, err := json.Marshal(names)
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, string(requested))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var related []StoredEdge
	for rows.Next() {
		var edge StoredEdge
		if err := rows.Scan(&edge.ID, &edge.FromID, &edge.ToID,
			&edge.Subject, &edge.Relation, &edge.Object, &edge.SourceMessageID, &edge.Time,
			&edge.Weight, &edge.WeightUpdatedAt); err != nil {
			return nil, err
		}
		related = append(related, edge)
	}
	return related, rows.Err()
}

func ApplyMemoryChanges(store *sqlite.Store, ctx context.Context, source string, changes Changes) error {
	if changes.ReinforcementRate == 0 {
		changes.Reinforcements = nil
	}
	if len(changes.Updates)+len(changes.Additions)+len(changes.Deletions)+len(changes.Merges)+len(changes.Reinforcements) == 0 {
		return nil
	}
	tx, err := store.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	targets, err := resolveMerges(ctx, tx, changes.Merges, changes.Types)
	if err != nil {
		return err
	}

	// Compare against the exact snapshot seen by the model, including the source.
	for _, old := range changes.Deletions {
		if err := changeEdge(tx, ctx, old, "DELETE FROM edge"); err != nil {
			return err
		}
	}

	// Delete-only batches and repeated facts need no new source message.
	var sourceID int
	saveSource := func() error {
		if sourceID != 0 {
			return nil
		}
		id, err := insertSourceMessage(tx, ctx, source)
		if err != nil {
			return fmt.Errorf("save memory source: %w", err)
		}
		sourceID = id
		return nil
	}
	now := time.Now().Unix()
	decay := DecayContext{Now: now, HalfLifeSeconds: changes.HalfLifeSeconds}
	for _, update := range changes.Updates {
		fact := update.Replacement
		from, to, err := resolveEndpoints(tx, ctx, fact, changes.Types)
		if err != nil {
			return err
		}
		if id, ok := targets[from]; ok {
			from = id
		}
		if id, ok := targets[to]; ok {
			to = id
		}
		if from == update.Edge.FromID && to == update.Edge.ToID && fact.Relation == update.Edge.Relation {
			return fmt.Errorf("update for edge %d repeats its existing fact", update.Edge.ID)
		}
		if err := saveSource(); err != nil {
			return err
		}
		const replace = `UPDATE edge SET from_id = ?, to_id = ?, relation = ?,
			weight = ?, weight_updated_at = ?, update_at = ?, source_message_id = ?`
		if err := changeEdge(tx, ctx, update.Edge, replace, from, to, fact.Relation, graph.DefaultWeight, now, now, sourceID); err != nil {
			return err
		}
	}

	// A merge can remove the candidate ID. Verify it before moving either endpoint.
	if len(targets) > 0 {
		for _, old := range changes.Reinforcements {
			var id int
			if err := tx.QueryRowContext(ctx, "SELECT id FROM edge"+edgeSnapshot, old.snapshotArgs()...).Scan(&id); err != nil {
				return fmt.Errorf("check reinforcement target %d: %w", old.ID, err)
			}
		}
	}
	if err := mergeNodes(ctx, tx, targets, sourceID, decay); err != nil {
		return err
	}

	// Check final endpoints after all moves so two edges can exchange targets.
	for _, update := range changes.Updates {
		const collision = `SELECT EXISTS (
			SELECT 1 FROM edge a JOIN edge b
			  ON a.from_id = b.from_id AND a.to_id = b.to_id AND a.relation = b.relation
			WHERE a.id = ? AND a.id != b.id
		)`
		var duplicate bool
		if err := tx.QueryRowContext(ctx, collision, update.Edge.ID).Scan(&duplicate); err != nil {
			return err
		}
		if duplicate {
			return fmt.Errorf("update for edge %d duplicates an existing fact", update.Edge.ID)
		}
	}
	if err := reinforceEdges(ctx, tx, changes.Reinforcements, targets, changes.ReinforcementRate, decay); err != nil {
		return err
	}
	for _, fact := range changes.Additions {
		from, to, err := resolveEndpoints(tx, ctx, fact, changes.Types)
		if err != nil {
			return err
		}
		const exists = `SELECT EXISTS (SELECT 1 FROM edge WHERE from_id = ? AND to_id = ? AND relation = ?)`
		var duplicate bool
		if err := tx.QueryRowContext(ctx, exists, from, to, fact.Relation).Scan(&duplicate); err != nil {
			return err
		}
		if duplicate {
			continue
		}
		if err := saveSource(); err != nil {
			return err
		}
		const insert = `INSERT INTO edge (from_id, to_id, relation, update_at, weight_updated_at, source_message_id)
			VALUES (?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, insert, from, to, fact.Relation, now, now, sourceID); err != nil {
			return fmt.Errorf("add memory: %w", err)
		}
	}
	if err := cleanupIsolatedNodes(ctx, tx, cleanupCandidates(changes, targets)); err != nil {
		return fmt.Errorf("cleanup isolated nodes: %w", err)
	}
	return tx.Commit()
}

func cleanupCandidates(changes Changes, targets map[int]int) map[int]bool {
	candidates := make(map[int]bool)
	for _, edge := range changes.Deletions {
		candidates[edge.FromID], candidates[edge.ToID] = true, true
	}
	for _, update := range changes.Updates {
		candidates[update.Edge.FromID], candidates[update.Edge.ToID] = true, true
	}
	// Merge sources were removed and their IDs may already have been reused.
	for from, to := range targets {
		delete(candidates, from)
		candidates[to] = true
	}
	return candidates
}

func cleanupIsolatedNodes(ctx context.Context, tx *sql.Tx, candidates map[int]bool) error {
	if len(candidates) == 0 {
		return nil
	}
	ids, err := json.Marshal(slices.Collect(maps.Keys(candidates)))
	if err != nil {
		return err
	}

	const isolated = ` IN (
		SELECT c.value FROM json_each(?) AS c
		WHERE NOT EXISTS (SELECT 1 FROM edge WHERE from_id = c.value)
		  AND NOT EXISTS (SELECT 1 FROM edge WHERE to_id = c.value)
	)`
	if _, err := tx.ExecContext(ctx, "DELETE FROM node_alias WHERE node_id"+isolated, string(ids)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM node WHERE id"+isolated, string(ids))
	return err
}

const edgeSnapshot = ` WHERE id = ? AND from_id = ? AND to_id = ?
		AND relation = ? AND update_at = ? AND source_message_id = ?`

func (old StoredEdge) snapshotArgs() []any {
	return []any{old.ID, old.FromID, old.ToID, old.Relation, old.Time, old.SourceMessageID}
}

func changeEdge(tx *sql.Tx, ctx context.Context, old StoredEdge, statement string, args ...any) error {
	args = append(args, old.snapshotArgs()...)
	result, err := tx.ExecContext(ctx, statement+edgeSnapshot, args...)
	if err != nil {
		return fmt.Errorf("change edge %d: %w", old.ID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check changed edge %d: %w", old.ID, err)
	}
	if affected != 1 {
		return fmt.Errorf("edge %d changed while planning the memory update", old.ID)
	}
	return nil
}
