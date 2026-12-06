package check

import (
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/parser"
)

var (
	refunds = &Background{ID: "refunds", Name: "Refunds", Bound: true, Fields: []Field{
		{"id", "number"}, {"status", "text"}, {"amount", "number"}, {"customerEmail", "text"}, {"paid", "boolean"},
	}}
	summary = &Background{ID: "summary", Name: "Summary", Fields: []Field{{"title", "text"}}}
)

// fullEnv is a background script on the bound "refunds" background.
func fullEnv() *Env {
	return &Env{
		Parts: []Part{
			{Kind: "button", ID: "approve", Label: "Approve"},
			{Kind: "field", ID: "amount", Label: "Amount"},
			{Kind: "table", ID: "history"},
		},
		Cards:       []Object{{ID: "dashboard", Name: "Dashboard"}},
		Backgrounds: []*Background{refunds, summary},
		Record:      refunds,
		RecordKnown: true,
		Functions:   map[string]*ast.Def{},
		Globals:     []string{"length", "append"},
		Modules:     map[string][]string{"email": {"send"}},
		Sources:     map[string]string{"db": "postgres", "api": "rest"},
		Templates:   []string{"overdue-reminder", "thanks"},
	}
}

func run(t *testing.T, src string, env *Env) []string {
	t.Helper()
	f, errs := parser.ParseFile([]byte(src))
	if len(errs) > 0 {
		t.Fatalf("parse errors: %v", errs)
	}
	var out []string
	for _, d := range File(f, env) {
		out = append(out, d.String())
	}
	return out
}

// handler wraps body in `on t … end t`. Definitions after a "---" line
// follow the handler.
func handler(body string) string {
	main, extra, _ := strings.Cut(body, "\n---\n")
	return "on t\n" + main + "\nend t\n" + extra + "\n"
}

func TestDiagnostics(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string // "line:col: severity: message"
	}{
		// Variables.
		{"unset variable", "  notify x", []string{"2:10: error: x is not set"}},
		{"used before set", "  notify x\n  set x to 1", []string{"2:10: error: x is not set"}},
		{"self reference", "  set x to x + 1", []string{"2:12: error: x is not set"}},

		// Functions.
		{"unknown function", "  notify nope()", []string{`2:10: error: unknown function "nope"`}},
		{"email template", `  email.send(to: "a@example.com", template: "thanks")`, nil},
		{"unknown email template", `  email.send(to: "a@example.com", template: "overdue-remindr", data: {})`,
			[]string{`2:45: error: there is no email template "overdue-remindr" (emails/overdue-remindr.yaml); did you mean "overdue-reminder"?`}},
		{"computed email template", "  set t to \"x\"\n  email.send(to: \"a@example.com\", template: t)", nil},
		{"own function arity", "  notify f(1, 2)\n---\nfunction f a\n  return a\nend f", []string{"2:10: error: f takes 1 argument(s), got 2"}},
		{"unknown label", "  notify f(b: 1)\n---\nfunction f a\n  return a\nend f", []string{`2:12: error: f has no parameter named "b"`}},
		{"label repeats position", "  notify f(1, a: 2)\n---\nfunction f a\n  return a\nend f", []string{`2:15: error: f: parameter "a" is also given by position`}},
		{"unknown module function", "  email.post()", []string{`2:9: error: email has no function "post"`}},
		{"module function typo", "  email.sendd()", []string{`2:9: error: email has no function "sendd"; did you mean "send"?`}},

		// Parts and objects.
		{"unknown part", `  set button "Aprove".visible to false`, []string{`2:7: error: no button "Aprove" on this card or background; did you mean "Approve"?`}},
		{"part kind matters", `  notify button "Amount"`, []string{`2:10: error: no button "Amount" on this card or background`}},
		{"constant computed name", `  set button named ("Aprove").visible to false`, []string{`2:7: error: no button "Aprove" on this card or background; did you mean "Approve"?`}},
		{"computed name is not checked", "  set n to \"Ap\" & \"prove\"\n  notify button named n\n  notify button named (\"x\" & n)", nil},
		{"computed name must be text", `  notify button named [1]`, []string{`2:23: error: a button's name must be text, not a list`}},
		{"computed name from a module call", `  go to card named email.send(to: "a")`, []string{`2:20: error: email is a module, not a name; put a computed name in parentheses: card named (email.…)`}},
		{"computed name in parentheses", `  go to card named (email.send(to: "a"))`, nil},
		{"computed name uses variables", `  notify button named nope`, []string{`2:23: error: nope is not set`}},
		{"unknown card", `  go to card "Dashbord"`, []string{`2:9: error: no card "Dashbord" in this stack; did you mean "Dashboard"?`}},
		{"unknown background object", `  send x to background "Nope"`, []string{`2:13: error: no background "Nope" in this stack`}},

		// Backgrounds, queries and sources.
		{"unknown query background", `  set r to query "refund"`, []string{`2:18: error: no background "refund" in this stack; did you mean "refunds"?`}},
		{"query unbound background", `  set r to query "summary"`, []string{"2:18: error: `query` needs a background bound to a data source; summary is not"}},
		{"new record unbound", `  set r to new record in "summary"`, []string{"2:26: error: `new record in` needs a background bound to a data source; summary is not"}},
		{"order by unknown field", `  set r to query "refunds" order by when`, []string{`2:37: error: refunds has no field "when" to order by`}},
		{"where unknown name", `  set r to query "refunds" where stauts is 1`, []string{"2:34: error: stauts is not set"}},
		{"where ambiguous", "  set status to 1\n  set r to query \"refunds\" where status is status",
			[]string{"3:34: error: status is both a field of refunds and a variable; rename the variable"}},
		{"sql source kind", `  set r to sql "select 1" from "api"`, []string{"2:32: error: `sql` needs a postgres or sqlite source; api is rest"}},
		{"request source kind", `  set r to request get "/" from "db"`, []string{"2:33: error: `request` needs a rest source; db is postgres"}},
		{"unknown source", `  set r to sql "select 1" from "other"`, []string{`2:32: error: no data source "other" in this stack`}},

		// Record fields.
		{"current record field", "  notify the current record.stauts", []string{`2:29: error: refunds has no field "stauts"; did you mean status?`}},
		{"variable field", "  set r to the current record\n  notify r.customerEmial",
			[]string{`3:12: error: refunds has no field "customerEmial"; did you mean customerEmail?`}},
		{"new record field", "  set r to new record in \"refunds\"\n  set r.colour to 1\n  save r",
			[]string{`3:9: error: refunds has no field "colour"`}},
		{"loop variable field", "  repeat for each r in query \"refunds\"\n    notify r.nope\n  end repeat",
			[]string{`3:14: error: refunds has no field "nope"`}},
		{"loop over variable", "  set rows to query \"refunds\"\n  repeat for each r in rows\n    notify r.nope\n  end repeat",
			[]string{`4:14: error: refunds has no field "nope"`}},
		{"indexed query result", "  set rows to query \"refunds\"\n  notify rows[0].nope", []string{`3:18: error: refunds has no field "nope"`}},
		{"literal of wrong type", "  set r to the current record\n  set r.amount to \"lots\"\n  set r.paid to 1\n  save r",
			[]string{"3:19: error: field amount of refunds is number, not text", "4:17: error: field paid of refunds is boolean, not number"}},

		// Unsaved changes.
		{"never saved", "  set r to the current record\n  set r.status to \"x\"", []string{"3:7: warning: r is changed but never saved; add `save r`"}},
		{"current record never saved", "  set the current record.status to \"x\"",
			[]string{"2:7: warning: the current record is changed but never saved; add `save the current record`"}},

		// beforeSave stores changes to the record being saved; afterSave does not.
		{"afterSave changes unsaved", "  pass\n---\non afterSave\n  set r to the current record\n  set r.status to \"x\"\nend afterSave",
			[]string{"6:7: warning: r is changed but never saved; add `save r`"}},
		{"beforeSave other record unsaved", "  pass\n---\non beforeSave\n  set r to new record in \"refunds\"\n  set r.status to \"x\"\nend beforeSave",
			[]string{"6:7: warning: r is changed but never saved; add `save r`"}},

		// The current record where there is none.
		{"no current record", "  notify 1", nil},

		// Patter never converts types, so these are always wrong.
		{"is between kinds", `  notify "1" is 1`, []string{"2:10: warning: text is never equal to a number, so this is always false"}},
		{"is not between kinds", "  set n to 3\n  notify n is not \"3\"", []string{"3:10: warning: a number is never equal to text, so this is always true"}},
		{"field compared to other kind", "  set r to the current record\n  notify r.amount is \"5\"\n  notify r.paid is 1",
			[]string{"3:10: warning: a number is never equal to text, so this is always false", "4:10: warning: a boolean is never equal to a number, so this is always false"}},
		{"date compared to text", `  notify the date is "2026-11-28"`, []string{"2:10: warning: a date is never equal to text, so this is always false"}},
		{"number condition", "  set count to 3\n  if count then\n    pass\n  end if", []string{"3:6: error: `if` condition must be true or false, not a number"}},
		{"text field condition", "  set r to the current record\n  if r.status then\n    pass\n  end if", []string{"3:6: error: `if` condition must be true or false, not text"}},
		{"list while condition", "  set xs to [1]\n  repeat while xs\n    pass\n  end repeat", []string{"3:16: error: `repeat while` condition must be true or false, not a list"}},
		{"operands", "  notify 1 and true\n  notify not \"x\"", []string{"2:10: error: `and` operand must be true or false, not a number", "3:14: error: `not` operand must be true or false, not text"}},
		{"append result used", "  set xs to []\n  set xs to append(xs, 1)", []string{"3:13: warning: append adds to the list in place and returns nothing; call it on its own line"}},
		{"own function without return used", "  notify f()\n---\nfunction f\n  notify 1\nend f", []string{"2:10: warning: f returns nothing, since it has no `return` with a value"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := run(t, handler(tt.body), fullEnv())
			if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf("\ngot:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(tt.want, "\n  "))
			}
		})
	}
}

// TestNoFalsePositives lists correct code that must produce no diagnostics.
func TestNoFalsePositives(t *testing.T) {
	tests := []struct{ name, body string }{
		{"params loop and catch variables", "  repeat for each x in [1]\n    notify x\n  end repeat\n  try\n    pass\n  catch err\n    notify err.message\n  end try"},
		{"set in a branch, used after", "  if true then\n    set x to 1\n  else\n    set x to 2\n  end if\n  notify x"},
		{"globals and modules", "  set xs to []\n  append(xs, length(xs))\n  email.send(to: \"a\")"},
		{"own function with named args", "  notify f(1, b: 2)\n---\nfunction f a, b\n  return a + b\nend f"},
		{"parts by ID or label", `  set button "approve".enabled to field "Amount" > 0` + "\n" + `  set table "history" to []`},
		{"card by ID or name", `  go to card "dashboard"` + "\n" + `  go to card "Dashboard"` + "\n" + `  send x to background "Summary"`},
		{"query columns and variables", "  set minimum to 10\n  set r to query \"refunds\" where amount > minimum and status is \"x\" order by id desc"},
		{"known fields", "  set r to the current record\n  set r.status to \"approved\"\n  set r.amount to 5\n  save r"},
		{"saved via function", "  set r to the current record\n  set r.status to \"x\"\n  store(r)\n---\nfunction store rec\n  save rec\nend store"},
		{"saved via send", "  set r to the current record\n  set r.status to \"x\"\n  send store with r"},
		{"returned", "  pass\n---\nfunction make\n  set r to new record in \"refunds\"\n  set r.status to \"x\"\n  return r\nend make"},
		{"aliased then saved", "  set r to the current record\n  set r.status to \"x\"\n  set s to r\n  save s"},
		{"records with conflicting types are unchecked", "  set r to {a: 1}\n  set r to the current record\n  notify r.anything"},
		{"plain records unchecked", "  set r to {a: 1}\n  notify r.b"},
		{"non-literal assignment unchecked", "  set r to the current record\n  set r.amount to field \"Amount\"\n  save r"},
		{"variable called like a part kind", "  set field to 1\n  notify field"},
		{"beforeSave changes the record being saved", "  pass\n---\non beforeSave\n  set r to the current record\n  set r.status to \"checked\"\n  set the current record.amount to 1\nend beforeSave"},
		{"empty equals empty-like values", "  set r to the current record\n  notify r.amount is \"\"\n  notify r.status is []\n  notify \"\" is {}\n  notify 1 is empty"},
		{"same kinds and unknowns", "  set n to 1\n  notify n is 2\n  notify field \"Amount\" is \"x\"\n  notify the target is button \"Approve\""},
		{"conflicting assignments are unknown", "  set x to 1\n  set x to \"a\"\n  if x then\n    pass\n  end if"},
		{"boolean conditions", "  set r to the current record\n  if r.paid and length([]) > 0 or not (r.status is \"x\") then\n    pass\n  end if"},
		{"loop and parameter values unknown", "  repeat for each x in [1]\n    if x then\n      pass\n    end if\n  end repeat\n---\nfunction f a\n  if a then\n    return 1\n  end if\n  return 2\nend f"},
		{"function with return used", "  notify f()\n  g()\n---\nfunction f\n  return 1\nend f\nfunction g\n  notify 1\nend g"},
		{"append shadowed by own function", "  set xs to append([], 1)\n---\nfunction append a, b\n  return [b]\nend append"},
		{"empty parameter compared to empty-like", "  pass\n---\nfunction f n: number\n  return n is \"\"\nend f"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := run(t, handler(tt.body), fullEnv()); len(got) > 0 {
				t.Errorf("unexpected diagnostics:\n  %s", strings.Join(got, "\n  "))
			}
		})
	}
}

// TestUnknownEnv checks that nil parts of the Env are not checked.
func TestUnknownEnv(t *testing.T) {
	src := handler(`  set b to button "Anything"
  go to card "Anywhere"
  set r to query "whatever" where whatever is 1
  set n to new record in "whatever"
  set s to sql "x" from "whatever"
  email.send()
  notify anyFunction()
  set c to the current record
  notify c.anything`)
	if got := run(t, src, &Env{}); len(got) > 0 {
		t.Errorf("unexpected diagnostics with an empty Env:\n  %s", strings.Join(got, "\n  "))
	}
}

func TestEnvFunctions(t *testing.T) {
	outer, _ := parser.ParseFile([]byte("function helper a\n  return a\nend helper\n"))
	env := fullEnv()
	env.Functions = map[string]*ast.Def{"helper": outer.Defs[0]}
	got := run(t, handler("  notify helper(1)\n  notify helper(1, 2)"), env)
	if strings.Join(got, "|") != "3:10: error: helper takes 1 argument(s), got 2" {
		t.Errorf("got %v", got)
	}
}

func TestNoCurrentRecord(t *testing.T) {
	env := fullEnv()
	env.Record = nil // e.g. a card script
	got := run(t, handler("  notify the current record"), env)
	if len(got) != 1 || !strings.Contains(got[0], "there is no current record here") {
		t.Errorf("got %v", got)
	}
}

func TestSuggest(t *testing.T) {
	cands := []string{"status", "customerEmail", "amount"}
	for name, want := range map[string]string{
		"stauts":        "status",
		"Status":        "status",
		"customerEmial": "customerEmail",
		"amont":         "amount",
		"x":             "",
		"zzzzzz":        "",
	} {
		if got := suggest(name, cands); got != want {
			t.Errorf("suggest(%q) = %q, want %q", name, got, want)
		}
	}
	if distance("kitten", "sitting") != 3 || distance("", "abc") != 3 || distance("é", "e") != 1 {
		t.Error("distance is wrong")
	}
}
