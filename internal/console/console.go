// Package console is a Patter host for the terminal, used by `elmsley run`.
//
// `notify` prints a line, `ask` and `confirm` prompt and read a line, and
// `send` without a target goes to the script being run. Everything that needs
// a stack — parts, cards, records, data sources, AI — is unsupported.
package console

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/user"
	"strings"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// Host implements interp.Host on a reader and writer.
type Host struct {
	interp.BaseHost
	in     *bufio.Reader
	out    io.Writer
	script *interp.Script
}

// New returns a host that reads answers from in, writes to out, and routes
// untargeted `send` to script.
func New(in io.Reader, out io.Writer, script *interp.Script) *Host {
	return &Host{in: bufio.NewReader(in), out: out, script: script}
}

func (h *Host) Notify(_ context.Context, msg string) error {
	_, err := fmt.Fprintln(h.out, msg)
	return err
}

// Ask prints the prompt and reads one line. End of input counts as cancel.
func (h *Host) Ask(_ context.Context, prompt string) (string, bool, error) {
	fmt.Fprint(h.out, prompt+" ")
	line, err := h.in.ReadString('\n')
	if err == io.EOF && line == "" {
		fmt.Fprintln(h.out)
		return "", false, nil
	}
	if err != nil && err != io.EOF {
		return "", false, err
	}
	return strings.TrimRight(line, "\r\n"), true, nil
}

// Confirm asks a yes/no question; only "y" or "yes" (any case) is yes.
func (h *Host) Confirm(ctx context.Context, prompt string) (bool, error) {
	answer, ok, err := h.Ask(ctx, prompt+" [y/N]")
	if err != nil || !ok {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// BuiltIn supports `the user`, as a record with the OS user's name.
func (h *Host) BuiltIn(_ context.Context, name ast.BuiltInName) (interp.Value, error) {
	if name != ast.User {
		return nil, interp.ErrUnsupported
	}
	r := interp.NewRecord()
	if u, err := user.Current(); err == nil {
		r.Set("name", interp.Text(u.Username))
	}
	return r, nil
}

// Chain sends untargeted messages to the script being run.
func (h *Host) Chain(_ context.Context, target interp.Object) ([]*interp.Script, error) {
	if target != nil {
		return nil, interp.ErrUnsupported
	}
	return []*interp.Script{h.script}, nil
}
