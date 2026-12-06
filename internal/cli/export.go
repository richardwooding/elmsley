package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/richardwooding/elmsley/internal/bundle"
)

// players is where export and the editor find player apps; tests replace it.
var players = func(dir string) *bundle.Players {
	cache, _ := os.UserCacheDir()
	if cache != "" {
		cache = filepath.Join(cache, "elmsley", "players")
	}
	if dir == "" {
		dir = os.Getenv("ELMSLEY_PLAYERS")
	}
	return &bundle.Players{Dir: dir, Version: Build.Version, CacheDir: cache}
}

func exportCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fset := flag.NewFlagSet("export", flag.ContinueOnError)
	fset.SetOutput(stderr)
	platform := fset.String("platform", bundle.Current(), "platform to export for: "+strings.Join(bundle.Platforms, ", "))
	out := fset.String("o", "", "file to write (default: a name for the stack and platform, in the current directory)")
	dir := fset.String("players", "", "directory of player archives (elmsley-player_<platform>.zip); default $ELMSLEY_PLAYERS, else downloaded from the release")
	fset.Usage = func() {
		fmt.Fprintln(stderr, "Usage: elmsley export [flags] stack-dir")
		fmt.Fprintln(stderr, "Makes a desktop app of the stack, with its seed data, for one platform.")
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
	if !bundle.ValidPlatform(*platform) {
		fmt.Fprintf(stderr, "elmsley export: unknown platform %q; choose one of %s\n", *platform, strings.Join(bundle.Platforms, ", "))
		return exitUsage
	}
	name, data, err := bundle.Build(ctx, fset.Arg(0), *platform, players(*dir))
	if err != nil {
		fmt.Fprintf(stderr, "elmsley export: %v\n", err)
		return exitError
	}
	if *out == "" {
		*out = name
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		fmt.Fprintf(stderr, "elmsley export: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "wrote %s (%s, %.1f MB)\n", *out, bundle.PlatformNames[*platform], float64(len(data))/(1<<20))
	return exitOK
}
