package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/stackcheck"
)

func checkCmd(args []string, stdout, stderr io.Writer) int {
	fset := flag.NewFlagSet("check", flag.ContinueOnError)
	fset.SetOutput(stderr)
	fset.Usage = func() {
		fmt.Fprintln(stderr, "Usage: elmsley check path ...")
		fmt.Fprintln(stderr, "Each path is a stack directory or a single .pat file.")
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
			failed = checkStack(path, stdout, stderr) || failed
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
func checkStack(dir string, stdout, stderr io.Writer) bool {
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
	return failed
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
	for _, d := range check.File(f, &check.Env{Globals: interp.CoreBuiltins()}) {
		fmt.Fprintf(stdout, "%s:%s\n", path, d)
		failed = failed || d.Severity == check.Error
	}
	return failed
}
