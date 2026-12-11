package api

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"gomory/internal/graph"
	"log"
	"strings"

	"gomory/internal/llm"
	"gomory/internal/memory"

	"github.com/openai/openai-go/v3"
)

func (g *Gomory) planUpdates(ctx context.Context, newMemories []memory.Memory) ([]memory.MemoryUpdate, []memory.Memory, error) {
	candidates, err := memory.QueryUpdateCandidates(g.store, ctx, newMemories)
	if err != nil {
		return nil, nil, fmt.Errorf("query memory update candidates: %w", err)
	}
	input := UpdateInput{NewMemories: newMemories}
	edgesByID := make(map[int]memory.StoredEdge, len(candidates))
	edgesByFact := make([]map[int]struct{}, len(newMemories))
	for _, candidate := range candidates {
		edge := candidate.Edge
		index := candidate.NewFactIndex
		input.NewMemories[index].Subject = edge.Subject
		input.NewMemories[index].Object = edge.Object
		if edgesByFact[index] == nil {
			edgesByFact[index] = make(map[int]struct{})
		}
		edgesByFact[index][edge.ID] = struct{}{}
		if _, seen := edgesByID[edge.ID]; !seen {
			edgesByID[edge.ID] = edge
			input.ExistingMemories = append(input.ExistingMemories, ExistingMemoryFact{EdgeID: edge.ID, Memory: edge.Memory})
		}
	}

	payload, err := json.Marshal(input)
	if err != nil {
		return nil, nil, fmt.Errorf("encode memory update input: %w", err)
	}
	response, err := g.languageClient.CompleteMessages(ctx, []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(llm.GetUpdatePrompt),
		openai.UserMessage(string(payload)),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("request memory updates: %w", err)
	}
	output, err := decodeMemoryUpdateOutput(response)
	if err != nil {
		return nil, nil, fmt.Errorf("decode memory updates: %w", err)
	}

	discarded := make([]bool, len(input.NewMemories))
	for _, index := range output.DiscardedIndices {
		if index < 0 || index >= len(discarded) {
			return nil, nil, fmt.Errorf("discarded memory index %d is out of range", index)
		}
		discarded[index] = true
	}

	updates := make([]memory.MemoryUpdate, 0, len(output.Updates))
	for _, choice := range output.Updates {
		index := choice.NewFactIndex
		if index < 0 || index >= len(input.NewMemories) {
			return nil, nil, fmt.Errorf("update memory index %d is out of range", index)
		}
		edge, available := edgesByID[choice.OldEdgeID]
		_, sameEndpoints := edgesByFact[index][choice.OldEdgeID]
		if !available || !sameEndpoints {
			return nil, nil, fmt.Errorf("edge %d is not an update candidate for new memory %d", choice.OldEdgeID, index)
		}
		relation := input.NewMemories[index].Relation
		if edge.Relation == relation {
			return nil, nil, fmt.Errorf("update for edge %d repeats its existing relation", edge.ID)
		}
		updates = append(updates, memory.MemoryUpdate{Edge: edge, Relation: relation})
		delete(edgesByID, edge.ID)
		discarded[index] = true
	}

	additions := make([]memory.Memory, 0, len(input.NewMemories))
	for index, fact := range input.NewMemories {
		if !discarded[index] {
			additions = append(additions, fact)
		}
	}
	return updates, additions, nil
}

func decodeMemoryUpdateOutput(response string) (UpdateOutput, error) {
	var decoded struct {
		Updates []struct {
			OldEdgeID    *int `json:"old_edge_id"`
			NewFactIndex *int `json:"new_fact_index"`
		} `json:"updates"`
		DiscardedIndices []*int `json:"discarded_indices"`
	}
	if err := json.Unmarshal([]byte(response), &decoded, json.RejectUnknownMembers(true)); err != nil {
		return UpdateOutput{}, err
	}
	if decoded.Updates == nil || decoded.DiscardedIndices == nil {
		return UpdateOutput{}, fmt.Errorf("updates and discarded_indices must both be arrays")
	}

	var output UpdateOutput
	for _, choice := range decoded.Updates {
		if choice.OldEdgeID == nil || choice.NewFactIndex == nil {
			return UpdateOutput{}, fmt.Errorf("each update needs an old_edge_id and a new_fact_index")
		}
		output.Updates = append(output.Updates, UpdateChoice{
			OldEdgeID: *choice.OldEdgeID, NewFactIndex: *choice.NewFactIndex,
		})
	}
	for _, index := range decoded.DiscardedIndices {
		if index == nil {
			return UpdateOutput{}, fmt.Errorf("discarded_indices must contain integers")
		}
		output.DiscardedIndices = append(output.DiscardedIndices, *index)
	}
	return output, nil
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
			return fmt.Sprintf("contains unknown candidate %q", entity)
		}
		if _, ok := inGroup[entity]; ok {
			return fmt.Sprintf("repeats %q", entity)
		}
		if _, ok := seen[entity]; ok {
			return fmt.Sprintf("%q already appears in an earlier group", entity)
		}
		inGroup[entity] = struct{}{}
	}
	return ""
}
