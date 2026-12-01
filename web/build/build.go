// Package build compiles the web client with esbuild's Go API, so building
// it needs only Go. Run it with `go generate ./web`.
package build

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// Build compiles src/main.ts and src/app.css into outDir, and copies
// src/index.html and the logo files. Output is deterministic.
func Build(srcDir, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	common := api.BuildOptions{
		Bundle:            true,
		Write:             false,
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		Target:            api.ES2022,
		Charset:           api.CharsetUTF8,
		LegalComments:     api.LegalCommentsNone,
		LogLevel:          api.LogLevelSilent,
	}
	js := common
	js.EntryPoints = []string{filepath.Join(srcDir, "main.ts")}
	js.Outfile = filepath.Join(outDir, "app.js")
	js.Format = api.FormatIIFE
	css := common
	css.EntryPoints = []string{filepath.Join(srcDir, "app.css")}
	css.Outfile = filepath.Join(outDir, "app.css")

	for _, opts := range []api.BuildOptions{js, css} {
		result := api.Build(opts)
		if len(result.Errors) > 0 {
			var msgs []string
			for _, m := range api.FormatMessages(result.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage}) {
				msgs = append(msgs, strings.TrimSpace(m))
			}
			return fmt.Errorf("esbuild:\n%s", strings.Join(msgs, "\n"))
		}
		for _, f := range result.OutputFiles {
			if err := os.WriteFile(f.Path, f.Contents, 0o644); err != nil {
				return err
			}
		}
	}

	for _, name := range copied {
		data, err := os.ReadFile(filepath.Join(srcDir, name))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(outDir, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// copied are the files src/ holds that dist/ serves as they are.
var copied = []string{"index.html", "logo.svg", "favicon-32.png", "apple-touch-icon.png"}
