package memory

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"

	"github.com/chail233/gomory/internal/graph"
)

type Memory struct {
	Subject         graph.Entity   `json:"subject,omitempty"`
	Relation        graph.Relation `json:"relation,omitempty"`
	Object          graph.Entity   `json:"object,omitempty"`
	Weight          float64        `json:"weight"`
	SourceMessageID int
	Time            int64 `json:"time"` // Unix seconds, stored as edge.update_at.
}

func resolveEndpoints(tx *sql.Tx, ctx context.Context, mem Memory, types map[graph.Entity]graph.EntityType) (int, int, error) {
	subject, err := getOrCreateNode(ctx, tx, mem.Subject, types[mem.Subject])
	if err != nil {
		return 0, 0, fmt.Errorf("resolve subject: %w", err)
	}
	object, err := getOrCreateNode(ctx, tx, mem.Object, types[mem.Object])
	if err != nil {
		return 0, 0, fmt.Errorf("resolve object: %w", err)
	}
	return subject.ID, object.ID, nil
}

func insertSourceMessage(tx *sql.Tx, ctx context.Context, message string) (int, error) {
	const insertSourceMessage = `
		INSERT INTO source_message (message)
		VALUES (?)
	`
	result, err := tx.ExecContext(ctx, insertSourceMessage, message)
	if err != nil {
		return 0, err
	}
	sourceMessageID, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	return int(sourceMessageID), nil
}

func QuerySourceMessages(store memoryReader, ctx context.Context, sourceMessageIDs []int) (map[int]string, error) {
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
