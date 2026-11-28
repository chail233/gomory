package llm

import (
	"context"
	"errors"
	"fmt"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

type Interface interface {
	CompleteMessages(ctx context.Context, messages []openai.ChatCompletionMessageParamUnion, model string) (string, error)
}

type Client struct {
	client openai.Client
}

func NewClient(apiKey string, baseURL string) *Client {
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
		option.WithBaseURL(baseURL),
	}
	return &Client{
		client: openai.NewClient(opts...),
	}
}

func (c *Client) CompleteMessages(ctx context.Context, messages []openai.ChatCompletionMessageParamUnion, model string) (string, error) {
	resp, err := c.client.Chat.Completions.New(ctx, openai.ChatCompletionNewParams{
		Model:    model,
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
