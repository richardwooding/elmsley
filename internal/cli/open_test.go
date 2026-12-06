package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/bundle"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Seed data is kept in .elmsley/data.db in the stack: changes survive a
// restart, --reset-data starts again from the seed files, git ignores it,
// and exports leave it out. --data memory writes nothing.
func TestLocalData(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../examples/refunds")); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(dir, "no-workspace.yaml")
	open := func(mode string, reset bool) *opened {
		t.Helper()
		o, code := openStack(ctx, "serve", dir, ws, mode, "", reset, io.Discard, io.Discard)
		if code != exitOK {
			t.Fatalf("openStack(%s) = %d", mode, code)
		}
		return o
	}
	status := func(o *opened) string {
		t.Helper()
		r, err := o.store.Get(ctx, o.stack.Background("refund-request"), interp.Number(1))
		if err != nil {
			t.Fatal(err)
		}
		return interp.FormatText(r.Get("status"))
	}

	o := open("auto", false)
	if !strings.HasSuffix(o.note, filepath.Join(".elmsley", "data.db")) {
		t.Errorf("note %q", o.note)
	}
	bg := o.stack.Background("refund-request")
	r, _ := o.store.Get(ctx, bg, interp.Number(1))
	r.Set("status", interp.Text("approved"))
	if _, err := o.store.Put(ctx, bg, r); err != nil {
		t.Fatal(err)
	}
	o.close()

	if o := open("seed", false); status(o) != "approved" {
		t.Error("the change should survive a restart")
	} else {
		o.close()
	}
	if o := open("seed", true); status(o) != "pending" {
		t.Error("--reset-data should start from the seed files")
	} else {
		o.close()
	}
	if ignore, err := os.ReadFile(filepath.Join(dir, ".elmsley", ".gitignore")); err != nil || !strings.Contains(string(ignore), "*") {
		t.Errorf(".gitignore: %q, %v", ignore, err)
	}

	// An export packs the stack, not its local data.
	data, err := bundle.Pack(dir)
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, ".elmsley") {
			t.Errorf("the export holds %s", f.Name)
		}
	}

	// In memory, nothing is written.
	fresh := t.TempDir()
	os.CopyFS(fresh, os.DirFS("../../examples/refunds"))
	if o, code := openStack(ctx, "serve", fresh, ws, "memory", "", false, io.Discard, io.Discard); code != exitOK {
		t.Fatal(code)
	} else {
		o.close()
	}
	if _, err := os.Stat(filepath.Join(fresh, ".elmsley")); err == nil {
		t.Error("--data memory should write nothing")
	}
}

// A sqlite source added while serving (by the editor or the AI) is usable
// by scripts' sql at once.
func TestLocalSourcesFollowEdits(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "cards", "home"), 0o755)
	os.WriteFile(filepath.Join(dir, "stack.yaml"), []byte("name: S\nstart: home\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "cards", "home", "card.yaml"), []byte("name: Home\nparts: []\n"), 0o644)
	o, code := openStack(ctx, "serve", dir, filepath.Join(dir, "none.yaml"), "seed", "", false, io.Discard, io.Discard)
	if code != exitOK {
		t.Fatal(code)
	}
	defer o.close()
	rt, err := runtime.New(o.stack, o.store)
	if err != nil {
		t.Fatal(err)
	}
	o.attach(rt)

	// The edit: a sqlite source appears.
	os.WriteFile(filepath.Join(dir, "stack.yaml"), []byte("name: S\nstart: home\nsources:\n  kitchen:\n    kind: sqlite\n"), 0o644)
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Reload(s); err != nil {
		t.Fatal(err)
	}
	rows, err := rt.Sources.SQL(ctx, "kitchen", "select 1 + $1 as n", []interp.Value{interp.Number(1)})
	if err != nil {
		t.Fatal(err)
	}
	if n := rows.Elems[0].(*interp.Record).Get("n"); n != interp.Number(2) {
		t.Errorf("n = %v", n)
	}
	if _, err := rt.Sources.SQL(ctx, "nowhere", "select 1", nil); err == nil {
		t.Error("an unknown source should fail")
	}
}
