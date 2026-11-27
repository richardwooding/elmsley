package runtime

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// fromYAML converts a value from a stack file (seed data, card values) to a
// Patter value. The stack validator has already checked it suits typ.
func fromYAML(v any, typ string) interp.Value {
	switch v := v.(type) {
	case nil:
		return interp.Empty{}
	case string:
		if typ == stack.Date {
			if d, ok := parseDate(v); ok {
				return d
			}
		}
		return interp.Text(v)
	case int:
		return interp.Number(v)
	case int64:
		return interp.Number(v)
	case uint64:
		return interp.Number(v)
	case float64:
		return interp.Number(v)
	case bool:
		return interp.Bool(v)
	case time.Time:
		return interp.Date{T: v, DateOnly: v.Hour() == 0 && v.Minute() == 0 && v.Second() == 0 && v.Nanosecond() == 0}
	}
	return interp.Text(fmt.Sprint(v))
}

func parseDate(s string) (interp.Date, bool) {
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return interp.Date{T: t, DateOnly: true}, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return interp.Date{T: t}, true
	}
	return interp.Date{}, false
}

// fromInput converts what a user typed or chose in a field part, as decoded
// from JSON, to a value of the field's type. A nil field means an unbound
// field part, whose value stays as given.
func fromInput(raw any, f *stack.Field) (interp.Value, error) {
	if raw == nil {
		return interp.Empty{}, nil
	}
	if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" && (f == nil || f.Type != stack.Text) {
		return interp.Empty{}, nil
	}
	if f == nil {
		return fromJSON(raw), nil
	}
	switch f.Type {
	case stack.Text:
		if s, ok := raw.(string); ok {
			return interp.Text(s), nil
		}
	case stack.Number:
		switch v := raw.(type) {
		case float64:
			return interp.Number(v), nil
		case string:
			if n, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return interp.Number(n), nil
			}
			return nil, fmt.Errorf("%s must be a number", fieldLabel(f))
		}
	case stack.Boolean:
		switch v := raw.(type) {
		case bool:
			return interp.Bool(v), nil
		case string:
			if b, err := strconv.ParseBool(v); err == nil {
				return interp.Bool(b), nil
			}
		}
	case stack.Date:
		if s, ok := raw.(string); ok {
			if d, ok := parseDate(strings.TrimSpace(s)); ok {
				return d, nil
			}
			return nil, fmt.Errorf("%s must be a date like 2026-11-27", fieldLabel(f))
		}
	}
	return nil, fmt.Errorf("%s must be %s", fieldLabel(f), f.Type)
}

func fieldLabel(f *stack.Field) string {
	if f.Label != "" {
		return f.Label
	}
	return f.Name
}

// fromJSON converts decoded JSON to a Patter value.
func fromJSON(v any) interp.Value {
	switch v := v.(type) {
	case nil:
		return interp.Empty{}
	case string:
		return interp.Text(v)
	case float64:
		return interp.Number(v)
	case bool:
		return interp.Bool(v)
	case []any:
		l := &interp.List{Elems: make([]interp.Value, len(v))}
		for i, e := range v {
			l.Elems[i] = fromJSON(e)
		}
		return l
	case map[string]any:
		r := interp.NewRecord()
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sortStrings(keys)
		for _, k := range keys {
			r.Set(k, fromJSON(v[k]))
		}
		return r
	}
	return interp.Text(fmt.Sprint(v))
}
