package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

// agent is one MCP connection's visit to the stack: a runtime Session, used
// by one tool call at a time.
type agent struct {
	mu     sync.Mutex
	sess   *runtime.Session
	client *callClient
	user   *interp.Record
}

// agentFor returns the connection's agent, starting one for a new
// connection. It goes when the connection closes.
func (h *handlers) agentFor(req *sdk.CallToolRequest) (*agent, error) {
	h.agentsMu.Lock()
	defer h.agentsMu.Unlock()
	if a := h.agents[req.Session]; a != nil {
		return a, nil
	}
	user := h.user
	if h.users != nil {
		t := tokenInfo(req)
		if t == nil || h.users[t.UserID] == nil {
			return nil, errors.New("this connection is not signed in")
		}
		user = h.users[t.UserID]
	}
	a := &agent{client: &callClient{}, user: user}
	h.agents[req.Session] = a
	if ss := req.Session; ss != nil {
		go func() {
			ss.Wait()
			h.agentsMu.Lock()
			delete(h.agents, ss)
			h.agentsMu.Unlock()
		}()
	}
	return a, nil
}

// tokenInfo is the authenticated token a request came with, if any.
func tokenInfo(req *sdk.CallToolRequest) *auth.TokenInfo {
	if req.Extra == nil {
		return nil
	}
	return req.Extra.TokenInfo
}

// callClient stands in for the person at the screen during one tool call.
type callClient struct {
	confirm   bool
	answers   []string
	notes     []string
	confirmed []string
	answered  []qa
	cancelled []string // confirmations refused for want of confirm: true
	unasked   []string // questions with no answer left
}

type qa struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

func (c *callClient) reset(confirm bool, answers []string) {
	*c = callClient{confirm: confirm, answers: answers}
}

func (c *callClient) Notify(_ context.Context, msg string) error {
	c.notes = append(c.notes, msg)
	return nil
}

// Confirm says yes only if the call said confirm: true; otherwise it is
// cancelled, as if the person had pressed Cancel, and the call reports it.
func (c *callClient) Confirm(_ context.Context, prompt string) (bool, error) {
	if c.confirm {
		c.confirmed = append(c.confirmed, prompt)
		return true, nil
	}
	c.cancelled = append(c.cancelled, prompt)
	return false, nil
}

// Ask answers from the call's answers, in order; with none left it is
// cancelled (the script gets empty) and the call reports it.
func (c *callClient) Ask(_ context.Context, prompt string) (string, bool, error) {
	if len(c.answers) == 0 {
		c.unasked = append(c.unasked, prompt)
		return "", false, nil
	}
	a := c.answers[0]
	c.answers = c.answers[1:]
	c.answered = append(c.answered, qa{prompt, a})
	return a, true, nil
}

// actionResult is what a write or action tool returns.
type actionResult struct {
	Background string       `json:"background,omitempty"` // where the session ended up
	Card       string       `json:"card,omitempty"`
	Title      string       `json:"title,omitempty"`  // the card\'s or background\'s name
	Screen     []screenPart `json:"screen,omitempty"` // what a person would see there
	Record     any          `json:"record,omitempty"`
	Unsaved    bool         `json:"unsaved,omitempty"` // the record has changes no one saved
	Deleted    any          `json:"deleted,omitempty"` // the key of a deleted record
	Notes      []string     `json:"notes"`             // what the scripts said with notify
	Confirmed  []string     `json:"confirmed,omitempty"`
	Answered   []qa         `json:"answered,omitempty"`
}

// dialogArgs are the arguments every acting tool takes.
type dialogArgs struct {
	Confirm bool     `json:"confirm"`
	Answers []string `json:"answers"`
}

var dialogProps = map[string]any{
	"confirm": map[string]any{"type": "boolean", "description": "Say yes to confirmations the script asks for. Without it they are cancelled and the call fails with the question, so you can decide."},
	"answers": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Answers, in order, to questions the script asks."},
}

// act runs f in the connection's session as one person's action, and
// reports what happened. A refused confirmation or unanswered question
// makes the call fail with what to send next.
func (h *handlers) act(ctx context.Context, req *sdk.CallToolRequest, d dialogArgs, f func(*runtime.Session) error) (*actionResult, error) {
	a, err := h.agentFor(req)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.client.reset(d.Confirm, d.Answers)
	if a.sess == nil {
		s, err := h.rt.NewSession(ctx, a.client, a.user)
		if s == nil {
			return nil, err
		}
		a.sess = s // a failing openStack or openCard handler does not end the visit
	}
	err = f(a.sess)
	c := a.client
	said := ""
	if len(c.notes) > 0 {
		said = fmt.Sprintf(" The tool said: %s.", strings.Join(c.notes, " | "))
	}
	switch {
	case err != nil:
		if said == "" {
			return nil, err
		}
		return nil, fmt.Errorf("%s.%s", strings.TrimSuffix(err.Error(), "."), said)
	case len(c.cancelled) > 0:
		return nil, fmt.Errorf("the tool asked for confirmation (%s) and it was cancelled, so the action did not go ahead.%s"+
			" Call again with \"confirm\": true to confirm", quoteAll(c.cancelled), said)
	case len(c.unasked) > 0:
		return nil, fmt.Errorf("the tool asked %s and had no answer, so it was cancelled.%s"+
			" Call again with \"answers\" in the order asked", quoteAll(c.unasked), said)
	}
	res := &actionResult{Notes: append([]string{}, c.notes...), Confirmed: c.confirmed, Answered: c.answered}
	bg, card, rec, dirty := a.sess.Here()
	if bg != nil {
		res.Background = bg.ID
	}
	if card != nil {
		res.Card = card.ID
	}
	if rec != nil {
		res.Record, res.Unsaved = interp.JSONValue(rec), dirty
	}
	if v, err := a.sess.View(ctx); err == nil {
		res.Title, res.Screen = v.Title, screen(v)
	}
	return res, nil
}

// screenPart is one part as a person sees it.
type screenPart struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Label   string `json:"label,omitempty"`
	Value   any    `json:"value,omitempty"`
	Enabled bool   `json:"enabled"`
	More    int    `json:"more_rows,omitempty"` // table rows left out
}

// maxRows is how many rows of a table a screen shows.
const maxRows = 25

// screen is the visible parts of a view, without layout: a game's board in
// its buttons' labels, a score in a field, a table's rows.
func screen(v *runtime.View) []screenPart {
	out := []screenPart{}
	for _, p := range v.Parts {
		if !p.Visible {
			continue
		}
		sp := screenPart{ID: p.ID, Kind: p.Kind, Label: p.Label, Value: p.Value, Enabled: p.Enabled}
		if rows, ok := p.Value.([]any); ok && len(rows) > maxRows {
			sp.Value, sp.More = rows[:maxRows], len(rows)-maxRows
		}
		out = append(out, sp)
	}
	return out
}

// openCardTool goes to a card, or a record, and shows it, so an agent can
// look before it acts.
func (h *handlers) openCardTool() tool {
	s := h.rt.Stack()
	var places []string
	for _, c := range s.Cards {
		places = append(places, c.ID)
	}
	for _, b := range s.Backgrounds {
		if b.IsBound() {
			places = append(places, b.ID)
		}
	}
	return tool{
		tool: &sdk.Tool{
			Name:  "open_card",
			Title: "Open a card",
			Description: "Go to a card, or to a record of a bound background (by its key; without one, the first record), " +
				"as a person navigating would; its openCard script runs. Returns what is on screen there: each visible part's " +
				"label, value and whether it can be used. Use it to look before pressing buttons.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"card": map[string]any{"type": "string", "enum": places, "description": "A card ID, or a bound background's ID"},
					"key":  map[string]any{"description": "For a background: the key of the record to open"},
				},
				"required":             []string{"card"},
				"additionalProperties": false,
			},
			Annotations: &sdk.ToolAnnotations{DestructiveHint: ptr(false)},
		},
		run: h.wrap("open_card", func(ctx context.Context, req *sdk.CallToolRequest, raw json.RawMessage) (any, error) {
			var args struct {
				Card string          `json:"card"`
				Key  json.RawMessage `json:"key"`
			}
			if err := decodeStrict(raw, &args); err != nil {
				return nil, err
			}
			st := h.rt.Stack()
			var key interp.Value
			switch b := st.Background(args.Card); {
			case st.Card(args.Card) != nil:
				if args.Key != nil {
					return nil, errors.New("bad arguments: a card takes no key")
				}
			case b != nil && b.IsBound():
				if args.Key != nil {
					k, err := keyValue(b, args.Key)
					if err != nil {
						return nil, err
					}
					key = k
				}
			default:
				return nil, fmt.Errorf("there is no card or bound background %q", args.Card)
			}
			return h.act(ctx, req, dialogArgs{}, func(s *runtime.Session) error {
				if key != nil {
					return s.GoToRecord(ctx, args.Card, key)
				}
				return s.GoToCard(ctx, args.Card)
			})
		}),
	}
}

func quoteAll(prompts []string) string {
	q := make([]string, len(prompts))
	for i, p := range prompts {
		q[i] = fmt.Sprintf("%q", p)
	}
	return strings.Join(q, ", ")
}

// ---------------------------------------------------------------------------
// create, update and delete

func (h *handlers) writeTools(b *stack.Background) []tool {
	id := b.ID
	changes := &sdk.ToolAnnotations{DestructiveHint: ptr(true)}
	values := func(required bool) map[string]any {
		props := map[string]any{}
		var req []string
		for _, f := range b.Fields {
			if f.Name == b.Key && !required {
				continue // the key cannot change
			}
			props[f.Name] = fieldSchema(f)
			if required && f.Required && f.Name != b.Key {
				req = append(req, f.Name)
			}
		}
		s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
		if len(req) > 0 {
			s["required"] = req
		}
		return s
	}
	object := func(props map[string]any, required ...string) map[string]any {
		all := map[string]any{}
		for k, v := range dialogProps {
			all[k] = v
		}
		for k, v := range props {
			all[k] = v
		}
		return map[string]any{"type": "object", "properties": all, "required": required, "additionalProperties": false}
	}
	key := keySchema(b)
	return []tool{
		{
			tool: &sdk.Tool{
				Name:  "create_" + toolID(id),
				Title: "Create " + b.Name,
				Description: fmt.Sprintf("Create a %s record and save it, as a person would: the tool's checks run first and may refuse it. "+
					"Leave out %s to have it assigned. Returns the saved record.", b.Name, b.Key),
				InputSchema: object(map[string]any{"values": values(true)}, "values"),
				Annotations: &sdk.ToolAnnotations{DestructiveHint: ptr(false)},
			},
			run: h.wrap("create_"+toolID(id), func(ctx context.Context, req *sdk.CallToolRequest, raw json.RawMessage) (any, error) {
				var args struct {
					dialogArgs
					Values map[string]json.RawMessage `json:"values"`
				}
				if err := decodeStrict(raw, &args); err != nil {
					return nil, err
				}
				vals, err := fieldValues(b, args.Values, true)
				if err != nil {
					return nil, err
				}
				return h.act(ctx, req, args.dialogArgs, func(s *runtime.Session) error {
					if err := s.GoToCard(ctx, id); err != nil {
						return err
					}
					if err := s.NewRecordHere(ctx); err != nil {
						return err
					}
					if err := s.SetFields(ctx, vals); err != nil {
						return err
					}
					return s.SaveRecord(ctx)
				})
			}),
		},
		{
			tool: &sdk.Tool{
				Name:  "update_" + toolID(id),
				Title: "Update " + b.Name,
				Description: fmt.Sprintf("Change fields of the %s record with the given %s and save it, as a person would: "+
					"the tool's checks run first and may refuse it. Fields not given keep their values. Returns the saved record.", b.Name, b.Key),
				InputSchema: object(map[string]any{"key": key, "values": values(false)}, "key", "values"),
				Annotations: changes,
			},
			run: h.wrap("update_"+toolID(id), func(ctx context.Context, req *sdk.CallToolRequest, raw json.RawMessage) (any, error) {
				var args struct {
					dialogArgs
					Key    json.RawMessage            `json:"key"`
					Values map[string]json.RawMessage `json:"values"`
				}
				if err := decodeStrict(raw, &args); err != nil {
					return nil, err
				}
				k, err := keyValue(b, args.Key)
				if err != nil {
					return nil, err
				}
				if _, ok := args.Values[b.Key]; ok {
					return nil, fmt.Errorf("values: the key %s cannot be changed", b.Key)
				}
				vals, err := fieldValues(b, args.Values, false)
				if err != nil {
					return nil, err
				}
				return h.act(ctx, req, args.dialogArgs, func(s *runtime.Session) error {
					if err := s.GoToRecord(ctx, id, k); err != nil {
						return err
					}
					if err := s.SetFields(ctx, vals); err != nil {
						return err
					}
					return s.SaveRecord(ctx)
				})
			}),
		},
		{
			tool: &sdk.Tool{
				Name:  "delete_" + toolID(id),
				Title: "Delete " + b.Name,
				Description: fmt.Sprintf("Delete the %s record with the given %s. This cannot be undone, so it needs confirm: true.",
					b.Name, b.Key),
				InputSchema: object(map[string]any{"key": key}, "key", "confirm"),
				Annotations: changes,
			},
			run: h.wrap("delete_"+toolID(id), func(ctx context.Context, req *sdk.CallToolRequest, raw json.RawMessage) (any, error) {
				var args struct {
					dialogArgs
					Key json.RawMessage `json:"key"`
				}
				if err := decodeStrict(raw, &args); err != nil {
					return nil, err
				}
				k, err := keyValue(b, args.Key)
				if err != nil {
					return nil, err
				}
				if !args.Confirm {
					return nil, fmt.Errorf("deleting cannot be undone; call again with \"confirm\": true to delete %s %s", b.Name, interp.FormatText(k))
				}
				res, err := h.act(ctx, req, args.dialogArgs, func(s *runtime.Session) error {
					if err := s.GoToRecord(ctx, id, k); err != nil {
						return err
					}
					return s.DeleteRecordHere(ctx)
				})
				if res != nil {
					// The session has moved on to another record; report the deletion, not that.
					res.Deleted, res.Record, res.Unsaved = interp.JSONValue(k), nil, false
				}
				return res, err
			}),
		},
	}
}

// keySchema is the schema of a background's key, described for agents.
func keySchema(b *stack.Background) map[string]any {
	s := fieldSchema(b.Field(b.Key))
	desc := fmt.Sprintf("The %s of the %s record", b.Key, b.Name)
	if d, ok := s["description"].(string); ok {
		desc += " (" + d + ")"
	}
	s["description"] = desc
	return s
}

func keyValue(b *stack.Background, raw json.RawMessage) (interp.Value, error) {
	if raw == nil {
		return nil, errors.New("key is required")
	}
	k, err := fieldValue(b.Field(b.Key), raw)
	if err != nil {
		return nil, fmt.Errorf("key: %w", err)
	}
	return k, nil
}

// fieldValues converts the values of a create or update, checking that a
// new record has its required fields.
func fieldValues(b *stack.Background, raw map[string]json.RawMessage, create bool) (map[string]interp.Value, error) {
	out := map[string]interp.Value{}
	for name, r := range raw {
		f := b.Field(name)
		if f == nil {
			return nil, fmt.Errorf("values: %s has no field %q", b.ID, name)
		}
		v, err := fieldValue(f, r)
		if err != nil {
			return nil, fmt.Errorf("values: %w", err)
		}
		out[name] = v
	}
	if create {
		for _, f := range b.Fields {
			if _, empty := out[f.Name].(interp.Empty); f.Required && f.Name != b.Key && (out[f.Name] == nil || empty) {
				return nil, fmt.Errorf("values: %s is required", f.Name)
			}
		}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// actions

// actionName is an action's tool name: refund-request/approve →
// refund_request_approve.
func actionName(a stack.Action) string { return toolID(a.Owner()) + "_" + toolID(a.Part.ID) }

func (h *handlers) actionTool(a stack.Action) tool {
	name := actionName(a)
	label := a.Part.Label
	if label == "" {
		label = a.Part.ID
	}
	props := map[string]any{}
	for k, v := range dialogProps {
		props[k] = v
	}
	required := []string{}
	var desc string
	if b := a.Background; b != nil {
		props["key"] = keySchema(b)
		required = append(required, "key")
		desc = fmt.Sprintf("Press the %q button on the %s record with the given %s, as a person would; this runs the button's script.", label, b.Name, b.Key)
	} else {
		desc = fmt.Sprintf("Press the %q button on the %s card, as a person would; this runs the button's script.", label, a.Card.Name)
	}
	desc += " Returns what the script said and where it left things."
	return tool{
		tool: &sdk.Tool{
			Name:        name,
			Title:       label + " (" + a.Owner() + ")",
			Description: desc,
			InputSchema: map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false},
			Annotations: &sdk.ToolAnnotations{DestructiveHint: ptr(true)},
		},
		run: h.wrap(name, func(ctx context.Context, req *sdk.CallToolRequest, raw json.RawMessage) (any, error) {
			var args struct {
				dialogArgs
				Key json.RawMessage `json:"key"`
			}
			if err := decodeStrict(raw, &args); err != nil {
				return nil, err
			}
			var key interp.Value
			if b := a.Background; b != nil {
				k, err := keyValue(b, args.Key)
				if err != nil {
					return nil, err
				}
				key = k
			} else if args.Key != nil {
				return nil, errors.New("bad arguments: a card's button takes no key")
			}
			return h.act(ctx, req, args.dialogArgs, func(s *runtime.Session) error {
				if a.Background != nil {
					if err := s.GoToRecord(ctx, a.Background.ID, key); err != nil {
						return err
					}
				} else if err := s.GoToCard(ctx, a.Card.ID); err != nil {
					return err
				}
				return s.Event(ctx, a.Part.ID, "click")
			})
		}),
	}
}

func ptr[T any](v T) *T { return &v }
