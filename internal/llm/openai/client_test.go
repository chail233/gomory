package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCompleteMessages(t *testing.T) {
	messages := []Message{SystemMessage("规则"), UserMessage("问题"), AssistantMessage("答案"), UserMessage("继续")}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.RequestURI() != "/proxy/v1/chat/completions?version=1" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("incorrect request headers")
		}
		var req struct {
			Model    string
			Messages []Message
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "test-model" || !slices.Equal(req.Messages, messages) {
			t.Errorf("unexpected payload: %+v, %v", req, err)
		}
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"好","refusal":null}},{"message":{"content":"other"}}]}`)
	}))
	defer server.Close()
	client, err := NewOpenAIClient(server.URL+"/proxy/v1/?version=1", "test-key", "test-model")
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.CompleteMessages(t.Context(), messages)
	if err != nil || got != "好" || calls.Load() != 2 {
		t.Fatalf("got %q, %v after %d attempts", got, err, calls.Load())
	}
}

func TestHTTPFailures(t *testing.T) {
	for _, tc := range []struct {
		status   int
		attempts int32
	}{
		{401, 1}, {307, 1}, {503, 3}, {429, 3},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Location", "/other")
				w.Header().Set("Retry-After", "0")
				http.Error(w, "PRIVATE", tc.status)
			}))
			defer server.Close()
			client, err := NewOpenAIClient(server.URL, "key", "model")
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.CompleteMessages(t.Context(), []Message{UserMessage("PRIVATE")})
			var failure *HTTPError
			if !errors.As(err, &failure) || failure.StatusCode != tc.status || strings.Contains(err.Error(), "PRIVATE") || calls.Load() != tc.attempts {
				t.Fatalf("got %v after %d attempts", err, calls.Load())
			}
		})
	}
}

func TestInvalidCompletion(t *testing.T) {
	for _, body := range []string{
		`not JSON`, `{"choices":[]}`, `{"choices":[{"message":{"content":null}}]}`,
		strings.Repeat(" ", maxResponseBytes+1),
	} {
		if _, err := decodeCompletion(strings.NewReader(body)); err == nil {
			t.Error("accepted invalid response")
		}
	}
	_, err := decodeCompletion(strings.NewReader(`{"choices":[{"message":{"refusal":"PRIVATE","content":null}}]}`))
	if !errors.Is(err, ErrRefusal) || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("unexpected refusal: %v", err)
	}
}

func TestValidationAndCancellation(t *testing.T) {
	for _, tc := range [][3]string{
		{"relative", "key", "model"}, {"ftp://host", "key", "model"}, {"https://user:pass@host", "key", "model"},
		{"https://host", "", "model"}, {"https://host", "key", " "},
	} {
		if _, err := NewOpenAIClient(tc[0], tc[1], tc[2]); err == nil {
			t.Errorf("accepted invalid configuration %v", tc)
		}
	}
	client, err := NewOpenAIClient("https://example.invalid/v1", "key", "model")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CompleteMessages(t.Context(), nil); err == nil {
		t.Error("accepted empty messages")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.CompleteMessages(ctx, []Message{UserMessage("hello")}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestRetryDelay(t *testing.T) {
	resp := &http.Response{StatusCode: 503, Header: make(http.Header)}
	if delay, ok := retryDelay(resp, 1); !ok || delay != time.Second {
		t.Fatalf("unexpected backoff %v, %v", delay, ok)
	}
	resp.Header.Set("Retry-After", time.Now().Add(time.Minute).UTC().Format(http.TimeFormat))
	if _, ok := retryDelay(resp, 0); ok {
		t.Error("would retry before server permits it")
	}
}
