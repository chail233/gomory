package sqlite

import (
	"context"
	"database/sql"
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
			alias TEXT NOT NULL,
			outgoing_edge_ids TEXT NOT NULL,
			incoming_edge_ids TEXT NOT NULL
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

func (s *store) InsertEdge(ctx context.Context, fromID int, toID int, relation string, updateAt int64, sourceMessageID int) error {
	const insertEdge = `
		INSERT INTO edge (from_id, to_id, relation, update_at, source_message_id) 
		VALUES (?, ?, ?, ?, ?)
	`
	_, err := s.db.ExecContext(ctx, insertEdge, fromID, toID, relation, updateAt, sourceMessageID)
	return err
}

func (s *store) InsertNode(ctx context.Context, entity string, alias string, outgoingEdgeIDs string, incomingEdgeIDs string) error {
	const insertNode = `
		INSERT INTO node (entity, alias, outgoing_edge_ids, incoming_edge_ids) 
		VALUES (?, ?, ?, ?)
	`
	_, err := s.db.ExecContext(ctx, insertNode, entity, alias, outgoingEdgeIDs, incomingEdgeIDs)
	return err
}

func (s *store) InsertSourceMessage(ctx context.Context, message string) error {
	const insertSourceMessage = `
		INSERT INTO source_message (message) 
		VALUES (?)
	`
	_, err := s.db.ExecContext(ctx, insertSourceMessage, message)
	return err
}
