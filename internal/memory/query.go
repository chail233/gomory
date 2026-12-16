package memory

import (
	"context"
	"database/sql"
	"errors"

	"gomory/internal/graph"
)

const topKClause = `
	ORDER BY edge.weight DESC, edge.update_at DESC, edge.id DESC
	LIMIT ?
`

type memoryReader interface {
	nodeQuerier
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func QueryObject(store memoryReader, ctx context.Context, subject graph.Entity, relation graph.Relation, topK int) ([]*Memory, error) {
	const query = `
		SELECT node.entity, edge.source_message_id, edge.update_at, edge.weight
		FROM edge
		JOIN node ON node.id = edge.to_id
		WHERE edge.from_id = ? AND edge.relation = ?
	` + topKClause

	subjectNode, err := queryNodeByName(ctx, store, subject)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, subjectNode.ID, relation, topK)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var matches []*Memory
	for rows.Next() {
		match := Memory{Subject: subjectNode.Entity, Relation: relation}
		if err := rows.Scan(&match.Object, &match.SourceMessageID, &match.Time, &match.Weight); err != nil {
			return nil, err
		}
		matches = append(matches, &match)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return matches, nil
}

func QueryOutgoing(store memoryReader, ctx context.Context, subject graph.Entity, topK int) ([]*Memory, error) {
	const query = `
		SELECT node.entity, edge.relation, edge.source_message_id, edge.update_at, edge.weight
		FROM edge
		JOIN node ON node.id = edge.to_id
		WHERE edge.from_id = ?
	` + topKClause

	subjectNode, err := queryNodeByName(ctx, store, subject)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, subjectNode.ID, topK)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var matches []*Memory
	for rows.Next() {
		match := Memory{Subject: subjectNode.Entity}
		if err := rows.Scan(&match.Object, &match.Relation, &match.SourceMessageID, &match.Time, &match.Weight); err != nil {
			return nil, err
		}
		matches = append(matches, &match)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return matches, nil
}

func QuerySubject(store memoryReader, ctx context.Context, object graph.Entity, relation graph.Relation, topK int) ([]*Memory, error) {
	const query = `
		SELECT node.entity, edge.source_message_id, edge.update_at, edge.weight
		FROM edge
		JOIN node ON node.id = edge.from_id
		WHERE edge.to_id = ? AND edge.relation = ?
	` + topKClause

	objectNode, err := queryNodeByName(ctx, store, object)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, objectNode.ID, relation, topK)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var matches []*Memory
	for rows.Next() {
		match := Memory{Relation: relation, Object: objectNode.Entity}
		if err := rows.Scan(&match.Subject, &match.SourceMessageID, &match.Time, &match.Weight); err != nil {
			return nil, err
		}
		matches = append(matches, &match)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return matches, nil
}

func QueryIncoming(store memoryReader, ctx context.Context, object graph.Entity, topK int) ([]*Memory, error) {
	const query = `
		SELECT node.entity, edge.relation, edge.source_message_id, edge.update_at, edge.weight
		FROM edge
		JOIN node ON node.id = edge.from_id
		WHERE edge.to_id = ?
	` + topKClause

	objectNode, err := queryNodeByName(ctx, store, object)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, objectNode.ID, topK)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var matches []*Memory
	for rows.Next() {
		match := Memory{Object: objectNode.Entity}
		if err := rows.Scan(&match.Subject, &match.Relation, &match.SourceMessageID, &match.Time, &match.Weight); err != nil {
			return nil, err
		}
		matches = append(matches, &match)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return matches, nil
}

func QueryBetween(store memoryReader, ctx context.Context, subject, object graph.Entity, topK int) ([]*Memory, error) {
	const query = `
		SELECT edge.relation, edge.source_message_id, edge.update_at, edge.weight
		FROM edge
		WHERE edge.from_id = ? AND edge.to_id = ?
	` + topKClause

	subjectNode, err := queryNodeByName(ctx, store, subject)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	objectNode, err := queryNodeByName(ctx, store, object)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := store.QueryContext(ctx, query, subjectNode.ID, objectNode.ID, topK)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var matches []*Memory
	for rows.Next() {
		match := Memory{Subject: subjectNode.Entity, Object: objectNode.Entity}
		if err := rows.Scan(&match.Relation, &match.SourceMessageID, &match.Time, &match.Weight); err != nil {
			return nil, err
		}
		matches = append(matches, &match)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return matches, nil
}
