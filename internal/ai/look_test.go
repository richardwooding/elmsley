package ai

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/stack"
)

// fakeRenderer draws pretend pictures and remembers what it was asked for.
type fakeRenderer struct {
	available bool
	asked     []string
	sawLabel  string // a part label on the card, to show it draws the working copy
}

func (r *fakeRenderer) Available(context.Context) bool { return r.available }

func (r *fakeRenderer) Card(_ context.Context, s *stack.Stack, id string, phone bool) ([]byte, string, error) {
	c := s.Card(id)
	if c == nil {
		return nil, "", errors.New(`there is no card or bound background "` + id + `"`)
	}
	for _, p := range c.Parts {
		if p.ID == "export" {
			r.sawLabel = p.Label
		}
	}
	where := "desktop"
	if phone {
		where = "phone"
	}
	r.asked = append(r.asked, id+"/"+where)
	return []byte("JPEG of " + id), "image/jpeg", nil
}

// The agent looks at its working copy: the result holds the picture, and
// the tool is only offered when there is a renderer that works.
func TestLookAtCard(t *testing.T) {
	dir := copyExample(t)
	f := &fakeAPI{replies: []reply{
		message("tool_use",
			toolUse("t1", "edit", map[string]any{"op": map[string]any{"op": "addPart", "card": "dashboard", "part": "export", "set": map[string]any{"kind": "button", "label": "Export", "row": 10, "col": 1, "span": 2}}}),
			toolUse("t2", "look_at_card", map[string]any{"card": "dashboard", "phone": false}),
			toolUse("t3", "look_at_card", map[string]any{"card": "nowhere", "phone": true}),
		),
		message("end_turn", textBlock("Added an Export button.")),
	}}
	c := f.start(t)
	r := &fakeRenderer{available: true}
	c.renderer = r
	var steps []string
	if _, err := c.Author(ctx, dir, "Add an export button", Focus{Card: "dashboard"}, func(s string) { steps = append(steps, s) }, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.asked, []string{"dashboard/desktop"}) || r.sawLabel != "Export" {
		t.Errorf("drew %v (saw the new button: %q)", r.asked, r.sawLabel)
	}
	if !slices.Contains(steps, "Looked at Dashboard") {
		t.Errorf("steps %q", steps)
	}
	if !strings.Contains(jsonOf(f.requests[0]["tools"]), `"name":"look_at_card"`) {
		t.Error("look_at_card should be offered")
	}
	results := jsonOf(f.requests[1]["messages"])
	picture := base64.StdEncoding.EncodeToString([]byte("JPEG of dashboard"))
	for _, want := range []string{
		`"type":"image"`, `"media_type":"image/jpeg"`, `"data":"` + picture + `"`,
		`"text":"Dashboard at desktop width (1280px), with the stack's sample data:"`,
		`there is no card or bound background \"nowhere\"`,
	} {
		if !strings.Contains(results, want) {
			t.Errorf("tool results lack %s:\n%s", want, results)
		}
	}

	// No renderer, or one that can't start Chrome: no tool.
	for _, rend := range []Renderer{nil, &fakeRenderer{available: false}} {
		f := &fakeAPI{replies: []reply{message("end_turn", textBlock("Nothing to do."))}}
		c := f.start(t)
		c.renderer = rend
		if _, err := c.Author(ctx, dir, "Nothing", Focus{}, nil, nil); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(jsonOf(f.requests[0]["tools"]), "look_at_card") {
			t.Errorf("look_at_card offered with renderer %v", rend)
		}
	}
}
