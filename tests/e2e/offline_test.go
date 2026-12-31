package e2e

import (
	"bytes"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chail233/gomory/internal/api"
	"github.com/chail233/gomory/internal/llm"
)

func offlineModel(t *testing.T) api.Config {
	t.Helper()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer offline" {
			http.Error(w, "unexpected model endpoint or credentials", http.StatusBadRequest)
			return
		}
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.UnmarshalRead(r.Body, &req); err != nil || req.Model != "test" || len(req.Messages) < 2 {
			http.Error(w, "invalid chat request", http.StatusBadRequest)
			return
		}
		if req.Messages[0].Role != "system" || req.Messages[len(req.Messages)-1].Role != "user" {
			http.Error(w, "invalid message roles", http.StatusBadRequest)
			return
		}
		input := req.Messages[len(req.Messages)-1].Content
		var content string
		switch req.Messages[0].Content {
		case llm.GetMemoryPrompt:
			if input == "PRIVATE_INPUT" {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","refusal":"PRIVATE_REFUSAL"}}]}`)
				return
			}
			content = `{"entities":[{"id":1,"name":"小林","type":"Person"},{"id":2,"name":"Go","type":"Technology"}],
		"memories":[{"subject":1,"relation":"使用","object":2},{"subject":1,"relation":"PRIVATE_RELATION","object":2}]}`
			if strings.Contains(input, "Rust") {
				content = `{"entities":[{"id":1,"name":"小林","type":"Person"},{"id":2,"name":"Rust","type":"Technology"}],
		"memories":[{"subject":1,"relation":"使用","object":2}]}`
			}
		case llm.GetUpdatePrompt:
			var plan api.UpdateInput
			if err := json.Unmarshal([]byte(input), &plan, json.RejectUnknownMembers(true)); err != nil || len(plan.NewMemories) != 1 {
				http.Error(w, "invalid update input", http.StatusBadRequest)
				return
			}
			fact := plan.NewMemories[0]
			content = fmt.Sprintf(`{"actions":[{"action":"ADD","subject":"小林","relation":"使用","object":%q}],"merges":[]}`, fact.Object)
			for _, old := range plan.RelatedMemories {
				if old.Subject == fact.Subject && old.Relation == fact.Relation && old.Object == fact.Object && old.EdgeID != nil {
					content = fmt.Sprintf(`{"actions":[{"action":"REINFORCE","edge_id":%d}],"merges":[]}`, *old.EdgeID)
					break
				}
			}
		default:
			http.Error(w, "unexpected prompt", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}]}`, content)
	}))
	t.Cleanup(model.Close)

	return api.Config{
		BaseURL: model.URL + "/v1", APIKey: "offline", Model: "test",
		GomoryConfig: api.GomoryConfig{ReinforcementRate: 0.1},
	}
}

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

	ctx := t.Context()
	server := startServer(t, ctx, testDataDir(t, offlineModel(t)))
	const source = "小林使用 Go 编写服务。"
	post(t, ctx, server.URL+"/push", source)
	point := testPoint{Name: "离线读写", Query: []api.QueryInput{
		{Subject: "小林", Relation: "使用"},
		{Relation: "PRIVATE_QUERY"},
		{Subject: "PRIVATE_SUBJECT", Relation: "PRIVATE_RELATION"},
	}}
	result := query(t, ctx, server.URL+"/query", point)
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

	resp, err := http.Post(server.URL+"/push", "text/plain", strings.NewReader("PRIVATE_INPUT"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusInternalServerError || bytes.Contains(body, []byte("PRIVATE_")) {
		t.Error("模型拒绝时应返回通用错误")
	}
}

func TestMemoryLifecycleEndToEnd(t *testing.T) {
	cfg := offlineModel(t)
	cfg.TopK = 1
	cfg.DecayEnabled = true
	cfg.ForgettingEnabled = true
	cfg.ForgettingThreshold = 0.05
	dir := testDataDir(t, cfg)
	const goSource = "小林使用 Go 编写服务。"
	const rustSource = "小林也用 Rust 编写服务。"
	top := testPoint{Name: "最强记忆", Query: []api.QueryInput{{Subject: "小林"}}}
	rust := testPoint{Name: "Rust", Query: []api.QueryInput{{Subject: "小林", Object: "Rust"}}}
	goFact := testPoint{Name: "Go", Query: []api.QueryInput{{Subject: "小林", Object: "Go"}}}

	ctx := t.Context()
	server := startServer(t, ctx, dir)
	post(t, ctx, server.URL+"/push", goSource)
	post(t, ctx, server.URL+"/push", rustSource)
	url := server.URL + "/query"
	original := checkRecall(t, query(t, ctx, url, goFact), "Go", goSource, 0.5)
	ageMemory(t, dir, original.SourceMessageID, 30)
	checkRecall(t, query(t, ctx, url, goFact), "Go", goSource, 0.25)
	newer := checkRecall(t, query(t, ctx, url, top), "Rust", rustSource, 0.5)

	// Go falls outside Top-1 but must still be available for reinforcement.
	post(t, ctx, server.URL+"/push", "小林今天又用 Go 写了一个服务。")
	enhanced := checkRecall(t, query(t, ctx, url, goFact), "Go", goSource, 0.325)
	if enhanced.Time != original.Time || enhanced.SourceMessageID != original.SourceMessageID {
		t.Fatal("增强改变了事实时间或原文")
	}
	ageMemory(t, dir, newer.SourceMessageID, 120)
	checkRecall(t, query(t, ctx, url, top), "Go", goSource, 0.325)
	checkRecall(t, query(t, ctx, url, rust), "Rust", rustSource, 0.03125)
	batch := testPoint{Name: "分组 Top-1", Query: []api.QueryInput{{Object: "Rust"}, {Subject: "小林"}}}
	got := query(t, ctx, url, batch)
	if len(got.Memories) != 2 || got.Memories[0].Object != "Rust" || got.Memories[1].Object != "Go" || len(got.Messages) != 2 {
		t.Fatal("批量查询应按请求顺序返回每组的 Top-1 和对应原文")
	}

	server.Close()
	url = startServer(t, ctx, dir).URL + "/query"
	checkRecall(t, query(t, ctx, url, top), "Go", goSource, 0.325)
	if got := query(t, ctx, url, rust); len(got.Memories) != 0 || len(got.Messages) != 0 {
		t.Fatal("重启后仍可召回低于阈值的 Rust 记忆")
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "gomory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var edges, sources, nodes int
	err = db.QueryRow(`SELECT (SELECT COUNT(*) FROM edge), (SELECT COUNT(*) FROM source_message),
			(SELECT COUNT(*) FROM node)`).Scan(&edges, &sources, &nodes)
	if err != nil || edges != 1 || sources != 1 || nodes != 2 {
		t.Fatalf("清理后剩余 %d 条边、%d 条原文、%d 个节点，错误 %v", edges, sources, nodes, err)
	}
}

// Move only the weight timestamp in the temporary database. The application
// still evaluates decay, reinforcement and forgetting using its own clock.
func ageMemory(t *testing.T, dir string, sourceID, days int) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "gomory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	result, err := db.Exec(`UPDATE edge SET weight_updated_at=unixepoch()-? WHERE source_message_id=?`, days*86400, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("expected to age one edge, got %d, err %v", n, err)
	}
}

func checkRecall(t *testing.T, got queryResult, object, source string, weight float64) resultMemory {
	t.Helper()
	if len(got.Memories) != 1 || len(got.Messages) != 1 || got.Messages[0].Content != source {
		t.Fatalf("预期仅返回 %s 记忆及对应原文", object)
	}
	mem := got.Memories[0]
	// Allow a few seconds of real time to pass during HTTP and SQLite calls.
	if mem.Object != object || math.Abs(mem.Weight-weight) > 1e-5 {
		t.Fatalf("得到 %s 权重 %g，预期 %s 权重 %g", mem.Object, mem.Weight, object, weight)
	}
	return mem
}
