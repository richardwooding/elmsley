// Package storetest checks that a runtime.Store answers queries as the
// in-memory store does, so a stack behaves the same on seed data, on a
// local SQLite file and on a real database.
package storetest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

// People is the background the checks use, with its seed records. Stores
// backed by a database need the same rows in their table.
func People() *stack.Background {
	return &stack.Background{ID: "people", Name: "People", Source: "db", Key: "id", Fields: []*stack.Field{
		{Name: "id", Type: stack.Number}, {Name: "name", Type: stack.Text}, {Name: "age", Type: stack.Number},
		{Name: "tags", Type: stack.Text}, {Name: "born", Type: stack.Date},
	}, Seed: []map[string]any{
		{"id": 1, "name": "Ada", "age": 36, "tags": "math,code", "born": "1815-12-10"},
		{"id": 2, "name": "Grace", "age": 85, "tags": "navy,code"},
		{"id": 3, "name": "Edsger", "age": 72, "born": "1930-05-11"},
		{"id": 4, "name": "Alan"},
	}}
}

// Vars are the script variables the queries may use.
var Vars = map[string]interp.Value{
	"minimum": interp.Number(70),
	"who":     interp.Text("Ada"),
	"rate":    interp.Number(1.5),
	"since":   interp.Date{T: time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC), DateOnly: true},
}

// Queries are the conditions, orders and limits every store must answer alike.
var Queries = []string{
	"",
	"where age > 50",
	"where age > minimum",
	"where age >= 72 and age <= 85",
	"where age < 40 or name is \"Alan\"",
	"where not (age > 50)",
	"where name is who",
	"where name is not who",
	"where tags contains \"code\"",
	"where tags is empty",
	"where tags is not empty",
	"where age is empty",
	"where name is in [\"Ada\", \"Alan\"]",
	"where name is not in [\"Ada\", \"Alan\"]",
	"where age is in [36, 72]",
	"where age + 10 > 90",
	"where -age < -80",
	"where name & \"!\" is \"Ada!\"",
	"where born > since",
	"where born is empty",
	"order by name",
	"order by age desc",
	"order by age",
	"order by born",
	"order by born desc, name",
	"order by id limit 2",
	"order by id limit 2 offset 1",
	"offset 10",
}

// Conformance runs every query against store and the in-memory store over
// bg (People, possibly with its table named), and fails on any difference.
func Conformance(t *testing.T, store runtime.Store, bg *stack.Background) {
	t.Helper()
	mem := runtime.NewMemStore(&stack.Stack{Backgrounds: []*stack.Background{bg}})
	ctx := context.Background()
	for _, src := range Queries {
		t.Run(src, func(t *testing.T) {
			got, err := store.List(ctx, bg, ParseQuery(t, src, Vars))
			if err != nil {
				t.Fatal(err)
			}
			want, err := mem.List(ctx, bg, ParseQuery(t, src, Vars))
			if err != nil {
				t.Fatal(err)
			}
			if Names(got) != Names(want) {
				t.Errorf("store %s, memory %s", Names(got), Names(want))
			}
		})
	}
}

// Names lists the records' names, comma-separated.
func Names(l *interp.List) string {
	var out []string
	for _, e := range l.Elems {
		out = append(out, interp.FormatText(e.(*interp.Record).Get("name")))
	}
	return strings.Join(out, ",")
}

// ParseQuery parses `query "people" <src>` and returns it with an Eval that
// knows the given variables.
func ParseQuery(t *testing.T, src string, vars map[string]interp.Value) *interp.Query {
	t.Helper()
	x, errs := parser.ParseExpr([]byte(`query "people" ` + src))
	if len(errs) > 0 {
		t.Fatalf("parse %q: %v", src, errs)
	}
	q := x.(*ast.QueryExpr)
	eval := func(e ast.Expr) (interp.Value, error) {
		switch e := e.(type) {
		case *ast.Ident:
			if v, ok := vars[e.Name]; ok {
				return v, nil
			}
			return nil, fmt.Errorf("%s is not set", e.Name)
		case *ast.NumberLit:
			return interp.Number(e.Value), nil
		case *ast.StringLit:
			return interp.Text(e.Value), nil
		case *ast.EmptyLit:
			return interp.Empty{}, nil
		case *ast.BoolLit:
			return interp.Bool(e.Value), nil
		case *ast.UnaryExpr:
			if n, ok := e.X.(*ast.NumberLit); ok {
				return interp.Number(-n.Value), nil
			}
		case *ast.ListLit:
			l := &interp.List{}
			for _, el := range e.Elems {
				switch el := el.(type) {
				case *ast.StringLit:
					l.Elems = append(l.Elems, interp.Text(el.Value))
				case *ast.NumberLit:
					l.Elems = append(l.Elems, interp.Number(el.Value))
				}
			}
			return l, nil
		}
		return nil, fmt.Errorf("test eval cannot handle %T", e)
	}
	query := &interp.Query{Background: "people", Where: q.Where, OrderBy: q.OrderBy, Limit: interp.Empty{}, Offset: interp.Empty{}, Eval: eval}
	if q.Limit != nil {
		query.Limit, _ = eval(q.Limit)
	}
	if q.Offset != nil {
		query.Offset, _ = eval(q.Offset)
	}
	return query
}
