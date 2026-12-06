package player

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/bundle"
	"github.com/richardwooding/elmsley/internal/data/sqlite"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// A player with a stack joined to it serves the stack on 127.0.0.1, unpacked
// into its app data; a newer version replaces the old copy but keeps the
// records file.
func TestStart(t *testing.T) {
	data, err := bundle.Pack("../../examples/calculator")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "calc")
	os.WriteFile(exe, bundle.Append([]byte("pretend player"), data), 0o755)
	root := filepath.Join(dir, "Elmsley Apps")

	app, err := Start(exe, root)
	if err != nil {
		t.Fatal(err)
	}
	if app.Name != "Calculator" || !strings.HasPrefix(app.URL, "http://127.0.0.1:") || app.DataDir != filepath.Join(root, "calculator") {
		t.Errorf("app %+v", app)
	}
	resp, err := http.Get(app.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "<script") {
		t.Errorf("GET / = %d %.80s", resp.StatusCode, body)
	}
	if resp.Header.Get("Content-Security-Policy") == "" {
		t.Error("the page should carry the usual security headers")
	}
	app.Close()

	// A newer version of the stack.
	os.WriteFile(exe, bundle.Append([]byte("pretend player"), changed(t)), 0o755)
	app2, err := Start(exe, root)
	if err != nil {
		t.Fatal(err)
	}
	defer app2.Close()
	entries, _ := os.ReadDir(app2.DataDir)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	// The records (with SQLite's journal files while open), the email log, and
	// one copy of the stack: the newer one.
	stacks := 0
	for _, name := range got {
		if strings.HasPrefix(name, "stack-") {
			stacks++
		}
	}
	if !slices.Contains(got, "data.db") || !slices.Contains(got, "email.log") || stacks != 1 {
		t.Errorf("app data holds %v", got)
	}
	left, _ := os.ReadDir(root)
	if len(left) != 1 {
		t.Errorf("the unpacking folder should be gone: %v", left)
	}

	// A bare player says so.
	bare := filepath.Join(dir, "bare")
	os.WriteFile(bare, []byte("pretend player"), 0o755)
	if _, err := Start(bare, root); !errors.Is(err, ErrNoStack) {
		t.Errorf("bare player: %v", err)
	}
}

// changed is a stack zip whose stack.yaml differs, so its hash does.
func changed(t *testing.T) []byte {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../examples/calculator")); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "stack.yaml")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, append(b, []byte("# v2\n")...), 0o644)
	out, err := bundle.Pack(dir)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// An app's records outlive restarts, and records an earlier version kept in
// records.json are brought over once.
func TestRecords(t *testing.T) {
	data, err := bundle.Pack("../../examples/refunds")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "refunds")
	os.WriteFile(exe, bundle.Append([]byte("pretend player"), data), 0o755)
	root := filepath.Join(dir, "Elmsley Apps")
	home := filepath.Join(root, "refunds")
	os.MkdirAll(home, 0o755)
	// An earlier version's records: only refund 1, approved.
	os.WriteFile(filepath.Join(home, "records.json"), []byte(`{"refund-request":[{"id":1,"status":"approved","amount":120,"customerEmail":"ada@example.com"}]}`), 0o644)

	app, err := Start(exe, root)
	if err != nil {
		t.Fatal(err)
	}
	app.Close()
	if _, err := os.Stat(filepath.Join(home, "records.json.imported")); err != nil {
		t.Errorf("records.json should be set aside: %v", err)
	}
	s, _ := stack.Load("../../examples/refunds")
	bg := s.Background("refund-request")
	db, err := sqlite.Open(filepath.Join(home, "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := db.List(context.Background(), bg, nil)
	if len(rows.Elems) != 1 || interp.FormatText(rows.Elems[0].(*interp.Record).Get("status")) != "approved" {
		t.Errorf("after the import: %s", interp.FormatText(rows))
	}
	r := rows.Elems[0].(*interp.Record).Set("status", interp.Text("paid"))
	db.Put(context.Background(), bg, r)
	db.Close()

	// Started again, it keeps them (and imports nothing more).
	app, err = Start(exe, root)
	if err != nil {
		t.Fatal(err)
	}
	app.Close()
	db, _ = sqlite.Open(filepath.Join(home, "data.db"))
	defer db.Close()
	got, _ := db.Get(context.Background(), bg, interp.Number(1))
	if got == nil || interp.FormatText(got.Get("status")) != "paid" {
		t.Errorf("after a restart: %v", got)
	}
}
