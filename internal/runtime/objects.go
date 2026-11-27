package runtime

import (
	"context"
	"fmt"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// partObject is a part as scripts see it.
type partObject struct {
	s *Session
	p *stack.Part
}

func (s *Session) partObject(p *stack.Part) *partObject { return &partObject{s: s, p: p} }

func (o *partObject) TypeName() string { return o.p.Kind }
func (o *partObject) Kind() string     { return o.p.Kind }
func (o *partObject) ID() string       { return o.p.ID }

func (o *partObject) GetValue(context.Context) (interp.Value, error) {
	return o.s.partValue(o.p), nil
}

func (o *partObject) SetValue(_ context.Context, v interp.Value) error {
	if f := o.s.boundField(o.p); f != nil && !fieldAccepts(f, v) {
		return fmt.Errorf("%s shows %s, which is %s; got %s", o.p.Kind, f.Name, f.Type, v.TypeName())
	}
	o.s.setPartValue(o.p, v)
	return nil
}

// fieldAccepts reports whether a field may hold v. Empty is always allowed.
func fieldAccepts(f *stack.Field, v interp.Value) bool {
	switch v.(type) {
	case interp.Empty:
		return true
	case interp.Text:
		return f.Type == stack.Text
	case interp.Number:
		return f.Type == stack.Number
	case interp.Bool:
		return f.Type == stack.Boolean
	case interp.Date:
		return f.Type == stack.Date
	}
	return false
}

// Part properties: visible, enabled and label can be changed; id and kind
// are read-only; value is the part's value.
func (o *partObject) Get(ctx context.Context, prop string) (interp.Value, error) {
	switch prop {
	case "visible":
		return interp.Bool(o.s.visible(o.p)), nil
	case "enabled":
		return interp.Bool(o.s.enabled(o.p)), nil
	case "label":
		return interp.Text(o.s.label(o.p)), nil
	case "value":
		return o.GetValue(ctx)
	case "id":
		return interp.Text(o.p.ID), nil
	case "kind":
		return interp.Text(o.p.Kind), nil
	}
	return nil, fmt.Errorf("a %s has no property %q", o.p.Kind, prop)
}

func (o *partObject) Set(ctx context.Context, prop string, v interp.Value) error {
	switch prop {
	case "visible", "enabled":
		if _, ok := v.(interp.Bool); !ok {
			return fmt.Errorf("%s must be true or false, got %s", prop, v.TypeName())
		}
		o.s.setPartProp(o.p, prop, v)
		return nil
	case "label":
		o.s.setPartProp(o.p, prop, interp.Text(interp.FormatText(v)))
		return nil
	case "value":
		return o.SetValue(ctx, v)
	case "id", "kind":
		return fmt.Errorf("%s cannot be changed", prop)
	}
	return fmt.Errorf("a %s has no property %q", o.p.Kind, prop)
}

// object is a card, background or stack as scripts see it. A card object
// with no card is the card of the current record.
type object struct {
	s    *Session
	kind string
	id   string
	name string
	card *stack.Card
	bg   *stack.Background
}

func (s *Session) cardObject(c *stack.Card) *object {
	return &object{s: s, kind: "card", id: c.ID, name: c.Name, card: c}
}

func (s *Session) recordCardObject() *object {
	id := s.bg.ID
	if s.record != nil {
		id += ":" + interp.FormatText(s.record.Get(s.bg.Key))
	}
	return &object{s: s, kind: "card", id: id, name: s.bg.Name, bg: s.bg}
}

func (s *Session) backgroundObject(b *stack.Background) *object {
	return &object{s: s, kind: "background", id: b.ID, name: b.Name, bg: b}
}

func (s *Session) stackObject() *object {
	return &object{s: s, kind: "stack", id: "stack", name: s.rt.Stack.Name}
}

func (o *object) TypeName() string { return o.kind }
func (o *object) Kind() string     { return o.kind }
func (o *object) ID() string       { return o.id }

func (o *object) GetValue(context.Context) (interp.Value, error) { return interp.Empty{}, nil }

func (o *object) SetValue(context.Context, interp.Value) error {
	return fmt.Errorf("a %s has no value to set", o.kind)
}

func (o *object) Get(_ context.Context, prop string) (interp.Value, error) {
	switch prop {
	case "name":
		return interp.Text(o.name), nil
	case "id":
		return interp.Text(o.id), nil
	}
	return nil, fmt.Errorf("a %s has no property %q", o.kind, prop)
}

func (o *object) Set(context.Context, string, interp.Value) error {
	return fmt.Errorf("a %s's properties cannot be changed", o.kind)
}
