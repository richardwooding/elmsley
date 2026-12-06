// Package cli implements the elmsley command line.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/richardwooding/elmsley/internal/console"
	"github.com/richardwooding/elmsley/internal/email"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/patter/stdlib"
)

// Exit codes.
const (
	exitOK    = 0
	exitError = 1 // syntax or runtime error
	exitUsage = 2
)

const usage = `Elmsley — a HyperCard-inspired builder for internal tools.

Usage:
  elmsley run [flags] file.pat [name [args...]]
  elmsley fmt [-l] [-w] [path ...]
  elmsley check [--live] path ...
  elmsley serve [flags] stack-dir
  elmsley mcp [flags] stack-dir
  elmsley export [flags] stack-dir
  elmsley version
  elmsley help

Commands:
  run    Run a Patter script in the terminal. Sends the message <name>
         (default "run") to the script; if the script has no handler by that
         name but has a function, calls it and prints the result.
         Arguments that look like numbers are passed as numbers, others as text.
  fmt    Format Patter source in the canonical style. With no paths, formats
         stdin to stdout. Directories are searched for .pat files.
         -l lists files whose formatting differs; -w rewrites them in place.
  check  Check stacks and scripts for errors without running them: unknown
         variables, functions, parts, backgrounds and record fields, and more.
         Each path is a stack directory or a single .pat file. --live also
         compares stacks with their databases, using elmsley.yaml.
  serve  Serve a stack to browsers at http://localhost:8080. Records come
         from the data sources in elmsley.yaml if it exists, otherwise from
         the stack's seed/ files, held in memory (see --data).
  mcp    Serve a stack to one AI agent over MCP on stdin and stdout, as its
         stack.yaml's mcp section allows: tools to describe the stack and to
         list and read records. Data comes as for serve.
  export Make a desktop app (macOS, Windows or Linux) of a stack: a player
         with the stack inside, starting from its seed data and keeping
         changes on the computer it runs on. See docs/native-apps.md.
`

// Main runs the command line and returns the process exit code.
func Main(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "run":
		return run(ctx, args[1:], stdin, stdout, stderr)
	case "fmt":
		return fmtCmd(args[1:], stdin, stdout, stderr)
	case "check":
		return checkCmd(ctx, args[1:], stdout, stderr)
	case "serve":
		return serveCmd(ctx, args[1:], stdout, stderr)
	case "mcp":
		return mcpCmd(ctx, args[1:], stdin, stdout, stderr)
	case "export":
		return exportCmd(ctx, args[1:], stdout, stderr)
	case "version", "-version", "--version":
		return versionCmd(stdout)
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	fmt.Fprintf(stderr, "elmsley: unknown command %q\n\n%s", args[0], usage)
	return exitUsage
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	maxSteps := fs.Int("max-steps", 0, "stop after this many statements and loop iterations (default 1,000,000)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: elmsley run [flags] file.pat [name [args...]]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return exitUsage
	}

	path := fs.Arg(0)
	name := "run"
	if fs.NArg() > 1 {
		name = fs.Arg(1)
	}
	var callArgs []interp.Value
	for _, a := range fs.Args()[min(2, fs.NArg()):] {
		callArgs = append(callArgs, parseArg(a))
	}

	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "elmsley: %v\n", err)
		return exitError
	}
	file, errs := parser.ParseFile(src)
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintf(stderr, "%s:%s\n", path, e)
		}
		return exitError
	}

	script := interp.NewScript(path, file)
	ip := interp.New(interp.Options{
		Host:     console.New(stdin, stdout, script),
		MaxSteps: *maxSteps,
		Modules:  stdlib.Modules(&email.Log{W: stdout}, nil),
	})
	chain := []*interp.Script{script}

	switch {
	case script.HasHandler(name):
		_, err = ip.Dispatch(ctx, chain, nil, name, callArgs...)
	case script.HasFunction(name):
		var v interp.Value
		v, err = ip.Call(ctx, chain, name, callArgs...)
		if err == nil {
			if _, isEmpty := v.(interp.Empty); !isEmpty {
				fmt.Fprintln(stdout, interp.FormatText(v))
			}
		}
	default:
		fmt.Fprintf(stderr, "elmsley: %s has no handler or function named %q\n", path, name)
		return exitError
	}

	if err != nil {
		var pe *interp.Error
		switch {
		case errors.Is(err, context.Canceled):
			fmt.Fprintln(stderr, "elmsley: interrupted")
		case errors.As(err, &pe):
			fmt.Fprintln(stderr, err) // already "path:line:col: message"
		default:
			fmt.Fprintf(stderr, "elmsley: %s: %v\n", path, err)
		}
		return exitError
	}
	return exitOK
}

// parseArg turns a command-line argument into a number if it looks like one,
// otherwise text.
func parseArg(s string) interp.Value {
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return interp.Number(f)
	}
	return interp.Text(s)
}
