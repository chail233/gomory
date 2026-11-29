package api

import (
	"gomory/internal/llm"
	"gomory/internal/storage/sqlite"

	_ "modernc.org/sqlite"
)

type Gomory struct {
	languageClient *llm.Client
	store          *sqlite.Store
}

func NewGomoryService() *Gomory {
	return &Gomory{}
}
