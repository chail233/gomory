package api

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/chail233/gomory/internal/memory"
)

func TestQueryOutputIncludesZeroWeight(t *testing.T) {
	data, err := json.Marshal(QueryOutput{Memories: []memory.Memory{{Weight: 0}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"weight":0`) {
		t.Errorf("missing zero weight in %s", data)
	}
}
