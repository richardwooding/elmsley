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
	"strings"
	"sync"
	"time"

	"github.com/richardwooding/elmsley/internal/ai"
	"github.com/richardwooding/elmsley/internal/bundle"
	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/mcp"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/render"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/server"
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
	playersDir := fset.String("players", "", "directory of player archives for the editor's Export as app (default $ELMSLEY_PLAYERS, else downloaded from the release)")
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

	o, code := openStack(ctx, "serve", dir, *wsPath, *dataMode, *env, stdout, stderr)
	if o == nil {
		return code
	}
	defer o.close()
	s, ws, store, sources, dataNote := o.stack, o.ws, o.store, o.sources, o.note

	rt, err := runtime.New(s, store)
	if err != nil {
		fmt.Fprintf(stderr, "elmsley serve: %v\n", err)
		return exitError
	}
	rt.Sources = sources
	var emailNote string
	rt.Mailer, emailNote = mailer(ws, stderr)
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
		if *editable {
			// The authoring agent looks at the cards it lays out, when Chrome
			// is installed here.
			look := render.New()
			defer look.Close()
			cfg.Renderer = look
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
	mcpNote := "MCP off"
	var agents http.Handler
	if ws != nil && ws.MCP != nil && len(ws.MCP.Tokens) > 0 {
		var tokens []mcp.Token
		var names []string
		for _, t := range ws.MCP.Tokens {
			u := interp.NewRecord().Set("name", interp.Text(t.Name)).Set("role", interp.Text(t.Role))
			if t.Email != "" {
				u.Set("email", interp.Text(t.Email))
			}
			tokens = append(tokens, mcp.Token{Name: t.Name, Secret: t.Token, User: u})
			names = append(names, t.Name)
		}
		agents, err = mcp.NewHTTPHandler(rt, mcp.Options{Version: Build.Version, Log: stderr}, tokens)
		if err != nil {
			fmt.Fprintf(stderr, "elmsley serve: %v\n", err)
			return exitError
		}
		mcpNote = "MCP at /mcp for " + strings.Join(names, ", ")
	}
	srv := server.New(rt, server.Options{
		Assets: web.Assets(),
		Editor: editor,
		Players: func() *bundle.Players {
			if editor == nil {
				return nil
			}
			return players(*playersDir)
		}(),
		AI:  model,
		MCP: agents,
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
	fmt.Fprintf(stdout, "Serving %s at http://%s (%s; %s; %s; %s)\n", s.Name, ln.Addr(), dataNote, aiNote, emailNote, mcpNote)

	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	select {
	case err := <-errc:
		fmt.Fprintf(stderr, "elmsley serve: %v\n", err)
		return exitError
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.CloseSessions()
		hs.Shutdown(shutdown)
		return exitOK
	}
}
