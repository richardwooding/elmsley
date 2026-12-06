package ai

import (
	"sort"

	"github.com/richardwooding/elmsley/internal/stack"
)

// StackSummary is a compact description of a stack for the model.
type StackSummary struct {
	Name           string              `json:"name"`
	Start          string              `json:"start,omitempty"`
	Sources        map[string]string   `json:"sources,omitempty"`
	HasStackScript bool                `json:"hasStackScript"`
	Backgrounds    []BackgroundSummary `json:"backgrounds"`
	Cards          []CardSummary       `json:"cards"`
	MCP            *MCPSummary         `json:"mcp,omitempty"` // what AI agents may do over MCP; absent: nothing
	Emails         []EmailSummary      `json:"emails,omitempty"`
	Assets         []string            `json:"assets,omitempty"` // the stack's pictures, for image src
	Theme          *stack.Theme        `json:"theme,omitempty"`
}

// EmailSummary is an email template.
type EmailSummary struct {
	Name       string `json:"name"`
	Background string `json:"background,omitempty"`
	Subject    string `json:"subject"`
	Body       string `json:"body"`
}

// MCPSummary is a stack's mcp section.
type MCPSummary struct {
	Records string   `json:"records"` // none, read or write
	Actions []string `json:"actions,omitempty"`
}

// BackgroundSummary describes one background.
type BackgroundSummary struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Source    string         `json:"source,omitempty"`
	Table     string         `json:"table,omitempty"`
	Path      string         `json:"path,omitempty"`
	Key       string         `json:"key,omitempty"`
	Fields    []FieldSummary `json:"fields"`
	Parts     []PartSummary  `json:"parts"`
	HasScript bool           `json:"hasScript"`
	Columns   int            `json:"columns"`
	// SampleRecords counts its seed records (setSeed replaces them).
	SampleRecords int `json:"sampleRecords,omitempty"`
}

// FieldSummary describes one field.
type FieldSummary struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Label     string   `json:"label,omitempty"`
	Enum      []string `json:"enum,omitempty"`
	Required  bool     `json:"required,omitempty"`
	Multiline bool     `json:"multiline,omitempty"`
}

// CardSummary describes one card.
type CardSummary struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Background string        `json:"background,omitempty"`
	Parts      []PartSummary `json:"parts"`
	HasScript  bool          `json:"hasScript"`
}

// PartSummary describes one part.
type PartSummary struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	Label     string         `json:"label,omitempty"`
	Bind      string         `json:"bind,omitempty"`
	Row       int            `json:"row"`
	Col       int            `json:"col"`
	Span      int            `json:"span"`
	Height    int            `json:"height"`
	Hidden    bool           `json:"hidden,omitempty"`
	HasScript bool           `json:"hasScript"`
	Props     map[string]any `json:"props,omitempty"`
}

// Describe summarises a stack for the model.
func Describe(s *stack.Stack) StackSummary {
	out := StackSummary{Name: s.Name, Start: s.Start, HasStackScript: s.Script != nil, Backgrounds: []BackgroundSummary{}, Cards: []CardSummary{}}
	if len(s.Sources) > 0 {
		out.Sources = map[string]string{}
		names := make([]string, 0, len(s.Sources))
		for n := range s.Sources {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			out.Sources[n] = s.Sources[n].Kind
		}
	}
	for _, b := range s.Backgrounds {
		bs := BackgroundSummary{ID: b.ID, Name: b.Name, Source: b.Source, Table: b.Table, Path: b.Path, Key: b.Key, Fields: []FieldSummary{}, Parts: parts(b.Parts), HasScript: b.Script != nil, Columns: b.Layout.ColumnCount(), SampleRecords: len(b.Seed)}
		for _, f := range b.Fields {
			bs.Fields = append(bs.Fields, FieldSummary{Name: f.Name, Type: f.Type, Label: f.Label, Enum: f.Enum, Required: f.Required, Multiline: f.Multiline})
		}
		out.Backgrounds = append(out.Backgrounds, bs)
	}
	out.Assets = s.Assets
	out.Theme = s.Theme
	for _, e := range s.Emails {
		out.Emails = append(out.Emails, EmailSummary{Name: e.Name, Background: e.Background, Subject: e.Subject, Body: e.Body})
	}
	if s.MCP != nil {
		out.MCP = &MCPSummary{Records: s.MCPRecords(), Actions: s.MCP.Actions}
	}
	for _, c := range s.Cards {
		out.Cards = append(out.Cards, CardSummary{ID: c.ID, Name: c.Name, Background: c.Background, Parts: parts(c.Parts), HasScript: c.Script != nil})
	}
	return out
}

func parts(ps []*stack.Part) []PartSummary {
	out := []PartSummary{}
	for _, p := range ps {
		out = append(out, PartSummary{
			ID: p.ID, Kind: p.Kind, Label: p.Label, Bind: p.Bind,
			Row: p.Row, Col: one(p.Col), Span: one(p.Span), Height: one(p.Height),
			Hidden: p.Visible != nil && !*p.Visible, HasScript: p.Script != nil, Props: p.Props,
		})
	}
	return out
}

func one(n int) int {
	if n == 0 {
		return 1
	}
	return n
}
