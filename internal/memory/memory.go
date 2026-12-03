package memory

import (
	"context"
	"fmt"
	"time"

	"gomory/internal/graph"
	"gomory/internal/storage/sqlite"
)

type Memory struct {
	Subject         graph.Entity   `json:"subject,omitempty"`
	Relation        graph.Relation `json:"relation,omitempty"`
	Object          graph.Entity   `json:"object,omitempty"`
	SourceMessageID int
}

func NewMemory(subject graph.Entity, relation graph.Relation, object graph.Entity, sourceMessageID int) *Memory {
	return &Memory{Subject: subject, Relation: relation, Object: object, SourceMessageID: sourceMessageID}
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

	fromID, err := getOrInsertNode(ctx, tx, mem.Subject)
	if err != nil {
		return fmt.Errorf("resolve subject: %w", err)
	}
	toID, err := getOrInsertNode(ctx, tx, mem.Object)
	if err != nil {
		return fmt.Errorf("resolve object: %w", err)
	}

	if _, err := tx.ExecContext(ctx, insertFact,
		fromID, toID, mem.Relation, time.Now().Unix(), mem.SourceMessageID,
		fromID, mem.Relation, toID,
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

func QuerySourceMessage(store *sqlite.Store, ctx context.Context, sourceMessageID int) (string, error) {
	const query = `SELECT message FROM source_message WHERE id = ?`
	var message string
	err := store.QueryRowContext(ctx, query, sourceMessageID).Scan(&message)
	return message, err
}
