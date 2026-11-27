package memory

import (
	"context"
	"database/sql"
	"errors"
	"gomory/internal/graph"
	"gomory/internal/storage/sqlite"
	"time"
)

type Memory struct {
	Subject         graph.Entity
	Relation        graph.Relation
	Object          graph.Entity
	SourceMessageID int
}

func NewMemory(subject graph.Entity, relation graph.Relation, object graph.Entity, sourceMessageID int) *Memory {
	return &Memory{Subject: subject, Relation: relation, Object: object, SourceMessageID: sourceMessageID}
}

func AddMemory(ctx context.Context, mem *Memory) error {
	fromNodeID := -1
	fromNode, err := sqlite.StoreInstance.QueryNodeByEntity(ctx, mem.Subject)
	if errors.Is(err, sql.ErrNoRows) {
		fromNodeID, err = sqlite.StoreInstance.InsertNode(ctx, mem.Subject)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if fromNodeID == -1 {
		fromNodeID = fromNode.ID
	}
	toNodeID := -1
	toNode, err := sqlite.StoreInstance.QueryNodeByEntity(ctx, mem.Object)
	if errors.Is(err, sql.ErrNoRows) {
		toNodeID, err = sqlite.StoreInstance.InsertNode(ctx, mem.Object)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if toNodeID == -1 {
		toNodeID = toNode.ID
	}
	if exist, err := sqlite.StoreInstance.ExistEdge(ctx, fromNodeID, toNodeID, mem.Relation); err != nil {
		return err
	} else if !exist {
		_, err = sqlite.StoreInstance.InsertEdge(ctx, fromNodeID, toNodeID, mem.Relation, time.Now().Unix(), mem.SourceMessageID)
		if err != nil {
			return err
		}
	}
	return nil
}
