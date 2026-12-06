package memory

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"gomory/internal/graph"
	"gomory/internal/storage/sqlite"
)

type Memory struct {
	Subject         graph.Entity   `json:"subject,omitempty"`
	Relation        graph.Relation `json:"relation,omitempty"`
	Object          graph.Entity   `json:"object,omitempty"`
	SourceMessageID int
	Time            int64 `json:"time"` // Unix seconds, stored as edge.update_at.
}

func NewMemory(subject graph.Entity, relation graph.Relation, object graph.Entity, sourceMessageID int) *Memory {
	return &Memory{
		Subject:         subject,
		Relation:        relation,
		Object:          object,
		SourceMessageID: sourceMessageID,
		Time:            time.Now().Unix(),
	}
}

func AddMemory(store *sqlite.Store, ctx context.Context, mem *Memory) error {
	const insertFact = `
		INSERT INTO edge (from_id, to_id, relation, update_at, source_message_id)
		SELECT ?, ?, ?, ?, ?
		WHERE NOT EXISTS (
			SELECT 1 FROM edge WHERE from_id = ? AND relation = ? AND to_id = ?
		)
	`

	tx, err := store.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	subject, err := queryNodeByName(ctx, tx, mem.Subject)
	if err != nil {
		return fmt.Errorf("resolve subject: %w", err)
	}
	object, err := queryNodeByName(ctx, tx, mem.Object)
	if err != nil {
		return fmt.Errorf("resolve object: %w", err)
	}

	updateAt := mem.Time
	if updateAt == 0 {
		updateAt = time.Now().Unix()
	}
	if _, err := tx.ExecContext(ctx, insertFact,
		subject.ID, object.ID, mem.Relation, updateAt, mem.SourceMessageID,
		subject.ID, mem.Relation, object.ID,
	); err != nil {
		return fmt.Errorf("insert fact: %w", err)
	}
	return tx.Commit()
}

func InsertSourceMessage(store *sqlite.Store, ctx context.Context, message string) (int, error) {
	const insertSourceMessage = `
		INSERT INTO source_message (message)
		VALUES (?)
	`
	result, err := store.ExecContext(ctx, insertSourceMessage, message)
	if err != nil {
		return 0, err
	}
	sourceMessageID, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	return int(sourceMessageID), nil
}

func QuerySourceMessages(store *sqlite.Store, ctx context.Context, sourceMessageIDs []int) (map[int]string, error) {
	messages := make(map[int]string, len(sourceMessageIDs))
	if len(sourceMessageIDs) == 0 {
		return messages, nil
	}

	const query = `
		SELECT id, message
		FROM source_message
		WHERE id IN (SELECT value FROM json_each(?))
	`
	ids, err := json.Marshal(sourceMessageIDs)
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, string(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var id int
		var message string
		if err := rows.Scan(&id, &message); err != nil {
			return nil, err
		}
		messages[id] = message
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return messages, nil
}

// MergeEntity keeps the node for entity1 and merges the node for entity2 into it.
func MergeEntity(store *sqlite.Store, ctx context.Context, entity1, entity2 graph.Entity) (int, error) {
	if strings.TrimSpace(string(entity1)) == "" || strings.TrimSpace(string(entity2)) == "" {
		return 0, errors.New("both entity names are required")
	}

	const copyAliases = `
		INSERT INTO node_alias (node_id, alias)
		SELECT ?, alias FROM node_alias WHERE node_id = ?
		ON CONFLICT (node_id, alias) DO NOTHING
	`
	const addOldName = `
		INSERT INTO node_alias (node_id, alias) VALUES (?, ?)
		ON CONFLICT (node_id, alias) DO NOTHING
	`
	const moveEdges = `
		UPDATE edge
		SET from_id = CASE WHEN from_id = ? THEN ? ELSE from_id END,
		    to_id = CASE WHEN to_id = ? THEN ? ELSE to_id END
		WHERE from_id = ? OR to_id = ?
	`

	tx, err := store.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	target, err := queryNodeByName(ctx, tx, entity1)
	if err != nil {
		return 0, fmt.Errorf("resolve merge target %q: %w", entity1, err)
	}
	source, err := queryNodeByName(ctx, tx, entity2)
	if err != nil {
		return 0, fmt.Errorf("resolve merge source %q: %w", entity2, err)
	}
	if target.ID == source.ID {
		return target.ID, tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, copyAliases, target.ID, source.ID); err != nil {
		return 0, fmt.Errorf("move entity aliases: %w", err)
	}
	if _, err := tx.ExecContext(ctx, addOldName, target.ID, source.Entity); err != nil {
		return 0, fmt.Errorf("save previous entity name as alias: %w", err)
	}
	if _, err := tx.ExecContext(ctx, moveEdges, source.ID, target.ID, source.ID, target.ID, source.ID, source.ID); err != nil {
		return 0, fmt.Errorf("move entity edges: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM node_alias WHERE node_id = ?", source.ID); err != nil {
		return 0, fmt.Errorf("remove old entity aliases: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM node WHERE id = ?", source.ID); err != nil {
		return 0, fmt.Errorf("remove merged node: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit entity merge: %w", err)
	}
	return target.ID, nil
}
