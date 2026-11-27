package lexer

import (
	"os"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/token"
)

// FuzzLexer checks invariants that must hold for any input:
// lexing terminates, ends in EOF, positions advance monotonically, every
// non-synthetic token's Lit is exactly its source span, and NLs never repeat.
func FuzzLexer(f *testing.F) {
	if src, err := os.ReadFile("../testdata/refund.pat"); err == nil {
		f.Add(src)
	}
	for _, s := range []string{
		"", "pass", "set x to [\n1,\n2]", `"\u{1F600}\q`, "1__0.5_", "a\r\nb\rc",
		"x\n  and y", "-- c\n--", "\xEF\xBB\xBF\xff", "= ! @ é", "((((\n", "))))\n",
	} {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, src []byte) {
		l := New(src)
		limit := 2*len(src) + 4 // every token consumes input, except NL/EOF
		var prev token.Token
		for i := 0; ; i++ {
			if i > limit {
				t.Fatalf("no EOF after %d tokens", i)
			}
			tok := l.Next()

			if tok.End.Offset < tok.Pos.Offset {
				t.Fatalf("token %v ends before it starts", tok)
			}
			if i > 0 && tok.Pos.Offset < prev.Pos.Offset {
				t.Fatalf("token %v starts before previous token %v", tok, prev)
			}
			if tok.Kind == token.NL && prev.Kind == token.NL && i > 0 {
				t.Fatalf("two NLs in a row at %s", tok.Pos)
			}
			if tok.Kind != token.NL && tok.Kind != token.EOF {
				if got := string(src[tok.Pos.Offset:tok.End.Offset]); got != tok.Lit {
					t.Fatalf("token %v: Lit %q != source span %q", tok, tok.Lit, got)
				}
			}
			if tok.Kind == token.EOF {
				if i > 0 && prev.Kind != token.NL {
					t.Fatalf("EOF not preceded by NL (prev %v)", prev)
				}
				return
			}
			prev = tok
		}
	})
}
