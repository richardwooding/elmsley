package edit

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

var ctx = context.Background()

// copyExample copies the refunds example to a temp directory.
func copyExample(t *testing.T) string {
	t.Helper()
	src := "../../examples/refunds"
	dir := t.TempDir()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(dst), 0o755)
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func str(s string) *string { return &s }
func num(n int) *int       { return &n }
func flag(b bool) *bool    { return &b }

func load(t *testing.T, dir string) *stack.Stack {
	t.Helper()
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func exists(dir, rel string) bool {
	_, err := os.Stat(filepath.Join(dir, rel))
	return err == nil
}

func TestApply(t *testing.T) {
	s := load(t, copyExample(t))

	res, err := Apply(s, Op{Op: "addPart", Card: "dashboard", Set: &PartChanges{Kind: str("button"), Label: str("Export")}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Part != "button" {
		t.Errorf("new part ID = %q", res.Part)
	}
	p := findPart(s.Card("dashboard").Parts, "button")
	if p.ID != "button" || p.Row != 11 || p.Label != "Export" {
		t.Errorf("new part = %+v (row should be below the others)", p)
	}
	res, _ = Apply(s, Op{Op: "addPart", Card: "dashboard", Set: &PartChanges{Kind: str("button")}})
	if res.Part != "button-2" {
		t.Errorf("second ID = %q", res.Part)
	}

	if _, err := Apply(s, Op{Op: "updatePart", Card: "dashboard", Part: "button", Set: &PartChanges{
		Row: num(1), Col: num(9), Span: num(4), Visible: flag(false), Enabled: flag(true), Props: map[string]any{"style": "primary"},
	}}); err != nil {
		t.Fatal(err)
	}
	if p.Row != 1 || p.Col != 9 || p.Span != 4 || p.Visible == nil || *p.Visible || p.Enabled != nil || p.Props["style"] != "primary" {
		t.Errorf("updated part = %+v", p)
	}
	Apply(s, Op{Op: "updatePart", Card: "dashboard", Part: "button", Set: &PartChanges{Visible: flag(true), Props: map[string]any{}}})
	if p.Visible != nil || p.Props != nil {
		t.Errorf("defaults should be left out: %+v", p)
	}

	if _, err := Apply(s, Op{Op: "setScript", Card: "dashboard", Part: "button", Script: str("on click\n  notify 1\nend click")}); err != nil {
		t.Fatal(err)
	}
	if p.Script == nil || p.Script.Path != "cards/dashboard/parts/button.pat" || !strings.HasSuffix(string(p.Script.Source), "end click\n") {
		t.Errorf("script = %+v", p.Script)
	}
	Apply(s, Op{Op: "setScript", Script: str("on openStack\nend openStack\n")})
	if s.Script == nil || s.Script.Path != "stack.pat" {
		t.Errorf("stack script = %+v", s.Script)
	}
	Apply(s, Op{Op: "setScript", Background: "summary", Script: str("-- hi\n")})
	if s.Background("summary").Script.Path != "backgrounds/summary/background.pat" {
		t.Error("background script path")
	}
	Apply(s, Op{Op: "setScript", Card: "dashboard", Part: "button", Script: str("  \n")})
	if p.Script != nil {
		t.Error("blank script should remove it")
	}

	if _, err := Apply(s, Op{Op: "deletePart", Card: "dashboard", Part: "button-2"}); err != nil || findPart(s.Card("dashboard").Parts, "button-2") != nil {
		t.Errorf("delete: %v, %d parts", err, len(s.Card("dashboard").Parts))
	}

	res, err = Apply(s, Op{Op: "addCard", Name: "Weekly Report!", Background: "summary"})
	if err != nil || res.Card != "weekly-report" || s.Cards[1].ID != "weekly-report" {
		t.Errorf("addCard: %+v %v", res, err)
	}
	res, _ = Apply(s, Op{Op: "addCard", Name: "Weekly report"})
	if res.Card != "weekly-report-2" {
		t.Errorf("second card ID = %q", res.Card)
	}
	if res, _ := Apply(s, Op{Op: "addCard", Name: "2026 plan"}); res.Card != "card-2026-plan" {
		t.Errorf("numeric name ID = %q", res.Card)
	}
	Apply(s, Op{Op: "renameCard", Card: "weekly-report", Name: "Weekly"})
	if s.Card("weekly-report").Name != "Weekly" {
		t.Error("rename")
	}
	s.Start = "weekly-report-2"
	Apply(s, Op{Op: "deleteCard", Card: "weekly-report-2"})
	if s.Card("weekly-report-2") != nil || s.Start != "" {
		t.Errorf("deleteCard: start %q", s.Start)
	}
}

func TestApplyErrors(t *testing.T) {
	tests := []struct {
		op   Op
		want string
	}{
		{Op{Op: "frob"}, `unknown edit "frob"`},
		{Op{Op: "addPart", Card: "dashboard"}, "addPart needs set.kind"},
		{Op{Op: "addPart", Set: &PartChanges{Kind: str("button")}}, "name the card or background"},
		{Op{Op: "addPart", Card: "dashboard", Background: "summary", Set: &PartChanges{Kind: str("button")}}, "not both"},
		{Op{Op: "addPart", Card: "nope", Set: &PartChanges{Kind: str("button")}}, `no card "nope"`},
		{Op{Op: "addPart", Background: "nope", Set: &PartChanges{Kind: str("button")}}, `no background "nope"`},
		{Op{Op: "addPart", Card: "dashboard", Part: "refresh", Set: &PartChanges{Kind: str("button")}}, `already a part "refresh"`},
		{Op{Op: "addPart", Card: "dashboard", Set: &PartChanges{Kind: str("slider")}}, "kind must be one of"},
		{Op{Op: "addPart", Card: "dashboard", Part: "Bad ID", Set: &PartChanges{Kind: str("button")}}, "must be lower-case kebab-case"},
		{Op{Op: "updatePart", Card: "dashboard", Part: "nope", Set: &PartChanges{}}, `no part "nope"`},
		{Op{Op: "updatePart", Card: "dashboard", Part: "refresh"}, "updatePart needs set"},
		{Op{Op: "updatePart", Card: "dashboard", Part: "refresh", Set: &PartChanges{Col: num(12), Span: num(4)}}, "fall outside the 12-column grid"},
		{Op{Op: "updatePart", Card: "dashboard", Part: "refresh", Set: &PartChanges{Label: str("Pending refunds"), Kind: str("table")}}, `two table parts are labelled "Pending refunds"`},
		{Op{Op: "updatePart", Background: "refund-request", Part: "amount", Set: &PartChanges{Bind: str("nope")}}, `bind "nope" is not a field`},
		{Op{Op: "deletePart", Card: "dashboard", Part: "nope"}, `no part "nope"`},
		{Op{Op: "setScript", Card: "dashboard"}, "setScript needs script"},
		{Op{Op: "setScript", Part: "x", Script: str("")}, "the stack has no parts"},
		{Op{Op: "setScript", Card: "dashboard", Part: "nope", Script: str("")}, `no part "nope"`},
		{Op{Op: "addCard"}, "addCard needs a name"},
		{Op{Op: "addCard", Name: "X", Card: "dashboard"}, `already a card "dashboard"`},
		{Op{Op: "addCard", Name: "X", Background: "refund-request"}, "is bound to a data source"},
		{Op{Op: "renameCard", Card: "nope", Name: "X"}, `no card "nope"`},
		{Op{Op: "renameCard", Card: "dashboard", Name: " "}, "a card needs a name"},
		{Op{Op: "deleteCard", Card: "nope"}, `no card "nope"`},
	}
	for _, tt := range tests {
		s := load(t, copyExample(t))
		if _, err := Apply(s, tt.op); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%+v: got %v, want %q", tt.op, err, tt.want)
		}
	}
}

type quietClient struct{}

func (quietClient) Notify(context.Context, string) error              { return nil }
func (quietClient) Ask(context.Context, string) (string, bool, error) { return "", false, nil }
func (quietClient) Confirm(context.Context, string) (bool, error)     { return false, nil }

func TestEditor(t *testing.T) {
	dir := copyExample(t)
	s := load(t, dir)
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	ed := NewEditor(dir, rt)

	// A session already open before the edit.
	sess, err := rt.NewSession(ctx, quietClient{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := ed.Apply("a", Op{Op: "addCard", Name: "X"}); !errors.Is(err, ErrNotEditing) {
		t.Errorf("edit without lock: %v", err)
	}
	if err := ed.Lock("a", "Ada"); err != nil {
		t.Fatal(err)
	}
	if err := ed.Lock("a", "Ada"); err != nil {
		t.Errorf("relocking: %v", err)
	}
	var locked *LockedError
	if err := ed.Lock("b", "Grace"); !errors.As(err, &locked) || locked.By != "Ada" || err.Error() != "Ada is editing this stack" {
		t.Errorf("second editor: %v", err)
	}
	if ed.Holder() != "Ada" {
		t.Errorf("holder = %q", ed.Holder())
	}

	out, err := ed.Apply("a", Op{Op: "addPart", Card: "dashboard", Set: &PartChanges{Kind: str("text"), Label: str("Hello")}})
	if err != nil || out.Result.Part != "text" || out.ReloadError != "" || len(out.Diagnostics) != 0 {
		t.Fatalf("addPart: %+v %v", out, err)
	}
	// Saved to disk...
	if p := findPart(load(t, dir).Card("dashboard").Parts, "text"); p == nil || p.Label != "Hello" {
		t.Errorf("on disk: %+v", p)
	}
	// ...and the open session sees it at its next event.
	v, err := sess.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if last := v.Parts[len(v.Parts)-1]; last.ID != "text" || last.Label != "Hello" {
		t.Errorf("session view: %+v", last)
	}

	// A script with a mistake is saved and reported; one with a syntax
	// error is saved, but the last good version keeps running.
	out, err = ed.Apply("a", Op{Op: "setScript", Card: "dashboard", Part: "text", Script: str("on click\n  notify nope\nend click\n")})
	if err != nil || len(out.Diagnostics) != 1 || out.Diagnostics[0] != (Diagnostic{File: "cards/dashboard/parts/text.pat", Line: 2, Col: 10, Severity: "error", Message: "nope is not set"}) {
		t.Errorf("checker diagnostics: %+v %v", out, err)
	}
	out, err = ed.Apply("a", Op{Op: "setScript", Card: "dashboard", Part: "text", Script: str("on click\n  set x = 1\nend click\n")})
	if err != nil || !strings.Contains(out.ReloadError, "cards/dashboard/parts/text.pat:2:9") || len(out.Diagnostics) == 0 {
		t.Errorf("syntax error: %+v %v", out, err)
	}
	if text, path, err := ed.Script(Op{Card: "dashboard", Part: "text"}); err != nil || path != "cards/dashboard/parts/text.pat" || !strings.Contains(text, "set x = 1") {
		t.Errorf("Script = %q %q %v", text, path, err)
	}
	if text, path, _ := ed.Script(Op{Background: "summary"}); text != "" || path != "backgrounds/summary/background.pat" {
		t.Errorf("missing script = %q %q", text, path)
	}
	if diags, err := ed.Check(); err != nil || len(diags) == 0 {
		t.Errorf("Check = %v %v", diags, err)
	}

	// A refused edit leaves the files as they were.
	before, _ := os.ReadFile(filepath.Join(dir, "cards/dashboard/card.yaml"))
	if _, err := ed.Apply("a", Op{Op: "updatePart", Card: "dashboard", Part: "text", Set: &PartChanges{Span: num(40)}}); err == nil {
		t.Error("invalid edit should be refused")
	}
	after, _ := os.ReadFile(filepath.Join(dir, "cards/dashboard/card.yaml"))
	if string(before) != string(after) {
		t.Error("refused edit changed the file")
	}

	// Deleting removes files, but not ones the stack format does not own.
	os.WriteFile(filepath.Join(dir, "cards/dashboard/NOTES.md"), []byte("keep me"), 0o644)
	ed.Apply("a", Op{Op: "deletePart", Card: "dashboard", Part: "text"})
	if exists(dir, "cards/dashboard/parts/text.pat") {
		t.Error("deleted part's script is still on disk")
	}
	if _, err := ed.Apply("a", Op{Op: "deleteCard", Card: "dashboard"}); err != nil {
		t.Fatal(err)
	}
	if exists(dir, "cards/dashboard/card.yaml") || exists(dir, "cards/dashboard/card.pat") || exists(dir, "cards/dashboard/parts") || !exists(dir, "cards/dashboard/NOTES.md") {
		t.Error("deleteCard should remove the card's files and keep NOTES.md")
	}
	// The session's card is gone, so it goes back to the start.
	if v, err := sess.View(ctx); err != nil || v.Kind != "record" {
		t.Errorf("after deleting the session's card: %+v %v", v, err)
	}

	ed.Unlock("b") // not the holder: no effect
	if ed.Holder() != "Ada" {
		t.Error("unlock by non-holder released the lock")
	}
	ed.Unlock("a")
	if ed.Holder() != "" || ed.Lock("b", "Grace") != nil {
		t.Error("lock not released")
	}
}

func TestEditorRecordsSurviveReload(t *testing.T) {
	dir := copyExample(t)
	s := load(t, dir)
	rt, _ := runtime.New(s, runtime.NewMemStore(s))
	ed := NewEditor(dir, rt)
	ed.Lock("a", "Ada")

	sess, _ := rt.NewSession(ctx, quietClient{}, nil)
	sess.GoToCard(ctx, "refund-request")
	sess.Change(ctx, "reason", "edited before reload")

	// An edit to the background reloads; the open record and its unsaved
	// change carry over, and saving still works.
	if _, err := ed.Apply("a", Op{Op: "updatePart", Background: "refund-request", Part: "reason", Set: &PartChanges{Label: str("Why")}}); err != nil {
		t.Fatal(err)
	}
	v, err := sess.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Dirty {
		t.Error("unsaved change lost on reload")
	}
	if err := sess.SaveRecord(ctx); err != nil {
		t.Fatal(err)
	}
	stored, _ := rt.Store.Get(ctx, rt.Stack().Background("refund-request"), interp.Number(1))
	if stored.Get("reason") != interp.Text("edited before reload") {
		t.Errorf("stored = %s", interp.FormatText(stored))
	}
}

func TestUndo(t *testing.T) {
	dir := copyExample(t)
	s := load(t, dir)
	rt, _ := runtime.New(s, runtime.NewMemStore(s))
	ed := NewEditor(dir, rt)
	if _, err := ed.Undo("a"); !errors.Is(err, ErrNotEditing) {
		t.Errorf("undo without lock: %v", err)
	}
	ed.Lock("a", "Ada")
	if _, err := ed.Undo("a"); err == nil || err.Error() != "there is nothing to undo" {
		t.Errorf("undo with no history: %v", err)
	}
	start, err := readFiles(dir)
	if err != nil {
		t.Fatal(err)
	}

	script := "on click\n  notify \"hi\"\nend click\n"
	ops := []Op{
		{Op: "addPart", Card: "dashboard", Part: "export", Set: &PartChanges{Kind: str("button"), Label: str("Export"), Row: num(12)}},
		{Op: "setScript", Card: "dashboard", Part: "export", Script: &script},
		{Op: "updatePart", Card: "dashboard", Part: "export", Set: &PartChanges{Label: str("Download")}},
	}
	var out Outcome
	for _, op := range ops {
		if out, err = ed.Apply("a", op); err != nil {
			t.Fatal(err)
		}
	}
	if want := `Change part export on card dashboard: label to "Download"`; out.Undo != want || out.Redo != "" {
		t.Errorf("after edits: undo %q, redo %q", out.Undo, out.Redo)
	}

	// Undoing every edit restores the files exactly, script file included.
	var undid []string
	for range ops {
		out, err := ed.Undo("a")
		if err != nil {
			t.Fatal(err)
		}
		undid = append(undid, out.Undid)
	}
	if got := strings.Join(undid, "; "); got != `Change part export on card dashboard: label to "Download"; Write the script of part export on card dashboard; Add button "Export" to card dashboard` {
		t.Errorf("undid: %s", got)
	}
	if now, _ := readFiles(dir); !maps.Equal(now, start) {
		t.Error("undoing everything did not restore the files")
	}
	if exists(dir, "cards/dashboard/parts/export.pat") {
		t.Error("the part's script is still on disk")
	}
	if u, r := ed.History("a"); u != "" || r != `Add button "Export" to card dashboard` {
		t.Errorf("history after undo: %q, %q", u, r)
	}

	// Redo repeats them; the runtime serves the result.
	for range ops {
		if _, err := ed.Redo("a"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ed.Redo("a"); err == nil || err.Error() != "there is nothing to redo" {
		t.Errorf("redo past the end: %v", err)
	}
	if p := findPart(load(t, dir).Card("dashboard").Parts, "export"); p == nil || p.Label != "Download" || p.Script == nil {
		t.Errorf("after redo: %+v", p)
	}
	sess, _ := rt.NewSession(ctx, quietClient{}, nil)
	sess.GoToCard(ctx, "dashboard")
	v, _ := sess.View(ctx)
	if !strings.Contains(fmtParts(v), "export:Download") {
		t.Errorf("runtime parts: %s", fmtParts(v))
	}

	// A new edit clears what could be redone.
	ed.Undo("a")
	out, _ = ed.Apply("a", Op{Op: "renameCard", Card: "dashboard", Name: "Home"})
	if out.Redo != "" {
		t.Errorf("redo after a new edit: %q", out.Redo)
	}

	// Files changed by something else end the history.
	os.WriteFile(filepath.Join(dir, "cards/dashboard/card.pat"), []byte("on openCard\nend openCard\n"), 0o644)
	if _, err := ed.Undo("a"); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Errorf("undo after an outside change: %v", err)
	}
	if u, r := ed.History("a"); u != "" || r != "" {
		t.Errorf("history after an outside change: %q, %q", u, r)
	}

	// Another editor starts with no history.
	ed.Apply("a", Op{Op: "renameCard", Card: "dashboard", Name: "Start"})
	ed.Unlock("a")
	ed.Lock("b", "Bo")
	if u, _ := ed.History("b"); u != "" {
		t.Errorf("new editor's history: %q", u)
	}
}

func fmtParts(v *runtime.View) string {
	var out []string
	for _, p := range v.Parts {
		out = append(out, p.ID+":"+p.Label)
	}
	return strings.Join(out, " ")
}

func TestSchemaEdits(t *testing.T) {
	// Like the editor, apply each op to a fresh copy and save it only if it
	// is accepted.
	dir := copyExample(t)
	s := load(t, dir)
	bg := func(id string) *stack.Background { return s.Background(id) }
	run := func(op Op, wantErr string) {
		t.Helper()
		fresh := load(t, dir)
		_, err := Apply(fresh, op)
		switch {
		case wantErr == "" && err != nil:
			t.Fatalf("%s: %v", Describe(op), err)
		case wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)):
			t.Fatalf("%s: got %v, want error containing %q", Describe(op), err, wantErr)
		case err == nil:
			if err := stack.Save(fresh, dir); err != nil {
				t.Fatal(err)
			}
		}
		s = load(t, dir)
	}
	text, number := stack.Text, stack.Number

	// Adding a field.
	run(Op{Op: "addField", Background: "refund-request", FieldSet: &FieldChanges{Name: str("note"), Type: &text, Label: str("Note")}}, "")
	if f := bg("refund-request").Field("note"); f == nil || f.Label != "Note" {
		t.Errorf("note = %+v", f)
	}
	run(Op{Op: "addField", Background: "refund-request", FieldSet: &FieldChanges{Name: str("note"), Type: &text}}, `already has a field "note"`)
	run(Op{Op: "addField", Background: "refund-request", FieldSet: &FieldChanges{Name: str("bad name"), Type: &text}}, "names must be identifiers")
	run(Op{Op: "addField", Background: "refund-request", FieldSet: &FieldChanges{Name: str("x")}}, "needs fieldSet.name and fieldSet.type")

	// Renaming carries over to the bound part and the seed records.
	run(Op{Op: "updateField", Background: "refund-request", Field: "reason", FieldSet: &FieldChanges{Name: str("why")}}, "")
	if p := findPart(bg("refund-request").Parts, "reason"); p.Bind != "why" {
		t.Errorf("part bind = %q", p.Bind)
	}
	if rec := bg("refund-request").Seed[0]; rec["why"] != "Arrived damaged." || rec["reason"] != nil {
		t.Errorf("seed after rename = %v", rec)
	}

	// Changing type converts sample values, dropping those that cannot be.
	run(Op{Op: "updateField", Background: "refund-request", Field: "amount", FieldSet: &FieldChanges{Type: &text}}, "")
	if v := bg("refund-request").Seed[0]["amount"]; v != "120" {
		t.Errorf("amount as text = %#v", v)
	}
	run(Op{Op: "updateField", Background: "refund-request", Field: "amount", FieldSet: &FieldChanges{Type: &number}}, "")
	if v := bg("refund-request").Seed[0]["amount"]; v != 120 {
		t.Errorf("amount as number = %#v", v)
	}
	run(Op{Op: "updateField", Background: "refund-request", Field: "why", FieldSet: &FieldChanges{Type: &number}}, "")
	if _, ok := bg("refund-request").Seed[0]["why"]; ok {
		t.Error("text that is not a number should be dropped")
	}
	run(Op{Op: "updateField", Background: "refund-request", Field: "status", FieldSet: &FieldChanges{Enum: &[]string{"pending", "approved", "rejected", "held"}, Required: flag(true)}}, "")
	if f := bg("refund-request").Field("status"); len(f.Enum) != 4 || !f.Required {
		t.Errorf("status = %+v", f)
	}
	run(Op{Op: "updateField", Background: "refund-request", Field: "nope", FieldSet: &FieldChanges{}}, `has no field "nope"`)
	run(Op{Op: "updateField", Background: "refund-request", Field: "why", FieldSet: &FieldChanges{Name: str("status")}}, `already has a field "status"`)

	// Deleting: not the key, nor a field a part shows.
	run(Op{Op: "deleteField", Background: "refund-request", Field: "id"}, "is the key")
	run(Op{Op: "deleteField", Background: "refund-request", Field: "why"}, "why")
	run(Op{Op: "deleteField", Background: "refund-request", Field: "note"}, "")
	if bg("refund-request").Field("note") != nil {
		t.Error("note should be gone")
	}

	// An unbound background's cards follow a rename.
	run(Op{Op: "updateField", Background: "summary", Field: "title", FieldSet: &FieldChanges{Name: str("heading")}}, "")
	if c := s.Card("dashboard"); c.Values["heading"] != "Refunds awaiting review" || c.Values["title"] != nil {
		t.Errorf("card values = %v", c.Values)
	}

	// Background settings and sources.
	run(Op{Op: "updateBackground", Background: "summary", BackgroundSet: &BackgroundChanges{Name: str("Overview")}}, "")
	if bg("summary").Name != "Overview" {
		t.Errorf("name = %q", bg("summary").Name)
	}
	run(Op{Op: "updateBackground", Background: "summary", BackgroundSet: &BackgroundChanges{Name: str(" ")}}, "needs a name")
	run(Op{Op: "updateBackground", Background: "refund-request", BackgroundSet: &BackgroundChanges{Source: str("")}}, "table needs a source")
	run(Op{Op: "updateBackground", Background: "refund-request", BackgroundSet: &BackgroundChanges{Table: str("refunds")}}, "")
	if bg("refund-request").Table != "refunds" {
		t.Errorf("table = %q", bg("refund-request").Table)
	}
	run(Op{Op: "setSource", Name: "crm", Kind: "rest"}, "")
	run(Op{Op: "updateBackground", Background: "refund-request", BackgroundSet: &BackgroundChanges{Source: str("crm")}}, "table is only for postgres and sqlite sources")
	run(Op{Op: "setSource", Name: "billing-db"}, `source "billing-db" is not defined`)
	run(Op{Op: "setSource", Name: "crm", Kind: "grpc"}, "postgres or rest")
	run(Op{Op: "setSource", Name: "Bad_Name", Kind: "rest"}, "Bad_Name")
	run(Op{Op: "setSource", Name: "crm"}, "")
	if s.Sources["crm"] != nil {
		t.Error("crm should be removed")
	}
	run(Op{Op: "setSource", Name: "crm"}, `no source "crm"`)
	run(Op{Op: "addField", Background: "nope", FieldSet: &FieldChanges{Name: str("x"), Type: &text}}, `no background "nope"`)

	// A sqlite source, and a background bound to it with no table name.
	run(Op{Op: "setSource", Name: "local", Kind: "sqlite"}, "")
	if s.Sources["local"] == nil || s.Sources["local"].Kind != stack.SQLite {
		t.Fatalf("sources = %v", s.Sources)
	}
	run(Op{Op: "updateBackground", Background: "refund-request", BackgroundSet: &BackgroundChanges{Source: str("local"), Table: str("")}}, "")
	if b := bg("refund-request"); b.Source != "local" || b.Table != "" {
		t.Errorf("refund-request is bound to %q, table %q", b.Source, b.Table)
	}
	run(Op{Op: "setSource", Name: "x", Kind: "mysql"}, "a source's kind is sqlite, postgres or rest")
}

func TestDescribeSchemaOps(t *testing.T) {
	text := stack.Text
	tests := []struct {
		op   Op
		want string
	}{
		{Op{Op: "addField", Background: "b", FieldSet: &FieldChanges{Name: str("note"), Type: &text}}, "Add text field note to background b"},
		{Op{Op: "updateField", Background: "b", Field: "a", FieldSet: &FieldChanges{Name: str("c"), Label: str("C")}}, `Change field a of background b: rename to c, label to "C"`},
		{Op{Op: "updateField", Background: "b", Field: "a", FieldSet: &FieldChanges{}}, "Change field a of background b"},
		{Op{Op: "deleteField", Background: "b", Field: "a"}, "Delete field a from background b"},
		{Op{Op: "updateBackground", Background: "b", BackgroundSet: &BackgroundChanges{Source: str("db"), Table: str("t")}}, `Change background b: source to "db", table to "t"`},
		{Op{Op: "setSource", Name: "crm", Kind: "rest"}, "Set source crm to rest"},
		{Op{Op: "setSource", Name: "crm"}, "Remove source crm"},
	}
	for _, tt := range tests {
		if got := Describe(tt.op); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

// MCP settings are edited by setMCP and setAction, and actions follow the
// buttons they name through other edits (issue #22).
func TestMCPEdits(t *testing.T) {
	actions := func(s *stack.Stack) string {
		if s.MCP == nil {
			return "no mcp"
		}
		return s.MCP.Records + " " + strings.Join(s.MCP.Actions, ",")
	}
	dir := copyExample(t) // records: write, actions [approve, reject]
	steps := []struct {
		op   Op
		want string // actions after, or an error
	}{
		{Op{Op: "setMCP", MCPSet: &MCPChanges{Records: str("read")}}, "read approve,reject"},
		{Op{Op: "setAction", Background: "refund-request", Part: "approve", Agents: flag(false)}, "read reject"},
		{Op{Op: "setAction", Background: "refund-request", Part: "approve", Agents: flag(true)}, "read reject,approve"},
		{Op{Op: "setAction", Background: "refund-request", Part: "approve", Agents: flag(true)}, "read reject,approve"}, // already listed
		{Op{Op: "setAction", Card: "dashboard", Part: "refresh", Agents: flag(true)}, "read reject,approve,refresh"},
		{Op{Op: "setAction", Card: "dashboard", Part: "pending", Agents: flag(true)}, "error: only buttons can be pressed by agents; pending is a table"},
		{Op{Op: "setAction", Card: "dashboard", Part: "refresh"}, "error: setAction needs agents (true or false)"},
		// A second "approve" makes the bare entry ambiguous, so it is written in full.
		{Op{Op: "addPart", Card: "dashboard", Part: "approve", Set: &PartChanges{Kind: str("button")}}, "read reject,refund-request/approve,refresh"},
		// A new action on a shared ID is written in full from the start.
		{Op{Op: "setAction", Card: "dashboard", Part: "approve", Agents: flag(true)}, "read reject,refund-request/approve,refresh,dashboard/approve"},
		// Deleting a button, its card, or making it something else drops its entry.
		{Op{Op: "deletePart", Background: "refund-request", Part: "reject"}, "read refund-request/approve,refresh,dashboard/approve"},
		{Op{Op: "updatePart", Card: "dashboard", Part: "refresh", Set: &PartChanges{Kind: str("text")}}, "read refund-request/approve,dashboard/approve"},
		{Op{Op: "deleteCard", Card: "dashboard"}, "read refund-request/approve"},
		// setMCP is taken as written, so a bad list is refused.
		{Op{Op: "setMCP", MCPSet: &MCPChanges{Actions: &[]string{"nope"}}}, `error: mcp: action "nope" names no part`},
		{Op{Op: "setMCP", MCPSet: &MCPChanges{Records: str("all")}}, `error: mcp: records must be none, read or write, not "all"`},
		{Op{Op: "setMCP"}, "error: setMCP needs mcpSet"},
		// Offering nothing removes the section.
		{Op{Op: "setMCP", MCPSet: &MCPChanges{Records: str("none"), Actions: &[]string{}}}, "no mcp"},
		{Op{Op: "setAction", Background: "refund-request", Part: "approve", Agents: flag(true)}, " approve"},
	}
	for i, st := range steps {
		next := load(t, dir) // a fresh copy, as Apply may change it before refusing
		_, err := Apply(next, st.op)
		got := actions(next)
		if err != nil {
			got = "error: " + err.Error()
		} else if err := stack.Save(next, dir); err != nil {
			t.Fatal(err)
		}
		if got != st.want {
			t.Fatalf("step %d, %s:\ngot  %s\nwant %s", i, Describe(st.op), got, st.want)
		}
	}
}

// The mcp section is saved to stack.yaml and removed when it offers nothing.
func TestMCPEditsSave(t *testing.T) {
	dir := copyExample(t)
	s := load(t, dir)
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	ed := NewEditor(dir, rt)
	if err := ed.Lock("a", "Ada"); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		data, _ := os.ReadFile(filepath.Join(dir, "stack.yaml"))
		_, mcp, _ := strings.Cut(string(data), "mcp:")
		return strings.TrimSpace(mcp)
	}
	if _, err := ed.Apply("a", Op{Op: "setAction", Card: "dashboard", Part: "refresh", Agents: flag(true)}); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != "records: write\n  actions: [approve, reject, refresh]" {
		t.Errorf("stack.yaml mcp:\n%s", got)
	}
	if _, err := ed.Apply("a", Op{Op: "setMCP", MCPSet: &MCPChanges{Records: str("none"), Actions: &[]string{}}}); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != "" {
		t.Errorf("after removing:\n%s", got)
	}
	if _, err := ed.Undo("a"); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != "records: write\n  actions: [approve, reject, refresh]" {
		t.Errorf("after undo:\n%s", got)
	}
}

// Email templates are written and deleted by edits, which validate them
// (issue #20).
func TestEmailEdits(t *testing.T) {
	dir := copyExample(t)
	s := load(t, dir)
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	ed := NewEditor(dir, rt)
	if err := ed.Lock("a", "Ada"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		op   Op
		want string // the file afterwards, "-" for none, or an error
	}{
		{Op{Op: "setEmail", Name: "approved", EmailSet: &EmailChanges{Subject: str("Refund approved")}},
			"error: a new email template needs emailSet.subject and emailSet.body"},
		{Op{Op: "setEmail", Name: "approved", EmailSet: &EmailChanges{Background: str("refund-request"), Subject: str("Refund for order {{orderId}}"), Body: str("We refunded {{amount}}.\n")}},
			"background: refund-request\nsubject: Refund for order {{orderId}}\nbody: |\n  We refunded {{amount}}.\n"},
		{Op{Op: "setEmail", Name: "approved", EmailSet: &EmailChanges{Body: str("We refunded {{amont}}.\n")}},
			`error: body: {{amont}}: background refund-request has no field "amont"`},
		{Op{Op: "setEmail", Name: "Approved", EmailSet: &EmailChanges{Subject: str("s"), Body: str("b")}},
			`error: email template name "Approved" must be lower-case kebab-case, like overdue-reminder`},
		{Op{Op: "setEmail", Name: "approved", EmailSet: &EmailChanges{Background: str("")}},
			"subject: Refund for order {{orderId}}\nbody: |\n  We refunded {{amount}}.\n"},
		{Op{Op: "deleteEmail", Name: "nope"}, `error: no email template "nope"`},
		{Op{Op: "deleteEmail", Name: "approved"}, "-"},
	} {
		got := "-"
		if _, err := ed.Apply("a", tt.op); err != nil {
			got = "error: " + err.Error()
		} else if data, err := os.ReadFile(filepath.Join(dir, "emails/approved.yaml")); err == nil {
			got = string(data)
		}
		if got != tt.want {
			t.Errorf("%s:\ngot  %q\nwant %q", Describe(tt.op), got, tt.want)
		}
	}
	if exists(dir, "emails") {
		t.Error("the empty emails directory should be gone")
	}
}

// Pictures are added and deleted by edits, with undo (issue #41).
func TestAssetEdits(t *testing.T) {
	dir := copyExample(t)
	os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	os.WriteFile(filepath.Join(dir, "assets", "notes.txt"), []byte("mine"), 0o644)
	s := load(t, dir)
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	ed := NewEditor(dir, rt)
	if err := ed.Lock("a", "Ada"); err != nil {
		t.Fatal(err)
	}
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	png := "\x89PNG\r\n\x1a\n" + strings.Repeat("x", 20)
	svg := `<svg xmlns="http://www.w3.org/2000/svg"/>`
	add := func(name, data string) string {
		t.Helper()
		out, err := ed.Apply("a", Op{Op: "addAsset", Name: name, Data: data})
		if err != nil {
			return "error: " + err.Error()
		}
		return out.Result.Asset
	}
	for _, tt := range []struct{ name, data, want string }{
		{"My Ship.PNG", b64(png), "assets/my-ship.png"},
		{"my ship.png", b64(png), "assets/my-ship-2.png"},
		{`C:\pics\flag.svg`, b64(svg), "assets/flag.svg"},
		{"photo.jpeg", b64(png), `error: "photo.jpeg" is not a jpeg file`},
		{"notes.txt", b64("hi"), `error: "notes.txt" is not a file Elmsley can use; pictures are png, jpg, gif, webp or svg, audio mp3, m4a, ogg or wav, video mp4 or webm, and captions vtt`},
		{"empty.png", "", "error: the file is empty"},
		{"big.png", b64("\x89PNG\r\n\x1a\n" + strings.Repeat("x", MaxAssetSize)), "error: big.png is 5.0 MB; the most is 5 MB (larger files can be put in the stack's assets/ directly)"},
		// Audio, video and captions, recognised by their signatures.
		{"Theme Song.mp3", b64("ID3" + strings.Repeat("x", 10)), "assets/theme-song.mp3"},
		{"intro.mp4", b64("\x00\x00\x00\x18ftypmp42" + strings.Repeat("x", 10)), "assets/intro.mp4"},
		{"intro.vtt", b64("WEBVTT\n\n00:00.000 --> 00:01.000\nHello\n"), "assets/intro.vtt"},
		{"clip.webm", b64("not a webm"), `error: "clip.webm" is not a webm file`},
		{"long.mp4", b64("\x00\x00\x00\x18ftyp" + strings.Repeat("x", MaxMediaSize)), "error: long.mp4 is 25.0 MB; the most is 25 MB (larger files can be put in the stack's assets/ directly)"},
		{"x.png", "%%%", "error: addAsset: data must be base64"},
	} {
		if got := add(tt.name, tt.data); got != tt.want {
			t.Errorf("addAsset %q: got %s, want %s", tt.name, got, tt.want)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "assets/my-ship.png")); string(data) != png {
		t.Errorf("my-ship.png on disk = %q", data)
	}
	if got := strings.Join(rt.Stack().Assets, " "); got != "assets/flag.svg assets/intro.mp4 assets/intro.vtt assets/my-ship-2.png assets/my-ship.png assets/theme-song.mp3" {
		t.Errorf("served assets = %s", got)
	}

	// A picture an image part shows can't be deleted.
	img := Op{Op: "addPart", Card: "dashboard", Part: "pic", Set: &PartChanges{Kind: str("image"), Props: map[string]any{"src": "assets/flag.svg"}}}
	if _, err := ed.Apply("a", img); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.Apply("a", Op{Op: "deleteAsset", Name: "assets/flag.svg"}); err == nil || err.Error() != "assets/flag.svg is shown by part pic on card dashboard; change those first" {
		t.Errorf("deleting a picture in use: %v", err)
	}
	if _, err := ed.Apply("a", Op{Op: "deleteAsset", Name: "assets/nope.png"}); err == nil || err.Error() != `no asset "assets/nope.png"` {
		t.Errorf("deleting nothing: %v", err)
	}

	// Deleting removes the file; undo puts it back, redo removes it again.
	if _, err := ed.Apply("a", Op{Op: "deleteAsset", Name: "assets/my-ship-2.png"}); err != nil {
		t.Fatal(err)
	}
	if exists(dir, "assets/my-ship-2.png") {
		t.Error("my-ship-2.png should be gone")
	}
	if out, err := ed.Undo("a"); err != nil || out.Undid != "Delete file assets/my-ship-2.png" {
		t.Fatalf("undo: %+v %v", out, err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "assets/my-ship-2.png")); string(data) != png {
		t.Errorf("after undo: %q", data)
	}
	if _, err := ed.Redo("a"); err != nil || exists(dir, "assets/my-ship-2.png") {
		t.Errorf("redo: %v", err)
	}
	// Files that aren't pictures are left alone throughout.
	if data, _ := os.ReadFile(filepath.Join(dir, "assets/notes.txt")); string(data) != "mine" {
		t.Errorf("notes.txt = %q", data)
	}
}

// setTheme sets the stack's accent and default theme (issue #43).
func TestThemeEdits(t *testing.T) {
	dir := copyExample(t)
	read := func() string {
		data, _ := os.ReadFile(filepath.Join(dir, "stack.yaml"))
		_, theme, _ := strings.Cut(string(data), "theme:")
		theme, _, _ = strings.Cut(theme, "\nmcp:")
		return strings.TrimSpace(theme)
	}
	steps := []struct {
		op   Op
		want string
	}{
		{Op{Op: "setTheme", ThemeSet: &ThemeChanges{Accent: str("#2F7D6D")}}, "accent: '#2f7d6d'"},
		{Op{Op: "setTheme", ThemeSet: &ThemeChanges{Mode: str("dark")}}, "accent: '#2f7d6d'\n  mode: dark"},
		{Op{Op: "setTheme", ThemeSet: &ThemeChanges{Accent: str("green")}}, "error: theme: accent must be a colour written #rrggbb, like #2f7d6d, not \"green\""},
		{Op{Op: "setTheme", ThemeSet: &ThemeChanges{Accent: str(""), Mode: str("system")}}, ""},
		{Op{Op: "setTheme"}, "error: setTheme needs themeSet"},
	}
	for i, st := range steps {
		s := load(t, dir)
		got := ""
		if _, err := Apply(s, st.op); err != nil {
			got = "error: " + err.Error()
		} else {
			if err := stack.Save(s, dir); err != nil {
				t.Fatal(err)
			}
			got = read()
		}
		if got != st.want {
			t.Errorf("step %d (%s):\ngot  %q\nwant %q", i, Describe(st.op), got, st.want)
		}
	}
}
