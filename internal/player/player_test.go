package player

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/bundle"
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
	os.WriteFile(filepath.Join(app.DataDir, "records.json"), []byte("{}"), 0o644)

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
	if len(got) != 3 || !strings.HasPrefix(got[2], "stack-") || got[0] != "email.log" || got[1] != "records.json" {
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
