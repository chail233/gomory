package api

import (
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/memory"
)

type extraction struct {
	Entities []struct {
		ID   int              `json:"id"`
		Name graph.Entity     `json:"name"`
		Type graph.EntityType `json:"type"`
	} `json:"entities"`
	Memories []struct {
		Subject  int            `json:"subject"`
		Relation graph.Relation `json:"relation"`
		Object   int            `json:"object"`
	} `json:"memories"`
}

// Extraction IDs are local to one response. Reject ambiguous references
// regardless of declaration order, without losing unrelated valid facts.
func decodeExtraction(response string) ([]memory.Memory, map[graph.Entity]graph.EntityType, error) {
	var data extraction
	if err := json.Unmarshal([]byte(response), &data, json.RejectUnknownMembers(true)); err != nil {
		return nil, nil, fmt.Errorf("decode extraction: %w", err)
	}
	if data.Entities == nil || data.Memories == nil {
		return nil, nil, fmt.Errorf("expected entities and memories arrays")
	}
	ids := make(map[int]int)
	names := make(map[graph.Entity]int)
	for i := range data.Entities {
		e := &data.Entities[i]
		e.Name = graph.Entity(strings.TrimSpace(string(e.Name)))
		ids[e.ID]++
		names[e.Name]++
	}
	byID := make(map[int]graph.Entity)
	types := make(map[graph.Entity]graph.EntityType)
	for _, e := range data.Entities {
		if e.ID <= 0 || ids[e.ID] != 1 || e.Name == "" || names[e.Name] != 1 || !memory.InEntityTypes(e.Type) {
			continue
		}
		byID[e.ID] = e.Name
		types[e.Name] = e.Type
	}
	var facts []memory.Memory
	for _, m := range data.Memories {
		subject, object := byID[m.Subject], byID[m.Object]
		if subject == "" || object == "" || !memory.InRelations(m.Relation) {
			continue
		}
		facts = append(facts, memory.Memory{Subject: subject, Relation: m.Relation, Object: object})
	}
	return facts, types, nil
}
