package postgres

import (
	"fmt"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/richardwooding/elmsley/internal/data/sqlwhere"
	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// dialect is Postgres's SQL for the shared query compiler.
type dialect struct{}

func (dialect) Placeholder(n int) string          { return fmt.Sprintf("$%d", n) }
func (dialect) Ident(name string) string          { return ident(name) }
func (dialect) Param(v interp.Value) (any, error) { return toParam(v) }
func (dialect) AsText(sql string) string          { return sql + "::text" }
func (dialect) InList(item, list string) string   { return fmt.Sprintf("%s = ANY(%s)", item, list) }
func (dialect) Position(haystack, needle string) string {
	return fmt.Sprintf("strpos(%s, %s)", haystack, needle)
}
func (dialect) Same(a, b string) string      { return fmt.Sprintf("(%s IS NOT DISTINCT FROM %s)", a, b) }
func (dialect) Different(a, b string) string { return fmt.Sprintf("(%s IS DISTINCT FROM %s)", a, b) }

func newBuilder() *sqlwhere.Builder { return &sqlwhere.Builder{D: dialect{}} }

// ident quotes a column or table name; "schema.table" is split on the dot.
func ident(name string) string {
	return pgx.Identifier(strings.Split(name, ".")).Sanitize()
}

// toParam converts a Patter value to a value pgx can send. Whole numbers go
// as int64 so they suit integer columns.
func toParam(v interp.Value) (any, error) {
	switch v := v.(type) {
	case interp.Empty:
		return nil, nil
	case interp.Text:
		return string(v), nil
	case interp.Number:
		f := float64(v)
		if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
			return int64(f), nil
		}
		return f, nil
	case interp.Bool:
		return bool(v), nil
	case interp.Date:
		return v.T, nil
	case *interp.List:
		return listParam(v)
	}
	return nil, fmt.Errorf("a %s cannot be sent to the database", v.TypeName())
}

// listParam converts a list to a typed slice, as Postgres arrays need one
// element type.
func listParam(l *interp.List) (any, error) {
	if len(l.Elems) == 0 {
		return []string{}, nil
	}
	switch l.Elems[0].(type) {
	case interp.Text:
		out := make([]string, len(l.Elems))
		for i, e := range l.Elems {
			t, ok := e.(interp.Text)
			if !ok {
				return nil, fmt.Errorf("a list sent to the database must hold one type of value")
			}
			out[i] = string(t)
		}
		return out, nil
	case interp.Number:
		ints := make([]int64, len(l.Elems))
		floats := make([]float64, len(l.Elems))
		whole := true
		for i, e := range l.Elems {
			n, ok := e.(interp.Number)
			if !ok {
				return nil, fmt.Errorf("a list sent to the database must hold one type of value")
			}
			floats[i], ints[i] = float64(n), int64(n)
			whole = whole && float64(n) == math.Trunc(float64(n))
		}
		if whole {
			return ints, nil
		}
		return floats, nil
	case interp.Bool:
		out := make([]bool, len(l.Elems))
		for i, e := range l.Elems {
			b, ok := e.(interp.Bool)
			if !ok {
				return nil, fmt.Errorf("a list sent to the database must hold one type of value")
			}
			out[i] = bool(b)
		}
		return out, nil
	}
	return nil, fmt.Errorf("a list of %s cannot be sent to the database", l.Elems[0].TypeName())
}

// orderSQL builds ORDER BY, putting empty values first as the in-memory store does.
func orderSQL(items []*ast.OrderItem, bg *stack.Background) string {
	return sqlwhere.Order(dialect{}, items, bg)
}
