package memory

import (
	"context"
	"database/sql"
	"fmt"

	"gomory/internal/graph"
)

func getOrInsertNode(ctx context.Context, tx *sql.Tx, entity graph.Entity) (int, error) {
	const insertNode = `
		INSERT INTO node (entity)
		SELECT ? WHERE NOT EXISTS (SELECT 1 FROM node WHERE entity = ?)
	`
	if _, err := tx.ExecContext(ctx, insertNode, entity, entity); err != nil {
		return 0, err
	}
	return queryNodeIDByEntity(ctx, tx, entity)
}

type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func queryNodeIDByEntity(ctx context.Context, db rowQuerier, entity graph.Entity) (int, error) {
	const query = `SELECT id FROM node WHERE entity = ? LIMIT 2`
	rows, err := db.QueryContext(ctx, query, entity)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	switch len(ids) {
	case 0:
		return 0, sql.ErrNoRows
	case 1:
		return ids[0], nil
	default:
		return 0, fmt.Errorf("multiple nodes match entity %q", entity)
	}
}
