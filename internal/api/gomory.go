package api

import (
	"gomory/internal/graph"
	"gomory/internal/llm"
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

func NewGomoryService() *Gomory {
	return &Gomory{}
}
