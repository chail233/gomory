package api

import (
	"cmp"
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
	"time"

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
		db.Close()
		return err
	}
	// A previous worker must stop before this instance switches stores or settings.
	if err := g.Close(); err != nil {
		db.Close()
		return err
	}
	g.stopForgetting = nil
	g.config = config.GomoryConfig
	g.languageClient = llmClient
	g.store = store
	g.startForgetting(ctx)
	log.Println("Gomory started")
	return nil
}

func (g *Gomory) Close() error {
	if g.stopForgetting != nil {
		g.stopForgetting()
	}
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

	// Keep the candidate snapshot valid through planning and commit.
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	changes, err := g.planChanges(ctx, history, newMemories)
	if err != nil {
		return err
	}
	changes.ReinforcementRate = g.config.ReinforcementRate
	changes.HalfLifeSeconds = g.config.halfLifeSeconds()
	return memory.ApplyMemoryChanges(g.store, ctx, history, changes)
}

func (g *Gomory) Query(ctx context.Context, query string) (QueryOutput, error) {
	var queries []QueryInput
	err := json.Unmarshal([]byte(query), &queries)
	if err != nil {
		return QueryOutput{}, err
	}
	tx, err := g.store.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return QueryOutput{}, err
	}
	defer tx.Rollback()

	res := QueryOutput{Memories: []memory.Memory{}}
	opts := memory.QueryOptions{
		TopK:  cmp.Or(g.config.TopK, DefaultTopK),
		Decay: memory.DecayContext{Now: time.Now().Unix(), HalfLifeSeconds: g.config.halfLifeSeconds()},
	}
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
			matches, err = memory.QueryBetween(tx, ctx, queryInput.Subject, queryInput.Object, opts)
		case hasSubject && hasRelation:
			matches, err = memory.QueryObject(tx, ctx, queryInput.Subject, queryInput.Relation, opts)
		case hasObject && hasRelation:
			matches, err = memory.QuerySubject(tx, ctx, queryInput.Object, queryInput.Relation, opts)
		case hasSubject:
			matches, err = memory.QueryOutgoing(tx, ctx, queryInput.Subject, opts)
		default:
			matches, err = memory.QueryIncoming(tx, ctx, queryInput.Object, opts)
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

	messages, err := memory.QuerySourceMessages(tx, ctx, sourceIDs)
	if err != nil {
		return QueryOutput{}, fmt.Errorf("query source messages: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return QueryOutput{}, err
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
