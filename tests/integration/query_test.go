package integration

import (
	"slices"
	"testing"

	"github.com/chail233/gomory/internal/api"
	"github.com/chail233/gomory/internal/memory"
)

func TestQueryEdgeWeights(t *testing.T) {
	store := seededStore(t)
	g := startService(t, store, nil, api.GomoryConfig{})
	if _, err := store.Exec("UPDATE edge SET weight = CASE id WHEN 1 THEN 0.875 WHEN 2 THEN 0 WHEN 3 THEN 1 ELSE weight END"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query string
		want  []float64
	}{
		{`[{"subject":"A"}]`, []float64{1, 0.875, 0.5, 0}},
		{`[{"object":"B"}]`, []float64{1, 0.875, 0}},
		{`[{"subject":"A","relation":"使用"}]`, []float64{0.875, 0.5}},
		{`[{"object":"B","relation":"使用"}]`, []float64{0.875}},
		{`[{"subject":"A","object":"B"}]`, []float64{1, 0.875, 0}},
	} {
		result, err := g.Query(t.Context(), tc.query)
		if err != nil {
			t.Fatal(err)
		}
		var got []float64
		for _, mem := range result.Memories {
			got = append(got, mem.Weight)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got weights %v, want %v", tc.query, got, tc.want)
		}
	}
	edges, err := memory.QueryRelatedMemories(store, t.Context(), []memory.Memory{{Subject: "A", Object: "B"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []float64
	for _, edge := range edges {
		got = append(got, edge.Weight)
	}
	if !slices.Equal(got, []float64{0.875, 0, 1, 0.5}) {
		t.Errorf("unexpected related weights: %v", got)
	}
}

func TestQueryMissingNodesIsReadOnly(t *testing.T) {
	store := seededStore(t)
	g := startService(t, store, nil, api.GomoryConfig{})
	if _, err := store.Exec("PRAGMA query_only = ON"); err != nil {
		t.Fatal(err)
	}
	result, err := g.Query(t.Context(), `[
		{"subject":"missing"},
		{"object":"missing"},
		{"subject":"missing","relation":"使用"},
		{"object":"missing","relation":"使用"},
		{"subject":"missing","object":"B"},
		{"subject":"A","object":"missing"}
	]`)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Memories) != 0 || len(result.Messages) != 0 {
		t.Fatal("unknown endpoints should return no matches")
	}
}

func TestQueryTopK(t *testing.T) {
	dir := t.TempDir()
	g := startConfigured(t, dir, `,"top_k":2`)
	store := openStore(t, dir)
	// A second instance using the same data and an older config must not
	// change the first instance's limit.
	defaults := startConfigured(t, dir, "")
	_, err := store.Exec(`
		INSERT INTO node (id, entity) VALUES (1,'A'),(2,'B'),(3,'C'),(4,'D'),(5,'E'),(6,'F');
		WITH RECURSIVE ids(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM ids WHERE i<14)
		INSERT INTO source_message SELECT i, 'source ' || i FROM ids;
		INSERT INTO edge (id,from_id,to_id,relation,update_at,source_message_id,weight) VALUES
			(1,1,2,'使用',100,1,0.9),
			(2,1,2,'喜欢',500,2,0.8),
			(3,1,2,'推荐',500,3,0.8),
			(4,1,3,'使用',90,4,0.9),
			(5,1,4,'使用',50,5,0.95),
			(6,5,2,'使用',900,6,0.8),
			(7,6,2,'使用',100,7,0.8);
		INSERT INTO node (id, entity) SELECT id, message FROM source_message WHERE id >= 8;
		INSERT INTO edge (from_id,to_id,relation,update_at,source_message_id)
			SELECT 1, id, '喜欢', 1, id FROM source_message WHERE id >= 8;`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query string
		want  []int
	}{
		{`[{"subject":"A"}]`, []int{5, 1}},
		{`[{"object":"B"}]`, []int{1, 6}},
		{`[{"subject":"A","relation":"使用"}]`, []int{5, 1}},
		{`[{"object":"B","relation":"使用"}]`, []int{1, 6}},
		{`[{"subject":"A","object":"B"}]`, []int{1, 3}},
		{`[{"subject":"A"},{"object":"B"}]`, []int{5, 1, 1, 6}},
	} {
		result, err := g.Query(t.Context(), tc.query)
		if err != nil {
			t.Fatal(err)
		}
		var got, sources []int
		for _, mem := range result.Memories {
			got = append(got, mem.SourceMessageID)
		}
		for _, msg := range result.Messages {
			sources = append(sources, msg.ID)
		}
		if !slices.Equal(got, tc.want) || !slices.Equal(sources, slices.Compact(slices.Clone(tc.want))) {
			t.Errorf("%s: got %v, sources %v, want %v", tc.query, got, sources, tc.want)
		}
	}
	result, err := defaults.Query(t.Context(), `[{"subject":"A"}]`)
	if err != nil || len(result.Memories) != 10 {
		t.Errorf("missing top_k: got %d memories, want 10, err %v", len(result.Memories), err)
	}
	related, err := memory.QueryRelatedMemories(store, t.Context(), []memory.Memory{{Subject: "A"}})
	if err != nil || len(related) != 12 {
		t.Errorf("planning should see all 12 edges, got %d, err %v", len(related), err)
	}
}
