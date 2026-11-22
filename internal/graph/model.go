package graph

type Node struct {
	ID              int
	OutgoingEdgeIDs []int
	IncomingEdgeIDs []int
	Entity          string
	Alias           []string
}

type Edge struct {
	ID              int
	From            int
	To              int
	Relation        string
	UpdateAt        int64
	SourceMessageID int
}

type SourceMessage string
