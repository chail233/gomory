package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// String IDs preserve SQLite integers outside JavaScript's safe numeric range.
type Snapshot struct {
	ExportedAt int64          `json:"exportedAt"`
	Nodes      []SnapshotNode `json:"nodes"`
	Edges      []SnapshotEdge `json:"edges"`
}

type SnapshotNode struct {
	ID      string   `json:"id"`
	Entity  string   `json:"entity"`
	Aliases []string `json:"aliases"`
}

type SnapshotEdge struct {
	ID              string  `json:"id"`
	From            string  `json:"from"`
	To              string  `json:"to"`
	Relation        string  `json:"relation"`
	Weight          float64 `json:"weight"`
	UpdatedAt       int64   `json:"updatedAt"`
	WeightUpdatedAt int64   `json:"weightUpdatedAt"`
}

// ReadSnapshot bypasses service startup, including migrations and forgetting.
func ReadSnapshot(ctx context.Context, dataDir string) (*Snapshot, error) {
	path, err := filepath.Abs(filepath.Join(dataDir, "gomory.db"))
	if err != nil {
		return nil, err
	}
	dsn := url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(path), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer tx.Rollback()
	steps, err := loadMigrations(migrations)
	if err != nil {
		return nil, err
	}
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return nil, err
	}
	if version != len(steps) {
		return nil, fmt.Errorf("database version %d, expected %d; export requires the current schema", version, len(steps))
	}
	s := &Snapshot{ExportedAt: time.Now().Unix(), Nodes: []SnapshotNode{}, Edges: []SnapshotEdge{}}
	if err := s.readNodes(ctx, tx); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, from_id, to_id, relation, weight, update_at, weight_updated_at FROM edge ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e SnapshotEdge
		if err := rows.Scan(&e.ID, &e.From, &e.To, &e.Relation, &e.Weight, &e.UpdatedAt, &e.WeightUpdatedAt); err != nil {
			return nil, err
		}
		s.Edges = append(s.Edges, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s, tx.Commit()
}

func (s *Snapshot) readNodes(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT n.id, n.entity, a.alias FROM node n
 LEFT JOIN node_alias a ON n.id = a.node_id ORDER BY n.id, a.alias`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, entity string
		var alias sql.NullString
		if err := rows.Scan(&id, &entity, &alias); err != nil {
			return err
		}
		if len(s.Nodes) == 0 || s.Nodes[len(s.Nodes)-1].ID != id {
			s.Nodes = append(s.Nodes, SnapshotNode{ID: id, Entity: entity, Aliases: []string{}})
		}
		if alias.Valid {
			n := &s.Nodes[len(s.Nodes)-1]
			n.Aliases = append(n.Aliases, alias.String)
		}
	}
	return rows.Err()
}
