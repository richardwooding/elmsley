// Package runtime runs a stack for one user at a time: it tracks where the
// user is, holds the record being edited, turns UI events into Patter
// messages, and acts as the interpreter's Host.
//
// A Runtime holds what is shared by everyone using a stack (its parsed
// scripts and data store); a Session is one user's visit. A Session is not
// safe for concurrent use: the server feeds it one event at a time.
package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Runtime is a loaded stack ready to run.
type Runtime struct {
	Stack *stack.Stack
	Store Store
	// Sources runs `sql` and `request`. Nil means they are unavailable, as
	// when running on seed data.
	Sources Sources

	scripts map[*stack.Script]*interp.Script
	cards   []*stack.Card // navigation order
}

// New parses every script in s. It fails if any script has a syntax error;
// run `elmsley check` for details.
func New(s *stack.Stack, store Store) (*Runtime, error) {
	rt := &Runtime{Stack: s, Store: store, scripts: map[*stack.Script]*interp.Script{}, cards: s.Cards}
	var all []*stack.Script
	add := func(sc *stack.Script) {
		if sc != nil {
			all = append(all, sc)
		}
	}
	add(s.Script)
	for _, b := range s.Backgrounds {
		add(b.Script)
		for _, p := range b.Parts {
			add(p.Script)
		}
	}
	for _, c := range s.Cards {
		add(c.Script)
		for _, p := range c.Parts {
			add(p.Script)
		}
	}
	for _, sc := range all {
		f, errs := parser.ParseFile(sc.Source)
		if len(errs) > 0 {
			return nil, fmt.Errorf("%s:%s", sc.Path, errs[0])
		}
		rt.scripts[sc] = interp.NewScript(sc.Path, f)
	}
	return rt, nil
}

// chain converts a stack message path to interpreter scripts.
func (rt *Runtime) chain(bgID, cardID, partID string) []*interp.Script {
	var out []*interp.Script
	for _, sc := range rt.Stack.Chain(bgID, cardID, partID) {
		out = append(out, rt.scripts[sc])
	}
	return out
}

// Sources reaches live data sources for `sql` and `request`.
type Sources interface {
	SQL(ctx context.Context, source, query string, args []interp.Value) (*interp.List, error)
	Request(ctx context.Context, source, method, path string, data interp.Value) (interp.Value, error)
}

// Client is the user interface a Session talks to.
type Client interface {
	Notify(ctx context.Context, msg string) error
	Ask(ctx context.Context, prompt string) (answer string, ok bool, err error)
	Confirm(ctx context.Context, prompt string) (bool, error)
}

// Session is one user's visit to a stack.
type Session struct {
	interp.BaseHost // ask ai is not available yet

	rt     *Runtime
	client Client
	ip     *interp.Interp
	user   *interp.Record

	// Location: a record of a bound background, or a card.
	bg     *stack.Background // background of the current card or record; may be nil
	card   *stack.Card       // nil when on a record
	record *interp.Record    // the record being edited (bound backgrounds)
	saved  *interp.Record    // record as last loaded or saved, to detect changes

	values map[string]map[string]interp.Value            // scope → part → value
	props  map[string]map[string]map[string]interp.Value // scope → part → property → value
}

// NewSession starts a visit: it goes to the stack's start and sends
// openStack and openCard. user is what `the user` returns.
func (rt *Runtime) NewSession(ctx context.Context, client Client, user *interp.Record) (*Session, error) {
	s := &Session{
		rt:     rt,
		client: client,
		user:   user,
		values: map[string]map[string]interp.Value{},
		props:  map[string]map[string]map[string]interp.Value{},
	}
	s.ip = interp.New(interp.Options{Host: s})
	if err := s.goStart(ctx); err != nil {
		return nil, err
	}
	if err := s.send(ctx, rt.chain("", "", ""), nil, "openStack"); err != nil {
		return s, err
	}
	return s, s.send(ctx, s.locationChain(""), nil, "openCard")
}

// ErrNothingToShow is returned for a stack with no cards and no bound backgrounds.
var ErrNothingToShow = errors.New("this stack has no cards or bound backgrounds to show")

func (s *Session) goStart(ctx context.Context) error {
	st := s.rt.Stack
	if c := st.Card(st.Start); c != nil {
		s.showCard(c)
		return nil
	}
	if b := st.Background(st.Start); b != nil && b.IsBound() {
		return s.showFirstRecord(ctx, b)
	}
	if len(s.rt.cards) > 0 {
		s.showCard(s.rt.cards[0])
		return nil
	}
	for _, b := range st.Backgrounds {
		if b.IsBound() {
			return s.showFirstRecord(ctx, b)
		}
	}
	return ErrNothingToShow
}

func (s *Session) showCard(c *stack.Card) {
	s.card, s.bg, s.record, s.saved = c, s.rt.Stack.Background(c.Background), nil, nil
}

func (s *Session) showRecord(bg *stack.Background, r *interp.Record) {
	s.card, s.bg = nil, bg
	if r == nil {
		s.record, s.saved = nil, nil
		return
	}
	s.saved = r.Clone()
	s.record = r
}

func (s *Session) showFirstRecord(ctx context.Context, bg *stack.Background) error {
	rows, err := s.rt.Store.List(ctx, bg, nil)
	if err != nil {
		return err
	}
	var first *interp.Record
	if len(rows.Elems) > 0 {
		first = rows.Elems[0].(*interp.Record)
	}
	s.showRecord(bg, first)
	return nil
}

// scope identifies whose parts are in view, for per-part state.
func (s *Session) scope() string {
	if s.card != nil {
		return "card:" + s.card.ID
	}
	return "background:" + s.bg.ID
}

// locationChain is the message path for the current card or record, or for
// one of its parts.
func (s *Session) locationChain(partID string) []*interp.Script {
	if s.card != nil {
		return s.rt.chain("", s.card.ID, partID)
	}
	return s.rt.chain(s.bg.ID, "", partID)
}

// send dispatches a message, ignoring whether anyone handled it.
func (s *Session) send(ctx context.Context, chain []*interp.Script, target interp.Object, msg string, args ...interp.Value) error {
	_, err := s.ip.Dispatch(ctx, chain, target, msg, args...)
	return err
}

// ---------------------------------------------------------------------------
// Events from the user interface

// Event sends a message such as "click" to a part on the current card.
func (s *Session) Event(ctx context.Context, partID, msg string) error {
	p := s.part(partID)
	if p == nil {
		return fmt.Errorf("no part %q here", partID)
	}
	return s.send(ctx, s.locationChain(partID), s.partObject(p), msg)
}

// Change sets a part's value from user input and sends it "change".
func (s *Session) Change(ctx context.Context, partID string, raw any) error {
	p := s.part(partID)
	if p == nil {
		return fmt.Errorf("no part %q here", partID)
	}
	v, err := fromInput(raw, s.boundField(p))
	if err != nil {
		return err
	}
	obj := s.partObject(p)
	if err := obj.SetValue(ctx, v); err != nil {
		return err
	}
	return s.send(ctx, s.locationChain(partID), obj, "change")
}

// Navigate moves to the next, previous, first or last card or record.
func (s *Session) Navigate(ctx context.Context, dir ast.GoDir) error {
	return s.Go(ctx, dir, interp.Empty{})
}

// GoToCard moves to the card with the given ID, or to the first record of
// the bound background with that ID.
func (s *Session) GoToCard(ctx context.Context, id string) error {
	if c := s.rt.Stack.Card(id); c != nil {
		return s.Go(ctx, ast.GoTo, s.cardObject(c))
	}
	if b := s.rt.Stack.Background(id); b != nil && b.IsBound() {
		return s.Go(ctx, ast.GoTo, s.backgroundObject(b))
	}
	return fmt.Errorf("no card %q", id)
}

// SaveRecord saves the record being edited.
func (s *Session) SaveRecord(ctx context.Context) error {
	if s.record == nil {
		return errors.New("there is no record to save")
	}
	return s.Save(ctx, s.record)
}

// RevertRecord discards unsaved changes to the record being edited.
func (s *Session) RevertRecord(context.Context) error {
	if s.record != nil {
		s.record = s.saved.Clone()
	}
	return nil
}

// NewRecordHere starts a new, unsaved record on the current bound background.
func (s *Session) NewRecordHere(ctx context.Context) error {
	if s.bg == nil || !s.bg.IsBound() {
		return errors.New("new records can only be made on a background bound to a data source")
	}
	if err := s.send(ctx, s.locationChain(""), nil, "closeCard"); err != nil {
		return err
	}
	r := newRecord(s.bg)
	s.record, s.saved, s.card = r, r.Clone(), nil
	return s.send(ctx, s.locationChain(""), nil, "openCard")
}

// DeleteRecordHere deletes the record being edited and moves to the next one.
func (s *Session) DeleteRecordHere(ctx context.Context) error {
	if s.record == nil {
		return errors.New("there is no record to delete")
	}
	return s.Delete(ctx, s.record)
}

// ---------------------------------------------------------------------------
// Parts

// scopeParts returns the parts in view: the background's, then the card's.
func (s *Session) scopeParts() []*stack.Part {
	var parts []*stack.Part
	if s.bg != nil {
		parts = append(parts, s.bg.Parts...)
	}
	if s.card != nil {
		parts = append(parts, s.card.Parts...)
	}
	return parts
}

func (s *Session) part(id string) *stack.Part {
	for _, p := range s.scopeParts() {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// boundField returns the background field a field part shows, or nil.
func (s *Session) boundField(p *stack.Part) *stack.Field {
	if p.Kind != "field" || p.Bind == "" || s.bg == nil {
		return nil
	}
	return s.bg.Field(p.Bind)
}

func (s *Session) partValue(p *stack.Part) interp.Value {
	if f := s.boundField(p); f != nil {
		if s.record != nil {
			return s.record.Get(f.Name)
		}
		if v, ok := s.values[s.scope()][p.ID]; ok {
			return v
		}
		if s.card != nil {
			if v, ok := s.card.Values[f.Name]; ok {
				return fromYAML(v, f.Type)
			}
		}
		return interp.Empty{}
	}
	if v, ok := s.values[s.scope()][p.ID]; ok {
		return v
	}
	return interp.Empty{}
}

func (s *Session) setPartValue(p *stack.Part, v interp.Value) {
	if f := s.boundField(p); f != nil && s.record != nil {
		s.record.Set(f.Name, v)
		return
	}
	if s.values[s.scope()] == nil {
		s.values[s.scope()] = map[string]interp.Value{}
	}
	s.values[s.scope()][p.ID] = v
}

func (s *Session) partProp(p *stack.Part, name string) (interp.Value, bool) {
	v, ok := s.props[s.scope()][p.ID][name]
	return v, ok
}

func (s *Session) setPartProp(p *stack.Part, name string, v interp.Value) {
	sc := s.scope()
	if s.props[sc] == nil {
		s.props[sc] = map[string]map[string]interp.Value{}
	}
	if s.props[sc][p.ID] == nil {
		s.props[sc][p.ID] = map[string]interp.Value{}
	}
	s.props[sc][p.ID][name] = v
}

func (s *Session) visible(p *stack.Part) bool {
	if v, ok := s.partProp(p, "visible"); ok {
		return bool(v.(interp.Bool))
	}
	return p.Visible == nil || *p.Visible
}

func (s *Session) enabled(p *stack.Part) bool {
	if v, ok := s.partProp(p, "enabled"); ok {
		return bool(v.(interp.Bool))
	}
	return p.Enabled == nil || *p.Enabled
}

func (s *Session) label(p *stack.Part) string {
	if v, ok := s.partProp(p, "label"); ok {
		return string(v.(interp.Text))
	}
	return p.Label
}
