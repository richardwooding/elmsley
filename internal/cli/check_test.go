package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	write := func(name, src string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	clean := write("clean.pat", "on run\n  notify length([1])\nend run\n")
	unset := write("unset.pat", "on run\n  notify x\n  notify nope()\nend run\n")
	syntax := write("syntax.pat", "on run\n  set x = 1\nend run\n")
	brokenStack := t.TempDir()
	os.WriteFile(filepath.Join(brokenStack, "stack.yaml"), []byte("name: S\nstart: nowhere\n"), 0o644)

	tests := []struct {
		name string
		args []string
		code int
		out  string // exact stdout, with paths relative
	}{
		{"examples are clean", []string{"../../examples/refunds", "../../examples/hello.pat"}, exitOK, ""},
		{"lone script errors", []string{unset}, exitError,
			"unset.pat:2:10: error: x is not set\nunset.pat:3:10: error: unknown function \"nope\"\n"},
		{"lone script syntax error", []string{syntax}, exitError,
			"syntax.pat:2:9: error: unexpected '='; use `set x to …` to assign and `is` to compare\n"},
		{"stack load errors", []string{brokenStack}, exitError,
			"stack.yaml: error: start \"nowhere\" is not a card or background\n"},
		{"several paths", []string{clean, unset}, exitError,
			"unset.pat:2:10: error: x is not set\nunset.pat:3:10: error: unknown function \"nope\"\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, errOut := runCLI(t, ctx, "", append([]string{"check"}, tt.args...)...)
			out = strings.ReplaceAll(out, dir+string(filepath.Separator), "")
			out = strings.ReplaceAll(out, brokenStack+string(filepath.Separator), "")
			if code != tt.code || out != tt.out {
				t.Errorf("exit %d (want %d)\nstdout %q\nwant   %q\nstderr %q", code, tt.code, out, tt.out, errOut)
			}
		})
	}

	if code, _, _ := runCLI(t, ctx, "", "check"); code != exitUsage {
		t.Errorf("no args: exit %d", code)
	}
	if code, _, errOut := runCLI(t, ctx, "", "check", filepath.Join(dir, "missing")); code != exitError || !strings.Contains(errOut, "no such file") {
		t.Errorf("missing: exit %d, stderr %q", code, errOut)
	}
}

func TestCheckWarningsDoNotFail(t *testing.T) {
	stackDir := t.TempDir()
	files := map[string]string{
		"stack.yaml":                    "name: S\nsources:\n  db:\n    kind: postgres\n",
		"backgrounds/b/background.yaml": "name: B\nsource: db\ntable: t\nkey: id\nfields:\n  - name: id\n    type: number\n",
		"backgrounds/b/background.pat":  "on click\n  set the current record.id to 1\nend click\n",
	}
	for rel, src := range files {
		p := filepath.Join(stackDir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(src), 0o644)
	}
	code, out, _ := runCLI(t, context.Background(), "", "check", stackDir)
	if code != exitOK || !strings.Contains(out, "warning: the current record is changed but never saved") {
		t.Errorf("exit %d, stdout %q", code, out)
	}
}
