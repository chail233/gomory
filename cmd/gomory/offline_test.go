package main

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"gomory/internal/api"
	"gomory/internal/llm"
)

func TestPushAndQueryOffline(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() {
		log.SetOutput(previous)
		if strings.Contains(logs.String(), "PRIVATE_") || strings.Contains(logs.String(), "小林") {
			t.Error("日志包含请求或模型原文")
		}
	})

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
			if req.Messages[len(req.Messages)-1].Content == "PRIVATE_INPUT" {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","refusal":"PRIVATE_REFUSAL"}}]}`)
				return
			}
			content = `[{"subject":"小林","relation":"使用","object":"Go"},
				{"subject":"小林","relation":"PRIVATE_RELATION","object":"Go"}]`
		case llm.GetUpdatePrompt:
			var plan api.UpdateInput
			if err := json.Unmarshal([]byte(req.Messages[len(req.Messages)-1].Content), &plan, json.RejectUnknownMembers(true)); err != nil {
				http.Error(w, "invalid update input", http.StatusBadRequest)
				return
			}
			if len(plan.RelatedMemories) == 0 {
				content = `{"actions":[{"action":"ADD","subject":"小林","relation":"使用","object":"Go"}],"merges":[]}`
			} else if len(plan.RelatedMemories) == 1 && plan.RelatedMemories[0].EdgeID != nil {
				content = fmt.Sprintf(`{"actions":[{"action":"REINFORCE","edge_id":%d}],"merges":[]}`, *plan.RelatedMemories[0].EdgeID)
			} else {
				http.Error(w, "unexpected candidates", http.StatusBadRequest)
				return
			}
		default:
			http.Error(w, "unexpected prompt", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}]}`, content)
	}))
	t.Cleanup(model.Close)

	t.Chdir(t.TempDir())
	config, err := json.Marshal(api.Config{
		BaseURL: model.URL + "/v1", APIKey: "offline", Model: "test",
		GomoryConfig: api.GomoryConfig{ReinforcementRate: 0.1},
	})
	if err != nil {
		t.Fatalf("编码测试配置失败 (%T)", err)
	}
	if err := os.WriteFile("config.json", config, 0o600); err != nil {
		t.Fatalf("写入测试配置失败 (%T)", err)
	}

	ctx := t.Context()
	server := startServer(t, ctx)
	const source = "小林使用 Go 编写服务。"
	post(t, ctx, server.URL+"/push", source)
	point := testPoint{Name: "离线读写", Query: []api.QueryInput{
		{Subject: "小林", Relation: "使用"},
		{Relation: "PRIVATE_QUERY"},
		{Subject: "PRIVATE_SUBJECT", Relation: "PRIVATE_RELATION"},
	}}
	result := query(t, ctx, server.URL+"/query", point)
	checkResult(t, point, result)
	if len(result.Memories) != 1 || len(result.Messages) != 1 || result.Messages[0].Content != source {
		t.Fatal("查询结果数量或原文不符合预期")
	}
	mem := result.Memories[0]
	if mem.Weight != 0.5 {
		t.Fatalf("查询返回的默认边权是 %v，预期为 0.5", mem.Weight)
	}
	if mem.Subject != "小林" || mem.Relation != "使用" || mem.Object != "Go" {
		t.Fatal("返回的记忆不符合预期")
	}

	post(t, ctx, server.URL+"/push", "小林今天又用 Go 写了一个服务。")
	again := query(t, ctx, server.URL+"/query", point)
	if len(again.Memories) != 1 || again.Memories[0].Weight != 0.55 ||
		again.Memories[0].Time != mem.Time || again.Memories[0].SourceMessageID != mem.SourceMessageID ||
		len(again.Messages) != 1 || again.Messages[0].Content != source {
		t.Fatal("再次确认应只增强记忆，保留原文和事实时间")
	}

	w := httptest.NewRecorder()
	handlePush(w, httptest.NewRequest(http.MethodPost, "/push", strings.NewReader("PRIVATE_INPUT")))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "PRIVATE_") {
		t.Error("模型拒绝时应返回通用错误")
	}
}
