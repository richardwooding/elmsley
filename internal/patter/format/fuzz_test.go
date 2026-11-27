package format

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/parser"
)

// FuzzSource checks that any source that parses can be formatted (Source
// itself verifies the tree is unchanged) and that formatting is idempotent.
func FuzzSource(f *testing.F) {
	paths, _ := filepath.Glob("../../../examples/*.pat")
	for _, p := range append(paths, "../testdata/refund.pat") {
		if src, err := os.ReadFile(p); err == nil {
			f.Add(src)
		}
	}
	for _, s := range []string{
		"on a\nset x to - -y\nend a",
		"on a -- c\n-- d\nif x then -- e\n-- f\nelse -- g\nend if -- h\nend a -- i\n-- j",
		"on a\nset x to [1, -- c\n{a: 2,\nb: 3}]\nend a",
		"on a\nset q to query \"o\" where a is\nb and c\norder by d\nend a",
		"function f\nreturn \"\\u{0}\\u{7f}\\u{FFFD}\\u{200B}\"\nend f",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		if _, errs := parser.ParseFile(src); len(errs) > 0 {
			return
		}
		out, err := Source(src)
		if err != nil {
			t.Fatalf("Source failed on valid input %q: %v", src, err)
		}
		again, err := Source(out)
		if err != nil {
			t.Fatalf("Source failed on its own output %q: %v", out, err)
		}
		if string(again) != string(out) {
			t.Fatalf("not idempotent for %q:\nfirst:  %q\nsecond: %q", src, out, again)
		}
	})
}
