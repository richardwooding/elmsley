package parser

import (
	"os"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/ast"
)

func TestExpr(t *testing.T) {
	tests := []struct{ src, want string }{
		// Precedence and associativity (grammar §5.1).
		{"1 + 2 * 3", "(+ 1 (* 2 3))"},
		{"(1 + 2) * 3", "(* (+ 1 2) 3)"},
		{"a - b - c", "(- (- a b) c)"},
		{"a / b mod c", "(mod (/ a b) c)"},
		{"-x * y", "(* (- x) y)"},
		{"- -x", "(- (- x))"},
		{"a & b + c", "(& a (+ b c))"},
		{"a & b is c", "(is (& a b) c)"},
		{"not a is b", "(not (is a b))"},
		{"not a and b", "(and (not a) b)"},
		{"not not a", "(not (not a))"},
		{"a or b and c", "(or a (and b c))"},
		{"a and b or c and d", "(or (and a b) (and c d))"},

		// Comparisons.
		{"x is y", "(is x y)"},
		{"x is not y", "(is not x y)"},
		{"x is in xs", "(is in x xs)"},
		{"x is not in xs", "(is not in x xs)"},
		{`x contains "a"`, `(contains x "a")`},
		{"x < 1", "(< x 1)"},
		{"x <= 1", "(<= x 1)"},
		{"x > 1", "(> x 1)"},
		{"x >= 1", "(>= x 1)"},
		{"x is empty", "(is x empty)"},

		// Type tests, including `a` as a plain identifier.
		{"x is a number", "(is a x number)"},
		{"x is an any", "(is a x any)"},
		{"x is not a list of text", "(is not a x (list-of text))"},
		{"x is a {name: text, tags: list of text}", "(is a x (shape (name: text) (tags: (list-of text))))"},
		{"x is a", "(is x a)"},
		{"x is a + 1", "(is x (+ a 1))"},

		// Postfix.
		{"a.b.c", "(. (. a b) c)"},
		{"xs[0].name", "(. (index xs 0) name)"},
		{"f()", "(call f)"},
		{"f(1, x: 2)", "(call f 1 (x: 2))"},
		{`email.send(to: a, template: "r",)`, `(call (. email send) (to: a) (template: "r"))`},
		{"obj.delete", "(. obj delete)"},
		{"f(a)(b)", "(call (call f a) b)"},

		// Literals.
		{"1_000", "1_000"},
		{"3.25", "3.25"},
		{`"hi"`, `"hi"`},
		{"true", "true"},
		{"false", "false"},
		{"empty", "empty"},
		{"[]", "(list)"},
		{`[1, "a", true, empty,]`, `(list 1 "a" true empty)`},
		{"{}", "(record)"},
		{`{a: 1, "b c": 2, to: 3}`, `(record (a: 1) (b c: 2) (to: 3))`},
		{"[\n  1,\n  2\n]", "(list 1 2)"},

		// Built-ins.
		{"the current record", "(the current record)"},
		{"the current record.id", "(. (the current record) id)"},
		{"the current card", "(the current card)"},
		{"the current background", "(the current background)"},
		{"the current stack", "(the current stack)"},
		{"the user.role", "(. (the user) role)"},
		{"the date", "(the date)"},
		{"the time", "(the time)"},
		{"the target", "(the target)"},

		// Part references vs. identifiers with the same spelling.
		{`field "Total"`, `(field "Total")`},
		{`button "Refund".visible`, `(. (button "Refund") visible)`},
		{`text "Notes"`, `(text "Notes")`},
		{`card "Dashboard"`, `(card "Dashboard")`},
		{"field", "field"},
		{"field.x", "(. field x)"},
		{`button named ("cell-" & n)`, `(button named (& "cell-" n))`},
		{`button named ("cell-" & n).label`, `(. (button named (& "cell-" n)) label)`},
		{"card named place", "(card named place)"},
		{`text named "status"`, `(text named "status")`},
		{"text(n)", "(call text n)"},
		{"named", "named"},

		// Data (grammar §5.6).
		{`query "orders"`, `(query "orders")`},
		{`query "orders" where status is "open" order by createdAt desc, id asc limit 50 offset 10`,
			`(query "orders" (where (is status "open")) (order-by createdAt desc id) (limit 50) (offset 10))`},
		{"query \"o\"\n  where a is 1\n  order by b\n  limit 5\n  offset 2",
			`(query "o" (where (is a 1)) (order-by b) (limit 5) (offset 2))`},
		{`query "o" limit n * 2`, `(query "o" (limit (* n 2)))`},
		{`sql "select 1"`, `(sql "select 1")`},
		{`sql "select $1" with [x] from "db"`, `(sql "select $1" (with (list x)) (from "db"))`},
		{`request get "/items" from "inv"`, `(request get "/items" "inv")`},
		{`request delete "/x/" & id from "inv"`, `(request delete (& "/x/" id) "inv")`},
		{"request post \"/r\" from \"p\"\n  with {a: 1}", `(request post "/r" "p" (with (record (a: 1))))`},
		{`new record in "refunds"`, `(new-record "refunds")`},

		// Dialogs and AI (grammar §5.7).
		{`ask "Name?"`, `(ask "Name?")`},
		{`confirm "Sure?"`, `(confirm "Sure?")`},
		{`confirm("a" & b)`, `(confirm (& "a" b))`},
		{`ask ai "q"`, `(ask-ai "q")`},
		{`ask ai "q" with r`, `(ask-ai "q" (with r))`},
		{`ask ai "q" with r as one of ["a", "b"]`, `(ask-ai "q" (with r) (as (one-of (list "a" "b"))))`},
		{`ask ai "q" as one of [1, -2]`, `(ask-ai "q" (as (one-of (list 1 (- 2)))))`},
		{`ask ai "q" as {name: text, score: number}`, `(ask-ai "q" (as (shape (name: text) (score: number))))`},
		{`ask ai "q" as list of {id: number}`, `(ask-ai "q" (as (list-of (shape (id: number)))))`},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			x, errs := ParseExpr([]byte(tt.src))
			if len(errs) > 0 {
				t.Fatalf("unexpected errors: %v", errs)
			}
			if got := ast.SExpr(x); got != tt.want {
				t.Errorf("\nsrc:  %s\ngot:  %s\nwant: %s", tt.src, got, tt.want)
			}
		})
	}
}

// body parses src as the body of a handler and renders its statements.
func body(t *testing.T, src string) string {
	t.Helper()
	f, errs := ParseFile([]byte("on t\n" + src + "\nend t\n"))
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	var parts []string
	for _, s := range f.Defs[0].Body {
		parts = append(parts, ast.SExpr(s))
	}
	return strings.Join(parts, " ")
}

func TestStmts(t *testing.T) {
	tests := []struct{ src, want string }{
		{"set x to 1", "(set x 1)"},
		{`set field "Total" to a + b`, `(set (field "Total") (+ a b))`},
		{`set button "Refund".visible to x is "refund"`, `(set (. (button "Refund") visible) (is x "refund"))`},
		{"set xs[0].name to n", "(set (. (index xs 0) name) n)"},
		{"set x to\n  1 +\n  2", "(set x (+ 1 2))"},

		{"if a then\n  pass\nend if", "(if (a (pass)))"},
		{"if a then\nend if", "(if (a))"},
		{"if a then\n  pass\nelse\n  notify 1\nend if", "(if (a (pass)) (else (notify 1)))"},
		{"if a then\n  pass\nelse if b then\n  notify 1\nelse if c then\nelse\n  notify 2\nend if",
			"(if (a (pass)) (b (notify 1)) (c) (else (notify 2)))"},
		{"if a then\n  if b then\n    pass\n  end if\nend if", "(if (a (if (b (pass)))))"},

		{"repeat for each x in xs\n  notify x\nend repeat", "(repeat-each x xs (notify x))"},
		{"repeat while n > 0\n  set n to n - 1\nend repeat", "(repeat-while (> n 0) (set n (- n 1)))"},
		{"repeat 3 times\n  notify 1\nend repeat", "(repeat-times 3 (notify 1))"},
		{"repeat n + 1 times\nend repeat", "(repeat-times (+ n 1))"},
		{"repeat for each x in xs\n  if x then\n    exit repeat\n  end if\n  next repeat\nend repeat",
			"(repeat-each x xs (if (x (exit-repeat))) (next-repeat))"},

		{"return", "(return)"},
		{"send refresh", "(send refresh)"},
		{`send refresh to card "Dashboard"`, `(send refresh (to (card "Dashboard")))`},
		{"send approve with id, reason: r to the current card",
			"(send approve (with id (reason: r)) (to (the current card)))"},
		{"pass", "(pass)"},

		{`go to card "Dashboard"`, `(go-to (card "Dashboard"))`},
		{"go to card named place", "(go-to (card named place))"},
		{"go to customer", "(go-to customer)"},
		{"go next", "(go next)"},
		{"go previous", "(go previous)"},
		{"go first", "(go first)"},
		{"go last", "(go last)"},

		{"save r", "(save r)"},
		{"delete r", "(delete r)"},
		{`notify "a" & b`, `(notify (& "a" b))`},
		{`throw "bad"`, `(throw "bad")`},
		{"try\n  save r\ncatch err\n  notify err.message\nend try",
			"(try (do (save r)) (catch err (notify (. err message))))"},

		{"f()", "(call f)"},
		{`email.send(to: a)`, `(call (. email send) (to: a))`},

		{"set rows to query \"o\"\n  where a is 1\n  limit 5\nnotify rows",
			`(set rows (query "o" (where (is a 1)) (limit 5))) (notify rows)`},

		{"\n\n  pass\n\n\n  pass\n", "(pass) (pass)"},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			if got := body(t, tt.src); got != tt.want {
				t.Errorf("\nsrc:  %q\ngot:  %s\nwant: %s", tt.src, got, tt.want)
			}
		})
	}
}

func TestDefs(t *testing.T) {
	src := `
on click
  pass
end click

on approve id, reason: text
end approve

function total order: record, rate: number
  return order.amount * rate
end total

function noop
  return
end noop
`
	f, errs := ParseFile([]byte(src))
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	want := `(file (on click (pass)) (on approve (params id (: reason text))) ` +
		`(function total (params (: order record) (: rate number)) (return (* (. order amount) rate))) ` +
		`(function noop (return)))`
	if got := ast.SExpr(f); got != want {
		t.Errorf("\ngot:  %s\nwant: %s", got, want)
	}
}

func TestHandlerAndFunctionMayShareName(t *testing.T) {
	_, errs := ParseFile([]byte("on total\nend total\nfunction total\nend total\n"))
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
		pos  string // position of the first error
		msg  string // substring of the first error
	}{
		{"top-level statement", "set x to 1\n", "1:1", "expected `on` or `function`, found `set`"},
		{"reserved set target", "on a\n  set each to 1\nend a\n", "2:7", "`each` is a reserved word and can't be a variable name; try another name"},
		{"reserved parameter", "function f on\nend f\n", "1:12", "`on` is a reserved word and can't be a parameter name; try another name"},
		{"reserved loop variable", "on a\n  repeat for each end in xs\n  end repeat\nend a\n", "2:19", "`end` is a reserved word and can't be a loop variable"},
		{"reserved error variable", "on a\n  try\n  catch if\n  end try\nend a\n", "3:9", "`if` is a reserved word and can't be an error variable name"},
		{"reserved handler name", "on repeat\nend repeat\n", "1:4", "`repeat` is a reserved word and can't be a handler or function name"},
		{"stray end at top level", "end x\n", "1:1", "expected `on` or `function`, found `end`"},
		{"missing name", "on\nend x\n", "1:3", "expected a name, found end of line"},
		{"end name mismatch", "on a\nend b\n", "2:5", "`end b` does not match `on a` at 1:1"},
		{"bare end", "on a\nend\n", "2:4", "expected `a`, found end of line"},
		{"missing end at EOF", "on a\n  pass\n", "3:1", "missing `end a` for `on a` at 1:1"},
		{"missing end before next def", "on a\n  pass\non b\nend b\n", "3:1", "missing `end a`"},
		{"duplicate handler", "on a\nend a\non a\nend a\n", "3:4", `handler "a" is already defined at 1:4`},
		{"duplicate function", "function f\nend f\nfunction f\nend f\n", "3:10", `function "f" is already defined`},

		{"missing end if", "on t\n  if x then\n    pass\nend t\n", "4:1", "missing `end if` for `if` at 2:3"},
		{"missing end repeat", "on t\n  repeat 3 times\nend t\n", "3:1", "missing `end repeat` for `repeat` at 2:3"},
		{"missing then", "on t\n  if x\n  end if\nend t\n", "2:7", "expected `then`, found end of line"},
		{"stray else", "on t\n  else\nend t\n", "2:3", "`else` without a matching `if`"},
		{"stray catch", "on t\n  catch e\nend t\n", "2:3", "`catch` without a matching `try`"},
		{"stray end repeat", "on t\n  end repeat\nend t\n", "2:3", "`end repeat` without a matching `repeat`"},
		{"try without catch", "on t\n  try\n  end try\nend t\n", "3:3", "expected `catch`, found `end`"},

		{"exit outside repeat", "on t\n  exit repeat\nend t\n", "2:3", "`exit repeat` outside a `repeat` loop"},
		{"next outside repeat", "on t\n  next repeat\nend t\n", "2:3", "`next repeat` outside a `repeat` loop"},
		{"exit without repeat", "on t\n  repeat 2 times\n    exit\n  end repeat\nend t\n", "3:9", "expected `repeat`"},
		{"return value in handler", "on t\n  return 1\nend t\n", "2:3", "a handler cannot return a value"},
		{"pass in function", "function f\n  pass\nend f\n", "2:3", "`pass` is only valid in a handler"},

		{"non-call statement", "on t\n  x + 1\nend t\n", "2:3", "only calls can be used as statements"},
		{"comparison statement", "on t\n  x is 1\nend t\n", "2:3", "to assign, write `set … to …`"},
		{"call with trailing junk", "on t\n  f() g\nend t\n", "2:7", "expected end of line, found `g`"},
		{"not a statement", "on t\n  ) 1\nend t\n", "2:3", "expected a statement, found `)`"},
		{"set without to", "on t\n  set x 1\nend t\n", "2:9", "expected `to`, found number 1"},
		{"bad go", "on t\n  go home\nend t\n", "2:6", "expected `to`, `next`, `previous`, `first` or `last`"},
		{"equals sign", "on t\n  set x = 1\nend t\n", "2:9", "use `set x to …` to assign"},

		{"chained comparison", "on t\n  set x to a < b < c\nend t\n", "2:18", "comparisons cannot be chained"},
		{"positional after named", "on t\n  f(a: 1, 2)\nend t\n", "2:11", "positional argument after named argument"},
		{"missing expression", "on t\n  set x to\nend t\n", "3:1", "expected an expression, found `end`"},
		{"unknown built-in", "on t\n  set x to the foo\nend t\n", "2:16", "expected a built-in after `the`"},
		{"bad the current", "on t\n  set x to the current user\nend t\n", "2:24", "after `the current`"},
		{"string after non-part ident", "on t\n  set x to order \"x\"\nend t\n", "2:18", "expected end of line, found string"},
		{"number out of range", "on t\n  set x to 1" + strings.Repeat("0", 400) + "\nend t\n", "2:12", "out of range"},

		{"sql text not literal", "on t\n  set x to sql q\nend t\n", "2:16", "expected SQL text (a string literal), found `q`"},
		{"query name not literal", "on t\n  set x to query bg\nend t\n", "2:18", "expected a background name (a string literal)"},
		{"bad http method", "on t\n  set x to request fetch \"/\" from \"s\"\nend t\n", "2:20", "expected an HTTP method"},
		{"request without from", "on t\n  set x to request get \"/\"\nend t\n", "2:27", "expected `from`"},
		{"new without record", "on t\n  set x to new row in \"s\"\nend t\n", "2:16", "expected `record`"},

		{"one of non-literal", "on t\n  set x to ask ai \"q\" as one of [y]\nend t\n", "2:34", "`one of` options must be text or number literals"},
		{"one of without list", "on t\n  set x to ask ai \"q\" as one of y\nend t\n", "2:33", "expected a list of options"},
		{"empty shape", "on t\n  set x to ask ai \"q\" as {}\nend t\n", "2:26", "a record shape needs at least one field"},
		{"bad type", "on t\n  set x to ask ai \"q\" as string\nend t\n", "2:26", "expected a type"},
		{"bad param type", "on a x: int\nend a\n", "1:9", "expected a type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, errs := ParseFile([]byte(tt.src))
			if len(errs) == 0 {
				t.Fatalf("expected an error, got none")
			}
			e := errs[0]
			if e.Pos.String() != tt.pos || !strings.Contains(e.Msg, tt.msg) {
				t.Errorf("\ngot:  %s: %s\nwant: %s: …%s…\nall:  %v", e.Pos, e.Msg, tt.pos, tt.msg, errs)
			}
		})
	}
}

// TestRecovery checks that an error in one place does not stop the rest of
// the file from parsing correctly.
func TestRecovery(t *testing.T) {
	src := `on a
  set x = 1
  if y then
    notify "ok"
  end if
end a

on b
  if z then
    pass
end b

function c
  return 1
end c
`
	f, errs := ParseFile([]byte(src))
	if len(errs) != 2 {
		t.Fatalf("got %d errors, want 2: %v", len(errs), errs)
	}
	want := `(file (on a (set x BAD) (if (y (notify "ok")))) (on b (if (z (pass)))) (function c (return 1)))`
	if got := ast.SExpr(f); got != want {
		t.Errorf("\ngot:  %s\nwant: %s", got, want)
	}
}

func TestOneErrorPerLine(t *testing.T) {
	_, errs := ParseFile([]byte("on t\n  set = = =\nend t\n"))
	lines := map[int]int{}
	for _, e := range errs {
		lines[e.Pos.Line]++
	}
	// The lexer reports each '=' separately; the parser adds nothing more.
	if lines[2] != 3 {
		t.Errorf("got %d errors on line 2, want 3 (one per '=' from the lexer): %v", lines[2], errs)
	}
}

func TestSpans(t *testing.T) {
	src := "on t\n  set total to a + b * c\nend t\n"
	f, errs := ParseFile([]byte(src))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	text := func(n ast.Node) string { return src[n.Pos().Offset:n.End().Offset] }

	d := f.Defs[0]
	if got := text(d); got != "on t\n  set total to a + b * c\nend t" {
		t.Errorf("def span = %q", got)
	}
	set := d.Body[0].(*ast.SetStmt)
	if got := text(set); got != "set total to a + b * c" {
		t.Errorf("set span = %q", got)
	}
	if got := text(set.Value); got != "a + b * c" {
		t.Errorf("value span = %q", got)
	}
	if got := text(set.Value.(*ast.BinaryExpr).Y); got != "b * c" {
		t.Errorf("rhs span = %q", got)
	}
}

func TestGrammarExample(t *testing.T) {
	src, err := os.ReadFile("../testdata/refund.pat")
	if err != nil {
		t.Fatal(err)
	}
	f, errs := ParseFile(src)
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(f.Defs) != 4 {
		t.Fatalf("got %d definitions, want 4", len(f.Defs))
	}
	got := ast.SExpr(f)
	for _, want := range []string{
		`(set history (query "refund-request" (where (and (is customerId (. refund customerId)) (is not id (. refund id)))) (order-by createdAt desc) (limit 10)))`,
		`(set (. (button "Approve") enabled) (is (. refund status) "pending"))`,
		`(if ((is not (the target) (button "Approve")) (pass)))`,
		`(if ((not (confirm (& (& "Approve refund of " (. refund amount)) "?"))) (return)))`,
		`(set result (request post "/refunds" "payments" (with (record (orderId: (. refund orderId)) (amount: (. refund amount))))))`,
		`(call (. email send) (to: (. refund customerEmail)) (template: "refund-approved") (data: refund))`,
		`(catch err (notify (& "Payment failed: " (. err message))))`,
		`(function riskLabel (params (: r record)) (set label (ask-ai "Rate the fraud risk of this refund" (with r) (as (one-of (list "low" "medium" "high"))))) (return label))`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing:\n%s\nin:\n%s", want, got)
		}
	}
}
