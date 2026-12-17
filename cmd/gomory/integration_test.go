package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gomory/internal/api"
	"gomory/internal/graph"
)

const (
	testTimeout = 15 * time.Minute
	passScore   = 0.6
)

var conversation = []string{
	`小林：你好，我是小林，在星海科技做后端开发，日常主要用 Go 写服务。
小林：我们组的本地数据都存在 SQLite 里，我挺喜欢 SQLite 的，不用额外部署，备份也简单。
小林：我现在住在杭州，每天早上六点起来跑步，这个习惯已经保持三年了。
小林：我对 Rust 一直很感兴趣，打算下个季度系统学一遍。
小林：饮食上我不太喜欢奶茶，咖啡只喝美式。
助手：好的，记下了。你在星海科技用 Go 和 SQLite 做后端，住在杭州，有晨跑习惯，下季度打算学 Rust。`,

	`小林：跟你同步几个变化。上个月我们组把主力语言从 Go 换成了 Rust，我现在基本不再用 Go 写新服务了，老服务也在逐步迁走。
小林：SQLite 也有点扛不住现在的并发，我们正在把数据迁到 PostgreSQL。SQLite 我现在不太喜欢了，主要是写锁太烦。
小林：另外我上个月从杭州搬到成都了，跑步还是照旧。
小林：学 Rust 的计划不变，不过现在工作里天天在用，进度应该会快很多。
助手：明白，语言换成 Rust，数据库迁到 PostgreSQL，居住地改成成都，晨跑照旧。`,

	`小林：补充一下，我们公司全称是杭州星海科技有限公司，内部都叫它星海，星海就是星海科技的简称。
小林：星海今年在成都高新区搬了新办公室，研发和平台组都跟着搬过去了。
小林：星海科技下个月要发行新一代记忆服务，这块由我们平台组负责。
小林：我在星海负责平台组，汇报给技术总监老周。
小林：今天中午点的那碗牛肉面外卖送错了，骑手绕了半天才找到，还挺好笑的。
小林：最近在读《数据密集型应用系统设计》，打算周末写一篇读书笔记。
助手：好的，星海科技的简称是星海，你负责平台组并汇报给老周。`,

	`小林：今天我又用 Rust 写了一个后端服务。Rust 现在是我每天都在用的主力语言。`,
}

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

var testPoints = []testPoint{
	{
		Name:  "更新使用关系",
		Query: []api.QueryInput{{Subject: "小林", Object: "Go"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"不再使用", "曾使用"}, Object: "Go"},
		},
		Reject: []fact{
			{Subject: "小林", Relations: []string{"使用"}, Object: "Go"},
		},
	},
	{
		Name:  "更新偏好关系",
		Query: []api.QueryInput{{Subject: "小林", Object: "SQLite"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"不喜欢", "讨厌"}, Object: "SQLite"},
		},
		Reject: []fact{
			{Subject: "小林", Relations: []string{"喜欢"}, Object: "SQLite"},
		},
	},
	{
		Name:  "主语+关系：使用",
		Query: []api.QueryInput{{Subject: "小林", Relation: "使用"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"使用"}, Object: "Rust"},
		},
	},
	{
		Name:  "主语+关系：任职",
		Query: []api.QueryInput{{Subject: "小林", Relation: "任职于"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"任职于"}, Object: "星海科技"},
		},
	},
	{
		Name:  "宾语+关系：任职",
		Query: []api.QueryInput{{Object: "星海科技", Relation: "任职于"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"任职于"}, Object: "星海科技"},
		},
	},
	{
		Name:  "合并：用简称查到规范节点",
		Query: []api.QueryInput{{Object: "星海"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"任职于"}, Object: "星海科技"},
		},
		// Match the alias exactly so the longer canonical name passes this check.
		Reject: []fact{
			{Subject: "小林", Relations: []string{"任职于"}, Object: "星海", Exact: true},
		},
	},
	{
		Name:  "主语+关系：职责",
		Query: []api.QueryInput{{Subject: "小林", Relation: "负责"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"负责"}, Object: "平台组"},
		},
	},
	{
		Name:  "主语+关系：汇报对象",
		Query: []api.QueryInput{{Subject: "小林", Relation: "汇报给"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"汇报给"}, Object: "老周"},
		},
	},
	{
		Name:  "主语+宾语：迁居",
		Query: []api.QueryInput{{Subject: "小林", Object: "成都"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"居住于", "迁居至"}, Object: "成都"},
		},
	},
	{
		Name:      "过滤：闲聊实体查不到记忆",
		Query:     []api.QueryInput{{Subject: "外卖小哥"}},
		WantEmpty: true,
	},
	{
		Name:  "主语 Top-K 召回再次确认的 Rust 使用关系",
		Query: []api.QueryInput{{Subject: "小林"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"使用"}, Object: "Rust", Reinforced: true},
		},
		Reject: []fact{
			{Subject: "小林", Relations: []string{"使用"}, Object: "Go"},
			{Subject: "小林", Relations: []string{"喜欢"}, Object: "SQLite"},
		},
	},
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

func TestConversationEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过集成测试：会真实调用模型")
	}
	dir := prepareWorkDir(t)

	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()

	server := startServer(t, ctx, dir)

	for i, segment := range conversation {
		post(t, ctx, server.URL+"/push", segment)
		t.Logf("push 第 %d 段完成", i+1)
	}

	var total float64
	for _, point := range testPoints {
		result := query(t, ctx, server.URL+"/query", point)
		if len(result.Memories) > api.DefaultTopK*len(point.Query) {
			t.Errorf("测试点 %q 返回的记忆超过 Top-K 限制", point.Name)
		}
		hits, violations, score := point.score(result)
		total += score

		t.Logf("[%.2f] %s（命中 %d/%d，误报 %d）", score, point.Name, hits, len(point.Want), violations)
	}

	average := total / float64(len(testPoints))
	t.Logf("平均分 %.2f，达标线 %.2f", average, passScore)
	if average < passScore {
		t.Errorf("平均分 %.2f 低于达标线 %.2f", average, passScore)
	}
}

func prepareWorkDir(t *testing.T) string {
	t.Helper()

	config, err := os.ReadFile(filepath.Join("..", "..", "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("跳过集成测试：仓库根目录缺少 config.json")
	}
	if err != nil {
		t.Fatalf("读取 config.json 失败 (%T)", err)
	}

	// Keep the model connection but isolate scoring from local memory settings.
	var cfg api.Config
	if err := json.Unmarshal(config, &cfg); err != nil {
		t.Fatalf("解析模型配置失败 (%T)", err)
	}
	cfg.GomoryConfig = api.GomoryConfig{
		TopK: api.DefaultTopK, ReinforcementRate: api.DefaultReinforcementRate,
		DecayEnabled: true, ForgettingEnabled: true, ForgettingThreshold: api.DefaultForgettingThreshold,
	}
	return testDataDir(t, cfg)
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
	previous := gomory
	gomory = service
	mux := http.NewServeMux()
	mux.HandleFunc("POST /push", handlePush)
	mux.HandleFunc("POST /query", handleQuery)
	server := httptest.NewServer(mux)
	closeServer := sync.OnceFunc(func() {
		server.Close()
		gomory = previous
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

func (p testPoint) score(result queryResult) (hits, violations int, score float64) {
	if p.WantEmpty {
		if len(result.Memories) == 0 {
			return 0, 0, 1
		}
		return 0, len(result.Memories), 0
	}

	for _, want := range p.Want {
		if containsFact(result.Memories, want) {
			hits++
		}
	}
	for _, reject := range p.Reject {
		if containsFact(result.Memories, reject) {
			violations++
		}
	}

	total := len(p.Want) + violations
	if total == 0 {
		return hits, violations, 1
	}
	return hits, violations, float64(hits) / float64(total)
}

func containsFact(memories []resultMemory, want fact) bool {
	return slices.ContainsFunc(memories, want.matches)
}

func (f fact) matches(mem resultMemory) bool {
	return (!f.Reinforced || mem.Weight > graph.DefaultWeight) &&
		entityMatch(f.Subject, mem.Subject, f.Exact) &&
		entityMatch(f.Object, mem.Object, f.Exact) &&
		slices.Contains(f.Relations, mem.Relation)
}

func entityMatch(want, got string, exact bool) bool {
	w := normalizeEntity(want)
	g := normalizeEntity(got)
	if w == "" || g == "" {
		return false
	}
	if exact {
		return w == g
	}
	return strings.Contains(g, w) || strings.Contains(w, g)
}

func normalizeEntity(name string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(name), " ", ""))
}
