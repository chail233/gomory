package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/chail233/gomory/internal/llm"
	"github.com/chail233/gomory/internal/llm/openai"
	"github.com/chail233/gomory/internal/memory"
	"github.com/chail233/gomory/internal/storage/sqlite"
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
	return g.StartWithConfig(ctx, dataDir, config)
}

// StartWithConfig uses the built-in model client without reading or creating config.json.
func (g *Gomory) StartWithConfig(ctx context.Context, dataDir string, config Config) error {
	client, err := openai.NewOpenAIClient(config.BaseURL, config.APIKey, config.Model)
	if err != nil {
		return err
	}
	return g.StartWithModelAndConfig(ctx, dataDir, client, config.GomoryConfig)
}

// StartWithModel opens dataDir/gomory.db with the default memory settings,
// including automatic forgetting. It does not read or create config.json.
// The caller owns the model and must support concurrent calls to it.
func (g *Gomory) StartWithModel(ctx context.Context, dataDir string, model llm.Completer) error {
	return g.StartWithModelAndConfig(ctx, dataDir, model, DefaultGomoryConfig())
}

// StartWithModelAndConfig opens dataDir/gomory.db with a caller-owned model
// and a copy of config. It does not read or create config.json.
// Zero TopK, HalfLifeDays and ForgettingIntervalHours use their defaults.
// All other values, including false and zero, are used as supplied.
func (g *Gomory) StartWithModelAndConfig(ctx context.Context, dataDir string, model llm.Completer, config GomoryConfig) error {
	if model == nil {
		return errors.New("gomory: model is required")
	}
	config.TopK = cmp.Or(config.TopK, DefaultTopK)
	config.HalfLifeDays = cmp.Or(config.HalfLifeDays, DefaultHalfLifeDays)
	config.ForgettingIntervalHours = cmp.Or(config.ForgettingIntervalHours, DefaultForgettingIntervalHours)
	if err := config.validate(); err != nil {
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
	if err := store.Init(ctx); err != nil {
		db.Close()
		return err
	}
	return g.StartWith(ctx, config, store, model)
}

// StartWith takes ownership of an initialized store and uses the supplied model.
func (g *Gomory) StartWith(ctx context.Context, config GomoryConfig, store *sqlite.Store, client llm.Completer) error {
	// A previous worker must stop before this instance switches stores or settings.
	if err := g.Close(); err != nil {
		store.Close()
		return err
	}
	g.stopForgetting = nil
	g.config = config
	g.languageClient = client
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
	messages := []openai.Message{
		openai.SystemMessage(llm.GetMemoryPrompt),
		openai.SystemMessage(memory.GetEntityTypes()),
		openai.SystemMessage(memory.GetRelations()),
		openai.UserMessage(history),
	}
	response, err := g.languageClient.CompleteMessages(ctx, messages)
	if err != nil {
		return err
	}
	newMemories, types, err := decodeExtraction(response)
	if err != nil {
		return err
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

	if err := memory.FilterEntityTypes(ctx, g.store, types); err != nil {
		return err
	}
	newMemories = slices.DeleteFunc(newMemories, func(m memory.Memory) bool {
		return types[m.Subject] == "" || types[m.Object] == ""
	})
	if len(newMemories) == 0 {
		return nil
	}
	changes, err := g.planChanges(ctx, history, newMemories, types)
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
