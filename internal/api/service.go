package api

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"gomory/internal/graph"
	"gomory/internal/llm"
	"gomory/internal/memory"
	"gomory/internal/storage/sqlite"
	"log"
	"strings"

	"github.com/openai/openai-go/v3"
)

func (g *Gomory) Start(ctx context.Context) error {
	config, err := LoadConfig()
	if err != nil {
		return err
	}

	db, err := sql.Open("sqlite", "file:gomory.db?_pragma=foreign_keys(1)")
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	store := sqlite.NewStore(db)
	err = store.Init(ctx)
	if err != nil {
		db.Close()
		return err
	}

	llmClient, err := llm.NewClient(config.BaseURL, config.APIKey, config.Model)
	if err != nil {
		return err
	}
	g.languageClient = llmClient
	g.store = store
	log.Println("Gomory started")
	return nil
}

func (g *Gomory) Push(ctx context.Context, history string) error {
	messages := []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(llm.GetMemoryPrompt),
		openai.SystemMessage(memory.GetRelations()),
		openai.UserMessage(history),
	}
	response, err := g.languageClient.CompleteMessages(ctx, messages)
	if err != nil {
		return err
	}
	var mems []memory.Memory
	err = json.Unmarshal([]byte(response), &mems)
	if err != nil {
		return err
	}
	sourceID, err := memory.InsertSourceMessage(g.store, ctx, history)
	if err != nil {
		return err
	}

	var pendingEntity []graph.Entity
	for _, mem := range mems {
		if !memory.InRelations(mem.Relation) {
			log.Println("relation not in relations:", mem.Relation)
			continue
		}
		if mem.Subject == "" || mem.Relation == "" || mem.Object == "" {
			log.Println("memory missing subject, relation, or object")
			continue
		}
		newMem := memory.NewMemory(mem.Subject, mem.Relation, mem.Object, sourceID)
		err := memory.AddMemory(g.store, ctx, newMem)
		if err != nil {
			return err
		}
		pendingEntity = append(pendingEntity, mem.Subject, mem.Object)
	}

	return g.mergeRelatedEntities(ctx, history, pendingEntity)
}

func (g *Gomory) mergeRelatedEntities(ctx context.Context, history string, pendingEntities []graph.Entity) error {
	queried := make(map[graph.Entity]struct{}, len(pendingEntities))
	seenMemories := make(map[memory.Memory]struct{})
	candidates := make(map[graph.Entity]struct{})
	var mergeInfo []memory.Memory
	for _, entity := range pendingEntities {
		if _, ok := queried[entity]; ok {
			continue
		}
		queried[entity] = struct{}{}

		outgoing, err := memory.QueryOutgoing(g.store, ctx, entity)
		if err != nil {
			return fmt.Errorf("query outgoing memories for %q: %w", entity, err)
		}
		incoming, err := memory.QueryIncoming(g.store, ctx, entity)
		if err != nil {
			return fmt.Errorf("query incoming memories for %q: %w", entity, err)
		}
		for _, match := range append(outgoing, incoming...) {
			if _, ok := seenMemories[*match]; ok {
				continue
			}
			seenMemories[*match] = struct{}{}
			mergeInfo = append(mergeInfo, *match)
			candidates[match.Subject] = struct{}{}
			candidates[match.Object] = struct{}{}
		}
	}
	if len(candidates) < 2 {
		return nil
	}

	payload, err := json.Marshal(struct {
		History  string          `json:"history"`
		Memories []memory.Memory `json:"memories"`
	}{History: history, Memories: mergeInfo})
	if err != nil {
		return fmt.Errorf("encode entity merge input: %w", err)
	}
	response, err := g.languageClient.CompleteMessages(ctx, []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(llm.GetMergePrompt),
		openai.UserMessage(string(payload)),
	})
	if err != nil {
		return fmt.Errorf("request entity merge groups: %w", err)
	}

	var groups [][]graph.Entity
	if err := json.Unmarshal([]byte(response), &groups); err != nil {
		return fmt.Errorf("decode entity merge groups: %w", err)
	}
	seenEntities := make(map[graph.Entity]struct{})
	for i, group := range groups {
		if len(group) < 2 {
			return fmt.Errorf("entity merge group %d needs at least two names", i+1)
		}
		for _, entity := range group {
			if _, ok := candidates[entity]; !ok || strings.TrimSpace(string(entity)) == "" {
				return fmt.Errorf("entity merge group %d contains invalid candidate %q", i+1, entity)
			}
			if _, ok := seenEntities[entity]; ok {
				return fmt.Errorf("entity %q appears more than once in merge groups", entity)
			}
			seenEntities[entity] = struct{}{}
		}
	}

	for _, group := range groups {
		target := group[0]
		for _, source := range group[1:] {
			if _, err := memory.MergeEntity(g.store, ctx, target, source); err != nil {
				return fmt.Errorf("merge entity %q into %q: %w", source, target, err)
			}
		}
	}
	return nil
}

func (g *Gomory) Query(ctx context.Context, query string) (QueryOutput, error) {
	var queries []QueryInput
	err := json.Unmarshal([]byte(query), &queries)
	if err != nil {
		return QueryOutput{}, err
	}
	res := QueryOutput{Memories: []memory.Memory{}}
	seenSourceIDs := make(map[int]struct{})
	var sourceIDs []int
	for i, queryInput := range queries {
		hasSubject := queryInput.Subject != ""
		hasRelation := queryInput.Relation != ""
		hasObject := queryInput.Object != ""
		if (hasSubject && hasRelation && hasObject) || (!hasSubject && !hasObject) {
			log.Printf("Skip query: %v", queryInput)
			continue
		}
		if hasRelation && !memory.InRelations(queryInput.Relation) {
			log.Printf("Skip query: %v", queryInput)
			continue
		}

		var matches []*memory.Memory
		var err error
		switch {
		case hasSubject && hasObject:
			matches, err = memory.QueryBetween(g.store, ctx, queryInput.Subject, queryInput.Object)
		case hasSubject && hasRelation:
			matches, err = memory.QueryObject(g.store, ctx, queryInput.Subject, queryInput.Relation)
		case hasObject && hasRelation:
			matches, err = memory.QuerySubject(g.store, ctx, queryInput.Object, queryInput.Relation)
		case hasSubject:
			matches, err = memory.QueryOutgoing(g.store, ctx, queryInput.Subject)
		default:
			matches, err = memory.QueryIncoming(g.store, ctx, queryInput.Object)
		}
		if err != nil {
			return QueryOutput{}, fmt.Errorf("query %d: %w", i+1, err)
		}
		for _, match := range matches {
			res.Memories = append(res.Memories, *match)
			if _, seen := seenSourceIDs[match.SourceMessageID]; !seen {
				seenSourceIDs[match.SourceMessageID] = struct{}{}
				sourceIDs = append(sourceIDs, match.SourceMessageID)
			}
		}
	}

	messages, err := memory.QuerySourceMessages(g.store, ctx, sourceIDs)
	if err != nil {
		return QueryOutput{}, fmt.Errorf("query source messages: %w", err)
	}
	res.Messages = make([]SourceMessage, 0, len(sourceIDs))
	for _, id := range sourceIDs {
		content, ok := messages[id]
		if !ok {
			return QueryOutput{}, fmt.Errorf("query source message %d: %w", id, sql.ErrNoRows)
		}
		res.Messages = append(res.Messages, SourceMessage{ID: id, Content: content})
	}
	return res, nil
}
