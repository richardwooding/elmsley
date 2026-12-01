package mcp

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

var (
	botSecret  = strings.Repeat("b0", 16)
	bossSecret = strings.Repeat("c1", 16)
)

// httpWorld serves the refunds example over HTTP to two agents: bot (a
// user) and boss (a manager).
func httpWorld(t *testing.T) (*runtime.Runtime, *handlers, *httptest.Server) {
	t.Helper()
	rt := loadExample(t)
	rt.Sources, rt.Mailer = fakePayments{}, &fakeMailer{}
	tokens := []Token{
		{Name: "bot", Secret: botSecret, User: interp.NewRecord().Set("name", interp.Text("bot")).Set("role", interp.Text("user"))},
		{Name: "boss", Secret: bossSecret, User: interp.NewRecord().Set("name", interp.Text("boss")).Set("role", interp.Text("manager"))},
	}
	var log bytes.Buffer
	h, hs, err := newHTTPHandler(rt, Options{Log: &syncWriter{w: &log}}, tokens)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return rt, hs, srv
}

type syncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// bearer adds a token to every request.
type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func connectHTTP(t *testing.T, url, token string, opts *sdk.ClientOptions) *sdk.ClientSession {
	t.Helper()
	tr := &sdk.StreamableClientTransport{Endpoint: url, HTTPClient: &http.Client{Transport: bearer{token}}, DisableStandaloneSSE: opts == nil}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "test"}, opts).Connect(ctx, tr, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"raw","version":"1"}}}`

func post(t *testing.T, url string, header map[string]string, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res
}

func TestHTTPAuth(t *testing.T) {
	_, _, srv := httpWorld(t)
	tests := []struct {
		name   string
		header map[string]string
		want   int
	}{
		{"no token", nil, http.StatusUnauthorized},
		{"wrong token", map[string]string{"Authorization": "Bearer " + strings.Repeat("x", 32)}, http.StatusUnauthorized},
		{"other origin", map[string]string{"Authorization": "Bearer " + botSecret, "Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"good token", map[string]string{"Authorization": "Bearer " + botSecret}, http.StatusOK},
	}
	for _, tt := range tests {
		if res := post(t, srv.URL, tt.header, initialize); res.StatusCode != tt.want {
			t.Errorf("%s: status %d, want %d", tt.name, res.StatusCode, tt.want)
		}
	}
}

func TestHTTPRolesPerToken(t *testing.T) {
	_, _, srv := httpWorld(t)
	bot := connectHTTP(t, srv.URL, botSecret, nil)
	boss := connectHTTP(t, srv.URL, bossSecret, nil)
	got := call(t, bot, "refund_request_approve", map[string]any{"key": 2, "confirm": true})
	if field(t, got, "record", "status") != "pending" {
		t.Errorf("bot approved a manager's refund: %s", got)
	}
	got = call(t, boss, "refund_request_approve", map[string]any{"key": 2, "confirm": true})
	if field(t, got, "record", "status") != "approved" {
		t.Errorf("boss: %s", got)
	}
}

// A session belongs to the token that started it.
func TestHTTPSessionsBelongToTheirToken(t *testing.T) {
	_, _, srv := httpWorld(t)
	req, _ := http.NewRequest("POST", srv.URL, strings.NewReader(initialize))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+botSecret)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	id := res.Header.Get("Mcp-Session-Id")
	if id == "" {
		t.Fatal("no session ID")
	}
	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	if res := post(t, srv.URL, map[string]string{"Authorization": "Bearer " + bossSecret, "Mcp-Session-Id": id, "Mcp-Protocol-Version": "2025-06-18"}, list); res.StatusCode == http.StatusOK {
		t.Errorf("another token used bot's session")
	}
}

func TestHTTPToolsFollowEdits(t *testing.T) {
	rt, _, srv := httpWorld(t)
	var changed atomic.Int32
	cs := connectHTTP(t, srv.URL, botSecret, &sdk.ClientOptions{
		ToolListChangedHandler: func(ctx context.Context, req *sdk.ToolListChangedRequest) { changed.Add(1) },
	})
	count := func() int {
		res, err := cs.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		return len(res.Tools)
	}
	// Tools are rebuilt after a reload, not during it.
	eventually := func(want int) int {
		deadline := time.Now().Add(5 * time.Second)
		n := count()
		for n != want && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			n = count()
		}
		return n
	}
	if n := count(); n != 10 {
		t.Fatalf("tools = %d", n)
	}
	// An edit makes the stack read-only, with no actions.
	s, err := stack.Load("../../examples/refunds")
	if err != nil {
		t.Fatal(err)
	}
	s.MCP = &stack.MCP{Records: stack.RecordsRead}
	if err := rt.Reload(s); err != nil {
		t.Fatal(err)
	}
	if n := eventually(3); n != 3 {
		t.Errorf("after the edit: %d tools", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	for changed.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if changed.Load() == 0 {
		t.Error("no list-changed notification")
	}
	// Taking the mcp section away leaves only describe_stack.
	s.MCP = nil
	if err := rt.Reload(s); err != nil {
		t.Fatal(err)
	}
	if n := eventually(1); n != 1 {
		t.Errorf("with nothing exposed: %d tools", n)
	}
}

func TestHTTPSessionsEnd(t *testing.T) {
	_, hs, srv := httpWorld(t)
	tr := &sdk.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: &http.Client{Transport: bearer{botSecret}}, DisableStandaloneSSE: true}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "test"}, nil).Connect(ctx, tr, nil)
	if err != nil {
		t.Fatal(err)
	}
	call(t, cs, "refund_request_reject", map[string]any{"key": 4, "answers": []string{"x"}})
	if n := hs.agentCount(); n != 1 {
		t.Fatalf("agents = %d", n)
	}
	cs.Close()
	deadline := time.Now().Add(5 * time.Second)
	for hs.agentCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := hs.agentCount(); n != 0 {
		t.Errorf("agents after close = %d", n)
	}
}

func TestHTTPNeedsTokens(t *testing.T) {
	if _, err := NewHTTPHandler(loadExample(t), Options{}, nil); err == nil || err.Error() != "no tokens: add agents to the mcp section of elmsley.yaml" {
		t.Errorf("err = %v", err)
	}
}
