package web

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/web/build"
)

// TestDistUpToDate rebuilds the client and compares it with the committed dist/.
func TestDistUpToDate(t *testing.T) {
	out := t.TempDir()
	if err := build.Build("src", out); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"index.html", "app.js", "app.css"} {
		want, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := fs.ReadFile(Assets(), name)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("dist/%s is out of date; run `go generate ./web`", name)
		}
	}
}

// The dark tokens appear twice in app.css, once for a dark system and once
// for a chosen dark theme; they must stay the same.
func TestDarkTokensMatch(t *testing.T) {
	css, err := os.ReadFile("src/app.css")
	if err != nil {
		t.Fatal(err)
	}
	block := func(after string) string {
		t.Helper()
		_, rest, ok := strings.Cut(string(css), after)
		if !ok {
			t.Fatalf("no %q in app.css", after)
		}
		body, _, _ := strings.Cut(rest, "}")
		var lines []string
		for _, l := range strings.Split(body, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				lines = append(lines, l)
			}
		}
		return strings.Join(lines, "\n")
	}
	system, chosen := block(`:root:not([data-theme="light"]) {`), block(`:root[data-theme="dark"] {`)
	if system != chosen || !strings.Contains(system, "--bg:") {
		t.Errorf("the two dark blocks differ:\n%s\n---\n%s", system, chosen)
	}
}
