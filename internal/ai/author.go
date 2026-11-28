package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Focus is what the person is looking at, so "add a button here" can be
// understood.
type Focus struct {
	Card       string `json:"card,omitempty"`
	Background string `json:"background,omitempty"`
}

// Proposal is the authoring agent's result: edits for the person to review.
// Nothing is saved until they are applied with edit.Editor.ApplyAll.
type Proposal struct {
	Summary     string            `json:"summary"`
	Ops         []edit.Op         `json:"ops"`
	Changes     []string          `json:"changes"` // one plain description per op
	Diagnostics []edit.Diagnostic `json:"diagnostics"`
}

// maxTurns bounds the agent's tool-use loop.
const maxTurns = 40

const authorSystem = `You are the authoring assistant inside Elmsley, a HyperCard-like builder for internal tools.
A person describes what they want built or changed; you make the change to their stack with the tools,
then summarise what you did.

How to work:
- The stack's current structure is in the first message; use describe_stack to see it again after changes,
  and read_script before changing a script that already exists.
- Change things only through the edit tool. Your edits go to a working copy: the person reviews every
  change before anything is saved, so make the whole change they asked for, and nothing they did not.
- Keep to the stack's existing style: reuse its backgrounds, fields and naming; place new parts on the
  grid without overlapping existing ones (rows below the last part are free).
- Write Patter exactly as described in the reference below. After writing scripts, call check and fix
  every error it reports. Warnings deserve a look too.
- You cannot change background schemas (fields) or data sources. If the request needs that, say so in
  your summary instead of working around it.
- Finish with a short summary for the person: what you changed and anything they should know. Plain
  sentences, no headings.

The edit tool takes one operation at a time:
- addPart: card or background (the owner), set.kind (field, button, table, text, image, chart, embed),
  plus set.label, set.bind (field parts: a background field), set.row/col/span/height, set.visible, set.enabled.
  part is an optional ID (lower-case kebab-case); one is made from the kind if omitted.
- updatePart: card or background, part, and the settings in set to change.
- deletePart: card or background, part.
- setScript: card and/or background and/or part naming whose script; neither card nor background means
  the stack script. script is the whole new source ("" removes it).
- addCard: name, optional card ID, optional background (an unbound background's ID).
- renameCard: card, name.  deleteCard: card.

` + "# Patter reference\n\n"

// Author runs the authoring agent on the stack in dir. onStep, if set, is
// called with a short description of each step, for progress display.
func (c *Client) Author(ctx context.Context, dir, request string, focus Focus, onStep func(string)) (*Proposal, error) {
	w, err := newWorkingCopy(dir)
	if err != nil {
		return nil, err
	}
	step := func(s string) {
		if onStep != nil {
			onStep(s)
		}
	}

	intro, _ := json.Marshal(Describe(w.s))
	focusText := "The person is not looking at any card in particular."
	switch {
	case focus.Card != "":
		focusText = fmt.Sprintf("The person is looking at card %q.", focus.Card)
	case focus.Background != "":
		focusText = fmt.Sprintf("The person is looking at a record of background %q.", focus.Background)
	}
	messages := []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(
		fmt.Sprintf("Request: %s\n\n%s\n\nThe stack now:\n%s", request, focusText, intro),
	))}

	for turn := 0; turn < maxTurns; turn++ {
		msg, err := c.send(ctx, anthropic.BetaMessageNewParams{
			MaxTokens: 16000, // per turn; non-streaming requests must stay under the SDK's timeout
			System: []anthropic.BetaTextBlockParam{{
				Text:         authorSystem + patterReference,
				CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
			}},
			Tools:        authorTools,
			Messages:     messages,
			OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortHigh},
		})
		if err != nil {
			return nil, err
		}
		messages = append(messages, msg.ToParam()) // append-only history

		var results []anthropic.BetaContentBlockParamUnion
		for _, block := range msg.Content {
			use, ok := block.AsAny().(anthropic.BetaToolUseBlock)
			if !ok {
				continue
			}
			out, isErr := w.run(use.Name, []byte(use.JSON.Input.Raw()), step)
			results = append(results, anthropic.NewBetaToolResultBlock(use.ID, out, isErr))
		}
		if msg.StopReason != anthropic.BetaStopReasonToolUse {
			return &Proposal{
				Summary:     strings.TrimSpace(text(msg)),
				Ops:         w.ops,
				Changes:     describeOps(w.ops),
				Diagnostics: edit.Diagnose(w.s),
			}, nil
		}
		messages = append(messages, anthropic.NewBetaUserMessage(results...))
	}
	return nil, errors.New("the AI took too many steps without finishing; try a smaller request")
}

// workingCopy is the agent's private copy of the stack and the edits made
// to it so far.
type workingCopy struct {
	dir string
	s   *stack.Stack
	ops []edit.Op
}

func newWorkingCopy(dir string) (*workingCopy, error) {
	s, err := stack.Load(dir)
	if err != nil {
		return nil, fmt.Errorf("the stack has problems; fix them before asking the AI: %w", err)
	}
	return &workingCopy{dir: dir, s: s}, nil
}

// apply performs an edit on the copy. A refused edit may have half-changed
// the stack, so the copy is rebuilt from disk and the accepted edits.
func (w *workingCopy) apply(op edit.Op) (edit.Result, error) {
	res, err := edit.Apply(w.s, op)
	if err == nil {
		w.ops = append(w.ops, op)
		return res, nil
	}
	fresh, loadErr := stack.Load(w.dir)
	if loadErr != nil {
		return edit.Result{}, loadErr
	}
	for _, prev := range w.ops {
		if _, replayErr := edit.Apply(fresh, prev); replayErr != nil {
			return edit.Result{}, replayErr
		}
	}
	w.s = fresh
	return edit.Result{}, err
}

// run executes one tool call, returning its result text and whether it failed.
func (w *workingCopy) run(name string, input []byte, step func(string)) (string, bool) {
	fail := func(format string, args ...any) (string, bool) { return fmt.Sprintf(format, args...), true }
	switch name {
	case "describe_stack":
		step("Looking at the stack")
		out, _ := json.Marshal(Describe(w.s))
		return string(out), false

	case "read_script":
		var in edit.Op
		if err := json.Unmarshal(input, &in); err != nil {
			return fail("bad input: %v", err)
		}
		step("Reading " + scriptName(in))
		src, err := scriptSource(w.s, in)
		if err != nil {
			return fail("%v", err)
		}
		if src == "" {
			return "(no script yet)", false
		}
		return src, false

	case "check":
		step("Checking the scripts")
		diags := edit.Diagnose(w.s)
		if len(diags) == 0 {
			return "No problems found.", false
		}
		out, _ := json.Marshal(diags)
		return string(out), false

	case "edit":
		var in struct {
			Op edit.Op `json:"op"`
		}
		if err := json.Unmarshal(input, &in); err != nil {
			return fail("bad input: %v", err)
		}
		step(describeOp(in.Op))
		res, err := w.apply(in.Op)
		if err != nil {
			return fail("edit refused: %v", err)
		}
		out, _ := json.Marshal(map[string]any{"ok": true, "result": res})
		return string(out), false
	}
	return fail("unknown tool %q", name)
}

// scriptSource returns the source of the script an op names, or "".
func scriptSource(s *stack.Stack, op edit.Op) (string, error) {
	var sc *stack.Script
	switch {
	case op.Card == "" && op.Background == "":
		sc = s.Script
	case op.Card != "":
		c := s.Card(op.Card)
		if c == nil {
			return "", fmt.Errorf("no card %q", op.Card)
		}
		sc = c.Script
		if op.Part != "" {
			p := findPart(c.Parts, op.Part)
			if p == nil {
				return "", fmt.Errorf("no part %q on card %q", op.Part, op.Card)
			}
			sc = p.Script
		}
	default:
		b := s.Background(op.Background)
		if b == nil {
			return "", fmt.Errorf("no background %q", op.Background)
		}
		sc = b.Script
		if op.Part != "" {
			p := findPart(b.Parts, op.Part)
			if p == nil {
				return "", fmt.Errorf("no part %q on background %q", op.Part, op.Background)
			}
			sc = p.Script
		}
	}
	if sc == nil {
		return "", nil
	}
	return string(sc.Source), nil
}

func findPart(parts []*stack.Part, id string) *stack.Part {
	for _, p := range parts {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Tools

// target is the schema fragment naming whose script or part an op is about.
var target = map[string]any{
	"card":       map[string]any{"type": "string", "description": "Card ID, or empty"},
	"background": map[string]any{"type": "string", "description": "Background ID, or empty"},
	"part":       map[string]any{"type": "string", "description": "Part ID, or empty"},
}

func tool(name, desc string, props map[string]any, required ...string) anthropic.BetaToolUnionParam {
	if required == nil {
		required = []string{}
	}
	return anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
		Name:        name,
		Description: anthropic.String(desc),
		Strict:      anthropic.Bool(true),
		InputSchema: anthropic.BetaToolInputSchemaParam{
			Properties:  props,
			Required:    required,
			ExtraFields: map[string]any{"additionalProperties": false},
		},
	}}
}

var authorTools = []anthropic.BetaToolUnionParam{
	tool("describe_stack", "Describe the working copy of the stack: cards, backgrounds with their fields and parts, sources.", map[string]any{}),
	tool("read_script", "Read a script from the working copy. Leave card and background empty for the stack script; leave part empty for the card's or background's own script.", target, "card", "background", "part"),
	tool("check", "Run the Patter checker over every script in the working copy and list the problems.", map[string]any{}),
	tool("edit", "Apply one edit operation to the working copy. See the system prompt for the operations.", map[string]any{
		"op": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"op"},
			"properties": map[string]any{
				"op":         map[string]any{"type": "string", "enum": []string{"addPart", "updatePart", "deletePart", "setScript", "addCard", "renameCard", "deleteCard"}},
				"card":       map[string]any{"type": "string"},
				"background": map[string]any{"type": "string"},
				"part":       map[string]any{"type": "string"},
				"name":       map[string]any{"type": "string"},
				"script":     map[string]any{"type": "string"},
				"set": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"kind":    map[string]any{"type": "string", "enum": stack.PartKinds},
						"label":   map[string]any{"type": "string"},
						"bind":    map[string]any{"type": "string"},
						"row":     map[string]any{"type": "integer"},
						"col":     map[string]any{"type": "integer"},
						"span":    map[string]any{"type": "integer"},
						"height":  map[string]any{"type": "integer"},
						"visible": map[string]any{"type": "boolean"},
						"enabled": map[string]any{"type": "boolean"},
						"props": map[string]any{
							"type":                 "object",
							"additionalProperties": false,
							"description":          "Replaces all of the part's settings.",
							"properties": map[string]any{
								"type":    map[string]any{"type": "string", "enum": []string{"bar", "line"}},
								"x":       map[string]any{"type": "string"},
								"y":       map[string]any{"type": "string"},
								"url":     map[string]any{"type": "string"},
								"columns": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
							},
						},
					},
				},
			},
		},
	}, "op"),
}

// ---------------------------------------------------------------------------
// Describing edits for review

func describeOps(ops []edit.Op) []string {
	out := make([]string, len(ops))
	for i, op := range ops {
		out[i] = describeOp(op)
	}
	return out
}

func owner(op edit.Op) string {
	switch {
	case op.Card != "":
		return "card " + op.Card
	case op.Background != "":
		return "background " + op.Background
	}
	return "the stack"
}

func scriptName(op edit.Op) string {
	if op.Part != "" {
		return fmt.Sprintf("the script of part %s on %s", op.Part, owner(op))
	}
	return "the script of " + owner(op)
}

// describeOp says what an edit does, for the person reviewing it.
func describeOp(op edit.Op) string {
	switch op.Op {
	case "addPart":
		kind, label := "part", ""
		if op.Set != nil && op.Set.Kind != nil {
			kind = *op.Set.Kind
		}
		if op.Set != nil && op.Set.Label != nil && *op.Set.Label != "" {
			label = fmt.Sprintf(" %q", *op.Set.Label)
		}
		return fmt.Sprintf("Add %s%s to %s", kind, label, owner(op))
	case "updatePart":
		var what []string
		if s := op.Set; s != nil {
			if s.Label != nil {
				what = append(what, fmt.Sprintf("label to %q", *s.Label))
			}
			if s.Kind != nil {
				what = append(what, "kind to "+*s.Kind)
			}
			if s.Bind != nil {
				what = append(what, fmt.Sprintf("field to %q", *s.Bind))
			}
			if s.Row != nil || s.Col != nil || s.Span != nil || s.Height != nil {
				what = append(what, "position or size")
			}
			if s.Visible != nil {
				what = append(what, fmt.Sprintf("visible to %v", *s.Visible))
			}
			if s.Enabled != nil {
				what = append(what, fmt.Sprintf("enabled to %v", *s.Enabled))
			}
			if s.Props != nil {
				what = append(what, "settings")
			}
		}
		if len(what) == 0 {
			return fmt.Sprintf("Update part %s on %s", op.Part, owner(op))
		}
		return fmt.Sprintf("Change part %s on %s: %s", op.Part, owner(op), strings.Join(what, ", "))
	case "deletePart":
		return fmt.Sprintf("Delete part %s from %s", op.Part, owner(op))
	case "setScript":
		if op.Script != nil && strings.TrimSpace(*op.Script) == "" {
			return "Remove " + scriptName(op)
		}
		return "Write " + scriptName(op)
	case "addCard":
		return fmt.Sprintf("Add card %q", op.Name)
	case "renameCard":
		return fmt.Sprintf("Rename card %s to %q", op.Card, op.Name)
	case "deleteCard":
		return "Delete card " + op.Card
	}
	return "Edit: " + op.Op
}
