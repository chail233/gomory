package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

func backupBeforeMigration(ctx context.Context, conn *sql.Conn, version int) error {
	var path string
	if err := conn.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		return err
	}
	if path == "" {
		return nil // In-memory database.
	}
	dir := filepath.Join(filepath.Dir(path), "backups")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	stamp := time.Now().UTC().Format("20060102T150405.000000000Z")
	f, err := os.CreateTemp(dir, fmt.Sprintf("gomory-v%d-%s-*.tmp", version, stamp))
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Close(); err != nil {
		return err
	}

	// VACUUM INTO needs its own connection. The migration connection holds
	// the write lock so this snapshot includes all commits before the upgrade.
	dsn := url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(path), RawQuery: "mode=ro"}
	reader, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return err
	}
	if _, err := reader.ExecContext(ctx, "VACUUM main INTO ?", f.Name()); err != nil {
		reader.Close()
		return err
	}
	if err := reader.Close(); err != nil {
		return err
	}
	final := strings.TrimSuffix(f.Name(), ".tmp") + ".db"
	if err := os.Rename(f.Name(), final); err != nil {
		return err
	}
	log.Printf("Database backup created in backups/%s", filepath.Base(final))
	if err := pruneBackups(dir, filepath.Base(final)); err != nil {
		log.Print("Could not remove old automatic backups. Check the backups directory.")
	}
	return nil
}

func pruneBackups(dir, newest string) error {
	const keep = 3
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	// Sort by UTC timestamp, not the version prefix. Always retain this run's
	// snapshot even if the system clock moved backwards.
	pattern := regexp.MustCompile(`^gomory-v[0-9]+-([0-9]{8}T[0-9]{6}\.[0-9]{9}Z)-[0-9]+\.db$`)
	type backup struct{ name, stamp string }
	var old []backup
	for _, entry := range entries {
		if entry.Name() == newest || !entry.Type().IsRegular() {
			continue
		}
		if m := pattern.FindStringSubmatch(entry.Name()); m != nil {
			old = append(old, backup{m[0], m[1]})
		}
	}
	slices.SortFunc(old, func(a, b backup) int { return strings.Compare(a.stamp, b.stamp) })
	for len(old) >= keep {
		if err := os.Remove(filepath.Join(dir, old[0].name)); err != nil {
			return err
		}
		old = old[1:]
	}
	return nil
}
