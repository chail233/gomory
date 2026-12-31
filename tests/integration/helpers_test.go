package integration

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/chail233/gomory/internal/api"
	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/llm"
	"github.com/chail233/gomory/internal/llm/openai"
	"github.com/chail233/gomory/internal/memory"
	"github.com/chail233/gomory/internal/storage/sqlite"
)

type scriptedModel struct {
	responses []string
	inputs    []string
}

func (m *scriptedModel) CompleteMessages(_ context.Context, messages []openai.Message) (string, error) {
	if len(m.responses) == 0 {
		return "", fmt.Errorf("unexpected model call")
	}
	m.inputs = append(m.inputs, messages[len(messages)-1].Content)
	result := m.responses[0]
	m.responses = m.responses[1:]
	return result, nil
}

func testStore(t *testing.T) *sqlite.Store {
	t.Helper()
	db, err := sql.Open("sqlite", "file::memory:?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	store := sqlite.NewStore(db)
	if err := store.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	return store
}

// seededStore contains A 使用 B, A 喜欢 B, A 推荐 B and A 使用 C in that order.
func seededStore(t *testing.T) *sqlite.Store {
	t.Helper()
	store := testStore(t)
	if err := memory.ApplyMemoryChanges(store, t.Context(), "original", memory.Changes{
		Types: map[graph.Entity]graph.EntityType{"A": "Person", "B": "Technology", "C": "Technology"},
		Additions: []memory.Memory{
			{Subject: "A", Relation: "使用", Object: "B"},
			{Subject: "A", Relation: "喜欢", Object: "B"},
			{Subject: "A", Relation: "推荐", Object: "B"},
			{Subject: "A", Relation: "使用", Object: "C"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	return store
}

func startService(t *testing.T, store *sqlite.Store, model llm.Completer, cfg api.GomoryConfig) *api.Gomory {
	t.Helper()
	g := api.NewGomoryService()
	if err := g.StartWith(t.Context(), cfg, store, model); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := g.Close(); err != nil {
			t.Error(err)
		}
	})
	return g
}

const configBase = `{"base_url":"http://localhost","api_key":"test","model":"test"`

// File-backed tests exercise configuration, worker startup and restarts.
func startConfigured(t *testing.T, dir, settings string) *api.Gomory {
	t.Helper()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(configBase+settings+"}"), 0600); err != nil {
		t.Fatal(err)
	}
	g := api.NewGomoryService()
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

func openStore(t *testing.T, dir string) *sqlite.Store {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "gomory.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
		t.Fatal(err)
	}
	return sqlite.NewStore(db)
}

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

const useB = `{"entities":[{"id":1,"name":"A","type":"Person"},{"id":2,"name":"B","type":"Technology"}],
		"memories":[{"subject":1,"relation":"使用","object":2}]}`
