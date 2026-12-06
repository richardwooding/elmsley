package server

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/richardwooding/elmsley/internal/ai"
	"github.com/richardwooding/elmsley/internal/ai/aitest"
	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

// fakeModel plays the Messages API with scripted replies. A reply of "block"
// waits until the client gives up.
type fakeModel struct {
	mu       sync.Mutex
	replies  []string
	requests []string
}

func (f *fakeModel) handler(w http.ResponseWriter, r *http.Request) {
	// Read the whole body: only then does the server notice the client
	// hanging up, which the "block" reply relies on.
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, string(body))
	rep := `{"type":"error","error":{"type":"api_error","message":"no more replies"}}`
	if len(f.replies) > 0 {
		rep, f.replies = f.replies[0], f.replies[1:]
	}
	f.mu.Unlock()
	if rep == "block" {
		<-r.Context().Done()
		return
	}
	aitest.Reply(w, body, http.StatusOK, rep)
}

func msg(stop string, content ...any) string {
	b, _ := json.Marshal(map[string]any{
		"id": "m", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
		"content": content, "stop_reason": stop, "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": 1, "output_tokens": 1},
	})
	return string(b)
}

func txt(s string) map[string]any { return map[string]any{"type": "text", "text": s} }

func use(id, name string, input any) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}
}

func startAIServer(t *testing.T, f *fakeModel) (*httptest.Server, string) {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(api.Close)

	src := "../../examples/refunds"
	dir := t.TempDir()
	filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		data, _ := os.ReadFile(path)
		os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755)
		return os.WriteFile(filepath.Join(dir, rel), data, 0o644)
	})
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	rt, _ := runtime.New(s, runtime.NewMemStore(s))
	srv := New(rt, Options{
		Assets: fstest.MapFS{"index.html": {Data: []byte("x")}},
		User:   func(r *http.Request) *interp.Record { return interp.NewRecord().Set("name", interp.Text("Ada")) },
		Editor: edit.NewEditor(dir, rt),
		AI:     ai.New(ai.Config{APIKey: "k", BaseURL: api.URL}),
	})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return ts, dir
}

func TestAIAuthoring(t *testing.T) {
	f := &fakeModel{replies: []string{
		msg("tool_use", txt("Adding it."), use("t1", "edit", map[string]any{"op": map[string]any{"op": "addPart", "card": "dashboard", "part": "export", "set": map[string]any{"kind": "button", "label": "Export", "row": 11}}})),
		msg("end_turn", txt("Added an Export button.")),
		msg("end_turn", txt("Nothing to do.")),
	}}
	ts, dir := startAIServer(t, f)
	c := dialAs(t, ts, "Ada")

	c.send(map[string]any{"type": "aiAuthor", "request": "Add an export button"})
	if got := summary(c.until("view")); got != "error:start editing first | view:Dashboard" {
		t.Errorf("without lock: %s", got)
	}
	c.send(map[string]any{"type": "editStart"})
	if e := c.untilEditor(); !e.AI || !e.Editing {
		t.Errorf("editor state = %+v", e)
	}
	c.view()

	c.send(map[string]any{"type": "aiAuthor", "request": "Add an export button", "focus": map[string]any{"card": "dashboard"}})
	// The agent's notes stream in pieces, between its steps.
	msgs := c.until("aiProposal")
	var progress []string
	for _, m := range msgs[:len(msgs)-1] {
		progress = append(progress, m.Type+":"+m.Message)
	}
	if got := strings.Join(progress, "|"); got != `aiText:Addin|aiText:g it.|aiStep:Add button "Export" to card dashboard|aiPreview:|aiText:Added an Ex|aiText:port button.` {
		t.Errorf("progress = %s", got)
	}
	p := msgs[len(msgs)-1].Proposal
	if p == nil || p.Summary != "Added an Export button." || len(p.Ops) != 1 {
		t.Fatalf("proposal = %+v", p)
	}
	c.view()
	if _, err := os.Stat(filepath.Join(dir, "cards/dashboard/card.yaml")); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "cards/dashboard/card.yaml")); strings.Contains(string(data), "Export") {
		t.Fatal("a proposal must not be saved before it is applied")
	}

	c.send(map[string]any{"type": "aiApply"})
	msgs = c.until("view")
	if summary(msgs) != "aiProposal: | edited: | view:Dashboard" || msgs[0].Proposal != nil {
		t.Errorf("apply: %s", summary(msgs))
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "cards/dashboard/card.yaml")); !strings.Contains(string(data), "label: Export") {
		t.Error("applied proposal not saved")
	}
	c.send(map[string]any{"type": "aiApply"})
	if got := summary(c.until("view")); got != "error:there is no proposal to apply | view:Dashboard" {
		t.Errorf("second apply: %s", got)
	}

	// Discarding.
	c.send(map[string]any{"type": "aiAuthor", "request": "Anything else?"})
	if p := c.until("aiProposal"); p[len(p)-1].Proposal.Summary != "Nothing to do." {
		t.Error("second proposal")
	}
	c.view()
	c.send(map[string]any{"type": "aiDiscard"})
	if got := summary(c.until("view")); got != "aiProposal: | view:Dashboard" {
		t.Errorf("discard: %s", got)
	}
	c.send(map[string]any{"type": "aiAuthor", "request": "  "})
	if got := summary(c.until("view")); !strings.Contains(got, "say what you would like built") {
		t.Errorf("empty request: %s", got)
	}
}

func TestAICancel(t *testing.T) {
	f := &fakeModel{replies: []string{"block"}}
	ts, _ := startAIServer(t, f)
	c := dialAs(t, ts, "Ada")
	c.send(map[string]any{"type": "editStart"})
	c.untilEditor()
	c.view()
	c.send(map[string]any{"type": "aiAuthor", "request": "Something slow"})
	time.Sleep(100 * time.Millisecond)
	c.send(map[string]any{"type": "aiCancel"})
	if got := summary(c.until("view")); got != "error:stopped | view:Dashboard" {
		t.Errorf("cancel: %s", got)
	}
}

func TestAIScript(t *testing.T) {
	f := &fakeModel{replies: []string{
		msg("end_turn", txt("It refreshes the table when the card opens.")),
		msg("end_turn", txt(`{"script":"on openCard\n  send refresh\nend openCard","summary":"Fixed it."}`)),
	}}
	ts, _ := startAIServer(t, f)
	c := dialAs(t, ts, "Ada")

	// The checker runs on the unsaved text the editor holds.
	c.send(map[string]any{"type": "aiScript", "mode": "explain", "op": map[string]any{"card": "dashboard"}, "text": "on openCard\n  notify nope\nend openCard\n"})
	msgs := c.until("aiResult")
	if msgs[len(msgs)-1].Explanation != "It refreshes the table when the card opens." {
		t.Errorf("explain = %+v", msgs[len(msgs)-1])
	}
	if !strings.Contains(f.requests[0], "nope is not set") || !strings.Contains(f.requests[0], "cards/dashboard/card.pat") {
		t.Errorf("explain request should carry the unsaved text's diagnostics: %s", f.requests[0])
	}
	c.view()

	c.send(map[string]any{"type": "aiScript", "mode": "fix", "op": map[string]any{"card": "dashboard"}, "text": "on openCard\n  notify nope\nend openCard\n"})
	msgs = c.until("aiResult")
	if fix := msgs[len(msgs)-1].Fix; fix == nil || fix.Script != "on openCard\n  send refresh\nend openCard\n" || fix.Summary != "Fixed it." {
		t.Errorf("fix = %+v", fix)
	}
	c.view()

	for _, tt := range []struct {
		m    map[string]any
		want string
	}{
		{map[string]any{"type": "aiScript", "mode": "poem", "op": map[string]any{"card": "dashboard"}, "text": "x"}, `unknown mode "poem"`},
		{map[string]any{"type": "aiScript", "mode": "explain"}, "missing op"},
		{map[string]any{"type": "aiScript", "mode": "explain", "op": map[string]any{"card": "nope"}, "text": "x"}, `no card "nope"`},
	} {
		c.send(tt.m)
		if got := summary(c.until("view")); !strings.Contains(got, tt.want) {
			t.Errorf("%v: %s", tt.m, got)
		}
	}
}

func TestAIDisabled(t *testing.T) {
	ts, _ := startEditableServer(t) // editor, no AI
	c := dialAs(t, ts, "Ada")
	c.send(map[string]any{"type": "aiScript", "mode": "explain", "op": map[string]any{}, "text": ""})
	if got := summary(c.until("view")); got != "error:the AI features are not enabled on this server | view:Dashboard" {
		t.Errorf("got %s", got)
	}
}
