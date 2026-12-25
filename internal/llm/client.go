package llm

import (
	"context"

	"gomory/internal/llm/openai"
)

type Completer interface {
	CompleteMessages(ctx context.Context, messages []openai.Message) (string, error)
}
