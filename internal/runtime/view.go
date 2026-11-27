package runtime

import (
	"context"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// View is everything the user interface needs to draw the current card.
// It is sent to the browser as JSON.
type View struct {
	Stack      string     `json:"stack"`
	Title      string     `json:"title"`
	Kind       string     `json:"kind"` // "card" or "record"
	Background string     `json:"background,omitempty"`
	Position   int        `json:"position"` // 1-based; 0 for a new, unsaved record
	Count      int        `json:"count"`
	Columns    int        `json:"columns"`
	Dirty      bool       `json:"dirty"`          // the record has unsaved changes
	New        bool       `json:"new,omitempty"`  // the record has never been saved
	None       bool       `json:"none,omitempty"` // a bound background with no records
	Parts      []PartView `json:"parts"`
	Nav        []NavItem  `json:"nav"` // places the user can go to directly
}

// NavItem is a card, or a bound background (whose records are cards).
type NavItem struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // "card" or "records"
	Current bool   `json:"current,omitempty"`
}

// PartView is one part, ready to draw.
type PartView struct {
	ID      string     `json:"id"`
	Kind    string     `json:"kind"`
	Label   string     `json:"label"`
	Row     int        `json:"row"`
	Col     int        `json:"col"`
	Span    int        `json:"span"`
	Height  int        `json:"height"`
	Visible bool       `json:"visible"`
	Enabled bool       `json:"enabled"`
	Value   any        `json:"value"`
	Field   *FieldView `json:"field,omitempty"`   // field parts bound to a background field
	Columns []string   `json:"columns,omitempty"` // table parts
}

// FieldView describes the field a field part shows.
type FieldView struct {
	Type      string   `json:"type"`
	Enum      []string `json:"enum,omitempty"`
	Multiline bool     `json:"multiline,omitempty"`
	Required  bool     `json:"required,omitempty"`
}

// View describes the current card for drawing.
func (s *Session) View(ctx context.Context) (*View, error) {
	if err := s.sync(ctx); err != nil {
		return nil, err
	}
	v := &View{Stack: s.v.stack.Name, Columns: stack.DefaultColumns}
	if s.bg != nil {
		v.Background = s.bg.ID
		v.Columns = s.bg.Layout.ColumnCount()
	}
	if s.card != nil {
		v.Kind, v.Title = "card", s.card.Name
		v.Count = len(s.v.cards)
		for i, c := range s.v.cards {
			if c == s.card {
				v.Position = i + 1
			}
		}
	} else {
		v.Kind, v.Title = "record", s.bg.Name
		rows, err := s.rt.Store.List(ctx, s.bg, nil)
		if err != nil {
			return nil, err
		}
		v.Count = len(rows.Elems)
		v.Position = s.recordIndex(rows) + 1
		v.None = s.record == nil
		v.New = s.record != nil && v.Position == 0
		v.Dirty = s.record != nil && !interp.Equal(s.record, s.saved)
	}

	for _, c := range s.v.cards {
		v.Nav = append(v.Nav, NavItem{ID: c.ID, Name: c.Name, Kind: "card", Current: c == s.card})
	}
	for _, b := range s.v.stack.Backgrounds {
		if b.IsBound() {
			v.Nav = append(v.Nav, NavItem{ID: b.ID, Name: b.Name, Kind: "records", Current: s.card == nil && s.bg == b})
		}
	}

	for _, p := range s.scopeParts() {
		pv := PartView{
			ID:      p.ID,
			Kind:    p.Kind,
			Label:   s.label(p),
			Row:     p.Row,
			Col:     orOne(p.Col),
			Span:    orOne(p.Span),
			Height:  orOne(p.Height),
			Visible: s.visible(p),
			Enabled: s.enabled(p) && !(v.None && s.boundField(p) != nil),
			Value:   interp.JSONValue(s.partValue(p)),
		}
		if f := s.boundField(p); f != nil {
			pv.Field = &FieldView{Type: f.Type, Enum: f.Enum, Multiline: f.Multiline, Required: f.Required}
			if d, ok := s.partValue(p).(interp.Date); ok && d.DateOnly {
				pv.Value = interp.FormatText(d)
			}
		}
		if p.Kind == "table" {
			pv.Columns = tableColumns(p, s.partValue(p))
		}
		v.Parts = append(v.Parts, pv)
	}
	return v, nil
}

// tableColumns returns the columns a table shows: its `columns` prop, or
// else the fields of its first row.
func tableColumns(p *stack.Part, value interp.Value) []string {
	if cols, ok := p.Props["columns"].([]any); ok {
		var out []string
		for _, c := range cols {
			if s, ok := c.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	if l, ok := value.(*interp.List); ok && len(l.Elems) > 0 {
		if r, ok := l.Elems[0].(*interp.Record); ok {
			return r.Keys()
		}
	}
	return nil
}

func orOne(n int) int {
	if n == 0 {
		return 1
	}
	return n
}
