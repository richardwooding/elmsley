package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

func startServer(t *testing.T) *httptest.Server {
	t.Helper()
	s, err := stack.Load("../../examples/refunds")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	srv := New(rt, Options{
		Assets: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>hello")}},
		User: func(*http.Request) *interp.Record {
			return interp.NewRecord().Set("name", interp.Text("Ada")).Set("role", interp.Text("manager"))
		},
	})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return ts
}

// client is a test browser.
type client struct {
	t  *testing.T
	ws *websocket.Conn
}

func dial(t *testing.T, ts *httptest.Server) *client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	return &client{t: t, ws: ws}
}

func (c *client) send(m map[string]any) {
	c.t.Helper()
	data, _ := json.Marshal(m)
	if err := c.ws.Write(context.Background(), websocket.MessageText, data); err != nil {
		c.t.Fatal(err)
	}
}

// read returns the next message from the server.
func (c *client) read() outMsg {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := c.ws.Read(ctx)
	if err != nil {
		c.t.Fatal(err)
	}
	var m outMsg
	if err := json.Unmarshal(data, &m); err != nil {
		c.t.Fatalf("bad message %s: %v", data, err)
	}
	return m
}

// until reads messages up to and including one of the given type, and
// returns them all.
func (c *client) until(typ string) []outMsg {
	c.t.Helper()
	var msgs []outMsg
	for {
		m := c.read()
		msgs = append(msgs, m)
		if m.Type == typ {
			return msgs
		}
	}
}

func (c *client) view() *runtime.View {
	c.t.Helper()
	msgs := c.until("view")
	return msgs[len(msgs)-1].View
}

func summary(msgs []outMsg) string {
	var parts []string
	for _, m := range msgs {
		switch m.Type {
		case "view":
			parts = append(parts, "view:"+m.View.Title)
		case "dialog":
			parts = append(parts, m.Kind+":"+m.Prompt)
		default:
			parts = append(parts, m.Type+":"+m.Message)
		}
	}
	return strings.Join(parts, " | ")
}

func TestSession(t *testing.T) {
	ts := startServer(t)
	c := dial(t, ts)

	v := c.view()
	if v.Title != "Dashboard" || v.Kind != "card" {
		t.Fatalf("first view = %+v", v)
	}

	// Clicking a table row sends the table click with that row.
	c.send(map[string]any{"type": "click", "part": "pending", "row": 2})
	if v = c.view(); v.Kind != "record" || v.Position != 1 {
		t.Fatalf("after clicking refund 1: %+v", v)
	}

	c.send(map[string]any{"type": "go", "card": "refund-request"})
	v = c.view()
	if v.Kind != "record" || v.Position != 1 {
		t.Fatalf("records view = %+v", v)
	}
	c.send(map[string]any{"type": "go", "dir": "next"})
	if v = c.view(); v.Position != 2 {
		t.Errorf("after next: position %d", v.Position)
	}

	c.send(map[string]any{"type": "change", "part": "reason", "value": "edited"})
	if v = c.view(); !v.Dirty {
		t.Error("not dirty after change")
	}
	c.send(map[string]any{"type": "revert"})
	if v = c.view(); v.Dirty {
		t.Error("dirty after revert")
	}

	// A script that asks a question: the server sends a dialog, waits for
	// the answer, then carries on.
	c.send(map[string]any{"type": "click", "part": "reject"})
	msgs := c.until("dialog")
	d := msgs[len(msgs)-1]
	if d.Kind != "ask" || d.Prompt != "Why is this refund rejected?" {
		t.Fatalf("dialog = %+v", d)
	}
	c.send(map[string]any{"type": "answer", "id": d.ID, "ok": true, "value": "Changed their mind"})
	msgs = c.until("view")
	if got := summary(msgs); got != "notify:Refund rejected | view:Refund Request" {
		t.Errorf("after answer: %s", got)
	}
	for _, p := range msgs[len(msgs)-1].View.Parts {
		if p.ID == "status" && p.Value != "rejected" {
			t.Errorf("status = %v", p.Value)
		}
	}

	// Cancelling a dialog: the script sees `empty` and stops.
	c.send(map[string]any{"type": "go", "dir": "first"})
	c.view()
	c.send(map[string]any{"type": "click", "part": "reject"})
	msgs = c.until("dialog")
	c.send(map[string]any{"type": "answer", "id": msgs[len(msgs)-1].ID, "ok": false})
	if got := summary(c.until("view")); got != "view:Refund Request" {
		t.Errorf("after cancel: %s", got)
	}

	// A confirm dialog, then the handler reports that payments are not wired up yet.
	c.send(map[string]any{"type": "click", "part": "approve"})
	msgs = c.until("dialog")
	d = msgs[len(msgs)-1]
	if d.Kind != "confirm" || d.Prompt != "Approve refund of 120?" {
		t.Fatalf("confirm = %+v", d)
	}
	c.send(map[string]any{"type": "answer", "id": d.ID, "ok": true})
	if got := summary(c.until("view")); got != "notify:Payment failed: request needs live data sources; run with --data live | view:Refund Request" {
		t.Errorf("after confirm: %s", got)
	}

	// Errors are reported and the session carries on.
	for _, tt := range []struct {
		msg  map[string]any
		want string
	}{
		{map[string]any{"type": "change", "part": "amount", "value": "lots"}, "error:amount must be a number | view:Refund Request"},
		{map[string]any{"type": "go", "dir": "sideways"}, `error:unknown direction "sideways" | view:Refund Request`},
		{map[string]any{"type": "jump"}, `error:unknown message type "jump" | view:Refund Request`},
		{map[string]any{"type": "click", "part": "nope"}, `error:no part "nope" here | view:Refund Request`},
		{map[string]any{"type": "new"}, "view:Refund Request"},
		{map[string]any{"type": "save"}, "view:Refund Request"},
		{map[string]any{"type": "delete"}, "view:Refund Request"},
	} {
		c.send(tt.msg)
		if got := summary(c.until("view")); got != tt.want {
			t.Errorf("%v: %s, want %s", tt.msg, got, tt.want)
		}
	}

	if err := c.ws.Write(context.Background(), websocket.MessageText, []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	if m := c.read(); m.Type != "error" || m.Message != "malformed message" {
		t.Errorf("malformed: %+v", m)
	}
}

// TestSessionsAreSeparate checks two tabs have their own place and edits,
// but share saved data.
func TestSessionsAreSeparate(t *testing.T) {
	ts := startServer(t)
	a, b := dial(t, ts), dial(t, ts)
	a.view()
	b.view()

	a.send(map[string]any{"type": "go", "card": "refund-request"})
	a.view()
	a.send(map[string]any{"type": "change", "part": "reason", "value": "from tab a"})
	if v := a.view(); !v.Dirty {
		t.Fatal("a not dirty")
	}
	b.send(map[string]any{"type": "go", "card": "refund-request"})
	if v := b.view(); v.Dirty {
		t.Error("b sees a's unsaved edit")
	}
	a.send(map[string]any{"type": "save"})
	a.view()
	b.send(map[string]any{"type": "go", "dir": "next"})
	b.view()
	b.send(map[string]any{"type": "go", "dir": "previous"})
	for _, p := range b.view().Parts {
		if p.ID == "reason" && p.Value != "from tab a" {
			t.Errorf("b does not see a's saved edit: %v", p.Value)
		}
	}
}

func TestDisconnectDuringDialog(t *testing.T) {
	ts := startServer(t)
	c := dial(t, ts)
	c.view()
	c.send(map[string]any{"type": "go", "card": "refund-request"})
	c.view()
	c.send(map[string]any{"type": "click", "part": "reject"})
	c.until("dialog")
	c.ws.Close(websocket.StatusNormalClosure, "bye") // the waiting script must not leak

	// The server keeps serving others.
	c2 := dial(t, ts)
	if v := c2.view(); v.Title != "Dashboard" {
		t.Errorf("view = %+v", v)
	}
}

func TestAssetsAndOrigin(t *testing.T) {
	ts := startServer(t)
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "<!doctype html>hello" {
		t.Errorf("GET / = %d %q", resp.StatusCode, body)
	}

	// Another site's page may not open a session.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err = websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {"https://evil.example"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin dial: err=%v status=%v", err, resp)
	}
}

// Every response carries the security headers (issue #39).
func TestSecurityHeaders(t *testing.T) {
	ts := startServer(t)
	for _, path := range []string{"/", "/index.html", "/nope", "/ws"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		h := resp.Header
		if h.Get("Content-Security-Policy") != contentPolicy || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: headers %v", path, h)
		}
	}
	for _, want := range []string{"script-src 'self'", "frame-ancestors 'none'", "img-src 'self' https: data:"} {
		if !strings.Contains(contentPolicy, want) {
			t.Errorf("policy lacks %s", want)
		}
	}
}

// The stack's assets/ files are served, and nothing else (issue #40).
func TestStackAssets(t *testing.T) {
	dir := t.TempDir()
	for rel, content := range map[string]string{
		"stack.yaml":       "name: S\n",
		"secret.png":       "outside assets/",
		"assets/ship.svg":  "<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>",
		"assets/a/b.png":   "\x89PNG",
		"assets/notes.txt": "not an image",
		"assets/theme.mp3": "ID3 and some audio",
		"assets/intro.vtt": "WEBVTT\n",
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755)
		os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644)
	}
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(New(rt, Options{Assets: fstest.MapFS{"index.html": {Data: []byte("x")}}}))
	t.Cleanup(ts.Close)

	get := func(path string) (*http.Response, string) {
		t.Helper()
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(body)
	}
	resp, body := get("/assets/a/b.png")
	if resp.StatusCode != 200 || body != "\x89PNG" || resp.Header.Get("Content-Type") != "image/png" ||
		resp.Header.Get("Content-Security-Policy") != contentPolicy || resp.Header.Get("Last-Modified") == "" {
		t.Errorf("b.png: %d %q %v", resp.StatusCode, body, resp.Header)
	}
	// An SVG may hold scripts, so it is sandboxed.
	resp, _ = get("/assets/ship.svg")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/svg+xml" || resp.Header.Get("Content-Security-Policy") != svgPolicy {
		t.Errorf("ship.svg: %d %v", resp.StatusCode, resp.Header)
	}
	// Audio and video are served in ranges, for seeking; captions as WebVTT.
	req, _ := http.NewRequest("GET", ts.URL+"/assets/theme.mp3", nil)
	req.Header.Set("Range", "bytes=0-2")
	if resp, err := http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	} else {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusPartialContent || string(body) != "ID3" || resp.Header.Get("Content-Type") != "audio/mpeg" {
			t.Errorf("theme.mp3 range: %d %q %v", resp.StatusCode, body, resp.Header)
		}
	}
	if resp, _ := get("/assets/intro.vtt"); resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/vtt" {
		t.Errorf("intro.vtt: %d %v", resp.StatusCode, resp.Header)
	}
	for _, path := range []string{"/assets/notes.txt", "/assets/../secret.png", "/assets/%2e%2e/secret.png", "/assets/a/../../secret.png", "/assets/nope.png", "/assets/a"} {
		if resp, _ := get(path); resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMovedPermanently {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
}
