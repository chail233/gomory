package sqlite

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	dsn := url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(path), RawQuery: "_pragma=foreign_keys(1)"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func testMigrations(t *testing.T, scripts ...string) fstest.MapFS {
	t.Helper()
	initial, err := migrations.ReadFile("migrations/0001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{"migrations/0001_initial.sql": {Data: initial}}
	for i, script := range scripts {
		files[fmt.Sprintf("migrations/%04d_test.sql", i+2)] = &fstest.MapFile{Data: []byte(script)}
	}
	return files
}

func TestMigrationRejectsInvalidFilesBeforeWriting(t *testing.T) {
	for _, name := range []string{"0001_again.sql", "0003_gap.sql", "bad.sql", "0002_empty.sql"} {
		t.Run(name, func(t *testing.T) {
			db := openTestDB(t, ":memory:")
			files := testMigrations(t)
			script := "SELECT 1"
			if name == "0002_empty.sql" {
				script = "   \n"
			}
			files["migrations/"+name] = &fstest.MapFile{Data: []byte(script)}
			if err := NewStore(db).migrate(t.Context(), files); err == nil {
				t.Fatal("accepted invalid migration")
			}
			checkInt(t, db, "PRAGMA user_version", 0)
			checkInt(t, db, "SELECT count(*) FROM sqlite_schema", 0)
		})
	}
}

func TestMigrationRejectsUnrelatedDatabase(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "gomory.db"))
	execSQL(t, db, "CREATE TABLE unrelated (id INTEGER)")
	if err := NewStore(db).Init(t.Context()); err == nil {
		t.Fatal("unrelated database adopted as Gomory")
	}
	checkInt(t, db, "PRAGMA user_version", 0)
	checkInt(t, db, "SELECT count(*) FROM sqlite_schema", 1)
}

func TestMigrationFailureRollsBackWholeBatch(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"SQL error", "INSERT INTO missing_table VALUES(42)"},
		{"foreign key violation", "INSERT INTO node_alias VALUES (42, 'bad')"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			db := openTestDB(t, filepath.Join(dir, "gomory.db"))
			store := NewStore(db)
			if err := store.migrate(t.Context(), testMigrations(t)); err != nil {
				t.Fatal(err)
			}
			execSQL(t, db, "INSERT INTO node VALUES (1, 'before'); PRAGMA foreign_keys=OFF")
			files := testMigrations(t, "ALTER TABLE node ADD COLUMN extra TEXT; UPDATE node SET entity='after';", tc.script)
			if err := store.migrate(t.Context(), files); err == nil {
				t.Fatal("invalid migration succeeded")
			}
			checkInt(t, db, "PRAGMA user_version", 1)
			checkInt(t, db, "SELECT count(*) FROM node WHERE entity='before'", 1)
			checkInt(t, db, "SELECT count(*) FROM pragma_table_info('node') WHERE name='extra'", 0)
			if len(backupFiles(t, dir)) != 1 {
				t.Fatal("expected a pre-upgrade backup")
			}
			// A corrected retry must apply both files in order, exactly once.
			files = testMigrations(t, "ALTER TABLE node ADD COLUMN extra INTEGER", "UPDATE node SET extra=42")
			for range 2 {
				if err := store.migrate(t.Context(), files); err != nil {
					t.Fatal(err)
				}
			}
			checkInt(t, db, "PRAGMA user_version", 3)
			checkInt(t, db, "SELECT extra FROM node WHERE id=1", 42)
			if len(backupFiles(t, dir)) != 2 {
				t.Fatal("expected one backup per upgrade attempt")
			}
		})
	}
}

func TestBackupFailurePreventsUpgrade(t *testing.T) {
	dir := t.TempDir()
	db := openTestDB(t, filepath.Join(dir, "gomory.db"))
	store := NewStore(db)
	if err := store.migrate(t.Context(), testMigrations(t)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backups"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.migrate(t.Context(), testMigrations(t, "DROP TABLE edge")); err == nil {
		t.Fatal("upgrade proceeded without backup")
	}
	checkInt(t, db, "PRAGMA user_version", 1)
	checkInt(t, db, "SELECT count(*) FROM edge", 0)
}

func TestBackupRetention(t *testing.T) {
	dir := t.TempDir()
	db := openTestDB(t, filepath.Join(dir, "gomory.db"))
	store := NewStore(db)
	if err := os.Mkdir(filepath.Join(dir, "backups"), 0700); err != nil {
		t.Fatal(err)
	}
	manual := filepath.Join(dir, "backups", "gomory-v1-manual.db")
	if err := os.WriteFile(manual, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var scripts []string
	for range 5 {
		if err := store.migrate(t.Context(), testMigrations(t, scripts...)); err != nil {
			t.Fatal(err)
		}
		scripts = append(scripts, "INSERT INTO node(entity) VALUES ('next')")
	}
	if _, err := os.Stat(manual); err != nil {
		t.Fatal(err)
	}
	files := backupFiles(t, dir)
	if len(files) != 4 {
		t.Fatalf("expected three automatic backups plus manual file: %v", files)
	}
	for i, path := range files[1:] {
		if !strings.HasPrefix(filepath.Base(path), fmt.Sprintf("gomory-v%d-", i+2)) {
			t.Fatalf("unexpected backup: %s", path)
		}
		checkInt(t, openTestDB(t, path), "PRAGMA user_version", i+2)
	}
}

func execSQL(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}

func checkInt(t *testing.T, db *sql.DB, query string, want int) {
	t.Helper()
	var got int
	if err := db.QueryRow(query).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("%s = %d, want %d", query, got, want)
	}
}

func backupFiles(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "backups", "gomory-v*.db"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestInitNewAndCurrentDatabase(t *testing.T) {
	dir := t.TempDir()
	db := openTestDB(t, filepath.Join(dir, "gomory.db"))
	store := NewStore(db)
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkInt(t, db, "PRAGMA user_version", len(entries))
	checkInt(t, db, "SELECT count(*) FROM sqlite_schema WHERE name IN ('cleanup_source_after_delete','cleanup_source_after_update')", 2)
	execSQL(t, db, "INSERT INTO node(entity) VALUES ('A')")
	if err := store.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkInt(t, db, "SELECT count(*) FROM node WHERE entity='A'", 1)
	if files := backupFiles(t, dir); len(files) != 0 {
		t.Fatalf("unnecessary backups: %v", files)
	}
}

func TestInitRejectsNewerDatabaseBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	db := openTestDB(t, filepath.Join(dir, "gomory.db"))
	execSQL(t, db, "PRAGMA user_version = 9999")
	if err := NewStore(db).Init(t.Context()); err == nil {
		t.Fatal("expected downgrade to be rejected")
	}
	checkInt(t, db, "PRAGMA user_version", 9999)
	checkInt(t, db, "SELECT count(*) FROM sqlite_schema", 0)
	if len(backupFiles(t, dir)) != 0 {
		t.Fatal("unexpected backup for newer version")
	}
}

func TestInitBacksUpUnversionedDatabase(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "数据 #1")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, filepath.Join(dir, "gomory.db"))
	store := NewStore(db)
	filesV1 := testMigrations(t)
	execSQL(t, db, string(filesV1["migrations/0001_initial.sql"].Data))
	execSQL(t, db, `PRAGMA journal_mode=WAL;
		INSERT INTO node VALUES (7, '小林'), (8, 'Go');
		INSERT INTO node_alias VALUES (7, '林');
		INSERT INTO source_message VALUES (9, 'test');
		INSERT INTO edge VALUES (10, 7, 8, '使用', 123, 9);`)
	if err := store.migrate(t.Context(), filesV1); err != nil {
		t.Fatal(err)
	}
	files := backupFiles(t, dir)
	if len(files) != 1 {
		t.Fatalf("expected one backup, got %v", files)
	}
	backup := openTestDB(t, files[0])
	checkInt(t, backup, "PRAGMA user_version", 0)
	checkInt(t, db, "PRAGMA user_version", 1)
	for _, data := range []*sql.DB{backup, db} {
		checkInt(t, data, `SELECT edge.id FROM edge JOIN node_alias ON node_alias.node_id=edge.from_id
			JOIN source_message ON source_message.id=edge.source_message_id
			WHERE alias='林' AND message='test' AND to_id=8`, 10)
	}
}

func TestEdgeWeightMigration(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "gomory.db"))
	store := NewStore(db)
	if err := store.migrate(t.Context(), testMigrations(t)); err != nil {
		t.Fatal(err)
	}
	execSQL(t, db, `INSERT INTO node VALUES (1, 'A'), (2, 'B');
		INSERT INTO source_message VALUES (1, 'test');
		INSERT INTO edge VALUES (7, 1, 2, '使用', 123, 1);`)
	before := time.Now().Unix()
	if err := store.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	var weightTime int64
	if err := db.QueryRow("SELECT weight_updated_at FROM edge WHERE id = 7").Scan(&weightTime); err != nil {
		t.Fatal(err)
	}
	if weightTime < before || weightTime > time.Now().Unix() {
		t.Fatalf("existing weight must start decaying at migration time, got %d", weightTime)
	}
	checkInt(t, db, "SELECT update_at FROM edge WHERE id = 7", 123)
	checkInt(t, db, "SELECT COUNT(*) FROM node WHERE entity_type IS NULL", 2)
	execSQL(t, db, `INSERT INTO edge (id, from_id, to_id, relation, update_at, source_message_id)
		VALUES (8, 2, 1, '喜欢', 456, 1)`)
	checkInt(t, db, "SELECT count(*) FROM edge WHERE id IN (7, 8) AND weight = 0.5 AND typeof(weight) = 'real'", 2)

	const update = "UPDATE edge SET weight = ? WHERE id = 7"
	for _, weight := range []float64{0, 1, 0.123456789012345} {
		if _, err := db.Exec(update, weight); err != nil {
			t.Fatal(err)
		}
		var got float64
		if err := db.QueryRow("SELECT weight FROM edge WHERE id = 7").Scan(&got); err != nil || got != weight {
			t.Fatalf("weight = %v, want %v, err = %v", got, weight, err)
		}
	}
	for _, weight := range []any{nil, -0.01, 1.01} {
		if _, err := db.Exec(update, weight); err == nil {
			t.Fatalf("accepted invalid weight %v", weight)
		}
	}
}

func TestUpgradeAndFreshInstallMatch(t *testing.T) {
	dir := t.TempDir()
	upgraded := openTestDB(t, filepath.Join(dir, "gomory.db"))
	store := NewStore(upgraded)
	if err := store.migrate(t.Context(), testMigrations(t)); err != nil {
		t.Fatal(err)
	}
	execSQL(t, upgraded, "INSERT INTO node VALUES (7, 'before')")
	steps := testMigrations(t, "ALTER TABLE node ADD COLUMN extra TEXT DEFAULT 'added'", "UPDATE node SET entity='after'")
	if err := store.migrate(t.Context(), steps); err != nil {
		t.Fatal(err)
	}
	backups := backupFiles(t, dir)
	if len(backups) != 1 {
		t.Fatalf("expected one snapshot for the entire upgrade: %v", backups)
	}
	snapshot := openTestDB(t, backups[0])
	checkInt(t, snapshot, "PRAGMA user_version", 1)
	checkInt(t, snapshot, "SELECT id FROM node WHERE entity='before'", 7)
	checkInt(t, snapshot, "SELECT count(*) FROM pragma_table_info('node') WHERE name='extra'", 0)
	checkInt(t, upgraded, "SELECT id FROM node WHERE entity='after' AND extra='added'", 7)

	fresh := openTestDB(t, ":memory:")
	if err := NewStore(fresh).migrate(t.Context(), steps); err != nil {
		t.Fatal(err)
	}
	schema := func(db *sql.DB) string {
		t.Helper()
		var ddl string
		if err := db.QueryRow("SELECT group_concat(sql, char(10) ORDER BY name) FROM sqlite_schema").Scan(&ddl); err != nil {
			t.Fatal(err)
		}
		return ddl
	}
	if schema(fresh) != schema(upgraded) {
		t.Fatal("upgrade and fresh initialization produced different schemas")
	}
}
