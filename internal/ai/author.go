package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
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
	Usage       Usage             `json:"usage"`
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
- Lay cards out for people to read. A card is a 12-column grid of rows at least 52px tall; a row grows
  to fit long text in it, pushing the rows below down. Give long text (a list, instructions) its own text
  part with room for it: a height of about one row for every two lines at its width. Keep columns aligned
  and widths consistent, and group parts under heading text parts.
- When the look_at_card tool is offered, look at every card you lay out or change, as it will appear,
  and on a phone (phone: true) when parts sit side by side. Fix overlapping or crowded parts, ragged
  alignment and anything hard to read, then look again; two or three looks per card are usually enough.
- When web search is offered, use it for facts you don't have (real recipes, an API's documentation,
  reference data), and web fetch to read a page. Write any sample data in your own words, and say in your
  summary what you looked up. Tools from MCP servers (named server__tool, or offered as a server's
  toolset) are the person's own services: use them when the request calls for what they offer.
- Write Patter exactly as described in the reference below. After writing scripts, call check and fix
  every error it reports. Warnings deserve a look too.
- Keep records in bound backgrounds, Elmsley's record types: addBackground with typed fields, a key
  and a source, then setSeed with a handful of realistic sample records (written in your own words).
  Each record then has its own card (the background's parts, with field parts bound to its fields), with
  previous/next, New, Save and Delete built in; a card lists records with a table part filled by
  set table "list" to query "recipe" order by name, and the table's script (on click row, go to row,
  end click) opens one. Use sql only for what query cannot express, and never create tables with sql.
- For data the stack keeps itself (a recipe book, a tracker, an inventory), use a sqlite source: its
  records live in a file beside the stack, start from the background's sample data and need no setup.
  Use postgres or rest only when the person asks for one or names an existing database or API. Give
  every bound background a table name (plural snake_case, like recipes), so the stack can move to
  Postgres later by changing the source's kind.
- Schema changes (fields, bindings, sources) change the stack, not a postgres database or API behind it:
  sqlite tables follow the fields by themselves, but if you add or change fields of a background bound to
  postgres, say in your summary that its table needs the matching columns. Prefer adding fields to
  renaming or deleting them, which can break scripts and data.
- Finish with a short summary for the person: what you changed and anything they should know. Plain
  sentences, no headings.

The edit tool takes one operation at a time:
- addPart: card or background (the owner), set.kind (field, button, table, text, image, chart, embed),
  plus set.label, set.bind (field parts: a background field), set.row/col/span/height, set.visible, set.enabled.
  part is an optional ID (lower-case kebab-case); one is made from the kind if omitted.
  set.props are kind-specific settings and replace all of a part's: chart type (bar, line), x and y (one
  field, or a list of up to 8 for several series, which get a legend); button tone (default, primary for
  the main action, danger for what can't be undone);
  table columns; embed url; image src (one of the stack's pictures, listed as assets, or an https://
  address; you cannot add pictures, so ask the person to upload one if none fits),
  alt (what the picture shows; always set it) and fit (contain, cover); audio src and video src, poster
  (a picture) and captions (a .vtt file in assets; give videos captions), from the stack's assets or
  https://; text style (body, heading: a larger section title with a rule beneath,
  note: small and muted), align (left, center, right) and tone (default, or info, success, warning, danger
  for a status banner). Text lines up with buttons and fields in
  its row; start each group of parts with a heading text part.
- updatePart: card or background, part, and the settings in set to change.
- deletePart: card or background, part.
- setScript: card and/or background and/or part naming whose script; neither card nor background means
  the stack script. script is the whole new source ("" removes it).
- addCard: name, optional card ID, optional background (an unbound background's ID).
- renameCard: card, name.  deleteCard: card.
- addBackground: backgroundSet.name, backgroundSet.source (a source's name; none makes a template for
  cards), backgroundSet.table, backgroundSet.key (the field identifying records, usually a number id),
  and fields: a list of field settings as for fieldSet. background is an optional ID (lower-case
  kebab-case, singular, like recipe). Then add its parts with addPart (background: its ID).
- deleteBackground: background. Not while cards use it; its sample records go too.
- setSeed: background (bound), records: the whole list of sample records, each an object of field values
  with the key set (dates as 2006-01-02). Replaces any there were; [] removes them.
- addField: background, fieldSet.name and fieldSet.type (text, number, boolean, date), plus fieldSet.label,
  fieldSet.enum (text: the allowed values), fieldSet.required, fieldSet.multiline (text).
- updateField: background, field (its name), and the settings in fieldSet to change; fieldSet.name renames it
  (parts bound to it, the key and sample data follow; scripts do not, so fix them and run check).
- deleteField: background, field. Not the key, nor a field a part shows.
- updateBackground: background, backgroundSet with name, source, table (sqlite, postgres), path (rest), key;
  "" clears one. Binding needs source, table (optional for sqlite) or path, and key together.
- setSource: name, kind (sqlite, postgres or rest); kind "" removes the source. sqlite needs nothing more.
  Postgres and REST connection details are not part of the stack: the person adds them to elmsley.yaml.
- setAction: card or background, part (a button), agents (true or false): whether AI agents may press
  the button over MCP ("let agents approve refunds"). The stack's mcp actions list follows.
- setEmail: name (lower-case kebab-case), emailSet.subject, emailSet.body, emailSet.background (optional: the
  background whose records fill it, so its placeholders are checked). Creates or changes an email template;
  {{field}} in the subject or body is filled from the record a script passes as data:, {{a.b}} reaches inside.
  Scripts send it with email.send(to: …, template: "name", data: record).  deleteEmail: name.
- setTheme: themeSet.accent (a colour #rrggbb; "" for Elmsley's) and/or themeSet.mode (system, light or
  dark: the theme people see until they choose their own). Elmsley keeps text readable whatever the accent.
- setMCP: mcpSet.records (none, read, write: whether agents may read, or also create, change and delete,
  records) and/or mcpSet.actions (the whole list of buttons). Change what agents may do only when asked,
  and say in your summary what agents can now do.

` + "# Patter reference\n\n"

// Author runs the authoring agent on the stack in dir. For progress
// display, onStep (if set) is called with a short description of each step,
// and onText with the agent's notes as it writes them.
func (c *Client) Author(ctx context.Context, dir, request string, focus Focus, onStep, onText func(string)) (*Proposal, error) {
	return c.AuthorWithProgress(ctx, dir, request, focus, Progress{Step: onStep, Text: onText})
}

// Progress follows the authoring agent as it works. Any field may be nil.
type Progress struct {
	// Step is a short description of each step.
	Step func(string)
	// Text is the agent's notes, in pieces as it writes them.
	Text func(string)
	// Change is called after each edit the working copy accepts, with the
	// working copy as it now is. It runs inside the agent's loop, so s holds
	// still while it is read; it must not keep s.
	Change func(s *stack.Stack, op edit.Op, res edit.Result)
}

// AuthorWithProgress is Author, reporting progress as p says.
func (c *Client) AuthorWithProgress(ctx context.Context, dir, request string, focus Focus, p Progress) (*Proposal, error) {
	w, err := newWorkingCopy(dir)
	if err != nil {
		return nil, err
	}
	w.change = p.Change
	onText := p.Text
	var usage Usage
	defer c.report("author", &usage)
	step := func(s string) {
		if p.Step != nil {
			p.Step(s)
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

	tools, remote, look := c.tools(ctx, step)
	var betas []anthropic.AnthropicBeta
	if len(remote) > 0 {
		betas = append(betas, anthropic.AnthropicBetaMCPClient2025_11_20)
	}

	for turn := 0; turn < maxTurns; turn++ {
		msg, err := c.stream(ctx, anthropic.BetaMessageNewParams{
			MaxTokens: 64000, // per turn
			System: []anthropic.BetaTextBlockParam{{
				Text:         authorSystem + patterReference,
				CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
			}},
			Tools:        tools,
			MCPServers:   remote,
			Betas:        betas,
			Messages:     messages,
			OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortHigh},
		}, &usage, onText)
		if err != nil {
			return nil, err
		}
		messages = append(messages, msg.ToParam()) // append-only history

		var results []anthropic.BetaContentBlockParamUnion
		for _, block := range msg.Content {
			switch b := block.AsAny().(type) {
			case anthropic.BetaServerToolUseBlock:
				stepServerTool(b, step)
				continue
			case anthropic.BetaMCPToolUseBlock:
				step("Used " + b.ServerName + ": " + b.Name)
				continue
			}
			use, ok := block.AsAny().(anthropic.BetaToolUseBlock)
			if !ok {
				continue
			}
			input := []byte(use.JSON.Input.Raw())
			if use.Name == "look_at_card" && look {
				results = append(results, c.look(ctx, w, use.ID, input, step))
				continue
			}
			if out, isErr, ok := c.local.call(ctx, use.Name, input, step); ok {
				results = append(results, anthropic.NewBetaToolResultBlock(use.ID, out, isErr))
				continue
			}
			out, isErr := w.run(use.Name, input, step)
			results = append(results, anthropic.NewBetaToolResultBlock(use.ID, out, isErr))
		}
		if msg.StopReason == anthropic.BetaStopReasonPauseTurn {
			// A long run of web searches paused; sending the turn back resumes it.
			continue
		}
		if msg.StopReason != anthropic.BetaStopReasonToolUse {
			return &Proposal{
				Summary:     strings.TrimSpace(text(msg)),
				Ops:         w.ops,
				Changes:     describeOps(w.ops),
				Diagnostics: edit.Diagnose(w.s),
				Usage:       usage,
			}, nil
		}
		messages = append(messages, anthropic.NewBetaUserMessage(results...))
	}
	return nil, errors.New("the AI took too many steps without finishing; try a smaller request")
}

// workingCopy is the agent's private copy of the stack and the edits made
// to it so far.
type workingCopy struct {
	dir    string
	s      *stack.Stack
	ops    []edit.Op
	change func(*stack.Stack, edit.Op, edit.Result) // after each accepted edit; may be nil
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
		if w.change != nil {
			w.change(w.s, op, res)
		}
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
		if err := decodeStrict(input, &in); err != nil {
			return fail("bad input: %v", err)
		}
		step("Reading " + edit.ScriptName(in))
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
			Op *edit.Op `json:"op"`
		}
		if err := decodeStrict(input, &in); err != nil {
			return fail("bad input: %v", err)
		}
		if in.Op == nil || in.Op.Op == "" {
			return fail("bad input: op is required")
		}
		step(edit.Describe(*in.Op))
		res, err := w.apply(*in.Op)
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

// stepServerTool reports a web search or fetch as a progress step.
func stepServerTool(b anthropic.BetaServerToolUseBlock, step func(string)) {
	in, _ := b.Input.(map[string]any)
	switch b.Name {
	case "web_search":
		if q, ok := in["query"].(string); ok {
			step("Searched the web for " + strconv.Quote(q))
		}
	case "web_fetch":
		if u, ok := in["url"].(string); ok {
			step("Read " + u)
		}
	}
}

// look draws a card of the working copy and returns it as a tool result
// holding the picture.
func (c *Client) look(ctx context.Context, w *workingCopy, id string, input []byte, step func(string)) anthropic.BetaContentBlockParamUnion {
	var in struct {
		Card  string `json:"card"`
		Phone bool   `json:"phone"`
	}
	if err := decodeStrict(input, &in); err != nil {
		return anthropic.NewBetaToolResultBlock(id, "bad input: "+err.Error(), true)
	}
	name := in.Card
	if card := w.s.Card(in.Card); card != nil {
		name = card.Name
	} else if bg := w.s.Background(in.Card); bg != nil {
		name = bg.Name
	}
	where := "at desktop width (1280px)"
	if in.Phone {
		where = "on a phone (390px)"
	}
	data, mediaType, err := c.renderer.Card(ctx, w.s, in.Card, in.Phone)
	if err != nil {
		return anthropic.NewBetaToolResultBlock(id, err.Error(), true)
	}
	if in.Phone {
		step("Looked at " + name + " on a phone")
	} else {
		step("Looked at " + name)
	}
	return anthropic.BetaContentBlockParamUnion{OfToolResult: &anthropic.BetaToolResultBlockParam{
		ToolUseID: id,
		Content: []anthropic.BetaToolResultBlockParamContentUnion{
			{OfText: &anthropic.BetaTextBlockParam{Text: fmt.Sprintf("%s %s, with the stack's sample data:", name, where)}},
			{OfImage: &anthropic.BetaImageBlockParam{Source: anthropic.BetaImageBlockParamSourceUnion{
				OfBase64: &anthropic.BetaBase64ImageSourceParam{Data: base64.StdEncoding.EncodeToString(data), MediaType: anthropic.BetaBase64ImageSourceMediaType(mediaType)},
			}}},
		},
	}}
}

// ---------------------------------------------------------------------------
// Tools

// target is the schema fragment naming whose script or part an op is about.
var target = map[string]any{
	"card":       map[string]any{"type": "string", "description": "Card ID, or empty"},
	"background": map[string]any{"type": "string", "description": "Background ID, or empty"},
	"part":       map[string]any{"type": "string", "description": "Part ID, or empty"},
}

// maxStrictOptional is the API's limit on optional properties across all
// strict tool schemas in a request; beyond it the request is refused.
const maxStrictOptional = 24

// tool declares an agent tool. A strict tool's inputs are sampled to match
// its schema, but strict schemas may have only maxStrictOptional optional
// properties between them, so a tool with many optional properties (edit)
// is not strict and relies on run's checks alone.
func tool(name, desc string, strict bool, props map[string]any, required ...string) anthropic.BetaToolUnionParam {
	if required == nil {
		required = []string{}
	}
	return anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
		Name:        name,
		Description: anthropic.String(desc),
		Strict:      anthropic.Bool(strict),
		// Stream tool inputs (a whole script, say) as they are written. The
		// API then no longer validates them first, so run decodes strictly.
		EagerInputStreaming: anthropic.Bool(true),
		InputSchema: anthropic.BetaToolInputSchemaParam{
			Properties:  props,
			Required:    required,
			ExtraFields: map[string]any{"additionalProperties": false},
		},
	}}
}

// fieldSchema is a field's settings, as fieldSet and each of fields take them.
var fieldSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"properties": map[string]any{
		"name":      map[string]any{"type": "string"},
		"type":      map[string]any{"type": "string", "enum": []string{"text", "number", "boolean", "date"}},
		"label":     map[string]any{"type": "string"},
		"enum":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"required":  map[string]any{"type": "boolean"},
		"multiline": map[string]any{"type": "boolean"},
	},
}

// lookTool is offered when the client has a renderer that works here.
var lookTool = tool("look_at_card", "See a card of the working copy as people will: a picture of it drawn in a browser with the stack's sample data. card is a card ID, or a bound background's ID for its first record; phone draws it at a phone's width.", true, map[string]any{
	"card":  map[string]any{"type": "string", "description": "Card ID, or a bound background's ID"},
	"phone": map[string]any{"type": "boolean", "description": "Draw it at a phone's width (390px) instead of a desktop's"},
}, "card", "phone")

var authorTools = []anthropic.BetaToolUnionParam{
	tool("describe_stack", "Describe the working copy of the stack: cards, backgrounds with their fields and parts, sources.", true, map[string]any{}),
	tool("read_script", "Read a script from the working copy. Leave card and background empty for the stack script; leave part empty for the card's or background's own script.", true, target, "card", "background", "part"),
	tool("check", "Run the Patter checker over every script in the working copy and list the problems.", true, map[string]any{}),
	tool("edit", "Apply one edit operation to the working copy. See the system prompt for the operations.", false, map[string]any{
		"op": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"op"},
			"properties": map[string]any{
				"op": map[string]any{"type": "string", "enum": []string{"addPart", "updatePart", "deletePart", "setScript", "addCard", "renameCard", "deleteCard",
					"addField", "updateField", "deleteField", "updateBackground", "addBackground", "deleteBackground", "setSeed",
					"setSource", "setMCP", "setAction", "setEmail", "deleteEmail", "setTheme"}},
				"themeSet": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"accent": map[string]any{"type": "string"},
						"mode":   map[string]any{"type": "string", "enum": stack.ThemeModes},
					},
				},
				"emailSet": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"subject":    map[string]any{"type": "string"},
						"body":       map[string]any{"type": "string"},
						"background": map[string]any{"type": "string"},
					},
				},
				"agents": map[string]any{"type": "boolean"},
				"mcpSet": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"records": map[string]any{"type": "string", "enum": []string{"none", "read", "write"}},
						"actions": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					},
				},
				"card":       map[string]any{"type": "string"},
				"background": map[string]any{"type": "string"},
				"part":       map[string]any{"type": "string"},
				"name":       map[string]any{"type": "string"},
				"script":     map[string]any{"type": "string"},
				"field":      map[string]any{"type": "string"},
				"kind":       map[string]any{"type": "string", "enum": []string{"", "sqlite", "postgres", "rest"}},
				"fieldSet":   fieldSchema,
				"fields":     map[string]any{"type": "array", "items": fieldSchema, "description": "addBackground: its fields, in order"},
				"records": map[string]any{
					"type":        "array",
					"description": "setSeed: the sample records, each an object of field values (dates as 2006-01-02), with the key field set",
					"items":       map[string]any{"type": "object"},
				},
				"backgroundSet": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"name":   map[string]any{"type": "string"},
						"source": map[string]any{"type": "string"},
						"table":  map[string]any{"type": "string"},
						"path":   map[string]any{"type": "string"},
						"key":    map[string]any{"type": "string"},
					},
				},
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
								"type":     map[string]any{"type": "string", "enum": []string{"bar", "line"}},
								"x":        map[string]any{"type": "string"},
								"y":        map[string]any{"description": "a field, or a list of up to 8 fields for several series", "anyOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}},
								"url":      map[string]any{"type": "string"},
								"columns":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								"src":      map[string]any{"type": "string"},
								"alt":      map[string]any{"type": "string"},
								"fit":      map[string]any{"type": "string", "enum": stack.ImageFits},
								"poster":   map[string]any{"type": "string"},
								"captions": map[string]any{"type": "string"},
								"tone":     map[string]any{"type": "string", "description": "button: default, primary, danger; text: default, info, success, warning, danger"},
								"style":    map[string]any{"type": "string", "enum": stack.TextStyles},
								"align":    map[string]any{"type": "string", "enum": stack.TextAligns},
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
		out[i] = edit.Describe(op)
	}
	return out
}

// decodeStrict decodes a tool's input, refusing unknown fields and trailing
// data: with eager input streaming the API does not check inputs against
// the tool's schema, so this does.
func decodeStrict(input []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("unexpected data after the input")
	}
	return nil
}
