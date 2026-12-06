package server

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

// startEditableServer serves a copy of the example with editing on. Each
// connection's user name comes from ?name=.
func startEditableServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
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
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	srv := New(rt, Options{
		Assets: fstest.MapFS{"index.html": {Data: []byte("x")}},
		User: func(r *http.Request) *interp.Record {
			return interp.NewRecord().Set("name", interp.Text(r.URL.Query().Get("name")))
		},
		Editor:  edit.NewEditor(dir, rt),
		Players: testPlayers(t),
	})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return ts, dir
}

func dialAs(t *testing.T, ts *httptest.Server, name string) *client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?name="+name, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	c := &client{t: t, ws: ws}
	c.view()
	if m := c.read(); m.Type != "editor" || !m.Editor.Available || m.Editor.Editing {
		t.Fatalf("initial editor state = %+v", m.Editor)
	}
	return c
}

// untilEditor reads up to the next editor state message.
func (c *client) untilEditor() *editorState {
	c.t.Helper()
	msgs := c.until("editor")
	return msgs[len(msgs)-1].Editor
}

func TestEditing(t *testing.T) {
	ts, dir := startEditableServer(t)
	ada, grace := dialAs(t, ts, "Ada"), dialAs(t, ts, "Grace")

	// Editing needs the lock.
	ada.send(map[string]any{"type": "edit", "op": map[string]any{"op": "renameCard", "card": "dashboard", "name": "X"}})
	if got := summary(ada.until("view")); got != "error:start editing first | view:Dashboard" {
		t.Errorf("edit without lock: %s", got)
	}

	// The acting tab gets the new lock state, then its usual view.
	ada.send(map[string]any{"type": "editStart"})
	if e := ada.untilEditor(); !e.Editing || e.By != "Ada" {
		t.Errorf("ada's state = %+v", e)
	}
	if m := ada.read(); m.Type != "edited" || m.Outcome.Diagnostics == nil || len(m.Outcome.Diagnostics) != 0 {
		t.Errorf("starting to edit should send the (empty) diagnostics: %+v", m)
	}
	ada.view()
	if e := grace.untilEditor(); e.Editing || e.By != "Ada" {
		t.Errorf("grace's state = %+v", e)
	}
	grace.send(map[string]any{"type": "editStart"})
	if got := summary(grace.until("view")); got != "error:Ada is editing this stack | view:Dashboard" {
		t.Errorf("second editor: %s", got)
	}

	// An edit reaches the disk, the editor, and the other tab.
	ada.send(map[string]any{"type": "edit", "op": map[string]any{
		"op": "addPart", "card": "dashboard", "set": map[string]any{"kind": "button", "label": "Export"},
	}})
	msgs := ada.until("view")
	if len(msgs) < 2 || msgs[0].Type != "edited" || msgs[0].Outcome.Result.Part != "button" {
		t.Fatalf("edit reply: %s", summary(msgs))
	}
	if last := msgs[len(msgs)-1].View.Parts; last[len(last)-1].Label != "Export" || last[len(last)-1].Owner != "card" {
		t.Errorf("ada's view: %+v", last[len(last)-1])
	}
	gv := grace.view()
	if p := gv.Parts[len(gv.Parts)-1]; p.ID != "button" || p.Label != "Export" {
		t.Errorf("grace's view: %+v", p)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "cards/dashboard/card.yaml")); !strings.Contains(string(data), "label: Export") {
		t.Errorf("card.yaml:\n%s", data)
	}

	// A refused edit is an error and changes nothing.
	ada.send(map[string]any{"type": "edit", "op": map[string]any{"op": "updatePart", "card": "dashboard", "part": "button", "set": map[string]any{"span": 40}}})
	if got := summary(ada.until("view")); !strings.HasPrefix(got, "error:") || !strings.Contains(got, "fall outside") {
		t.Errorf("refused edit: %s", got)
	}

	// Scripts: fetch, then save one with a checker error.
	ada.send(map[string]any{"type": "script", "op": map[string]any{"card": "dashboard"}})
	msgs = ada.until("script")
	if sc := msgs[len(msgs)-1].Script; sc.Path != "cards/dashboard/card.pat" || !strings.Contains(sc.Text, "on openCard") {
		t.Errorf("script = %+v", sc)
	}
	ada.view()
	ada.send(map[string]any{"type": "edit", "op": map[string]any{"op": "setScript", "card": "dashboard", "part": "button", "script": "on click\n  notify nope\nend click\n"}})
	msgs = ada.until("edited")
	if d := msgs[len(msgs)-1].Outcome.Diagnostics; len(d) != 1 || d[0].Message != "nope is not set" {
		t.Errorf("diagnostics = %+v", d)
	}
	if v := ada.view(); !v.Parts[len(v.Parts)-1].HasScript {
		t.Error("part should have a script now")
	}
	ada.send(map[string]any{"type": "edit"})
	if got := summary(ada.until("view")); got != "error:missing op | view:Dashboard" {
		t.Errorf("missing op: %s", got)
	}

	// Undo and redo reverse and repeat this tab's edits.
	ada.send(map[string]any{"type": "undo"})
	msgs = ada.until("view")
	if o := msgs[0].Outcome; msgs[0].Type != "edited" || o.Undid != "Write the script of part button on card dashboard" || o.Redo != o.Undid || o.Undo != `Add button "Export" to card dashboard` {
		t.Errorf("undo: %s %+v", summary(msgs), msgs[0].Outcome)
	}
	if v := msgs[len(msgs)-1].View; v.Parts[len(v.Parts)-1].HasScript {
		t.Error("undo should remove the script")
	}
	ada.send(map[string]any{"type": "redo"})
	if msgs = ada.until("view"); msgs[0].Outcome == nil || msgs[0].Outcome.Redid != "Write the script of part button on card dashboard" {
		t.Errorf("redo: %s", summary(msgs))
	}
	ada.send(map[string]any{"type": "redo"})
	if got := summary(ada.until("view")); got != "error:there is nothing to redo | view:Dashboard" {
		t.Errorf("redo past the end: %s", got)
	}

	// Stopping, or leaving, releases the lock for everyone.
	ada.send(map[string]any{"type": "editStop"})
	ada.untilEditor()
	ada.view()
	if e := grace.untilEditor(); e.By != "" {
		t.Errorf("after stop: %+v", e)
	}
	grace.send(map[string]any{"type": "editStart"})
	if e := grace.untilEditor(); !e.Editing {
		t.Errorf("grace could not take the lock: %+v", e)
	}
	if m := grace.read(); m.Type != "edited" || len(m.Outcome.Diagnostics) != 1 {
		t.Errorf("grace should see the script error ada left: %+v", m.Outcome)
	}
	if e := ada.untilEditor(); e.By != "Grace" || e.Editing {
		t.Errorf("ada sees %+v", e)
	}
	grace.ws.Close(websocket.StatusNormalClosure, "bye")
	if e := ada.untilEditor(); e.By != "" {
		t.Errorf("after grace left: %+v", e)
	}
}

func TestEditingDisabled(t *testing.T) {
	ts := startServer(t) // no editor
	c := dial(t, ts)
	c.view()
	if m := c.read(); m.Type != "editor" || m.Editor.Available {
		t.Errorf("editor state = %+v", m.Editor)
	}
	c.send(map[string]any{"type": "editStart"})
	if got := summary(c.until("view")); got != "error:editing is not enabled on this server | view:Dashboard" {
		t.Errorf("got %s", got)
	}
}

// Hidden parts' contents reach only the tab that is editing (issue #28).
func TestHiddenPartsStayHidden(t *testing.T) {
	ts, _ := startEditableServer(t)
	ada, grace := dialAs(t, ts, "Ada"), dialAs(t, ts, "Grace")
	part := func(v *runtime.View) runtime.PartView {
		t.Helper()
		for _, p := range v.Parts {
			if p.ID == "text" {
				return p
			}
		}
		t.Fatalf("no hidden part in %+v", v.Parts)
		return runtime.PartView{}
	}

	ada.send(map[string]any{"type": "editStart"})
	ada.view()
	ada.send(map[string]any{"type": "edit", "op": map[string]any{
		"op": "addPart", "card": "dashboard", "set": map[string]any{"kind": "text", "label": "The answer is ROPE", "visible": false},
	}})
	if p := part(ada.view()); p.Label != "The answer is ROPE" || p.Visible {
		t.Errorf("the editor's view: %+v", p)
	}
	gv := grace.view()
	if p := part(gv); p.Label != "" || p.Value != nil || p.Visible || p.Row == 0 {
		t.Errorf("a browsing tab's view: %+v", p)
	}
	// Email templates are for the editor too.
	if gv.Emails != nil {
		t.Errorf("a browsing tab got email templates: %+v", gv.Emails)
	}
	ada.send(map[string]any{"type": "editStop"})
	if p := part(ada.view()); p.Label != "" {
		t.Errorf("after editing: %+v", p)
	}
}
