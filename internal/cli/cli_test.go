package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runCLI runs the command line with stdin and returns exit code, stdout, stderr.
func runCLI(t *testing.T, ctx context.Context, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Main(ctx, args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func writeScript(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.pat")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRun(t *testing.T) {
	script := writeScript(t, `
on run
  notify "hello"
end run

on greet who
  notify "hi " & who
end greet

function double n: number
  return n * 2
end double

function nothing
end nothing

on ask1
  set a to ask "Name?"
  notify "[" & a & "]"
  notify confirm("Sure?")
end ask1

on whoami
  notify the user.name is not empty
end whoami

on sendSelf
  send greet with "self"
end sendSelf
`)
	tests := []struct {
		name  string
		stdin string
		args  []string
		want  string
	}{
		{"default message is run", "", nil, "hello\n"},
		{"named handler with text arg", "", []string{"greet", "ada"}, "hi ada\n"},
		{"function prints result", "", []string{"double", "21"}, "42\n"},
		{"empty result prints nothing", "", []string{"nothing"}, ""},
		{"ask and confirm", "Ada\nYES\n", []string{"ask1"}, "Name? [Ada]\nSure? [y/N] true\n"},
		{"confirm defaults to no", "Ada\n\n", []string{"ask1"}, "Name? [Ada]\nSure? [y/N] false\n"},
		{"ask at end of input is cancel", "", []string{"ask1"}, "Name? \n[]\nSure? [y/N] \nfalse\n"},
		{"CRLF input", "Ada\r\ny\r\n", []string{"ask1"}, "Name? [Ada]\nSure? [y/N] true\n"},
		{"the user", "", []string{"whoami"}, "true\n"},
		{"untargeted send goes to the script", "", []string{"sendSelf"}, "hi self\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, errOut := runCLI(t, context.Background(), tt.stdin, append([]string{"run", script}, tt.args...)...)
			if code != exitOK || errOut != "" {
				t.Fatalf("exit %d, stderr %q", code, errOut)
			}
			if out != tt.want {
				t.Errorf("stdout = %q, want %q", out, tt.want)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	syntax := writeScript(t, "on run\n  set x = 1\nend run\n")
	runtime := writeScript(t, "on run\n  notify 1 / 0\nend run\n")
	loop := writeScript(t, "on run\n  repeat while true\n  end repeat\nend run\n")
	unsupported := writeScript(t, "on run\n  save {}\nend run\n")

	tests := []struct {
		name string
		args []string
		code int
		want string // substring of stderr
	}{
		{"no args", nil, exitUsage, "Usage:"},
		{"unknown command", []string{"frob"}, exitUsage, `unknown command "frob"`},
		{"run without file", []string{"run"}, exitUsage, "Usage: elmsley run"},
		{"bad flag", []string{"run", "--nope", syntax}, exitUsage, "flag provided but not defined"},
		{"missing file", []string{"run", "/does/not/exist.pat"}, exitError, "no such file"},
		{"syntax error", []string{"run", syntax}, exitError, syntax + ":2:9: unexpected '='"},
		{"runtime error", []string{"run", runtime}, exitError, runtime + ":2:10: division by zero"},
		{"no such handler", []string{"run", runtime, "nope"}, exitError, `has no handler or function named "nope"`},
		{"step limit", []string{"run", "--max-steps", "100", loop}, exitError, "elmsley: " + loop + ": script stopped after 100 steps"},
		{"unsupported host operation", []string{"run", unsupported}, exitError, ":2:3: not supported here"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, errOut := runCLI(t, context.Background(), "", tt.args...)
			if code != tt.code || !strings.Contains(errOut, tt.want) {
				t.Errorf("exit %d, stderr %q; want exit %d containing %q", code, errOut, tt.code, tt.want)
			}
		})
	}
}

func TestRunInterrupted(t *testing.T) {
	loop := writeScript(t, "on run\n  repeat while true\n  end repeat\nend run\n")
	// Cancelling the context is what Ctrl-C does via signal.NotifyContext.
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	code, _, errOut := runCLI(t, ctx, "", "run", "--max-steps", "2000000000", loop)
	if code != exitError || errOut != "elmsley: interrupted\n" {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
}

func TestHelp(t *testing.T) {
	code, out, _ := runCLI(t, context.Background(), "", "help")
	if code != exitOK || !strings.Contains(out, "elmsley run") {
		t.Errorf("exit %d, stdout %q", code, out)
	}
}

func TestExamples(t *testing.T) {
	tests := []struct {
		file, stdin string
		args        []string
		want        string
	}{
		{"hello.pat", "Ada\ny\n", nil, "What's your name? Hello, Ada!\nCount to five? [y/N] 1\n2\n3\n4\n5\n"},
		{"fizzbuzz.pat", "", []string{"fizzbuzz", "5"}, "1\n2\nFizz\n4\nBuzz\n"},
		{"invoices.pat", "", nil, "Total due: 437.58\nCould not average: no values\n"},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			path := filepath.Join("..", "..", "examples", tt.file)
			code, out, errOut := runCLI(t, context.Background(), tt.stdin, append([]string{"run", path}, tt.args...)...)
			if code != exitOK || out != tt.want {
				t.Errorf("exit %d\nstdout %q\nwant   %q\nstderr %q", code, out, tt.want, errOut)
			}
		})
	}
}
