package edit

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/richardwooding/elmsley/internal/stack"
)

// FieldChanges are the settings of a background field that an edit sets;
// nil fields stay as they are. For addField, name and type are required.
type FieldChanges struct {
	Name      *string   `json:"name,omitempty"` // updateField: renames the field
	Type      *string   `json:"type,omitempty"`
	Label     *string   `json:"label,omitempty"`
	Enum      *[]string `json:"enum,omitempty"` // [] removes it
	Required  *bool     `json:"required,omitempty"`
	Multiline *bool     `json:"multiline,omitempty"`
}

// BackgroundChanges are the background settings an edit sets; nil fields
// stay as they are, and "" clears source, table, path or key.
type BackgroundChanges struct {
	Name   *string `json:"name,omitempty"`
	Source *string `json:"source,omitempty"`
	Table  *string `json:"table,omitempty"`
	Path   *string `json:"path,omitempty"`
	Key    *string `json:"key,omitempty"`
}

// applySchema performs the ops that change backgrounds' schemas and
// bindings, and the stack's sources; ok is false for other ops.
func applySchema(s *stack.Stack, op Op) (res Result, ok bool, err error) {
	switch op.Op {
	case "addField", "updateField", "deleteField", "updateBackground", "setSeed":
	case "setSource":
		return Result{}, true, setSource(s, op)
	case "addBackground":
		res, err := addBackground(s, op)
		return res, true, err
	case "deleteBackground":
		return Result{}, true, deleteBackground(s, op)
	default:
		return Result{}, false, nil
	}
	b := s.Background(op.Background)
	if b == nil {
		return Result{}, true, fmt.Errorf("no background %q", op.Background)
	}
	switch op.Op {
	case "setSeed":
		if !b.IsBound() {
			return Result{}, true, fmt.Errorf("background %s is not bound to a data source, so it has no records to sample", b.ID)
		}
		if len(op.Records) > MaxSeedRecords {
			return Result{}, true, fmt.Errorf("at most %d sample records, not %d", MaxSeedRecords, len(op.Records))
		}
		b.Seed = nil
		for _, rec := range op.Records {
			b.Seed = append(b.Seed, maps.Clone(rec))
		}
		return Result{Background: b.ID}, true, nil
	case "addField":
		c := op.FieldSet
		if c == nil || c.Name == nil || c.Type == nil {
			return Result{}, true, errors.New("addField needs fieldSet.name and fieldSet.type")
		}
		if b.Field(*c.Name) != nil {
			return Result{}, true, fmt.Errorf("background %s already has a field %q", b.ID, *c.Name)
		}
		f := &stack.Field{Name: *c.Name}
		changeField(s, b, f, c)
		b.Fields = append(b.Fields, f)
	case "updateField":
		f := b.Field(op.Field)
		if f == nil {
			return Result{}, true, fmt.Errorf("background %s has no field %q", b.ID, op.Field)
		}
		if op.FieldSet == nil {
			return Result{}, true, errors.New("updateField needs fieldSet")
		}
		if n := op.FieldSet.Name; n != nil && *n != f.Name && b.Field(*n) != nil {
			return Result{}, true, fmt.Errorf("background %s already has a field %q", b.ID, *n)
		}
		changeField(s, b, f, op.FieldSet)
	case "deleteField":
		i := slices.IndexFunc(b.Fields, func(f *stack.Field) bool { return f.Name == op.Field })
		if i < 0 {
			return Result{}, true, fmt.Errorf("background %s has no field %q", b.ID, op.Field)
		}
		if b.Key == op.Field {
			return Result{}, true, fmt.Errorf("%s is the key of background %s; choose another key first", op.Field, b.ID)
		}
		b.Fields = slices.Delete(b.Fields, i, i+1)
		for _, rec := range b.Seed {
			delete(rec, op.Field)
		}
		for _, c := range cardsOf(s, b) {
			delete(c.Values, op.Field)
		}
		if b.REST != nil {
			b.REST.Filters = slices.DeleteFunc(b.REST.Filters, func(f string) bool { return f == op.Field })
		}
	case "updateBackground":
		c := op.BackgroundSet
		if c == nil {
			return Result{}, true, errors.New("updateBackground needs backgroundSet")
		}
		if c.Name != nil {
			if strings.TrimSpace(*c.Name) == "" {
				return Result{}, true, errors.New("a background needs a name")
			}
			b.Name = *c.Name
		}
		for _, kv := range []struct {
			to   *string
			from *string
		}{{&b.Source, c.Source}, {&b.Table, c.Table}, {&b.Path, c.Path}, {&b.Key, c.Key}} {
			if kv.from != nil {
				*kv.to = *kv.from
			}
		}
		if !b.IsBound() {
			b.Seed, b.REST = nil, nil // sample data and API settings belong to a binding
		}
	}
	return Result{}, true, nil
}

// cardsOf returns the cards that use background b.
func cardsOf(s *stack.Stack, b *stack.Background) []*stack.Card {
	var out []*stack.Card
	for _, c := range s.Cards {
		if c.Background == b.ID {
			out = append(out, c)
		}
	}
	return out
}

// changeField applies c to field f of b. A rename carries over to the
// parts bound to the field (on b and its cards), the key, REST filters,
// seed records and card values; a type change converts those values where
// it can and drops the rest.
func changeField(s *stack.Stack, b *stack.Background, f *stack.Field, c *FieldChanges) {
	// values are the maps holding a value for each field: seed records and
	// the values of b's cards.
	values := slices.Clone(b.Seed)
	for _, card := range cardsOf(s, b) {
		if card.Values != nil {
			values = append(values, card.Values)
		}
	}
	if c.Name != nil && *c.Name != f.Name {
		old, name := f.Name, *c.Name
		renameIn := func(parts []*stack.Part) {
			for _, p := range parts {
				if p.Bind == old {
					p.Bind = name
				}
			}
		}
		renameIn(b.Parts)
		for _, card := range cardsOf(s, b) {
			renameIn(card.Parts)
		}
		if b.Key == old {
			b.Key = name
		}
		if b.REST != nil {
			for i, flt := range b.REST.Filters {
				if flt == old {
					b.REST.Filters[i] = name
				}
			}
		}
		for _, rec := range values {
			if v, ok := rec[old]; ok {
				delete(rec, old)
				rec[name] = v
			}
		}
		f.Name = name
	}
	if c.Type != nil && *c.Type != f.Type {
		f.Type = *c.Type
		for _, rec := range values {
			if v, ok := rec[f.Name]; ok {
				if conv, ok := convert(v, f.Type); ok {
					rec[f.Name] = conv
				} else {
					delete(rec, f.Name)
				}
			}
		}
		if f.Type != stack.Text {
			f.Enum, f.Multiline = nil, false
		}
	}
	if c.Label != nil {
		f.Label = *c.Label
	}
	if c.Enum != nil {
		f.Enum = slices.Clone(*c.Enum)
		if len(f.Enum) == 0 {
			f.Enum = nil
		}
	}
	if c.Required != nil {
		f.Required = *c.Required
	}
	if c.Multiline != nil {
		f.Multiline = *c.Multiline
	}
}

// convert turns a seed value into one of type typ, if it can be read as one.
func convert(v any, typ string) (any, bool) {
	text := fmt.Sprint(v)
	if t, ok := v.(time.Time); ok {
		text = t.Format("2006-01-02")
	}
	switch typ {
	case stack.Text:
		return text, true
	case stack.Number:
		n, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil {
			return nil, false
		}
		if n == float64(int64(n)) {
			return int(n), true
		}
		return n, true
	case stack.Boolean:
		switch strings.ToLower(strings.TrimSpace(text)) {
		case "true", "yes":
			return true, true
		case "false", "no":
			return false, true
		}
	case stack.Date:
		if t, ok := v.(time.Time); ok {
			return t, true
		}
		if t, err := time.Parse("2006-01-02", strings.TrimSpace(text)); err == nil {
			return t, true
		}
	}
	return nil, false
}

// MaxSeedRecords bounds a background's sample records: sample data, not a
// database.
const MaxSeedRecords = 500

// addBackground adds a background: bound to a source (records) or, with
// none, a template for cards. The stack's validation checks the rest.
func addBackground(s *stack.Stack, op Op) (Result, error) {
	c := op.BackgroundSet
	if c == nil || c.Name == nil || strings.TrimSpace(*c.Name) == "" {
		return Result{}, errors.New("addBackground needs backgroundSet.name")
	}
	id := op.Background
	if id == "" {
		id = freshID(kebab(*c.Name), func(id string) bool { return s.Background(id) != nil || s.Card(id) != nil })
	}
	if s.Background(id) != nil {
		return Result{}, fmt.Errorf("there is already a background %q", id)
	}
	b := &stack.Background{ID: id, Name: *c.Name}
	for _, set := range []struct {
		to   *string
		from *string
	}{{&b.Source, c.Source}, {&b.Table, c.Table}, {&b.Path, c.Path}, {&b.Key, c.Key}} {
		if set.from != nil {
			*set.to = *set.from
		}
	}
	for i, fc := range op.Fields {
		if fc.Name == nil || fc.Type == nil {
			return Result{}, fmt.Errorf("field %d needs a name and a type", i+1)
		}
		if b.Field(*fc.Name) != nil {
			return Result{}, fmt.Errorf("field %s is given twice", *fc.Name)
		}
		f := &stack.Field{Name: *fc.Name}
		changeField(s, b, f, &fc)
		b.Fields = append(b.Fields, f)
	}
	if b.IsBound() && b.Key == "" {
		return Result{}, errors.New("a background bound to a source needs a key: the field that identifies each record")
	}
	s.Backgrounds = append(s.Backgrounds, b)
	return Result{Background: id}, nil
}

// deleteBackground removes a background no card uses; its sample records go
// with it.
func deleteBackground(s *stack.Stack, op Op) error {
	b := s.Background(op.Background)
	if b == nil {
		return fmt.Errorf("no background %q", op.Background)
	}
	if cards := cardsOf(s, b); len(cards) > 0 {
		names := make([]string, len(cards))
		for i, c := range cards {
			names[i] = c.ID
		}
		return fmt.Errorf("cards %s use background %s; delete them or give them another background first", strings.Join(names, ", "), b.ID)
	}
	s.Backgrounds = slices.DeleteFunc(s.Backgrounds, func(x *stack.Background) bool { return x == b })
	return nil
}

// setSource adds or changes the stack's source op.Name to kind op.Kind, or
// removes it when op.Kind is "".
func setSource(s *stack.Stack, op Op) error {
	if strings.TrimSpace(op.Name) == "" {
		return errors.New("setSource needs a name")
	}
	if op.Kind == "" {
		if s.Sources[op.Name] == nil {
			return fmt.Errorf("no source %q", op.Name)
		}
		delete(s.Sources, op.Name)
		return nil
	}
	if op.Kind != stack.SQLite && op.Kind != stack.Postgres && op.Kind != stack.REST {
		return errors.New("a source's kind is sqlite, postgres or rest")
	}
	if s.Sources == nil {
		s.Sources = map[string]*stack.Source{}
	}
	s.Sources[op.Name] = &stack.Source{Kind: op.Kind}
	return nil
}
