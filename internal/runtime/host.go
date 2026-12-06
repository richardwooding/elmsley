package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Session implements interp.Host.
var _ interp.Host = (*Session)(nil)

func (s *Session) Notify(ctx context.Context, msg string) error { return s.client.Notify(ctx, msg) }

func (s *Session) Ask(ctx context.Context, prompt string) (string, bool, error) {
	return s.client.Ask(ctx, prompt)
}

func (s *Session) Confirm(ctx context.Context, prompt string) (bool, error) {
	return s.client.Confirm(ctx, prompt)
}

func (s *Session) BuiltIn(_ context.Context, name ast.BuiltInName) (interp.Value, error) {
	switch name {
	case ast.CurrentRecord:
		if n := len(s.saving); n > 0 {
			return s.saving[n-1], nil // in beforeSave or afterSave: the record being saved
		}
		if s.record == nil {
			return interp.Empty{}, nil
		}
		return s.record, nil
	case ast.CurrentCard:
		if s.card != nil {
			return s.cardObject(s.card), nil
		}
		return s.recordCardObject(), nil
	case ast.CurrentBackground:
		if s.bg == nil {
			return interp.Empty{}, nil
		}
		return s.backgroundObject(s.bg), nil
	case ast.CurrentStack:
		return s.stackObject(), nil
	case ast.User:
		if s.user == nil {
			return interp.NewRecord(), nil
		}
		return s.user, nil
	}
	return nil, interp.ErrUnsupported
}

func (s *Session) Part(_ context.Context, kind, name string) (interp.Object, error) {
	st := s.v.stack
	switch kind {
	case "card":
		for _, c := range st.Cards {
			if c.ID == name || c.Name == name {
				return s.cardObject(c), nil
			}
		}
		return nil, fmt.Errorf("no card %q", name)
	case "background":
		for _, b := range st.Backgrounds {
			if b.ID == name || b.Name == name {
				return s.backgroundObject(b), nil
			}
		}
		return nil, fmt.Errorf("no background %q", name)
	case "stack":
		return s.stackObject(), nil
	}
	for _, p := range s.scopeParts() {
		if p.Kind == kind && (p.Label == name || p.ID == name) {
			return s.partObject(p), nil
		}
	}
	return nil, fmt.Errorf("no %s %q on this card", kind, name)
}

func (s *Session) Chain(_ context.Context, target interp.Object) ([]*interp.Script, error) {
	switch t := target.(type) {
	case nil:
		return s.locationChain(""), nil
	case *partObject:
		return s.locationChain(t.p.ID), nil
	case *object:
		switch t.kind {
		case "card":
			if t.card != nil {
				return s.v.chain("", t.card.ID, ""), nil
			}
			return s.locationChain(""), nil // the current record's card
		case "background":
			return s.v.chain(t.bg.ID, "", ""), nil
		case "stack":
			return s.v.chain("", "", ""), nil
		}
	}
	return nil, fmt.Errorf("cannot send to %s", target.TypeName())
}

// Go moves to another card or record, sending closeCard before and openCard
// after. Unsaved changes to the record being left are discarded.
func (s *Session) Go(ctx context.Context, dir ast.GoDir, dest interp.Value) error {
	if err := s.send(ctx, s.locationChain(""), nil, "closeCard"); err != nil {
		return err
	}
	var err error
	if dir == ast.GoTo {
		err = s.goTo(ctx, dest)
	} else {
		err = s.goRelative(ctx, dir)
	}
	if err != nil {
		return err
	}
	return s.send(ctx, s.locationChain(""), nil, "openCard")
}

func (s *Session) goTo(ctx context.Context, dest interp.Value) error {
	switch d := dest.(type) {
	case *object:
		switch {
		case d.card != nil:
			s.showCard(d.card)
			return nil
		case d.bg != nil && d.bg.IsBound():
			return s.showFirstRecord(ctx, d.bg)
		}
	case *interp.Record:
		bg, err := s.originBackground(d)
		if err != nil {
			return err
		}
		fresh, err := s.rt.Store.Get(ctx, bg, d.Get(bg.Key))
		if err != nil {
			return err
		}
		if fresh == nil {
			return errors.New("that record has not been saved")
		}
		s.showRecord(bg, fresh)
		return nil
	}
	return fmt.Errorf("cannot go to %s", dest.TypeName())
}

// goRelative moves through the records of the current bound background, or
// through the stack's cards, wrapping around at the ends.
func (s *Session) goRelative(ctx context.Context, dir ast.GoDir) error {
	step := func(i, n int) int {
		switch dir {
		case ast.GoFirst:
			return 0
		case ast.GoLast:
			return n - 1
		case ast.GoNext:
			return (i + 1) % n
		}
		return (i - 1 + n) % n
	}
	if s.card == nil {
		rows, err := s.rt.Store.List(ctx, s.bg, nil)
		if err != nil {
			return err
		}
		n := len(rows.Elems)
		if n == 0 {
			s.showRecord(s.bg, nil)
			return nil
		}
		i := s.recordIndex(rows)
		s.showRecord(s.bg, rows.Elems[step(i, n)].(*interp.Record))
		return nil
	}
	cards := s.v.cards
	i := 0
	for j, c := range cards {
		if c == s.card {
			i = j
		}
	}
	s.showCard(cards[step(i, len(cards))])
	return nil
}

// recordIndex finds the current record in rows by key; -1 if absent (a new,
// unsaved record), so that "next" goes to the first record.
func (s *Session) recordIndex(rows *interp.List) int {
	if s.record == nil {
		return -1
	}
	key := s.record.Get(s.bg.Key)
	for i, e := range rows.Elems {
		if interp.Equal(e.(*interp.Record).Get(s.bg.Key), key) {
			return i
		}
	}
	return -1
}

func (s *Session) NewRecord(_ context.Context, background string) (*interp.Record, error) {
	bg := s.v.stack.Background(background)
	if bg == nil || !bg.IsBound() {
		return nil, fmt.Errorf("no background %q bound to a data source", background)
	}
	return newRecord(bg), nil
}

// Save sends beforeSave to the record's background (a handler can throw to
// stop the save, or change the record first), stores the record, then sends
// afterSave. While those handlers run, `the current record` is r, whatever
// is on screen.
func (s *Session) Save(ctx context.Context, r *interp.Record) error {
	bg, err := s.originBackground(r)
	if err != nil {
		return err
	}
	s.saving = append(s.saving, r)
	defer func() { s.saving = s.saving[:len(s.saving)-1] }()
	chain := s.v.chain(bg.ID, "", "")
	if err := s.send(ctx, chain, nil, "beforeSave"); err != nil {
		return err
	}
	stored, err := s.rt.Store.Put(ctx, bg, r)
	if err != nil {
		return err
	}
	r.Set(bg.Key, stored.Get(bg.Key)) // a new record gets its key
	if r == s.record {
		s.saved = r.Clone()
	}
	return s.send(ctx, chain, nil, "afterSave")
}

// Delete removes a record. If it is the one being edited, the session moves
// to the next record.
func (s *Session) Delete(ctx context.Context, r *interp.Record) error {
	bg, err := s.originBackground(r)
	if err != nil {
		return err
	}
	if r != s.record {
		return s.rt.Store.Delete(ctx, bg, r.Get(bg.Key))
	}
	rows, err := s.rt.Store.List(ctx, bg, nil)
	if err != nil {
		return err
	}
	i := s.recordIndex(rows)
	if err := s.rt.Store.Delete(ctx, bg, r.Get(bg.Key)); err != nil {
		return err
	}
	if i >= 0 {
		rows.Elems = append(rows.Elems[:i:i], rows.Elems[i+1:]...)
	}
	switch {
	case len(rows.Elems) == 0:
		s.showRecord(bg, nil)
	case i < 0:
		s.showRecord(bg, rows.Elems[0].(*interp.Record))
	default:
		s.showRecord(bg, rows.Elems[min(i, len(rows.Elems)-1)].(*interp.Record))
	}
	return s.send(ctx, s.locationChain(""), nil, "openCard")
}

// SQL runs `sql "…"`. Without `from`, it uses the stack's only postgres or
// sqlite source.
func (s *Session) SQL(ctx context.Context, query string, args []interp.Value, source string) (*interp.List, error) {
	if s.rt.Sources == nil {
		return nil, errors.New("sql needs a data source; run with --data live or seed")
	}
	if source == "" {
		var dbs []string
		for name, src := range s.v.stack.Sources {
			if src.Kind == stack.Postgres || src.Kind == stack.SQLite {
				dbs = append(dbs, name)
			}
		}
		if len(dbs) != 1 {
			return nil, errors.New("this stack has more than one database source (or none); say which with `from`")
		}
		source = dbs[0]
	}
	return s.rt.Sources.SQL(ctx, source, query, args)
}

// Request runs `request … from "source"`.
func (s *Session) Request(ctx context.Context, method, path, source string, data interp.Value) (interp.Value, error) {
	if s.rt.Sources == nil {
		return nil, errors.New("request needs live data sources; run with --data live")
	}
	return s.rt.Sources.Request(ctx, source, method, path, data)
}

// AskAI runs `ask ai`. The interpreter checks the answer against `as`.
func (s *Session) AskAI(ctx context.Context, prompt string, data interp.Value, as ast.Type) (interp.Value, error) {
	if s.rt.AI == nil {
		return nil, errors.New("ask ai needs an AI model; it is turned off on this server")
	}
	return s.rt.AI.Ask(ctx, prompt, data, as)
}

func (s *Session) Query(ctx context.Context, q *interp.Query) (*interp.List, error) {
	bg := s.v.stack.Background(q.Background)
	if bg == nil || !bg.IsBound() {
		return nil, fmt.Errorf("no background %q bound to a data source", q.Background)
	}
	return s.rt.Store.List(ctx, bg, q)
}
