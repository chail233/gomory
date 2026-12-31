package gomory_test

import (
	"context"
	"os"
	"testing"

	"github.com/chail233/gomory"
)

type testModel struct{ calls int }

func (m *testModel) CompleteMessages(_ context.Context, _ []gomory.Message) (string, error) {
	m.calls++
	if m.calls == 1 {
		return `{"entities":[{"id":1,"name":"小林","type":"Person"},{"id":2,"name":"Go","type":"Technology"}],
			"memories":[{"subject":1,"relation":"使用","object":2}]}`, nil
	}
	return `{"actions":[{"action":"ADD","subject":"小林","relation":"使用","object":"Go"}],"merges":[]}`, nil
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
