package integration

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"testing"
	"time"

	"gomory/internal/api"

	"github.com/openai/openai-go/v3"
)

type concurrentModel struct {
	firstPlanning   chan struct{}
	secondExtracted chan struct{}
	releaseFirst    chan struct{}
}

func (m *concurrentModel) CompleteMessages(ctx context.Context, messages []openai.ChatCompletionMessageParamUnion) (string, error) {
	content := messages[len(messages)-1].OfUser.Content.OfString.Value
	const facts = `{"entities":[{"id":1,"name":"D","type":"Person"},{"id":2,"name":"E","type":"Technology"}],
		"memories":[{"subject":1,"relation":"使用","object":2}]}`
	switch content {
	case "first":
		return facts, nil
	case "second":
		close(m.secondExtracted)
		return facts, nil
	}

	var input api.UpdateInput
	if err := json.Unmarshal([]byte(content), &input); err != nil {
		return "", err
	}
	if input.History == "first" {
		close(m.firstPlanning)
		select {
		case <-m.releaseFirst:
			return `{"actions":[{"action":"ADD","subject":"D","relation":"使用","object":"E"}],"merges":[]}`, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if len(input.RelatedMemories) != 1 || input.RelatedMemories[0].Object != "E" {
		return "", fmt.Errorf("second plan did not see the first commit")
	}
	return `{"actions":[],"merges":[]}`, nil
}

func TestConcurrentPushPlansAfterPreviousCommit(t *testing.T) {
	model := &concurrentModel{
		firstPlanning:   make(chan struct{}),
		secondExtracted: make(chan struct{}),
		releaseFirst:    make(chan struct{}),
	}
	store := seededStore(t)
	g := startService(t, store, model, api.GomoryConfig{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- g.Push(ctx, "first") }()
	select {
	case <-model.firstPlanning:
	case <-ctx.Done():
		t.Fatal("first push did not reach planning")
	}
	go func() { done <- g.Push(ctx, "second") }()
	select {
	case <-model.secondExtracted:
	case <-ctx.Done():
		t.Fatal("second extraction blocked during planning")
	}

	result, err := g.Query(ctx, `[{"subject":"A"}]`)
	if err != nil || len(result.Memories) != 4 {
		t.Fatalf("query failed during planning: %v", err)
	}
	close(model.releaseFirst)
	for range 2 {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-ctx.Done():
			t.Fatal("concurrent pushes did not finish")
		}
	}
}

func TestQueryDuringSourceCleanup(t *testing.T) {
	store := seededStore(t)
	g := startService(t, store, nil, api.GomoryConfig{})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		for range 20 {
			// Move all four edges to a new source, retiring the previous one.
			_, err := store.ExecContext(ctx, `
				INSERT INTO source_message (message) VALUES ('next');
				UPDATE edge SET source_message_id = last_insert_rowid()
			`)
			if err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for range 20 {
		result, err := g.Query(ctx, `[{"subject":"A","object":"B"},{"object":"C"}]`)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Memories) != 4 || len(result.Messages) != 1 {
			t.Fatal("query mixed different snapshots")
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	checkSources(t, store, "next")
}
