package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/richardwooding/elmsley/internal/data"
	"github.com/richardwooding/elmsley/internal/email"
	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/patter/stdlib"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/stackcheck"
	"github.com/richardwooding/elmsley/internal/workspace"
)

// opened is a stack ready to run, with its workspace and data.
type opened struct {
	stack   *stack.Stack
	ws      *workspace.Workspace // nil without a workspace file
	store   runtime.Store
	sources runtime.Sources // nil on seed data
	note    string          // where records come from, for people
	close   func()
}

// mailer is how email.send delivers for serve and mcp: through SMTP when the
// workspace has an email section, otherwise to log (stderr; never stdout,
// which carries mcp's protocol). note says which, for the startup line.
func mailer(ws *workspace.Workspace, log io.Writer) (m stdlib.Mailer, note string) {
	if ws != nil && ws.Email != nil {
		c := ws.Email.SMTP
		smtp := &email.SMTP{From: ws.Email.From, Host: c.Host, Port: c.Port, Username: c.Username, Password: c.Password, TLS: c.TLS}
		return smtp, "email via " + smtp.Address()
	}
	return &email.Log{W: log}, "email logged, not sent"
}

// openStack loads and checks a stack, reads the workspace if there is one,
// and connects its data as dataMode says (seed, live or auto). Problems are
// written to report (stack and schema diagnostics) or stderr; on failure it
// returns nil and the exit code.
func openStack(ctx context.Context, cmd, dir, wsPath, dataMode, env string, report, stderr io.Writer) (*opened, int) {
	s, err := stack.Load(dir)
	if err != nil {
		var errs stack.Errors
		if errors.As(err, &errs) {
			for _, e := range errs {
				fmt.Fprintf(report, "%s: error: %s\n", e.File, e.Msg)
			}
		} else {
			fmt.Fprintf(stderr, "elmsley %s: %v\n", cmd, err)
		}
		return nil, exitError
	}
	failed := false
	for _, d := range stackcheck.Stack(s) {
		fmt.Fprintln(report, d)
		failed = failed || d.Severity == check.Error
	}
	if failed {
		fmt.Fprintf(stderr, "elmsley %s: fix the errors above first\n", cmd)
		return nil, exitError
	}

	// The workspace, if there is one, configures data sources, AI and email.
	o := &opened{stack: s, close: func() {}}
	if _, err := os.Stat(wsPath); err == nil || dataMode == "live" || env != "" {
		if o.ws, err = workspace.Load(wsPath, env, nil); err != nil {
			fmt.Fprintf(stderr, "elmsley %s: %v\n", cmd, err)
			return nil, exitError
		}
	}
	mode := dataMode
	if mode == "auto" {
		mode = "seed"
		if o.ws != nil {
			mode = "live"
		}
	}
	switch mode {
	case "seed":
		o.store, o.note = runtime.NewMemStore(s), "seed data in memory"
	case "live":
		connectCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		conns, err := data.Connect(connectCtx, s, o.ws)
		cancel()
		if err != nil {
			fmt.Fprintf(stderr, "elmsley %s: %v\n", cmd, err)
			return nil, exitError
		}
		schemaFailed, err := reportSchemas(ctx, s, conns, report)
		if err != nil {
			conns.Close()
			fmt.Fprintf(stderr, "elmsley %s: %v\n", cmd, err)
			return nil, exitError
		}
		if schemaFailed {
			conns.Close()
			fmt.Fprintf(stderr, "elmsley %s: the stack does not match its database; fix the errors above first\n", cmd)
			return nil, exitError
		}
		o.note = "live data from " + wsPath
		if o.ws.Env != "" {
			o.note += ", environment " + o.ws.Env
		}
		o.store, o.sources, o.close = conns, conns, func() { conns.Close() }
	default:
		fmt.Fprintf(stderr, "elmsley %s: --data must be seed, live or auto\n", cmd)
		return nil, exitUsage
	}
	return o, exitOK
}
