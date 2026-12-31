package llm

import (
	"context"

	"github.com/chail233/gomory/internal/llm/openai"
)

type Completer interface {
	CompleteMessages(ctx context.Context, messages []openai.Message) (string, error)
}
