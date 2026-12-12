package main

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"gomory/internal/api"
	"gomory/internal/llm"
)

func TestPushAndQueryOffline(t *testing.T) {
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.UnmarshalRead(r.Body, &req); err != nil || len(req.Messages) == 0 {
			http.Error(w, "invalid chat request", http.StatusBadRequest)
			return
		}
		var content string
		switch req.Messages[0].Content {
		case llm.GetMemoryPrompt:
			content = `[{"subject":"小林","relation":"使用","object":"Go"}]`
		case llm.GetUpdatePrompt:
			content = `{"updates":[],"discarded_indices":[]}`
		case llm.GetMergePrompt:
			content = `[]`
		default:
			http.Error(w, "unexpected prompt", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}]}`, content)
	}))
	t.Cleanup(model.Close)

	t.Chdir(t.TempDir())
	config, err := json.Marshal(api.Config{BaseURL: model.URL + "/v1", APIKey: "offline", Model: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("config.json", config, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	server := startServer(t, ctx)
	const source = "小林使用 Go 编写服务。"
	post(t, ctx, server.URL+"/push", source)
	point := testPoint{Name: "离线读写", Query: []api.QueryInput{{Subject: "小林", Relation: "使用"}}}
	result := query(t, ctx, server.URL+"/query", point)
	checkResult(t, point, result)
	if len(result.Memories) != 1 || len(result.Messages) != 1 || result.Messages[0].Content != source {
		t.Fatalf("unexpected query result: %+v", result)
	}
	mem := result.Memories[0]
	if mem.Subject != "小林" || mem.Relation != "使用" || mem.Object != "Go" {
		t.Fatalf("unexpected memory: %+v", mem)
	}
}
