package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

	// Without confirm the script's confirmation is cancelled and nothing happens.
	got := w.call("refund_request_approve", map[string]any{"key": 1})
	want := `error: the tool asked for confirmation ("Approve refund of 120?") and it was cancelled, so the action did not go ahead. Call again with "confirm": true to confirm`
	if got != want {
		t.Errorf("unconfirmed:\ngot  %s\nwant %s", got, want)
	}
	if s := w.stored(t, 1).Get("status"); s != interp.Text("pending") {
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
	want := `error: the tool asked "Why is this refund rejected?" and had no answer, so it was cancelled. Call again with "answers" in the order asked`
	if got != want {
		t.Errorf("no answer:\ngot  %s\nwant %s", got, want)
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
	if got := strings.Join(names, " "); got != "dashboard_refresh describe_stack open_card" {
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
