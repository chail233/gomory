package memory

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"time"

	"gomory/internal/graph"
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
	Edge     StoredEdge
	Relation graph.Relation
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

func ApplyMemoryChanges(store *sqlite.Store, ctx context.Context, source string, updates []MemoryUpdate, additions []Memory) error {
	if len(updates) == 0 && len(additions) == 0 {
		return nil
	}
	tx, err := store.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	sourceID, err := insertSourceMessage(tx, ctx, source)
	if err != nil {
		return fmt.Errorf("save memory source: %w", err)
	}
	now := time.Now().Unix()
	for _, update := range updates {
		if err := updateMemoryEdge(tx, ctx, update, sourceID, now); err != nil {
			return err
		}
	}
	for _, addition := range additions {
		addition.SourceMessageID = sourceID
		addition.Time = now
		if err := addMemory(tx, ctx, &addition); err != nil {
			return fmt.Errorf("add memory: %w", err)
		}
	}
	return tx.Commit()
}

func updateMemoryEdge(tx nodeQueryExecutor, ctx context.Context, update MemoryUpdate, sourceID int, now int64) error {
	const query = `
		UPDATE edge
		SET relation = ?, update_at = ?, source_message_id = ?
		WHERE id = ? AND from_id = ? AND to_id = ?
		  AND relation = ? AND update_at = ? AND source_message_id = ?
	`

	old := update.Edge
	result, err := tx.ExecContext(ctx, query, update.Relation, now, sourceID,
		old.ID, old.FromID, old.ToID, old.Relation, old.Time, old.SourceMessageID)
	if err != nil {
		return fmt.Errorf("update edge %d: %w", old.ID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check updated edge %d: %w", old.ID, err)
	}
	if affected != 1 {
		return fmt.Errorf("edge %d changed while planning the memory update", old.ID)
	}
	return nil
}
