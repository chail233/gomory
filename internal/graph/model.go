package graph

type Entity string
type EntityType string
type Relation string

const DefaultWeight float64 = 0.5

type Node struct {
	ID              int
	OutgoingEdgeIDs []int
	IncomingEdgeIDs []int
	Entity          Entity
	Type            EntityType
	Alias           []string
}

type Edge struct {
	ID              int
	From            int
	To              int
	Relation        Relation
	Weight          float64
	WeightUpdatedAt int64
	UpdateAt        int64
	SourceMessageID int
}

type SourceMessage string
