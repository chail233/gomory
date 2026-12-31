package integration

import (
	"fmt"
	"testing"

	"github.com/chail233/gomory/internal/api"
)

func TestMergeOnly(t *testing.T) {
	store := seededStore(t)
	g := startService(t, store, &scriptedModel{responses: []string{
		`{"entities":[{"id":1,"name":"B","type":"Technology"},{"id":2,"name":"Beta","type":"Technology"},{"id":3,"name":"小贝","type":"Technology"}],
		"memories":[{"subject":1,"relation":"等价于","object":2},{"subject":3,"relation":"等价于","object":2}]}`,
		`{"actions":[],"merges":[{"target":"Beta","sources":["B","小贝"]}]}`,
	}}, api.GomoryConfig{})
	if err := g.Push(t.Context(), "alias"); err != nil {
		t.Fatalf("merge failed (%T)", err)
	}
	var count int
	if err := store.QueryRow("SELECT COUNT(*) FROM source_message").Scan(&count); err != nil || count != 1 {
		t.Fatal("unexpected source for merge-only plan")
	}
	for _, name := range []string{"B", "小贝"} {
		result, err := g.Query(t.Context(), fmt.Sprintf(`[{"object":%q}]`, name))
		if err != nil || len(result.Memories) != 3 || result.Memories[0].Object != "Beta" {
			t.Fatalf("missing incoming edges for alias %q", name)
		}
	}
}

func TestMergeGroupsCannotOverlapThroughAliases(t *testing.T) {
	store := seededStore(t)
	if _, err := store.Exec("INSERT INTO node_alias (node_id, alias) SELECT id, 'AliasB' FROM node WHERE entity = 'B'"); err != nil {
		t.Fatal(err)
	}
	g := startService(t, store, &scriptedModel{responses: []string{
		`{"entities":[
			{"id":1,"name":"B","type":"Technology"},
			{"id":2,"name":"X","type":"Technology"},
			{"id":3,"name":"AliasB","type":"Technology"},
			{"id":4,"name":"Y","type":"Technology"}],
		"memories":[{"subject":1,"relation":"等价于","object":2},{"subject":3,"relation":"等价于","object":4}]}`,
		`{"actions":[],"merges":[{"target":"X","sources":["B"]},{"target":"Y","sources":["AliasB"]}]}`,
	}}, api.GomoryConfig{})
	if err := g.Push(t.Context(), "conflicting groups"); err == nil {
		t.Fatal("one stored node cannot be merged into two targets")
	}
	var nodes int
	if err := store.QueryRow("SELECT COUNT(*) FROM node").Scan(&nodes); err != nil || nodes != 3 {
		t.Fatal("rejected plan left new nodes")
	}
}
