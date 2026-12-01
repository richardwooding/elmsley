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
	"sort"
	"sync"
	"sync/atomic"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/patter/stdlib"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Runtime is a loaded stack ready to run.
type Runtime struct {
	Store Store
	// Sources runs `sql` and `request`. Nil means they are unavailable, as
	// when running on seed data.
	Sources Sources
	// AI answers `ask ai`. Nil means it is unavailable.
	AI AI
	// Mailer delivers email.send's messages. Nil means email is unavailable.
	Mailer stdlib.Mailer

	cur atomic.Pointer[version]

	watchMu  sync.Mutex
	watchers []func(*stack.Stack)
}

// OnReload registers f to be called with each new version of the stack,
// after Reload has published it. f runs on the goroutine that reloaded.
func (rt *Runtime) OnReload(f func(*stack.Stack)) {
	rt.watchMu.Lock()
	defer rt.watchMu.Unlock()
	rt.watchers = append(rt.watchers, f)
}

// version is one immutable snapshot of a stack and its parsed scripts.
// Reload publishes a new one; each session moves to it at its next event,
// while a script already running finishes on the version it started with.
type version struct {
	stack   *stack.Stack
	scripts map[*stack.Script]*interp.Script
	cards   []*stack.Card // navigation order
}

// New parses every script in s. It fails if any script has a syntax error;
// run `elmsley check` for details.
func New(s *stack.Stack, store Store) (*Runtime, error) {
	rt := &Runtime{Store: store}
	if err := rt.Reload(s); err != nil {
		return nil, err
	}
	return rt, nil
}

// Stack returns the stack as of the latest Reload.
func (rt *Runtime) Stack() *stack.Stack { return rt.cur.Load().stack }

// Reload switches to a new version of the stack, as after an edit. If any
// script has a syntax error it returns the error and keeps running the
// previous version.
func (rt *Runtime) Reload(s *stack.Stack) error {
	v := &version{stack: s, scripts: map[*stack.Script]*interp.Script{}, cards: s.Cards}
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
			return fmt.Errorf("%s:%s", sc.Path, errs[0])
		}
		v.scripts[sc] = interp.NewScript(sc.Path, f)
	}
	first := rt.cur.Load() == nil
	rt.cur.Store(v)
	if !first {
		rt.watchMu.Lock()
		watchers := append([]func(*stack.Stack){}, rt.watchers...)
		rt.watchMu.Unlock()
		for _, f := range watchers {
			f(s)
		}
	}
	return nil
}

// chain converts a stack message path to interpreter scripts.
func (v *version) chain(bgID, cardID, partID string) []*interp.Script {
	var out []*interp.Script
	for _, sc := range v.stack.Chain(bgID, cardID, partID) {
		out = append(out, v.scripts[sc])
	}
	return out
}

// Sources reaches live data sources for `sql` and `request`.
type Sources interface {
	SQL(ctx context.Context, source, query string, args []interp.Value) (*interp.List, error)
	Request(ctx context.Context, source, method, path string, data interp.Value) (interp.Value, error)
}

// AI answers `ask ai prompt with data as type`.
type AI interface {
	Ask(ctx context.Context, prompt string, data interp.Value, as ast.Type) (interp.Value, error)
}

// Client is the user interface a Session talks to.
type Client interface {
	Notify(ctx context.Context, msg string) error
	Ask(ctx context.Context, prompt string) (answer string, ok bool, err error)
	Confirm(ctx context.Context, prompt string) (bool, error)
}

// Session is one user's visit to a stack.
type Session struct {
	interp.BaseHost

	rt     *Runtime
	v      *version // the version of the stack this session is on
	client Client
	ip     *interp.Interp
	user   *interp.Record

	// Location: a record of a bound background, or a card.
	bg     *stack.Background // background of the current card or record; may be nil
	card   *stack.Card       // nil when on a record
	record *interp.Record    // the record being edited (bound backgrounds)
	saved  *interp.Record    // record as last loaded or saved, to detect changes
	// saving holds the records whose beforeSave or afterSave is running,
	// innermost last; the last is `the current record` while it runs.
	saving []*interp.Record

	values map[string]map[string]interp.Value            // scope → part → value
	props  map[string]map[string]map[string]interp.Value // scope → part → property → value
}

// NewSession starts a visit: it goes to the stack's start and sends
// openStack and openCard. user is what `the user` returns.
func (rt *Runtime) NewSession(ctx context.Context, client Client, user *interp.Record) (*Session, error) {
	s := &Session{
		rt:     rt,
		v:      rt.cur.Load(),
		client: client,
		user:   user,
		values: map[string]map[string]interp.Value{},
		props:  map[string]map[string]map[string]interp.Value{},
	}
	s.ip = interp.New(interp.Options{Host: s, Modules: stdlib.Modules(rt.Mailer, func(name string) *stack.Email { return s.v.stack.Email(name) })})
	if err := s.goStart(ctx); err != nil {
		return nil, err
	}
	if err := s.send(ctx, s.v.chain("", "", ""), nil, "openStack"); err != nil {
		return s, err
	}
	return s, s.send(ctx, s.locationChain(""), nil, "openCard")
}

// sync moves the session to the latest version of the stack, if there is
// one, finding its card or record again by ID. If that card or background
// is gone, it goes back to the start.
func (s *Session) sync(ctx context.Context) error {
	v := s.rt.cur.Load()
	if v == s.v {
		return nil
	}
	s.v = v
	switch {
	case s.card != nil:
		if c := v.stack.Card(s.card.ID); c != nil {
			s.card, s.bg = c, v.stack.Background(c.Background)
			return nil
		}
	case s.bg != nil:
		if b := v.stack.Background(s.bg.ID); b != nil && b.IsBound() {
			s.bg = b
			if s.record != nil {
				s.record.Origin, s.saved.Origin = b, b
			}
			return nil
		}
	}
	return s.goStart(ctx)
}

// originBackground finds the current version of the background a record
// came from.
func (s *Session) originBackground(r *interp.Record) (*stack.Background, error) {
	old, ok := r.Origin.(*stack.Background)
	if !ok {
		return nil, errors.New("only records of a bound background can be saved, deleted or visited")
	}
	bg := s.v.stack.Background(old.ID)
	if bg == nil || !bg.IsBound() {
		return nil, fmt.Errorf("background %q no longer exists", old.ID)
	}
	return bg, nil
}

// ErrNothingToShow is returned for a stack with no cards and no bound backgrounds.
var ErrNothingToShow = errors.New("this stack has no cards or bound backgrounds to show")

func (s *Session) goStart(ctx context.Context) error {
	st := s.v.stack
	if c := st.Card(st.Start); c != nil {
		s.showCard(c)
		return nil
	}
	if b := st.Background(st.Start); b != nil && b.IsBound() {
		return s.showFirstRecord(ctx, b)
	}
	if len(s.v.cards) > 0 {
		s.showCard(s.v.cards[0])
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
	s.card, s.bg, s.record, s.saved = c, s.v.stack.Background(c.Background), nil, nil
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
		return s.v.chain("", s.card.ID, partID)
	}
	return s.v.chain(s.bg.ID, "", partID)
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
	if err := s.sync(ctx); err != nil {
		return err
	}
	p, err := s.usablePart(partID)
	if err != nil {
		return err
	}
	return s.send(ctx, s.locationChain(partID), s.partObject(p), msg)
}

// usablePart finds a part a person could use: present, visible and
// enabled. Events arrive from outside (a browser, an agent), so a hidden or
// disabled part is refused here, not only drawn that way.
func (s *Session) usablePart(partID string) (*stack.Part, error) {
	p := s.part(partID)
	switch {
	case p == nil:
		return nil, fmt.Errorf("no part %q here", partID)
	case !s.visible(p):
		return nil, fmt.Errorf("the %s %q is hidden here", p.Kind, s.name(p))
	case !s.enabled(p):
		return nil, fmt.Errorf("the %s %q is disabled here", p.Kind, s.name(p))
	}
	return p, nil
}

// ClickRow sends "click" to a table part, with the row clicked (counting
// from 0) as its argument.
func (s *Session) ClickRow(ctx context.Context, partID string, row int) error {
	if err := s.sync(ctx); err != nil {
		return err
	}
	p, err := s.usablePart(partID)
	if err != nil {
		return err
	}
	if p.Kind != "table" {
		return fmt.Errorf("no table %q here", partID)
	}
	l, ok := s.partValue(p).(*interp.List)
	if !ok || row < 0 || row >= len(l.Elems) {
		return fmt.Errorf("table %q has no row %d", s.label(p), row+1)
	}
	return s.send(ctx, s.locationChain(partID), s.partObject(p), "click", l.Elems[row])
}

// Change sets a part's value from user input and sends it "change".
func (s *Session) Change(ctx context.Context, partID string, raw any) error {
	if err := s.sync(ctx); err != nil {
		return err
	}
	p, err := s.usablePart(partID)
	if err != nil {
		return err
	}
	if p.Kind != "field" {
		return fmt.Errorf("the %s %q is not a field, so it can't be typed into", p.Kind, s.name(p))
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
	if err := s.sync(ctx); err != nil {
		return err
	}
	return s.Go(ctx, dir, interp.Empty{})
}

// GoToCard moves to the card with the given ID, or to the first record of
// the bound background with that ID.
func (s *Session) GoToCard(ctx context.Context, id string) error {
	if err := s.sync(ctx); err != nil {
		return err
	}
	if c := s.v.stack.Card(id); c != nil {
		return s.Go(ctx, ast.GoTo, s.cardObject(c))
	}
	if b := s.v.stack.Background(id); b != nil && b.IsBound() {
		return s.Go(ctx, ast.GoTo, s.backgroundObject(b))
	}
	return fmt.Errorf("no card %q", id)
}

// GoToRecord moves to the record of a bound background with the given key,
// sending closeCard and openCard as any move does.
func (s *Session) GoToRecord(ctx context.Context, background string, key interp.Value) error {
	if err := s.sync(ctx); err != nil {
		return err
	}
	bg := s.v.stack.Background(background)
	if bg == nil || !bg.IsBound() {
		return fmt.Errorf("no background %q bound to a data source", background)
	}
	r, err := s.rt.Store.Get(ctx, bg, key)
	if err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("there is no %s with %s %s", bg.Name, bg.Key, interp.FormatText(key))
	}
	return s.Go(ctx, ast.GoTo, r)
}

// GoToRecordKey goes to a record by its key written as text, as in a link
// (#refund-request/4): the text is read as the key field's type.
func (s *Session) GoToRecordKey(ctx context.Context, background, key string) error {
	if err := s.sync(ctx); err != nil {
		return err
	}
	bg := s.v.stack.Background(background)
	if bg == nil || !bg.IsBound() {
		return fmt.Errorf("no background %q bound to a data source", background)
	}
	k, err := fromInput(key, bg.Field(bg.Key))
	if err != nil {
		return err
	}
	return s.GoToRecord(ctx, background, k)
}

// SetFields stages new values on the record being edited, as typing into
// its fields would, but without sending change messages. The values must
// already have their fields' types; save writes them.
func (s *Session) SetFields(ctx context.Context, values map[string]interp.Value) error {
	if err := s.sync(ctx); err != nil {
		return err
	}
	if s.record == nil {
		return errors.New("there is no record here")
	}
	names := make([]string, 0, len(values))
	for name := range values {
		if s.bg.Field(name) == nil {
			return fmt.Errorf("%s has no field %q", s.bg.ID, name)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		s.record.Set(name, values[name])
	}
	return nil
}

// Here says where the session is: a copy of the record being edited and
// whether it has unsaved changes, or the card shown.
func (s *Session) Here() (bg *stack.Background, card *stack.Card, record *interp.Record, dirty bool) {
	if s.record != nil {
		return s.bg, nil, s.record.Clone(), !interp.Equal(s.record, s.saved)
	}
	return s.bg, s.card, nil, false
}

// SaveRecord saves the record being edited.
func (s *Session) SaveRecord(ctx context.Context) error {
	if err := s.sync(ctx); err != nil {
		return err
	}
	if s.record == nil {
		return errors.New("there is no record to save")
	}
	return s.Save(ctx, s.record)
}

// RevertRecord discards unsaved changes to the record being edited.
func (s *Session) RevertRecord(ctx context.Context) error {
	if err := s.sync(ctx); err != nil {
		return err
	}
	if s.record != nil {
		s.record = s.saved.Clone()
	}
	return nil
}

// NewRecordHere starts a new, unsaved record on the current bound background.
func (s *Session) NewRecordHere(ctx context.Context) error {
	if err := s.sync(ctx); err != nil {
		return err
	}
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
	if err := s.sync(ctx); err != nil {
		return err
	}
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

// name is how errors refer to a part: its label, or its ID if it has none.
func (s *Session) name(p *stack.Part) string {
	if l := s.label(p); l != "" {
		return l
	}
	return p.ID
}

// tone is a button's or text part's tone: as a script set it, else its
// tone prop, else "default".
func (s *Session) tone(p *stack.Part) string {
	if v, ok := s.partProp(p, "tone"); ok {
		return string(v.(interp.Text))
	}
	if t, ok := p.Props["tone"].(string); ok && t != "" {
		return t
	}
	return "default"
}

func (s *Session) label(p *stack.Part) string {
	if v, ok := s.partProp(p, "label"); ok {
		return string(v.(interp.Text))
	}
	return p.Label
}
