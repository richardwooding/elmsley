package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/user"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/server"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/stackcheck"
	"github.com/richardwooding/elmsley/web"
)

// listen is replaced in tests.
var listen = net.Listen

func serveCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fset := flag.NewFlagSet("serve", flag.ContinueOnError)
	fset.SetOutput(stderr)
	addr := fset.String("addr", "localhost:8080", "address to listen on")
	role := fset.String("role", "admin", "role of `the user` (until sign-in exists)")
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

	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		fmt.Fprintf(stderr, "elmsley serve: %v\n", err)
		return exitError
	}
	name := "user"
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	srv := server.New(rt, server.Options{
		Assets: web.Assets(),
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
	fmt.Fprintf(stdout, "Serving %s at http://%s (in-memory data from seed/)\n", s.Name, ln.Addr())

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
