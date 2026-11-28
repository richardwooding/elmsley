package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/richardwooding/elmsley/internal/data"
	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/patter/stdlib"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/stackcheck"
	"github.com/richardwooding/elmsley/internal/workspace"
)

func checkCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fset := flag.NewFlagSet("check", flag.ContinueOnError)
	fset.SetOutput(stderr)
	live := fset.Bool("live", false, "also compare stacks with their live databases (connects using the workspace)")
	wsPath := fset.String("workspace", "elmsley.yaml", "workspace file, for --live")
	env := fset.String("env", os.Getenv("ELMSLEY_ENV"), "workspace environment, for --live (default $ELMSLEY_ENV)")
	fset.Usage = func() {
		fmt.Fprintln(stderr, "Usage: elmsley check [flags] path ...")
		fmt.Fprintln(stderr, "Each path is a stack directory or a single .pat file.")
		fset.PrintDefaults()
	}
	if err := fset.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fset.NArg() == 0 {
		fset.Usage()
		return exitUsage
	}

	failed := false
	for _, path := range fset.Args() {
		info, err := os.Stat(path)
		if err != nil {
			fmt.Fprintf(stderr, "elmsley check: %v\n", err)
			failed = true
			continue
		}
		if info.IsDir() {
			failed = checkStack(ctx, path, *live, *wsPath, *env, stdout, stderr) || failed
		} else {
			failed = checkScript(path, stdout, stderr) || failed
		}
	}
	if failed {
		return exitError
	}
	return exitOK
}

// checkStack checks a stack directory and reports whether it has errors.
// With live, it also compares the stack with its databases.
func checkStack(ctx context.Context, dir string, live bool, wsPath, env string, stdout, stderr io.Writer) bool {
	s, err := stack.Load(dir)
	if err != nil {
		var errs stack.Errors
		if errors.As(err, &errs) {
			for _, e := range errs {
				fmt.Fprintf(stdout, "%s: error: %s\n", e.File, e.Msg)
			}
		} else {
			fmt.Fprintf(stderr, "elmsley check: %v\n", err)
		}
		return true
	}
	failed := false
	for _, d := range stackcheck.Stack(s) {
		fmt.Fprintln(stdout, d)
		failed = failed || d.Severity == check.Error
	}
	if !live {
		return failed
	}
	ws, err := workspace.Load(wsPath, env, nil)
	if err != nil {
		fmt.Fprintf(stderr, "elmsley check: %v\n", err)
		return true
	}
	connectCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	conns, err := data.Connect(connectCtx, s, ws)
	cancel()
	if err != nil {
		fmt.Fprintf(stderr, "elmsley check: %v\n", err)
		return true
	}
	defer conns.Close()
	schemaFailed, err := reportSchemas(ctx, s, conns, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "elmsley check: %v\n", err)
		return true
	}
	return failed || schemaFailed
}

// checkScript checks a lone .pat file, which knows nothing of parts or
// backgrounds, and reports whether it has errors.
func checkScript(path string, stdout, stderr io.Writer) bool {
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "elmsley check: %v\n", err)
		return true
	}
	f, errs := parser.ParseFile(src)
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintf(stdout, "%s:%s: error: %s\n", path, e.Pos, e.Msg)
		}
		return true
	}
	failed := false
	for _, d := range check.File(f, &check.Env{Globals: interp.CoreBuiltins(), Modules: stdlib.Names()}) {
		fmt.Fprintf(stdout, "%s:%s\n", path, d)
		failed = failed || d.Severity == check.Error
	}
	return failed
}
