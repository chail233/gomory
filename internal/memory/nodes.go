package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"gomory/internal/graph"
)

type nodeQueryExecutor interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// queryNodeByName resolves a name or creates a node when the name is unknown.
func queryNodeByName(ctx context.Context, db nodeQueryExecutor, name graph.Entity) (graph.Node, error) {
	const query = `
		WITH candidates AS (
			SELECT id, entity FROM node WHERE entity = ?
			UNION
			SELECT node.id, node.entity
			FROM node_alias
			JOIN node ON node.id = node_alias.node_id
			WHERE node_alias.alias = ?
			LIMIT 2
		)
		SELECT id, entity, COUNT(*) OVER () FROM candidates
	`
	const insertNode = `
		INSERT INTO node (entity)
		SELECT ?
		WHERE NOT EXISTS (SELECT 1 FROM node WHERE entity = ?)
		  AND NOT EXISTS (SELECT 1 FROM node_alias WHERE alias = ?)
	`

	for createIfMissing := true; ; createIfMissing = false {
		var node graph.Node
		var matches int
		err := db.QueryRowContext(ctx, query, name, name).Scan(&node.ID, &node.Entity, &matches)
		if err == nil {
			if matches > 1 {
				return graph.Node{}, fmt.Errorf("multiple nodes match entity %q", name)
			}
			return node, nil
		}
		if !createIfMissing || !errors.Is(err, sql.ErrNoRows) {
			return graph.Node{}, err
		}
		if _, err := db.ExecContext(ctx, insertNode, name, name, name); err != nil {
			return graph.Node{}, err
		}
	}
}
