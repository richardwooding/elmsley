package interp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Value is a Patter runtime value: Empty, Number, Text, Bool, Date, *List,
// *Record, an Object, or a *Builtin/*Module (which only appear transiently,
// as the callee of a call).
//
// Lists and records have reference semantics: assigning one to another
// variable shares it, so `set c to the current record` then
// `set c.status to …` changes the current record.
type Value interface {
	// TypeName is the Patter type name used in error messages.
	TypeName() string
}

// Empty is the single "no value" value, written `empty`.
type Empty struct{}

// Number is a Patter number. All numbers are float64.
type Number float64

// Text is a Patter string.
type Text string

// Bool is a Patter boolean.
type Bool bool

// Date is a point in time. DateOnly values are calendar days, from `the
// date` or data; they are held at UTC midnight so that equal days compare
// equal, and print without a time of day.
type Date struct {
	T        time.Time
	DateOnly bool
}

// List is a mutable, shared list.
type List struct {
	Elems []Value
}

// Record is a mutable, shared record with fields in insertion order.
type Record struct {
	keys   []string
	fields map[string]Value

	// Origin is set by hosts to remember where a record came from, e.g. the
	// background it belongs to. The interpreter ignores it.
	Origin any
}

func (Empty) TypeName() string   { return "empty" }
func (Number) TypeName() string  { return "number" }
func (Text) TypeName() string    { return "text" }
func (Bool) TypeName() string    { return "boolean" }
func (Date) TypeName() string    { return "date" }
func (*List) TypeName() string   { return "list" }
func (*Record) TypeName() string { return "record" }

// NewList returns a list holding elems.
func NewList(elems ...Value) *List { return &List{Elems: elems} }

// NewRecord returns an empty record.
func NewRecord() *Record { return &Record{fields: map[string]Value{}} }

// Get returns a field, or Empty if it is absent.
func (r *Record) Get(key string) Value {
	if v, ok := r.fields[key]; ok {
		return v
	}
	return Empty{}
}

// Has reports whether the record has the field.
func (r *Record) Has(key string) bool {
	_, ok := r.fields[key]
	return ok
}

// Set sets a field, appending it to the key order if new.
func (r *Record) Set(key string, v Value) *Record {
	if _, ok := r.fields[key]; !ok {
		r.keys = append(r.keys, key)
	}
	r.fields[key] = v
	return r
}

// Clone returns a copy of the record with the same fields and Origin. Field
// values are shared, not copied.
func (r *Record) Clone() *Record {
	c := &Record{keys: append([]string(nil), r.keys...), fields: make(map[string]Value, len(r.fields)), Origin: r.Origin}
	for k, v := range r.fields {
		c.fields[k] = v
	}
	return c
}

// Keys returns the field names in insertion order.
func (r *Record) Keys() []string { return append([]string(nil), r.keys...) }

// Len returns the number of fields.
func (r *Record) Len() int { return len(r.keys) }

// Object is a host-provided card, background, stack, or part. Objects are
// compared by Kind and ID. In a value context an object stands for its value
// (see Interp.value).
type Object interface {
	Value
	Kind() string // "field", "button", "card", …
	ID() string   // stable identity within the stack
	GetValue(ctx context.Context) (Value, error)
	SetValue(ctx context.Context, v Value) error
	Get(ctx context.Context, prop string) (Value, error)
	Set(ctx context.Context, prop string, v Value) error
}

// Builtin is a Go function callable from Patter.
type Builtin struct {
	Name string
	Fn   func(ctx context.Context, args []Value, named map[string]Value) (Value, error)
}

// Module is a namespace of builtins, e.g. `email` in `email.send(…)`.
type Module struct {
	Name  string
	Funcs map[string]*Builtin
}

func (*Builtin) TypeName() string { return "function" }
func (*Module) TypeName() string  { return "module" }

// ---------------------------------------------------------------------------
// Conversion to text

// FormatText renders a value as text, as used by `&` and `notify`.
// Numbers print without a trailing ".0"; lists and records print as JSON.
func FormatText(v Value) string {
	switch v := v.(type) {
	case Empty:
		return ""
	case Text:
		return string(v)
	case Number:
		return formatNumber(float64(v))
	case Bool:
		return strconv.FormatBool(bool(v))
	case Date:
		if v.DateOnly {
			return v.T.Format(time.DateOnly)
		}
		return v.T.Format(time.RFC3339)
	case *List, *Record:
		b, _ := json.Marshal(toJSON(v))
		return string(b)
	case Object:
		return v.Kind() + " " + strconv.Quote(v.ID())
	}
	return "<" + v.TypeName() + ">"
}

func formatNumber(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// FromJSON converts data decoded by encoding/json (into any) to a Patter
// value: null is empty, objects become records with fields in sorted order.
func FromJSON(v any) Value {
	switch v := v.(type) {
	case nil:
		return Empty{}
	case string:
		return Text(v)
	case float64:
		return Number(v)
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return Text(v.String())
		}
		return Number(f)
	case bool:
		return Bool(v)
	case []any:
		l := &List{Elems: make([]Value, len(v))}
		for i, e := range v {
			l.Elems[i] = FromJSON(e)
		}
		return l
	case map[string]any:
		r := NewRecord()
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			r.Set(k, FromJSON(v[k]))
		}
		return r
	}
	return Text(fmt.Sprint(v))
}

// JSONValue converts a value to plain Go data that encoding/json encodes as
// the corresponding JSON: empty as null, records as objects in field order,
// dates as text.
func JSONValue(v Value) any { return toJSON(v) }

// toJSON converts a value to plain Go data for encoding/json.
func toJSON(v Value) any {
	switch v := v.(type) {
	case Empty:
		return nil
	case Number:
		return float64(v)
	case Text:
		return string(v)
	case Bool:
		return bool(v)
	case *List:
		out := make([]any, len(v.Elems))
		for i, e := range v.Elems {
			out[i] = toJSON(e)
		}
		return out
	case *Record:
		out := make(orderedJSON, 0, len(v.keys))
		for _, k := range v.keys {
			out = append(out, kv{k, toJSON(v.fields[k])})
		}
		return out
	}
	return FormatText(v)
}

type kv struct {
	k string
	v any
}

// orderedJSON encodes record fields in insertion order.
type orderedJSON []kv

func (o orderedJSON) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(f.k)
		v, err := json.Marshal(f.v)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// ---------------------------------------------------------------------------
// Equality

// isEmpty reports whether v counts as `empty`: Empty, "", [] or {}.
func isEmpty(v Value) bool {
	switch v := v.(type) {
	case Empty:
		return true
	case Text:
		return v == ""
	case *List:
		return len(v.Elems) == 0
	case *Record:
		return len(v.keys) == 0
	}
	return false
}

// Equal reports whether two values are equal under `is` (objects aside).
func Equal(a, b Value) bool { return equal(a, b) }

// Compare orders two numbers, two texts or two dates, returning -1, 0 or 1.
// ok is false for any other pair.
func Compare(a, b Value) (c int, ok bool) {
	switch a := a.(type) {
	case Number:
		if b, isNum := b.(Number); isNum {
			switch {
			case a < b:
				return -1, true
			case a > b:
				return 1, true
			}
			return 0, true
		}
	case Text:
		if b, isText := b.(Text); isText {
			return strings.Compare(string(a), string(b)), true
		}
	case Date:
		if b, isDate := b.(Date); isDate {
			return a.T.Compare(b.T), true
		}
	}
	return 0, false
}

// equal implements `is` on dereferenced values. There is no coercion
// between types: "1" is not 1. `empty` equals "", [] and {}.
func equal(a, b Value) bool {
	if _, ok := a.(Empty); ok {
		return isEmpty(b)
	}
	if _, ok := b.(Empty); ok {
		return isEmpty(a)
	}
	switch a := a.(type) {
	case Number:
		b, ok := b.(Number)
		return ok && a == b
	case Text:
		b, ok := b.(Text)
		return ok && a == b
	case Bool:
		b, ok := b.(Bool)
		return ok && a == b
	case Date:
		b, ok := b.(Date)
		return ok && a.T.Equal(b.T)
	case *List:
		b, ok := b.(*List)
		if !ok || len(a.Elems) != len(b.Elems) {
			return false
		}
		for i := range a.Elems {
			if !equal(a.Elems[i], b.Elems[i]) {
				return false
			}
		}
		return true
	case *Record:
		b, ok := b.(*Record)
		if !ok || len(a.keys) != len(b.keys) {
			return false
		}
		for k, av := range a.fields {
			bv, ok := b.fields[k]
			if !ok || !equal(av, bv) {
				return false
			}
		}
		return true
	case Object:
		b, ok := b.(Object)
		return ok && a.Kind() == b.Kind() && a.ID() == b.ID()
	}
	return false
}

// sortedKeys is used where deterministic output matters more than insertion order.
func sortedKeys(m map[string]Value) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
