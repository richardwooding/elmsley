// Package mcp offers a stack to external agents as an MCP server, under the
// stack's mcp section (docs/stack-format.md). Tools are generated from the
// stack, with IDs written with "_" for "-":
//
//   - describe_stack
//   - list_<bg> and get_<bg> for each bound background (records: read)
//   - create_<bg>, update_<bg> and delete_<bg> as well (records: write)
//   - <owner>_<button> for each listed action, with open_card and set_field
//
// Records are read through the runtime's Store with the same query
// semantics as `query … where`, so in-memory and live data behave alike.
// Everything else runs in a runtime.Session per MCP connection, the path
// people's actions take, so scripts (beforeSave, click handlers, role
// checks on `the user`) behave as they do in the browser. Dialogs are
// answered from the call: confirm only with confirm: true, ask from
// answers; otherwise they are cancelled, the script carries on as it would
// after a person's Cancel, and the result lists what was cancelled.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

// MaxLimit is the most records one list call returns.
const MaxLimit = 100

// Options configures a server.
type Options struct {
	Version string         // reported to clients
	Log     io.Writer      // one line per tool call; nil for none
	User    *interp.Record // what scripts see as `the user`; nil for an empty record
	// Users, if set, gives `the user` by the authenticated token's UserID
	// (see NewHTTPHandler) instead of User.
	Users map[string]*interp.Record
	// Live follows the runtime: after each reload the tools are rebuilt, and
	// clients are told the list changed. A live server may start with a
	// stack that offers nothing yet.
	Live bool
}

// ErrNotExposed is returned for a stack that offers nothing over MCP.
var ErrNotExposed = errors.New("offers nothing over MCP; add an mcp section to its stack.yaml, e.g. `mcp: {records: read}`")

// NewServer returns an MCP server for rt's stack.
func NewServer(rt *runtime.Runtime, opts Options) (*sdk.Server, error) {
	h, err := newHandlers(rt, opts)
	if err != nil {
		return nil, err
	}
	return h.srv, nil
}

func newHandlers(rt *runtime.Runtime, opts Options) (*handlers, error) {
	s := rt.Stack()
	if !opts.Live && s.MCPRecords() == stack.RecordsNone && len(s.MCPActions()) == 0 {
		return nil, fmt.Errorf("stack %q %w", s.Name, ErrNotExposed)
	}
	user := opts.User
	if user == nil {
		user = interp.NewRecord()
	}
	h := &handlers{rt: rt, log: opts.Log, user: user, users: opts.Users, agents: map[*sdk.ServerSession]*agent{}}
	instructions := fmt.Sprintf("Tools for %s, an internal tool built with Elmsley.", s.Name)
	if s.Description != "" {
		instructions += " " + s.Description
	}
	instructions += " Call describe_stack first: it lists the record types, their fields, and what each tool does."
	switch s.MCPRecords() {
	case stack.RecordsRead:
		instructions += " Records are read-only here."
	case stack.RecordsWrite:
		instructions += " Changes are saved as soon as a tool succeeds, and the tool's checks (beforeSave) apply."
	}
	if opts.Live || len(s.MCPActions()) > 0 {
		instructions += " Action tools press a button as a person would. Pass confirm: true to say yes to confirmations its script asks for," +
			" and answers for its questions; any left unanswered are cancelled, as a person's Cancel would be, the script carries on," +
			" and the result lists them under cancelled. Results include the screen: what a person would see after." +
			" open_card shows a card before you act, and set_field types into a field on it."
	}
	if opts.Live {
		instructions += " The tool is being edited while it runs, so its tools may change; describe_stack always says what they are now."
	}
	h.srv = sdk.NewServer(&sdk.Implementation{Name: "elmsley-" + toolID(s.Name), Title: s.Name, Version: opts.Version},
		&sdk.ServerOptions{Instructions: instructions, HasTools: true})
	if err := h.install(); err != nil {
		return nil, err
	}
	if opts.Live {
		// Reloads happen under the editor's lock; telling clients the list
		// changed must not hold edits up, so the tools are rebuilt apart. Each
		// rebuild reads the latest stack, so the last one wins.
		rt.OnReload(func(*stack.Stack) {
			go func() {
				if err := h.install(); err != nil {
					h.logf("tools not updated: %v", err)
				}
			}()
		})
	}
	return h, nil
}

// agentCount is how many connections have a session, for tests.
func (h *handlers) agentCount() int {
	h.agentsMu.Lock()
	defer h.agentsMu.Unlock()
	return len(h.agents)
}

// install generates the tools for the current stack and replaces the
// server's, removing ones that went away. It changes nothing if two tools
// would have one name.
func (h *handlers) install() error {
	h.installMu.Lock()
	defer h.installMu.Unlock()
	tools := h.tools()
	seen := map[string]bool{}
	for _, t := range tools {
		if seen[t.tool.Name] {
			return fmt.Errorf("stack %q: two MCP tools would be called %s; rename a card, background or button", h.rt.Stack().Name, t.tool.Name)
		}
		seen[t.tool.Name] = true
	}
	var gone []string
	for name := range h.installed {
		if !seen[name] {
			gone = append(gone, name)
		}
	}
	sort.Strings(gone)
	h.srv.RemoveTools(gone...)
	for _, t := range tools {
		h.srv.AddTool(t.tool, t.run)
	}
	h.installed = seen
	return nil
}

type handlers struct {
	rt    *runtime.Runtime
	log   io.Writer
	logMu sync.Mutex
	user  *interp.Record
	users map[string]*interp.Record

	srv       *sdk.Server
	installMu sync.Mutex
	installed map[string]bool // tool names

	agentsMu sync.Mutex
	agents   map[*sdk.ServerSession]*agent
}

type tool struct {
	tool *sdk.Tool
	run  sdk.ToolHandler
}

// tools generates the stack's tools, in a stable order.
func (h *handlers) tools() []tool {
	s := h.rt.Stack()
	readOnly := &sdk.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}
	reads := s.MCPRecords() != stack.RecordsNone
	out := []tool{{
		tool: &sdk.Tool{
			Name:        "describe_stack",
			Title:       "Describe " + s.Name,
			Description: "Describe this tool: its record types (backgrounds) with their fields, its cards, and the tools for each.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
			Annotations: readOnly,
		},
		run: h.wrap("describe_stack", func(context.Context, *sdk.CallToolRequest, json.RawMessage) (any, error) { return h.describe(), nil }),
	}}
	for _, b := range s.Backgrounds {
		if !b.IsBound() || !reads {
			continue
		}
		id := b.ID
		out = append(out,
			tool{
				tool: &sdk.Tool{
					Name:  "list_" + toolID(id),
					Title: "List " + b.Name,
					Description: fmt.Sprintf("List %s records. Optionally filter by field values (every filter must match exactly), "+
						"sort by a field, and page with limit (at most %d, default 20) and offset. "+
						"The result says whether there are more.", b.Name, MaxLimit),
					InputSchema: listSchema(b),
					Annotations: readOnly,
				},
				run: h.wrap("list_"+toolID(id), func(ctx context.Context, _ *sdk.CallToolRequest, args json.RawMessage) (any, error) {
					return h.list(ctx, id, args)
				}),
			},
			tool{
				tool: &sdk.Tool{
					Name:        "get_" + toolID(id),
					Title:       "Get " + b.Name,
					Description: fmt.Sprintf("Get one %s record by its %s.", b.Name, b.Key),
					InputSchema: map[string]any{
						"type":                 "object",
						"properties":           map[string]any{"key": keySchema(b)},
						"required":             []string{"key"},
						"additionalProperties": false,
					},
					Annotations: readOnly,
				},
				run: h.wrap("get_"+toolID(id), func(ctx context.Context, _ *sdk.CallToolRequest, args json.RawMessage) (any, error) {
					return h.get(ctx, id, args)
				}),
			},
		)
		if s.MCPRecords() == stack.RecordsWrite {
			out = append(out, h.writeTools(b)...)
		}
	}
	for _, a := range s.MCPActions() {
		out = append(out, h.actionTool(a))
	}
	if len(s.MCPActions()) > 0 {
		out = append(out, h.openCardTool(), h.setFieldTool())
	}
	return out
}

// toolID writes an ID as part of a tool name: refund-request → refund_request.
func toolID(id string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			return r
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		}
		return '_'
	}, id)
}

// wrap turns a function returning a value into a tool handler: the value is
// the structured result (and its JSON the text), and an error is reported to
// the agent as a failed call it can correct.
func (h *handlers) wrap(name string, f func(context.Context, *sdk.CallToolRequest, json.RawMessage) (any, error)) sdk.ToolHandler {
	return func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		args := req.Params.Arguments
		if len(bytes.TrimSpace(args)) == 0 || string(bytes.TrimSpace(args)) == "null" {
			args = json.RawMessage("{}")
		}
		start := time.Now()
		v, err := f(ctx, req, args)
		who := ""
		if t := tokenInfo(req); t != nil {
			who = t.UserID + ": "
		}
		h.logf("%s%s %s → %s (%s)", who, name, compact(args), outcome(v, err), time.Since(start).Round(time.Millisecond))
		if err != nil {
			res := &sdk.CallToolResult{}
			res.SetError(err)
			return res, nil
		}
		text, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(text)}}, StructuredContent: v}, nil
	}
}

func (h *handlers) logf(format string, args ...any) {
	if h.log == nil {
		return
	}
	h.logMu.Lock()
	defer h.logMu.Unlock()
	fmt.Fprintf(h.log, "mcp: "+format+"\n", args...)
}

func compact(args json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, args) != nil {
		return "(invalid JSON)"
	}
	s := b.String()
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

func outcome(v any, err error) string {
	switch {
	case err != nil:
		return "error: " + err.Error()
	case v == nil:
		return "ok"
	}
	switch v := v.(type) {
	case listResult:
		return fmt.Sprintf("%d record(s)", len(v.Records))
	case *actionResult:
		if len(v.Notes) > 0 {
			return "ok: " + strings.Join(v.Notes, " | ")
		}
	}
	return "ok"
}

// ---------------------------------------------------------------------------
// describe_stack

type description struct {
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	Backgrounds []bgDescription  `json:"backgrounds"`
	Cards       []cardDesciption `json:"cards"`
}

type bgDescription struct {
	ID     string             `json:"id"`
	Name   string             `json:"name"`
	Key    string             `json:"key,omitempty"`
	Fields []fieldDescription `json:"fields"`
	Tools  []string           `json:"tools"`
}

type fieldDescription struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Label    string   `json:"label,omitempty"`
	Enum     []string `json:"enum,omitempty"`
	Required bool     `json:"required,omitempty"`
}

type cardDesciption struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Tools []string `json:"tools"`
}

func (h *handlers) describe() description {
	s := h.rt.Stack()
	d := description{Name: s.Name, Description: s.Description, Backgrounds: []bgDescription{}, Cards: []cardDesciption{}}
	for _, b := range s.Backgrounds {
		bd := bgDescription{ID: b.ID, Name: b.Name, Key: b.Key, Fields: []fieldDescription{}, Tools: []string{}}
		for _, f := range b.Fields {
			bd.Fields = append(bd.Fields, fieldDescription{Name: f.Name, Type: f.Type, Label: f.Label, Enum: f.Enum, Required: f.Required})
		}
		if b.IsBound() && s.MCPRecords() != stack.RecordsNone {
			bd.Tools = []string{"list_" + toolID(b.ID), "get_" + toolID(b.ID)}
			if s.MCPRecords() == stack.RecordsWrite {
				bd.Tools = append(bd.Tools, "create_"+toolID(b.ID), "update_"+toolID(b.ID), "delete_"+toolID(b.ID))
			}
		}
		d.Backgrounds = append(d.Backgrounds, bd)
	}
	for _, c := range s.Cards {
		d.Cards = append(d.Cards, cardDesciption{ID: c.ID, Name: c.Name, Tools: []string{}})
	}
	for _, a := range s.MCPActions() {
		name := actionName(a)
		for i := range d.Backgrounds {
			if a.Background != nil && d.Backgrounds[i].ID == a.Background.ID {
				d.Backgrounds[i].Tools = append(d.Backgrounds[i].Tools, name)
			}
		}
		for i := range d.Cards {
			onCard := a.Card != nil && d.Cards[i].ID == a.Card.ID
			onShared := a.Background != nil && !a.Background.IsBound() && s.Card(d.Cards[i].ID).Background == a.Background.ID
			if onCard || onShared {
				d.Cards[i].Tools = append(d.Cards[i].Tools, name)
			}
		}
	}
	return d
}

// ---------------------------------------------------------------------------
// list and get

// fieldSchema is the JSON schema of a field's values.
func fieldSchema(f *stack.Field) map[string]any {
	if f == nil {
		return map[string]any{}
	}
	var s map[string]any
	switch f.Type {
	case stack.Number:
		s = map[string]any{"type": "number"}
	case stack.Boolean:
		s = map[string]any{"type": "boolean"}
	case stack.Date:
		s = map[string]any{"type": "string", "format": "date", "description": "YYYY-MM-DD"}
	default:
		s = map[string]any{"type": "string"}
		if len(f.Enum) > 0 {
			s["enum"] = f.Enum
		}
	}
	if f.Label != "" {
		if d, ok := s["description"].(string); ok {
			s["description"] = f.Label + " (" + d + ")"
		} else {
			s["description"] = f.Label
		}
	}
	return s
}

func listSchema(b *stack.Background) map[string]any {
	where := map[string]any{}
	names := make([]string, 0, len(b.Fields))
	for _, f := range b.Fields {
		where[f.Name] = fieldSchema(f)
		names = append(names, f.Name)
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"where": map[string]any{
				"type":                 "object",
				"description":          "Field values that must all match exactly.",
				"properties":           where,
				"additionalProperties": false,
			},
			"order_by":   map[string]any{"type": "string", "enum": names, "description": "Field to sort by; default " + b.Key},
			"descending": map[string]any{"type": "boolean", "description": "Sort from highest to lowest"},
			"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": MaxLimit, "description": "At most this many records; default 20"},
			"offset":     map[string]any{"type": "integer", "minimum": 0, "description": "Skip this many records first"},
		},
		"additionalProperties": false,
	}
}

type listArgs struct {
	Where      map[string]json.RawMessage `json:"where"`
	OrderBy    string                     `json:"order_by"`
	Descending bool                       `json:"descending"`
	Limit      *int                       `json:"limit"`
	Offset     int                        `json:"offset"`
}

type listResult struct {
	Records []any `json:"records"`
	Offset  int   `json:"offset"`
	More    bool  `json:"more"` // there are records after these
}

func (h *handlers) background(id string) (*stack.Background, error) {
	b := h.rt.Stack().Background(id)
	if b == nil || !b.IsBound() {
		return nil, fmt.Errorf("background %q is no longer bound to a data source", id)
	}
	return b, nil
}

func (h *handlers) list(ctx context.Context, id string, raw json.RawMessage) (any, error) {
	b, err := h.background(id)
	if err != nil {
		return nil, err
	}
	var args listArgs
	if err := decodeStrict(raw, &args); err != nil {
		return nil, err
	}
	limit := 20
	if args.Limit != nil {
		limit = *args.Limit
	}
	if limit < 1 || limit > MaxLimit {
		return nil, fmt.Errorf("limit must be from 1 to %d", MaxLimit)
	}
	if args.Offset < 0 {
		return nil, errors.New("offset must not be negative")
	}

	// The filters become `field is value and …`. Values are passed as
	// identifiers that cannot be field names, which the query's Eval
	// resolves, so every store treats them exactly as script values.
	q := &interp.Query{Background: b.ID, Limit: interp.Number(limit + 1), Offset: interp.Number(args.Offset)}
	values := map[string]interp.Value{}
	names := make([]string, 0, len(args.Where))
	for name := range args.Where {
		names = append(names, name)
	}
	sort.Strings(names)
	for i, name := range names {
		f := b.Field(name)
		if f == nil {
			return nil, fmt.Errorf("where: %s has no field %q", b.ID, name)
		}
		v, err := fieldValue(f, args.Where[name])
		if err != nil {
			return nil, fmt.Errorf("where: %w", err)
		}
		param := fmt.Sprintf("value %d", i) // a space: never a field name
		values[param] = v
		cond := &ast.BinaryExpr{Op: ast.OpIs, X: &ast.Ident{Name: name}, Y: &ast.Ident{Name: param}}
		if q.Where == nil {
			q.Where = cond
		} else {
			q.Where = &ast.BinaryExpr{Op: ast.OpAnd, X: q.Where, Y: cond}
		}
	}
	q.Eval = func(x ast.Expr) (interp.Value, error) {
		if id, ok := x.(*ast.Ident); ok {
			if v, ok := values[id.Name]; ok {
				return v, nil
			}
		}
		return nil, fmt.Errorf("unexpected expression in a generated query")
	}
	if args.OrderBy != "" {
		if b.Field(args.OrderBy) == nil {
			return nil, fmt.Errorf("order_by: %s has no field %q", b.ID, args.OrderBy)
		}
		q.OrderBy = []*ast.OrderItem{{Column: &ast.Ident{Name: args.OrderBy}, Desc: args.Descending}}
	} else if args.Descending {
		q.OrderBy = []*ast.OrderItem{{Column: &ast.Ident{Name: b.Key}, Desc: true}}
	}

	rows, err := h.rt.Store.List(ctx, b, q)
	if err != nil {
		return nil, err
	}
	res := listResult{Records: []any{}, Offset: args.Offset}
	for i, r := range rows.Elems {
		if i == limit {
			res.More = true
			break
		}
		res.Records = append(res.Records, interp.JSONValue(r))
	}
	return res, nil
}

func (h *handlers) get(ctx context.Context, id string, raw json.RawMessage) (any, error) {
	b, err := h.background(id)
	if err != nil {
		return nil, err
	}
	var args struct {
		Key json.RawMessage `json:"key"`
	}
	if err := decodeStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.Key == nil {
		return nil, errors.New("key is required")
	}
	key, err := fieldValue(b.Field(b.Key), args.Key)
	if err != nil {
		return nil, fmt.Errorf("key: %w", err)
	}
	r, err := h.rt.Store.Get(ctx, b, key)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, fmt.Errorf("there is no %s with %s %s", b.Name, b.Key, interp.FormatText(key))
	}
	return interp.JSONValue(r), nil
}

// fieldValue converts a JSON value to a field's type.
func fieldValue(f *stack.Field, raw json.RawMessage) (interp.Value, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	if v == nil {
		return interp.Empty{}, nil
	}
	bad := func(want string) error { return fmt.Errorf("%s is a %s field; got %s", f.Name, want, string(raw)) }
	switch f.Type {
	case stack.Number:
		n, ok := v.(float64)
		if !ok {
			return nil, bad("number")
		}
		return interp.Number(n), nil
	case stack.Boolean:
		b, ok := v.(bool)
		if !ok {
			return nil, bad("boolean")
		}
		return interp.Bool(b), nil
	case stack.Date:
		s, ok := v.(string)
		if !ok {
			return nil, bad("date (YYYY-MM-DD)")
		}
		t, err := time.Parse(time.DateOnly, s) // UTC midnight, as stored dates are
		if err != nil {
			return nil, bad("date (YYYY-MM-DD)")
		}
		return interp.Date{T: t, DateOnly: true}, nil
	default:
		s, ok := v.(string)
		if !ok {
			return nil, bad("text")
		}
		if len(f.Enum) > 0 && s != "" && !slices.Contains(f.Enum, s) {
			return nil, fmt.Errorf("%s must be one of %s; got %q", f.Name, strings.Join(f.Enum, ", "), s)
		}
		return interp.Text(s), nil
	}
}

// decodeStrict decodes tool arguments, refusing unknown fields: the SDK
// does not validate inputs for tools with hand-written schemas.
func decodeStrict(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("bad arguments: %w", err)
	}
	if dec.More() {
		return errors.New("bad arguments: unexpected data after the arguments")
	}
	return nil
}
