package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExport(t *testing.T) {
	ctx := context.Background()
	players := t.TempDir()
	f, _ := os.Create(filepath.Join(players, "elmsley-player_windows-amd64.zip"))
	zw := zip.NewWriter(f)
	w, _ := zw.Create("elmsley-player.exe")
	w.Write([]byte("MZ"))
	zw.Close()
	f.Close()
	out := filepath.Join(t.TempDir(), "calc.zip")

	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{"writes the app", []string{"export", "--platform", "windows-amd64", "--players", players, "-o", out, "../../examples/calculator"}, 0,
			"wrote " + out + " (Windows (x64), 0.0 MB)\n", ""},
		{"unknown platform", []string{"export", "--platform", "amiga", "../../examples/calculator"}, 2,
			"", "elmsley export: unknown platform \"amiga\"; choose one of darwin-universal, windows-amd64, windows-arm64, linux-amd64, linux-arm64\n"},
		{"no player", []string{"export", "--platform", "linux-arm64", "--players", players, "../../examples/calculator"}, 1,
			"", "elmsley export: there is no Linux (Arm) player in " + players + "\n"},
		{"no stack", []string{"export", "--platform", "linux-arm64"}, 2, "", "Usage: elmsley export"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Main(ctx, tc.args, nil, &stdout, &stderr)
			if code != tc.code || stdout.String() != tc.stdout || !strings.HasPrefix(stderr.String(), tc.stderr) {
				t.Errorf("exit %d\nstdout %q\nstderr %q", code, stdout.String(), stderr.String())
			}
		})
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if len(zr.File) != 1 || zr.File[0].Name != "Calculator.exe" {
		t.Errorf("the zip holds %v", zr.File)
	}
}
