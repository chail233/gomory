package integration

import (
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chail233/gomory/internal/api"
	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/memory"
)

func decayConfig() api.GomoryConfig {
	return api.GomoryConfig{DecayEnabled: true, HalfLifeDays: api.DefaultHalfLifeDays, ReinforcementRate: api.DefaultReinforcementRate}
}

func TestDecayUsesElapsedTimeWithoutWriting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := seededStore(t)
		cfg := api.GomoryConfig{DecayEnabled: true, HalfLifeDays: 0.5}
		if _, err := store.Exec("UPDATE edge SET weight_updated_at = weight_updated_at + 3600 WHERE id=1"); err != nil {
			t.Fatal(err)
		}
		check := func(want float64) {
			t.Helper()
			g := startService(t, store, nil, cfg)
			result, err := g.Query(t.Context(), `[{"object":"B","relation":"使用"}]`)
			if err != nil || len(result.Memories) != 1 || math.Abs(result.Memories[0].Weight-want) > 1e-12 {
				t.Fatalf("want weight %g, got %+v, err %v", want, result, err)
			}
		}
		check(0.5) // Clock moved backwards.
		time.Sleep(7 * time.Hour)
		check(0.5 / math.Sqrt2)
		cfg.DecayEnabled = false
		time.Sleep(6 * time.Hour)
		check(0.5)
		cfg.DecayEnabled = true
		check(0.25)
		cfg.HalfLifeDays = 0.25
		check(0.125)
	})
}

func TestDecayBeforeTopK(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := seededStore(t)
		g := startService(t, store, nil, api.GomoryConfig{DecayEnabled: true, HalfLifeDays: api.DefaultHalfLifeDays, TopK: 1})
		ctx := t.Context()
		// A 使用 B starts out strongest. After two half-lives it must lose
		// to newer evidence in every query shape.
		if _, err := store.Exec("UPDATE edge SET weight = 1 WHERE id = 1"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(60 * 24 * time.Hour)
		if err := memory.ApplyMemoryChanges(store, ctx, "recent", memory.Changes{
			Types: map[graph.Entity]graph.EntityType{"D": "Technology"},
			Additions: []memory.Memory{
				{Subject: "A", Relation: "使用", Object: "D"},
				{Subject: "D", Relation: "使用", Object: "B"},
				{Subject: "A", Relation: "维护", Object: "B"},
			},
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * 24 * time.Hour)
		if _, err := store.Exec("PRAGMA query_only = ON"); err != nil {
			t.Fatal(err)
		}
		const batch = `[{"subject":"A"},{"object":"B"},{"subject":"A","relation":"使用"},
			{"object":"B","relation":"使用"},{"subject":"A","object":"B"}]`
		result, err := g.Query(ctx, batch)
		if err != nil || len(result.Memories) != 5 || len(result.Messages) != 1 || result.Messages[0].Content != "recent" {
			t.Fatalf("unexpected recall %+v, err %v", result, err)
		}
		for _, mem := range result.Memories {
			if mem.Weight != 0.25 {
				t.Errorf("expected one half-life, got %+v", mem)
			}
		}
	})
}

func TestDecayThenReinforceAndReplace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		store := seededStore(t)
		model := &scriptedModel{responses: []string{
			useB, `{"actions":[{"action":"REINFORCE","edge_id":1}],"merges":[]}`,
			useB, `{"actions":[{"action":"UPDATE","edge_id":1,"subject":"A","relation":"维护","object":"B"}],"merges":[]}`,
		}}
		g := startService(t, store, model, decayConfig())
		start := time.Now().Unix()
		time.Sleep(30 * 24 * time.Hour)
		if err := g.Push(ctx, "confirmation"); err != nil {
			t.Fatal(err)
		}
		check := func(weight float64, factTime int64) {
			t.Helper()
			var w float64
			var updated, weighted int64
			if err := store.QueryRow("SELECT weight, update_at, weight_updated_at FROM edge WHERE id=1").Scan(&w, &updated, &weighted); err != nil {
				t.Fatal(err)
			}
			if math.Abs(w-weight) > 1e-12 || updated != factTime || weighted != time.Now().Unix() {
				t.Fatalf("got weight %g, fact time %d, weight time %d", w, updated, weighted)
			}
		}
		check(0.325, start)
		checkSources(t, store, "original")
		time.Sleep(30 * 24 * time.Hour)
		result, err := g.Query(ctx, `[{"object":"B","relation":"使用"}]`)
		if err != nil || len(result.Memories) != 1 || math.Abs(result.Memories[0].Weight-0.1625) > 1e-12 {
			t.Fatalf("unexpected decay after reinforcement %+v, err %v", result, err)
		}
		if err := g.Push(ctx, "replacement"); err != nil {
			t.Fatal(err)
		}
		check(0.5, time.Now().Unix())
	})
}

func TestDecayMergeAndReinforce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		store := seededStore(t)
		start := time.Now().Unix()
		if _, err := store.Exec("UPDATE edge SET weight=0.9 WHERE id=1"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * 24 * time.Hour)
		if _, err := store.Exec("UPDATE edge SET weight=0.6, weight_updated_at=? WHERE id=4", time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * 24 * time.Hour)
		model := &scriptedModel{responses: []string{
			useB,
			`{"actions":[{"action":"REINFORCE","edge_id":1},{"action":"REINFORCE","edge_id":4}],
			  "merges":[{"target":"C","sources":["B"]}]}`,
		}}
		g := startService(t, store, model, decayConfig())
		if err := g.Push(ctx, "B is C"); err != nil {
			t.Fatal(err)
		}
		result, err := g.Query(ctx, `[{"subject":"A","object":"C"}]`)
		// max(0.9 / 4, 0.6 / 2) = 0.3, reinforced once to 0.37.
		if err != nil || len(result.Memories) != 3 || math.Abs(result.Memories[0].Weight-0.37) > 1e-12 {
			t.Fatalf("incorrect merged weight %+v, err %v", result, err)
		}
		var stamp int64
		if err := store.QueryRow("SELECT weight_updated_at FROM edge WHERE id=2").Scan(&stamp); err != nil || stamp != start {
			t.Fatalf("ordinary move reset weight time: %d, err %v", stamp, err)
		}
	})
}
