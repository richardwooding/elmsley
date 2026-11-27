package lexer

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/token"
)

// render prints tokens compactly: keywords and operators by spelling,
// identifiers by name, numbers by literal, strings by quoted value, NL as ⏎.
// The trailing EOF is omitted.
func render(toks []token.Token) string {
	var parts []string
	for _, t := range toks {
		switch t.Kind {
		case token.EOF:
			continue
		case token.NL:
			parts = append(parts, "⏎")
		case token.IDENT, token.NUMBER:
			parts = append(parts, t.Lit)
		case token.STRING:
			parts = append(parts, strconv.Quote(t.Val))
		case token.ILLEGAL:
			parts = append(parts, "ILLEGAL")
		default:
			parts = append(parts, t.Kind.String())
		}
	}
	return strings.Join(parts, " ")
}

func TestTokens(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{"empty", "", ""},
		{"blank lines only", "\n\n  \n", ""},
		{"comment only", "-- hello\n", ""},
		{"final NL supplied", "pass", "pass ⏎"},
		{"leading NLs dropped", "\n\n\npass\n", "pass ⏎"},
		{"blank and comment lines collapse", "pass\n\n-- note\n\n  pass\n", "pass ⏎ pass ⏎"},
		{"trailing comment", "pass -- why\n", "pass ⏎"},

		{"handler", "on click\n  notify \"hi\"\nend click\n",
			`on click ⏎ notify "hi" ⏎ end click ⏎`},
		{"set", "set x to 1 + 2", "set x to 1 + 2 ⏎"},
		{"operators", "a < b <= c > d >= e & f * g / h - i mod j",
			"a < b <= c > d >= e & f * g / h - i mod j ⏎"},
		{"punctuation", "f(a: [1, 2], b: {k: x.y})",
			"f ( a : [ 1 , 2 ] , b : { k : x . y } ) ⏎"},
		{"double negation via parens", "set x to -(-y)", "set x to - ( - y ) ⏎"},
		{"double minus is a comment", "set x to y --z", "set x to y ⏎"},

		{"case-sensitive keywords", "If Set THE", "If Set THE ⏎"},
		{"contextual keywords are idents", "set order to record", "set order to record ⏎"},
		{"keyword after dot is still a keyword", "email.send(to: x)",
			"email . send ( to : x ) ⏎"},

		{"integer", "42", "42 ⏎"},
		{"decimal", "3.25", "3.25 ⏎"},
		{"separators", "1_000_000", "1_000_000 ⏎"},
		{"number then selector", "1.x", "1 . x ⏎"},

		{"string escapes", `"a\"b\\c\nd\te\rf"`, `"a\"b\\c\nd\te\rf" ⏎`},
		{"unicode escape", `"\u{1F600}\u{e9}"`, `"😀é" ⏎`},
		{"utf8 in string", `"naïve 日本"`, `"naïve 日本" ⏎`},
		{"comment marker in string", `"a -- b"`, `"a -- b" ⏎`},

		// §2.3 rule 1: inside brackets.
		{"newlines inside brackets", "set xs to [\n  1,\n  2\n]\npass",
			"set xs to [ 1 , 2 ] ⏎ pass ⏎"},
		{"nested brackets", "f(\n[\n{\na: 1\n}\n]\n)\npass",
			"f ( [ { a : 1 } ] ) ⏎ pass ⏎"},
		{"unbalanced closer does not go negative", ")\npass", ") ⏎ pass ⏎"},

		// §2.3 rule 2: trailing continuation tokens.
		{"trailing to", "set x to\n  1", "set x to 1 ⏎"},
		{"trailing and", "if a and\n  b then", "if a and b then ⏎"},
		{"trailing is", "x is\n y", "x is y ⏎"},
		{"trailing dot", "a.\nb", "a . b ⏎"},
		{"trailing comma", "f(a,\nb)", "f ( a , b ) ⏎"},
		{"trailing with", "send go2 with\n a", "send go2 with a ⏎"},
		{"trailing of", "list of\n text", "list of text ⏎"},
		{"trailing op across comment line", "set x to 1 +\n-- note\n  2", "set x to 1 + 2 ⏎"},

		// §2.3 rule 3: leading continuation tokens.
		{"leading and", "x is 1\n  and y is 2", "x is 1 and y is 2 ⏎"},
		{"leading with", "request post \"/r\" from \"p\"\n  with {a: 1}",
			`request post "/r" from "p" with { a : 1 } ⏎`},
		{"leading as", "ask ai \"q\" with r\n  as one of [\"a\"]",
			`ask ai "q" with r as one of [ "a" ] ⏎`},
		{"leading minus", "set x to 1\n  - 2", "set x to 1 - 2 ⏎"},
		{"leading continuation across blank line", "set x to 1\n\n  & y", "set x to 1 & y ⏎"},

		// Not continuations.
		{"then ends a line", "if x then\n  pass\nend if", "if x then ⏎ pass ⏎ end if ⏎"},
		{"query clauses are the parser's job", "query \"o\"\n  order by x",
			`query "o" ⏎ order by x ⏎`},
		{"not is trailing only", "x\nnot y", "x ⏎ not y ⏎"},

		{"CRLF", "pass\r\npass\r\n", "pass ⏎ pass ⏎"},
		{"lone CR", "pass\rpass", "pass ⏎ pass ⏎"},
		{"BOM", "\xEF\xBB\xBFpass", "pass ⏎"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			toks, errs := Tokenize([]byte(tt.src))
			if len(errs) > 0 {
				t.Fatalf("unexpected errors: %v", errs)
			}
			if got := render(toks); got != tt.want {
				t.Errorf("\nsrc:  %q\ngot:  %s\nwant: %s", tt.src, got, tt.want)
			}
		})
	}
}

func TestKinds(t *testing.T) {
	toks, _ := Tokenize([]byte("on order the record ai text"))
	want := []token.Kind{token.ON, token.IDENT, token.THE, token.IDENT, token.AI, token.IDENT, token.NL, token.EOF}
	if len(toks) != len(want) {
		t.Fatalf("got %d tokens, want %d: %v", len(toks), len(want), toks)
	}
	for i, k := range want {
		if toks[i].Kind != k {
			t.Errorf("token %d: got %s, want %s", i, toks[i].Kind, k)
		}
	}
}

func TestNumberVal(t *testing.T) {
	toks, _ := Tokenize([]byte("1_000.000_1"))
	if got := toks[0].Val; got != "1000.0001" {
		t.Errorf("Val = %q, want %q", got, "1000.0001")
	}
	if got := toks[0].Lit; got != "1_000.000_1" {
		t.Errorf("Lit = %q, want %q", got, "1_000.000_1")
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		want    string // render output
		errPos  string // position of the first error
		errText string // substring of the first error message
	}{
		{"equals", "set x = 1", "set x ILLEGAL 1 ⏎", "1:7", "use `set x to …`"},
		{"bang equals", "x != 1", "x ILLEGAL 1 ⏎", "1:3", "use `is not`"},
		{"unknown char", "x @ y", "x ILLEGAL y ⏎", "1:3", "invalid character U+0040"},
		{"non-ascii ident", "café", "caf ILLEGAL ⏎", "1:4", "U+00E9"},
		{"invalid utf8", "x \xff", "x ILLEGAL ⏎", "1:3", "invalid UTF-8"},
		{"double underscore", "1__0", "ILLEGAL ⏎", "1:2", "'_' must separate"},
		{"trailing underscore", "1_ ", "ILLEGAL ⏎", "1:2", "'_' must separate"},
		{"letters in number", "12abc", "ILLEGAL ⏎", "1:3", "invalid character in number"},
		{"unterminated string at EOL", "x \"abc\npass", `x "abc" ⏎ pass ⏎`, "1:3", "unterminated string"},
		{"unterminated string at EOF", `"abc`, `"abc" ⏎`, "1:1", "unterminated string"},
		{"backslash at EOL", "\"abc\\\npass", `"abc" ⏎ pass ⏎`, "1:1", "unterminated string"},
		{"unknown escape", `"\q"`, `"" ⏎`, "1:2", `unknown escape sequence \q`},
		{"u without brace", `"\uZZ"`, `"ZZ" ⏎`, "1:2", `\u must be followed by {hex digits}`},
		{"u unterminated", `"\u{12"`, `"" ⏎`, "1:2", "unterminated"},
		{"u empty", `"\u{}"`, `"" ⏎`, "1:2", "1 to 6 hex digits"},
		{"u too long", `"\u{1234567}"`, `"" ⏎`, "1:2", "1 to 6 hex digits"},
		{"u surrogate", `"\u{D800}"`, `"" ⏎`, "1:2", "not a valid Unicode code point"},
		{"u out of range", `"\u{110000}"`, `"" ⏎`, "1:2", "not a valid Unicode code point"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			toks, errs := Tokenize([]byte(tt.src))
			if got := render(toks); got != tt.want {
				t.Errorf("\nsrc:  %q\ngot:  %s\nwant: %s", tt.src, got, tt.want)
			}
			if len(errs) == 0 {
				t.Fatal("expected an error, got none")
			}
			if got := errs[0].Pos.String(); got != tt.errPos {
				t.Errorf("error position = %s, want %s (%v)", got, tt.errPos, errs[0])
			}
			if !strings.Contains(errs[0].Msg, tt.errText) {
				t.Errorf("error = %q, want it to contain %q", errs[0].Msg, tt.errText)
			}
		})
	}
}

func TestPositions(t *testing.T) {
	src := "on click\n  set x to \"é\"\nend click"
	toks, _ := Tokenize([]byte(src))
	want := []struct {
		kind     token.Kind
		pos, end string
		lit      string
	}{
		{token.ON, "1:1", "1:3", "on"},
		{token.IDENT, "1:4", "1:9", "click"},
		{token.NL, "1:9", "1:9", ""},
		{token.SET, "2:3", "2:6", "set"},
		{token.IDENT, "2:7", "2:8", "x"},
		{token.TO, "2:9", "2:11", "to"},
		{token.STRING, "2:12", "2:16", `"é"`}, // é is two bytes
		{token.NL, "2:16", "2:16", ""},
		{token.END, "3:1", "3:4", "end"},
		{token.IDENT, "3:5", "3:10", "click"},
		{token.NL, "3:10", "3:10", ""},
		{token.EOF, "3:10", "3:10", ""},
	}
	if len(toks) != len(want) {
		t.Fatalf("got %d tokens, want %d: %v", len(toks), len(want), toks)
	}
	for i, w := range want {
		got := toks[i]
		if got.Kind != w.kind || got.Pos.String() != w.pos || got.End.String() != w.end || got.Lit != w.lit {
			t.Errorf("token %d: got %s %s-%s %q, want %s %s-%s %q",
				i, got.Kind, got.Pos, got.End, got.Lit, w.kind, w.pos, w.end, w.lit)
		}
	}
}

func TestComments(t *testing.T) {
	l := New([]byte("-- first\npass -- second\n--third"))
	for l.Next().Kind != token.EOF {
	}
	got := l.Comments()
	want := []struct{ pos, text string }{
		{"1:1", " first"},
		{"2:6", " second"},
		{"3:1", "third"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d comments, want %d: %v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Pos.String() != w.pos || got[i].Text != w.text {
			t.Errorf("comment %d: got %s %q, want %s %q", i, got[i].Pos, got[i].Text, w.pos, w.text)
		}
	}
}

func TestEOFIsSticky(t *testing.T) {
	l := New([]byte("pass"))
	var kinds []token.Kind
	for i := 0; i < 5; i++ {
		kinds = append(kinds, l.Next().Kind)
	}
	want := []token.Kind{token.PASS, token.NL, token.EOF, token.EOF, token.EOF}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("got %v, want %v", kinds, want)
		}
	}
}

// TestGrammarExample lexes the full example from docs/patter-grammar.md §7.
func TestGrammarExample(t *testing.T) {
	src, err := os.ReadFile("../testdata/refund.pat")
	if err != nil {
		t.Fatal(err)
	}
	toks, errs := Tokenize(src)
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}

	// Spot-check the continuation rules on the multi-line statements.
	got := render(toks)
	for _, want := range []string{
		// The query's clauses are split by NL; the parser rejoins them (§5.6).
		`set history to query "refund-request" ⏎ where customerId is refund . customerId and id is not refund . id ⏎ order by createdAt desc ⏎ limit 10 ⏎`,
		// Leading `with` continues the request.
		`set result to request post "/refunds" from "payments" with { orderId : refund . orderId , amount : refund . amount } ⏎`,
		// Leading `as` continues ask ai.
		`set label to ask ai "Rate the fraud risk of this refund" with r as one of [ "low" , "medium" , "high" ] ⏎`,
		`email . send ( to : refund . customerEmail , template : "refund-approved" , data : refund ) ⏎`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing token sequence:\n%s", want)
		}
	}
}
