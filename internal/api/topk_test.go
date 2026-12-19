package api

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gomory/internal/memory"
)

func TestTopKConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if _, err := loadConfig(path); !errors.Is(err, ErrConfigCreated) {
		t.Fatalf("creating template: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var template struct {
		TopK int `json:"top_k"`
	}
	if err := json.Unmarshal(data, &template); err != nil || template.TopK != 10 {
		t.Errorf("expected top_k=10 in template, got %d, err %v", template.TopK, err)
	}
	for _, value := range []string{"0", "-1", "1.5", `"bad"`} {
		config := fmt.Sprintf(`{"base_url":"http://localhost","api_key":"test","model":"test","top_k":%s}`, value)
		if err := os.WriteFile(path, []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadConfig(path); err == nil {
			t.Errorf("accepted invalid top_k %s", value)
		}
	}
}

func TestQueryTopK(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	const base = `"base_url":"http://localhost","api_key":"test","model":"test"`
	start := func(config string) *Gomory {
		t.Helper()
		if err := os.WriteFile(path, []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		g := NewGomoryService()
		if err := g.StartWithPaths(t.Context(), path, dir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { g.Close() })
		return g
	}
	g := start(`{` + base + `,"top_k":2}`)
	// A second instance using the same data and an older config must not
	// change the first instance's limit.
	defaults := start(`{` + base + `}`)
	_, err := g.store.Exec(`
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
	related, err := memory.QueryRelatedMemories(g.store, t.Context(), []memory.Memory{{Subject: "A"}})
	if err != nil || len(related) != 12 {
		t.Errorf("planning should see all 12 edges, got %d, err %v", len(related), err)
	}
}
