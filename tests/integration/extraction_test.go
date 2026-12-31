package integration

import (
	"encoding/json/v2"
	"testing"

	"github.com/chail233/gomory/internal/api"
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
	store := testStore(t)
	g := startService(t, store, model, api.GomoryConfig{})
	if err := g.Push(t.Context(), "小林使用 Go"); err != nil {
		t.Fatal(err)
	}
	if len(model.inputs) != 2 {
		t.Fatalf("expected two model calls, got %d", len(model.inputs))
	}
	var plan api.UpdateInput
	if err := json.Unmarshal([]byte(model.inputs[1]), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.NewMemories) != 1 || len(plan.Types) != 2 || plan.Types["Go"] != "Technology" || plan.Types["小林"] != "Person" {
		t.Fatalf("unexpected plan input: %+v", plan)
	}
	var count, matches int
	err := store.QueryRow(`SELECT COUNT(*), COUNT(*) FILTER (WHERE
        (entity='小林' AND entity_type='Person') OR (entity='Go' AND entity_type='Technology')) FROM node`).Scan(&count, &matches)
	if err != nil || count != 2 || matches != 2 {
		t.Fatalf("nodes=%d typed=%d err=%v", count, matches, err)
	}
}
