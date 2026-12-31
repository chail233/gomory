package integration

import (
	"encoding/json/v2"
	"fmt"
	"testing"

	"github.com/chail233/gomory/internal/api"
	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/memory"
)

func TestPushMemoryActions(t *testing.T) {
	model := &scriptedModel{responses: []string{
		`{"entities":[
			{"id":1,"name":"A","type":"Person"},
			{"id":2,"name":"B","type":"Technology"},
			{"id":3,"name":"D","type":"Person"},
			{"id":4,"name":"E","type":"Technology"},
			{"id":5,"name":"F","type":"Technology"}],
		"memories":[{"subject":1,"relation":"喜欢","object":2},{"subject":3,"relation":"维护","object":4},{"subject":1,"relation":"学习","object":5}]}`,
		`{"actions":[{"action":"UPDATE","edge_id":1,"subject":"D","relation":"维护","object":"E"},
		  {"action":"IGNORE","edge_id":2},
		  {"action":"DELETE","edge_id":3},
		  {"action":"ADD","subject":"A","relation":"学习","object":"F"}],"merges":[]}`,
	}}
	store := seededStore(t)
	g := startService(t, store, model, api.GomoryConfig{})
	ctx := t.Context()
	const history = "更正上一条记录并撤销推荐。"
	if _, err := store.Exec("UPDATE edge SET weight = 0.95 WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if err := g.Push(ctx, history); err != nil {
		t.Fatalf("push failed (%T)", err)
	}
	if len(model.inputs) != 2 {
		t.Fatal("expected one extraction and one joint plan")
	}
	var input api.UpdateInput
	if err := json.Unmarshal([]byte(model.inputs[1]), &input, json.RejectUnknownMembers(true)); err != nil || input.History != history ||
		len(input.RelatedMemories) != 4 || len(input.NewMemories) != 3 {
		t.Fatal("unexpected update input or candidate scope")
	}
	for i, candidate := range input.RelatedMemories {
		if candidate.EdgeID == nil || *candidate.EdgeID != i+1 {
			t.Fatal("each related edge should appear once with its stored ID")
		}
	}
	for _, fact := range input.NewMemories {
		if fact.EdgeID != nil {
			t.Fatal("new facts must not carry edge IDs")
		}
	}
	result, err := g.Query(ctx, `[{"subject":"A"},{"subject":"D"}]`)
	if err != nil || len(result.Memories) != 4 || len(result.Messages) != 2 {
		t.Fatal("unexpected query result")
	}
	sources := make(map[int]string)
	for _, msg := range result.Messages {
		sources[msg.ID] = msg.Content
	}
	want := map[string]string{"A喜欢B": "original", "A使用C": "original", "D维护E": history, "A学习F": history}
	for _, fact := range result.Memories {
		key := string(fact.Subject) + string(fact.Relation) + string(fact.Object)
		if expected, ok := want[key]; !ok || sources[fact.SourceMessageID] != expected {
			t.Fatal("incorrect fact or source association")
		}
		if key == "D维护E" && fact.Weight != graph.DefaultWeight {
			t.Fatalf("replacement retained old weight %v", fact.Weight)
		}
		delete(want, key)
	}
}

func TestRelatedMemoryScope(t *testing.T) {
	store := seededStore(t)
	ctx := t.Context()
	if err := memory.ApplyMemoryChanges(store, ctx, "old", memory.Changes{
		Types: map[graph.Entity]graph.EntityType{"小林": "Person", "小周": "Person", "杭州": "Location", "成都": "Location"},
		Additions: []memory.Memory{
			{Subject: "小林", Relation: "居住于", Object: "杭州"},
			{Subject: "小周", Relation: "居住于", Object: "成都"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec("INSERT INTO node_alias (node_id, alias) SELECT id, '林' FROM node WHERE entity = '小林'"); err != nil {
		t.Fatal(err)
	}
	const facts = `{"entities":[{"id":1,"name":"林","type":"Person"},{"id":2,"name":"成都","type":"Location"}],
		"memories":[{"subject":1,"relation":"居住于","object":2}]}`
	model := &scriptedModel{responses: []string{
		facts, `{"actions":[{"action":"DELETE","edge_id":1}],"merges":[]}`,
		facts, `{"actions":[{"action":"UPDATE","edge_id":5,"subject":"小林","relation":"居住于","object":"成都"}],"merges":[]}`,
	}}
	g := startService(t, store, model, api.GomoryConfig{})
	if err := g.Push(ctx, "invalid plan"); err == nil {
		t.Fatal("accepted deletion of an unrelated edge")
	}
	const history = "林搬到成都了。"
	if err := g.Push(ctx, history); err != nil {
		t.Fatalf("single-endpoint update failed (%T)", err)
	}
	var input api.UpdateInput
	if err := json.Unmarshal([]byte(model.inputs[3]), &input, json.RejectUnknownMembers(true)); err != nil || len(input.RelatedMemories) != 2 {
		t.Fatal("expected only the outgoing edge of the alias and the incoming edge of the destination")
	}
	for i, edge := range input.RelatedMemories {
		if edge.EdgeID == nil || *edge.EdgeID != i+5 {
			t.Fatal("unexpected related edge ID")
		}
	}
	result, err := g.Query(ctx, `[{"subject":"林"},{"subject":"小周"}]`)
	if err != nil || len(result.Memories) != 2 || len(result.Messages) != 2 ||
		result.Memories[0].Subject != "小林" || result.Memories[0].Object != "成都" ||
		result.Memories[1].Subject != "小周" || result.Memories[1].Object != "成都" ||
		result.Messages[0].Content != history || result.Messages[1].Content != "old" {
		t.Fatal("incorrect replacement or unrelated evidence changed")
	}
}

func TestCombinedPlan(t *testing.T) {
	const facts = `{"entities":[{"id":1,"name":"A","type":"Person"},{"id":2,"name":"B","type":"Technology"},{"id":3,"name":"Beta","type":"Technology"}],
		"memories":[{"subject":1,"relation":"维护","object":2},{"subject":2,"relation":"等价于","object":3}]}`
	// C only appears in the related edge from A.
	const plan = `{
		"actions":[
			{"action":"UPDATE","edge_id":2,"subject":"A","relation":"维护","object":"B"},
			{"action":"DELETE","edge_id":3},
			{"action":"ADD","subject":"B","relation":"支持","object":"A"}
		],
		"merges":[{"target":"Beta","sources":["B","C"]}]
	}`
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("rollback=%t", fail), func(t *testing.T) {
			store := seededStore(t)
			if _, err := store.Exec("INSERT INTO node_alias (node_id, alias) SELECT id, 'old' FROM node WHERE entity = 'B'"); err != nil {
				t.Fatal(err)
			}
			if fail {
				if _, err := store.Exec(`CREATE TRIGGER fail_add BEFORE INSERT ON edge
					BEGIN SELECT RAISE(ABORT, 'forced failure'); END`); err != nil {
					t.Fatal(err)
				}
			}
			model := &scriptedModel{responses: []string{facts, plan}}
			g := startService(t, store, model, api.GomoryConfig{})
			ctx := t.Context()
			err := g.Push(ctx, "new evidence")
			if len(model.inputs) != 2 || (err != nil) != fail {
				t.Fatalf("unexpected decision or application result (%T)", err)
			}
			if fail {
				var oldEdges, aliases, nodes, sources int
				err := store.QueryRow(`SELECT
					(SELECT COUNT(*) FROM edge WHERE source_message_id = 1),
					(SELECT COUNT(*) FROM node_alias),
					(SELECT COUNT(*) FROM node WHERE entity IN ('A','B','C')),
					(SELECT COUNT(*) FROM source_message)`).Scan(&oldEdges, &aliases, &nodes, &sources)
				if err != nil || oldEdges != 4 || aliases != 1 || nodes != 3 || sources != 1 {
					t.Fatal("failed addition did not roll back the plan")
				}
				return
			}
			for _, name := range []string{"Beta", "old", "B", "C"} {
				result, err := g.Query(ctx, fmt.Sprintf(`[{"object":%q},{"subject":%q}]`, name, name))
				if err != nil || len(result.Memories) != 3 || len(result.Messages) != 2 {
					t.Fatal("expected one deduplicated edge, one update and one addition")
				}
				want := map[string]int{"A使用Beta": 1, "A维护Beta": 2, "Beta支持A": 2}
				for _, fact := range result.Memories {
					key := string(fact.Subject) + string(fact.Relation) + string(fact.Object)
					if want[key] != fact.SourceMessageID {
						t.Fatal("incorrect canonical endpoint or evidence")
					}
					delete(want, key)
				}
			}
		})
	}
}

func TestOmittedActionsDoNotWrite(t *testing.T) {
	model := &scriptedModel{responses: []string{
		`{"entities":[{"id":1,"name":"A","type":"Person"},{"id":2,"name":"B","type":"Technology"},{"id":3,"name":"Z","type":"Technology"}],
		"memories":[{"subject":1,"relation":"使用","object":2},{"subject":1,"relation":"了解","object":3}]}`,
		`{"actions":[],"merges":[]}`,
	}}
	store := seededStore(t)
	g := startService(t, store, model, api.GomoryConfig{})
	if err := g.Push(t.Context(), "no change"); err != nil {
		t.Fatalf("empty action list failed (%T)", err)
	}
	var sources, facts, nodes int
	err := store.QueryRow("SELECT (SELECT COUNT(*) FROM source_message), (SELECT COUNT(*) FROM edge), (SELECT COUNT(*) FROM node)").Scan(&sources, &facts, &nodes)
	if err != nil || sources != 1 || facts != 4 || nodes != 3 {
		t.Fatal("omitted facts must not be added or deleted")
	}
}
