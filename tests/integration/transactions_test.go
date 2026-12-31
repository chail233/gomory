package integration

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/memory"
)

func TestActionRollbackAndNoOp(t *testing.T) {
	store := seededStore(t)
	ctx := t.Context()
	edges, err := memory.QueryRelatedMemories(store, ctx, []memory.Memory{{Subject: "A", Object: "B"}})
	if err != nil || len(edges) != 4 {
		t.Fatal("missing candidates")
	}
	first, second := edges[0], edges[1]
	changes := memory.Changes{
		Deletions: []memory.StoredEdge{second},
		Updates:   []memory.MemoryUpdate{{Edge: first, Replacement: memory.Memory{Subject: "A", Relation: "使用", Object: "C"}}},
	}
	if err := memory.ApplyMemoryChanges(store, ctx, "collision", changes); err == nil {
		t.Fatal("accepted duplicate target")
	}
	changes.Updates[0].Edge.SourceMessageID++
	changes.Updates[0].Replacement.Object = "D"
	changes.Types = map[graph.Entity]graph.EntityType{"D": "Technology"}
	if err := memory.ApplyMemoryChanges(store, ctx, "stale", changes); err == nil {
		t.Fatal("accepted stale candidate")
	}
	for _, batch := range []memory.Changes{
		{}, {Additions: []memory.Memory{first.Memory}}, {Deletions: []memory.StoredEdge{second}},
	} {
		if err := memory.ApplyMemoryChanges(store, ctx, "unused", batch); err != nil {
			t.Fatalf("unexpected write failure (%T)", err)
		}
	}
	var sources, nodes, facts int
	err = store.QueryRow("SELECT (SELECT COUNT(*) FROM source_message), (SELECT COUNT(*) FROM node), (SELECT COUNT(*) FROM edge)").Scan(&sources, &nodes, &facts)
	if err != nil || sources != 1 || nodes != 3 || facts != 3 {
		t.Fatal("unexpected partial writes or unused source messages")
	}
}

func TestUpdateResetsWeightBeforeMerge(t *testing.T) {
	store := seededStore(t)
	ctx := t.Context()
	// Replace A 喜欢 B with A 使用 B while merging C into B.
	// The old 喜欢 weight must not compete with either 使用 edge.
	if _, err := store.Exec(`UPDATE edge SET weight = CASE id
		WHEN 1 THEN 0.2 WHEN 2 THEN 0.95 WHEN 3 THEN 0.1 WHEN 4 THEN 0.8 END`); err != nil {
		t.Fatal(err)
	}
	facts := []memory.Memory{{Subject: "A"}}
	edges, err := memory.QueryRelatedMemories(store, ctx, facts)
	if err != nil || len(edges) != 4 {
		t.Fatalf("expected four original edges, got %v, err %v", edges, err)
	}
	changes := memory.Changes{
		Updates: []memory.MemoryUpdate{{
			Edge: edges[1], Replacement: memory.Memory{Subject: "A", Relation: "使用", Object: "B"},
		}},
		Merges: []memory.EntityMerge{{Target: "B", Sources: []graph.Entity{"C"}}},
	}
	if err := memory.ApplyMemoryChanges(store, ctx, "replacement", changes); err != nil {
		t.Fatal(err)
	}
	edges, err = memory.QueryRelatedMemories(store, ctx, facts)
	if err != nil || len(edges) != 2 {
		t.Fatalf("expected two merged edges, got %v, err %v", edges, err)
	}
	if edges[0].ID != 2 || edges[0].SourceMessageID != 2 || edges[0].Weight != 0.8 {
		t.Fatalf("expected replacement evidence with strongest matching weight, got %+v", edges[0])
	}
	if edges[1].Relation != "推荐" || edges[1].Weight != 0.1 {
		t.Fatalf("unrelated edge changed: %+v", edges[1])
	}
}

func TestReinforcementRollsBackWithBatch(t *testing.T) {
	ctx := t.Context()
	store := seededStore(t)
	edges, err := memory.QueryRelatedMemories(store, ctx, []memory.Memory{{Subject: "A"}})
	if err != nil || len(edges) != 4 {
		t.Fatalf("candidates: %v, err %v", edges, err)
	}
	changes := memory.Changes{
		Reinforcements:    []memory.StoredEdge{edges[0]},
		ReinforcementRate: 0.1,
		Merges:            []memory.EntityMerge{{Target: "C", Sources: []graph.Entity{"B"}}},
		Deletions:         []memory.StoredEdge{edges[2]},
	}
	// Stale evidence must not redirect an action to a different surviving edge.
	changes.Reinforcements[0].SourceMessageID++
	if err := memory.ApplyMemoryChanges(store, ctx, "", changes); err == nil {
		t.Fatal("accepted stale reinforcement")
	}
	changes.Reinforcements[0] = edges[0]
	changes.Types = map[graph.Entity]graph.EntityType{"D": "Technology"}
	changes.Additions = []memory.Memory{{Subject: "A", Relation: "使用", Object: "D"}}
	if _, err := store.Exec(`CREATE TRIGGER stop_after_reinforcement BEFORE INSERT ON edge
		WHEN EXISTS (SELECT 1 FROM edge WHERE weight > 0.5)
		BEGIN SELECT RAISE(ABORT, 'forced failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := memory.ApplyMemoryChanges(store, ctx, "unused", changes); err == nil || !strings.Contains(err.Error(), "forced failure") {
		t.Fatalf("expected failure after reinforcement, got %v", err)
	}
	got, err := memory.QueryRelatedMemories(store, ctx, []memory.Memory{{Subject: "A"}})
	if err != nil || !slices.Equal(got, edges) {
		t.Fatalf("batch left partial changes: %v, err %v", got, err)
	}
	checkSources(t, store, "original")
}

func TestForgettingLimitRollsBackThresholdDeletion(t *testing.T) {
	store := seededStore(t)
	ctx := t.Context()
	if _, err := store.Exec(`
		UPDATE edge SET weight=0 WHERE id=1;
		CREATE TRIGGER fail_limit BEFORE DELETE ON edge WHEN OLD.id != 1
		BEGIN SELECT RAISE(ABORT, 'limit failed'); END;`); err != nil {
		t.Fatal(err)
	}
	decay := memory.DecayContext{Now: time.Now().Unix(), HalfLifeSeconds: 30 * 86400}
	if n, err := memory.ForgetWeakMemories(ctx, store, decay, 0.05, 2); err == nil || n != 0 {
		t.Fatalf("expected rollback, got deleted=%d, err %v", n, err)
	}
	var remaining int
	if err := store.QueryRow("SELECT count(*) FROM edge").Scan(&remaining); err != nil || remaining != 4 {
		t.Fatalf("expected all four edges after rollback, got %d, err %v", remaining, err)
	}
	if _, err := store.Exec("DROP TRIGGER fail_limit"); err != nil {
		t.Fatal(err)
	}
	if n, err := memory.ForgetWeakMemories(ctx, store, decay, 0.05, 2); err != nil || n != 2 {
		t.Fatalf("expected one deletion per rule, got deleted=%d, err %v", n, err)
	}
}
