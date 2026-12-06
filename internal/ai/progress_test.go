package ai

import (
	"testing"

	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Change follows every edit the working copy accepts, with the copy as it
// now is, and never a refused one.
func TestProgressChange(t *testing.T) {
	dir := copyExample(t)
	f := &fakeAPI{replies: []reply{
		message("tool_use",
			toolUse("t1", "edit", map[string]any{"op": map[string]any{"op": "addPart", "card": "dashboard", "part": "export", "set": map[string]any{"kind": "button", "label": "Export", "row": 10, "col": 1, "span": 2}}}),
			toolUse("t2", "edit", map[string]any{"op": map[string]any{"op": "updatePart", "card": "dashboard", "part": "export", "set": map[string]any{"span": 40}}}),
		),
		message("end_turn", textBlock("Added an Export button.")),
	}}
	c := f.start(t)
	var seen []string
	_, err := c.AuthorWithProgress(ctx, dir, "Add an export button", Focus{Card: "dashboard"}, Progress{
		Change: func(s *stack.Stack, op edit.Op, res edit.Result) {
			var p *stack.Part
			for _, q := range s.Card("dashboard").Parts {
				if q.ID == "export" {
					p = q
				}
			}
			if p == nil || p.Label != "Export" {
				t.Errorf("the working copy should hold the new button: %+v", p)
			}
			seen = append(seen, op.Op+":"+res.Part)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != "addPart:export" {
		t.Errorf("changes = %v, want just the accepted addPart", seen)
	}
}
