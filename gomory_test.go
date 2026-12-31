package gomory_test

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/chail233/gomory"
)

type testModel struct{ calls int }

func (m *testModel) CompleteMessages(_ context.Context, _ []gomory.Message) (string, error) {
	m.calls++
	if m.calls == 1 {
		return `{"entities":[{"id":1,"name":"小林","type":"Person"},{"id":2,"name":"Go","type":"Technology"}],
			"memories":[{"subject":1,"relation":"使用","object":2},{"subject":1,"relation":"喜欢","object":2}]}`, nil
	}
	return `{"actions":[{"action":"ADD","subject":"小林","relation":"使用","object":"Go"},
		{"action":"ADD","subject":"小林","relation":"喜欢","object":"Go"}],"merges":[]}`, nil
}

func TestExportHTML(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	output := filepath.Join(dir, "graph.html")
	if err := gomory.ExportHTML(ctx, dir, output); err == nil {
		t.Fatal("exported a missing database")
	}
	if _, err := os.Stat(filepath.Join(dir, "gomory.db")); !os.IsNotExist(err) {
		t.Fatal("export created a database")
	}

	g := gomory.New()
	if err := g.StartWithModel(ctx, dir, &testModel{}); err != nil {
		t.Fatal(err)
	}
	const history = "小林喜欢用 Go。"
	pushErr := g.Push(ctx, history)
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	if pushErr != nil {
		t.Fatal(pushErr)
	}
	if err := gomory.ExportHTML(ctx, dir, output); err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(page, []byte(`"entity":"小林"`)) || !bytes.Contains(page, []byte(`"relation":"使用"`)) {
		t.Fatal("missing graph data")
	}
	if bytes.Contains(page, []byte(history)) {
		t.Fatal("export included the original conversation")
	}
}

func TestProgrammaticConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx := t.Context()
	g := gomory.New()
	defer g.Close()
	var cfg gomory.GomoryConfig = gomory.DefaultGomoryConfig()
	cfg.TopK = 1
	cfg.ForgettingEnabled = false
	cfg.MaxMemories = 1
	if err := g.StartWithModelAndConfig(ctx, "data", &testModel{}, cfg); err != nil {
		t.Fatal(err)
	}
	if err := g.Push(ctx, "小林喜欢用 Go。"); err != nil {
		t.Fatal(err)
	}
	checkCount := func(want int) {
		t.Helper()
		result, err := g.Query(ctx, `[{"subject":"小林"}]`)
		if err != nil || len(result.Memories) != want {
			t.Fatalf("got %d memories, want %d, err %v", len(result.Memories), want, err)
		}
	}
	cfg.TopK = 2
	checkCount(1) // Changing the caller's copy must not affect the running instance.
	if err := g.StartWithConfig(ctx, "data", gomory.Config{
		BaseURL: "http://localhost/v1", APIKey: "test", Model: "test", GomoryConfig: cfg,
	}); err != nil {
		t.Fatal(err)
	}
	checkCount(2) // Disabled forgetting must preserve both facts despite MaxMemories.
	cfg.ForgettingEnabled = true
	if err := g.StartWithModelAndConfig(ctx, "data", &testModel{}, cfg); err != nil {
		t.Fatal(err)
	}
	checkCount(1) // Startup cleanup now applies the limit.
	if _, err := os.Stat("config.json"); !os.IsNotExist(err) {
		t.Fatal("programmatic startup created config.json")
	}
}

func TestInvalidProgrammaticConfig(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	g := gomory.New()
	defer g.Close()
	ctx := t.Context()
	cfg := gomory.DefaultGomoryConfig()
	if err := g.StartWithModelAndConfig(ctx, dir, nil, cfg); err == nil {
		t.Fatal("accepted nil model")
	}
	if err := g.StartWithConfig(ctx, dir, gomory.Config{GomoryConfig: cfg}); err == nil {
		t.Fatal("accepted missing credentials")
	}
	for _, change := range []func(*gomory.GomoryConfig){
		func(c *gomory.GomoryConfig) { c.TopK = -1 },
		func(c *gomory.GomoryConfig) { c.ReinforcementRate = math.NaN() },
		func(c *gomory.GomoryConfig) { c.HalfLifeDays = math.Inf(1) },
		func(c *gomory.GomoryConfig) { c.ForgettingThreshold = math.NaN() },
		func(c *gomory.GomoryConfig) { c.ForgettingIntervalHours = math.NaN() },
		func(c *gomory.GomoryConfig) { c.MaxMemories = -1 },
	} {
		bad := cfg
		change(&bad)
		if err := g.StartWithModelAndConfig(ctx, dir, &testModel{}, bad); err == nil {
			t.Errorf("accepted invalid settings %+v", bad)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("invalid config should be rejected before creating the data directory")
	}
}

func TestStartWithModel(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx := t.Context()
	model := &testModel{}
	var client gomory.Completer = model
	var g *gomory.Gomory = gomory.New()
	if err := g.StartWithModel(ctx, "data", nil); err == nil {
		t.Fatal("accepted nil model")
	}
	if err := g.StartWithModel(ctx, "data", client); err != nil {
		t.Fatal(err)
	}
	const history = "小林使用 Go。"
	pushErr := g.Push(ctx, history)
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	if pushErr != nil {
		t.Fatal(pushErr)
	}
	if _, err := os.Stat("config.json"); !os.IsNotExist(err) {
		t.Fatal("custom model should not require or create config.json")
	}

	reopened := gomory.New()
	if err := reopened.StartWithModel(ctx, "data", model); err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	result, err := reopened.Query(ctx, `[{"subject":"小林","relation":"使用"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 2 || len(result.Memories) != 1 || result.Memories[0].Object != "Go" ||
		len(result.Messages) != 1 || result.Messages[0].Content != history {
		t.Fatalf("model calls = %d, result = %+v", model.calls, result)
	}
}

func TestDefaultStart(t *testing.T) {
	t.Chdir(t.TempDir())
	const config = `{"base_url":"http://localhost/v1","api_key":"test","model":"test"}`
	if err := os.WriteFile("config.json", []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	g := gomory.New()
	if err := g.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if _, err := g.Query(t.Context(), "[]"); err != nil {
		t.Fatal(err)
	}
}
