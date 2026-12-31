// Package export renders a self-contained snapshot of the stored graph.
package export

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/chail233/gomory/internal/storage/sqlite"
)

//go:embed graph.html graph.js motion.js graph.css echarts
var assets embed.FS

func HTML(ctx context.Context, dataDir, output string) error {
	if !strings.EqualFold(filepath.Ext(output), ".html") {
		return fmt.Errorf("output must have an .html extension")
	}
	snapshot, err := sqlite.ReadSnapshot(ctx, dataDir)
	if err != nil {
		return err
	}
	// Publish only a complete file, without following an existing output symlink.
	f, err := os.CreateTemp(filepath.Dir(output), ".gomory-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = render(f, snapshot)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(f.Name(), output)
}

func render(w io.Writer, snapshot *sqlite.Snapshot) error {
	// encoding/json escapes '<' so stored text cannot terminate the script element.
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	page, err := assets.ReadFile("graph.html")
	if err != nil {
		return err
	}
	// Replace only markers in the original page, never in snapshot or asset content.
	pairs := []string{"{{.}}", string(data)}
	for _, name := range []string{
		"graph.css", "echarts/NOTICE", "echarts/LICENSE", "echarts/licenses/LICENSE-d3",
		"echarts/echarts.min.js", "motion.js", "graph.js",
	} {
		content, err := assets.ReadFile(name)
		if err != nil {
			return err
		}
		pairs = append(pairs, `{{asset "`+name+`"}}`, string(content))
	}
	_, err = strings.NewReplacer(pairs...).WriteString(w, string(page))
	return err
}
