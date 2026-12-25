// Package openai implements non-streaming, text-only Chat Completions.
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxResponseBytes = 8 << 20
	maxRetries       = 2
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func SystemMessage(text string) Message    { return Message{Role: "system", Content: text} }
func UserMessage(text string) Message      { return Message{Role: "user", Content: text} }
func AssistantMessage(text string) Message { return Message{Role: "assistant", Content: text} }

var ErrRefusal = errors.New("openai: model refused the request")

// HTTPError omits the response body, which may contain private conversation data.
type HTTPError struct {
	StatusCode int
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("openai: chat completions returned HTTP %d", e.StatusCode)
}

type OpenAIClient struct {
	endpoint string
	apiKey   string
	model    string
	client   *http.Client
}

// NewOpenAIClient expects a base URL including any version prefix, e.g. https://api.openai.com/v1.
func NewOpenAIClient(baseURL, apiKey, model string) (*OpenAIClient, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("openai: invalid base URL")
	}
	if strings.TrimSpace(apiKey) == "" || strings.ContainsAny(apiKey, "\r\n") {
		return nil, errors.New("openai: invalid API key")
	}
	if strings.TrimSpace(model) == "" {
		return nil, errors.New("openai: model is required")
	}
	return &OpenAIClient{
		endpoint: u.JoinPath("chat/completions").String(),
		apiKey:   apiKey,
		model:    model,
		client: &http.Client{
			// Never forward a conversation to a redirect target.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// CompleteMessages returns the first choice. The two-minute limit includes retries.
func (c *OpenAIClient) CompleteMessages(ctx context.Context, messages []Message) (string, error) {
	if len(messages) == 0 {
		return "", errors.New("openai: messages are required")
	}
	body, err := json.Marshal(struct {
		Model    string    `json:"model"`
		Messages []Message `json:"messages"`
	}{c.model, messages})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.client.Do(req)
		if err != nil {
			// A failed connection may still have delivered the POST.
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", errors.New("openai: request failed")
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			defer resp.Body.Close()
			return decodeCompletion(resp.Body)
		}
		resp.Body.Close()
		delay, retry := retryDelay(resp, attempt)
		if !retry {
			return "", &HTTPError{StatusCode: resp.StatusCode}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(delay):
		}
	}
}

func retryDelay(resp *http.Response, attempt int) (time.Duration, bool) {
	code := resp.StatusCode
	if attempt >= maxRetries || (code != 408 && code != 409 && code != 429 && code < 500) {
		return 0, false
	}
	value := resp.Header.Get("Retry-After")
	if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 {
		if seconds > 30 {
			return 0, false
		}
		return time.Duration(seconds) * time.Second, true
	}
	if t, err := http.ParseTime(value); err == nil {
		wait := time.Until(t)
		return max(wait, 0), wait <= 30*time.Second
	}
	return 500 * time.Millisecond << attempt, true
}

func decodeCompletion(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxResponseBytes {
		return "", errors.New("openai: response too large")
	}
	var result struct {
		Choices []struct {
			Message struct {
				Content *string `json:"content"`
				Refusal string  `json:"refusal"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", errors.New("openai: invalid completion response")
	}
	if len(result.Choices) == 0 {
		return "", errors.New("openai: completion returned no choices")
	}
	message := result.Choices[0].Message
	if message.Refusal != "" {
		return "", ErrRefusal
	}
	if message.Content == nil {
		return "", errors.New("openai: completion has no text content")
	}
	return *message.Content, nil
}
