package api

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"gomory/internal/llm"
	"gomory/internal/memory"
	"gomory/internal/storage/sqlite"
	"log"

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
	}
	return nil
}

func (g *Gomory) Query(ctx context.Context, query string) ([]memory.Memory, error) {
	var queries []QueryInput
	err := json.Unmarshal([]byte(query), &queries)
	if err != nil {
		return nil, err
	}
	var res []memory.Memory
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
			return nil, fmt.Errorf("query %d: %w", i+1, err)
		}
		for _, match := range matches {
			res = append(res, *match)
		}
	}
	return res, nil
}
