// Package stack loads, validates and saves stacks: directories of YAML and
// Patter files describing cards, backgrounds and parts.
//
// The format is specified in docs/stack-format.md.
package stack

// Stack is a loaded stack directory.
type Stack struct {
	Dir string `yaml:"-"` // directory it was loaded from

	Name        string             `yaml:"name"`
	Description string             `yaml:"description,omitempty"`
	Start       string             `yaml:"start,omitempty"`
	Sources     map[string]*Source `yaml:"sources,omitempty"`

	Script      *Script       `yaml:"-"` // stack.pat; nil if absent
	Backgrounds []*Background `yaml:"-"` // sorted by ID
	Cards       []*Card       `yaml:"-"` // sorted by ID
}

// Source is a reference to a data source. Connection details live in the
// workspace, not the stack.
type Source struct {
	Kind string `yaml:"kind"` // postgres | rest
}

// Source kinds.
const (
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

	Name   string   `yaml:"name"`
	Source string   `yaml:"source,omitempty"`
	Table  string   `yaml:"table,omitempty"`
	Path   string   `yaml:"path,omitempty"`
	Key    string   `yaml:"key,omitempty"`
	Fields []*Field `yaml:"fields,omitempty"`
	Layout Layout   `yaml:"layout,omitempty"`
	Parts  []*Part  `yaml:"parts,omitempty"`

	Script *Script `yaml:"-"` // background.pat; nil if absent
}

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
var PartKinds = []string{"field", "button", "table", "chart", "image", "text", "embed"}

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
