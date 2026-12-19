package api

import (
	"context"
	"slices"
	"testing"
	"time"

	"gomory/internal/graph"
	"gomory/internal/memory"
	"gomory/internal/storage/sqlite"
)

func checkSources(t *testing.T, store *sqlite.Store, want ...string) {
	t.Helper()
	rows, err := store.Query("SELECT message FROM source_message ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var message string
		if err := rows.Scan(&message); err != nil {
			t.Fatal(err)
		}
		got = append(got, message)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("sources = %q, want %q", got, want)
	}
}

func TestSourceCleanupOnLastReference(t *testing.T) {
	store := testStore(t)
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
	apply(memory.Changes{Types: map[graph.Entity]graph.EntityType{"D": "Technology"}, Updates: []memory.MemoryUpdate{{
		Edge: edges[0], Replacement: memory.Memory{Subject: "A", Relation: "使用", Object: "D"},
	}}})
	checkSources(t, store, "replacement")

	remaining, err := memory.QueryRelatedMemories(store, ctx, []memory.Memory{{Subject: "A"}})
	if err != nil || len(remaining) != 1 {
		t.Fatal("expected the updated edge")
	}
	apply(memory.Changes{Deletions: remaining})
	checkSources(t, store)
}

func TestSourceCleanupOnMerge(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	for _, name := range []graph.Entity{"D", "E"} {
		fact := memory.Memory{Subject: "A", Relation: "使用", Object: name}
		if err := memory.ApplyMemoryChanges(store, ctx, string(name), memory.Changes{Types: map[graph.Entity]graph.EntityType{name: "Technology"}, Additions: []memory.Memory{fact}}); err != nil {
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

func TestQueryDuringSourceCleanup(t *testing.T) {
	g := &Gomory{store: testStore(t)}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		for range 20 {
			// Move all four edges to a new source, retiring the previous one.
			_, err := g.store.ExecContext(ctx, `
				INSERT INTO source_message (message) VALUES ('next');
				UPDATE edge SET source_message_id = last_insert_rowid()
			`)
			if err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for range 20 {
		result, err := g.Query(ctx, `[{"subject":"A","object":"B"},{"object":"C"}]`)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Memories) != 4 || len(result.Messages) != 1 {
			t.Fatal("query mixed different snapshots")
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	checkSources(t, g.store, "next")
}
