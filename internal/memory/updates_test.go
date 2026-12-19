package memory

import (
	"maps"
	"testing"
)

func TestCleanupCandidates(t *testing.T) {
	changes := Changes{
		Deletions: []StoredEdge{{FromID: 1, ToID: 2}},
		Updates:   []MemoryUpdate{{Edge: StoredEdge{FromID: 2, ToID: 3}}},
	}
	// Node 2 was merged into 4. Its old ID can already belong to another node.
	got := cleanupCandidates(changes, map[int]int{2: 4})
	want := map[int]bool{1: true, 3: true, 4: true}
	if !maps.Equal(got, want) {
		t.Fatalf("cleanup candidates = %v, want %v", got, want)
	}
}
