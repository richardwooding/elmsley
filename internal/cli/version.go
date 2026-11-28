package cli

import (
	"fmt"
	"io"
	"runtime/debug"
)

// BuildInfo describes the running binary. Release builds set it from
// GoReleaser's ldflags; otherwise it comes from the Go build information.
type BuildInfo struct {
	Version string
	Commit  string
	Date    string
}

// Build is set by main before Main runs.
var Build BuildInfo

// readBuildInfo is replaced in tests.
var readBuildInfo = debug.ReadBuildInfo

// String renders the build information, filling gaps from the Go toolchain's
// record: `go install …@v1.2.3` knows its version, a local build its commit.
func (b BuildInfo) String() string {
	if info, ok := readBuildInfo(); ok {
		if b.Version == "" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			b.Version = info.Main.Version
		}
		for _, s := range info.Settings {
			switch {
			case s.Key == "vcs.revision" && b.Commit == "":
				b.Commit = s.Value
			case s.Key == "vcs.time" && b.Date == "":
				b.Date = s.Value
			}
		}
	}
	if b.Version == "" {
		b.Version = "dev"
	}
	out := "elmsley " + b.Version
	if b.Commit != "" {
		if len(b.Commit) > 12 {
			b.Commit = b.Commit[:12]
		}
		out += " (" + b.Commit
		if b.Date != "" {
			out += ", " + b.Date
		}
		out += ")"
	}
	return out
}

func versionCmd(stdout io.Writer) int {
	fmt.Fprintln(stdout, Build)
	return exitOK
}
