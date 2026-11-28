package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/user"
	"sync"
	"time"

	"github.com/richardwooding/elmsley/internal/ai"
	"github.com/richardwooding/elmsley/internal/data"
	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/email"
	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/server"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/stackcheck"
	"github.com/richardwooding/elmsley/internal/workspace"
	"github.com/richardwooding/elmsley/web"
)

// listen is replaced in tests.
var listen = net.Listen

func serveCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fset := flag.NewFlagSet("serve", flag.ContinueOnError)
	fset.SetOutput(stderr)
	addr := fset.String("addr", "localhost:8080", "address to listen on")
	role := fset.String("role", "admin", "role of `the user` (until sign-in exists)")
	dataMode := fset.String("data", "auto", "where records come from: seed (the stack's seed/ files, in memory), live (the workspace's sources), or auto (live if the workspace file exists)")
	wsPath := fset.String("workspace", "elmsley.yaml", "workspace file with the data sources' connection details")
	env := fset.String("env", os.Getenv("ELMSLEY_ENV"), "workspace environment to use, e.g. staging (default $ELMSLEY_ENV, else the top-level sources)")
	editable := fset.Bool("edit", true, "let browsers edit the stack (one at a time); edits are saved to stack-dir")
	useAI := fset.Bool("ai", true, "offer the AI features (authoring, script help, ask ai); they call the Claude API")
	fset.Usage = func() {
		fmt.Fprintln(stderr, "Usage: elmsley serve [flags] stack-dir")
		fset.PrintDefaults()
	}
	if err := fset.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fset.NArg() != 1 {
		fset.Usage()
		return exitUsage
	}
	dir := fset.Arg(0)

	s, err := stack.Load(dir)
	if err != nil {
		var errs stack.Errors
		if errors.As(err, &errs) {
			for _, e := range errs {
				fmt.Fprintf(stdout, "%s: error: %s\n", e.File, e.Msg)
			}
		} else {
			fmt.Fprintf(stderr, "elmsley serve: %v\n", err)
		}
		return exitError
	}
	failed := false
	for _, d := range stackcheck.Stack(s) {
		fmt.Fprintln(stdout, d)
		failed = failed || d.Severity == check.Error
	}
	if failed {
		fmt.Fprintln(stderr, "elmsley serve: fix the errors above first")
		return exitError
	}

	// The workspace, if there is one, configures data sources and AI.
	var ws *workspace.Workspace
	if _, err := os.Stat(*wsPath); err == nil || *dataMode == "live" || *env != "" {
		if ws, err = workspace.Load(*wsPath, *env, nil); err != nil {
			fmt.Fprintf(stderr, "elmsley serve: %v\n", err)
			return exitError
		}
	}
	mode := *dataMode
	if mode == "auto" {
		mode = "seed"
		if ws != nil {
			mode = "live"
		}
	}
	var store runtime.Store
	var sources runtime.Sources
	var dataNote string
	switch mode {
	case "seed":
		store, dataNote = runtime.NewMemStore(s), "seed data in memory"
	case "live":
		connectCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		conns, err := data.Connect(connectCtx, s, ws)
		cancel()
		if err != nil {
			fmt.Fprintf(stderr, "elmsley serve: %v\n", err)
			return exitError
		}
		defer conns.Close()
		failed, err := reportSchemas(ctx, s, conns, stdout)
		if err != nil {
			fmt.Fprintf(stderr, "elmsley serve: %v\n", err)
			return exitError
		}
		if failed {
			fmt.Fprintln(stderr, "elmsley serve: the stack does not match its database; fix the errors above first")
			return exitError
		}
		dataNote = "live data from " + *wsPath
		if ws.Env != "" {
			dataNote += ", environment " + ws.Env
		}
		store, sources = conns, conns
	default:
		fmt.Fprintf(stderr, "elmsley serve: --data must be seed, live or auto\n")
		return exitUsage
	}

	rt, err := runtime.New(s, store)
	if err != nil {
		fmt.Fprintf(stderr, "elmsley serve: %v\n", err)
		return exitError
	}
	rt.Sources = sources
	emailNote := "email logged, not sent"
	if ws != nil && ws.Email != nil {
		c := ws.Email.SMTP
		mailer := &email.SMTP{From: ws.Email.From, Host: c.Host, Port: c.Port, Username: c.Username, Password: c.Password, TLS: c.TLS}
		rt.Mailer, emailNote = mailer, "email via "+mailer.Address()
	} else {
		rt.Mailer = &email.Log{W: stderr}
	}
	var model *ai.Client
	if *useAI {
		// Log what each AI feature call used, and roughly what it cost.
		var logMu sync.Mutex
		cfg := ai.Config{OnUsage: func(feature string, u ai.Usage) {
			logMu.Lock()
			defer logMu.Unlock()
			fmt.Fprintf(stderr, "ai: %s: %s\n", feature, u)
		}}
		if ws != nil && ws.AI != nil {
			cfg.Model, cfg.APIKey = ws.AI.Model, ws.AI.APIKey
		}
		model = ai.New(cfg)
		rt.AI = model
	}
	name := "user"
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	var editor *edit.Editor
	if *editable {
		editor = edit.NewEditor(dir, rt)
	}
	srv := server.New(rt, server.Options{
		Assets: web.Assets(),
		Editor: editor,
		AI:     model,
		User: func(*http.Request) *interp.Record {
			return interp.NewRecord().Set("name", interp.Text(name)).Set("role", interp.Text(*role))
		},
	})

	ln, err := listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(stderr, "elmsley serve: %v\n", err)
		return exitError
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	aiNote := "AI off"
	if model != nil {
		aiNote = "AI: " + model.Model()
	}
	fmt.Fprintf(stdout, "Serving %s at http://%s (%s; %s; %s)\n", s.Name, ln.Addr(), dataNote, aiNote, emailNote)

	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	select {
	case err := <-errc:
		fmt.Fprintf(stderr, "elmsley serve: %v\n", err)
		return exitError
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		hs.Shutdown(shutdown)
		return exitOK
	}
}
