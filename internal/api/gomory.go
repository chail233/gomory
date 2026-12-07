package api

import (
	"gomory/internal/graph"
	"gomory/internal/llm"
	"gomory/internal/memory"
	"gomory/internal/storage/sqlite"

	_ "modernc.org/sqlite"
)

type Gomory struct {
	languageClient llm.Completer
	store          *sqlite.Store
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

type ExistingMemoryFact struct {
	EdgeID int `json:"edge_id"`
	memory.Memory
}

type UpdateInput struct {
	ExistingMemories []ExistingMemoryFact `json:"existing_memories"`
	NewMemories      []memory.Memory      `json:"new_memories"`
}

type UpdateChoice struct {
	OldEdgeID    int `json:"old_edge_id"`
	NewFactIndex int `json:"new_fact_index"`
}

type UpdateOutput struct {
	Updates          []UpdateChoice `json:"updates"`
	DiscardedIndices []int          `json:"discarded_indices"`
}

func NewGomoryService() *Gomory {
	return &Gomory{}
}
