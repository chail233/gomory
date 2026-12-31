package e2e

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/chail233/gomory/internal/storage/sqlite"

	_ "modernc.org/sqlite"
)

func TestExportCLI(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "gomory.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "../../cmd/gomory")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build gomory: %v\n%s", err, output)
	}
	data := filepath.Join(dir, "data #1")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(data, "gomory.db")
	run := func(target string) error {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, "--data-dir", data, "--export", target)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Log(string(out))
		}
		return err
	}
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if run("missing.html") == nil {
		t.Fatal("exported missing database")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("missing database was created")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.NewStore(db).Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := run("empty.html"); err != nil {
		t.Fatal(err)
	}
	empty := read(filepath.Join(dir, "empty.html"))
	if bytes.Contains(empty, []byte("{{asset ")) || bytes.Contains(empty, []byte("{{.}}")) {
		t.Fatal("unresolved HTML placeholder")
	}
	if !bytes.Contains(empty, []byte(`"nodes":[]`)) {
		t.Fatal("expected empty graph")
	}
	_, err = db.Exec(`
 INSERT INTO node (id, entity) VALUES(1,'小林'),(2,'Go{{.}}'),(3,'孤立</script><script>alert(1)</script>');
 INSERT INTO node_alias VALUES(1,'林');
 INSERT INTO source_message VALUES(1,'PRIVATE_MESSAGE');
 INSERT INTO edge(id,from_id,to_id,relation,weight,update_at,weight_updated_at,source_message_id)
 VALUES(9,1,2,'使用',0.75,101,102,1),(10,1,2,'喜欢',0.5,103,104,1);`)
	if err != nil {
		t.Fatal(err)
	}
	before := read(path)
	if err := run("graph.html"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); !os.IsNotExist(err) {
		t.Fatal("export created config")
	}
	page := read(filepath.Join(dir, "graph.html"))
	if bytes.Contains(page, []byte("PRIVATE_MESSAGE")) || bytes.Contains(page, []byte("</script><script>alert(1)")) {
		t.Fatal("unsafe snapshot")
	}
	_, tail, ok := bytes.Cut(page, []byte(`<script id="snapshot" type="application/json">`))
	raw, _, end := bytes.Cut(tail, []byte("</script>"))
	var graph struct {
		Nodes []struct {
			ID, Entity string
			Aliases    []string
		}
		Edges []struct {
			ID, From, To, Relation     string
			Weight                     float64
			UpdatedAt, WeightUpdatedAt int64
		}
	}
	if !ok || !end || json.Unmarshal(raw, &graph) != nil {
		t.Fatal("invalid graph payload")
	}
	if len(graph.Nodes) != 3 || graph.Nodes[2].Entity != "孤立</script><script>alert(1)</script>" || len(graph.Nodes[0].Aliases) != 1 || graph.Nodes[0].Aliases[0] != "林" || len(graph.Edges) != 2 {
		t.Fatalf("unexpected graph: %+v", graph)
	}
	if graph.Nodes[1].Entity != "Go{{.}}" {
		t.Fatal("placeholder in node text was replaced")
	}
	e := graph.Edges[0]
	if e.ID != "9" || e.From != "1" || e.To != "2" || e.Relation != "使用" || e.Weight != 0.75 || e.UpdatedAt != 101 || e.WeightUpdatedAt != 102 {
		t.Fatalf("bad edge: %+v", e)
	}
	if run(path) == nil || !bytes.Equal(before, read(path)) {
		t.Fatal("database unsafe")
	}
	if _, err := db.Exec("PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	if run("graph.html") == nil || !bytes.Equal(page, read(filepath.Join(dir, "graph.html"))) {
		t.Fatal("unsupported version overwrote export")
	}
}
