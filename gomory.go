// Package gomory provides an embedded, SQLite-backed memory service.
package gomory

import (
	"context"

	"github.com/chail233/gomory/internal/api"
	"github.com/chail233/gomory/internal/export"
	"github.com/chail233/gomory/internal/llm"
	"github.com/chail233/gomory/internal/llm/openai"
)

// Gomory stores and retrieves memories. Close it after use.
type Gomory = api.Gomory

// GomoryConfig controls recall, reinforcement, decay and automatic forgetting.
// Start with DefaultGomoryConfig to override only selected settings.
type GomoryConfig = api.GomoryConfig

// Config combines the built-in client's BaseURL, APIKey and Model with GomoryConfig.
type Config = api.Config

// DefaultGomoryConfig returns a fresh set of memory settings, including
// automatic forgetting on startup and every 24 hours.
func DefaultGomoryConfig() GomoryConfig {
	return api.DefaultGomoryConfig()
}

// Completer is the model interface accepted by StartWithModel and StartWithModelAndConfig.
type Completer = llm.Completer

// Message contains the role and text of a message sent to a Completer.
type Message = openai.Message

// New creates an unstarted service. Call Start or a StartWith... method
// before using Push, Query or Handler.
func New() *Gomory {
	return api.NewGomoryService()
}

// ExportHTML writes a self-contained graph of dataDir/gomory.db to an .html file.
// It reads the existing database without starting the service, running migrations
// or triggering automatic forgetting. The graph omits source messages.
func ExportHTML(ctx context.Context, dataDir, output string) error {
	return export.HTML(ctx, dataDir, output)
}
