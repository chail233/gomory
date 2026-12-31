package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/chail233/gomory/internal/graph"
)

type nodeQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// queryNodeByName returns sql.ErrNoRows if neither a name nor an alias matches.
func queryNodeByName(ctx context.Context, db nodeQuerier, name graph.Entity) (graph.Node, error) {
	const query = `
		WITH candidates AS (
			SELECT id, entity, entity_type FROM node WHERE entity = ?
			UNION
			SELECT node.id, node.entity, node.entity_type
			FROM node_alias
			JOIN node ON node.id = node_alias.node_id
			WHERE node_alias.alias = ?
			LIMIT 2
		)
		SELECT id, entity, COALESCE(entity_type, ''), COUNT(*) OVER () FROM candidates
	`
	var node graph.Node
	var matches int
	if err := db.QueryRowContext(ctx, query, name, name).Scan(&node.ID, &node.Entity, &node.Type, &matches); err != nil {
		return graph.Node{}, err
	}
	if matches > 1 {
		return graph.Node{}, fmt.Errorf("multiple nodes match entity %q", name)
	}
	return node, nil
}

// FilterEntityTypes removes conflicting declarations before their facts can
// trigger a plan (including REINFORCE and DELETE, which take no endpoints).
func FilterEntityTypes(ctx context.Context, db nodeQuerier, types map[graph.Entity]graph.EntityType) error {
	for name, typ := range types {
		node, err := queryNodeByName(ctx, db, name)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if node.Type != "" && node.Type != typ {
			delete(types, name)
		}
	}
	return nil
}

func getOrCreateNode(ctx context.Context, tx *sql.Tx, name graph.Entity, typ graph.EntityType) (graph.Node, error) {
	node, err := queryNodeByName(ctx, tx, name)
	if err == nil && typ != "" {
		err = assignType(ctx, tx, &node, typ)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return node, err
	}

	if typ == "" {
		return graph.Node{}, fmt.Errorf("missing entity type for new node %q", name)
	}
	const insertNode = `
		INSERT INTO node (entity, entity_type)
		SELECT ?, ?
		WHERE NOT EXISTS (SELECT 1 FROM node WHERE entity = ?)
		  AND NOT EXISTS (SELECT 1 FROM node_alias WHERE alias = ?)
	`

	if _, err := tx.ExecContext(ctx, insertNode, name, typ, name, name); err != nil {
		return graph.Node{}, err
	}
	return queryNodeByName(ctx, tx, name)
}

// Migrated nodes have no type until a typed write or merge supplies one.
func assignType(ctx context.Context, tx *sql.Tx, node *graph.Node, typ graph.EntityType) error {
	if node.Type == typ {
		return nil
	}
	if node.Type != "" {
		return fmt.Errorf("conflicting entity types for %q: %s and %s", node.Entity, node.Type, typ)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE node SET entity_type = ? WHERE id = ?", typ, node.ID); err != nil {
		return err
	}
	node.Type = typ
	return nil
}
