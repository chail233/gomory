package memory

import (
	"context"
	"database/sql"
	"errors"

	"gomory/internal/graph"
	"gomory/internal/storage/sqlite"
)

func QueryObject(store *sqlite.Store, ctx context.Context, subject graph.Entity, relation graph.Relation) ([]*Memory, error) {
	const query = `
		SELECT node.entity, edge.source_message_id
		FROM edge
		JOIN node ON node.id = edge.to_id
		WHERE edge.from_id = ? AND edge.relation = ?
		ORDER BY edge.id
	`

	subjectID, err := queryNodeIDByEntity(ctx, store, subject)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, subjectID, relation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var matches []*Memory
	for rows.Next() {
		match := Memory{Subject: subject, Relation: relation}
		if err := rows.Scan(&match.Object, &match.SourceMessageID); err != nil {
			return nil, err
		}
		matches = append(matches, &match)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return matches, nil
}

func QueryOutgoing(store *sqlite.Store, ctx context.Context, subject graph.Entity) ([]*Memory, error) {
	const query = `
		SELECT node.entity, edge.relation, edge.source_message_id
		FROM edge
		JOIN node ON node.id = edge.to_id
		WHERE edge.from_id = ?
		ORDER BY edge.id
	`

	subjectID, err := queryNodeIDByEntity(ctx, store, subject)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, subjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var matches []*Memory
	for rows.Next() {
		match := Memory{Subject: subject}
		if err := rows.Scan(&match.Object, &match.Relation, &match.SourceMessageID); err != nil {
			return nil, err
		}
		matches = append(matches, &match)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return matches, nil
}

func QuerySubject(store *sqlite.Store, ctx context.Context, object graph.Entity, relation graph.Relation) ([]*Memory, error) {
	const query = `
		SELECT node.entity, edge.source_message_id
		FROM edge
		JOIN node ON node.id = edge.from_id
		WHERE edge.to_id = ? AND edge.relation = ?
		ORDER BY edge.id
	`

	objectID, err := queryNodeIDByEntity(ctx, store, object)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, objectID, relation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var matches []*Memory
	for rows.Next() {
		match := Memory{Relation: relation, Object: object}
		if err := rows.Scan(&match.Subject, &match.SourceMessageID); err != nil {
			return nil, err
		}
		matches = append(matches, &match)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return matches, nil
}

func QueryIncoming(store *sqlite.Store, ctx context.Context, object graph.Entity) ([]*Memory, error) {
	const query = `
		SELECT node.entity, edge.relation, edge.source_message_id
		FROM edge
		JOIN node ON node.id = edge.from_id
		WHERE edge.to_id = ?
		ORDER BY edge.id
	`

	objectID, err := queryNodeIDByEntity(ctx, store, object)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, objectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var matches []*Memory
	for rows.Next() {
		match := Memory{Object: object}
		if err := rows.Scan(&match.Subject, &match.Relation, &match.SourceMessageID); err != nil {
			return nil, err
		}
		matches = append(matches, &match)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return matches, nil
}

func QueryBetween(store *sqlite.Store, ctx context.Context, subject, object graph.Entity) ([]*Memory, error) {
	const query = `
		SELECT edge.relation, edge.source_message_id
		FROM edge
		WHERE edge.from_id = ? AND edge.to_id = ?
		ORDER BY edge.id
	`

	subjectID, err := queryNodeIDByEntity(ctx, store, subject)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	objectID, err := queryNodeIDByEntity(ctx, store, object)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, subjectID, objectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var matches []*Memory
	for rows.Next() {
		match := Memory{Subject: subject, Object: object}
		if err := rows.Scan(&match.Relation, &match.SourceMessageID); err != nil {
			return nil, err
		}
		matches = append(matches, &match)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return matches, nil
}
