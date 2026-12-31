package memory

import (
	"strings"
	"testing"

	"github.com/chail233/gomory/internal/graph"
)

func TestEntityTypeVocabulary(t *testing.T) {
	prompt := GetEntityTypes()
	for _, typ := range []graph.EntityType{
		"Person", "Organization", "Location", "Technology", "Product", "Project", "Work",
		"Activity", "Food", "Domain", "Animal", "Item", "Occupation", "Language",
	} {
		if !InEntityTypes(typ) || strings.Count(prompt, "\n"+string(typ)+"：") != 1 {
			t.Errorf("expected %q to be accepted and listed exactly once", typ)
		}
	}
	for _, typ := range []graph.EntityType{"", "person", "Other", "Unknown"} {
		if InEntityTypes(typ) {
			t.Errorf("accepted unsupported entity type %q", typ)
		}
	}
}
