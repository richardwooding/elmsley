package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

var ctx = context.Background()

func loadExample(t *testing.T) *runtime.Runtime {
	t.Helper()
	s, err := stack.Load("../../examples/refunds")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

// connect starts a server for rt and returns a client session to it.
func connect(t *testing.T, rt *runtime.Runtime, log *bytes.Buffer) *sdk.ClientSession {
	t.Helper()
	opts := Options{Version: "test"}
	if log != nil {
		opts.Log = log
	}
	srv, err := NewServer(rt, opts)
	if err != nil {
		t.Fatal(err)
	}
	return connectServer(t, srv)
}

// connectServer connects a client to srv.
func connectServer(t *testing.T, srv *sdk.Server) *sdk.ClientSession {
	t.Helper()
	st, ct := sdk.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// call calls a tool and returns its text, prefixed "error: " for a failed call.
func call(t *testing.T, cs *sdk.ClientSession, name string, args any) string {
	t.Helper()
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	if res.IsError {
		return "error: " + b.String()
	}
	return b.String()
}

func TestTools(t *testing.T) {
	cs := connect(t, loadExample(t), nil)
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
		reads := tl.Name == "describe_stack" || strings.HasPrefix(tl.Name, "list_") || strings.HasPrefix(tl.Name, "get_")
		if tl.Annotations == nil || tl.Annotations.ReadOnlyHint != reads {
			t.Errorf("%s: read-only hint should be %v", tl.Name, reads)
		}
	}
	want := "create_refund_request delete_refund_request describe_stack get_refund_request list_refund_request " +
		"open_card refund_request_approve refund_request_reject set_field update_refund_request"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("tools = %s", got)
	}
	init := cs.InitializeResult()
	if init.ServerInfo.Name != "elmsley-refunds" || !strings.Contains(init.Instructions, "Call describe_stack first") {
		t.Errorf("server info %+v, instructions %q", init.ServerInfo, init.Instructions)
	}
}

// The generated schemas are part of what agents see; this fixes them.
func TestSchemas(t *testing.T) {
	cs := connect(t, loadExample(t), nil)
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for _, tl := range res.Tools {
		got[tl.Name] = tl.InputSchema
	}
	b, _ := json.MarshalIndent(got, "", "  ")
	golden := filepath.Join("testdata", "schemas.json")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(golden, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(b)+"\n" != string(want) {
		t.Errorf("schemas differ from %s (rerun with UPDATE_GOLDEN=1 if intended):\n%s", golden, b)
	}
}

func TestDescribe(t *testing.T) {
	cs := connect(t, loadExample(t), nil)
	var d description
	if err := json.Unmarshal([]byte(call(t, cs, "describe_stack", nil)), &d); err != nil {
		t.Fatal(err)
	}
	if d.Name != "Refunds" || len(d.Backgrounds) != 2 || len(d.Cards) != 1 || d.Cards[0].ID != "dashboard" {
		t.Fatalf("description = %+v", d)
	}
	rr := d.Backgrounds[0]
	if rr.ID != "refund-request" || rr.Key != "id" || strings.Join(rr.Tools, " ") !=
		"list_refund_request get_refund_request create_refund_request update_refund_request delete_refund_request refund_request_approve refund_request_reject" {
		t.Errorf("refund-request = %+v", rr)
	}
	if f := rr.Fields[5]; f.Name != "status" || strings.Join(f.Enum, ",") != "pending,approved,rejected" {
		t.Errorf("status field = %+v", f)
	}
	if len(d.Backgrounds[1].Tools) != 0 {
		t.Errorf("unbound background has tools: %+v", d.Backgrounds[1])
	}
}

// ids lists the ids of a list result, and whether there are more.
func ids(t *testing.T, text string) string {
	t.Helper()
	if strings.HasPrefix(text, "error: ") {
		return text
	}
	var r struct {
		Records []map[string]any `json:"records"`
		More    bool             `json:"more"`
	}
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	var out []string
	for _, rec := range r.Records {
		b, _ := json.Marshal(rec["id"])
		out = append(out, string(b))
	}
	s := "[" + strings.Join(out, ",") + "]"
	if r.More {
		s += " more"
	}
	return s
}

func TestList(t *testing.T) {
	cs := connect(t, loadExample(t), nil)
	tests := []struct {
		name string
		args any
		want string
	}{
		{"all", nil, "[1,2,3,4]"},
		{"filter", map[string]any{"where": map[string]any{"status": "pending"}}, "[1,2,4]"},
		{"two filters", map[string]any{"where": map[string]any{"status": "pending", "amount": 640}}, "[2]"},
		{"date filter", map[string]any{"where": map[string]any{"createdAt": "2026-11-20"}}, "[1]"},
		{"no match", map[string]any{"where": map[string]any{"status": "rejected"}}, "[]"},
		{"order and page", map[string]any{"order_by": "amount", "descending": true, "limit": 2}, "[2,1] more"},
		{"next page", map[string]any{"order_by": "amount", "descending": true, "limit": 2, "offset": 2}, "[4,3]"},
		{"descending key", map[string]any{"descending": true, "limit": 1}, "[4] more"},
		{"empty value matches empty", map[string]any{"where": map[string]any{"paymentRef": nil, "status": "approved"}}, "[]"},
		{"unknown field", map[string]any{"where": map[string]any{"stauts": "x"}}, `error: where: refund-request has no field "stauts"`},
		{"wrong type", map[string]any{"where": map[string]any{"amount": "lots"}}, `error: where: amount is a number field; got "lots"`},
		{"bad date", map[string]any{"where": map[string]any{"createdAt": "20 Nov"}}, `error: where: createdAt is a date (YYYY-MM-DD) field; got "20 Nov"`},
		{"limit too high", map[string]any{"limit": 101}, "error: limit must be from 1 to 100"},
		{"bad order", map[string]any{"order_by": "colour"}, `error: order_by: refund-request has no field "colour"`},
		{"unknown argument", map[string]any{"filter": "x"}, `error: bad arguments: json: unknown field "filter"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ids(t, call(t, cs, "list_refund_request", tt.args)); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestGet(t *testing.T) {
	var log bytes.Buffer
	cs := connect(t, loadExample(t), &log)
	got := call(t, cs, "get_refund_request", map[string]any{"key": 2})
	var r map[string]any
	if err := json.Unmarshal([]byte(got), &r); err != nil || r["customerEmail"] != "grace@example.com" || r["amount"] != 640.0 {
		t.Errorf("get 2 = %s (%v)", got, err)
	}
	for _, tt := range []struct {
		args any
		want string
	}{
		{map[string]any{"key": 99}, "error: there is no Refund Request with id 99"},
		{map[string]any{"key": "2"}, `error: key: id is a number field; got "2"`},
		{map[string]any{}, "error: key is required"},
	} {
		if got := call(t, cs, "get_refund_request", tt.args); got != tt.want {
			t.Errorf("%v: got %s, want %s", tt.args, got, tt.want)
		}
	}
	lines := strings.Split(strings.TrimSpace(log.String()), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], `mcp: get_refund_request {"key":2} → ok (`) ||
		!strings.HasPrefix(lines[1], `mcp: get_refund_request {"key":99} → error: there is no Refund Request with id 99 (`) {
		t.Errorf("log:\n%s", log.String())
	}
}

func TestNotExposed(t *testing.T) {
	s, err := stack.Load("../../examples/refunds")
	if err != nil {
		t.Fatal(err)
	}
	s.MCP = nil
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewServer(rt, Options{}); !errors.Is(err, ErrNotExposed) ||
		err.Error() != "stack \"Refunds\" offers nothing over MCP; add an mcp section to its stack.yaml, e.g. `mcp: {records: read}`" {
		t.Errorf("err = %v", err)
	}
}

func TestToolID(t *testing.T) {
	for in, want := range map[string]string{"refund-request": "refund_request", "Refunds": "refunds", "Two words!": "two_words_"} {
		if got := toolID(in); got != want {
			t.Errorf("toolID(%q) = %q", in, got)
		}
	}
}

// Every example stack can be served to agents.
func TestExamplesServe(t *testing.T) {
	stacks, _ := filepath.Glob("../../examples/*/stack.yaml")
	for _, f := range stacks {
		dir := filepath.Dir(f)
		t.Run(filepath.Base(dir), func(t *testing.T) {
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
			if got := call(t, cs, "describe_stack", nil); strings.HasPrefix(got, "error: ") {
				t.Errorf("describe_stack: %s", got)
			}
		})
	}
}
