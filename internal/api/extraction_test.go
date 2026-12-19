package api

import (
	"encoding/json/v2"
	"testing"

	"gomory/internal/graph"
	"gomory/internal/memory"
)

func TestTypedExtraction(t *testing.T) {
	const response = `{
        "entities":[
            {"id":8,"name":" 小林 ","type":"Person"},
            {"id":4,"name":"Go","type":"Technology"},
            {"id":1,"name":"某些方面","type":"Other"},
            {"id":2,"name":"无类型"},
            {"id":3,"name":"重复","type":"Product"},
            {"id":3,"name":"另一个","type":"Technology"},
            {"id":5,"name":"同名","type":"Organization"},
            {"id":6,"name":" 同名 ","type":"Person"},
            {"id":0,"name":"零","type":"Food"},
            {"id":7,"name":"  ","type":"Person"},
            {"id":9,"name":"未使用","type":"Food"}
        ],
        "memories":[
            {"subject":8,"relation":"使用","object":4},
            {"subject":8,"relation":"喜欢","object":1},
            {"subject":8,"relation":"喜欢","object":2},
            {"subject":8,"relation":"喜欢","object":3},
            {"subject":5,"relation":"使用","object":4},
            {"subject":6,"relation":"使用","object":4},
            {"subject":8,"relation":"喜欢","object":0},
            {"subject":7,"relation":"使用","object":4},
            {"subject":8,"relation":"喜欢","object":99},
            {"subject":8,"relation":"非法关系","object":4}
        ]
    }`
	model := &scriptedModel{responses: []string{response,
		`{"actions":[{"action":"ADD","subject":"小林","relation":"使用","object":"Go"}],"merges":[]}`}}
	g := &Gomory{store: testStore(t), languageClient: model}
	if err := g.Push(t.Context(), "小林使用 Go"); err != nil {
		t.Fatal(err)
	}
	if len(model.inputs) != 2 {
		t.Fatalf("expected two model calls, got %d", len(model.inputs))
	}
	var plan UpdateInput
	if err := json.Unmarshal([]byte(model.inputs[1]), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.NewMemories) != 1 || len(plan.Types) != 2 || plan.Types["Go"] != "Technology" || plan.Types["小林"] != "Person" {
		t.Fatalf("unexpected plan input: %+v", plan)
	}
	var count, matches int
	if err := g.store.QueryRow(`SELECT COUNT(*), COUNT(*) FILTER (WHERE
        (entity='小林' AND entity_type='Person') OR (entity='Go' AND entity_type='Technology')) FROM node`).Scan(&count, &matches); err != nil || count != 5 || matches != 2 {
		t.Fatalf("nodes=%d typed=%d err=%v", count, matches, err)
	}
}

func TestEverydayEntityTypes(t *testing.T) {
	facts, types, err := decodeExtraction(`{
		"entities":[
			{"id":1,"name":"小林","type":"Person"},
			{"id":2,"name":"笨笨","type":"Animal"},
			{"id":3,"name":"机械键盘","type":"Item"},
			{"id":4,"name":"程序员","type":"Occupation"},
			{"id":5,"name":"日语","type":"Language"}
		],
		"memories":[
			{"subject":1,"relation":"饲养","object":2},
			{"subject":1,"relation":"喜欢","object":3},
			{"subject":1,"relation":"是","object":4},
			{"subject":1,"relation":"学习","object":5}
		]
	}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 4 || types["笨笨"] != "Animal" || types["机械键盘"] != "Item" ||
		types["程序员"] != "Occupation" || types["日语"] != "Language" {
		t.Fatalf("unexpected types %v or facts %v", types, facts)
	}
}

func TestUnknownEntityTypeIsDroppedAtExtraction(t *testing.T) {
	facts, types, err := decodeExtraction(`{
		"entities":[{"id":1,"name":"A","type":"Person"},{"id":2,"name":"X","type":"Other"}],
		"memories":[{"subject":1,"relation":"喜欢","object":2}]
	}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := types["X"]; ok || len(facts) != 0 {
		t.Fatalf("unexpected types %v or facts %v", types, facts)
	}
}

func TestRejectMalformedExtraction(t *testing.T) {
	for _, response := range []string{
		`[{"subject":"A","relation":"喜欢","object":"B"}]`, `{}`, `{"entities":[],"memories":null}`,
		`{"entities":[],"memories":[{"subject":"A","relation":"喜欢","object":"B"}]}`,
	} {
		if _, _, err := decodeExtraction(response); err == nil {
			t.Errorf("accepted %s", response)
		}
	}
	if facts, _, err := decodeExtraction(`{"entities":[],"memories":[]}`); err != nil || len(facts) != 0 {
		t.Fatalf("empty extraction: %v, %v", facts, err)
	}
}

func TestAliasTypeConflictSkipsPlanning(t *testing.T) {
	store := testStore(t)
	if _, err := store.Exec("INSERT INTO node_alias SELECT id,'AliasB' FROM node WHERE entity='B'"); err != nil {
		t.Fatal(err)
	}
	model := &scriptedModel{responses: []string{
		`{"entities":[{"id":1,"name":"A","type":"Person"},{"id":2,"name":"AliasB","type":"Food"}],
        "memories":[{"subject":1,"relation":"喜欢","object":2}]}`,
	}}
	g := &Gomory{store: store, languageClient: model}
	if err := g.Push(t.Context(), "A 喜欢 AliasB"); err != nil {
		t.Fatal(err)
	}
	if len(model.inputs) != 1 {
		t.Fatal("type conflict reached planner")
	}
}

func TestPlanCannotCreateHistoryOnlyEntity(t *testing.T) {
	input := UpdateInput{History: "A 喜欢 X", NewMemories: []MemoryFact{{Subject: "A", Object: "B"}}}
	for _, plan := range []string{
		`{"actions":[{"action":"ADD","subject":"A","relation":"喜欢","object":"X"}],"merges":[]}`,
		`{"actions":[{"action":"UPDATE","edge_id":1,"subject":"X","relation":"喜欢","object":"B"}],"merges":[]}`,
	} {
		if _, err := decodeMemoryPlan(plan, input, map[int]memory.StoredEdge{1: {ID: 1}}); err == nil {
			t.Errorf("accepted history-only endpoint in %s", plan)
		}
	}
}

func TestNodeTypeWriteConstraints(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	fact := memory.Memory{Subject: "A", Relation: "喜欢", Object: "X"}
	for _, changes := range []memory.Changes{
		{Additions: []memory.Memory{fact}},
		{Additions: []memory.Memory{fact}, Types: map[graph.Entity]graph.EntityType{"X": ""}},
		{Additions: []memory.Memory{fact}, Types: map[graph.Entity]graph.EntityType{"A": "Food", "X": "Product"}},
		{Merges: []memory.EntityMerge{{Target: "X", Sources: []graph.Entity{"B"}}}, Types: map[graph.Entity]graph.EntityType{"X": "Person"}},
		{Merges: []memory.EntityMerge{{Target: "A", Sources: []graph.Entity{"B"}}}},
		{Merges: []memory.EntityMerge{{Target: "A", Sources: []graph.Entity{"X"}}}},
	} {
		if err := memory.ApplyMemoryChanges(store, ctx, "invalid", changes); err == nil {
			t.Fatalf("accepted invalid changes: %+v", changes)
		}
	}
	var count int
	if err := store.QueryRow("SELECT count(*) FROM node").Scan(&count); err != nil || count != 3 {
		t.Fatalf("invalid changes left %d nodes, err=%v", count, err)
	}
	if _, err := store.Exec("INSERT INTO node(entity) VALUES('X')"); err != nil {
		t.Fatal(err)
	}
	if err := memory.ApplyMemoryChanges(store, ctx, "legacy", memory.Changes{Additions: []memory.Memory{fact}, Types: map[graph.Entity]graph.EntityType{"X": "Food"}}); err != nil {
		t.Fatal(err)
	}
	var typ string
	if err := store.QueryRow("SELECT entity_type FROM node WHERE entity='X'").Scan(&typ); err != nil || typ != "Food" {
		t.Fatalf("legacy type=%q err=%v", typ, err)
	}
}
