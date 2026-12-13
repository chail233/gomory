package api

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"log"
	"strings"

	"gomory/internal/graph"
	"gomory/internal/llm"
	"gomory/internal/memory"

	"github.com/openai/openai-go/v3"
)

func (g *Gomory) planUpdates(ctx context.Context, history string, newMemories []memory.Memory) (memory.Changes, error) {
	candidates, err := memory.QueryUpdateCandidates(g.store, ctx, newMemories)
	if err != nil {
		return memory.Changes{}, fmt.Errorf("query memory update candidates: %w", err)
	}
	input := UpdateInput{History: history, NewMemories: make([]MemoryFact, len(newMemories))}
	for i, fact := range newMemories {
		input.NewMemories[i] = MemoryFact{Subject: fact.Subject, Relation: fact.Relation, Object: fact.Object}
	}
	edgesByID := make(map[int]memory.StoredEdge, len(candidates))
	for _, candidate := range candidates {
		edge := candidate.Edge
		fact := &input.NewMemories[candidate.NewFactIndex]
		fact.Subject, fact.Object = edge.Subject, edge.Object
		if _, seen := edgesByID[edge.ID]; !seen {
			edgesByID[edge.ID] = edge
			input.ExistingMemories = append(input.ExistingMemories, MemoryFact{
				EdgeID: &edge.ID, Subject: edge.Subject, Relation: edge.Relation, Object: edge.Object,
			})
		}
	}

	payload, err := json.Marshal(input)
	if err != nil {
		return memory.Changes{}, fmt.Errorf("encode memory update input: %w", err)
	}
	response, err := g.languageClient.CompleteMessages(ctx, []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(llm.GetUpdatePrompt),
		openai.SystemMessage(memory.GetRelations()),
		openai.UserMessage(string(payload)),
	})
	if err != nil {
		return memory.Changes{}, fmt.Errorf("request memory updates: %w", err)
	}
	return decodeMemoryActions(response, input, edgesByID)
}

func decodeMemoryActions(response string, input UpdateInput, candidates map[int]memory.StoredEdge) (memory.Changes, error) {
	var actions []MemoryAction
	if err := json.Unmarshal([]byte(response), &actions, json.RejectUnknownMembers(true)); err != nil {
		return memory.Changes{}, fmt.Errorf("decode memory actions: %w", err)
	}
	if actions == nil {
		return memory.Changes{}, fmt.Errorf("expected a memory action array")
	}

	names := make(map[graph.Entity]bool)
	for _, fact := range input.NewMemories {
		names[fact.Subject], names[fact.Object] = true, true
	}
	for _, edge := range candidates {
		names[edge.Subject], names[edge.Object] = true, true
	}
	known := func(name graph.Entity) bool {
		return name != "" && (names[name] || strings.Contains(input.History, string(name)))
	}

	var changes memory.Changes
	seen := make(map[int]bool)
	targets := make(map[memory.Memory]bool)
	for i, action := range actions {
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
				Subject:  graph.Entity(strings.TrimSpace(string(action.Subject))),
				Relation: action.Relation,
				Object:   graph.Entity(strings.TrimSpace(string(action.Object))),
			}
			if !known(fact.Subject) || !known(fact.Object) || !memory.InRelations(fact.Relation) {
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
		case "DELETE", "IGNORE":
			if action.Subject != "" || action.Relation != "" || action.Object != "" {
				return memory.Changes{}, fmt.Errorf("action %d: unexpected triple", i)
			}
			if action.Action == "DELETE" {
				if action.EdgeID == nil {
					return memory.Changes{}, fmt.Errorf("action %d: missing deletion target", i)
				}
				changes.Deletions = append(changes.Deletions, edge)
			}
		default:
			return memory.Changes{}, fmt.Errorf("action %d: unsupported memory action", i)
		}
	}
	return changes, nil
}

func (g *Gomory) mergeRelatedEntities(ctx context.Context, history string, pendingEntities []graph.Entity) error {
	queried := make(map[graph.Entity]struct{}, len(pendingEntities))
	seenMemories := make(map[memory.Memory]struct{})
	candidates := make(map[graph.Entity]struct{})
	var mergeInfo []memory.Memory
	for _, entity := range pendingEntities {
		if _, ok := queried[entity]; ok {
			continue
		}
		queried[entity] = struct{}{}

		outgoing, err := memory.QueryOutgoing(g.store, ctx, entity)
		if err != nil {
			return fmt.Errorf("query outgoing memories for %q: %w", entity, err)
		}
		incoming, err := memory.QueryIncoming(g.store, ctx, entity)
		if err != nil {
			return fmt.Errorf("query incoming memories for %q: %w", entity, err)
		}
		for _, match := range append(outgoing, incoming...) {
			if _, ok := seenMemories[*match]; ok {
				continue
			}
			seenMemories[*match] = struct{}{}
			mergeInfo = append(mergeInfo, *match)
			candidates[match.Subject] = struct{}{}
			candidates[match.Object] = struct{}{}
		}
	}
	if len(candidates) < 2 {
		return nil
	}

	payload, err := json.Marshal(struct {
		History  string          `json:"history"`
		Memories []memory.Memory `json:"memories"`
	}{History: history, Memories: mergeInfo})
	if err != nil {
		return fmt.Errorf("encode entity merge input: %w", err)
	}
	response, err := g.languageClient.CompleteMessages(ctx, []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(llm.GetMergePrompt),
		openai.UserMessage(string(payload)),
	})
	if err != nil {
		return fmt.Errorf("request entity merge groups: %w", err)
	}

	var groups [][]graph.Entity
	if err := json.Unmarshal([]byte(response), &groups); err != nil {
		return fmt.Errorf("decode entity merge groups: %w", err)
	}
	seenEntities := make(map[graph.Entity]struct{})
	validGroups := make([][]graph.Entity, 0, len(groups))
	for i, group := range groups {
		if reason := mergeGroupProblem(group, candidates, seenEntities); reason != "" {
			log.Printf("Skip entity merge group %d: %s", i+1, reason)
			continue
		}
		for _, entity := range group {
			seenEntities[entity] = struct{}{}
		}
		validGroups = append(validGroups, group)
	}

	for _, group := range validGroups {
		target := group[0]
		for _, source := range group[1:] {
			if _, err := memory.MergeEntity(g.store, ctx, target, source); err != nil {
				return fmt.Errorf("merge entity %q into %q: %w", source, target, err)
			}
		}
	}
	return nil
}

func mergeGroupProblem(group []graph.Entity, candidates, seen map[graph.Entity]struct{}) string {
	if len(group) < 2 {
		return "needs at least two names"
	}

	inGroup := make(map[graph.Entity]struct{}, len(group))
	for _, entity := range group {
		if strings.TrimSpace(string(entity)) == "" {
			return "contains an empty name"
		}
		if _, ok := candidates[entity]; !ok {
			return "contains an unknown candidate"
		}
		if _, ok := inGroup[entity]; ok {
			return "contains a duplicate name"
		}
		if _, ok := seen[entity]; ok {
			return "contains a name from an earlier group"
		}
		inGroup[entity] = struct{}{}
	}
	return ""
}
