// Package stack loads, validates and saves stacks: directories of YAML and
// Patter files describing cards, backgrounds and parts.
//
// The format is specified in docs/stack-format.md.
package stack

import "strings"

// Stack is a loaded stack directory.
type Stack struct {
	Dir string `yaml:"-"` // directory it was loaded from

	Name        string             `yaml:"name"`
	Description string             `yaml:"description,omitempty"`
	Start       string             `yaml:"start,omitempty"`
	Sources     map[string]*Source `yaml:"sources,omitempty"`
	MCP         *MCP               `yaml:"mcp,omitempty"` // nil: not exposed over MCP
	Theme       *Theme             `yaml:"theme,omitempty"`

	Script      *Script       `yaml:"-"` // stack.pat; nil if absent
	Backgrounds []*Background `yaml:"-"` // sorted by ID
	Cards       []*Card       `yaml:"-"` // sorted by ID
	Emails      []*Email      `yaml:"-"` // emails/<name>.yaml, sorted by name
	Assets      []string      `yaml:"-"` // files under assets/ ("assets/ship.svg"), sorted
	// AssetData holds the contents of assets added or replaced since the
	// stack was loaded, for Save to write. Other assets stay on disk as
	// they are.
	AssetData map[string][]byte `yaml:"-"`
}

// Source is a reference to a data source. Connection details live in the
// workspace, not the stack.
type Source struct {
	Kind string `yaml:"kind"` // postgres | rest
}

// Theme is how a stack looks: its accent colour and the colour theme people
// see until they choose their own.
type Theme struct {
	Accent string `yaml:"accent,omitempty"` // "#rrggbb"; "" for Elmsley's
	Mode   string `yaml:"mode,omitempty"`   // one of ThemeModes; "" for system
}

// ThemeModes are the values of theme.mode; the first is the default.
var ThemeModes = []string{"system", "light", "dark"}

// MCP says what of a stack external agents may use over MCP.
type MCP struct {
	Records string   `yaml:"records,omitempty"` // RecordsNone (default), RecordsRead or RecordsWrite
	Actions []string `yaml:"actions,omitempty"` // buttons agents may press: "part" or "owner/part"
}

// MCP record access.
const (
	RecordsNone  = "none"
	RecordsRead  = "read"
	RecordsWrite = "write"
)

// Action is a button agents may press over MCP.
type Action struct {
	Name       string      // as written in stack.yaml
	Background *Background // the part's owner: a background,
	Card       *Card       // or a card
	Part       *Part
}

// Owner is the ID of the card or background the button is on.
func (a Action) Owner() string {
	if a.Card != nil {
		return a.Card.ID
	}
	return a.Background.ID
}

// MCPActions resolves the stack's mcp actions, in the order written. An
// entry that names no button, or a bare ID used in more than one place, is
// left out; validation reports it.
func (s *Stack) MCPActions() []Action {
	if s.MCP == nil {
		return nil
	}
	var out []Action
	for _, name := range s.MCP.Actions {
		if found := s.FindActions(name); len(found) == 1 && found[0].Part.Kind == "button" {
			out = append(out, found[0])
		}
	}
	return out
}

// findButtons finds the parts an action entry names.
func (s *Stack) FindActions(name string) []Action {
	owner, id, qualified := strings.Cut(name, "/")
	if !qualified {
		owner, id = "", name
	}
	var found []Action
	for _, b := range s.Backgrounds {
		for _, p := range b.Parts {
			if p.ID == id && (owner == "" || owner == b.ID) {
				found = append(found, Action{Name: name, Background: b, Part: p})
			}
		}
	}
	for _, c := range s.Cards {
		for _, p := range c.Parts {
			if p.ID == id && (owner == "" || owner == c.ID) {
				found = append(found, Action{Name: name, Card: c, Part: p})
			}
		}
	}
	return found
}

// MCPRecords returns the stack's record access over MCP.
func (s *Stack) MCPRecords() string {
	if s.MCP == nil || s.MCP.Records == "" {
		return RecordsNone
	}
	return s.MCP.Records
}

// Source kinds. A sqlite source keeps its records in a local SQLite file
// (the stack's .elmsley/data.db unless the workspace names another), so it
// needs no server; postgres and rest reach live systems.
const (
	SQLite   = "sqlite"
	Postgres = "postgres"
	REST     = "rest"
)

// Script is a .pat file attached to a stack object.
type Script struct {
	Path   string // relative to the stack directory, e.g. "backgrounds/x/background.pat"
	Source []byte
}

// Background is shared layout plus an optional schema bound to a data source.
type Background struct {
	ID string `yaml:"-"` // directory name

	Name   string       `yaml:"name"`
	Source string       `yaml:"source,omitempty"`
	Table  string       `yaml:"table,omitempty"`
	Path   string       `yaml:"path,omitempty"`
	REST   *RESTOptions `yaml:"rest,omitempty"` // rest sources: how the API pages and filters
	Key    string       `yaml:"key,omitempty"`
	Fields []*Field     `yaml:"fields,omitempty"`
	Layout Layout       `yaml:"layout,omitempty"`
	Parts  []*Part      `yaml:"parts,omitempty"`

	Script *Script `yaml:"-"` // background.pat; nil if absent

	// Seed is sample data from seed/<id>.yaml, used by the in-memory store
	// when no real data source is connected. Bound backgrounds only.
	Seed []map[string]any `yaml:"-"`
}

// RESTOptions describe how a rest API returns a background's collection: where
// the records are in a reply, how it pages, and which fields it can filter
// by. The zero value is one request returning a JSON array.
type RESTOptions struct {
	Items         string   `yaml:"items,omitempty"`           // dotted path to the array in a reply; default the reply itself
	Paging        string   `yaml:"paging,omitempty"`          // none (default) | link | cursor | page
	Cursor        string   `yaml:"cursor,omitempty"`          // paging cursor: dotted path to the next cursor in a reply
	CursorParam   string   `yaml:"cursor_param,omitempty"`    // paging cursor: query parameter to send it in; default cursor
	PageParam     string   `yaml:"page_param,omitempty"`      // paging page: page number parameter, from 1; default page
	PageSize      int      `yaml:"page_size,omitempty"`       // paging page: records per page, if the API takes it
	PageSizeParam string   `yaml:"page_size_param,omitempty"` // paging page: parameter for page_size; default page_size
	MaxPages      int      `yaml:"max_pages,omitempty"`       // a query fetching more pages fails; default 100
	Filters       []string `yaml:"filters,omitempty,flow"`    // fields the API filters by equality, as ?field=value
}

// Paging styles of a rest API.
var PagingStyles = []string{"none", "link", "cursor", "page"}

// IsBound reports whether the background's cards are records of a data source.
func (b *Background) IsBound() bool { return b.Source != "" }

// Field returns the named field, or nil.
func (b *Background) Field(name string) *Field {
	for _, f := range b.Fields {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// Field is a background schema field.
type Field struct {
	Name      string   `yaml:"name"`
	Type      string   `yaml:"type"` // text | number | boolean | date
	Label     string   `yaml:"label,omitempty"`
	Enum      []string `yaml:"enum,omitempty,flow"`
	Required  bool     `yaml:"required,omitempty"`
	Multiline bool     `yaml:"multiline,omitempty"`
}

// Field types.
const (
	Text    = "text"
	Number  = "number"
	Boolean = "boolean"
	Date    = "date"
)

// Layout is a background's grid.
type Layout struct {
	Columns int `yaml:"columns,omitempty"` // default DefaultColumns
}

// DefaultColumns is the grid width when Layout.Columns is unset.
const DefaultColumns = 12

// ColumnCount returns the grid width, applying the default.
func (l Layout) ColumnCount() int {
	if l.Columns == 0 {
		return DefaultColumns
	}
	return l.Columns
}

// Part is a button, field, table or other element on a card or background.
type Part struct {
	ID      string         `yaml:"id"`
	Kind    string         `yaml:"kind"`
	Label   string         `yaml:"label,omitempty"`
	Bind    string         `yaml:"bind,omitempty"`
	Row     int            `yaml:"row"`
	Col     int            `yaml:"col,omitempty"`    // default 1
	Span    int            `yaml:"span,omitempty"`   // default 1
	Height  int            `yaml:"height,omitempty"` // default 1
	Visible *bool          `yaml:"visible,omitempty"`
	Enabled *bool          `yaml:"enabled,omitempty"`
	Props   map[string]any `yaml:"props,omitempty"`

	Script *Script `yaml:"-"` // parts/<id>.pat; nil if absent
}

// PartKinds are the valid values of Part.Kind (grammar §5.5, minus the
// object kinds card, background and stack).
var PartKinds = []string{"field", "button", "table", "chart", "image", "text", "embed", "audio", "video"}

// ButtonTones and TextTones are the values of the tone prop; the first of
// each is the default. MaxSeries is how many fields a chart's y may list.
var (
	ButtonTones = []string{"default", "primary", "danger"}
	TextTones   = []string{"default", "info", "success", "warning", "danger"}
)

const MaxSeries = 8

// TextStyles and TextAligns are the values of a text part's style and
// align props; the first of each is the default.
var (
	TextStyles = []string{"body", "heading", "note"}
	TextAligns = []string{"left", "center", "right"}
)

// Card is a standalone card, optionally using an unbound background.
type Card struct {
	ID string `yaml:"-"` // directory name

	Name       string         `yaml:"name"`
	Background string         `yaml:"background,omitempty"`
	Parts      []*Part        `yaml:"parts,omitempty"`
	Values     map[string]any `yaml:"values,omitempty"`

	Script *Script `yaml:"-"` // card.pat; nil if absent
}

// Background returns the background with the given ID, or nil.
func (s *Stack) Background(id string) *Background {
	for _, b := range s.Backgrounds {
		if b.ID == id {
			return b
		}
	}
	return nil
}

// Card returns the card with the given ID, or nil.
func (s *Stack) Card(id string) *Card {
	for _, c := range s.Cards {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// Chain returns the scripts on the message path of an object, innermost
// first: part → card → background → stack. Give the IDs that apply: a part
// script on a card needs cardID and partID; a background part needs bgID and
// partID; a card needs cardID (its background is found from the card). Objects
// without scripts are skipped.
func (s *Stack) Chain(bgID, cardID, partID string) []*Script {
	var chain []*Script
	add := func(sc *Script) {
		if sc != nil {
			chain = append(chain, sc)
		}
	}
	card := s.Card(cardID)
	if card != nil && bgID == "" {
		bgID = card.Background
	}
	bg := s.Background(bgID)
	if partID != "" {
		if p := findPart(card, partID); p != nil {
			add(p.Script)
		} else if bg != nil {
			if p := findPartIn(bg.Parts, partID); p != nil {
				add(p.Script)
			}
		}
	}
	if card != nil {
		add(card.Script)
	}
	if bg != nil {
		add(bg.Script)
	}
	add(s.Script)
	return chain
}

func findPart(c *Card, id string) *Part {
	if c == nil {
		return nil
	}
	return findPartIn(c.Parts, id)
}

func findPartIn(parts []*Part, id string) *Part {
	for _, p := range parts {
		if p.ID == id {
			return p
		}
	}
	return nil
}
