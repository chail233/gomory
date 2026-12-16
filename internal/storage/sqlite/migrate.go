package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"regexp"
	"strings"
)

type migration struct {
	name string
	sql  string
}

func loadMigrations(files fs.FS) ([]migration, error) {
	// ReadDir sorts by filename. Fixed-width prefixes make the order numeric.
	entries, err := fs.ReadDir(files, "migrations")
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("no database migrations")
	}
	validName := regexp.MustCompile(`^[0-9]{4}_[a-z0-9_]+\.sql$`)
	steps := make([]migration, len(entries))
	for i, entry := range entries {
		name := entry.Name()
		if !validName.MatchString(name) || !strings.HasPrefix(name, fmt.Sprintf("%04d_", i+1)) {
			return nil, fmt.Errorf("expected migration %04d, found %q", i+1, name)
		}
		script, err := fs.ReadFile(files, "migrations/"+name)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(script)) == "" {
			return nil, fmt.Errorf("empty migration %s", name)
		}
		steps[i] = migration{name, string(script)}
	}
	return steps, nil
}

func (s *Store) migrate(ctx context.Context, files fs.FS) (err error) {
	steps, err := loadMigrations(files)
	if err != nil {
		return err
	}
	conn, err := s.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	// Serialize version checks and upgrades across Gomory processes.
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, rollbackErr := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
			err = errors.Join(err, rollbackErr)
		}
	}()

	var version int
	if err := conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version < 0 || version > len(steps) {
		log.Printf("Unsupported database version %d (maximum %d). Use a compatible Gomory binary or restore a backup.", version, len(steps))
		return fmt.Errorf("unsupported database version %d (maximum %d)", version, len(steps))
	}
	if version < len(steps) {
		if err := prepareUpgrade(ctx, conn, version); err != nil {
			return err
		}
		if err := applyMigrations(ctx, conn, version, steps[version:]); err != nil {
			return err
		}
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("commit migrations: %w", err)
	}
	committed = true
	log.Printf("Database ready at version %d", len(steps))
	return nil
}

func prepareUpgrade(ctx context.Context, conn *sql.Conn, version int) error {
	if version == 0 {
		var empty bool
		if err := conn.QueryRowContext(ctx, "SELECT NOT EXISTS (SELECT 1 FROM sqlite_schema)").Scan(&empty); err != nil || empty {
			return err
		}
		// Check the current table and column names before adopting a database.
		const columns = `SELECT n.id, n.entity, a.node_id, a.alias, s.id, s.message,
			e.id, e.from_id, e.to_id, e.relation, e.update_at, e.source_message_id
			FROM node n, node_alias a, source_message s, edge e LIMIT 0`
		if _, err := conn.ExecContext(ctx, columns); err != nil {
			log.Print("Unrecognized unversioned database. Check the data directory.")
			return fmt.Errorf("check baseline schema: %w", err)
		}
	}
	if err := backupBeforeMigration(ctx, conn, version); err != nil {
		log.Print("Database backup failed. Check the data directory and free space.")
		return fmt.Errorf("backup before migration: %w", err)
	}
	return nil
}

func applyMigrations(ctx context.Context, conn *sql.Conn, version int, pending []migration) error {
	for _, step := range pending {
		if _, err := conn.ExecContext(ctx, step.sql); err != nil {
			log.Printf("Database migration %s failed", step.name)
			return fmt.Errorf("apply %s: %w", step.name, err)
		}
		version++
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
			return fmt.Errorf("record database version %d: %w", version, err)
		}
	}
	var invalid bool
	if err := conn.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pragma_foreign_key_check)").Scan(&invalid); err != nil {
		return err
	}
	if invalid {
		log.Print("Database migration failed the foreign key check")
		return errors.New("foreign key violation after migration")
	}
	return nil
}
