package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/stdlib"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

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

type fakeMailer struct{ sent []stdlib.Message }

func (m *fakeMailer) Send(_ context.Context, msg stdlib.Message) error {
	m.sent = append(m.sent, msg)
	return nil
}

// world is the refunds example with payments and email, served to an
// agent acting as user.
type world struct {
	rt     *runtime.Runtime
	mailer *fakeMailer
	call   func(name string, args any) string
}

func newWorld(t *testing.T, role string) *world {
	t.Helper()
	rt := loadExample(t)
	m := &fakeMailer{}
	rt.Sources, rt.Mailer = fakePayments{}, m
	srv, err := NewServer(rt, Options{User: interp.NewRecord().Set("name", interp.Text("bot")).Set("role", interp.Text(role)).Set("email", interp.Text("bot@example.com"))})
	if err != nil {
		t.Fatal(err)
	}
	cs := connectServer(t, srv)
	return &world{rt: rt, mailer: m, call: func(name string, args any) string { return call(t, cs, name, args) }}
}

func (w *world) stored(t *testing.T, key float64) *interp.Record {
	t.Helper()
	r, err := w.rt.Store.Get(ctx, w.rt.Stack().Background("refund-request"), interp.Number(key))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// field reads one field of a tool's JSON result.
func field(t *testing.T, text string, path ...string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	for _, p := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[p]
	}
	return v
}

func TestApprove(t *testing.T) {
	w := newWorld(t, "user")

	// Without confirm the script's confirmation is cancelled; this script
	// stops there, and the result says so.
	got := w.call("refund_request_approve", map[string]any{"key": 1})
	want := `The tool asked for confirmation ("Approve refund of 120?") without "confirm": true, so it was cancelled. ` +
		`As when a person presses Cancel, the script carried on, and what it did stands: see notes and screen. ` +
		`To confirm, check the screen, then call again with "confirm": true.`
	if w := field(t, got, "warning"); w != want {
		t.Errorf("unconfirmed:\ngot  %v\nwant %s", w, want)
	}
	if c := field(t, got, "cancelled"); fmt.Sprint(c) != "[map[kind:confirm prompt:Approve refund of 120?]]" {
		t.Errorf("cancelled = %v", c)
	}
	if s := w.stored(t, 1).Get("status"); s != interp.Text("pending") || field(t, got, "record", "status") != "pending" {
		t.Errorf("status after cancel = %v", s)
	}

	got = w.call("refund_request_approve", map[string]any{"key": 1, "confirm": true})
	if n := field(t, got, "notes"); fmt.Sprint(n) != "[Refund approved]" {
		t.Errorf("notes = %v (%s)", n, got)
	}
	if c := field(t, got, "confirmed"); fmt.Sprint(c) != "[Approve refund of 120?]" {
		t.Errorf("confirmed = %v", c)
	}
	if s := field(t, got, "record", "status"); s != "approved" || field(t, got, "record", "approvedBy") != "bot@example.com" {
		t.Errorf("record = %v", field(t, got, "record"))
	}
	r := w.stored(t, 1)
	if r.Get("status") != interp.Text("approved") || r.Get("paymentRef") != interp.Text("pay_1") {
		t.Errorf("stored = %s", interp.FormatText(r))
	}
	if len(w.mailer.sent) != 1 || w.mailer.sent[0].To[0] != "<ada@example.com>" {
		t.Errorf("mail = %+v", w.mailer.sent)
	}

	// The script disables Approve on a refund that is no longer pending, and
	// an agent can no more press it than a person can.
	got = w.call("refund_request_approve", map[string]any{"key": 1, "confirm": true})
	if got != `error: the button "Approve" is disabled here` {
		t.Errorf("approve twice: %s", got)
	}
}

func TestApproveNeedsManager(t *testing.T) {
	// The script's own role check applies to the agent's user.
	got := newWorld(t, "user").call("refund_request_approve", map[string]any{"key": 2, "confirm": true})
	if n := field(t, got, "notes"); fmt.Sprint(n) != "[Refunds over 500 need a manager]" || field(t, got, "record", "status") != "pending" {
		t.Errorf("as user: %s", got)
	}
	got = newWorld(t, "manager").call("refund_request_approve", map[string]any{"key": 2, "confirm": true})
	if field(t, got, "record", "status") != "approved" {
		t.Errorf("as manager: %s", got)
	}
}

func TestReject(t *testing.T) {
	w := newWorld(t, "user")
	got := w.call("refund_request_reject", map[string]any{"key": 4})
	want := `The tool asked "Why is this refund rejected?" with no answer in "answers", so it was cancelled. ` +
		`As when a person presses Cancel, the script carried on, and what it did stands: see notes and screen. ` +
		`To answer, check the screen, then call again with "answers" in the order asked.`
	if w := field(t, got, "warning"); w != want {
		t.Errorf("no answer:\ngot  %v\nwant %s", w, want)
	}
	if field(t, got, "record", "status") != "pending" {
		t.Errorf("status after cancel: %s", got)
	}
	got = w.call("refund_request_reject", map[string]any{"key": 4, "answers": []string{"Duplicate claim"}})
	if field(t, got, "record", "status") != "rejected" || field(t, got, "record", "reason") != "Duplicate claim" ||
		fmt.Sprint(field(t, got, "answered")) != "[map[answer:Duplicate claim question:Why is this refund rejected?]]" {
		t.Errorf("rejected: %s", got)
	}
}

func TestCreateUpdateDelete(t *testing.T) {
	w := newWorld(t, "user")
	got := w.call("create_refund_request", map[string]any{"values": map[string]any{
		"customerId": 7, "customerEmail": "lin@example.com", "orderId": 5009, "amount": 30, "status": "pending", "createdAt": "2026-11-29",
	}})
	if field(t, got, "record", "id") != 5.0 || field(t, got, "unsaved") != nil || field(t, got, "background") != "refund-request" {
		t.Fatalf("create: %s", got)
	}
	if r := w.stored(t, 5); r == nil || r.Get("customerEmail") != interp.Text("lin@example.com") {
		t.Errorf("stored = %v", r)
	}

	got = w.call("update_refund_request", map[string]any{"key": 5, "values": map[string]any{"reason": "Late delivery", "amount": 35}})
	if field(t, got, "record", "reason") != "Late delivery" || field(t, got, "record", "amount") != 35.0 {
		t.Errorf("update: %s", got)
	}

	// beforeSave refuses an approval without a payment reference; nothing is saved.
	got = w.call("update_refund_request", map[string]any{"key": 5, "values": map[string]any{"status": "approved"}})
	if !strings.HasPrefix(got, "error: ") || !strings.Contains(got, "Approved refunds need a payment reference") {
		t.Errorf("vetoed update: %s", got)
	}
	if w.stored(t, 5).Get("status") != interp.Text("pending") {
		t.Errorf("vetoed update was saved")
	}

	if got := w.call("delete_refund_request", map[string]any{"key": 5}); got != `error: deleting cannot be undone; call again with "confirm": true to delete Refund Request 5` {
		t.Errorf("unconfirmed delete: %s", got)
	}
	got = w.call("delete_refund_request", map[string]any{"key": 5, "confirm": true})
	if field(t, got, "deleted") != 5.0 || field(t, got, "record") != nil {
		t.Errorf("delete: %s", got)
	}
	if w.stored(t, 5) != nil {
		t.Errorf("record 5 still stored")
	}
}

func TestWriteErrors(t *testing.T) {
	w := newWorld(t, "user")
	tests := []struct {
		name string
		args any
		want string
	}{
		{"create_refund_request", map[string]any{"values": map[string]any{"customerEmail": "a@b.c"}}, "error: values: amount is required"},
		{"create_refund_request", map[string]any{"values": map[string]any{"customerEmail": "a@b.c", "status": "lost"}},
			`error: values: status must be one of pending, approved, rejected; got "lost"`},
		{"update_refund_request", map[string]any{"key": 1, "values": map[string]any{"id": 9}}, "error: values: the key id cannot be changed"},
		{"update_refund_request", map[string]any{"key": 1, "values": map[string]any{"colour": "red"}}, `error: values: refund-request has no field "colour"`},
		{"update_refund_request", map[string]any{"key": 99, "values": map[string]any{}}, "error: there is no Refund Request with id 99"},
		{"update_refund_request", map[string]any{"values": map[string]any{}}, "error: key is required"},
		{"refund_request_approve", map[string]any{"key": 1, "confirm": "yes"}, "error: bad arguments: json: cannot unmarshal string into Go struct field .confirm of type bool"},
	}
	for _, tt := range tests {
		if got := w.call(tt.name, tt.args); got != tt.want {
			t.Errorf("%s %v:\ngot  %s\nwant %s", tt.name, tt.args, got, tt.want)
		}
	}
}

func TestActionsOnly(t *testing.T) {
	// A stack can offer actions without its records.
	s, err := stack.Load("../../examples/refunds")
	if err != nil {
		t.Fatal(err)
	}
	s.MCP = &stack.MCP{Actions: []string{"refresh"}}
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(rt, Options{})
	if err != nil {
		t.Fatal(err)
	}
	cs := connectServer(t, srv)
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	if got := strings.Join(names, " "); got != "dashboard_refresh describe_stack open_card set_field" {
		t.Errorf("tools = %s", got)
	}
	got := call(t, cs, "dashboard_refresh", nil)
	if field(t, got, "card") != "dashboard" {
		t.Errorf("refresh: %s", got)
	}
	if got := call(t, cs, "dashboard_refresh", map[string]any{"key": 1}); got != "error: bad arguments: a card's button takes no key" {
		t.Errorf("refresh with key: %s", got)
	}
}

// Each connection has its own session, and calls on one connection run one
// at a time, so concurrent agents do not see each other's place.
func TestConnectionsAreSeparate(t *testing.T) {
	rt := loadExample(t)
	rt.Sources, rt.Mailer = fakePayments{}, &fakeMailer{}
	srv, err := NewServer(rt, Options{})
	if err != nil {
		t.Fatal(err)
	}
	a, b := connectServer(t, srv), connectServer(t, srv)
	done := make(chan string, 20)
	for i := 0; i < 10; i++ {
		go func() {
			done <- fmt.Sprint(field(t, call(t, a, "update_refund_request", map[string]any{"key": 1, "values": map[string]any{"reason": "a"}}), "record", "id"))
		}()
		go func() {
			done <- fmt.Sprint(field(t, call(t, b, "update_refund_request", map[string]any{"key": 4, "values": map[string]any{"reason": "b"}}), "record", "id"))
		}()
	}
	counts := map[string]int{}
	for i := 0; i < 20; i++ {
		counts[<-done]++
	}
	if counts["1"] != 10 || counts["4"] != 10 {
		t.Errorf("records updated: %v", counts)
	}
}

// onScreen finds a part on a result's screen.
func onScreen(t *testing.T, text, id string) map[string]any {
	t.Helper()
	parts, _ := field(t, text, "screen").([]any)
	for _, p := range parts {
		if m := p.(map[string]any); m["id"] == id {
			return m
		}
	}
	t.Fatalf("no part %q on screen: %s", id, text)
	return nil
}

// Agents see what a person would (#26).
func TestScreen(t *testing.T) {
	w := newWorld(t, "manager")

	// Look before acting: the dashboard, with its openCard script run.
	got := w.call("open_card", map[string]any{"card": "dashboard"})
	if field(t, got, "card") != "dashboard" || field(t, got, "title") != "Dashboard" {
		t.Fatalf("open_card: %s", got)
	}
	pending := onScreen(t, got, "pending")
	if rows, _ := pending["value"].([]any); pending["kind"] != "table" || len(rows) != 3 {
		t.Errorf("pending table = %v", pending)
	}
	if b := onScreen(t, got, "refresh"); b["kind"] != "button" || b["label"] != "Refresh" || b["enabled"] != true {
		t.Errorf("refresh button = %v", b)
	}

	// A record, by key: its fields show their values, and Approve can be used.
	got = w.call("open_card", map[string]any{"card": "refund-request", "key": 2})
	if a := onScreen(t, got, "amount"); a["value"] != 640.0 {
		t.Errorf("amount = %v", a)
	}
	if a := onScreen(t, got, "approve"); a["enabled"] != true {
		t.Errorf("approve = %v", a)
	}
	// After approving, the screen shows the new state.
	got = w.call("refund_request_approve", map[string]any{"key": 2, "confirm": true})
	if s := onScreen(t, got, "status"); s["value"] != "approved" {
		t.Errorf("status after approve = %v", s)
	}

	for _, tt := range []struct {
		args any
		want string
	}{
		{map[string]any{"card": "nowhere"}, `error: there is no card or bound background "nowhere"`},
		{map[string]any{"card": "dashboard", "key": 1}, "error: bad arguments: a card takes no key"},
		{map[string]any{"card": "refund-request", "key": 99}, "error: there is no Refund Request with id 99"},
	} {
		if got := w.call("open_card", tt.args); got != tt.want {
			t.Errorf("open_card %v:\ngot  %s\nwant %s", tt.args, got, tt.want)
		}
	}
}

func TestScreenLimitsRows(t *testing.T) {
	rows := make([]any, 30)
	v := &runtime.View{Parts: []runtime.PartView{
		{ID: "t", Kind: "table", Visible: true, Enabled: true, Value: rows},
		{ID: "hidden", Kind: "button", Visible: false},
	}}
	got := screen(v)
	if len(got) != 1 || len(got[0].Value.([]any)) != maxRows || got[0].More != 5 {
		t.Errorf("screen = %+v", got)
	}
}

// gameWorld is a small game: openCard counts how often the card opens, and
// New game asks for a name, then starts the game whatever the answer.
func gameWorld(t *testing.T) func(name string, args any) string {
	t.Helper()
	files := map[string]string{
		"stack.yaml": "name: Game\nstart: the-jetty\nmcp:\n  actions: [new-game, look]\n",
		"cards/the-jetty/card.yaml": `name: The Jetty
parts:
  - id: opened
    kind: text
    row: 1
  - id: player
    kind: text
    row: 2
  - id: secret
    kind: text
    row: 3
    visible: false
  - id: new-game
    kind: button
    label: New game
    row: 4
  - id: look
    kind: button
    label: Look
    row: 5
  - id: captain
    kind: field
    label: Captain
    row: 6
  - id: locked
    kind: field
    label: Locked
    row: 7
    enabled: false
`,
		"cards/the-jetty/parts/captain.pat": `on change
  notify "Aye, captain " & field "captain"
end change
`,
		"cards/the-jetty/card.pat": `on openCard
  if text "opened" is empty then
    set text "opened" to 1
  else
    set text "opened" to text "opened" + 1
  end if
  set text "secret" to "ROPE"
end openCard
`,
		"cards/the-jetty/parts/new-game.pat": `on click
  set name to ask "Your name?"
  if name is empty then
    set name to "Anonymous"
  end if
  set part to "play" & "er"
  set text named part to name
  notify "Welcome, " & name
end click
`,
		"cards/the-jetty/parts/look.pat": `on click
  notify "You see the sea"
end click
`,
	}
	return serveFiles(t, files)
}

// serveFiles writes a stack's files and serves it to an agent.
func serveFiles(t *testing.T, files map[string]string) func(name string, args any) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(rt, Options{})
	if err != nil {
		t.Fatal(err)
	}
	cs := connectServer(t, srv)
	return func(name string, args any) string { return call(t, cs, name, args) }
}

// A question left unanswered is cancelled, the script carries on, and the
// result says so and shows what it did (issue #27).
func TestCancelledDialogCarriesOn(t *testing.T) {
	call := gameWorld(t)
	got := call("the_jetty_new_game", nil)
	if p := onScreen(t, got, "player"); p["value"] != "Anonymous" {
		t.Errorf("player = %v (%s)", p, got)
	}
	if n := field(t, got, "notes"); fmt.Sprint(n) != "[Welcome, Anonymous]" {
		t.Errorf("notes = %v", n)
	}
	if c := field(t, got, "cancelled"); fmt.Sprint(c) != "[map[kind:ask prompt:Your name?]]" {
		t.Errorf("cancelled = %v", c)
	}
	if w, _ := field(t, got, "warning").(string); !strings.Contains(w, "the script carried on") {
		t.Errorf("warning = %q", w)
	}
	got = call("the_jetty_new_game", map[string]any{"answers": []string{"Ada"}})
	if p := onScreen(t, got, "player"); p["value"] != "Ada" || field(t, got, "warning") != nil || field(t, got, "cancelled") != nil {
		t.Errorf("answered: %s", got)
	}
}

// Pressing buttons on the card the session is on doesn't re-open it
// (issue #30); going elsewhere and back does.
func TestActionsStayOnTheCard(t *testing.T) {
	call := gameWorld(t)
	opened := func(got string) any { t.Helper(); return onScreen(t, got, "opened")["value"] }
	if got := call("the_jetty_look", nil); opened(got) != 1.0 {
		t.Errorf("first press: opened %v times", opened(got))
	}
	call("the_jetty_new_game", map[string]any{"answers": []string{"Ada"}})
	if got := call("the_jetty_look", nil); opened(got) != 1.0 || onScreen(t, got, "player")["value"] != "Ada" {
		t.Errorf("third press: %s", got)
	}
	if got := call("open_card", map[string]any{"card": "the-jetty"}); opened(got) != 2.0 {
		t.Errorf("open_card: opened %v times", opened(got))
	}
}

// Tool descriptions don't say "the The Jetty card" (issue #35).
func TestTheName(t *testing.T) {
	for name, want := range map[string]string{
		"The Jetty": "The Jetty card", "the jetty": "the jetty card", "Dashboard": "the Dashboard card",
		"Theatre": "the Theatre card", "The": "the The card",
	} {
		if got := theName(name, "card"); got != want {
			t.Errorf("theName(%q) = %q, want %q", name, got, want)
		}
	}
}

// Agents type into fields as people do: the change script runs, and hidden,
// disabled and non-field parts are refused (issue #31).
func TestSetField(t *testing.T) {
	call := gameWorld(t)
	call("open_card", map[string]any{"card": "the-jetty"})
	got := call("set_field", map[string]any{"part": "captain", "value": "Ada"})
	if c := onScreen(t, got, "captain"); c["value"] != "Ada" || fmt.Sprint(field(t, got, "notes")) != "[Aye, captain Ada]" {
		t.Errorf("set_field: %s", got)
	}
	// Typing doesn't re-open the card (opened when the visit started, then by open_card).
	if o := onScreen(t, got, "opened"); o["value"] != 2.0 {
		t.Errorf("opened = %v", o)
	}
	for _, tt := range []struct {
		args any
		want string
	}{
		{map[string]any{"part": "locked", "value": "x"}, `error: the field "Locked" is disabled here`},
		{map[string]any{"part": "secret", "value": "x"}, `error: the text "secret" is hidden here`},
		{map[string]any{"part": "look", "value": "x"}, `error: the button "Look" is not a field, so it can't be typed into`},
		{map[string]any{"part": "nope", "value": "x"}, `error: no part "nope" here`},
		{map[string]any{"part": "captain", "value": []string{"x"}}, "error: bad arguments: value must be text, a number, or true or false"},
		{map[string]any{"part": "captain"}, "error: bad arguments: value must be text, a number, or true or false"},
	} {
		if got := call("set_field", tt.args); got != tt.want {
			t.Errorf("set_field %v:\ngot  %s\nwant %s", tt.args, got, tt.want)
		}
	}
}

// A field bound to a record changes the record, so it needs records: write.
func TestSetFieldOnRecords(t *testing.T) {
	w := newWorld(t, "manager")
	w.call("open_card", map[string]any{"card": "refund-request", "key": 4})
	got := w.call("set_field", map[string]any{"part": "amount", "value": 75})
	if field(t, got, "record", "amount") != 75.0 || field(t, got, "unsaved") != true {
		t.Errorf("typed into a record: %s", got)
	}
	if a := w.stored(t, 4).Get("amount"); a != interp.Number(89) {
		t.Errorf("stored amount = %v; typing shouldn't save", a)
	}
	got = w.call("set_field", map[string]any{"part": "amount", "value": "lots"})
	if got != "error: amount must be a number" {
		t.Errorf("not a number: %s", got)
	}

	s, err := stack.Load("../../examples/refunds")
	if err != nil {
		t.Fatal(err)
	}
	s.MCP = &stack.MCP{Records: stack.RecordsRead, Actions: []string{"approve"}}
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(rt, Options{})
	if err != nil {
		t.Fatal(err)
	}
	cs := connectServer(t, srv)
	call(t, cs, "open_card", map[string]any{"card": "refund-request", "key": 4})
	got = call(t, cs, "set_field", map[string]any{"part": "amount", "value": 75})
	if got != `error: the field "Amount" is part of a Refund Request record, and this stack doesn't let agents change records` {
		t.Errorf("read-only records: %s", got)
	}
}

// A button on a shared background is pressed on the card the agent is on,
// or on the card it names (issue #32).
func TestSharedBackgroundAction(t *testing.T) {
	room := func(name string) string {
		return "name: " + name + "\nbackground: room\nparts:\n  - id: where\n    kind: text\n    row: 2\n"
	}
	call := serveFiles(t, map[string]string{
		"stack.yaml":                       "name: Isle\nstart: title\nmcp:\n  actions: [back]\n",
		"backgrounds/room/background.yaml": "name: Room\nparts:\n  - id: back\n    kind: button\n    label: Back to title\n    row: 1\n",
		"backgrounds/room/parts/back.pat":  "on click\n  notify \"Leaving \" & the current card.name\n  go to card \"title\"\nend click\n",
		"cards/title/card.yaml":            "name: Title\n",
		"cards/beach/card.yaml":            room("The Beach"),
		"cards/cave/card.yaml":             room("Cave"),
	})

	// On the title card, which has no such button, the agent must say where.
	want := `error: the "Back to title" button is on the cards using the Room background (beach, cave), and you are not on one of them; give card`
	if got := call("room_back", nil); got != want {
		t.Errorf("from the title:\ngot  %s\nwant %s", got, want)
	}
	if got := call("room_back", map[string]any{"card": "title"}); !strings.Contains(got, `"title" is not one of them`) {
		t.Errorf("card title: %s", got)
	}
	got := call("room_back", map[string]any{"card": "cave"})
	if fmt.Sprint(field(t, got, "notes")) != "[Leaving Cave]" || field(t, got, "card") != "title" {
		t.Errorf("from the cave: %s", got)
	}
	// Without card, it is pressed where the agent is.
	call("open_card", map[string]any{"card": "beach"})
	if got := call("room_back", nil); fmt.Sprint(field(t, got, "notes")) != "[Leaving The Beach]" {
		t.Errorf("from the beach: %s", got)
	}
	if got := call("room_back", map[string]any{"key": 1}); got != "error: bad arguments: a card's button takes no key" {
		t.Errorf("with a key: %s", got)
	}

	// describe_stack lists the tool on each card that has the button.
	got = call("describe_stack", nil)
	var d struct {
		Cards []struct {
			ID    string   `json:"id"`
			Tools []string `json:"tools"`
		} `json:"cards"`
	}
	json.Unmarshal([]byte(got), &d)
	if fmt.Sprint(d.Cards) != "[{beach [room_back]} {cave [room_back]} {title []}]" {
		t.Errorf("cards = %v", d.Cards)
	}
}
