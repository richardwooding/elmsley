package cli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/richardwooding/elmsley/internal/patter/format"
)

func fmtCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fset := flag.NewFlagSet("fmt", flag.ContinueOnError)
	fset.SetOutput(stderr)
	list := fset.Bool("l", false, "list files whose formatting differs")
	write := fset.Bool("w", false, "write result to the file instead of stdout")
	fset.Usage = func() {
		fmt.Fprintln(stderr, "Usage: elmsley fmt [-l] [-w] [path ...]")
		fset.PrintDefaults()
	}
	if err := fset.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}

	if fset.NArg() == 0 {
		if *write {
			fmt.Fprintln(stderr, "elmsley fmt: cannot use -w with standard input")
			return exitUsage
		}
		src, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "elmsley fmt: %v\n", err)
			return exitError
		}
		return fmtOne("<stdin>", src, *list, false, stdout, stderr)
	}

	code := exitOK
	for _, root := range fset.Args() {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			// Directories are searched for .pat files; files named explicitly
			// are formatted whatever their extension.
			if d.IsDir() || path != root && filepath.Ext(path) != ".pat" {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if c := fmtOne(path, src, *list, *write, stdout, stderr); c != exitOK {
				code = c
			}
			return nil
		})
		if err != nil {
			fmt.Fprintf(stderr, "elmsley fmt: %v\n", err)
			code = exitError
		}
	}
	return code
}

// fmtOne formats one source. With neither list nor write, it prints the
// formatted source.
func fmtOne(name string, src []byte, list, write bool, stdout, stderr io.Writer) int {
	out, err := format.Source(src)
	if err != nil {
		var se *format.SyntaxError
		if errors.As(err, &se) {
			for _, e := range se.Errors {
				fmt.Fprintf(stderr, "%s:%s\n", name, e)
			}
		} else {
			fmt.Fprintf(stderr, "%s: %v\n", name, err)
		}
		return exitError
	}
	changed := !bytes.Equal(src, out)
	if list && changed {
		fmt.Fprintln(stdout, name)
	}
	if write {
		if changed {
			if err := os.WriteFile(name, out, 0o644); err != nil {
				fmt.Fprintf(stderr, "elmsley fmt: %v\n", err)
				return exitError
			}
		}
		return exitOK
	}
	if !list {
		stdout.Write(out)
	}
	return exitOK
}
