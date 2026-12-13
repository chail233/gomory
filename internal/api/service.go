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
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/openai/openai-go/v3"
)

const DefaultDataDir = "."

func (g *Gomory) Start(ctx context.Context) error {
	return g.StartWithPaths(ctx, DefaultConfigPath, DefaultDataDir)
}

func (g *Gomory) StartWithPaths(ctx context.Context, configPath, dataDir string) error {
	config, err := loadConfig(configPath)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	dsn := url.URL{
		Scheme:   "file",
		OmitHost: true,
		Path:     filepath.ToSlash(filepath.Join(dataDir, "gomory.db")),
		RawQuery: "_pragma=foreign_keys(1)",
	}
	db, err := sql.Open("sqlite", dsn.String())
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

func (g *Gomory) Close() error {
	if g.store == nil {
		return nil
	}
	return g.store.Close()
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
	newMemories := make([]memory.Memory, 0, len(mems))
	for _, mem := range mems {
		subject := graph.Entity(strings.TrimSpace(string(mem.Subject)))
		object := graph.Entity(strings.TrimSpace(string(mem.Object)))
		if subject == "" || mem.Relation == "" || object == "" {
			log.Println("memory missing subject, relation, or object")
			continue
		}
		if !memory.InRelations(mem.Relation) {
			log.Println("Skip memory: unsupported relation")
			continue
		}
		newMemories = append(newMemories, memory.Memory{Subject: subject, Relation: mem.Relation, Object: object})
	}
	if len(newMemories) == 0 {
		return nil
	}

	changes, err := g.planUpdates(ctx, history, newMemories)
	if err != nil {
		return err
	}
	if err := memory.ApplyMemoryChanges(g.store, ctx, history, changes); err != nil {
		return err
	}

	var pendingEntities []graph.Entity
	for _, update := range changes.Updates {
		pendingEntities = append(pendingEntities, update.Replacement.Subject, update.Replacement.Object)
	}
	for _, addition := range changes.Additions {
		pendingEntities = append(pendingEntities, addition.Subject, addition.Object)
	}
	return g.mergeRelatedEntities(ctx, history, pendingEntities)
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
			log.Printf("Skip query %d: invalid field combination", i+1)
			continue
		}
		if hasRelation && !memory.InRelations(queryInput.Relation) {
			log.Printf("Skip query %d: unsupported relation", i+1)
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
