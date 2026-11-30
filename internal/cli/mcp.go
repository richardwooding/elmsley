package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/richardwooding/elmsley/internal/mcp"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
)

// mcpCmd serves a stack to one MCP client over stdin and stdout. Everything
// meant for people goes to stderr, since stdout carries the protocol.
func mcpCmd(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fset := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fset.SetOutput(stderr)
	dataMode := fset.String("data", "auto", "where records come from: seed (the stack's seed/ files, in memory), live (the workspace's sources), or auto (live if the workspace file exists)")
	wsPath := fset.String("workspace", "elmsley.yaml", "workspace file with the data sources' connection details")
	env := fset.String("env", os.Getenv("ELMSLEY_ENV"), "workspace environment to use, e.g. staging (default $ELMSLEY_ENV, else the top-level sources)")
	role := fset.String("role", "user", "role of `the user`, as scripts see the agent (until sign-in exists)")
	name := fset.String("name", "", "name of `the user` (default: your login name)")
	email := fset.String("email", "", "email of `the user`, if scripts need one")
	fset.Usage = func() {
		fmt.Fprintln(stderr, "Usage: elmsley mcp [flags] stack-dir")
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

	o, code := openStack(ctx, "mcp", fset.Arg(0), *wsPath, *dataMode, *env, stderr, stderr)
	if o == nil {
		return code
	}
	defer o.close()
	rt, err := runtime.New(o.stack, o.store)
	if err != nil {
		fmt.Fprintf(stderr, "elmsley mcp: %v\n", err)
		return exitError
	}
	rt.Sources = o.sources
	var emailNote string
	rt.Mailer, emailNote = mailer(o.ws, stderr)
	if *name == "" {
		*name = "agent"
		if u, err := user.Current(); err == nil {
			*name = u.Username
		}
	}
	who := interp.NewRecord().Set("name", interp.Text(*name)).Set("role", interp.Text(*role))
	if *email != "" {
		who.Set("email", interp.Text(*email))
	}
	srv, err := mcp.NewServer(rt, mcp.Options{Version: Build.Version, Log: stderr, User: who})
	if err != nil {
		fmt.Fprintf(stderr, "elmsley mcp: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stderr, "elmsley mcp: serving %s over stdio (%s; %s; agent acts as %s, role %s)\n", o.stack.Name, o.note, emailNote, *name, *role)
	t := &sdk.IOTransport{Reader: io.NopCloser(stdin), Writer: nopWriteCloser{stdout}}
	if err := srv.Run(ctx, t); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, io.EOF) {
		fmt.Fprintf(stderr, "elmsley mcp: %v\n", err)
		return exitError
	}
	return exitOK
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
