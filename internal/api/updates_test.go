package api

import (
	"testing"

	"github.com/chail233/gomory/internal/memory"
)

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
