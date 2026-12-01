package runtime

import (
	"context"
	"maps"
	"slices"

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
	Card       string     `json:"card,omitempty"` // the card's ID; empty on a record
	Position   int        `json:"position"`       // 1-based; 0 for a new, unsaved record
	Key        string     `json:"key,omitempty"`  // the record's key, as text; empty on a card or new record
	Count      int        `json:"count"`
	Columns    int        `json:"columns"`
	Dirty      bool       `json:"dirty"`          // the record has unsaved changes
	New        bool       `json:"new,omitempty"`  // the record has never been saved
	None       bool       `json:"none,omitempty"` // a bound background with no records
	Parts      []PartView `json:"parts"`
	Nav        []NavItem  `json:"nav"` // places the user can go to directly
	// Fields of the current background, which field parts can bind to.
	Fields []FieldInfo `json:"fields"`
	// For editing: the current background's settings and the stack's sources.
	BackgroundInfo *BackgroundInfo `json:"backgroundInfo,omitempty"`
	Sources        []SourceInfo    `json:"sources"`
	// What the stack offers agents over MCP (stack.yaml's mcp section).
	MCP MCPInfo `json:"mcp"`
	// Theme is the stack's accent colour and default colour theme.
	Theme ThemeInfo `json:"theme"`
	// Emails are the stack's email templates, for the editor.
	Emails []EmailInfo `json:"emails"`
	// Assets are the stack's pictures ("assets/ship.svg"), for the editor.
	Assets []string `json:"assets"`
}

// EmailInfo is an email template.
type EmailInfo struct {
	Name       string `json:"name"`
	Background string `json:"background,omitempty"`
	Subject    string `json:"subject"`
	Body       string `json:"body"`
}

// ThemeInfo is how a stack looks.
type ThemeInfo struct {
	Accent string `json:"accent,omitempty"` // "#rrggbb"; "" for Elmsley's
	Mode   string `json:"mode"`             // system, light or dark
}

// MCPInfo is what a stack offers agents: record access and the buttons
// they may press.
type MCPInfo struct {
	Records string   `json:"records"` // none, read or write
	Actions []string `json:"actions"` // as written in stack.yaml
}

// FieldInfo describes a background field.
type FieldInfo struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Label     string   `json:"label,omitempty"`
	Enum      []string `json:"enum,omitempty"`
	Required  bool     `json:"required,omitempty"`
	Multiline bool     `json:"multiline,omitempty"`
}

// BackgroundInfo is a background's name and binding.
type BackgroundInfo struct {
	Name   string `json:"name"`
	Source string `json:"source,omitempty"`
	Table  string `json:"table,omitempty"`
	Path   string `json:"path,omitempty"`
	Key    string `json:"key,omitempty"`
}

// SourceInfo is one of the stack's data sources.
type SourceInfo struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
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
	Columns []string   `json:"columns,omitempty"` // table and chart parts
	// For editing: whether the part belongs to the card or the background,
	// what it is bound to, and whether it has a script.
	Owner     string `json:"owner"`
	Bind      string `json:"bind,omitempty"`
	HasScript bool   `json:"hasScript"`
	// Props are the part's kind-specific settings, e.g. a chart's type, x and y.
	Props map[string]any `json:"props,omitempty"`
	// RowClicks is set for a table whose own script handles click: its rows
	// can be clicked.
	RowClicks bool `json:"rowClicks,omitempty"`
	// Agents is set for a button agents may press over MCP.
	Agents bool `json:"agents,omitempty"`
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
	v.Fields = []FieldInfo{}
	if s.bg != nil {
		for _, f := range s.bg.Fields {
			v.Fields = append(v.Fields, FieldInfo{Name: f.Name, Type: f.Type, Label: f.Label, Enum: f.Enum, Required: f.Required, Multiline: f.Multiline})
		}
		v.BackgroundInfo = &BackgroundInfo{Name: s.bg.Name, Source: s.bg.Source, Table: s.bg.Table, Path: s.bg.Path, Key: s.bg.Key}
	}
	v.Theme = ThemeInfo{Mode: "system"}
	if t := s.v.stack.Theme; t != nil {
		v.Theme.Accent = t.Accent
		if t.Mode != "" {
			v.Theme.Mode = t.Mode
		}
	}
	v.MCP = MCPInfo{Records: s.v.stack.MCPRecords(), Actions: []string{}}
	agents := map[*stack.Part]bool{}
	if m := s.v.stack.MCP; m != nil {
		v.MCP.Actions = append(v.MCP.Actions, m.Actions...)
		for _, a := range s.v.stack.MCPActions() {
			agents[a.Part] = true
		}
	}
	v.Assets = append([]string{}, s.v.stack.Assets...)
	v.Emails = []EmailInfo{}
	for _, e := range s.v.stack.Emails {
		v.Emails = append(v.Emails, EmailInfo{Name: e.Name, Background: e.Background, Subject: e.Subject, Body: e.Body})
	}
	v.Sources = []SourceInfo{}
	for _, name := range slices.Sorted(maps.Keys(s.v.stack.Sources)) {
		v.Sources = append(v.Sources, SourceInfo{Name: name, Kind: s.v.stack.Sources[name].Kind})
	}
	if s.card != nil {
		v.Kind, v.Title, v.Card = "card", s.card.Name, s.card.ID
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
		if s.record != nil && !v.New {
			v.Key = interp.FormatText(s.saved.Get(s.bg.Key))
		}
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
			ID:        p.ID,
			Kind:      p.Kind,
			Label:     s.label(p),
			Row:       p.Row,
			Col:       orOne(p.Col),
			Span:      orOne(p.Span),
			Height:    orOne(p.Height),
			Visible:   s.visible(p),
			Enabled:   s.enabled(p) && !(v.None && s.boundField(p) != nil),
			Value:     interp.JSONValue(s.partValue(p)),
			Owner:     s.partOwner(p),
			Bind:      p.Bind,
			HasScript: p.Script != nil,
			Props:     p.Props,
			Agents:    agents[p],
		}
		if _, set := s.partProp(p, "tone"); set {
			// A script changed the tone: send it in place of the prop.
			pv.Props = maps.Clone(p.Props)
			if pv.Props == nil {
				pv.Props = map[string]any{}
			}
			pv.Props["tone"] = s.tone(p)
		}
		if f := s.boundField(p); f != nil {
			pv.Field = &FieldView{Type: f.Type, Enum: f.Enum, Multiline: f.Multiline, Required: f.Required}
			if d, ok := s.partValue(p).(interp.Date); ok && d.DateOnly {
				pv.Value = interp.FormatText(d)
			}
		}
		if p.Kind == "table" && p.Script != nil && pv.Enabled {
			pv.RowClicks = s.v.scripts[p.Script].HasHandler("click")
		}
		if p.Kind == "table" || p.Kind == "chart" {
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

// partOwner says whether a part in view belongs to the card or the background.
func (s *Session) partOwner(p *stack.Part) string {
	if s.card != nil {
		for _, cp := range s.card.Parts {
			if cp == p {
				return "card"
			}
		}
	}
	return "background"
}

// ForBrowsing leaves out what only the editor needs: the contents of parts
// the user can't see (keeping only where they are) and the email templates.
// Hidden parts often hold state a person shouldn't read, such as a game's
// answer; the editor shows hidden parts and needs everything.
func (v *View) ForBrowsing() {
	v.Emails, v.Assets = nil, nil
	for i, p := range v.Parts {
		if !p.Visible {
			v.Parts[i] = PartView{
				ID: p.ID, Kind: p.Kind, Row: p.Row, Col: p.Col, Span: p.Span, Height: p.Height,
				Enabled: p.Enabled, Field: p.Field, Owner: p.Owner, Agents: p.Agents,
			}
		}
	}
}
