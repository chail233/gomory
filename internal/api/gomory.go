package api

import (
	"gomory/internal/graph"
	"gomory/internal/llm"
	"gomory/internal/memory"
	"gomory/internal/storage/sqlite"

	_ "modernc.org/sqlite"
)

type Gomory struct {
	languageClient *llm.Client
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

func NewGomoryService() *Gomory {
	return &Gomory{}
}
