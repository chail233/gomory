package e2e

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/chail233/gomory/internal/api"
)

type fact struct {
	Subject   string
	Relations []string
	Object    string
	// Exact requires normalized entity names to match in full. By default,
	// either name may be a substring of the other.
	Exact      bool
	Reinforced bool
}

// A testPoint defines a query and the criteria for scoring its results.
type testPoint struct {
	Name  string
	Query []api.QueryInput
	// Want lists the facts the query should return.
	Want []fact
	// Each returned fact in Reject lowers the score.
	Reject []fact
	// WantEmpty requires the query to return no memories.
	WantEmpty bool
}

type resultMemory struct {
	Weight          float64 `json:"weight"`
	Subject         string  `json:"subject"`
	Relation        string  `json:"relation"`
	Object          string  `json:"object"`
	SourceMessageID int     `json:"SourceMessageID"`
	Time            int64   `json:"time"`
}

type resultMessage struct {
	ID      int    `json:"id"`
	Content string `json:"content"`
}

type queryResult struct {
	Memories []resultMemory  `json:"memories"`
	Messages []resultMessage `json:"messages"`
}

func testDataDir(t *testing.T, cfg api.Config) string {
	t.Helper()
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("编码测试配置失败 (%T)", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600); err != nil {
		t.Fatalf("准备测试目录失败 (%T)", err)
	}
	return dir
}

type testServer struct {
	URL   string
	Close func()
}

func startServer(t *testing.T, ctx context.Context, dir string) testServer {
	t.Helper()

	service := api.NewGomoryService()
	if err := service.StartWithPaths(ctx, filepath.Join(dir, "config.json"), dir); err != nil {
		t.Fatalf("启动 Gomory 失败 (%T)", err)
	}
	server := httptest.NewServer(service.Handler())
	closeServer := sync.OnceFunc(func() {
		server.Close()
		if err := service.Close(); err != nil {
			t.Errorf("关闭 Gomory 失败 (%T)", err)
		}
	})
	t.Cleanup(closeServer)
	return testServer{URL: server.URL, Close: closeServer}
}

func post(t *testing.T, ctx context.Context, url, body string) []byte {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("构造请求失败 (%T)", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败 (%T)", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应失败 (%T)", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("请求返回 HTTP %d", resp.StatusCode)
	}
	return data
}

func query(t *testing.T, ctx context.Context, url string, point testPoint) queryResult {
	t.Helper()

	body, err := json.Marshal(point.Query)
	if err != nil {
		t.Fatalf("编码测试点 %q 的查询条件失败 (%T)", point.Name, err)
	}
	data := post(t, ctx, url, string(body))

	var result queryResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("解码测试点 %q 的结果失败 (%T)", point.Name, err)
	}
	checkResult(t, point, result)
	return result
}

func checkResult(t *testing.T, point testPoint, result queryResult) {
	t.Helper()

	messageIDs := make(map[int]struct{}, len(result.Messages))
	for _, message := range result.Messages {
		if _, duplicated := messageIDs[message.ID]; duplicated {
			t.Errorf("测试点 %q 的原文 %d 重复返回", point.Name, message.ID)
		}
		messageIDs[message.ID] = struct{}{}
		if strings.TrimSpace(message.Content) == "" {
			t.Errorf("测试点 %q 的原文 %d 内容为空", point.Name, message.ID)
		}
	}
	referenced := make(map[int]bool)
	for i, mem := range result.Memories {
		referenced[mem.SourceMessageID] = true
		if mem.Weight < 0 || mem.Weight > 1 {
			t.Errorf("测试点 %q 权重越界 %g", point.Name, mem.Weight)
		}
		// Batch queries concatenate independently ranked groups.
		if len(point.Query) == 1 && i > 0 {
			prev := result.Memories[i-1]
			if mem.Weight > prev.Weight || (mem.Weight == prev.Weight && mem.Time > prev.Time) {
				t.Errorf("测试点 %q 未按实际权重和更新时间降序排列", point.Name)
			}
		}
		if _, ok := messageIDs[mem.SourceMessageID]; !ok {
			t.Errorf("测试点 %q 的记忆找不到对应原文", point.Name)
		}
		if mem.Time <= 0 {
			t.Errorf("测试点 %q 的记忆时间无效", point.Name)
		}
	}
	for id := range messageIDs {
		if !referenced[id] {
			t.Errorf("测试点 %q 返回未被引用的原文 %d", point.Name, id)
		}
	}
}
