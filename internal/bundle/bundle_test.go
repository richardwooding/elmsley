package bundle

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/stack"
)

func zipOf(t *testing.T, files map[string]string, modes map[string]os.FileMode) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		h := &zip.FileHeader{Name: n, Method: zip.Deflate}
		if m, ok := modes[n]; ok {
			h.SetMode(m)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, files[n])
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func names(t *testing.T, data []byte) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range zr.File {
		out = append(out, f.Name)
	}
	sort.Strings(out)
	return out
}

// Pack takes the files the format owns, and never elmsley.yaml.
func TestPack(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"stack.yaml":              "name: Test\nstart: home\n",
		"cards/home/card.yaml":    "name: Home\n",
		"cards/home/card.pat":     "on openCard\nend openCard\n",
		"seed/thing.yaml":         "[]\n",
		"assets/logo.png":         "png",
		"assets/notes.txt":        "not served",
		"elmsley.yaml":            "secret: ${TOKEN}\n",
		"schema.sql":              "create table x();\n",
		"elmsley.example.yaml":    "x: y\n",
		"fake-payments/server.go": "package main\n",
	} {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := Pack(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(names(t, data), " ")
	if want := "assets/logo.png cards/home/card.pat cards/home/card.yaml seed/thing.yaml stack.yaml"; got != want {
		t.Errorf("packed %s\nwant %s", got, want)
	}
}

// A real example packs, extracts and loads again.
func TestPackExtractLoads(t *testing.T) {
	data, err := Pack("../../examples/loan-desk")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := Extract(data, dir); err != nil {
		t.Fatal(err)
	}
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "Loan Desk" {
		t.Errorf("loaded %q", s.Name)
	}
	if Hash(data) != Hash(append([]byte(nil), data...)) || len(Hash(data)) != 12 {
		t.Errorf("hash %q", Hash(data))
	}
}

// Extract refuses names that would escape its directory.
func TestExtractRefusesEscapes(t *testing.T) {
	for _, name := range []string{"../evil.yaml", "/abs.yaml", "cards/../../x"} {
		data := zipOf(t, map[string]string{name: "x"}, nil)
		if err := Extract(data, t.TempDir()); err == nil {
			t.Errorf("%s: extracted", name)
		}
	}
}

// Find reads back what Append joined, and nothing from a bare player.
func TestAppendFind(t *testing.T) {
	dir := t.TempDir()
	exe := []byte("\x7fELF pretend executable")
	stackZip := zipOf(t, map[string]string{"stack.yaml": "name: X\n"}, nil)
	bare := filepath.Join(dir, "bare")
	os.WriteFile(bare, exe, 0o755)
	if got, err := Find(bare); err != nil || got != nil {
		t.Errorf("bare player: %v, %v", got, err)
	}
	joined := filepath.Join(dir, "joined")
	os.WriteFile(joined, Append(exe, stackZip), 0o755)
	if got, err := Find(joined); err != nil || !bytes.Equal(got, stackZip) {
		t.Errorf("joined player: %d bytes, %v", len(got), err)
	}
	// In a macOS bundle the stack is a resource beside the executable.
	macos := filepath.Join(dir, "X.app", "Contents", "MacOS")
	os.MkdirAll(macos, 0o755)
	os.MkdirAll(filepath.Join(dir, "X.app", "Contents", "Resources"), 0o755)
	os.WriteFile(filepath.Join(macos, "elmsley-player"), exe, 0o755)
	os.WriteFile(filepath.Join(dir, "X.app", "Contents", "Resources", "stack.zip"), stackZip, 0o644)
	if got, err := Find(filepath.Join(macos, "elmsley-player")); err != nil || !bytes.Equal(got, stackZip) {
		t.Errorf("app bundle: %d bytes, %v", len(got), err)
	}
}

const plist = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
	<key>CFBundleName</key>
	<string>Elmsley Player</string>
	<key>CFBundleDisplayName</key>
	<string>Elmsley Player</string>
	<key>CFBundleIdentifier</key>
	<string>dev.elmsley.player</string>
	<key>CFBundleExecutable</key>
	<string>elmsley-player</string>
</dict></plist>
`

func TestExport(t *testing.T) {
	stackZip := zipOf(t, map[string]string{"stack.yaml": "name: X\n"}, nil)

	t.Run("macOS", func(t *testing.T) {
		player := zipOf(t, map[string]string{
			"Elmsley Player.app/Contents/Info.plist":           plist,
			"Elmsley Player.app/Contents/MacOS/elmsley-player": "binary",
			"Elmsley Player.app/Contents/Resources/icon.icns":  "icon",
			"Elmsley Player.app/Contents/Resources/stack.zip":  "old stack",
		}, map[string]os.FileMode{"Elmsley Player.app/Contents/MacOS/elmsley-player": 0o755})
		name, data, err := Export("Ballast & Bounty", stackZip, "darwin-universal", player)
		if err != nil {
			t.Fatal(err)
		}
		if name != "Ballast & Bounty-macOS.zip" {
			t.Errorf("name %q", name)
		}
		zr, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		files := map[string]*zip.File{}
		for _, f := range zr.File {
			files[f.Name] = f
		}
		read := func(n string) string {
			f := files[n]
			if f == nil {
				t.Fatalf("no %s in %v", n, names(t, data))
			}
			rc, _ := f.Open()
			defer rc.Close()
			b, _ := io.ReadAll(rc)
			return string(b)
		}
		if got := read("Ballast & Bounty.app/Contents/Resources/stack.zip"); got != string(stackZip) {
			t.Error("the stack is not the new one")
		}
		p := read("Ballast & Bounty.app/Contents/Info.plist")
		for _, want := range []string{"<string>Ballast &amp; Bounty</string>", "<string>dev.elmsley.app.ballast-bounty</string>", "<string>elmsley-player</string>"} {
			if !strings.Contains(p, want) {
				t.Errorf("Info.plist lacks %s:\n%s", want, p)
			}
		}
		if m := files["Ballast & Bounty.app/Contents/MacOS/elmsley-player"].Mode(); m.Perm() != 0o755 {
			t.Errorf("executable mode %v", m)
		}
		if len(files) != 4 {
			t.Errorf("files %v", names(t, data))
		}
	})

	t.Run("Windows", func(t *testing.T) {
		player := zipOf(t, map[string]string{"elmsley-player.exe": "MZ exe"}, nil)
		name, data, err := Export("Loan Desk", stackZip, "windows-arm64", player)
		if err != nil {
			t.Fatal(err)
		}
		if name != "Loan Desk-Windows-arm64.zip" || strings.Join(names(t, data), " ") != "Loan Desk.exe" {
			t.Errorf("%s holds %v", name, names(t, data))
		}
	})

	t.Run("Linux", func(t *testing.T) {
		player := zipOf(t, map[string]string{"elmsley-player": "ELF"}, nil)
		name, data, err := Export("Loan Desk", stackZip, "linux-amd64", player)
		if err != nil {
			t.Fatal(err)
		}
		if name != "loan-desk-linux-amd64.tar.gz" {
			t.Errorf("name %q", name)
		}
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		tr := tar.NewReader(gz)
		h, err := tr.Next()
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		if h.Name != "loan-desk" || h.Mode != 0o755 || !bytes.Equal(body, Append([]byte("ELF"), stackZip)) {
			t.Errorf("%s mode %o, %d bytes", h.Name, h.Mode, len(body))
		}
	})

	t.Run("errors", func(t *testing.T) {
		if _, _, err := Export("X", stackZip, "plan9-386", nil); err == nil || err.Error() != `there is no player for "plan9-386"` {
			t.Errorf("unknown platform: %v", err)
		}
		if _, _, err := Export("X", stackZip, "linux-amd64", zipOf(t, map[string]string{"other": ""}, nil)); err == nil || err.Error() != "the player has no elmsley-player" {
			t.Errorf("wrong archive: %v", err)
		}
	})
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{"Ballast & Bounty": "ballast-bounty", "Loan Desk": "loan-desk", "  ": "stack", "Café 2": "caf-2"} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlayers(t *testing.T) {
	ctx := context.Background()
	player := zipOf(t, map[string]string{"elmsley-player": "ELF"}, nil)
	sum := sha256.Sum256(player)
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		switch r.URL.Path {
		case "/api/releases/latest":
			io.WriteString(w, `{"tag_name":"v0.11.0"}`)
		case "/repo/releases/download/v0.11.0/elmsley-player_0.11.0_checksums.txt":
			io.WriteString(w, hex.EncodeToString(sum[:])+"  elmsley-player_0.11.0_linux-amd64.zip\n"+strings.Repeat("0", 64)+"  elmsley-player_0.11.0_linux-arm64.zip\n")
		case "/repo/releases/download/v0.11.0/elmsley-player_0.11.0_linux-amd64.zip", "/repo/releases/download/v0.11.0/elmsley-player_0.11.0_linux-arm64.zip":
			w.Write(player)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p := &Players{Version: "dev", CacheDir: t.TempDir(), BaseURL: srv.URL + "/repo", APIURL: srv.URL + "/api"}
	got, err := p.Get(ctx, "linux-amd64")
	if err != nil || !bytes.Equal(got, player) {
		t.Fatalf("download: %d bytes, %v", len(got), err)
	}
	before := requests
	p.Version = "0.11.0"
	if got, err := p.Get(ctx, "linux-amd64"); err != nil || !bytes.Equal(got, player) || requests != before {
		t.Errorf("the second fetch should come from the cache (%d requests)", requests-before)
	}
	if _, err := p.Get(ctx, "linux-arm64"); err == nil || err.Error() != "the downloaded Linux (Arm) player does not match its checksum" {
		t.Errorf("bad checksum: %v", err)
	}
	if _, err := p.Get(ctx, "windows-amd64"); err == nil || err.Error() != "release 0.11.0 has no Windows (x64) player" {
		t.Errorf("missing player: %v", err)
	}

	// A local directory wins, with or without a version in the name.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "elmsley-player_darwin-universal.zip"), []byte("mac"), 0o644)
	os.WriteFile(filepath.Join(dir, "elmsley-player_0.1.0_windows-amd64.zip"), []byte("win"), 0o644)
	local := &Players{Dir: dir}
	if got, err := local.Get(ctx, "darwin-universal"); err != nil || string(got) != "mac" {
		t.Errorf("local mac: %q, %v", got, err)
	}
	if got, err := local.Get(ctx, "windows-amd64"); err != nil || string(got) != "win" {
		t.Errorf("local windows: %q, %v", got, err)
	}
	if _, err := local.Get(ctx, "linux-amd64"); err == nil || !strings.HasPrefix(err.Error(), "there is no Linux (x64) player in ") {
		t.Errorf("local missing: %v", err)
	}
}
