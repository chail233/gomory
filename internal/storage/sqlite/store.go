package sqlite

import (
	"context"
	"database/sql"
	"log"
)

type Store struct {
	*sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{DB: db}
}

func (s *Store) Init(ctx context.Context) error {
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
	const createNodeIndex = `
		CREATE INDEX IF NOT EXISTS node_entity_idx ON node (entity)
	`
	const createAliasIndex = `
		CREATE INDEX IF NOT EXISTS node_alias_name_idx ON node_alias (alias, node_id)
	`
	const createOutgoingIndex = `
		CREATE INDEX IF NOT EXISTS edge_from_relation_idx ON edge (from_id, relation)
	`
	const createIncomingIndex = `
		CREATE INDEX IF NOT EXISTS edge_to_idx ON edge (to_id)
	`
	const createSourceIndex = `
		CREATE INDEX IF NOT EXISTS edge_source_message_idx ON edge (source_message_id)
	`
	const cleanupOldSource = `
		BEGIN
			DELETE FROM source_message
			WHERE id = OLD.source_message_id
			  AND NOT EXISTS (SELECT 1 FROM edge WHERE source_message_id = OLD.source_message_id);
		END
	`
	const cleanupAfterDelete = `
		CREATE TRIGGER IF NOT EXISTS cleanup_source_after_delete
		AFTER DELETE ON edge
	` + cleanupOldSource
	const cleanupAfterUpdate = `
		CREATE TRIGGER IF NOT EXISTS cleanup_source_after_update
		AFTER UPDATE OF source_message_id ON edge
		WHEN OLD.source_message_id <> NEW.source_message_id
	` + cleanupOldSource

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, statement := range []string{
		createNode, createSourceMessage, createEdge, createNodeAlias,
		createNodeIndex, createAliasIndex, createOutgoingIndex, createIncomingIndex,
		createSourceIndex, cleanupAfterDelete, cleanupAfterUpdate,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	log.Println("init db success")
	return nil
}
