package sqlite

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"gomory/internal/graph"
)

type store struct {
	db *sql.DB
}

var StoreInstance = &store{}

func (s *store) Init(ctx context.Context, db *sql.DB) error {
	s.db = db
	const createEdge = `
		CREATE TABLE IF NOT EXISTS edge (
			id INTEGER PRIMARY KEY,
			from_id INTEGER NOT NULL,
			to_id INTEGER NOT NULL,
			relation TEXT NOT NULL,
			update_at INTEGER NOT NULL,
			source_message_id INTEGER NOT NULL
		)
	`

	const createNode = `
		CREATE TABLE IF NOT EXISTS node (
			id INTEGER PRIMARY KEY,
			entity TEXT NOT NULL,
			alias TEXT DEFAULT '[]',
			outgoing_edge_ids TEXT DEFAULT '[]',
			incoming_edge_ids TEXT DEFAULT '[]'
		)
	`

	const createSourceMessage = `
		CREATE TABLE IF NOT EXISTS source_message (
			id INTEGER PRIMARY KEY,
			message TEXT NOT NULL
		)
	`

	if _, err := s.db.ExecContext(ctx, createEdge); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, createNode); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, createSourceMessage); err != nil {
		return err
	}
	return nil
}

func (s *store) InsertEdge(ctx context.Context, fromID int, toID int, relation string, updateAt int64, sourceMessageID int) (int, error) {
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
	err = s.InsertNodeOutgoingEdge(ctx, fromID, int(edgeID))
	if err != nil {
		return 0, err
	}
	err = s.InsertNodeIncomingEdge(ctx, toID, int(edgeID))
	if err != nil {
		return 0, err
	}
	return int(edgeID), nil
}

func (s *store) InsertNode(ctx context.Context, entity string) (int, error) {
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

func (s *store) QueryNodeOutgoingEdges(ctx context.Context, nodeID int) ([]int, error) {
	const queryNodeOutgoingEdges = `
		SELECT outgoing_edge_ids 
		FROM node 
		WHERE id = ?
	`
	var rawOutgoingEdgeIDs string
	var outgoingEdgeIDs []int
	err := s.db.QueryRowContext(ctx, queryNodeOutgoingEdges, nodeID).Scan(&rawOutgoingEdgeIDs)
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal([]byte(rawOutgoingEdgeIDs), &outgoingEdgeIDs)
	if err != nil {
		return nil, err
	}
	return outgoingEdgeIDs, nil
}

func (s *store) InsertNodeAlias(ctx context.Context, nodeID int, alias string) error {
	const queryNodeAlias = `
		SELECT alias 
		FROM node 
		WHERE id = ?
	`
	const insertNodeAlias = `
		UPDATE node 
		SET alias = ? 
		WHERE id = ?
	`
	var rawAlias string
	err := s.db.QueryRowContext(ctx, queryNodeAlias, nodeID).Scan(&rawAlias)
	if err != nil {
		return err
	}
	var oldAlias []string
	err = json.Unmarshal([]byte(rawAlias), &oldAlias)
	if err != nil {
		return err
	}
	newAlias, err := json.Marshal(append(oldAlias, alias))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, insertNodeAlias, newAlias, nodeID)
	if err != nil {
		return err
	}
	return nil
}

func (s *store) InsertNodeOutgoingEdge(ctx context.Context, nodeID int, edgeID int) error {
	const queryNodeOutgoingEdges = `
		SELECT outgoing_edge_ids 
		FROM node 
		WHERE id = ?
	`
	const insertNodeOutgoingEdge = `
		UPDATE node 
		SET outgoing_edge_ids = ? 
		WHERE id = ?
	`
	var rawOutgoingEdgeIDs string
	err := s.db.QueryRowContext(ctx, queryNodeOutgoingEdges, nodeID).Scan(&rawOutgoingEdgeIDs)
	if err != nil {
		return err
	}
	var outgoingEdgeIDs []int
	err = json.Unmarshal([]byte(rawOutgoingEdgeIDs), &outgoingEdgeIDs)
	if err != nil {
		return err
	}
	outgoingEdgeIDs = append(outgoingEdgeIDs, edgeID)
	newOutgoingEdgeIDs, err := json.Marshal(outgoingEdgeIDs)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, insertNodeOutgoingEdge, newOutgoingEdgeIDs, nodeID)
	if err != nil {
		return err
	}
	return nil
}

func (s *store) InsertNodeIncomingEdge(ctx context.Context, nodeID int, edgeID int) error {
	const queryNodeIncomingEdges = `
		SELECT incoming_edge_ids 
		FROM node 
		WHERE id = ?
	`
	const insertNodeIncomingEdge = `
		UPDATE node 
		SET incoming_edge_ids = ? 
		WHERE id = ?
	`
	var rawIncomingEdgeIDs string
	err := s.db.QueryRowContext(ctx, queryNodeIncomingEdges, nodeID).Scan(&rawIncomingEdgeIDs)
	if err != nil {
		return err
	}
	var incomingEdgeIDs []int
	err = json.Unmarshal([]byte(rawIncomingEdgeIDs), &incomingEdgeIDs)
	if err != nil {
		return err
	}
	incomingEdgeIDs = append(incomingEdgeIDs, edgeID)
	newIncomingEdgeIDs, err := json.Marshal(incomingEdgeIDs)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, insertNodeIncomingEdge, newIncomingEdgeIDs, nodeID)
	if err != nil {
		return err
	}
	return nil
}

func (s *store) QueryNode(ctx context.Context, nodeID int) (graph.Node, error) {
	const queryNode = `
		SELECT id, entity, alias, outgoing_edge_ids, incoming_edge_ids 
		FROM node 
		WHERE id = ?
	`
	var node graph.Node
	var rawAlias string
	var rawOutgoingEdgeIDs string
	var rawIncomingEdgeIDs string
	err := s.db.QueryRowContext(ctx, queryNode, nodeID).Scan(&node.ID, &node.Entity, &rawAlias, &rawOutgoingEdgeIDs, &rawIncomingEdgeIDs)
	if err != nil {
		return graph.Node{}, err
	}
	err = json.Unmarshal([]byte(rawAlias), &node.Alias)
	if err != nil {
		return graph.Node{}, err
	}
	err = json.Unmarshal([]byte(rawOutgoingEdgeIDs), &node.OutgoingEdgeIDs)
	if err != nil {
		return graph.Node{}, err
	}
	err = json.Unmarshal([]byte(rawIncomingEdgeIDs), &node.IncomingEdgeIDs)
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

func (s *store) QueryNodeEdgesByRelation(ctx context.Context, nodeID int, relation string) ([]int, error) {
	const queryNodeEdgesByRelation = `
		SELECT id
		FROM edge 
		WHERE from_id = ? AND relation = ?
	`
	var edges []int
	rows, err := s.db.QueryContext(ctx, queryNodeEdgesByRelation, nodeID, relation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var edgeID int
		err := rows.Scan(&edgeID)
		if err != nil {
			return nil, err
		}
		edges = append(edges, edgeID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return edges, nil
}
