package api

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"gomory/internal/llm"
	"gomory/internal/memory"
	"gomory/internal/storage/sqlite"
	"log"
	"os"

	"github.com/openai/openai-go/v3"
)

func (g *Gomory) Start(ctx context.Context) error {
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
	llmClient, err := llm.NewClient(os.Getenv("OPENAI_API_KEY"), os.Getenv("OPENAI_BASE_URL"), os.Getenv("OPENAI_MODEL"))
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
