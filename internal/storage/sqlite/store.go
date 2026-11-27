package sqlite

import (
	"context"
	"database/sql"
	"gomory/internal/graph"
)

type store struct {
	db *sql.DB
}

var StoreInstance = &store{}

func (s *store) Init(ctx context.Context, db *sql.DB) error {
	const createNode = `
		CREATE TABLE IF NOT EXISTS node (
			id INTEGER PRIMARY KEY,
			entity TEXT NOT NULL
		)
	`
	const createSourceMessage = `
		CREATE TABLE IF NOT EXISTS source_message (
			id INTEGER PRIMARY KEY,
			message TEXT NOT NULL
		)
	`
	const createEdge = `
		CREATE TABLE IF NOT EXISTS edge (
			id INTEGER PRIMARY KEY,
			from_id INTEGER NOT NULL REFERENCES node(id),
			to_id INTEGER NOT NULL REFERENCES node(id),
			relation TEXT NOT NULL,
			update_at INTEGER NOT NULL,
			source_message_id INTEGER NOT NULL REFERENCES source_message(id)
		)
	`
	const createNodeAlias = `
		CREATE TABLE IF NOT EXISTS node_alias (
			node_id INTEGER NOT NULL REFERENCES node(id),
			alias TEXT NOT NULL,
			PRIMARY KEY (node_id, alias)
		)
	`
	const createOutgoingIndex = `
		CREATE INDEX IF NOT EXISTS edge_from_relation_idx ON edge (from_id, relation)
	`
	const createIncomingIndex = `
		CREATE INDEX IF NOT EXISTS edge_to_idx ON edge (to_id)
	`

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, statement := range []string{
		createNode, createSourceMessage, createEdge, createNodeAlias,
		createOutgoingIndex, createIncomingIndex,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.db = db
	return nil
}

func (s *store) InsertEdge(ctx context.Context, fromID int, toID int, relation graph.Relation, updateAt int64, sourceMessageID int) (int, error) {
	const insertEdge = `
		INSERT INTO edge (from_id, to_id, relation, update_at, source_message_id)
		VALUES (?, ?, ?, ?, ?)
	`
	result, err := s.db.ExecContext(ctx, insertEdge, fromID, toID, relation, updateAt, sourceMessageID)
	if err != nil {
		return 0, err
	}
	edgeID, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	return int(edgeID), nil
}

func (s *store) ExistEdge(ctx context.Context, fromID int, toID int, relation graph.Relation) (bool, error) {
	const query = `SELECT EXISTS(SELECT 1 FROM edge WHERE from_id = ? AND to_id = ? AND relation = ?)`
	var exists bool
	err := s.db.QueryRowContext(ctx, query, fromID, toID, relation).Scan(&exists)
	return exists, err
}

func (s *store) InsertNode(ctx context.Context, entity graph.Entity) (int, error) {
	const insertNode = `
		INSERT INTO node (entity)
		VALUES (?)
	`
	result, err := s.db.ExecContext(ctx, insertNode, entity)
	if err != nil {
		return 0, err
	}
	nodeID, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	return int(nodeID), nil
}

func (s *store) InsertSourceMessage(ctx context.Context, message string) (int, error) {
	const insertSourceMessage = `
		INSERT INTO source_message (message)
		VALUES (?)
	`
	result, err := s.db.ExecContext(ctx, insertSourceMessage, message)
	if err != nil {
		return 0, err
	}
	sourceMessageID, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	return int(sourceMessageID), nil
}

func (s *store) QuerySourceMessage(ctx context.Context, sourceMessageID int) (string, error) {
	const query = `SELECT message FROM source_message WHERE id = ?`
	var message string
	err := s.db.QueryRowContext(ctx, query, sourceMessageID).Scan(&message)
	return message, err
}

func (s *store) QueryNodeOutgoingEdges(ctx context.Context, nodeID int) ([]int, error) {
	const query = `SELECT id FROM edge WHERE from_id = ? ORDER BY id`
	return queryValues[int](ctx, s.db, query, nodeID)
}

func (s *store) QueryNodeIncomingEdges(ctx context.Context, nodeID int) ([]int, error) {
	const query = `SELECT id FROM edge WHERE to_id = ? ORDER BY id`
	return queryValues[int](ctx, s.db, query, nodeID)
}

func (s *store) InsertNodeAlias(ctx context.Context, nodeID int, alias string) error {
	const insertAlias = `
		INSERT INTO node_alias (node_id, alias)
		VALUES (?, ?)
		ON CONFLICT (node_id, alias) DO NOTHING
	`
	_, err := s.db.ExecContext(ctx, insertAlias, nodeID, alias)
	return err
}

func (s *store) QueryNode(ctx context.Context, nodeID int) (graph.Node, error) {
	const queryNode = `SELECT id, entity FROM node WHERE id = ?`
	const queryAliases = `SELECT alias FROM node_alias WHERE node_id = ? ORDER BY alias`

	var node graph.Node
	if err := s.db.QueryRowContext(ctx, queryNode, nodeID).Scan(&node.ID, &node.Entity); err != nil {
		return graph.Node{}, err
	}

	var err error
	node.Alias, err = queryValues[string](ctx, s.db, queryAliases, nodeID)
	if err != nil {
		return graph.Node{}, err
	}
	node.OutgoingEdgeIDs, err = s.QueryNodeOutgoingEdges(ctx, nodeID)
	if err != nil {
		return graph.Node{}, err
	}
	node.IncomingEdgeIDs, err = s.QueryNodeIncomingEdges(ctx, nodeID)
	if err != nil {
		return graph.Node{}, err
	}
	return node, nil
}

func (s *store) QueryNodeByEntity(ctx context.Context, entity graph.Entity) (graph.Node, error) {
	const queryNode = `SELECT id FROM node WHERE entity = ?`
	var id int
	err := s.db.QueryRowContext(ctx, queryNode, entity).Scan(&id)
	if err != nil {
		return graph.Node{}, err
	}
	node, err := s.QueryNode(ctx, id)
	if err != nil {
		return graph.Node{}, err
	}
	return node, nil
}

func (s *store) QueryEdge(ctx context.Context, edgeID int) (graph.Edge, error) {
	const queryEdge = `
		SELECT id, from_id, to_id, relation, update_at, source_message_id
		FROM edge
		WHERE id = ?
	`
	var edge graph.Edge
	err := s.db.QueryRowContext(ctx, queryEdge, edgeID).Scan(&edge.ID, &edge.From, &edge.To, &edge.Relation, &edge.UpdateAt, &edge.SourceMessageID)
	if err != nil {
		return graph.Edge{}, err
	}
	return edge, nil
}

func (s *store) QueryNodeEdgesByRelation(ctx context.Context, nodeID int, relation graph.Relation) ([]int, error) {
	const query = `
		SELECT id
		FROM edge
		WHERE from_id = ? AND relation = ?
		ORDER BY id
	`
	return queryValues[int](ctx, s.db, query, nodeID, relation)
}

func queryValues[T int | string](ctx context.Context, db *sql.DB, query string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var values []T
	for rows.Next() {
		var value T
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return values, nil
}
