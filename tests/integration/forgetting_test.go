package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chail233/gomory/internal/api"
	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/memory"
	"github.com/chail233/gomory/internal/storage/sqlite"
)

func TestForgettingLimitOnRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := startConfigured(t, dir, "")
		store := openStore(t, dir)
		add := func(source string, object graph.Entity) {
			t.Helper()
			if err := memory.ApplyMemoryChanges(store, t.Context(), source, memory.Changes{
				Types: map[graph.Entity]graph.EntityType{"A": "Person", object: "Technology"},
				Additions: []memory.Memory{
					{Subject: "A", Relation: "使用", Object: object},
				},
			}); err != nil {
				t.Fatal(err)
			}
		}
		add("weak", "B")
		add("old", "C")
		if _, err := store.Exec(`UPDATE edge SET weight = CASE id WHEN 1 THEN 0.01 ELSE 0.9 END;
			INSERT INTO node_alias SELECT id,'old-alias' FROM node WHERE entity='C'`); err != nil {
			t.Fatal(err)
		}
		add("new", "D")
		add("another", "E")
		if _, err := store.Exec("UPDATE edge SET weight_updated_at=weight_updated_at-60*86400 WHERE id=2"); err != nil {
			t.Fatal(err)
		}
		checkSources(t, store, "weak", "old", "new", "another")
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		// After removing the weak edge, only one more needs to go.
		// The stored 0.9 has decayed to 0.225, weaker than both new edges.
		startConfigured(t, dir, `,"max_memories":2`)
		checkSources(t, store, "new", "another")
		var leftovers int
		err := store.QueryRow(`SELECT (SELECT count(*) FROM node WHERE entity='C') + (SELECT count(*) FROM node_alias)`).Scan(&leftovers)
		if err != nil || leftovers != 0 {
			t.Fatalf("orphaned endpoints or aliases: %d, err %v", leftovers, err)
		}
	})
}

func TestForgettingLimitWithoutThreshold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		startConfigured(t, dir, `,"max_memories":2,"forgetting_threshold":0`)
		store := openStore(t, dir)
		if err := memory.ApplyMemoryChanges(store, t.Context(), "shared", memory.Changes{
			Types: map[graph.Entity]graph.EntityType{"A": "Person", "B": "Technology",
				"C": "Person", "D": "Technology",
				"E": "Person", "F": "Technology",
				"G": "Person", "H": "Technology"},
			Additions: []memory.Memory{
				{Subject: "A", Relation: "使用", Object: "B"},
				{Subject: "C", Relation: "使用", Object: "D"},
				{Subject: "E", Relation: "使用", Object: "F"},
				{Subject: "G", Relation: "使用", Object: "H"},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Exec("UPDATE edge SET update_at=CASE id WHEN 1 THEN 3 WHEN 4 THEN 1 ELSE 2 END"); err != nil {
			t.Fatal(err)
		}
		check := func(want string) {
			t.Helper()
			var ids string
			if err := store.QueryRow("SELECT group_concat(id ORDER BY id) FROM edge").Scan(&ids); err != nil || ids != want {
				t.Fatalf("got edges %q, want %q, err %v", ids, want, err)
			}
		}
		check("1,2,3,4")
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		check("1,3")
		checkSources(t, store, "shared")
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		check("1,3")
	})
}

func TestForgettingOnRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := startConfigured(t, dir, "")
		store := openStore(t, dir)
		if err := memory.ApplyMemoryChanges(store, t.Context(), "original", memory.Changes{
			Types: map[graph.Entity]graph.EntityType{"A": "Person", "B": "Technology", "C": "Technology"},
			Additions: []memory.Memory{
				{Subject: "A", Relation: "使用", Object: "B"},
				{Subject: "A", Relation: "使用", Object: "C"},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Exec(`
			UPDATE edge SET weight=0.8 WHERE id=1;
			INSERT INTO node_alias SELECT id, entity || '-alias' FROM node;
			INSERT INTO node(entity) VALUES ('unrelated');`); err != nil {
			t.Fatal(err)
		}
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(120 * 24 * time.Hour)
		// After four half-lives B is exactly at the threshold, C below it.
		startConfigured(t, dir, "")
		checkSources(t, store, "original")
		var nodes, aliases string
		if err := store.QueryRow(`SELECT group_concat(entity ORDER BY entity) FROM node`).Scan(&nodes); err != nil || nodes != "A,B,unrelated" {
			t.Fatalf("remaining nodes %q, err %v", nodes, err)
		}
		if err := store.QueryRow(`SELECT group_concat(alias ORDER BY alias) FROM node_alias`).Scan(&aliases); err != nil || aliases != "A-alias,B-alias" {
			t.Fatalf("remaining aliases %q, err %v", aliases, err)
		}
		time.Sleep(23 * time.Hour)
		checkSources(t, store, "original")
		time.Sleep(time.Hour)
		synctest.Wait()
		checkSources(t, store)
	})
}

func TestForgettingDisabled(t *testing.T) {
	for _, setting := range []string{`,"forgetting_enabled":false`, `,"decay_enabled":false`, `,"forgetting_threshold":0`} {
		t.Run(setting, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				g := startConfigured(t, dir, setting)
				store := openStore(t, dir)
				addWeakMemory(t, store)
				if err := g.Close(); err != nil {
					t.Fatal(err)
				}
				startConfigured(t, dir, setting)
				time.Sleep(48 * time.Hour)
				synctest.Wait()
				checkSources(t, store, "weak")
			})
		})
	}
}

func TestForgettingStopsWhenServiceIsReconfigured(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := startConfigured(t, dir, "")
		store := openStore(t, dir)
		path := filepath.Join(dir, "config.json")
		if err := os.WriteFile(path, []byte(configBase+`,"forgetting_enabled":false}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := g.StartWithPaths(t.Context(), path, dir); err != nil {
			t.Fatal(err)
		}
		addWeakMemory(t, store)
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		checkSources(t, store, "weak")
	})
}

func addWeakMemory(t *testing.T, store *sqlite.Store) {
	t.Helper()
	if err := memory.ApplyMemoryChanges(store, t.Context(), "weak", memory.Changes{
		Types: map[graph.Entity]graph.EntityType{"A": "Person", "B": "Technology"},
		Additions: []memory.Memory{
			{Subject: "A", Relation: "使用", Object: "B"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec("UPDATE edge SET weight=0"); err != nil {
		t.Fatal(err)
	}
}

func TestForgettingRollbackAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := startConfigured(t, dir, "")
		store := openStore(t, dir)
		addWeakMemory(t, store)
		if _, err := store.Exec(`
			INSERT INTO node_alias VALUES(1,'alias');
			CREATE TRIGGER fail_cleanup BEFORE DELETE ON node
			BEGIN SELECT RAISE(ABORT, 'cleanup failed'); END;`); err != nil {
			t.Fatal(err)
		}
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		g = startConfigured(t, dir, `,"forgetting_interval_hours":0.5`)
		checkSources(t, store, "weak")
		result, err := g.Query(t.Context(), `[{"subject":"alias"}]`)
		if err != nil || len(result.Memories) != 1 {
			t.Fatalf("expected edge and alias after rollback: %+v, err %v", result, err)
		}
		if _, err := store.Exec("DROP TRIGGER fail_cleanup"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Minute)
		synctest.Wait()
		checkSources(t, store)
	})
}

func forgettingConfig(threshold float64) api.GomoryConfig {
	cfg := decayConfig()
	cfg.ForgettingEnabled = true
	cfg.ForgettingThreshold = threshold
	cfg.ForgettingIntervalHours = api.DefaultForgettingIntervalHours
	return cfg
}

func TestForgettingCancellationWhilePushHoldsLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := testStore(t)
		model := &concurrentModel{firstPlanning: make(chan struct{}), releaseFirst: make(chan struct{})}
		g := startService(t, store, model, forgettingConfig(0.05))
		addWeakMemory(t, store)

		// Block a real Push at the planning call while the cleanup ticker fires.
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- g.Push(ctx, "first") }()
		select {
		case <-model.firstPlanning:
		case err := <-done:
			t.Fatalf("push stopped before planning: %v", err)
		}
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		checkSources(t, store, "weak")
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("push returned %v", err)
		}
	})
}

func TestForgettingAfterReinforcement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := testStore(t)
		model := &scriptedModel{responses: []string{useB, `{"actions":[{"action":"REINFORCE","edge_id":1}],"merges":[]}`}}
		g := startService(t, store, model, forgettingConfig(0.08))
		addWeakMemory(t, store)
		result, err := g.Query(t.Context(), `[{"subject":"A"}]`)
		if err != nil || len(result.Memories) != 1 || result.Memories[0].Weight != 0 {
			t.Fatalf("weak memory unavailable before cleanup: %+v, err %v", result, err)
		}
		if err := g.Push(t.Context(), "confirmation"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		checkSources(t, store, "weak")
		// The reinforced weight falls below the custom threshold after ten days.
		time.Sleep(9 * 24 * time.Hour)
		synctest.Wait()
		checkSources(t, store)
	})
}
