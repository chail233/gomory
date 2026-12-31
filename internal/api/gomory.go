package api

import (
	"sync"

	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/llm"
	"github.com/chail233/gomory/internal/memory"
	"github.com/chail233/gomory/internal/storage/sqlite"

	_ "modernc.org/sqlite"
)

type Gomory struct {
	config         GomoryConfig
	languageClient llm.Completer
	store          *sqlite.Store
	writeMu        sync.Mutex
	stopForgetting func()
}

type QueryInput struct {
	Subject  graph.Entity   `json:"subject"`
	Relation graph.Relation `json:"relation"`
	Object   graph.Entity   `json:"object"`
}

type SourceMessage struct {
	Content string `json:"content"`
	ID      int    `json:"id"`
}

type QueryOutput struct {
	Memories []memory.Memory `json:"memories"`
	Messages []SourceMessage `json:"messages"`
}

// MemoryFact contains only the model-facing triple and an optional candidate ID.
type MemoryFact struct {
	EdgeID   *int           `json:"edge_id,omitempty"`
	Subject  graph.Entity   `json:"subject,omitempty"`
	Relation graph.Relation `json:"relation,omitempty"`
	Object   graph.Entity   `json:"object,omitempty"`
}

type UpdateInput struct {
	Types           map[graph.Entity]graph.EntityType `json:"entity_types"`
	History         string                            `json:"history"`
	NewMemories     []MemoryFact                      `json:"new_memories"`
	RelatedMemories []MemoryFact                      `json:"related_memories"`
}

type MemoryAction struct {
	Action string `json:"action"`
	MemoryFact
}

type MemoryPlan struct {
	Actions []MemoryAction       `json:"actions"`
	Merges  []memory.EntityMerge `json:"merges"`
}

func NewGomoryService() *Gomory {
	return &Gomory{}
}
