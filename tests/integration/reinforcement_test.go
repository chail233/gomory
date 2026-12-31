package integration

import (
	"math"
	"strings"
	"testing"

	"github.com/chail233/gomory/internal/api"
	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/memory"
)

func TestReinforceOnlyChangesWeight(t *testing.T) {
	for _, tc := range []struct {
		name          string
		rate          float64
		first, second float64
	}{
		{"default", api.DefaultReinforcementRate, 0.55, 0.595},
		{"custom", 0.2, 0.6, 0.68},
		{"disabled", 0, 0.5, 0.5},
		{"maximum", 1, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := testStore(t)
			if err := memory.ApplyMemoryChanges(store, ctx, "original", memory.Changes{
				Types: map[graph.Entity]graph.EntityType{"小林": "Person", "Go": "Technology"},
				Additions: []memory.Memory{
					{Subject: "小林", Relation: "使用", Object: "Go"},
				},
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Exec("UPDATE edge SET update_at=123"); err != nil {
				t.Fatal(err)
			}
			const facts = `{"entities":[{"id":1,"name":"小林","type":"Person"},{"id":2,"name":"Go","type":"Technology"}],
		"memories":[{"subject":1,"relation":"使用","object":2}]}`
			const plan = `{"actions":[{"action":"REINFORCE","edge_id":1}],"merges":[]}`
			model := &scriptedModel{responses: []string{facts, plan, facts, plan}}
			g := startService(t, store, model, api.GomoryConfig{ReinforcementRate: tc.rate})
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
				checkSources(t, store, "original")
			}
		})
	}
}

func TestReinforceAfterMerge(t *testing.T) {
	for _, actions := range []string{
		`{"action":"REINFORCE","edge_id":1}`,
		`{"action":"REINFORCE","edge_id":1},{"action":"REINFORCE","edge_id":4}`,
	} {
		store := seededStore(t)
		if _, err := store.Exec(`UPDATE edge SET weight = CASE id WHEN 4 THEN 0.8 ELSE 0.5 END, update_at = id`); err != nil {
			t.Fatal(err)
		}
		model := &scriptedModel{responses: []string{
			useB,
			`{"actions":[` + actions + `],"merges":[{"target":"C","sources":["B"]}]}`,
		}}
		g := startService(t, store, model, api.GomoryConfig{ReinforcementRate: api.DefaultReinforcementRate})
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
