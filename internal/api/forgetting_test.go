package api

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"gomory/internal/graph"
	"gomory/internal/memory"
)

const forgettingBase = `{"base_url":"http://localhost","api_key":"test","model":"test"`

func TestForgettingConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if _, err := loadConfig(path); !errors.Is(err, ErrConfigCreated) {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var template struct {
		Enabled     bool    `json:"forgetting_enabled"`
		Threshold   float64 `json:"forgetting_threshold"`
		Hours       float64 `json:"forgetting_interval_hours"`
		MaxMemories *int    `json:"max_memories"`
	}
	if err := json.Unmarshal(data, &template); err != nil || !template.Enabled || template.Threshold != 0.05 || template.Hours != 24 ||
		template.MaxMemories == nil || *template.MaxMemories != 0 {
		t.Fatalf("unexpected template %+v, err %v", template, err)
	}
	for _, setting := range []string{
		`"forgetting_enabled":1`, `"forgetting_threshold":-0.1`, `"forgetting_threshold":0.5`,
		`"forgetting_interval_hours":0`, `"forgetting_interval_hours":-1`,
		`"forgetting_interval_hours":1e-16`, `"forgetting_interval_hours":1e20`,
		`"max_memories":-1`, `"max_memories":1.5`,
	} {
		if err := os.WriteFile(path, []byte(forgettingBase+","+setting+"}"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadConfig(path); err == nil {
			t.Errorf("accepted %s", setting)
		}
	}
}

func TestForgettingLimitOnRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := startForgettingTest(t, dir, "")
		add := func(source string, object graph.Entity) {
			t.Helper()
			if err := memory.ApplyMemoryChanges(g.store, t.Context(), source, memory.Changes{Types: map[graph.Entity]graph.EntityType{"A": "Person", object: "Technology"}, Additions: []memory.Memory{
				{Subject: "A", Relation: "使用", Object: object},
			}}); err != nil {
				t.Fatal(err)
			}
		}
		add("weak", "B")
		add("old", "C")
		if _, err := g.store.Exec(`UPDATE edge SET weight = CASE id WHEN 1 THEN 0.01 ELSE 0.9 END;
			INSERT INTO node_alias SELECT id,'old-alias' FROM node WHERE entity='C'`); err != nil {
			t.Fatal(err)
		}
		add("new", "D")
		add("another", "E")
		if _, err := g.store.Exec("UPDATE edge SET weight_updated_at=weight_updated_at-60*86400 WHERE id=2"); err != nil {
			t.Fatal(err)
		}
		checkSources(t, g.store, "weak", "old", "new", "another")
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		// After removing the weak edge, only one more needs to go.
		// The stored 0.9 has decayed to 0.225, weaker than both new edges.
		g = startForgettingTest(t, dir, `,"max_memories":2`)
		checkSources(t, g.store, "new", "another")
		var leftovers int
		err := g.store.QueryRow(`SELECT (SELECT count(*) FROM node WHERE entity='C') + (SELECT count(*) FROM node_alias)`).Scan(&leftovers)
		if err != nil || leftovers != 0 {
			t.Fatalf("orphaned endpoints or aliases: %d, err %v", leftovers, err)
		}
	})
}

func TestForgettingLimitWithoutThreshold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := startForgettingTest(t, t.TempDir(), `,"max_memories":2,"forgetting_threshold":0`)
		if err := memory.ApplyMemoryChanges(g.store, t.Context(), "shared", memory.Changes{Types: map[graph.Entity]graph.EntityType{"A": "Person", "B": "Technology", "C": "Person", "D": "Technology", "E": "Person", "F": "Technology", "G": "Person", "H": "Technology"}, Additions: []memory.Memory{
			{Subject: "A", Relation: "使用", Object: "B"},
			{Subject: "C", Relation: "使用", Object: "D"},
			{Subject: "E", Relation: "使用", Object: "F"},
			{Subject: "G", Relation: "使用", Object: "H"},
		}}); err != nil {
			t.Fatal(err)
		}
		if _, err := g.store.Exec("UPDATE edge SET update_at=CASE id WHEN 1 THEN 3 WHEN 4 THEN 1 ELSE 2 END"); err != nil {
			t.Fatal(err)
		}
		check := func(want string) {
			t.Helper()
			var ids string
			if err := g.store.QueryRow("SELECT group_concat(id ORDER BY id) FROM edge").Scan(&ids); err != nil || ids != want {
				t.Fatalf("got edges %q, want %q, err %v", ids, want, err)
			}
		}
		check("1,2,3,4")
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		check("1,3")
		checkSources(t, g.store, "shared")
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		check("1,3")
	})
}

func TestForgettingLimitRollsBackThresholdDeletion(t *testing.T) {
	store := testStore(t)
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

func startForgettingTest(t *testing.T, dir, settings string) *Gomory {
	t.Helper()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(forgettingBase+settings+"}"), 0600); err != nil {
		t.Fatal(err)
	}
	g := NewGomoryService()
	if err := g.StartWithPaths(t.Context(), path, dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := g.Close(); err != nil {
			t.Error(err)
		}
	})
	return g
}

func TestForgettingOnRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := startForgettingTest(t, dir, "")
		if err := memory.ApplyMemoryChanges(g.store, t.Context(), "original", memory.Changes{Types: map[graph.Entity]graph.EntityType{"A": "Person", "B": "Technology", "C": "Technology"}, Additions: []memory.Memory{
			{Subject: "A", Relation: "使用", Object: "B"},
			{Subject: "A", Relation: "使用", Object: "C"},
		}}); err != nil {
			t.Fatal(err)
		}
		if _, err := g.store.Exec(`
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
		g = startForgettingTest(t, dir, "")
		checkSources(t, g.store, "original")
		var nodes, aliases string
		if err := g.store.QueryRow(`SELECT group_concat(entity ORDER BY entity) FROM node`).Scan(&nodes); err != nil || nodes != "A,B,unrelated" {
			t.Fatalf("remaining nodes %q, err %v", nodes, err)
		}
		if err := g.store.QueryRow(`SELECT group_concat(alias ORDER BY alias) FROM node_alias`).Scan(&aliases); err != nil || aliases != "A-alias,B-alias" {
			t.Fatalf("remaining aliases %q, err %v", aliases, err)
		}
		time.Sleep(23 * time.Hour)
		checkSources(t, g.store, "original")
		time.Sleep(time.Hour)
		synctest.Wait()
		checkSources(t, g.store)
	})
}

func TestForgettingDisabled(t *testing.T) {
	for _, setting := range []string{`,"forgetting_enabled":false`, `,"decay_enabled":false`, `,"forgetting_threshold":0`} {
		t.Run(setting, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				g := startForgettingTest(t, dir, setting)
				addWeakMemory(t, g)
				if err := g.Close(); err != nil {
					t.Fatal(err)
				}
				g = startForgettingTest(t, dir, setting)
				time.Sleep(48 * time.Hour)
				synctest.Wait()
				checkSources(t, g.store, "weak")
			})
		})
	}
}

func TestForgettingStopsWhenServiceIsReconfigured(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := startForgettingTest(t, dir, "")
		path := filepath.Join(dir, "config.json")
		if err := os.WriteFile(path, []byte(forgettingBase+`,"forgetting_enabled":false}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := g.StartWithPaths(t.Context(), path, dir); err != nil {
			t.Fatal(err)
		}
		addWeakMemory(t, g)
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		checkSources(t, g.store, "weak")
	})
}

func addWeakMemory(t *testing.T, g *Gomory) {
	t.Helper()
	if err := memory.ApplyMemoryChanges(g.store, t.Context(), "weak", memory.Changes{Types: map[graph.Entity]graph.EntityType{"A": "Person", "B": "Technology"}, Additions: []memory.Memory{
		{Subject: "A", Relation: "使用", Object: "B"},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.Exec("UPDATE edge SET weight=0"); err != nil {
		t.Fatal(err)
	}
}

func TestForgettingRollbackAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := startForgettingTest(t, dir, "")
		addWeakMemory(t, g)
		if _, err := g.store.Exec(`
			INSERT INTO node_alias VALUES(1,'alias');
			CREATE TRIGGER fail_cleanup BEFORE DELETE ON node
			BEGIN SELECT RAISE(ABORT, 'cleanup failed'); END;`); err != nil {
			t.Fatal(err)
		}
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		g = startForgettingTest(t, dir, `,"forgetting_interval_hours":0.5`)
		checkSources(t, g.store, "weak")
		result, err := g.Query(t.Context(), `[{"subject":"alias"}]`)
		if err != nil || len(result.Memories) != 1 {
			t.Fatalf("expected edge and alias after rollback: %+v, err %v", result, err)
		}
		if _, err := g.store.Exec("DROP TRIGGER fail_cleanup"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Minute)
		synctest.Wait()
		checkSources(t, g.store)
	})
}

func TestForgettingCancellationWhilePushHoldsLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := startForgettingTest(t, t.TempDir(), "")
		addWeakMemory(t, g)
		g.writeMu.Lock()
		defer g.writeMu.Unlock()
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		checkSources(t, g.store, "weak")
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestForgettingAfterReinforcement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := startForgettingTest(t, t.TempDir(), `,"forgetting_threshold":0.08`)
		addWeakMemory(t, g)
		result, err := g.Query(t.Context(), `[{"subject":"A"}]`)
		if err != nil || len(result.Memories) != 1 || result.Memories[0].Weight != 0 {
			t.Fatalf("weak memory unavailable before cleanup: %+v, err %v", result, err)
		}
		g.languageClient = &scriptedModel{responses: []string{
			`{"entities":[{"id":1,"name":"A","type":"Person"},{"id":2,"name":"B","type":"Technology"}],
		"memories":[{"subject":1,"relation":"使用","object":2}]}`,
			`{"actions":[{"action":"REINFORCE","edge_id":1}],"merges":[]}`,
		}}
		if err := g.Push(t.Context(), "confirmation"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		checkSources(t, g.store, "weak")
		// The reinforced weight falls below the custom threshold after ten days.
		time.Sleep(9 * 24 * time.Hour)
		synctest.Wait()
		checkSources(t, g.store)
	})
}
