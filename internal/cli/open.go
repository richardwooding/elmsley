package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/richardwooding/elmsley/internal/data"
	"github.com/richardwooding/elmsley/internal/data/sqlite"
	"github.com/richardwooding/elmsley/internal/email"
	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/patter/interp"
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

// dataHelp describes --data for serve and mcp.
const dataHelp = "where records come from: seed (the stack's seed/ files, then kept in .elmsley/data.db in the stack), memory (the seed files, held in memory and lost on exit), live (the workspace's sources), or auto (live if the workspace file exists, otherwise seed)"

// openStack loads and checks a stack, reads the workspace if there is one,
// and connects its data as dataMode says (seed, memory, live or auto);
// resetData starts seed data afresh. Problems are written to report (stack
// and schema diagnostics) or stderr; on failure it returns nil and the exit
// code.
func openStack(ctx context.Context, cmd, dir, wsPath, dataMode, env string, resetData bool, report, stderr io.Writer) (*opened, int) {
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
		db, path, err := localData(dir, resetData)
		if err != nil {
			fmt.Fprintf(stderr, "elmsley %s: %v\n", cmd, err)
			return nil, exitError
		}
		o.store, o.sources, o.note, o.close = db, &localSources{db: db, stack: func() *stack.Stack { return s }}, "data in "+path, func() { db.Close() }
	case "memory":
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
		fmt.Fprintf(stderr, "elmsley %s: --data must be seed, memory, live or auto\n", cmd)
		return nil, exitUsage
	}
	return o, exitOK
}

// localSources answer scripts' `sql` against the stack's sqlite sources
// from its local data; postgres and rest sources need --data live. stack
// is the running stack, which edits replace (a source the editor or the AI
// adds must count at once).
type localSources struct {
	db    *sqlite.DB
	stack func() *stack.Stack
}

// attach gives rt the stack's data sources, following rt's current stack.
func (o *opened) attach(rt *runtime.Runtime) {
	rt.Sources = o.sources
	if l, ok := o.sources.(*localSources); ok {
		l.stack = rt.Stack
	}
}

func (l *localSources) SQL(ctx context.Context, source, query string, args []interp.Value) (*interp.List, error) {
	if src := l.stack().Sources[source]; src == nil || src.Kind != stack.SQLite {
		return nil, fmt.Errorf("sql: %q is not a sqlite source; postgres sources need --data live", source)
	}
	return l.db.SQL(ctx, query, args)
}

func (l *localSources) Request(context.Context, string, string, string, interp.Value) (interp.Value, error) {
	return nil, errors.New("request needs live data sources; run with --data live")
}

// localData opens the stack's local data, .elmsley/data.db in its
// directory: made from the seed files the first time, then kept. The folder
// tells git to ignore it, and it is never exported (only the files the
// stack format owns are). reset deletes it first, to start from the seed
// files again.
func localData(dir string, reset bool) (*sqlite.DB, string, error) {
	folder := filepath.Join(dir, ".elmsley")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return nil, "", err
	}
	ignore := filepath.Join(folder, ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, fs.ErrNotExist) {
		if err := os.WriteFile(ignore, []byte("# Elmsley's local data for this stack; not part of it.\n*\n"), 0o644); err != nil {
			return nil, "", err
		}
	}
	path := data.LocalPath(dir)
	if reset {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := os.Remove(path + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, "", err
			}
		}
	}
	db, err := sqlite.Open(path)
	if err != nil {
		return nil, "", err
	}
	return db, path, nil
}
