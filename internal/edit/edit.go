// Package edit changes stacks through small, structured operations: add a
// part, move it, change its label, set a script, add a card. The editor UI
// sends these, and later the AI authoring agent will too (DESIGN.md §6), so
// every change to a stack is a reviewable, validated step.
//
// Apply changes a stack in memory and validates the result; the caller saves
// it. An operation that would leave the stack invalid is refused.
package edit

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/richardwooding/elmsley/internal/stack"
)

// Op is one edit. Which fields matter depends on Op.Op:
//
//	addPart     card|background, set (kind required), part (optional ID)
//	updatePart  card|background, part, set
//	deletePart  card|background, part
//	setScript   card|background (neither: the stack), part (optional), script ("" removes it)
//	addCard     name, card (optional ID), background (optional, unbound)
//	renameCard  card, name
//	deleteCard  card
//	addField          background, fieldSet (name and type required)
//	updateField       background, field, fieldSet (a new name renames it)
//	deleteField       background, field
//	updateBackground  background, backgroundSet
//	setSource         name, kind (postgres | rest; "" removes the source)
type Op struct {
	Op            string             `json:"op"`
	Card          string             `json:"card,omitempty"`
	Background    string             `json:"background,omitempty"`
	Part          string             `json:"part,omitempty"`
	Set           *PartChanges       `json:"set,omitempty"`
	Script        *string            `json:"script,omitempty"`
	Name          string             `json:"name,omitempty"`
	Field         string             `json:"field,omitempty"`
	FieldSet      *FieldChanges      `json:"fieldSet,omitempty"`
	BackgroundSet *BackgroundChanges `json:"backgroundSet,omitempty"`
	Kind          string             `json:"kind,omitempty"`
}

// PartChanges are the part settings an edit changes; nil fields stay as
// they are.
type PartChanges struct {
	Kind    *string        `json:"kind,omitempty"`
	Label   *string        `json:"label,omitempty"`
	Bind    *string        `json:"bind,omitempty"`
	Row     *int           `json:"row,omitempty"`
	Col     *int           `json:"col,omitempty"`
	Span    *int           `json:"span,omitempty"`
	Height  *int           `json:"height,omitempty"`
	Visible *bool          `json:"visible,omitempty"`
	Enabled *bool          `json:"enabled,omitempty"`
	Props   map[string]any `json:"props,omitempty"`
}

// Result reports what an edit created.
type Result struct {
	Part string `json:"part,omitempty"`
	Card string `json:"card,omitempty"`
}

// Apply performs op on s and validates the result. On error s may be
// partly changed, so callers apply edits to a fresh copy of the stack.
func Apply(s *stack.Stack, op Op) (Result, error) {
	res, err := apply(s, op)
	if err != nil {
		return Result{}, err
	}
	if errs := stack.Validate(s); len(errs) > 0 {
		msgs := make([]string, len(errs))
		for i, e := range errs {
			msgs[i] = e.Msg
		}
		return Result{}, fmt.Errorf("%s", strings.Join(msgs, "; "))
	}
	return res, nil
}

func apply(s *stack.Stack, op Op) (Result, error) {
	if res, ok, err := applySchema(s, op); ok {
		return res, err
	}
	switch op.Op {
	case "addPart":
		parts, err := owner(s, op)
		if err != nil {
			return Result{}, err
		}
		if op.Set == nil || op.Set.Kind == nil {
			return Result{}, errors.New("addPart needs set.kind")
		}
		id := op.Part
		if id == "" {
			id = freshID(*op.Set.Kind, func(id string) bool { return findPart(*parts, id) != nil })
		}
		if findPart(*parts, id) != nil {
			return Result{}, fmt.Errorf("there is already a part %q", id)
		}
		p := &stack.Part{ID: id, Row: nextRow(*parts)}
		change(p, op.Set)
		*parts = append(*parts, p)
		return Result{Part: id}, nil

	case "updatePart":
		parts, err := owner(s, op)
		if err != nil {
			return Result{}, err
		}
		p := findPart(*parts, op.Part)
		if p == nil {
			return Result{}, fmt.Errorf("no part %q", op.Part)
		}
		if op.Set == nil {
			return Result{}, errors.New("updatePart needs set")
		}
		change(p, op.Set)
		return Result{Part: p.ID}, nil

	case "deletePart":
		parts, err := owner(s, op)
		if err != nil {
			return Result{}, err
		}
		for i, p := range *parts {
			if p.ID == op.Part {
				*parts = append((*parts)[:i:i], (*parts)[i+1:]...)
				return Result{}, nil
			}
		}
		return Result{}, fmt.Errorf("no part %q", op.Part)

	case "setScript":
		if op.Script == nil {
			return Result{}, errors.New("setScript needs script")
		}
		target, path, err := scriptSlot(s, op)
		if err != nil {
			return Result{}, err
		}
		if strings.TrimSpace(*op.Script) == "" {
			*target = nil
		} else {
			src := *op.Script
			if !strings.HasSuffix(src, "\n") {
				src += "\n"
			}
			*target = &stack.Script{Path: path, Source: []byte(src)}
		}
		return Result{}, nil

	case "addCard":
		if strings.TrimSpace(op.Name) == "" {
			return Result{}, errors.New("addCard needs a name")
		}
		id := op.Card
		if id == "" {
			id = freshID(kebab(op.Name), func(id string) bool { return s.Card(id) != nil || s.Background(id) != nil })
		}
		if s.Card(id) != nil {
			return Result{}, fmt.Errorf("there is already a card %q", id)
		}
		c := &stack.Card{ID: id, Name: op.Name, Background: op.Background}
		s.Cards = append(s.Cards, c)
		sortCards(s)
		return Result{Card: id}, nil

	case "renameCard":
		c := s.Card(op.Card)
		if c == nil {
			return Result{}, fmt.Errorf("no card %q", op.Card)
		}
		if strings.TrimSpace(op.Name) == "" {
			return Result{}, errors.New("a card needs a name")
		}
		c.Name = op.Name
		return Result{Card: c.ID}, nil

	case "deleteCard":
		for i, c := range s.Cards {
			if c.ID == op.Card {
				s.Cards = append(s.Cards[:i:i], s.Cards[i+1:]...)
				if s.Start == c.ID {
					s.Start = ""
				}
				return Result{}, nil
			}
		}
		return Result{}, fmt.Errorf("no card %q", op.Card)
	}
	return Result{}, fmt.Errorf("unknown edit %q", op.Op)
}

// owner returns the part list of the card or background an op names.
func owner(s *stack.Stack, op Op) (*[]*stack.Part, error) {
	switch {
	case op.Card != "" && op.Background != "":
		return nil, errors.New("name a card or a background, not both")
	case op.Card != "":
		c := s.Card(op.Card)
		if c == nil {
			return nil, fmt.Errorf("no card %q", op.Card)
		}
		return &c.Parts, nil
	case op.Background != "":
		b := s.Background(op.Background)
		if b == nil {
			return nil, fmt.Errorf("no background %q", op.Background)
		}
		return &b.Parts, nil
	}
	return nil, errors.New("name the card or background the part belongs to")
}

// scriptSlot returns where an op's script lives and its file path.
func scriptSlot(s *stack.Stack, op Op) (**stack.Script, string, error) {
	if op.Card == "" && op.Background == "" {
		if op.Part != "" {
			return nil, "", errors.New("the stack has no parts; name a card or background")
		}
		return &s.Script, "stack.pat", nil
	}
	parts, err := owner(s, op)
	if err != nil {
		return nil, "", err
	}
	base := "backgrounds/" + op.Background
	own := "background.pat"
	var script **stack.Script
	if op.Card != "" {
		base, own = "cards/"+op.Card, "card.pat"
		script = &s.Card(op.Card).Script
	} else {
		script = &s.Background(op.Background).Script
	}
	if op.Part == "" {
		return script, base + "/" + own, nil
	}
	p := findPart(*parts, op.Part)
	if p == nil {
		return nil, "", fmt.Errorf("no part %q", op.Part)
	}
	return &p.Script, base + "/parts/" + p.ID + ".pat", nil
}

func change(p *stack.Part, c *PartChanges) {
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	setInt := func(dst *int, src *int) {
		if src != nil {
			*dst = *src
		}
	}
	set(&p.Kind, c.Kind)
	set(&p.Label, c.Label)
	set(&p.Bind, c.Bind)
	setInt(&p.Row, c.Row)
	setInt(&p.Col, c.Col)
	setInt(&p.Span, c.Span)
	setInt(&p.Height, c.Height)
	if c.Visible != nil {
		p.Visible = boolOrNil(*c.Visible)
	}
	if c.Enabled != nil {
		p.Enabled = boolOrNil(*c.Enabled)
	}
	if c.Props != nil {
		if len(c.Props) == 0 {
			p.Props = nil
		} else {
			p.Props = c.Props
		}
	}
}

// boolOrNil stores the default (true) as nil, so it is left out of the YAML.
func boolOrNil(b bool) *bool {
	if b {
		return nil
	}
	return &b
}

func findPart(parts []*stack.Part, id string) *stack.Part {
	for _, p := range parts {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// nextRow is the first grid row below every part.
func nextRow(parts []*stack.Part) int {
	row := 1
	for _, p := range parts {
		h := p.Height
		if h == 0 {
			h = 1
		}
		if p.Row+h > row {
			row = p.Row + h
		}
	}
	return row
}

// freshID returns base, or base-2, base-3, … if taken.
func freshID(base string, taken func(string) bool) string {
	if base == "" {
		base = "item"
	}
	if !taken(base) {
		return base
	}
	for i := 2; ; i++ {
		if id := fmt.Sprintf("%s-%d", base, i); !taken(id) {
			return id
		}
	}
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// kebab turns a display name into an ID: "Refund Summary" → "refund-summary".
func kebab(name string) string {
	id := strings.Trim(nonAlnum.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if id != "" && (id[0] < 'a' || id[0] > 'z') {
		id = "card-" + id
	}
	return id
}

// sortCards keeps cards in ID order, as Load returns them.
func sortCards(s *stack.Stack) {
	slices.SortFunc(s.Cards, func(a, b *stack.Card) int { return strings.Compare(a.ID, b.ID) })
}
