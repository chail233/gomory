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
	"testing"
	"time"

	"gomory/internal/api"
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
}

type fact struct {
	Subject   string
	Relations []string
	Object    string
	// Exact 要求实体名完全一致。默认允许包含匹配，
	Exact bool
}

// testPoint 是一个测试点：用 Query 查出结果，再和 Want、Reject 对照打分。
type testPoint struct {
	Name  string
	Query []api.QueryInput
	// Want 是必须命中的记忆。
	Want []fact
	// Reject 是不应出现的记忆，出现即扣分。
	Reject []fact
	// WantEmpty 表示这条查询应该什么都查不到。
	WantEmpty bool
}

var testPoints = []testPoint{
	{
		Name:  "更新：不再使用 Go",
		Query: []api.QueryInput{{Subject: "小林", Object: "Go"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"不再使用", "曾使用"}, Object: "Go"},
		},
		Reject: []fact{
			{Subject: "小林", Relations: []string{"使用"}, Object: "Go"},
		},
	},
	{
		Name:  "更新：不再喜欢 SQLite",
		Query: []api.QueryInput{{Subject: "小林", Object: "SQLite"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"不喜欢", "讨厌"}, Object: "SQLite"},
		},
		Reject: []fact{
			{Subject: "小林", Relations: []string{"喜欢"}, Object: "SQLite"},
		},
	},
	{
		Name:  "主语+关系：现在使用 Rust",
		Query: []api.QueryInput{{Subject: "小林", Relation: "使用"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"使用"}, Object: "Rust"},
		},
	},
	{
		Name:  "主语+关系：任职于星海科技",
		Query: []api.QueryInput{{Subject: "小林", Relation: "任职于"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"任职于"}, Object: "星海科技"},
		},
	},
	{
		Name:  "宾语+关系：星海科技任职的人",
		Query: []api.QueryInput{{Object: "星海科技", Relation: "任职于"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"任职于"}, Object: "星海科技"},
		},
	},
	{
		Name:  "合并：用简称星海查到规范节点",
		Query: []api.QueryInput{{Object: "星海"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"任职于"}, Object: "星海科技"},
		},
		// 没合并时星海是独立节点，查询会原样返回「星海」，所以这里要严格比对。
		Reject: []fact{
			{Subject: "小林", Relations: []string{"任职于"}, Object: "星海", Exact: true},
		},
	},
	{
		Name:  "主语+关系：负责平台组",
		Query: []api.QueryInput{{Subject: "小林", Relation: "负责"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"负责"}, Object: "平台组"},
		},
	},
	{
		Name:  "主语+关系：汇报给老周",
		Query: []api.QueryInput{{Subject: "小林", Relation: "汇报给"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"汇报给"}, Object: "老周"},
		},
	},
	{
		Name:  "主语+宾语：已迁居成都",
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
		Name:  "主语全量：小林的全部出边",
		Query: []api.QueryInput{{Subject: "小林"}},
		Want: []fact{
			{Subject: "小林", Relations: []string{"不再使用", "曾使用"}, Object: "Go"},
			{Subject: "小林", Relations: []string{"使用"}, Object: "Rust"},
			{Subject: "小林", Relations: []string{"任职于"}, Object: "星海科技"},
			{Subject: "小林", Relations: []string{"负责"}, Object: "平台组"},
			{Subject: "小林", Relations: []string{"汇报给"}, Object: "老周"},
			{Subject: "小林", Relations: []string{"居住于", "迁居至"}, Object: "成都"},
		},
		Reject: []fact{
			{Subject: "小林", Relations: []string{"使用"}, Object: "Go"},
			{Subject: "小林", Relations: []string{"喜欢"}, Object: "SQLite"},
		},
	},
}

type resultMemory struct {
	Subject         string `json:"subject"`
	Relation        string `json:"relation"`
	Object          string `json:"object"`
	SourceMessageID int    `json:"SourceMessageID"`
	Time            int64  `json:"time"`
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
	prepareWorkDir(t)

	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()

	server := startServer(t, ctx)

	for i, segment := range conversation {
		body := post(t, ctx, server.URL+"/push", segment)
		t.Logf("push 第 %d 段完成: %s", i+1, strings.TrimSpace(string(body)))
	}

	var total float64
	for _, point := range testPoints {
		result := query(t, ctx, server.URL+"/query", point)
		checkResult(t, point, result)
		hits, violations, score := point.score(result)
		total += score

		t.Logf("[%.2f] %s（命中 %d/%d，误报 %d）", score, point.Name, hits, len(point.Want), violations)
		for _, mem := range result.Memories {
			t.Logf("    %s -[%s]-> %s（原文 %d）", mem.Subject, mem.Relation, mem.Object, mem.SourceMessageID)
		}
	}

	average := total / float64(len(testPoints))
	t.Logf("平均分 %.2f，达标线 %.2f", average, passScore)
	if average < passScore {
		t.Errorf("平均分 %.2f 低于达标线 %.2f", average, passScore)
	}
}

func prepareWorkDir(t *testing.T) {
	t.Helper()

	config, err := os.ReadFile(filepath.Join("..", "..", "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("跳过集成测试：仓库根目录缺少 config.json")
	}
	if err != nil {
		t.Fatalf("读取 config.json 失败: %v", err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), config, 0o600); err != nil {
		t.Fatalf("准备测试目录失败: %v", err)
	}
	t.Chdir(dir)
}

func startServer(t *testing.T, ctx context.Context) *httptest.Server {
	t.Helper()

	gomory = api.NewGomoryService()
	if err := gomory.Start(ctx); err != nil {
		t.Fatalf("启动 Gomory 失败: %v", err)
	}
	// 先登记关闭数据库，再登记关闭服务：清理按后进先出执行，
	// 这样先停掉服务再释放 gomory.db，临时目录才能删干净。
	t.Cleanup(func() {
		if err := gomory.Close(); err != nil {
			t.Errorf("关闭 Gomory 失败: %v", err)
		}
	})

	mux := http.NewServeMux()
	mux.HandleFunc("POST /push", handlePush)
	mux.HandleFunc("POST /query", handleQuery)

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func post(t *testing.T, ctx context.Context, url, body string) []byte {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求 %s 失败: %v", url, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应失败: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("请求 %s 返回 %d: %s", url, resp.StatusCode, data)
	}
	return data
}

func query(t *testing.T, ctx context.Context, url string, point testPoint) queryResult {
	t.Helper()

	body, err := json.Marshal(point.Query)
	if err != nil {
		t.Fatalf("编码测试点 %q 的查询条件失败: %v", point.Name, err)
	}
	data := post(t, ctx, url, string(body))

	var result queryResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("解码测试点 %q 的结果失败: %v\n原始响应: %s", point.Name, err, data)
	}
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
	for _, mem := range result.Memories {
		if _, ok := messageIDs[mem.SourceMessageID]; !ok {
			t.Errorf("测试点 %q 的记忆 %s-[%s]->%s 找不到原文 %d",
				point.Name, mem.Subject, mem.Relation, mem.Object, mem.SourceMessageID)
		}
		if mem.Time <= 0 {
			t.Errorf("测试点 %q 的记忆 %s-[%s]->%s 时间为 %d",
				point.Name, mem.Subject, mem.Relation, mem.Object, mem.Time)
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
	return entityMatch(f.Subject, mem.Subject, f.Exact) &&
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
