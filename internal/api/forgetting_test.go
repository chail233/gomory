package api

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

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
		Enabled   bool    `json:"forgetting_enabled"`
		Threshold float64 `json:"forgetting_threshold"`
		Hours     float64 `json:"forgetting_interval_hours"`
	}
	if err := json.Unmarshal(data, &template); err != nil || !template.Enabled || template.Threshold != 0.05 || template.Hours != 24 {
		t.Fatalf("unexpected template %+v, err %v", template, err)
	}
	for _, setting := range []string{
		`"forgetting_enabled":1`, `"forgetting_threshold":-0.1`, `"forgetting_threshold":0.5`,
		`"forgetting_interval_hours":0`, `"forgetting_interval_hours":-1`,
		`"forgetting_interval_hours":1e-16`, `"forgetting_interval_hours":1e20`,
	} {
		if err := os.WriteFile(path, []byte(forgettingBase+","+setting+"}"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadConfig(path); err == nil {
			t.Errorf("accepted %s", setting)
		}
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
		if err := memory.ApplyMemoryChanges(g.store, t.Context(), "original", memory.Changes{Additions: []memory.Memory{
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
	if err := memory.ApplyMemoryChanges(g.store, t.Context(), "weak", memory.Changes{Additions: []memory.Memory{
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
			`[{"subject":"A","relation":"使用","object":"B"}]`,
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
