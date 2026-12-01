package runtime

import (
	"context"
	"strings"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Match is a place a search found: a card, or a record of a bound
// background (Key set).
type Match struct {
	Card   string `json:"card"`          // a card's ID, or the background's
	Key    string `json:"key,omitempty"` // the record's key, as text
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"` // what matched, or a little of the record
}

// searchScan is how many records of each background a search looks at.
const searchScan = 1000

// Search finds cards by name and records by key or by any text field,
// ignoring case: the current background's records first, then the
// others', then cards; at most limit matches. A background whose records
// can't be listed is skipped.
func (s *Session) Search(ctx context.Context, text string, limit int) ([]Match, error) {
	if err := s.sync(ctx); err != nil {
		return nil, err
	}
	want := strings.ToLower(strings.TrimSpace(text))
	if want == "" {
		return []Match{}, nil
	}
	out := []Match{}
	full := func() bool { return len(out) >= limit }

	bgs := []*stack.Background{}
	if s.bg != nil && s.bg.IsBound() {
		bgs = append(bgs, s.bg)
	}
	for _, b := range s.v.stack.Backgrounds {
		if b.IsBound() && b != s.bg {
			bgs = append(bgs, b)
		}
	}
	for _, b := range bgs {
		rows, err := s.rt.Store.List(ctx, b, &interp.Query{Background: b.ID, Limit: interp.Number(searchScan), Offset: interp.Empty{}})
		if err != nil {
			continue
		}
		for _, row := range rows.Elems {
			if full() {
				return out, nil
			}
			r, ok := row.(*interp.Record)
			if !ok {
				continue
			}
			key := interp.FormatText(r.Get(b.Key))
			m := Match{Card: b.ID, Key: key, Title: b.Name + " " + key}
			matched := strings.Contains(strings.ToLower(key), want)
			for _, f := range b.Fields {
				v, ok := r.Get(f.Name).(interp.Text)
				if !ok || f.Name == b.Key {
					continue
				}
				if strings.Contains(strings.ToLower(string(v)), want) {
					matched = true
					m.Detail = fieldName(f) + ": " + string(v)
					break
				}
				if m.Detail == "" {
					m.Detail = string(v)
				}
			}
			if matched {
				out = append(out, m)
			}
		}
	}
	for _, c := range s.v.stack.Cards {
		if full() {
			break
		}
		if strings.Contains(strings.ToLower(c.Name), want) || strings.Contains(c.ID, want) {
			out = append(out, Match{Card: c.ID, Title: c.Name, Detail: "Card"})
		}
	}
	return out, nil
}

// fieldName is how people know a field: its label, or its name.
func fieldName(f *stack.Field) string {
	if f.Label != "" {
		return f.Label
	}
	return f.Name
}
