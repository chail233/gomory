package memory

import (
	"gomory/internal/graph"
	"slices"
	"strings"
)

var Relations = []graph.Relation{
	"属于",
	"包含",
	"拥有",
	"喜欢",
	"讨厌",
	"计划",
	"希望",
	"相信",
	"怀疑",
	"期待",
	"害怕",
	"嫉妒",
	"羡慕",
	"关心",
	"尊重",
	"忽视",
	"使用",
	"是",
}

func GetRelations() string {
	strs := make([]string, len(Relations))
	for i, relation := range Relations {
		strs[i] = string(relation)
	}
	return strings.Join(strs, "\n")
}

func InRelations(relation graph.Relation) bool {
	return slices.Contains(Relations, relation)
}
