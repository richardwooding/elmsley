package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/stdlib"
	"github.com/richardwooding/elmsley/internal/stack"
)

type fakeClient struct {
	notes   []string
	answers []string
	confirm bool
	asked   []string
}

func (c *fakeClient) Notify(_ context.Context, msg string) error {
	c.notes = append(c.notes, msg)
	return nil
}

func (c *fakeClient) Ask(_ context.Context, prompt string) (string, bool, error) {
	c.asked = append(c.asked, prompt)
	if len(c.answers) == 0 {
		return "", false, nil
	}
	a := c.answers[0]
	c.answers = c.answers[1:]
	return a, true, nil
}

func (c *fakeClient) Confirm(_ context.Context, prompt string) (bool, error) {
	c.asked = append(c.asked, prompt)
	return c.confirm, nil
}

var ctx = context.Background()

func manager() *interp.Record {
	return interp.NewRecord().Set("name", interp.Text("Ada")).Set("email", interp.Text("ada@x.y")).Set("role", interp.Text("manager"))
}

func loadExample(t *testing.T) *Runtime {
	t.Helper()
	s, err := stack.Load("../../examples/refunds")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := New(s, NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func view(t *testing.T, s *Session) *View {
	t.Helper()
	v, err := s.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func partView(t *testing.T, v *View, id string) PartView {
	t.Helper()
	for _, p := range v.Parts {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("no part %q in view", id)
	return PartView{}
}

func ids(t *testing.T, value any) string {
	t.Helper()
	b, _ := json.Marshal(value)
	var rows []map[string]any
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatalf("not a list of records: %s", b)
	}
	var out []string
	for _, r := range rows {
		out = append(out, strings.TrimSuffix(strings.TrimSuffix(jsonText(r["id"]), ".0"), ".00"))
	}
	return strings.Join(out, ",")
}

func jsonText(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestDashboard(t *testing.T) {
	rt := loadExample(t)
	s, err := rt.NewSession(ctx, &fakeClient{}, manager())
	if err != nil {
		t.Fatal(err)
	}
	v := view(t, s)
	if v.Kind != "card" || v.Title != "Dashboard" || v.Stack != "Refunds" || v.Position != 1 || v.Count != 1 {
		t.Errorf("view = %+v", v)
	}
	if len(v.Nav) != 2 || v.Nav[0] != (NavItem{ID: "dashboard", Name: "Dashboard", Kind: "card", Current: true}) ||
		v.Nav[1] != (NavItem{ID: "refund-request", Name: "Refund Request", Kind: "records"}) {
		t.Errorf("nav = %+v", v.Nav)
	}
	if got := partView(t, v, "title").Value; got != "Refunds awaiting review" {
		t.Errorf("title = %v", got)
	}
	// openCard sent refresh, which queried pending refunds newest first.
	pending := partView(t, v, "pending")
	if got := ids(t, pending.Value); got != "4,2,1" {
		t.Errorf("pending = %s", got)
	}
	if strings.Join(pending.Columns, ",") != "id,customerId,customerEmail,orderId,amount,status,reason,paymentRef,approvedBy,createdAt" {
		t.Errorf("columns = %v", pending.Columns)
	}

	// The refresh button's script sends refresh to the current card.
	if err := s.Event(ctx, "refresh", "click"); err != nil {
		t.Fatal(err)
	}

	// The table's script handles click, so its rows can be clicked; clicking
	// one opens that refund.
	if !pending.RowClicks {
		t.Error("pending refunds should have clickable rows")
	}
	if err := s.ClickRow(ctx, "pending", 3); err == nil || err.Error() != `table "Pending refunds" has no row 4` {
		t.Errorf("clicking past the last row: %v", err)
	}
	if err := s.ClickRow(ctx, "refresh", 0); err == nil || err.Error() != `no table "refresh" here` {
		t.Errorf("clicking a row of a button: %v", err)
	}
	if err := s.ClickRow(ctx, "pending", 1); err != nil {
		t.Fatal(err)
	}
	v = view(t, s)
	if v.Kind != "record" || v.Title != "Refund Request" || v.Position != 2 || partView(t, v, "amount").Value != 640.0 {
		t.Errorf("after clicking refund 2: %+v", v)
	}
	if partView(t, v, "history").RowClicks {
		t.Error("a table without a click handler should not have clickable rows")
	}
}

func TestRecords(t *testing.T) {
	rt := loadExample(t)
	c := &fakeClient{}
	s, _ := rt.NewSession(ctx, c, manager())
	if err := s.GoToCard(ctx, "refund-request"); err != nil {
		t.Fatal(err)
	}
	v := view(t, s)
	if v.Kind != "record" || v.Title != "Refund Request" || v.Position != 1 || v.Count != 4 || v.Dirty {
		t.Errorf("view = %+v", v)
	}
	amount := partView(t, v, "amount")
	if amount.Value != 120.0 || amount.Field.Type != "number" {
		t.Errorf("amount = %+v", amount)
	}
	if st := partView(t, v, "status"); st.Field == nil || strings.Join(st.Field.Enum, ",") != "pending,approved,rejected" {
		t.Errorf("status = %+v", st)
	}
	// openCard filled the history with this customer's other refunds.
	if got := ids(t, partView(t, v, "history").Value); got != "4" {
		t.Errorf("history = %s", got)
	}
	if !partView(t, v, "approve").Enabled {
		t.Error("approve should be enabled for a pending refund")
	}

	nav := func(dir ast.GoDir, want int) {
		t.Helper()
		if err := s.Navigate(ctx, dir); err != nil {
			t.Fatal(err)
		}
		if got := view(t, s).Position; got != want {
			t.Errorf("after go %s: position %d, want %d", dir, got, want)
		}
	}
	nav(ast.GoNext, 2)
	nav(ast.GoPrevious, 1)
	nav(ast.GoPrevious, 4) // wraps
	nav(ast.GoNext, 1)     // wraps
	nav(ast.GoLast, 4)
	nav(ast.GoFirst, 1)

	// Record 3 is approved, so openCard disables Approve.
	nav(ast.GoNext, 2)
	nav(ast.GoNext, 3)
	if partView(t, view(t, s), "approve").Enabled {
		t.Error("approve should be disabled for an approved refund")
	}
}

func TestEditing(t *testing.T) {
	rt := loadExample(t)
	s, _ := rt.NewSession(ctx, &fakeClient{}, manager())
	s.GoToCard(ctx, "refund-request")

	if err := s.Change(ctx, "amount", "150"); err != nil {
		t.Fatal(err)
	}
	v := view(t, s)
	if !v.Dirty || partView(t, v, "amount").Value != 150.0 {
		t.Errorf("after change: dirty=%v amount=%v", v.Dirty, partView(t, v, "amount").Value)
	}
	if err := s.Change(ctx, "amount", "lots"); err == nil || err.Error() != "amount must be a number" {
		t.Errorf("bad number: %v", err)
	}
	s.RevertRecord(ctx)
	if v := view(t, s); v.Dirty || partView(t, v, "amount").Value != 120.0 {
		t.Errorf("after revert: %+v", v)
	}

	s.Change(ctx, "reason", "Updated reason")
	if err := s.SaveRecord(ctx); err != nil {
		t.Fatal(err)
	}
	if view(t, s).Dirty {
		t.Error("dirty after save")
	}
	stored, _ := rt.Store.Get(ctx, rt.Stack().Background("refund-request"), interp.Number(1))
	if stored.Get("reason") != interp.Text("Updated reason") {
		t.Errorf("stored reason = %v", stored.Get("reason"))
	}

	// Navigating away discards unsaved changes.
	s.Change(ctx, "reason", "never saved")
	s.Navigate(ctx, ast.GoNext)
	s.Navigate(ctx, ast.GoPrevious)
	if got := partView(t, view(t, s), "reason").Value; got != "Updated reason" {
		t.Errorf("reason = %v", got)
	}
}

func TestRejectFlow(t *testing.T) {
	rt := loadExample(t)
	c := &fakeClient{answers: []string{"Customer withdrew request"}}
	s, _ := rt.NewSession(ctx, c, manager())
	s.GoToCard(ctx, "refund-request")
	s.Navigate(ctx, ast.GoNext) // refund 2

	if err := s.Event(ctx, "reject", "click"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.asked, "|") != "Why is this refund rejected?" || strings.Join(c.notes, "|") != "Refund rejected" {
		t.Errorf("asked %v, notes %v", c.asked, c.notes)
	}
	stored, _ := rt.Store.Get(ctx, rt.Stack().Background("refund-request"), interp.Number(2))
	if stored.Get("status") != interp.Text("rejected") || stored.Get("reason") != interp.Text("Customer withdrew request") {
		t.Errorf("stored = %s", interp.FormatText(stored))
	}
	if view(t, s).Dirty {
		t.Error("dirty after the script saved")
	}
}

func TestApproveWithoutPayments(t *testing.T) {
	// The approve handler calls the payments REST source, which arrives in
	// M3; the handler catches the error and reports it.
	rt := loadExample(t)
	c := &fakeClient{confirm: true}
	s, _ := rt.NewSession(ctx, c, manager())
	s.GoToCard(ctx, "refund-request")
	if err := s.Event(ctx, "approve", "click"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.notes, "|") != "Payment failed: request needs live data sources; run with --data live" {
		t.Errorf("notes = %v", c.notes)
	}
}

// fakePayments answers the payments source's POST /refunds.
type fakePayments struct{}

func (fakePayments) SQL(context.Context, string, string, []interp.Value) (*interp.List, error) {
	return nil, errors.New("no sql")
}

func (fakePayments) Request(_ context.Context, source, method, path string, _ interp.Value) (interp.Value, error) {
	if source != "payments" || method != "post" || path != "/refunds" {
		return nil, fmt.Errorf("unexpected request %s %s %s", source, method, path)
	}
	return interp.NewRecord().Set("id", interp.Text("pay_1")), nil
}

type fakeMailer struct {
	sent []stdlib.Message
	err  error
}

func (m *fakeMailer) Send(_ context.Context, msg stdlib.Message) error {
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, msg)
	return nil
}

func TestApproveSendsEmail(t *testing.T) {
	tests := []struct {
		name   string
		mailer *fakeMailer
		notes  string
		sent   string
	}{
		{"sent", &fakeMailer{}, "Refund approved",
			"[<ada@example.com>] Your refund has been approved: We have approved a refund of 120.00 for order 5001."},
		{"email fails after saving", &fakeMailer{err: errors.New("connection refused")},
			"Refund approved, but emailing the customer failed: email.send: connection refused", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := loadExample(t)
			rt.Sources, rt.Mailer = fakePayments{}, tt.mailer
			c := &fakeClient{confirm: true}
			s, _ := rt.NewSession(ctx, c, manager())
			s.GoToCard(ctx, "refund-request")
			if err := s.Event(ctx, "approve", "click"); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(c.notes, "|"); got != tt.notes {
				t.Errorf("notes = %s", got)
			}
			var sent []string
			for _, m := range tt.mailer.sent {
				sent = append(sent, fmt.Sprintf("%v %s: %s", m.To, m.Subject, m.Body))
			}
			if got := strings.Join(sent, "|"); got != tt.sent {
				t.Errorf("sent = %s", got)
			}
			stored, _ := rt.Store.Get(ctx, rt.Stack().Background("refund-request"), interp.Number(1))
			if stored.Get("status") != interp.Text("approved") {
				t.Errorf("status = %v", stored.Get("status"))
			}
		})
	}
}

// Events come from outside (a browser, an agent), so a part a person could
// not use is refused, not only drawn disabled.
func TestDisabledPartsRefuseEvents(t *testing.T) {
	rt := loadExample(t)
	c := &fakeClient{confirm: true}
	s, _ := rt.NewSession(ctx, c, manager())
	if err := s.GoToRecord(ctx, "refund-request", interp.Number(3)); err != nil { // approved, so Approve is disabled
		t.Fatal(err)
	}
	if err := s.Event(ctx, "approve", "click"); err == nil || err.Error() != `the button "Approve" is disabled here` {
		t.Errorf("click on disabled button: %v", err)
	}
	if len(c.asked) != 0 {
		t.Errorf("the script ran: asked %v", c.asked)
	}
	if err := s.GoToRecord(ctx, "refund-request", interp.Number(99)); err == nil || err.Error() != "there is no Refund Request with id 99" {
		t.Errorf("missing record: %v", err)
	}
}

func TestBeforeSaveCanVeto(t *testing.T) {
	rt := loadExample(t)
	s, _ := rt.NewSession(ctx, &fakeClient{}, manager())
	s.GoToCard(ctx, "refund-request")
	s.Change(ctx, "status", "approved") // no payment reference
	err := s.SaveRecord(ctx)
	if err == nil || !strings.Contains(err.Error(), "Approved refunds need a payment reference") {
		t.Fatalf("got %v", err)
	}
	if !view(t, s).Dirty {
		t.Error("a vetoed save should leave the record dirty")
	}
}

func TestNewAndDelete(t *testing.T) {
	rt := loadExample(t)
	s, _ := rt.NewSession(ctx, &fakeClient{}, manager())
	s.GoToCard(ctx, "refund-request")

	if err := s.NewRecordHere(ctx); err != nil {
		t.Fatal(err)
	}
	v := view(t, s)
	if !v.New || v.Position != 0 || v.Count != 4 || partView(t, v, "amount").Value != nil {
		t.Errorf("new record view = %+v", v)
	}
	s.Change(ctx, "amount", "33")
	if err := s.SaveRecord(ctx); err != nil {
		t.Fatal(err)
	}
	v = view(t, s)
	if v.New || v.Position != 5 || v.Count != 5 {
		t.Errorf("after save: %+v", v)
	}

	if err := s.DeleteRecordHere(ctx); err != nil {
		t.Fatal(err)
	}
	v = view(t, s)
	if v.Count != 4 || v.Position != 4 || partView(t, v, "amount").Value != 89.0 {
		t.Errorf("after delete: position %d of %d, amount %v", v.Position, v.Count, partView(t, v, "amount").Value)
	}

	// On a card there is no record to make or delete.
	s.GoToCard(ctx, "dashboard")
	if err := s.NewRecordHere(ctx); err == nil {
		t.Error("NewRecordHere on a card should fail")
	}
	if err := s.DeleteRecordHere(ctx); err == nil {
		t.Error("DeleteRecordHere on a card should fail")
	}
	if err := s.SaveRecord(ctx); err == nil {
		t.Error("SaveRecord on a card should fail")
	}
}

// writeStack builds a stack from files for focused tests.
func writeStack(t *testing.T, files map[string]string) *Runtime {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := New(s, NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func TestScriptsAndParts(t *testing.T) {
	rt := writeStack(t, map[string]string{
		"stack.yaml": "name: S\nstart: one\n",
		"stack.pat":  "on openStack\n  notify \"stack opened\"\nend openStack\n",
		"cards/one/card.yaml": "name: One\nparts:\n" +
			"  - id: go\n    kind: button\n    label: Go\n    row: 1\n" +
			"  - id: note\n    kind: field\n    label: Note\n    row: 2\n",
		"cards/one/card.pat": `on openCard
  notify "open " & the current card.name
end openCard

on closeCard
  notify "close " & the current card.name
end closeCard

on change
  notify "changed " & the target.id & " to " & field "Note"
end change
`,
		"cards/one/parts/go.pat": `on click
  set button "Go".visible to false
  set button "Go".label to "Gone"
  set field "Note" to "hello"
  notify button "Go".enabled
  go to card "Two"
end click
`,
		"cards/two/card.yaml": "name: Two\n",
		"cards/two/card.pat": `on openCard
  notify "open " & the current card.name & " in " & the current stack.name
  try
    set button "Nope".visible to true
  catch err
    notify err.message
  end try
end openCard
`,
	})
	c := &fakeClient{}
	s, err := rt.NewSession(ctx, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Change(ctx, "note", "typed"); err != nil {
		t.Fatal(err)
	}
	if err := s.Event(ctx, "go", "click"); err != nil {
		t.Fatal(err)
	}
	want := "stack opened|open One|changed note to typed|true|close One|open Two in S|no button \"Nope\" on this card"
	if got := strings.Join(c.notes, "|"); got != want {
		t.Errorf("notes:\n%s\nwant:\n%s", got, want)
	}
	if v := view(t, s); v.Title != "Two" || v.Position != 2 || v.Count != 2 {
		t.Errorf("view = %+v", v)
	}
	// Part state belongs to its card and survives navigation.
	s.Navigate(ctx, ast.GoNext) // wraps to One
	v := view(t, s)
	goView := partView(t, v, "go")
	if goView.Visible || goView.Label != "Gone" || partView(t, v, "note").Value != "hello" {
		t.Errorf("one = %+v", v.Parts)
	}

	if err := s.Event(ctx, "missing", "click"); err == nil {
		t.Error("event on a missing part should fail")
	}
	if err := s.Change(ctx, "missing", 1); err == nil {
		t.Error("change on a missing part should fail")
	}
	if err := s.GoToCard(ctx, "missing"); err == nil {
		t.Error("going to a missing card should fail")
	}
}

func TestStart(t *testing.T) {
	bound := "name: B\nsource: db\ntable: t\nkey: id\nfields:\n  - name: id\n    type: number\n"
	tests := []struct {
		name  string
		files map[string]string
		kind  string
		title string
	}{
		{"first card when no start", map[string]string{"stack.yaml": "name: S\n", "cards/b/card.yaml": "name: B\n", "cards/a/card.yaml": "name: A\n"}, "card", "A"},
		{"bound background start", map[string]string{"stack.yaml": "name: S\nstart: b\nsources:\n  db:\n    kind: postgres\n", "backgrounds/b/background.yaml": bound, "seed/b.yaml": "- id: 1\n"}, "record", "B"},
		{"first bound background", map[string]string{"stack.yaml": "name: S\nsources:\n  db:\n    kind: postgres\n", "backgrounds/b/background.yaml": bound}, "record", "B"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := writeStack(t, tt.files)
			s, err := rt.NewSession(ctx, &fakeClient{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if v := view(t, s); v.Kind != tt.kind || v.Title != tt.title {
				t.Errorf("view = %+v", v)
			}
		})
	}

	rt := writeStack(t, map[string]string{"stack.yaml": "name: S\n"})
	if _, err := rt.NewSession(ctx, &fakeClient{}, nil); err != ErrNothingToShow {
		t.Errorf("empty stack: %v", err)
	}
}

func TestEmptyBackground(t *testing.T) {
	rt := writeStack(t, map[string]string{
		"stack.yaml": "name: S\nsources:\n  db:\n    kind: postgres\n",
		"backgrounds/b/background.yaml": "name: B\nsource: db\ntable: t\nkey: id\nfields:\n  - name: id\n    type: number\n  - name: n\n    type: text\n" +
			"parts:\n  - id: n\n    kind: field\n    bind: n\n    row: 1\n",
	})
	s, _ := rt.NewSession(ctx, &fakeClient{}, nil)
	v := view(t, s)
	if !v.None || v.Count != 0 || partView(t, v, "n").Enabled {
		t.Errorf("view = %+v", v)
	}
	if err := s.Navigate(ctx, ast.GoNext); err != nil {
		t.Fatal(err)
	}
	if err := s.NewRecordHere(ctx); err != nil {
		t.Fatal(err)
	}
	s.Change(ctx, "n", "first")
	if err := s.SaveRecord(ctx); err != nil {
		t.Fatal(err)
	}
	if v := view(t, s); v.None || v.Count != 1 || v.Position != 1 {
		t.Errorf("view = %+v", v)
	}
	s.DeleteRecordHere(ctx)
	if v := view(t, s); !v.None || v.Count != 0 {
		t.Errorf("after delete: %+v", v)
	}
}

func TestObjectsFromScripts(t *testing.T) {
	rt := writeStack(t, map[string]string{
		"stack.yaml": "name: Shop\nstart: list\nsources:\n  db:\n    kind: postgres\n",
		"stack.pat":  "on ping\n  notify \"stack got ping\"\nend ping\n",
		"backgrounds/item/background.yaml": "name: Item\nsource: db\ntable: items\nkey: id\nfields:\n" +
			"  - name: id\n    type: number\n  - name: title\n    type: text\n" +
			"parts:\n  - id: title\n    kind: field\n    label: Title\n    bind: title\n    row: 1\n",
		"backgrounds/item/background.pat": "on ping\n  notify \"background got ping\"\nend ping\n",
		"seed/item.yaml":                  "- id: 1\n  title: Pen\n- id: 2\n  title: Ink\n",
		"cards/list/card.yaml":            "name: List\nparts:\n  - id: b\n    kind: button\n    label: B\n    row: 1\n",
		"cards/list/card.pat": `on run
  notify the current card.name & "/" & the current card.id & "/" & the current stack.name
  notify the current background is empty
  notify the user.name
  send ping to background "Item"
  send ping to the current stack
  set n to new record in "item"
  set n.title to "Paper"
  save n
  notify "saved " & n.id
  set old to query "item" where title is "Pen"
  delete old[0]
  notify length(query "item")
  try
    set button "B".visible to "yes"
  catch err
    notify err.message
  end try
  try
    set button "B".id to "x"
  catch err
    notify err.message
  end try
  try
    notify button "B".colour
  catch err
    notify err.message
  end try
  try
    set the current card.name to "x"
  catch err
    notify err.message
  end try
  try
    notify the current card.colour
  catch err
    notify err.message
  end try
  notify button "B".kind & " " & button "B".id & " " & button "B".value
  set button "B".value to "v"
  go to n
end run
`,
		"backgrounds/item/parts/title.pat": `on change
  notify "title is now " & the target.value
end change
`,
	})
	c := &fakeClient{}
	s, err := rt.NewSession(ctx, c, interp.NewRecord().Set("name", interp.Text("Ada")))
	if err != nil {
		t.Fatal(err)
	}
	// A card handler can be run like an event on the card itself.
	if err := s.send(ctx, s.locationChain(""), nil, "run"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"List/list/Shop", "true", "Ada", "background got ping", "stack got ping", "saved 3", "2",
		"visible must be true or false, got text", "id cannot be changed", `a button has no property "colour"`,
		"a card's properties cannot be changed", `a card has no property "colour"`, "button b ",
	}
	if got := strings.Join(c.notes, "|"); got != strings.Join(want, "|") {
		t.Errorf("notes:\n%s\nwant:\n%s", got, strings.Join(want, "|"))
	}
	// `go to n` moved to the saved record.
	v := view(t, s)
	if v.Kind != "record" || partView(t, v, "title").Value != "Paper" {
		t.Fatalf("view = %+v", v)
	}
	c.notes = nil
	s.Change(ctx, "title", "Paper!")
	if strings.Join(c.notes, "|") != "title is now Paper!" {
		t.Errorf("notes = %v", c.notes)
	}

	// On a record, the current card is the record's card.
	card, _ := s.BuiltIn(ctx, ast.CurrentCard)
	if card.(interp.Object).ID() != "item:3" {
		t.Errorf("record card ID = %s", card.(interp.Object).ID())
	}
	bgObj, _ := s.BuiltIn(ctx, ast.CurrentBackground)
	if bgObj.(interp.Object).Kind() != "background" {
		t.Error("current background")
	}
	if _, err := s.BuiltIn(ctx, ast.Date); err == nil {
		t.Error("date is the interpreter's job")
	}
	if v, _ := bgObj.(interp.Object).GetValue(ctx); v != (interp.Empty{}) {
		t.Error("objects have no value")
	}
	if err := bgObj.(interp.Object).SetValue(ctx, interp.Number(1)); err == nil {
		t.Error("setting an object's value should fail")
	}
	if _, err := s.Part(ctx, "card", "nope"); err == nil {
		t.Error("missing card")
	}
	if _, err := s.Part(ctx, "background", "nope"); err == nil {
		t.Error("missing background")
	}
	if err := s.Go(ctx, ast.GoTo, interp.NewRecord()); err == nil {
		t.Error("go to a record without a background should fail")
	}
	if err := s.Go(ctx, ast.GoTo, interp.Number(1)); err == nil {
		t.Error("go to a number should fail")
	}
	unsaved, _ := s.NewRecord(ctx, "item")
	if err := s.Go(ctx, ast.GoTo, unsaved); err == nil || !strings.Contains(err.Error(), "not been saved") {
		t.Errorf("go to unsaved: %v", err)
	}
	if _, err := s.NewRecord(ctx, "nope"); err == nil {
		t.Error("new record in a missing background")
	}
	if _, err := s.Query(ctx, &interp.Query{Background: "nope"}); err == nil {
		t.Error("query of a missing background")
	}
	if err := s.Save(ctx, interp.NewRecord()); err == nil {
		t.Error("saving a plain record should fail")
	}
	if err := s.Delete(ctx, interp.NewRecord()); err == nil {
		t.Error("deleting a plain record should fail")
	}
	if _, err := s.Chain(ctx, &fakeObject{}); err == nil {
		t.Error("chain for an unknown object should fail")
	}
}

type fakeObject struct{ interp.Object }

func (fakeObject) TypeName() string { return "thing" }

// While beforeSave and afterSave run, the current record is the record
// being saved, not the one on screen (#23).
func TestSaveHandlersSeeTheSavedRecord(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"stack.yaml":                       "name: S\nstart: home\nsources:\n  db:\n    kind: postgres\n",
		"backgrounds/task/background.yaml": "name: Task\nsource: db\ntable: tasks\nkey: id\nfields:\n  - name: id\n    type: number\n  - name: title\n    type: text\n",
		"backgrounds/task/background.pat": "on beforeSave\n  if the current record.title is empty then\n    throw \"title is required\"\n  end if\n" +
			"  set the current record.title to the current record.title & \"!\"\nend beforeSave\n\n" +
			"on afterSave\n  notify \"saved task \" & the current record.title\nend afterSave\n",
		"backgrounds/note/background.yaml": "name: Note\nsource: db\ntable: notes\nkey: id\nfields:\n  - name: id\n    type: number\n  - name: body\n    type: text\n" +
			"parts:\n  - id: to-task\n    kind: button\n    label: To task\n    row: 1\n",
		"backgrounds/note/parts/to-task.pat": "on click\n  set t to new record in \"task\"\n  set t.title to the current record.body\n  save t\n  notify \"on screen: \" & the current record.body\nend click\n",
		"seed/note.yaml":                     "- id: 1\n  body: Ship it\n",
		"cards/home/card.yaml":               "name: Home\nparts:\n  - id: add\n    kind: button\n    label: Add\n    row: 1\n",
		"cards/home/parts/add.pat":           "on click\n  set t to new record in \"task\"\n  set t.title to \"Write tests\"\n  save t\nend click\n",
	}
	for rel, body := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := New(s, NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	c := &fakeClient{}
	sess, err := rt.NewSession(ctx, c, manager())
	if err != nil {
		t.Fatal(err)
	}

	// From a card, where nothing is on screen.
	if err := sess.Event(ctx, "add", "click"); err != nil {
		t.Fatalf("save from a card: %v", err)
	}
	// From a record of another background.
	if err := sess.GoToRecord(ctx, "note", interp.Number(1)); err != nil {
		t.Fatal(err)
	}
	if err := sess.Event(ctx, "to-task", "click"); err != nil {
		t.Fatalf("save from another background: %v", err)
	}
	if got := strings.Join(c.notes, "|"); got != "saved task Write tests!|saved task Ship it!|on screen: Ship it" {
		t.Errorf("notes = %s", got)
	}
	// beforeSave's change to the record was stored.
	rows, err := rt.Store.List(ctx, rt.Stack().Background("task"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := interp.FormatText(rows); !strings.Contains(got, `"title":"Write tests!"`) || !strings.Contains(got, `"title":"Ship it!"`) {
		t.Errorf("stored tasks = %s", got)
	}
}

// Scripts read and change a button's or text part's tone (issue #44).
func TestTones(t *testing.T) {
	rt := writeStack(t, map[string]string{
		"stack.yaml": "name: S\n",
		"cards/one/card.yaml": "name: One\nparts:\n" +
			"  - id: go\n    kind: button\n    label: Go\n    row: 1\n    props: {tone: primary}\n" +
			"  - id: note\n    kind: text\n    row: 2\n" +
			"  - id: pic\n    kind: image\n    row: 3\n",
		"cards/one/parts/go.pat": `on click
  notify button "Go".tone & " " & text "note".tone
  set button "Go".tone to "danger"
  set text "note".tone to "warning"
  try
    set text "note".tone to "loud"
  catch err
    notify err.message
  end try
  try
    set image "pic".tone to "info"
  catch err
    notify err.message
  end try
end click
`,
	})
	c := &fakeClient{}
	s, err := rt.NewSession(ctx, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Event(ctx, "go", "click"); err != nil {
		t.Fatal(err)
	}
	want := `primary default|a text's tone must be one of default, info, success, warning, danger|an image has no property "tone"`
	if got := strings.Join(c.notes, "|"); got != want {
		t.Errorf("notes:\n%s\nwant:\n%s", got, want)
	}
	v := view(t, s)
	if tone := partView(t, v, "go").Props["tone"]; tone != "danger" {
		t.Errorf("button tone = %v", tone)
	}
	if tone := partView(t, v, "note").Props["tone"]; tone != "warning" {
		t.Errorf("text tone = %v", tone)
	}
}

// Search finds records by key or text, ignoring case, and cards by name
// (issue #52).
func TestSearch(t *testing.T) {
	rt := loadExample(t)
	s, err := rt.NewSession(ctx, &fakeClient{}, manager())
	if err != nil {
		t.Fatal(err)
	}
	show := func(ms []Match) string {
		var out []string
		for _, m := range ms {
			out = append(out, m.Card+"/"+m.Key+" "+m.Title+" ("+m.Detail+")")
		}
		return strings.Join(out, " | ")
	}
	for _, tt := range []struct {
		text string
		want string
	}{
		{"GRACE", "refund-request/2 Refund Request 2 (Customer email: grace@example.com)"},
		{"3", "refund-request/3 Refund Request 3 (edsger@example.com)"},
		{"dash", "dashboard/ Dashboard (Card)"},
		{"  ", ""},
		{"nothing like it", ""},
	} {
		ms, err := s.Search(ctx, tt.text, 10)
		if err != nil {
			t.Fatal(err)
		}
		if got := show(ms); got != tt.want {
			t.Errorf("search %q:\ngot  %s\nwant %s", tt.text, got, tt.want)
		}
	}
	if ms, _ := s.Search(ctx, "example.com", 2); len(ms) != 2 {
		t.Errorf("limit 2 gave %d", len(ms))
	}
}
