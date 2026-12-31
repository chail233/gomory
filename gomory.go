// Package gomory provides an embedded, SQLite-backed memory service.
package gomory

import (
	"github.com/chail233/gomory/internal/api"
	"github.com/chail233/gomory/internal/llm"
	"github.com/chail233/gomory/internal/llm/openai"
)

// Gomory stores and retrieves memories. Close it after use.
type Gomory = api.Gomory

// Completer is the model interface accepted by StartWithModel.
type Completer = llm.Completer

// Message contains the role and text of a message sent to a Completer.
type Message = openai.Message

// New creates an unstarted service. Call Start, StartWithPaths or
// StartWithModel before using Push, Query or Handler.
func New() *Gomory {
	return api.NewGomoryService()
}
