package server

import (
	"testing"
)

// While the AI works, the editing tab sees its working copy after each edit,
// at the card it is working on, with the parts it just touched; a script
// that fails in the half-built stack doesn't stop the preview.
func TestAIPreview(t *testing.T) {
	addPart := func(card, id, label string, row int) map[string]any {
		return map[string]any{"op": map[string]any{"op": "addPart", "card": card, "part": id, "set": map[string]any{"kind": "button", "label": label, "row": row}}}
	}
	f := &fakeModel{replies: []string{
		msg("tool_use",
			use("t1", "edit", addPart("dashboard", "export", "Export", 11)),
			use("t2", "edit", map[string]any{"op": map[string]any{"op": "addCard", "name": "Reports", "card": "reports"}}),
			use("t3", "edit", addPart("reports", "run", "Run report", 1)),
			use("t4", "edit", map[string]any{"op": map[string]any{"op": "setScript", "card": "reports", "script": "on openCard\n  set x to 1 / 0\nend openCard\n"}}),
		),
		msg("end_turn", txt("Added a reports card.")),
	}}
	ts, _ := startAIServer(t, f)
	c := dialAs(t, ts, "Ada")
	c.send(map[string]any{"type": "editStart"})
	c.untilEditor()
	c.view()

	c.send(map[string]any{"type": "aiAuthor", "request": "Add reports", "focus": map[string]any{"card": "dashboard"}})
	var previews []outMsg
	for _, m := range c.until("aiProposal") {
		if m.Type == "aiPreview" {
			previews = append(previews, m)
		}
	}
	if len(previews) != 4 {
		t.Fatalf("%d previews, want one per edit", len(previews))
	}
	has := func(m outMsg, id string) bool {
		for _, p := range m.View.Parts {
			if p.ID == id {
				return true
			}
		}
		return false
	}
	want := []struct {
		title   string
		changed string
		part    string
	}{
		{"Dashboard", "export", "export"},
		{"Reports", "", ""},
		{"Reports", "run", "run"},
		{"Reports", "", "run"}, // the failing openCard still previews
	}
	for i, w := range want {
		p := previews[i]
		if p.View == nil || p.View.Title != w.title {
			t.Errorf("preview %d is of %v, want %s", i, p.View, w.title)
			continue
		}
		if got := ""; len(p.Changed) > 0 {
			got = p.Changed[0]
			if got != w.changed {
				t.Errorf("preview %d changed %v, want %q", i, p.Changed, w.changed)
			}
		} else if w.changed != "" {
			t.Errorf("preview %d changed nothing, want %q", i, w.changed)
		}
		if w.part != "" && !has(p, w.part) {
			t.Errorf("preview %d lacks part %s", i, w.part)
		}
	}
	// The real stack is untouched: the tab's own view is still the dashboard without Export.
	if v := c.view(); v.Title != "Dashboard" {
		t.Errorf("after the run the tab is on %s", v.Title)
	}
}
