package api

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/chail233/gomory/internal/graph"
	"github.com/chail233/gomory/internal/llm"
	"github.com/chail233/gomory/internal/llm/openai"
	"github.com/chail233/gomory/internal/memory"
)

func (g *Gomory) planChanges(ctx context.Context, history string, newMemories []memory.Memory, types map[graph.Entity]graph.EntityType) (memory.Changes, error) {
	related, err := memory.QueryRelatedMemories(g.store, ctx, newMemories)
	if err != nil {
		return memory.Changes{}, fmt.Errorf("query related memories: %w", err)
	}
	input := UpdateInput{
		History:     history,
		NewMemories: make([]MemoryFact, len(newMemories)),
		Types:       make(map[graph.Entity]graph.EntityType),
	}
	for i, fact := range newMemories {
		input.Types[fact.Subject] = types[fact.Subject]
		input.Types[fact.Object] = types[fact.Object]
		input.NewMemories[i] = MemoryFact{Subject: fact.Subject, Relation: fact.Relation, Object: fact.Object}
	}
	edgesByID := make(map[int]memory.StoredEdge, len(related))
	for _, edge := range related {
		edgesByID[edge.ID] = edge
		input.RelatedMemories = append(input.RelatedMemories, MemoryFact{
			EdgeID: &edge.ID, Subject: edge.Subject, Relation: edge.Relation, Object: edge.Object,
		})
	}

	payload, err := json.Marshal(input)
	if err != nil {
		return memory.Changes{}, fmt.Errorf("encode memory update input: %w", err)
	}
	response, err := g.languageClient.CompleteMessages(ctx, []openai.Message{
		openai.SystemMessage(llm.GetUpdatePrompt),
		openai.SystemMessage(memory.GetRelations()),
		openai.UserMessage(string(payload)),
	})
	if err != nil {
		return memory.Changes{}, fmt.Errorf("request memory updates: %w", err)
	}
	return decodeMemoryPlan(response, input, edgesByID)
}

func decodeMemoryPlan(response string, input UpdateInput, candidates map[int]memory.StoredEdge) (memory.Changes, error) {
	var plan MemoryPlan
	if err := json.Unmarshal([]byte(response), &plan, json.RejectUnknownMembers(true)); err != nil {
		return memory.Changes{}, fmt.Errorf("decode memory plan: %w", err)
	}
	if plan.Actions == nil || plan.Merges == nil {
		return memory.Changes{}, fmt.Errorf("expected actions and merges arrays")
	}

	names := make(map[graph.Entity]bool)
	for _, fact := range input.NewMemories {
		names[fact.Subject], names[fact.Object] = true, true
	}
	for _, edge := range candidates {
		names[edge.Subject], names[edge.Object] = true, true
	}
	canonical, err := validateMerges(plan.Merges, names)
	if err != nil {
		return memory.Changes{}, err
	}
	resolve := func(name graph.Entity) graph.Entity {
		name = graph.Entity(strings.TrimSpace(string(name)))
		if target, ok := canonical[name]; ok {
			return target
		}
		if names[name] {
			return name
		}
		return ""
	}

	changes := memory.Changes{Merges: plan.Merges, Types: input.Types}
	seen := make(map[int]bool)
	targets := make(map[memory.Memory]bool)
	for i, action := range plan.Actions {
		var edge memory.StoredEdge
		if action.EdgeID != nil {
			id := *action.EdgeID
			var ok bool
			edge, ok = candidates[id]
			if !ok || seen[id] {
				return memory.Changes{}, fmt.Errorf("action %d: unknown or repeated candidate", i)
			}
			seen[id] = true
		}
		switch action.Action {
		case "ADD", "UPDATE":
			if action.Action == "ADD" && action.EdgeID != nil {
				return memory.Changes{}, fmt.Errorf("action %d: ADD cannot specify an edge ID", i)
			}
			if action.Action == "UPDATE" && action.EdgeID == nil {
				return memory.Changes{}, fmt.Errorf("action %d: missing update target", i)
			}
			fact := memory.Memory{
				Subject:  resolve(action.Subject),
				Relation: action.Relation,
				Object:   resolve(action.Object),
			}
			if fact.Subject == "" || fact.Object == "" || !memory.InRelations(fact.Relation) {
				return memory.Changes{}, fmt.Errorf("action %d: invalid triple or unknown entity", i)
			}
			if targets[fact] {
				return memory.Changes{}, fmt.Errorf("action %d: duplicate target triple", i)
			}
			targets[fact] = true
			if action.Action == "ADD" {
				changes.Additions = append(changes.Additions, fact)
			} else {
				changes.Updates = append(changes.Updates, memory.MemoryUpdate{Edge: edge, Replacement: fact})
			}
		case "DELETE", "IGNORE", "REINFORCE":
			if action.Subject != "" || action.Relation != "" || action.Object != "" {
				return memory.Changes{}, fmt.Errorf("action %d: unexpected triple", i)
			}
			if action.Action != "IGNORE" && action.EdgeID == nil {
				return memory.Changes{}, fmt.Errorf("action %d: missing %s target", i, action.Action)
			}
			switch action.Action {
			case "DELETE":
				changes.Deletions = append(changes.Deletions, edge)
			case "REINFORCE":
				changes.Reinforcements = append(changes.Reinforcements, edge)
			}
		default:
			return memory.Changes{}, fmt.Errorf("action %d: unsupported memory action", i)
		}
	}
	return changes, nil
}

func validateMerges(groups []memory.EntityMerge, names map[graph.Entity]bool) (map[graph.Entity]graph.Entity, error) {
	canonical := make(map[graph.Entity]graph.Entity)
	for i, group := range groups {
		if len(group.Sources) == 0 {
			return nil, fmt.Errorf("merge %d: missing sources", i)
		}
		for _, name := range append([]graph.Entity{group.Target}, group.Sources...) {
			if strings.TrimSpace(string(name)) == "" || !names[name] || canonical[name] != "" {
				return nil, fmt.Errorf("merge %d: invalid or repeated entity", i)
			}
			canonical[name] = group.Target
		}
	}
	return canonical, nil
}
