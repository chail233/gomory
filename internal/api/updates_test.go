package api

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"testing"

	"gomory/internal/memory"
	"gomory/internal/storage/sqlite"

	"github.com/openai/openai-go/v3"
)

type scriptedModel struct {
	responses []string
	inputs    []string
}

func (m *scriptedModel) CompleteMessages(_ context.Context, messages []openai.ChatCompletionMessageParamUnion) (string, error) {
	if len(m.responses) == 0 {
		return "", fmt.Errorf("unexpected model call")
	}
	m.inputs = append(m.inputs, messages[len(messages)-1].OfUser.Content.OfString.Value)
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
	if err := memory.ApplyMemoryChanges(store, t.Context(), "original", memory.Changes{Additions: []memory.Memory{
		{Subject: "A", Relation: "使用", Object: "B"},
		{Subject: "A", Relation: "喜欢", Object: "B"},
		{Subject: "A", Relation: "推荐", Object: "B"},
		{Subject: "A", Relation: "使用", Object: "C"},
	}}); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestPushMemoryActions(t *testing.T) {
	model := &scriptedModel{responses: []string{
		`[{"subject":"A","relation":"喜欢","object":"B"},
		  {"subject":"D","relation":"维护","object":"E"},
		  {"subject":"A","relation":"学习","object":"F"}]`,
		`[{"action":"UPDATE","edge_id":1,"subject":"D","relation":"维护","object":"E"},
		  {"action":"IGNORE","edge_id":2},
		  {"action":"DELETE","edge_id":3},
		  {"action":"ADD","subject":"A","relation":"学习","object":"F"}]`,
		`[]`,
	}}
	g := &Gomory{store: testStore(t), languageClient: model}
	ctx := t.Context()
	const history = "更正上一条记录并撤销推荐。"
	if err := g.Push(ctx, history); err != nil {
		t.Fatalf("push failed (%T)", err)
	}
	if len(model.inputs) != 3 {
		t.Fatal("expected one extraction, one update plan and one merge check")
	}
	var input UpdateInput
	if err := json.Unmarshal([]byte(model.inputs[1]), &input, json.RejectUnknownMembers(true)); err != nil || input.History != history ||
		len(input.ExistingMemories) != 3 || len(input.NewMemories) != 3 {
		t.Fatal("unexpected update input or candidate scope")
	}
	for i, candidate := range input.ExistingMemories {
		if candidate.EdgeID == nil || *candidate.EdgeID != i+1 || input.NewMemories[i].EdgeID != nil {
			t.Fatal("only candidates should carry their stored edge IDs")
		}
	}
	var merge struct {
		Memories []memory.Memory `json:"memories"`
	}
	if err := json.Unmarshal([]byte(model.inputs[2]), &merge); err != nil || len(merge.Memories) != 4 {
		t.Fatal("merge check must include replacement endpoints")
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
		delete(want, key)
	}
}

func TestRejectInvalidActions(t *testing.T) {
	input := UpdateInput{History: "A B"}
	edges := map[int]memory.StoredEdge{1: {ID: 1}}
	for i, response := range []string{
		`null`, `{}`, `[{}]`, `[{"action":"UNKNOWN"}]`,
		`[{"action":"DELETE"}]`, `[{"action":"DELETE","edge_id":2}]`,
		`[{"action":"DELETE","edge_id":1,"object":"B"}]`,
		`[{"action":"IGNORE","edge_id":1},{"action":"DELETE","edge_id":1}]`,
		`[{"action":"UPDATE","subject":"A","relation":"使用","object":"B"}]`,
		`[{"action":"UPDATE","edge_id":1,"subject":"A","relation":"使用"}]`,
		`[{"action":"ADD","edge_id":1,"subject":"A","relation":"使用","object":"B"}]`,
		`[{"action":"ADD","subject":"A","relation":"invalid","object":"B"}]`,
		`[{"action":"ADD","subject":"A","relation":"喜欢","object":"Z"}]`,
		`[{"action":"ADD","subject":"A","relation":"喜欢","object":"B","time":1}]`,
		`[{"action":"ADD","subject":"A","relation":"喜欢","object":"B"},
		  {"action":"UPDATE","edge_id":1,"subject":"A","relation":"喜欢","object":"B"}]`,
	} {
		if _, err := decodeMemoryActions(response, input, edges); err == nil {
			t.Errorf("invalid action accepted in case %d", i)
		}
	}
}

func TestOmittedActionsDoNotWrite(t *testing.T) {
	model := &scriptedModel{responses: []string{
		`[{"subject":"A","relation":"使用","object":"B"},{"subject":"A","relation":"了解","object":"Z"}]`,
		`[]`,
	}}
	g := &Gomory{store: testStore(t), languageClient: model}
	if err := g.Push(t.Context(), "no change"); err != nil {
		t.Fatalf("empty action list failed (%T)", err)
	}
	var sources, facts int
	err := g.store.QueryRow("SELECT (SELECT COUNT(*) FROM source_message), (SELECT COUNT(*) FROM edge)").Scan(&sources, &facts)
	if err != nil || sources != 1 || facts != 4 {
		t.Fatal("omitted facts must not be added or deleted")
	}
}

func TestActionRollbackAndNoOp(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	edges, err := memory.QueryUpdateCandidates(store, ctx, []memory.Memory{{Subject: "A", Object: "B"}})
	if err != nil || len(edges) != 3 {
		t.Fatal("missing candidates")
	}
	first, second := edges[0].Edge, edges[1].Edge
	changes := memory.Changes{
		Deletions: []memory.StoredEdge{second},
		Updates:   []memory.MemoryUpdate{{Edge: first, Replacement: memory.Memory{Subject: "A", Relation: "使用", Object: "C"}}},
	}
	if err := memory.ApplyMemoryChanges(store, ctx, "collision", changes); err == nil {
		t.Fatal("accepted duplicate target")
	}
	changes.Updates[0].Edge.SourceMessageID++
	changes.Updates[0].Replacement.Object = "D"
	if err := memory.ApplyMemoryChanges(store, ctx, "stale", changes); err == nil {
		t.Fatal("accepted stale candidate")
	}
	for _, batch := range []memory.Changes{
		{}, {Additions: []memory.Memory{first.Memory}}, {Deletions: []memory.StoredEdge{second}},
	} {
		if err := memory.ApplyMemoryChanges(store, ctx, "unused", batch); err != nil {
			t.Fatalf("unexpected write failure (%T)", err)
		}
	}
	var sources, nodes, facts int
	err = store.QueryRow("SELECT (SELECT COUNT(*) FROM source_message), (SELECT COUNT(*) FROM node), (SELECT COUNT(*) FROM edge)").Scan(&sources, &nodes, &facts)
	if err != nil || sources != 1 || nodes != 3 || facts != 3 {
		t.Fatal("unexpected partial writes or unused source messages")
	}
}
