package integration

import (
	"testing"

	"github.com/chail233/gomory/internal/api"
	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/memory"
)

func TestAliasTypeConflictSkipsPlanning(t *testing.T) {
	store := seededStore(t)
	if _, err := store.Exec("INSERT INTO node_alias SELECT id,'AliasB' FROM node WHERE entity='B'"); err != nil {
		t.Fatal(err)
	}
	model := &scriptedModel{responses: []string{
		`{"entities":[{"id":1,"name":"A","type":"Person"},{"id":2,"name":"AliasB","type":"Food"}],
        "memories":[{"subject":1,"relation":"喜欢","object":2}]}`,
	}}
	g := startService(t, store, model, api.GomoryConfig{})
	if err := g.Push(t.Context(), "A 喜欢 AliasB"); err != nil {
		t.Fatal(err)
	}
	if len(model.inputs) != 1 {
		t.Fatal("type conflict reached planner")
	}
}

func TestNodeTypeWriteConstraints(t *testing.T) {
	store := seededStore(t)
	ctx := t.Context()
	fact := memory.Memory{Subject: "A", Relation: "喜欢", Object: "X"}
	for _, changes := range []memory.Changes{
		{Additions: []memory.Memory{fact}},
		{Additions: []memory.Memory{fact}, Types: map[graph.Entity]graph.EntityType{"X": ""}},
		{Additions: []memory.Memory{fact}, Types: map[graph.Entity]graph.EntityType{"A": "Food", "X": "Product"}},
		{Merges: []memory.EntityMerge{{Target: "X", Sources: []graph.Entity{"B"}}}, Types: map[graph.Entity]graph.EntityType{"X": "Person"}},
		{Merges: []memory.EntityMerge{{Target: "A", Sources: []graph.Entity{"B"}}}},
		{Merges: []memory.EntityMerge{{Target: "A", Sources: []graph.Entity{"X"}}}},
	} {
		if err := memory.ApplyMemoryChanges(store, ctx, "invalid", changes); err == nil {
			t.Fatalf("accepted invalid changes: %+v", changes)
		}
	}
	var count int
	if err := store.QueryRow("SELECT count(*) FROM node").Scan(&count); err != nil || count != 3 {
		t.Fatalf("invalid changes left %d nodes, err=%v", count, err)
	}
	if _, err := store.Exec("INSERT INTO node(entity) VALUES('X')"); err != nil {
		t.Fatal(err)
	}
	if err := memory.ApplyMemoryChanges(store, ctx, "legacy", memory.Changes{
		Additions: []memory.Memory{fact},
		Types:     map[graph.Entity]graph.EntityType{"X": "Food"},
	}); err != nil {
		t.Fatal(err)
	}
	var typ string
	if err := store.QueryRow("SELECT entity_type FROM node WHERE entity='X'").Scan(&typ); err != nil || typ != "Food" {
		t.Fatalf("legacy type=%q err=%v", typ, err)
	}
}

func TestIsolatedNodeCleanup(t *testing.T) {
	for _, action := range []string{"delete", "replace", "merge", "reuse"} {
		t.Run(action, func(t *testing.T) {
			store := seededStore(t)
			ctx := t.Context()
			if _, err := store.Exec(`
				INSERT INTO node (entity) VALUES ('untouched');
				INSERT INTO node_alias (node_id, alias) SELECT id, 'oldC' FROM node WHERE entity = 'C'
			`); err != nil {
				t.Fatal(err)
			}
			edges, err := memory.QueryRelatedMemories(store, ctx, []memory.Memory{{Object: "C"}})
			if err != nil || len(edges) != 1 {
				t.Fatalf("expected one edge to C, got %v, err %v", edges, err)
			}
			changes := memory.Changes{Types: map[graph.Entity]graph.EntityType{"D": "Technology", "unused": "Technology"}, Deletions: edges}
			wantNodes, wantAliases := "A,B,untouched", 0
			switch action {
			case "replace":
				changes = memory.Changes{Updates: []memory.MemoryUpdate{{
					Edge: edges[0], Replacement: memory.Memory{Subject: "B", Relation: "使用", Object: "A"},
				}}}
			case "merge":
				changes.Merges = []memory.EntityMerge{{Target: "D", Sources: []graph.Entity{"C"}}}
			case "reuse":
				changes.Merges = []memory.EntityMerge{{Target: "D", Sources: []graph.Entity{"unused"}}}
				changes.Additions = []memory.Memory{{Subject: "oldC", Relation: "喜欢", Object: "A"}}
				wantNodes, wantAliases = "A,B,C,untouched", 1
			}
			if err := memory.ApplyMemoryChanges(store, ctx, "change", changes); err != nil {
				t.Fatal(err)
			}
			var nodes string
			var aliases int
			if err := store.QueryRow(`SELECT group_concat(entity ORDER BY entity),
				(SELECT COUNT(*) FROM node_alias) FROM node`).Scan(&nodes, &aliases); err != nil {
				t.Fatal(err)
			}
			if nodes != wantNodes || aliases != wantAliases {
				t.Fatalf("got nodes %q and %d aliases, want %q and %d", nodes, aliases, wantNodes, wantAliases)
			}
		})
	}
}
