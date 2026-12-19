package api

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gomory/internal/graph"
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
	if err := memory.ApplyMemoryChanges(store, t.Context(), "original", memory.Changes{Types: map[graph.Entity]graph.EntityType{"A": "Person", "B": "Technology", "C": "Technology"}, Additions: []memory.Memory{
		{Subject: "A", Relation: "使用", Object: "B"},
		{Subject: "A", Relation: "喜欢", Object: "B"},
		{Subject: "A", Relation: "推荐", Object: "B"},
		{Subject: "A", Relation: "使用", Object: "C"},
	}}); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestQueryEdgeWeights(t *testing.T) {
	g := &Gomory{store: testStore(t)}
	if _, err := g.store.Exec("UPDATE edge SET weight = CASE id WHEN 1 THEN 0.875 WHEN 2 THEN 0 WHEN 3 THEN 1 ELSE weight END"); err != nil {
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
	edges, err := memory.QueryRelatedMemories(g.store, t.Context(), []memory.Memory{{Subject: "A", Object: "B"}})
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

func TestQueryOutputIncludesZeroWeight(t *testing.T) {
	data, err := json.Marshal(QueryOutput{Memories: []memory.Memory{{Weight: 0}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"weight":0`) {
		t.Errorf("missing zero weight in %s", data)
	}
}

func TestQueryMissingNodesIsReadOnly(t *testing.T) {
	g := &Gomory{store: testStore(t)}
	if _, err := g.store.Exec("PRAGMA query_only = ON"); err != nil {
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

type concurrentModel struct {
	firstPlanning   chan struct{}
	secondExtracted chan struct{}
	releaseFirst    chan struct{}
}

func (m *concurrentModel) CompleteMessages(ctx context.Context, messages []openai.ChatCompletionMessageParamUnion) (string, error) {
	content := messages[len(messages)-1].OfUser.Content.OfString.Value
	const facts = `{"entities":[{"id":1,"name":"D","type":"Person"},{"id":2,"name":"E","type":"Technology"}],
		"memories":[{"subject":1,"relation":"使用","object":2}]}`
	switch content {
	case "first":
		return facts, nil
	case "second":
		close(m.secondExtracted)
		return facts, nil
	}

	var input UpdateInput
	if err := json.Unmarshal([]byte(content), &input); err != nil {
		return "", err
	}
	if input.History == "first" {
		close(m.firstPlanning)
		select {
		case <-m.releaseFirst:
			return `{"actions":[{"action":"ADD","subject":"D","relation":"使用","object":"E"}],"merges":[]}`, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if len(input.RelatedMemories) != 1 || input.RelatedMemories[0].Object != "E" {
		return "", fmt.Errorf("second plan did not see the first commit")
	}
	return `{"actions":[],"merges":[]}`, nil
}

func TestConcurrentPushPlansAfterPreviousCommit(t *testing.T) {
	model := &concurrentModel{
		firstPlanning:   make(chan struct{}),
		secondExtracted: make(chan struct{}),
		releaseFirst:    make(chan struct{}),
	}
	g := &Gomory{store: testStore(t), languageClient: model}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- g.Push(ctx, "first") }()
	select {
	case <-model.firstPlanning:
	case <-ctx.Done():
		t.Fatal("first push did not reach planning")
	}
	go func() { done <- g.Push(ctx, "second") }()
	select {
	case <-model.secondExtracted:
	case <-ctx.Done():
		t.Fatal("second extraction blocked during planning")
	}

	result, err := g.Query(ctx, `[{"subject":"A"}]`)
	if err != nil || len(result.Memories) != 4 {
		t.Fatalf("query failed during planning: %v", err)
	}
	close(model.releaseFirst)
	for range 2 {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-ctx.Done():
			t.Fatal("concurrent pushes did not finish")
		}
	}
}

func TestPushMemoryActions(t *testing.T) {
	model := &scriptedModel{responses: []string{
		`{"entities":[{"id":1,"name":"A","type":"Person"},{"id":2,"name":"B","type":"Technology"},{"id":3,"name":"D","type":"Person"},{"id":4,"name":"E","type":"Technology"},{"id":5,"name":"F","type":"Technology"}],
		"memories":[{"subject":1,"relation":"喜欢","object":2},{"subject":3,"relation":"维护","object":4},{"subject":1,"relation":"学习","object":5}]}`,
		`{"actions":[{"action":"UPDATE","edge_id":1,"subject":"D","relation":"维护","object":"E"},
		  {"action":"IGNORE","edge_id":2},
		  {"action":"DELETE","edge_id":3},
		  {"action":"ADD","subject":"A","relation":"学习","object":"F"}],"merges":[]}`,
	}}
	g := &Gomory{store: testStore(t), languageClient: model}
	ctx := t.Context()
	const history = "更正上一条记录并撤销推荐。"
	if _, err := g.store.Exec("UPDATE edge SET weight = 0.95 WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if err := g.Push(ctx, history); err != nil {
		t.Fatalf("push failed (%T)", err)
	}
	if len(model.inputs) != 2 {
		t.Fatal("expected one extraction and one joint plan")
	}
	var input UpdateInput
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

func TestUpdateResetsWeightBeforeMerge(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	// Replace A 喜欢 B with A 使用 B while merging C into B.
	// The old 喜欢 weight must not compete with either 使用 edge.
	if _, err := store.Exec(`UPDATE edge SET weight = CASE id
		WHEN 1 THEN 0.2 WHEN 2 THEN 0.95 WHEN 3 THEN 0.1 WHEN 4 THEN 0.8 END`); err != nil {
		t.Fatal(err)
	}
	facts := []memory.Memory{{Subject: "A"}}
	edges, err := memory.QueryRelatedMemories(store, ctx, facts)
	if err != nil || len(edges) != 4 {
		t.Fatalf("expected four original edges, got %v, err %v", edges, err)
	}
	changes := memory.Changes{
		Updates: []memory.MemoryUpdate{{
			Edge: edges[1], Replacement: memory.Memory{Subject: "A", Relation: "使用", Object: "B"},
		}},
		Merges: []memory.EntityMerge{{Target: "B", Sources: []graph.Entity{"C"}}},
	}
	if err := memory.ApplyMemoryChanges(store, ctx, "replacement", changes); err != nil {
		t.Fatal(err)
	}
	edges, err = memory.QueryRelatedMemories(store, ctx, facts)
	if err != nil || len(edges) != 2 {
		t.Fatalf("expected two merged edges, got %v, err %v", edges, err)
	}
	if edges[0].ID != 2 || edges[0].SourceMessageID != 2 || edges[0].Weight != 0.8 {
		t.Fatalf("expected replacement evidence with strongest matching weight, got %+v", edges[0])
	}
	if edges[1].Relation != "推荐" || edges[1].Weight != 0.1 {
		t.Fatalf("unrelated edge changed: %+v", edges[1])
	}
}

func TestRelatedMemoryScope(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	if err := memory.ApplyMemoryChanges(store, ctx, "old", memory.Changes{Types: map[graph.Entity]graph.EntityType{"小林": "Person", "小周": "Person", "杭州": "Location", "成都": "Location"}, Additions: []memory.Memory{
		{Subject: "小林", Relation: "居住于", Object: "杭州"},
		{Subject: "小周", Relation: "居住于", Object: "成都"},
	}}); err != nil {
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
	g := &Gomory{store: store, languageClient: model}
	if err := g.Push(ctx, "invalid plan"); err == nil {
		t.Fatal("accepted deletion of an unrelated edge")
	}
	const history = "林搬到成都了。"
	if err := g.Push(ctx, history); err != nil {
		t.Fatalf("single-endpoint update failed (%T)", err)
	}
	var input UpdateInput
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

func TestRejectInvalidActions(t *testing.T) {
	input := UpdateInput{History: "A B", NewMemories: []MemoryFact{{Subject: "A", Object: "B"}}}
	edges := map[int]memory.StoredEdge{1: {ID: 1}}
	for i, response := range []string{
		`null`, `{}`, `[{}]`, `[{"action":"UNKNOWN"}]`,
		`[{"action":"DELETE"}]`, `[{"action":"DELETE","edge_id":2}]`,
		`[{"action":"DELETE","edge_id":1,"object":"B"}]`,
		`[{"action":"IGNORE","edge_id":1},{"action":"DELETE","edge_id":1}]`,
		`[{"action":"REINFORCE"}]`,
		`[{"action":"REINFORCE","edge_id":2}]`,
		`[{"action":"REINFORCE","edge_id":1,"subject":"A"}]`,
		`[{"action":"REINFORCE","edge_id":1,"weight":1}]`,
		`[{"action":"REINFORCE","edge_id":1},{"action":"REINFORCE","edge_id":1}]`,
		`[{"action":"REINFORCE","edge_id":1},{"action":"DELETE","edge_id":1}]`,
		`[{"action":"UPDATE","subject":"A","relation":"使用","object":"B"}]`,
		`[{"action":"UPDATE","edge_id":1,"subject":"A","relation":"使用"}]`,
		`[{"action":"ADD","edge_id":1,"subject":"A","relation":"使用","object":"B"}]`,
		`[{"action":"ADD","subject":"A","relation":"invalid","object":"B"}]`,
		`[{"action":"ADD","subject":"A","relation":"喜欢","object":"Z"}]`,
		`[{"action":"ADD","subject":"A","relation":"喜欢","object":"B","time":1}]`,
		`[{"action":"ADD","subject":"A","relation":"喜欢","object":"B"},
		  {"action":"UPDATE","edge_id":1,"subject":"A","relation":"喜欢","object":"B"}]`,
	} {
		if _, err := decodeMemoryPlan(`{"actions":`+response+`,"merges":[]}`, input, edges); err == nil {
			t.Errorf("invalid action accepted in case %d", i)
		}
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
			store := testStore(t)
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
			g := &Gomory{store: store, languageClient: model}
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

func TestIsolatedNodeCleanup(t *testing.T) {
	for _, action := range []string{"delete", "replace", "merge", "reuse"} {
		t.Run(action, func(t *testing.T) {
			store := testStore(t)
			ctx := t.Context()
			if _, err := store.Exec(`
				INSERT INTO node (entity) VALUES ('untouched');
				INSERT INTO node_alias (node_id, alias) SELECT id, 'oldC' FROM node WHERE entity = 'C'
			`); err != nil {
				t.Fatal(err)
			}
			edges, err := memory.QueryRelatedMemories(store, ctx, []memory.Memory{{Object: "C"}})
			if err != nil || len(edges) != 1 {
				t.Fatalf("expected one edge to C, got %v, err %v", edges, err)
			}
			changes := memory.Changes{Types: map[graph.Entity]graph.EntityType{"D": "Technology", "unused": "Technology"}, Deletions: edges}
			wantNodes, wantAliases := "A,B,untouched", 0
			switch action {
			case "replace":
				changes = memory.Changes{Updates: []memory.MemoryUpdate{{
					Edge: edges[0], Replacement: memory.Memory{Subject: "B", Relation: "使用", Object: "A"},
				}}}
			case "merge":
				changes.Merges = []memory.EntityMerge{{Target: "D", Sources: []graph.Entity{"C"}}}
			case "reuse":
				changes.Merges = []memory.EntityMerge{{Target: "D", Sources: []graph.Entity{"unused"}}}
				changes.Additions = []memory.Memory{{Subject: "oldC", Relation: "喜欢", Object: "A"}}
				wantNodes, wantAliases = "A,B,C,untouched", 1
			}
			if err := memory.ApplyMemoryChanges(store, ctx, "change", changes); err != nil {
				t.Fatal(err)
			}
			var nodes string
			var aliases int
			if err := store.QueryRow(`SELECT group_concat(entity ORDER BY entity),
				(SELECT COUNT(*) FROM node_alias) FROM node`).Scan(&nodes, &aliases); err != nil {
				t.Fatal(err)
			}
			if nodes != wantNodes || aliases != wantAliases {
				t.Fatalf("got nodes %q and %d aliases, want %q and %d", nodes, aliases, wantNodes, wantAliases)
			}
		})
	}
}

func TestMergeOnly(t *testing.T) {
	g := &Gomory{store: testStore(t), languageClient: &scriptedModel{responses: []string{
		`{"entities":[{"id":1,"name":"B","type":"Technology"},{"id":2,"name":"Beta","type":"Technology"},{"id":3,"name":"小贝","type":"Technology"}],
		"memories":[{"subject":1,"relation":"等价于","object":2},{"subject":3,"relation":"等价于","object":2}]}`,
		`{"actions":[],"merges":[{"target":"Beta","sources":["B","小贝"]}]}`,
	}}}
	if err := g.Push(t.Context(), "alias"); err != nil {
		t.Fatalf("merge failed (%T)", err)
	}
	var count int
	if err := g.store.QueryRow("SELECT COUNT(*) FROM source_message").Scan(&count); err != nil || count != 1 {
		t.Fatal("unexpected source for merge-only plan")
	}
	for _, name := range []string{"B", "小贝"} {
		result, err := g.Query(t.Context(), fmt.Sprintf(`[{"object":%q}]`, name))
		if err != nil || len(result.Memories) != 3 || result.Memories[0].Object != "Beta" {
			t.Fatalf("missing incoming edges for alias %q", name)
		}
	}
}

func TestRejectInvalidPlans(t *testing.T) {
	input := UpdateInput{
		History:         "history-only",
		NewMemories:     []MemoryFact{{Subject: "A", Object: "B"}},
		RelatedMemories: []MemoryFact{{Subject: "A", Object: "C"}},
	}
	for i, response := range []string{
		`[]`, `{"actions":[]}`, `{"merges":[]}`, `{"actions":[],"merges":null}`,
		`{"actions":[{"action":"DELETE","edge_id":4}],"merges":[]}`,
		`{"actions":[],"merges":[{"target":"A","sources":[]}]}`,
		`{"actions":[],"merges":[{"target":"A","sources":["history-only"]}]}`,
		`{"actions":[],"merges":[{"target":"A","sources":["A"]}]}`,
		`{"actions":[],"merges":[{"target":"A","sources":["B","B"]}]}`,
		`{"actions":[],"merges":[{"target":"A","sources":["B"]},{"target":"B","sources":["C"]}]}`,
		`{"actions":[],"merges":[{"target":"A","sources":["B"],"unexpected":1}]}`,
	} {
		if _, err := decodeMemoryPlan(response, input, nil); err == nil {
			t.Errorf("invalid plan accepted in case %d", i)
		}
	}
}

func TestMergeGroupsCannotOverlapThroughAliases(t *testing.T) {
	store := testStore(t)
	if _, err := store.Exec("INSERT INTO node_alias (node_id, alias) SELECT id, 'AliasB' FROM node WHERE entity = 'B'"); err != nil {
		t.Fatal(err)
	}
	g := &Gomory{store: store, languageClient: &scriptedModel{responses: []string{
		`{"entities":[{"id":1,"name":"B","type":"Technology"},{"id":2,"name":"X","type":"Technology"},{"id":3,"name":"AliasB","type":"Technology"},{"id":4,"name":"Y","type":"Technology"}],
		"memories":[{"subject":1,"relation":"等价于","object":2},{"subject":3,"relation":"等价于","object":4}]}`,
		`{"actions":[],"merges":[{"target":"X","sources":["B"]},{"target":"Y","sources":["AliasB"]}]}`,
	}}}
	if err := g.Push(t.Context(), "conflicting groups"); err == nil {
		t.Fatal("one stored node cannot be merged into two targets")
	}
	var nodes int
	if err := store.QueryRow("SELECT COUNT(*) FROM node").Scan(&nodes); err != nil || nodes != 3 {
		t.Fatal("rejected plan left new nodes")
	}
}

func TestOmittedActionsDoNotWrite(t *testing.T) {
	model := &scriptedModel{responses: []string{
		`{"entities":[{"id":1,"name":"A","type":"Person"},{"id":2,"name":"B","type":"Technology"},{"id":3,"name":"Z","type":"Technology"}],
		"memories":[{"subject":1,"relation":"使用","object":2},{"subject":1,"relation":"了解","object":3}]}`,
		`{"actions":[],"merges":[]}`,
	}}
	g := &Gomory{store: testStore(t), languageClient: model}
	if err := g.Push(t.Context(), "no change"); err != nil {
		t.Fatalf("empty action list failed (%T)", err)
	}
	var sources, facts, nodes int
	err := g.store.QueryRow("SELECT (SELECT COUNT(*) FROM source_message), (SELECT COUNT(*) FROM edge), (SELECT COUNT(*) FROM node)").Scan(&sources, &facts, &nodes)
	if err != nil || sources != 1 || facts != 4 || nodes != 3 {
		t.Fatal("omitted facts must not be added or deleted")
	}
}

func TestActionRollbackAndNoOp(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	edges, err := memory.QueryRelatedMemories(store, ctx, []memory.Memory{{Subject: "A", Object: "B"}})
	if err != nil || len(edges) != 4 {
		t.Fatal("missing candidates")
	}
	first, second := edges[0], edges[1]
	changes := memory.Changes{
		Deletions: []memory.StoredEdge{second},
		Updates:   []memory.MemoryUpdate{{Edge: first, Replacement: memory.Memory{Subject: "A", Relation: "使用", Object: "C"}}},
	}
	if err := memory.ApplyMemoryChanges(store, ctx, "collision", changes); err == nil {
		t.Fatal("accepted duplicate target")
	}
	changes.Updates[0].Edge.SourceMessageID++
	changes.Updates[0].Replacement.Object = "D"
	changes.Types = map[graph.Entity]graph.EntityType{"D": "Technology"}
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
