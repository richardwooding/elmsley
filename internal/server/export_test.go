package server

import (
	"archive/zip"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/richardwooding/elmsley/internal/bundle"
)

// testPlayers is a directory with a stand-in Linux player.
func testPlayers(t *testing.T) *bundle.Players {
	t.Helper()
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "elmsley-player_linux-amd64.zip"))
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("elmsley-player")
	w.Write([]byte("ELF"))
	zw.Close()
	f.Close()
	return &bundle.Players{Dir: dir}
}

// Exporting needs the edit lock; the download works once.
func TestExportApp(t *testing.T) {
	ts, _ := startEditableServer(t)
	ada := dialAs(t, ts, "Ada")

	ada.send(map[string]any{"type": "exportApp", "platform": "linux-amd64"})
	if m := ada.until("error"); m[len(m)-1].Message != "start editing first" {
		t.Errorf("without the lock: %q", m[len(m)-1].Message)
	}

	ada.send(map[string]any{"type": "editStart"})
	if m := ada.until("editor"); len(m[len(m)-1].Editor.Export) != len(bundle.Platforms) || m[len(m)-1].Editor.Export[0].Name != "macOS" {
		t.Errorf("editor state lists %+v", m[len(m)-1].Editor.Export)
	}
	ada.until("edited")
	ada.send(map[string]any{"type": "exportApp", "platform": "plan9-386"})
	if m := ada.until("error"); m[len(m)-1].Message != `there is no player for "plan9-386"` {
		t.Errorf("unknown platform: %q", m[len(m)-1].Message)
	}

	ada.send(map[string]any{"type": "exportApp", "platform": "linux-amd64"})
	msgs := ada.until("download")
	d := msgs[len(msgs)-1]
	if d.Name != "refunds-linux-amd64.tar.gz" {
		t.Errorf("download name %q", d.Name)
	}
	resp, err := http.Get(ts.URL + d.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(body) == 0 || resp.Header.Get("Content-Disposition") != `attachment; filename=refunds-linux-amd64.tar.gz` {
		t.Errorf("download: %d, %d bytes, %q", resp.StatusCode, len(body), resp.Header.Get("Content-Disposition"))
	}
	again, err := http.Get(ts.URL + d.URL)
	if err != nil {
		t.Fatal(err)
	}
	again.Body.Close()
	if again.StatusCode != http.StatusNotFound {
		t.Errorf("a second fetch got %d, want 404", again.StatusCode)
	}
}
