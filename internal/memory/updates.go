package memory

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"time"

	"gomory/internal/storage/sqlite"
)

type StoredEdge struct {
	ID     int
	FromID int
	ToID   int
	Memory
}

type UpdateCandidate struct {
	NewFactIndex int
	Edge         StoredEdge
}

type MemoryUpdate struct {
	Edge        StoredEdge
	Replacement Memory
}

type Changes struct {
	Additions []Memory
	Updates   []MemoryUpdate
	Deletions []StoredEdge
}

func QueryUpdateCandidates(store *sqlite.Store, ctx context.Context, facts []Memory) ([]UpdateCandidate, error) {
	const query = `
		WITH requested AS (
			SELECT CAST(key AS INTEGER) AS fact_index,
			       json_extract(value, '$.subject') AS subject,
			       json_extract(value, '$.object') AS object
			FROM json_each(?)
		),
		names AS (
			SELECT subject AS name FROM requested
			UNION
			SELECT object FROM requested
		),
		matches AS (
			SELECT names.name, node.id AS node_id
			FROM names JOIN node ON node.entity = names.name
			UNION
			SELECT names.name, node_alias.node_id
			FROM names JOIN node_alias ON node_alias.alias = names.name
		),
		resolved AS (
			SELECT name, MIN(node_id) AS node_id
			FROM matches
			GROUP BY name
			HAVING COUNT(*) = 1
		)
		SELECT requested.fact_index, edge.id, edge.from_id, edge.to_id,
		       subject_node.entity, edge.relation, object_node.entity,
		       edge.source_message_id, edge.update_at
		FROM requested
		JOIN resolved AS subject ON subject.name = requested.subject
		JOIN resolved AS object ON object.name = requested.object
		JOIN edge ON edge.from_id = subject.node_id AND edge.to_id = object.node_id
		JOIN node AS subject_node ON subject_node.id = edge.from_id
		JOIN node AS object_node ON object_node.id = edge.to_id
		ORDER BY requested.fact_index, edge.id
	`

	requested, err := json.Marshal(facts)
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, string(requested))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var candidates []UpdateCandidate
	for rows.Next() {
		var candidate UpdateCandidate
		edge := &candidate.Edge
		if err := rows.Scan(&candidate.NewFactIndex, &edge.ID, &edge.FromID, &edge.ToID,
			&edge.Subject, &edge.Relation, &edge.Object, &edge.SourceMessageID, &edge.Time); err != nil {
			return nil, err
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

func ApplyMemoryChanges(store *sqlite.Store, ctx context.Context, source string, changes Changes) error {
	if len(changes.Updates)+len(changes.Additions)+len(changes.Deletions) == 0 {
		return nil
	}
	tx, err := store.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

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
	for _, update := range changes.Updates {
		fact := update.Replacement
		from, to, err := resolveEndpoints(tx, ctx, fact)
		if err != nil {
			return err
		}
		if from == update.Edge.FromID && to == update.Edge.ToID && fact.Relation == update.Edge.Relation {
			return fmt.Errorf("update for edge %d repeats its existing fact", update.Edge.ID)
		}
		if err := saveSource(); err != nil {
			return err
		}
		const replace = `UPDATE edge SET from_id = ?, to_id = ?, relation = ?, update_at = ?, source_message_id = ?`
		if err := changeEdge(tx, ctx, update.Edge, replace, from, to, fact.Relation, now, sourceID); err != nil {
			return err
		}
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
	for _, fact := range changes.Additions {
		from, to, err := resolveEndpoints(tx, ctx, fact)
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
		const insert = `INSERT INTO edge (from_id, to_id, relation, update_at, source_message_id) VALUES (?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, insert, from, to, fact.Relation, now, sourceID); err != nil {
			return fmt.Errorf("add memory: %w", err)
		}
	}
	return tx.Commit()
}

func changeEdge(tx nodeQueryExecutor, ctx context.Context, old StoredEdge, statement string, args ...any) error {
	const snapshot = ` WHERE id = ? AND from_id = ? AND to_id = ?
		AND relation = ? AND update_at = ? AND source_message_id = ?`
	args = append(args, old.ID, old.FromID, old.ToID, old.Relation, old.Time, old.SourceMessageID)
	result, err := tx.ExecContext(ctx, statement+snapshot, args...)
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
