package ai

import (
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/stackcheck"
)

// The agent can build a records model: a sqlite source, a background with
// fields, its sample records, and a card listing them. The proposal
// applies cleanly and the stack checks clean.
func TestAgentBuildsRecords(t *testing.T) {
	dir := copyExample(t)
	edits := []map[string]any{
		{"op": "setSource", "name": "kitchen", "kind": "sqlite"},
		{"op": "addBackground", "background": "recipe", "backgroundSet": map[string]any{"name": "Recipe", "source": "kitchen", "table": "recipes", "key": "id"},
			"fields": []map[string]any{{"name": "id", "type": "number"}, {"name": "name", "type": "text"}, {"name": "minutes", "type": "number"}}},
		{"op": "addPart", "background": "recipe", "part": "name", "set": map[string]any{"kind": "field", "label": "Name", "bind": "name", "row": 1, "span": 8}},
		{"op": "setSeed", "background": "recipe", "records": []map[string]any{{"id": 1, "name": "Shakshuka", "minutes": 30}, {"id": 2, "name": "Carbonara", "minutes": 25}}},
		{"op": "addCard", "card": "recipes", "name": "Recipes"},
		{"op": "addPart", "card": "recipes", "part": "list", "set": map[string]any{"kind": "table", "label": "Recipes", "row": 1, "span": 12, "height": 6, "props": map[string]any{"columns": []string{"name", "minutes"}}}},
		{"op": "setScript", "card": "recipes", "script": "on openCard\n  set table \"list\" to query \"recipe\" order by name\nend openCard\n"},
		{"op": "setScript", "card": "recipes", "part": "list", "script": "on click row\n  go to row\nend click\n"},
	}
	var uses []string
	for i, e := range edits {
		uses = append(uses, toolUse("t"+string(rune('a'+i)), "edit", map[string]any{"op": e}))
	}
	f := &fakeAPI{replies: []reply{
		message("tool_use", uses...),
		message("end_turn", textBlock("Built a recipe book.")),
	}}
	c := f.start(t)
	p, err := c.Author(ctx, dir, "Build a recipe book", Focus{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Ops) != len(edits) {
		t.Fatalf("%d ops accepted of %d: %v", len(p.Ops), len(edits), jsonOf(f.requests[1]["messages"]))
	}
	if !strings.Contains(strings.Join(p.Changes, "\n"), "Set 2 sample records for background recipe") {
		t.Errorf("changes %q", p.Changes)
	}
	if !strings.Contains(jsonOf(f.requests[0]["tools"]), `"addBackground"`) {
		t.Error("the edit tool should offer addBackground")
	}

	// Applied as the editor would, the stack checks clean.
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range p.Ops {
		if _, err := edit.Apply(s, op); err != nil {
			t.Fatalf("%s: %v", edit.Describe(op), err)
		}
	}
	for _, d := range stackcheck.Stack(s) {
		if d.Severity == check.Error {
			t.Errorf("diagnostic: %s", d)
		}
	}
	if b := s.Background("recipe"); b == nil || len(b.Seed) != 2 {
		t.Errorf("recipe = %+v", b)
	}
}
