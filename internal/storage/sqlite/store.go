package sqlite

import (
	"context"
	"database/sql"
	"embed"
)

type Store struct {
	*sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{DB: db}
}

//go:embed migrations
var migrations embed.FS

func (s *Store) Init(ctx context.Context) error {
	return s.migrate(ctx, migrations)
}
