package integration

import (
	"testing"

	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/memory"
)

func TestSourceCleanupOnLastReference(t *testing.T) {
	store := seededStore(t)
	ctx := t.Context()
	edges, err := memory.QueryRelatedMemories(store, ctx, []memory.Memory{{Subject: "A"}})
	if err != nil || len(edges) != 4 {
		t.Fatal("expected four edges sharing one source")
	}
	apply := func(changes memory.Changes) {
		t.Helper()
		if err := memory.ApplyMemoryChanges(store, ctx, "replacement", changes); err != nil {
			t.Fatal(err)
		}
	}

	// The repeated deletion fails after the last reference has been removed.
	stale := append(edges, edges[0])
	if err := memory.ApplyMemoryChanges(store, ctx, "", memory.Changes{Deletions: stale}); err == nil {
		t.Fatal("expected stale deletion to roll back the transaction")
	}
	checkSources(t, store, "original")

	apply(memory.Changes{Deletions: edges[1:]})
	checkSources(t, store, "original")
	apply(memory.Changes{
		Types: map[graph.Entity]graph.EntityType{"D": "Technology"},
		Updates: []memory.MemoryUpdate{{
			Edge: edges[0], Replacement: memory.Memory{Subject: "A", Relation: "使用", Object: "D"},
		}},
	})
	checkSources(t, store, "replacement")

	remaining, err := memory.QueryRelatedMemories(store, ctx, []memory.Memory{{Subject: "A"}})
	if err != nil || len(remaining) != 1 {
		t.Fatal("expected the updated edge")
	}
	apply(memory.Changes{Deletions: remaining})
	checkSources(t, store)
}

func TestSourceCleanupOnMerge(t *testing.T) {
	store := seededStore(t)
	ctx := t.Context()
	for _, name := range []graph.Entity{"D", "E"} {
		fact := memory.Memory{Subject: "A", Relation: "使用", Object: name}
		if err := memory.ApplyMemoryChanges(store, ctx, string(name), memory.Changes{
			Types:     map[graph.Entity]graph.EntityType{name: "Technology"},
			Additions: []memory.Memory{fact},
		}); err != nil {
			t.Fatal(err)
		}
	}
	checkSources(t, store, "original", "D", "E")
	if _, err := store.Exec(`UPDATE edge SET weight = CASE source_message_id WHEN 2 THEN 0.9 ELSE 0.2 END,
		update_at = source_message_id WHERE source_message_id IN (2, 3)`); err != nil {
		t.Fatal(err)
	}
	changes := memory.Changes{Merges: []memory.EntityMerge{{Target: "D", Sources: []graph.Entity{"E"}}}}
	if err := memory.ApplyMemoryChanges(store, ctx, "", changes); err != nil {
		t.Fatal(err)
	}
	checkSources(t, store, "original", "E")
	edges, err := memory.QueryRelatedMemories(store, ctx, []memory.Memory{{Object: "D"}})
	if err != nil || len(edges) != 1 || edges[0].Weight != 0.9 || edges[0].Time != 3 || edges[0].SourceMessageID != 3 {
		t.Fatalf("expected maximum weight and latest evidence, got %+v, err %v", edges, err)
	}
}
