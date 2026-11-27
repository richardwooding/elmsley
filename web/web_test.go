package web

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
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
