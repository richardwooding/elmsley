package interp

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/parser"
)

// ---------------------------------------------------------------------------
// Test host

type fakeObj struct {
	kind, id string
	value    Value
	props    map[string]Value
}

func (o *fakeObj) TypeName() string { return o.kind }
func (o *fakeObj) Kind() string     { return o.kind }
func (o *fakeObj) ID() string       { return o.id }
func (o *fakeObj) GetValue(context.Context) (Value, error) {
	return o.value, nil
}
func (o *fakeObj) SetValue(_ context.Context, v Value) error { o.value = v; return nil }
func (o *fakeObj) Get(_ context.Context, p string) (Value, error) {
	if v, ok := o.props[p]; ok {
		return v, nil
	}
	return nil, errors.New("no property " + p)
}
func (o *fakeObj) Set(_ context.Context, p string, v Value) error { o.props[p] = v; return nil }

type fakeHost struct {
	BaseHost
	notes    []string
	answers  []string // for ask; "" with cancel=true means cancelled
	cancel   bool
	confirm  bool
	parts    map[string]*fakeObj
	chains   map[string][]*Script // by object ID; "" is the current card
	current  *Record
	saved    []*Record
	wentTo   []string
	aiAnswer Value
	query    *Query
	sqlArgs  []Value
	request  []string
}

func newHost() *fakeHost {
	return &fakeHost{parts: map[string]*fakeObj{}, chains: map[string][]*Script{}, current: NewRecord()}
}

func (h *fakeHost) addPart(kind, name string, v Value) *fakeObj {
	o := &fakeObj{kind: kind, id: name, value: v, props: map[string]Value{"visible": Bool(true)}}
	h.parts[kind+" "+name] = o
	return o
}

func (h *fakeHost) Notify(_ context.Context, msg string) error {
	h.notes = append(h.notes, msg)
	return nil
}
func (h *fakeHost) Ask(context.Context, string) (string, bool, error) {
	if h.cancel {
		return "", false, nil
	}
	a := h.answers[0]
	h.answers = h.answers[1:]
	return a, true, nil
}
func (h *fakeHost) Confirm(context.Context, string) (bool, error) { return h.confirm, nil }
func (h *fakeHost) BuiltIn(_ context.Context, n ast.BuiltInName) (Value, error) {
	switch n {
	case ast.CurrentRecord:
		return h.current, nil
	case ast.User:
		return NewRecord().Set("role", Text("manager")), nil
	}
	return nil, ErrUnsupported
}
func (h *fakeHost) Part(_ context.Context, kind, name string) (Object, error) {
	if o := h.parts[kind+" "+name]; o != nil {
		return o, nil
	}
	return nil, errors.New("no " + kind + " named " + name)
}
func (h *fakeHost) Chain(_ context.Context, target Object) ([]*Script, error) {
	id := ""
	if target != nil {
		id = target.ID()
	}
	return h.chains[id], nil
}
func (h *fakeHost) Go(_ context.Context, dir ast.GoDir, dest Value) error {
	h.wentTo = append(h.wentTo, dir.String()+" "+FormatText(dest))
	return nil
}
func (h *fakeHost) NewRecord(context.Context, string) (*Record, error) { return NewRecord(), nil }
func (h *fakeHost) Save(_ context.Context, r *Record) error {
	h.saved = append(h.saved, r)
	return nil
}
func (h *fakeHost) Query(_ context.Context, q *Query) (*List, error) {
	h.query = q
	return NewList(NewRecord().Set("id", Number(1))), nil
}
func (h *fakeHost) SQL(_ context.Context, _ string, args []Value, _ string) (*List, error) {
	h.sqlArgs = args
	return NewList(), nil
}
func (h *fakeHost) Request(_ context.Context, method, path, source string, data Value) (Value, error) {
	h.request = []string{method, path, source, FormatText(data)}
	return NewRecord().Set("id", Text("pay_1")), nil
}
func (h *fakeHost) AskAI(context.Context, string, Value, ast.Type) (Value, error) {
	return h.aiAnswer, nil
}

// ---------------------------------------------------------------------------
// Helpers

func script(t *testing.T, name, src string) *Script {
	t.Helper()
	f, errs := parser.ParseFile([]byte(src))
	if len(errs) > 0 {
		t.Fatalf("parse errors in %s: %v", name, errs)
	}
	return NewScript(name, f)
}

var fixedNow = time.Date(2026, 11, 27, 14, 30, 0, 0, time.UTC)

func newInterp(h Host) *Interp {
	return New(Options{Host: h, Now: func() time.Time { return fixedNow }})
}

// evalIn evaluates expr as the return value of a function whose body is
// prelude (statements run first).
func evalIn(t *testing.T, h Host, prelude, expr string) (Value, error) {
	t.Helper()
	s := script(t, "test", "function f\n"+prelude+"\n  return "+expr+"\nend f\n")
	return newInterp(h).Call(context.Background(), []*Script{s}, "f")
}

func mustEval(t *testing.T, prelude, expr string) string {
	t.Helper()
	v, err := evalIn(t, newHost(), prelude, expr)
	if err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	return show(v)
}

// show renders a value with its type so tests can tell "1" from 1.
func show(v Value) string {
	switch v := v.(type) {
	case Text:
		return `"` + string(v) + `"`
	case Empty:
		return "empty"
	}
	return FormatText(v)
}

func wantErr(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got none", substr)
	}
	if !strings.Contains(err.Error(), substr) {
		t.Fatalf("error %q does not contain %q", err.Error(), substr)
	}
}

// ---------------------------------------------------------------------------
// Expressions

func TestExpressions(t *testing.T) {
	tests := []struct{ prelude, expr, want string }{
		{"", "1 + 2 * 3", "7"},
		{"", "(1 + 2) * 3", "9"},
		{"", "10 / 4", "2.5"},
		{"", "7 mod 3", "1"},
		{"", "-7 mod 3", "2"}, // floored
		{"", "7 mod -3", "-2"},
		{"", "-(2 + 3)", "-5"},
		{"", "0.1 + 0.2 > 0.3", "true"},

		{"", `"a" & "b"`, `"ab"`},
		{"", `"n=" & 3`, `"n=3"`},
		{"", `"n=" & 2.5`, `"n=2.5"`},
		{"", `"x" & true & empty`, `"xtrue"`},
		{"", `"" & [1, "a", empty]`, `"[1,"a",null]"`},
		{"", `"" & {b: 1, a: {c: 2}}`, `"{"b":1,"a":{"c":2}}"`},

		{"", "1 is 1", "true"},
		{"", `"1" is 1`, "false"}, // no coercion
		{"", `"a" is "A"`, "false"},
		{"", "1 is not 2", "true"},
		{"", `empty is ""`, "true"},
		{"", "[] is empty", "true"},
		{"", "{} is empty", "true"},
		{"", "0 is empty", "false"},
		{"", "[1, [2]] is [1, [2]]", "true"},
		{"", "{a: 1, b: 2} is {b: 2, a: 1}", "true"},
		{"", "{a: 1} is {a: 1, b: 2}", "false"},

		{"", "2 < 3", "true"},
		{"", `"apple" < "banana"`, "true"},
		{"", "3 >= 3", "true"},
		{"", "3 <= 2", "false"},
		{"", "the time > the date", "true"},

		{"", `"hello" contains "ell"`, "true"},
		{"", "[1, 2] contains 2", "true"},
		{"", `{a: 1} contains "a"`, "true"},
		{"", "empty contains 1", "false"},
		{"", "2 is in [1, 2]", "true"},
		{"", "3 is not in [1, 2]", "true"},

		{"", "1 is a number", "true"},
		{"", `"x" is a text`, "true"},
		{"", "empty is a text", "false"},
		{"", "true is a boolean", "true"},
		{"", "the date is a date", "true"},
		{"", "{} is a record", "true"},
		{"", "empty is an any", "true"},
		{"", "[1, 2] is a list of number", "true"},
		{"", `[1, "2"] is a list of number`, "false"},
		{"", `"b" is a one of ["a", "b"]`, "true"},
		{"", "-1 is a one of [1, -1]", "true"},
		{"", `{id: 1, name: "x"} is a {id: number}`, "true"},
		{"", "{id: 1} is a {id: number, name: text}", "false"},
		{"", "1 is not a text", "true"},

		{"", "not true", "false"},
		{"", "true and false", "false"},
		{"", "false or true", "true"},
		{"", "false and undefined", "false"}, // short-circuit: undefined never evaluated
		{"", "true or undefined", "true"},

		{"set r to {a: {b: 1}}", "r.a.b", "1"},
		{"set r to {a: 1}", "r.missing", "empty"},
		{"set r to {a: 1}", "r.missing.deeper", "empty"},
		{"set r to {a: 1}", `r["a"]`, "1"},
		{"set xs to [10, 20, 30]", "xs[0]", "10"},
		{"set xs to [10, 20, 30]", "xs[2]", "30"},
		{"set xs to [10, 20, 30]", "xs.length", "3"},
		{"", `"héllo".length`, "5"},

		{"", "the date", "2026-11-27"},
		{"", "the time", "2026-11-27T14:30:00Z"},
		{"", "the target", "empty"},

		{"", "length([1, 2])", "2"},
		{"", `length("abc")`, "3"},
		{"", "length({a: 1})", "1"},
		{"", "length(empty)", "0"},
		{"", "text(12)", `"12"`},
		{"", `number(" 12.5 ")`, "12.5"},
		{"", "round(2.5)", "3"},
		{"", "round(-2.5)", "-3"},
		{"", "round(3.14159, 2)", "3.14"},
		{"", "abs(-4.5)", "4.5"},
		{"", "abs(3)", "3"},
		{"", "min(3, -1, 2)", "-1"},
		{"", "max(3, -1, 2)", "3"},
		{"", "max(7)", "7"},
		{"", "max([3, 9, 4])", "9"},
		{"", "min([3, 9, 4])", "3"},
		{"", "keys({b: 1, a: 2})", `["b","a"]`},
		{"set xs to []\n  append(xs, 1)\n  append(xs, 2)", "xs", "[1,2]"},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			if got := mustEval(t, tt.prelude, tt.expr); got != tt.want {
				t.Errorf("%s = %s, want %s", tt.expr, got, tt.want)
			}
		})
	}
}

func TestExpressionErrors(t *testing.T) {
	tests := []struct{ prelude, expr, want string }{
		{"", "nope", "nope is not set"},
		{"", `1 + "a"`, "`+` needs two numbers, got number and text"},
		{"", "1 / 0", "division by zero"},
		{"", "1 mod 0", "division by zero"},
		{"", `1 < "a"`, "cannot compare number with text"},
		{"", "[] < []", "cannot compare list with list"},
		{"", "not 1", "`not` needs true or false"},
		{"", `-"a"`, "cannot negate text"},
		{"", "1 and true", "`and` operand must be true or false, got number"},
		{"", `"abc" contains 1`, "text can only contain text"},
		{"", "1 contains 1", "`contains` needs text, a list or a record"},
		{"", "{a: 1}[0]", "record field names are text"},
		{"", "[1][1]", "list index 1 out of range (length 1)"},
		{"", "[1][-1]", "out of range"},
		{"", "[1][0.5]", "list index must be a whole number"},
		{"", "1[0]", "cannot index number"},
		{"", "(1).x", `number has no field "x"`},
		{"", "{a: 1, a: 2}", `field "a" appears twice`},
		{"", "nosuch(1)", `unknown function "nosuch"`},
		{"", "length(1, 2)", "length: takes 1 argument(s), got 2"},
		{"", "length(x: 1)", "length: takes no named arguments"},
		{"", `number("12abc")`, `number: "12abc" is not a number`},
		{"", "round(1, 0.5)", "places must be a whole number"},
		{"", "abs(\"x\")", "abs: needs a number, got text"},
		{"", "min()", "min: needs at least one number"},
		{"", "max([])", "max: the list is empty"},
		{"", "max(1, empty)", "max: needs numbers, got empty"},
		{"", "min(1, x: 2)", "min: takes no named arguments"},
		{"", "f(a: 1, a: 2)", `argument "a" given twice`},
		{"set g to 1", "g(1)", "cannot call number"},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			_, err := evalIn(t, newHost(), tt.prelude, tt.expr)
			wantErr(t, err, tt.want)
		})
	}
}

func TestOverflow(t *testing.T) {
	_, err := evalIn(t, newHost(), "set n to 1"+strings.Repeat("0", 300), "n * n")
	wantErr(t, err, "number out of range")
}

// ---------------------------------------------------------------------------
// Statements

func TestStatements(t *testing.T) {
	tests := []struct{ name, body, want string }{
		{"if", "if 1 < 2 then\n  return \"yes\"\nend if\nreturn \"no\"", `"yes"`},
		{"else if", "set n to 5\nif n < 3 then\n  return 1\nelse if n < 10 then\n  return 2\nelse\n  return 3\nend if", "2"},
		{"else", "if false then\n  return 1\nelse\n  return 3\nend if", "3"},
		{"no branch", "if false then\n  return 1\nend if", "empty"},

		{"for each", "set total to 0\nrepeat for each n in [1, 2, 3]\n  set total to total + n\nend repeat\nreturn total", "6"},
		{"for each empty", "set c to 0\nrepeat for each n in empty\n  set c to 1\nend repeat\nreturn c", "0"},
		{"while", "set n to 0\nrepeat while n < 5\n  set n to n + 1\nend repeat\nreturn n", "5"},
		{"times", "set n to 0\nrepeat 4 times\n  set n to n + 2\nend repeat\nreturn n", "8"},
		{"zero times", "set n to 0\nrepeat 0 times\n  set n to 1\nend repeat\nreturn n", "0"},
		{"exit repeat", "set n to 0\nrepeat for each x in [1, 2, 3, 4]\n  if x is 3 then\n    exit repeat\n  end if\n  set n to n + x\nend repeat\nreturn n", "3"},
		{"next repeat", "set n to 0\nrepeat for each x in [1, 2, 3, 4]\n  if x mod 2 is 0 then\n    next repeat\n  end if\n  set n to n + x\nend repeat\nreturn n", "4"},
		{"return inside loop", "repeat for each x in [1, 2, 3]\n  if x is 2 then\n    return x * 10\n  end if\nend repeat\nreturn 0", "20"},
		{"loop over snapshot", "set xs to [1, 2]\nrepeat for each x in xs\n  append(xs, x)\nend repeat\nreturn xs", "[1,2,1,2]"},

		{"set list element", "set xs to [1, 2]\nset xs[1] to 9\nreturn xs", "[1,9]"},
		{"set record field", "set r to {}\nset r.a to 1\nset r[\"b c\"] to 2\nreturn r", `{"a":1,"b c":2}`},
		{"set nested", "set r to {a: {b: 1}}\nset r.a.b to 2\nreturn r.a.b", "2"},
		{"reference semantics", "set a to {x: 1}\nset b to a\nset b.x to 2\nreturn a.x", "2"},
		{"list reference semantics", "set a to [1]\nset b to a\nappend(b, 2)\nreturn a", "[1,2]"},

		{"try catch", "try\n  set x to 1 / 0\ncatch err\n  return err.message & \" @\" & err.line\nend try", `"division by zero @3"`},
		{"throw text", "try\n  throw \"nope\"\ncatch err\n  return err.message\nend try", `"nope"`},
		{"throw record", "try\n  throw {code: 42}\ncatch err\n  return err.value.code\nend try", "42"},
		{"try no error", "try\n  set x to 1\ncatch err\n  return 0\nend try\nreturn x", "1"},
		{"error in catch propagates", "try\n  throw \"a\"\ncatch err\n  return err.message & \"!\"\nend try", `"a!"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "function f\n" + tt.body + "\nend f\n"
			v, err := newInterp(newHost()).Call(context.Background(), []*Script{script(t, "test", src)}, "f")
			if err != nil {
				t.Fatal(err)
			}
			if got := show(v); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestStatementErrors(t *testing.T) {
	tests := []struct{ name, body, want string }{
		{"non-bool if", "if 1 then\nend if", "`if` condition must be true or false, got number"},
		{"non-bool while", "repeat while \"x\"\nend repeat", "`repeat while` condition must be true or false"},
		{"for each non-list", "repeat for each x in 3\nend repeat", "`repeat for each` needs a list, got number"},
		{"negative times", "repeat -1 times\nend repeat", "needs a whole number of at least 0"},
		{"fractional times", "repeat 1.5 times\nend repeat", "needs a whole number"},
		{"set field of number", "set n to 1\nset n.x to 2", `cannot set field "x" of number`},
		{"set index out of range", "set xs to []\nset xs[0] to 1", "out of range"},
		{"set index of text", "set s to \"a\"\nset s[0] to 1", "cannot index text"},
		{"assign to call", "set f() to 1", "cannot assign to this expression"},
		{"save non-record", "save 1", "only records can be saved or deleted"},
		{"uncaught throw", "throw \"boom\"", "test:2:1: boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "function f\n" + tt.body + "\nend f\n"
			_, err := newInterp(newHost()).Call(context.Background(), []*Script{script(t, "test", src)}, "f")
			wantErr(t, err, tt.want)
		})
	}
}

// ---------------------------------------------------------------------------
// Functions and limits

func TestFunctions(t *testing.T) {
	s := script(t, "test", `
function fact n: number
  if n <= 1 then
    return 1
  end if
  return n * fact(n - 1)
end fact

function greet name, greeting
  if greeting is empty then
    set greeting to "Hello"
  end if
  return greeting & ", " & name
end greet

function noReturn
  set x to 1
end noReturn
`)
	ip := newInterp(newHost())
	call := func(name string, args ...Value) string {
		t.Helper()
		v, err := ip.Call(context.Background(), []*Script{s}, name, args...)
		if err != nil {
			t.Fatal(err)
		}
		return show(v)
	}
	if got := call("fact", Number(10)); got != "3628800" {
		t.Errorf("fact(10) = %s", got)
	}
	if got := call("greet", Text("Ada")); got != `"Hello, Ada"` {
		t.Errorf("greet = %s", got)
	}
	if got := call("noReturn"); got != "empty" {
		t.Errorf("noReturn = %s", got)
	}

	_, err := evalIn(t, newHost(), "", `greet("Ada")`)
	wantErr(t, err, `unknown function "greet"`) // functions belong to a script chain

	s2 := script(t, "test2", `
function greet name, greeting
  return greeting & ", " & name
end greet

function f
  return greet("Ada", greeting: "Hi")
end f

function tooMany
  return greet(1, 2, 3)
end tooMany

function badName
  return greet(who: 1)
end badName

function twice
  return greet(1, name: 2)
end twice

function badType
  return typed("x")
end badType

function typed n: number
  return n
end typed
`)
	ip2 := newInterp(newHost())
	v, err := ip2.Call(context.Background(), []*Script{s2}, "f")
	if err != nil || show(v) != `"Hi, Ada"` {
		t.Errorf("named args: got %v, %v", v, err)
	}
	for name, want := range map[string]string{
		"tooMany": "greet takes 2 argument(s), got 3",
		"badName": `greet has no parameter named "who"`,
		"twice":   `greet: parameter "name" given twice`,
		"badType": "typed: parameter n must be number, got text",
	} {
		_, err := ip2.Call(context.Background(), []*Script{s2}, name)
		wantErr(t, err, want)
	}
}

func TestFunctionLookupFollowsChain(t *testing.T) {
	inner := script(t, "button", "on click\n  notify helper()\nend click\n")
	outer := script(t, "card", "function helper\n  return \"from card\"\nend helper\non mouseUp\n  notify private()\nend mouseUp\n")
	innerOnly := script(t, "button2", "function private\n  return 1\nend private\n")

	h := newHost()
	ip := newInterp(h)
	if _, err := ip.Dispatch(context.Background(), []*Script{inner, outer}, nil, "click"); err != nil {
		t.Fatal(err)
	}
	if len(h.notes) != 1 || h.notes[0] != "from card" {
		t.Errorf("notes = %v", h.notes)
	}
	// A card script cannot see functions defined in a part script below it.
	_, err := ip.Dispatch(context.Background(), []*Script{innerOnly, outer}, nil, "mouseUp")
	wantErr(t, err, `unknown function "private"`)
}

func TestLimits(t *testing.T) {
	s := script(t, "test", `
function loop
  try
    repeat while true
    end repeat
  catch err
    return "caught"
  end try
end loop

function recurse n
  try
    return recurse(n + 1)
  catch err
    return "caught"
  end try
end recurse
`)
	ip := New(Options{MaxSteps: 1000, MaxDepth: 50})
	_, err := ip.Call(context.Background(), []*Script{s}, "loop")
	var le *LimitError
	if !errors.As(err, &le) || !strings.Contains(err.Error(), "stopped after 1000 steps") {
		t.Errorf("loop: got %v, want uncatchable step limit", err)
	}
	_, err = ip.Call(context.Background(), []*Script{s}, "recurse", Number(0))
	if !errors.As(err, &le) || !strings.Contains(err.Error(), "nested more than 50 deep") {
		t.Errorf("recurse: got %v, want uncatchable depth limit", err)
	}
}

func TestCancellation(t *testing.T) {
	s := script(t, "test", "function loop\n  try\n    repeat while true\n    end repeat\n  catch err\n  end try\nend loop\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(Options{}).Call(ctx, []*Script{s}, "loop")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
}

// ---------------------------------------------------------------------------
// Message dispatch

func TestDispatch(t *testing.T) {
	button := script(t, "button", `
on click
  notify "button"
  pass
end click

on mouseUp
  notify "button only"
end mouseUp
`)
	card := script(t, "card", `
on click
  notify "card"
end click
`)
	h := newHost()
	ip := newInterp(h)
	chain := []*Script{button, card}

	handled, err := ip.Dispatch(context.Background(), chain, nil, "click")
	if err != nil || !handled {
		t.Fatalf("click: handled=%v err=%v", handled, err)
	}
	handled, _ = ip.Dispatch(context.Background(), chain, nil, "mouseUp")
	if !handled {
		t.Error("mouseUp not handled")
	}
	handled, _ = ip.Dispatch(context.Background(), chain, nil, "nobodyListens")
	if handled {
		t.Error("unknown message reported as handled")
	}
	if got := strings.Join(h.notes, ","); got != "button,card,button only" {
		t.Errorf("notes = %s", got)
	}
}

func TestPassWithNoOuterHandler(t *testing.T) {
	s := script(t, "button", "on click\n  pass\nend click\n")
	handled, err := newInterp(newHost()).Dispatch(context.Background(), []*Script{s}, nil, "click")
	if err != nil || handled {
		t.Errorf("handled=%v err=%v; want unhandled", handled, err)
	}
}

func TestSendAndTarget(t *testing.T) {
	h := newHost()
	approve := h.addPart("button", "Approve", Text("Approve"))
	h.addPart("button", "Reject", Text("Reject"))

	dashboard := script(t, "dashboard", `
on refresh who, count: number
  notify "refresh " & who & " " & count
end refresh
`)
	card := script(t, "card", `
on click
  if the target is button "Approve" then
    notify "approve clicked"
  end if
  if the target is not button "Reject" then
    notify "not reject"
  end if
  send refresh with "ada", count: 3 to button "Approve"
  send ping
end click

on ping
  notify "ping"
end ping
`)
	h.chains["Approve"] = []*Script{dashboard}
	h.chains[""] = []*Script{card}

	if _, err := newInterp(h).Dispatch(context.Background(), []*Script{card}, approve, "click"); err != nil {
		t.Fatal(err)
	}
	want := "approve clicked|not reject|refresh ada 3|ping"
	if got := strings.Join(h.notes, "|"); got != want {
		t.Errorf("notes = %s\nwant    %s", got, want)
	}

	bad := script(t, "bad", "on click\n  send x to 1\nend click\n")
	_, err := newInterp(h).Dispatch(context.Background(), []*Script{bad}, nil, "click")
	wantErr(t, err, "can only send to a card, background, stack or part, got number")
}

// ---------------------------------------------------------------------------
// Host interaction

func TestParts(t *testing.T) {
	h := newHost()
	total := h.addPart("field", "Total", Number(10))
	refund := h.addPart("button", "Refund", Text("Refund"))

	s := script(t, "card", `
on click
  set field "Total" to field "Total" + 5
  set button "Refund".visible to false
  set snapshot to field "Total"
  set field "Total" to 0
  notify snapshot
  notify field "Total" is 0
  notify button "Refund".visible
end click
`)
	if _, err := newInterp(h).Dispatch(context.Background(), []*Script{s}, nil, "click"); err != nil {
		t.Fatal(err)
	}
	if total.value != Number(0) || refund.props["visible"] != Bool(false) {
		t.Errorf("total=%v visible=%v", total.value, refund.props["visible"])
	}
	// Assigning a part to a variable stores its value, not the part.
	if got := strings.Join(h.notes, ","); got != "15,true,false" {
		t.Errorf("notes = %s", got)
	}

	missing := script(t, "card", "on click\n  notify field \"Nope\"\nend click\n")
	_, err := newInterp(h).Dispatch(context.Background(), []*Script{missing}, nil, "click")
	wantErr(t, err, "card:2:10: no field named Nope")
}

// Computed part names (`button named x`) are resolved when they run.
func TestNamedParts(t *testing.T) {
	h := newHost()
	cells := []*fakeObj{h.addPart("button", "cell-1", Text("")), h.addPart("button", "cell-2", Text("")), h.addPart("button", "cell-3", Text(""))}
	h.addPart("field", "7", Number(1))

	s := script(t, "card", `
on click
  repeat for each n in [1, 2, 3]
    set button named ("cell-" & n) to n * 10
  end repeat
  set id to "cell-2"
  notify button named id
  notify field named 7
  notify text named "cell-1" is empty
end click
`)
	_, err := newInterp(h).Dispatch(context.Background(), []*Script{s}, nil, "click")
	if err == nil || !strings.Contains(err.Error(), "no text named cell-1") {
		t.Errorf("err = %v", err)
	}
	for i, c := range cells {
		if c.value != Number((i+1)*10) {
			t.Errorf("cell %d = %v", i+1, c.value)
		}
	}
	if got := strings.Join(h.notes, ","); got != "20,1" {
		t.Errorf("notes = %s", got)
	}

	for _, tt := range []struct{ src, err string }{
		{`notify button named ["a"]`, "card:2:23: a button's name must be text, got list"},
		{`notify button named empty`, "card:2:23: a button's name must be text, got empty"},
		{`notify button named ("cell-" & 9)`, "card:2:10: no button named cell-9"},
	} {
		s := script(t, "card", "on click\n  "+tt.src+"\nend click\n")
		_, err := newInterp(h).Dispatch(context.Background(), []*Script{s}, nil, "click")
		wantErr(t, err, tt.err)
	}
}

func TestRecordsAndDialogs(t *testing.T) {
	h := newHost()
	h.current.Set("status", Text("pending")).Set("amount", Number(700))
	h.answers = []string{"too high"}
	h.confirm = true

	s := script(t, "bg", `
on click
  set r to the current record
  if r.amount > 500 and the user.role is "manager" then
    set reason to ask "Why?"
    if confirm "Approve?" then
      set r.status to "approved"
      set r.note to reason
      save r
    end if
  end if
  set n to new record in "refunds"
  set n.amount to 1
  save n
  go to card "Done"
  go next
end click
`)
	h.addPart("card", "Done", Empty{})
	if _, err := newInterp(h).Dispatch(context.Background(), []*Script{s}, nil, "click"); err != nil {
		t.Fatal(err)
	}
	if h.current.Get("status") != Text("approved") || h.current.Get("note") != Text("too high") {
		t.Errorf("current record = %s", FormatText(h.current))
	}
	if len(h.saved) != 2 || h.saved[0] != h.current {
		t.Errorf("saved %d records; first is current: %v", len(h.saved), len(h.saved) > 0 && h.saved[0] == h.current)
	}
	if got := strings.Join(h.wentTo, ","); got != "to card \"Done\",next " {
		t.Errorf("went to %q", got)
	}

	h.cancel = true
	v, err := evalIn(t, h, "", `ask "Name?"`)
	if err != nil || show(v) != "empty" {
		t.Errorf("cancelled ask = %v, %v", v, err)
	}
}

func TestDataAndAI(t *testing.T) {
	h := newHost()
	v, err := evalIn(t, h, "set minimum to 100",
		`query "orders" where total > minimum order by createdAt desc limit 5 * 2`)
	if err != nil {
		t.Fatal(err)
	}
	if show(v) != `[{"id":1}]` || h.query.Background != "orders" || h.query.Limit != Number(10) {
		t.Errorf("query result %s, background %q, limit %v", show(v), h.query.Background, h.query.Limit)
	}
	// The host evaluates non-column parts of `where` through Eval.
	y := h.query.Where.(*ast.BinaryExpr).Y
	if m, err := h.query.Eval(y); err != nil || m != Number(100) {
		t.Errorf("Eval(minimum) = %v, %v", m, err)
	}

	if _, err := evalIn(t, h, "", `sql "select $1, $2" with [1, "a"]`); err != nil || len(h.sqlArgs) != 2 {
		t.Errorf("sql args = %v, %v", h.sqlArgs, err)
	}
	_, err = evalIn(t, h, "", `sql "select 1" with 1`)
	wantErr(t, err, "sql parameters must be a list")

	v, err = evalIn(t, h, "set id to 7", `request post "/refunds/" & id from "payments" with {amount: 5}`)
	if err != nil || show(v) != `{"id":"pay_1"}` {
		t.Fatalf("request = %v, %v", v, err)
	}
	if got := strings.Join(h.request, " "); got != `post /refunds/7 payments {"amount":5}` {
		t.Errorf("request args = %s", got)
	}
	_, err = evalIn(t, h, "", `request get 1 from "s"`)
	wantErr(t, err, "request path must be text, got number")

	h.aiAnswer = Text("high")
	v, err = evalIn(t, h, "", `ask ai "Risk?" with {a: 1} as one of ["low", "high"]`)
	if err != nil || show(v) != `"high"` {
		t.Errorf("ask ai = %v, %v", v, err)
	}
	h.aiAnswer = Text("extreme")
	_, err = evalIn(t, h, "", `ask ai "Risk?" as one of ["low", "high"]`)
	wantErr(t, err, `AI answer extreme does not match (one-of (list "low" "high"))`)
}

func TestUnsupportedHostIsCatchable(t *testing.T) {
	v, err := evalIn(t, BaseHost{}, "try\n  notify 1\ncatch err\n  return err.message\nend try", "0")
	if err != nil || show(v) != `"not supported here"` {
		t.Errorf("got %v, %v", v, err)
	}
}

func TestModules(t *testing.T) {
	var got map[string]Value
	email := &Module{Name: "email", Funcs: map[string]*Builtin{
		"send": {Name: "email.send", Fn: func(_ context.Context, _ []Value, named map[string]Value) (Value, error) {
			got = named
			return nil, nil
		}},
		"fail": {Name: "email.fail", Fn: func(context.Context, []Value, map[string]Value) (Value, error) {
			return nil, errors.New("smtp down")
		}},
	}}
	s := script(t, "test", `
function f
  email.send(to: "a@b.c", template: "hi")
  try
    email.fail()
  catch err
    return err.message
  end try
end f

function g
  return email.nope()
end g
`)
	ip := New(Options{Modules: map[string]*Module{"email": email}})
	v, err := ip.Call(context.Background(), []*Script{s}, "f")
	if err != nil || show(v) != `"email.fail: smtp down"` {
		t.Errorf("f = %v, %v", v, err)
	}
	if got["to"] != Text("a@b.c") || got["template"] != Text("hi") {
		t.Errorf("email.send got %v", got)
	}
	_, err = ip.Call(context.Background(), []*Script{s}, "g")
	wantErr(t, err, `email has no function "nope"`)
}

func TestGlobalsOverrideCore(t *testing.T) {
	ip := New(Options{Globals: map[string]*Builtin{
		"length": {Name: "length", Fn: func(context.Context, []Value, map[string]Value) (Value, error) {
			return Number(-1), nil
		}},
	}})
	s := script(t, "test", "function f\n  return length([1])\nend f\n")
	v, err := ip.Call(context.Background(), []*Script{s}, "f")
	if err != nil || v != Number(-1) {
		t.Errorf("got %v, %v", v, err)
	}
}

// TestGrammarExample runs the click handler from docs/patter-grammar.md §7
// end to end against the fake host.
func TestGrammarExample(t *testing.T) {
	f, errs := parser.ParseFile(mustRead(t, "../testdata/refund.pat"))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	s := NewScript("background Refund Request", f)

	h := newHost()
	approve := h.addPart("button", "Approve", Text("Approve"))
	h.current.Set("amount", Number(120)).Set("orderId", Number(9)).
		Set("customerEmail", Text("c@x.y")).Set("status", Text("pending"))
	h.confirm = true
	var sent map[string]Value
	ip := New(Options{Host: h, Modules: map[string]*Module{"email": {Name: "email", Funcs: map[string]*Builtin{
		"send": {Name: "email.send", Fn: func(_ context.Context, _ []Value, named map[string]Value) (Value, error) {
			sent = named
			return nil, nil
		}},
	}}}})

	if _, err := ip.Dispatch(context.Background(), []*Script{s}, approve, "click"); err != nil {
		t.Fatal(err)
	}
	if h.current.Get("status") != Text("approved") || h.current.Get("paymentRef") != Text("pay_1") {
		t.Errorf("record = %s", FormatText(h.current))
	}
	if sent["template"] != Text("refund-approved") {
		t.Errorf("email = %v", sent)
	}
	if got := strings.Join(h.notes, "|"); got != "Refund approved" {
		t.Errorf("notes = %s", got)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
