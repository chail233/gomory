package api

import (
	"encoding/json/v2"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gomory/internal/graph"
	"gomory/internal/memory"
)

func TestReinforcementConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if _, err := loadConfig(path); !errors.Is(err, ErrConfigCreated) {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var template struct {
		Rate float64 `json:"reinforcement_rate"`
	}
	if err := json.Unmarshal(data, &template); err != nil || template.Rate != 0.1 {
		t.Errorf("template rate = %v, err %v", template.Rate, err)
	}
	for _, rate := range []string{"-0.01", "1.01", `"invalid"`} {
		config := `{"base_url":"http://localhost","api_key":"test","model":"test","reinforcement_rate":` + rate + `}`
		if err := os.WriteFile(path, []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadConfig(path); err == nil {
			t.Errorf("accepted rate %s", rate)
		}
	}
}

func TestReinforceOnlyChangesWeight(t *testing.T) {
	for _, tc := range []struct {
		name, setting string
		first, second float64
	}{
		{"default", "", 0.55, 0.595},
		{"custom", `,"reinforcement_rate":0.2`, 0.6, 0.68},
		{"disabled", `,"reinforcement_rate":0`, 0.5, 0.5},
		{"maximum", `,"reinforcement_rate":1`, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.json")
			config := `{"base_url":"http://localhost","api_key":"test","model":"test","decay_enabled":false` + tc.setting + `}`
			if err := os.WriteFile(path, []byte(config), 0600); err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			g := NewGomoryService()
			if err := g.StartWithPaths(ctx, path, dir); err != nil {
				t.Fatal(err)
			}
			defer g.Close()
			if err := memory.ApplyMemoryChanges(g.store, ctx, "original", memory.Changes{Types: map[graph.Entity]graph.EntityType{"小林": "Person", "Go": "Technology"}, Additions: []memory.Memory{
				{Subject: "小林", Relation: "使用", Object: "Go"},
			}}); err != nil {
				t.Fatal(err)
			}
			if _, err := g.store.Exec("UPDATE edge SET update_at=123"); err != nil {
				t.Fatal(err)
			}
			const facts = `{"entities":[{"id":1,"name":"小林","type":"Person"},{"id":2,"name":"Go","type":"Technology"}],
		"memories":[{"subject":1,"relation":"使用","object":2}]}`
			const plan = `{"actions":[{"action":"REINFORCE","edge_id":1}],"merges":[]}`
			model := &scriptedModel{responses: []string{facts, plan, facts, plan}}
			g.languageClient = model
			for i, want := range []float64{tc.first, tc.second} {
				if err := g.Push(ctx, "小林今天又用 Go 写了一个 HTTP 服务。"); err != nil {
					t.Fatal(err)
				}
				if len(model.inputs) != 2*(i+1) || strings.Contains(model.inputs[2*i+1], `"weight"`) {
					t.Fatal("unexpected model calls or weight exposed to model")
				}
				result, err := g.Query(ctx, `[{"subject":"小林"}]`)
				if err != nil || len(result.Memories) != 1 {
					t.Fatalf("query: %v, err %v", result, err)
				}
				got := result.Memories[0]
				if math.Abs(got.Weight-want) > 1e-12 || got.Time != 123 || got.SourceMessageID != 1 || got.Relation != "使用" || got.Object != "Go" {
					t.Fatalf("got %+v, want weight %v with original fact and evidence", got, want)
				}
				checkSources(t, g.store, "original")
			}
		})
	}
}

func TestReinforceAfterMerge(t *testing.T) {
	for _, actions := range []string{
		`{"action":"REINFORCE","edge_id":1}`,
		`{"action":"REINFORCE","edge_id":1},{"action":"REINFORCE","edge_id":4}`,
	} {
		store := testStore(t)
		if _, err := store.Exec(`UPDATE edge SET weight = CASE id WHEN 4 THEN 0.8 ELSE 0.5 END, update_at = id`); err != nil {
			t.Fatal(err)
		}
		model := &scriptedModel{responses: []string{
			`{"entities":[{"id":1,"name":"A","type":"Person"},{"id":2,"name":"B","type":"Technology"}],
		"memories":[{"subject":1,"relation":"使用","object":2}]}`,
			`{"actions":[` + actions + `],"merges":[{"target":"C","sources":["B"]}]}`,
		}}
		g := &Gomory{store: store, languageClient: model, config: defaultConfig().GomoryConfig}
		g.config.DecayEnabled = false
		if err := g.Push(t.Context(), "B 也叫 C，A 仍在使用 B。"); err != nil {
			t.Fatal(err)
		}
		result, err := g.Query(t.Context(), `[{"subject":"A","object":"C"}]`)
		if err != nil || len(result.Memories) != 3 {
			t.Fatalf("query: %v, err %v", result, err)
		}
		first := result.Memories[0]
		if first.Relation != "使用" || first.Time != 4 || math.Abs(first.Weight-0.82) > 1e-12 ||
			result.Memories[1].Weight != 0.5 || result.Memories[2].Weight != 0.5 {
			t.Fatalf("expected one reinforcement of merged maximum: %+v", result.Memories)
		}
		checkSources(t, store, "original")
	}
}

func TestReinforcementRollsBackWithBatch(t *testing.T) {
	ctx := t.Context()
	store := testStore(t)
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
