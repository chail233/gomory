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
		SELECT ?
		WHERE NOT EXISTS (SELECT 1 FROM node WHERE entity = ?)
		  AND NOT EXISTS (SELECT 1 FROM node_alias WHERE alias = ?)
	`
	if _, err := tx.ExecContext(ctx, insertNode, entity, entity, entity); err != nil {
		return 0, err
	}
	node, err := queryNodeByName(ctx, tx, entity)
	if err != nil {
		return 0, err
	}
	return node.ID, err
}

type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func queryNodeByName(ctx context.Context, db rowQuerier, name graph.Entity) (graph.Node, error) {
	const query = `
		SELECT id, entity FROM node WHERE entity = ?
		UNION
		SELECT node.id, node.entity
		FROM node_alias
		JOIN node ON node.id = node_alias.node_id
		WHERE node_alias.alias = ?
		LIMIT 2
	`
	rows, err := db.QueryContext(ctx, query, name, name)
	if err != nil {
		return graph.Node{}, err
	}
	defer rows.Close()

	var matches []graph.Node
	for rows.Next() {
		var node graph.Node
		if err := rows.Scan(&node.ID, &node.Entity); err != nil {
			return graph.Node{}, err
		}
		matches = append(matches, node)
	}
	if err := rows.Err(); err != nil {
		return graph.Node{}, err
	}
	switch len(matches) {
	case 0:
		return graph.Node{}, sql.ErrNoRows
	case 1:
		return matches[0], nil
	default:
		return graph.Node{}, fmt.Errorf("multiple nodes match entity %q", name)
	}
}
