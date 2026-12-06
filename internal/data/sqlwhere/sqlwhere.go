// Package sqlwhere translates Patter query conditions and orders into SQL,
// for the stores that run queries in a database (Postgres, SQLite). The
// SQL means the same as runtime.FilterRecords: an empty column behaves like
// NULL, `empty` matches NULL or ”, and comparisons are true or false,
// never NULL. A Dialect supplies the few pieces that differ.
package sqlwhere

import (
	"fmt"
	"strings"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Dialect is what differs between databases.
type Dialect interface {
	// Placeholder is the SQL for the nth parameter, counting from 1.
	Placeholder(n int) string
	// Ident quotes a column or table name.
	Ident(name string) string
	// Param converts a value to one the driver can send.
	Param(v interp.Value) (any, error)
	// AsText casts SQL to text.
	AsText(sql string) string
	// InList is true when item is in the list parameter list.
	InList(item, list string) string
	// Position is where needle starts in haystack, from 1, or 0.
	Position(haystack, needle string) string
	// Same and Different compare values where NULL equals NULL.
	Same(a, b string) string
	Different(a, b string) string
}

// Builder collects parameters while SQL text is built. Values only ever
// travel as parameters, never in the SQL text.
type Builder struct {
	D    Dialect
	Args []any
}

// Param adds a parameter, already in the driver's form, and returns its
// placeholder.
func (b *Builder) Param(v any) string {
	b.Args = append(b.Args, v)
	return b.D.Placeholder(len(b.Args))
}

// operand is a compiled sub-expression: SQL text for one that mentions a
// column, or else its value, evaluated once and sent as a parameter only
// when the SQL actually uses it (Postgres rejects unused parameters).
type operand struct {
	sql      string
	constant bool
	value    interp.Value
}

// text returns the operand's SQL, turning a constant into a parameter.
func (b *Builder) text(o operand) (string, error) {
	if !o.constant {
		return o.sql, nil
	}
	p, err := b.D.Param(o.value)
	if err != nil {
		return "", err
	}
	return b.Param(p), nil
}

// Where translates a `where` condition into SQL. Bare identifiers that name
// fields of bg are columns; everything else is evaluated once by eval and
// passed as a parameter.
func (b *Builder) Where(x ast.Expr, bg *stack.Background, eval func(ast.Expr) (interp.Value, error)) (string, error) {
	op, err := b.operand(x, bg, eval)
	if err != nil {
		return "", err
	}
	return b.text(op)
}

func (b *Builder) operand(x ast.Expr, bg *stack.Background, eval func(ast.Expr) (interp.Value, error)) (operand, error) {
	if !MentionsColumn(x, bg) {
		v, err := eval(x)
		if err != nil {
			return operand{}, err
		}
		return operand{constant: true, value: v}, nil
	}
	switch x := x.(type) {
	case *ast.Ident:
		return operand{sql: b.D.Ident(x.Name)}, nil
	case *ast.ParenExpr:
		inner, err := b.operand(x.X, bg, eval)
		if err != nil {
			return operand{}, err
		}
		return operand{sql: "(" + inner.sql + ")"}, nil // mentions a column, so not constant
	case *ast.UnaryExpr:
		inner, err := b.operand(x.X, bg, eval)
		if err != nil {
			return operand{}, err
		}
		if x.Op == ast.OpNot {
			return operand{sql: "NOT (" + inner.sql + ")"}, nil
		}
		return operand{sql: "-(" + inner.sql + ")"}, nil
	case *ast.BinaryExpr:
		return b.binary(x, bg, eval)
	}
	return operand{}, fmt.Errorf("this kind of expression cannot be used with a column in a query condition")
}

func (b *Builder) binary(x *ast.BinaryExpr, bg *stack.Background, eval func(ast.Expr) (interp.Value, error)) (operand, error) {
	l, err := b.operand(x.X, bg, eval)
	if err != nil {
		return operand{}, err
	}
	r, err := b.operand(x.Y, bg, eval)
	if err != nil {
		return operand{}, err
	}

	// `col is empty` matches NULL or '', and needs no parameter.
	if x.Op == ast.OpIs || x.Op == ast.OpIsNot {
		col, other := l, r
		if col.constant {
			col, other = other, col
		}
		if _, isEmpty := other.value.(interp.Empty); other.constant && isEmpty {
			test := fmt.Sprintf("(%s IS NULL OR %s = '')", col.sql, b.D.AsText(col.sql))
			if x.Op == ast.OpIsNot {
				test = "NOT " + test
			}
			return operand{sql: test}, nil
		}
	}

	// & turns both sides into text, as Patter does; concat treats NULL as ''.
	// Constants are converted here, since Postgres cannot infer a type for
	// a parameter passed to concat.
	if x.Op == ast.OpConcat {
		side := func(o operand) string {
			if o.constant {
				return b.D.AsText(b.Param(interp.FormatText(o.value)))
			}
			return b.D.AsText("(" + o.sql + ")")
		}
		return operand{sql: fmt.Sprintf("concat(%s, %s)", side(l), side(r))}, nil
	}

	ls, err := b.text(l)
	if err != nil {
		return operand{}, err
	}
	rs, err := b.text(r)
	if err != nil {
		return operand{}, err
	}
	sql := func(format string, args ...any) (operand, error) {
		return operand{sql: fmt.Sprintf(format, args...)}, nil
	}
	switch x.Op {
	case ast.OpAnd:
		return sql("(%s AND %s)", ls, rs)
	case ast.OpOr:
		return sql("(%s OR %s)", ls, rs)
	// Comparisons are true or false, never NULL: Patter has no third truth
	// value, so `not (age > 50)` must include records with no age.
	case ast.OpIs:
		if l.constant || r.constant {
			return sql("COALESCE(%s = %s, false)", ls, rs) // a NULL column never equals a value
		}
		return sql("%s", b.D.Same(ls, rs))
	case ast.OpIsNot:
		return sql("%s", b.D.Different(ls, rs))
	case ast.OpLt, ast.OpGt, ast.OpLe, ast.OpGe:
		return sql("COALESCE(%s %s %s, false)", ls, x.Op, rs)
	case ast.OpContains:
		return b.contains(l, ls, rs)
	case ast.OpIn:
		return b.contains(r, rs, ls)
	case ast.OpNotIn:
		in, err := b.contains(r, rs, ls)
		in.sql = "NOT " + in.sql
		return in, err
	case ast.OpAdd, ast.OpSub, ast.OpMul, ast.OpDiv:
		return sql("(%s %s %s)", ls, x.Op, rs)
	}
	return operand{}, fmt.Errorf("`%s` cannot be used in a query condition", x.Op)
}

// contains is `container contains item`, given their SQL: a list parameter
// holding a column value, or text containing text. NULL never matches.
func (b *Builder) contains(container operand, containerSQL, itemSQL string) (operand, error) {
	if _, isList := container.value.(*interp.List); isList {
		return operand{sql: fmt.Sprintf("COALESCE(%s, false)", b.D.InList(itemSQL, containerSQL))}, nil
	}
	return operand{sql: fmt.Sprintf("COALESCE(%s > 0, false)", b.D.Position(containerSQL, itemSQL))}, nil
}

// MentionsColumn reports whether x refers to a field of bg.
func MentionsColumn(x ast.Expr, bg *stack.Background) bool {
	switch x := x.(type) {
	case *ast.Ident:
		return bg.Field(x.Name) != nil
	case *ast.ParenExpr:
		return MentionsColumn(x.X, bg)
	case *ast.UnaryExpr:
		return MentionsColumn(x.X, bg)
	case *ast.BinaryExpr:
		return MentionsColumn(x.X, bg) || MentionsColumn(x.Y, bg)
	case *ast.TypeTest:
		return MentionsColumn(x.X, bg)
	}
	return false
}

// Order builds ORDER BY (by the key when items is empty), putting empty
// values first as the in-memory store does.
func Order(d Dialect, items []*ast.OrderItem, bg *stack.Background) string {
	if len(items) == 0 {
		items = []*ast.OrderItem{{Column: &ast.Ident{Name: bg.Key}}}
	}
	parts := make([]string, len(items))
	for i, o := range items {
		if o.Desc {
			parts[i] = d.Ident(o.Column.Name) + " DESC NULLS LAST"
		} else {
			parts[i] = d.Ident(o.Column.Name) + " ASC NULLS FIRST"
		}
	}
	return " ORDER BY " + strings.Join(parts, ", ")
}
