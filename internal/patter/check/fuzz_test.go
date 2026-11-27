package check

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/parser"
)

// FuzzFile checks that the checker never panics on a script that parses,
// with a full environment or an empty one.
func FuzzFile(f *testing.F) {
	paths, _ := filepath.Glob("../../../examples/*.pat")
	paths = append(paths, "../testdata/refund.pat")
	for _, p := range paths {
		if src, err := os.ReadFile(p); err == nil {
			f.Add(src)
		}
	}
	f.Add([]byte(handler("  set r to the current record\n  repeat for each x in query \"refunds\" where status is r.status\n    set x.amount to 1\n  end repeat")))
	f.Fuzz(func(t *testing.T, src []byte) {
		file, errs := parser.ParseFile(src)
		if len(errs) > 0 {
			return
		}
		File(file, fullEnv())
		File(file, &Env{})
	})
}
