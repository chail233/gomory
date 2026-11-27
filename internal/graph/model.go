package graph

type Entity string
type Relation string

type Node struct {
	ID              int
	OutgoingEdgeIDs []int
	IncomingEdgeIDs []int
	Entity          Entity
	Alias           []string
}

type Edge struct {
	ID              int
	From            int
	To              int
	Relation        Relation
	UpdateAt        int64
	SourceMessageID int
}

type SourceMessage string
