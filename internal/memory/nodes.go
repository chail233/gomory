package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"gomory/internal/graph"
)

type nodeQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// queryNodeByName returns sql.ErrNoRows if neither a name nor an alias matches.
func queryNodeByName(ctx context.Context, db nodeQuerier, name graph.Entity) (graph.Node, error) {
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
	var node graph.Node
	var matches int
	if err := db.QueryRowContext(ctx, query, name, name).Scan(&node.ID, &node.Entity, &matches); err != nil {
		return graph.Node{}, err
	}
	if matches > 1 {
		return graph.Node{}, fmt.Errorf("multiple nodes match entity %q", name)
	}
	return node, nil
}

func getOrCreateNode(ctx context.Context, tx *sql.Tx, name graph.Entity) (graph.Node, error) {
	node, err := queryNodeByName(ctx, tx, name)
	if !errors.Is(err, sql.ErrNoRows) {
		return node, err
	}

	const insertNode = `
		INSERT INTO node (entity)
		SELECT ?
		WHERE NOT EXISTS (SELECT 1 FROM node WHERE entity = ?)
		  AND NOT EXISTS (SELECT 1 FROM node_alias WHERE alias = ?)
	`

	if _, err := tx.ExecContext(ctx, insertNode, name, name, name); err != nil {
		return graph.Node{}, err
	}
	return queryNodeByName(ctx, tx, name)
}
