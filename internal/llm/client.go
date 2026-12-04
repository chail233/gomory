package llm

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

type Completer interface {
	CompleteMessages(ctx context.Context, messages []openai.ChatCompletionMessageParamUnion) (string, error)
}

type Client struct {
	client openai.Client
	model  string
}

func NewClient(baseURL string, apiKey string, model string) (*Client, error) {
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
		option.WithBaseURL(baseURL),
	}
	if apiKey == "" {
		return nil, errors.New("llm: api key is required")
	}
	if baseURL == "" {
		return nil, errors.New("llm: base url is required")
	}
	if model == "" {
		return nil, errors.New("llm: model is required")
	}
	log.Println("Created new OpenAI client")
	return &Client{
		client: openai.NewClient(opts...),
		model:  model,
	}, nil
}

func (c *Client) CompleteMessages(ctx context.Context, messages []openai.ChatCompletionMessageParamUnion) (string, error) {
	resp, err := c.client.Chat.Completions.New(ctx, openai.ChatCompletionNewParams{
		Model:    c.model,
		Messages: messages,
	})
	if err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", errors.New("llm: completion returned no choices")
	}

	choice := resp.Choices[0]
	if choice.Message.Refusal != "" {
		return "", fmt.Errorf("llm: model refused the request: %s", choice.Message.Refusal)
	}
	return choice.Message.Content, nil
}
