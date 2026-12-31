package memory

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/chail233/gomory/internal/graph"
)

type EntityMerge struct {
	Target  graph.Entity   `json:"target"`
	Sources []graph.Entity `json:"sources"`
}

// Resolve all groups before moving any edges. Different names may already
// resolve to one node through aliases, even across seemingly disjoint groups.
func resolveMerges(ctx context.Context, tx *sql.Tx, groups []EntityMerge, types map[graph.Entity]graph.EntityType) (map[int]int, error) {
	targets := make(map[int]int)
	owners := make(map[int]int)
	for i, group := range groups {
		target, err := getOrCreateNode(ctx, tx, group.Target, types[group.Target])
		if err != nil {
			return nil, err
		}
		if _, seen := owners[target.ID]; seen {
			return nil, fmt.Errorf("merge %d: overlapping target", i)
		}
		owners[target.ID] = i
		for _, name := range group.Sources {
			source, err := getOrCreateNode(ctx, tx, name, types[name])
			if err != nil {
				return nil, err
			}
			if source.Type != "" {
				if err := assignType(ctx, tx, &target, source.Type); err != nil {
					return nil, fmt.Errorf("merge %d: %w", i, err)
				}
			}
			if owner, seen := owners[source.ID]; seen && owner != i {
				return nil, fmt.Errorf("merge %d: overlapping source", i)
			}
			owners[source.ID] = i
			if source.ID != target.ID {
				targets[source.ID] = target.ID
			}
		}
	}
	return targets, nil
}

func mergeNodes(ctx context.Context, tx *sql.Tx, targets map[int]int, sourceID int, decay DecayContext) error {
	const copyAliases = `
		INSERT INTO node_alias (node_id, alias)
		SELECT ?, alias FROM node_alias WHERE node_id = ?
		ON CONFLICT (node_id, alias) DO NOTHING
	`
	const addOldName = `
		INSERT INTO node_alias (node_id, alias)
		SELECT ?, entity FROM node WHERE id = ?
		ON CONFLICT (node_id, alias) DO NOTHING
	`
	const moveEdges = `
		UPDATE edge
		SET from_id = CASE WHEN from_id = ? THEN ? ELSE from_id END,
		    to_id = CASE WHEN to_id = ? THEN ? ELSE to_id END
		WHERE from_id = ? OR to_id = ?
	`
	affected := make(map[int]bool)
	for from, to := range targets {
		if _, err := tx.ExecContext(ctx, copyAliases, to, from); err != nil {
			return fmt.Errorf("copy aliases: %w", err)
		}
		if _, err := tx.ExecContext(ctx, addOldName, to, from); err != nil {
			return fmt.Errorf("save previous name: %w", err)
		}
		if _, err := tx.ExecContext(ctx, moveEdges, from, to, from, to, from, from); err != nil {
			return fmt.Errorf("move edges: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM node_alias WHERE node_id = ?", from); err != nil {
			return fmt.Errorf("remove old aliases: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM node WHERE id = ?", from); err != nil {
			return fmt.Errorf("remove merged node: %w", err)
		}
		affected[to] = true
	}

	// After both endpoints have moved, preserve the strongest weight for each
	// triple independently of which edge supplies the evidence.
	const combineWeights = `
		UPDATE edge SET weight = grouped.max_weight, weight_updated_at = ?1
		FROM (
			SELECT id, MAX(` + effectiveWeightSQL + `) OVER triple AS max_weight,
			       COUNT(*) OVER triple AS copies
			FROM edge WHERE from_id = ? OR to_id = ?
			WINDOW triple AS (PARTITION BY from_id, relation, to_id)
		) AS grouped
		WHERE edge.id = grouped.id AND grouped.copies > 1
	`
	// Prefer this plan's updated edge, then the latest evidence.
	const deduplicate = `
		DELETE FROM edge WHERE id IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (
					PARTITION BY from_id, relation, to_id
					ORDER BY (source_message_id = ?) DESC, update_at DESC, source_message_id DESC, id DESC
				) AS rank
				FROM edge WHERE from_id = ? OR to_id = ?
			) WHERE rank > 1
		)
	`
	for target := range affected {
		if _, err := tx.ExecContext(ctx, combineWeights, decay.Now, decay.HalfLifeSeconds, target, target); err != nil {
			return fmt.Errorf("combine merged edge weights: %w", err)
		}
		if _, err := tx.ExecContext(ctx, deduplicate, sourceID, target, target); err != nil {
			return fmt.Errorf("deduplicate merged edges: %w", err)
		}
	}
	return nil
}
