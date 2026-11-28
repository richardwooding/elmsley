package cli

import (
	"context"
	"runtime/debug"
	"testing"
)

func TestVersion(t *testing.T) {
	defer func(b BuildInfo, r func() (*debug.BuildInfo, bool)) { Build, readBuildInfo = b, r }(Build, readBuildInfo)
	noInfo := func() (*debug.BuildInfo, bool) { return nil, false }

	tests := []struct {
		name  string
		build BuildInfo
		info  func() (*debug.BuildInfo, bool)
		want  string
	}{
		{"release build", BuildInfo{Version: "1.2.3", Commit: "4a4fa48c0ffee1234567", Date: "2026-11-28T10:00:00Z"}, noInfo,
			"elmsley 1.2.3 (4a4fa48c0ffe, 2026-11-28T10:00:00Z)\n"},
		{"nothing known", BuildInfo{}, noInfo, "elmsley dev\n"},
		{"go install", BuildInfo{}, func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}, true
		}, "elmsley v1.2.3\n"},
		{"local build", BuildInfo{}, func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: []debug.BuildSetting{
				{Key: "vcs.revision", Value: "abcdef0123456789"}, {Key: "vcs.time", Value: "2026-11-28T09:00:00Z"},
			}}, true
		}, "elmsley dev (abcdef012345, 2026-11-28T09:00:00Z)\n"},
		{"ldflags win over build info", BuildInfo{Version: "1.0.0", Commit: "aaa"}, func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{Main: debug.Module{Version: "v9.9.9"}, Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "bbb"}}}, true
		}, "elmsley 1.0.0 (aaa)\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			Build, readBuildInfo = tt.build, tt.info
			for _, arg := range []string{"version", "--version"} {
				code, out, _ := runCLI(t, context.Background(), "", arg)
				if code != exitOK || out != tt.want {
					t.Errorf("%s: exit %d, out %q, want %q", arg, code, out, tt.want)
				}
			}
		})
	}
}
