package data

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/workspace"
)

// A sqlite source needs nothing in the workspace: it opens the stack's
// .elmsley/data.db, or the path the workspace gives. Scripts' sql reaches it.
func TestConnectSQLite(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	files := map[string]string{
		"stack.yaml":                       "name: Books\nsources:\n  library:\n    kind: sqlite\n",
		"backgrounds/book/background.yaml": "name: Book\nsource: library\ntable: books\nkey: id\nfields:\n  - name: id\n    type: number\n  - name: title\n    type: text\n",
		"seed/book.yaml":                   "- id: 1\n  title: Dune\n",
	}
	for name, body := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "elmsley.yaml")
	os.WriteFile(empty, []byte("sources: {}\n"), 0o644)
	ws, err := workspace.Load(empty, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	conns, err := Connect(ctx, s, ws)
	if err != nil {
		t.Fatal(err)
	}
	l, err := conns.List(ctx, s.Background("book"), nil)
	if err != nil || len(l.Elems) != 1 {
		t.Fatalf("books = %v, %v", l, err)
	}
	if _, err := os.Stat(LocalPath(dir)); err != nil {
		t.Errorf("the default file: %v", err)
	}
	rows, err := conns.SQL(ctx, "library", "select title from books where id = $1", []interp.Value{interp.Number(1)})
	if err != nil || len(rows.Elems) != 1 || rows.Elems[0].(*interp.Record).Get("title") != interp.Text("Dune") {
		t.Errorf("sql = %v, %v", rows, err)
	}
	if problems, err := conns.CheckSchemas(ctx, s); err != nil || len(problems) != 0 {
		t.Errorf("schema check: %v, %v", problems, err)
	}
	conns.Close()

	// A path in the workspace, relative to it.
	named := filepath.Join(dir, "elmsley-named.yaml")
	os.WriteFile(named, []byte("sources:\n  library:\n    path: data/library.db\n"), 0o644)
	ws, err = workspace.Load(named, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	conns, err = Connect(ctx, s, ws)
	if err != nil {
		t.Fatal(err)
	}
	defer conns.Close()
	if _, err := conns.List(ctx, s.Background("book"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "library.db")); err != nil {
		t.Errorf("the named file: %v", err)
	}
}
