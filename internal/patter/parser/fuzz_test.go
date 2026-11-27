package parser

import (
	"os"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/ast"
)

// FuzzParseFile checks that parsing never panics or hangs, always returns a
// tree, and that every definition's span lies within the source.
func FuzzParseFile(f *testing.F) {
	if src, err := os.ReadFile("../testdata/refund.pat"); err == nil {
		f.Add(src)
	}
	for _, s := range []string{
		"", "on a\nend a", "on a\n  if x then\n", "on a\n  set x to [\n", "end end end",
		"on a\n  else\n  catch\n  end repeat\nend a", "function f x: {a: list of one of [1]}\nend f",
		"on a\n  set x to query \"q\"\n  where\n  order by\n  limit\nend a",
		"on a\n  set x to ask ai \"q\" with r as {}\nend a", "on a\n  f(a: 1, 2,)(\nend a",
		"on a\n  set x to the current\nend a", "on on on\nfunction\n",
	} {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, src []byte) {
		file, _ := ParseFile(src)
		if file == nil {
			t.Fatal("nil file")
		}
		for _, d := range file.Defs {
			if d.Pos().Offset < 0 || d.End().Offset > len(src) || d.End().Offset < d.Pos().Offset {
				t.Fatalf("definition span %s-%s out of range (len %d)", d.Pos(), d.End(), len(src))
			}
			_ = ast.SExpr(d) // must not panic on partial trees
		}
	})
}
