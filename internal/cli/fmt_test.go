package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFmt(t *testing.T) {
	dir := t.TempDir()
	messy := filepath.Join(dir, "messy.pat")
	clean := filepath.Join(dir, "sub", "clean.pat")
	other := filepath.Join(dir, "notes.txt")
	bad := filepath.Join(t.TempDir(), "bad.pat")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Dir(clean), 0o755))
	must(os.WriteFile(messy, []byte("on a\nset x to 1+2\nend a\n"), 0o644))
	must(os.WriteFile(clean, []byte("on a\n  pass\nend a\n"), 0o644))
	must(os.WriteFile(other, []byte("not patter"), 0o644))
	must(os.WriteFile(bad, []byte("on a\n  set x = 1\nend a\n"), 0o644))
	ctx := context.Background()

	// stdin to stdout
	code, out, _ := runCLI(t, ctx, "on a\nnotify 1\nend a", "fmt")
	if code != exitOK || out != "on a\n  notify 1\nend a\n" {
		t.Errorf("stdin: exit %d, out %q", code, out)
	}

	// -l lists only files that would change, and skips non-.pat files in directories.
	code, out, _ = runCLI(t, ctx, "", "fmt", "-l", dir)
	if code != exitOK || out != messy+"\n" {
		t.Errorf("-l: exit %d, out %q", code, out)
	}

	// A named file prints its formatted source; the file is untouched.
	code, out, _ = runCLI(t, ctx, "", "fmt", messy)
	if code != exitOK || out != "on a\n  set x to 1 + 2\nend a\n" {
		t.Errorf("print: exit %d, out %q", code, out)
	}

	// -w rewrites in place.
	code, _, _ = runCLI(t, ctx, "", "fmt", "-w", dir)
	got, _ := os.ReadFile(messy)
	if code != exitOK || string(got) != "on a\n  set x to 1 + 2\nend a\n" {
		t.Errorf("-w: exit %d, file %q", code, got)
	}
	if code, out, _ = runCLI(t, ctx, "", "fmt", "-l", dir); out != "" {
		t.Errorf("after -w, -l still lists %q", out)
	}

	// Syntax errors are reported with the file name and fail the command.
	code, _, errOut := runCLI(t, ctx, "", "fmt", bad)
	if code != exitError || !strings.Contains(errOut, bad+":2:9: unexpected '='") {
		t.Errorf("syntax error: exit %d, stderr %q", code, errOut)
	}

	// Usage errors.
	if code, _, errOut = runCLI(t, ctx, "", "fmt", "-w"); code != exitUsage || !strings.Contains(errOut, "cannot use -w with standard input") {
		t.Errorf("-w stdin: exit %d, stderr %q", code, errOut)
	}
	if code, _, _ = runCLI(t, ctx, "", "fmt", "-x"); code != exitUsage {
		t.Errorf("bad flag: exit %d", code)
	}
	if code, _, errOut = runCLI(t, ctx, "", "fmt", filepath.Join(dir, "missing.pat")); code != exitError || !strings.Contains(errOut, "no such file") {
		t.Errorf("missing: exit %d, stderr %q", code, errOut)
	}
}
