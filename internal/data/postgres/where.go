package postgres

import (
	"fmt"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// sqlBuilder collects positional parameters while SQL text is built. Values
// only ever travel as parameters, never in the SQL text.
type sqlBuilder struct {
	args []any
}

func (b *sqlBuilder) param(v any) string {
	b.args = append(b.args, v)
	return fmt.Sprintf("$%d", len(b.args))
}

// ident quotes a column or table name; "schema.table" is split on the dot.
func ident(name string) string {
	return pgx.Identifier(strings.Split(name, ".")).Sanitize()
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
func (b *sqlBuilder) text(o operand) (string, error) {
	if !o.constant {
		return o.sql, nil
	}
	p, err := toParam(o.value)
	if err != nil {
		return "", err
	}
	return b.param(p), nil
}

// compileWhere translates a `where` condition into SQL. Bare identifiers that
// name fields of bg are columns; everything else is evaluated once by eval and
// passed as a parameter. The result means the same as runtime.FilterRecords:
// an empty column behaves like NULL, `empty` equals NULL or ”.
func compileWhere(b *sqlBuilder, x ast.Expr, bg *stack.Background, eval func(ast.Expr) (interp.Value, error)) (string, error) {
	op, err := compileOperand(b, x, bg, eval)
	if err != nil {
		return "", err
	}
	return b.text(op)
}

func compileOperand(b *sqlBuilder, x ast.Expr, bg *stack.Background, eval func(ast.Expr) (interp.Value, error)) (operand, error) {
	if !mentionsColumn(x, bg) {
		v, err := eval(x)
		if err != nil {
			return operand{}, err
		}
		return operand{constant: true, value: v}, nil
	}
	switch x := x.(type) {
	case *ast.Ident:
		return operand{sql: ident(x.Name)}, nil
	case *ast.ParenExpr:
		inner, err := compileOperand(b, x.X, bg, eval)
		if err != nil {
			return operand{}, err
		}
		return operand{sql: "(" + inner.sql + ")"}, nil // mentions a column, so not constant
	case *ast.UnaryExpr:
		inner, err := compileOperand(b, x.X, bg, eval)
		if err != nil {
			return operand{}, err
		}
		if x.Op == ast.OpNot {
			return operand{sql: "NOT (" + inner.sql + ")"}, nil
		}
		return operand{sql: "-(" + inner.sql + ")"}, nil
	case *ast.BinaryExpr:
		return compileBinary(b, x, bg, eval)
	}
	return operand{}, fmt.Errorf("this kind of expression cannot be used with a column in a query condition")
}

func compileBinary(b *sqlBuilder, x *ast.BinaryExpr, bg *stack.Background, eval func(ast.Expr) (interp.Value, error)) (operand, error) {
	l, err := compileOperand(b, x.X, bg, eval)
	if err != nil {
		return operand{}, err
	}
	r, err := compileOperand(b, x.Y, bg, eval)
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
			test := fmt.Sprintf("(%s IS NULL OR %s::text = '')", col.sql, col.sql)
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
				return b.param(interp.FormatText(o.value)) + "::text"
			}
			return "(" + o.sql + ")::text"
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
		return sql("(%s IS NOT DISTINCT FROM %s)", ls, rs)
	case ast.OpIsNot:
		return sql("(%s IS DISTINCT FROM %s)", ls, rs)
	case ast.OpLt, ast.OpGt, ast.OpLe, ast.OpGe:
		return sql("COALESCE(%s %s %s, false)", ls, x.Op, rs)
	case ast.OpContains:
		return containsSQL(l, ls, rs)
	case ast.OpIn:
		return containsSQL(r, rs, ls)
	case ast.OpNotIn:
		in, err := containsSQL(r, rs, ls)
		in.sql = "NOT " + in.sql
		return in, err
	case ast.OpAdd, ast.OpSub, ast.OpMul, ast.OpDiv:
		return sql("(%s %s %s)", ls, x.Op, rs)
	}
	return operand{}, fmt.Errorf("`%s` cannot be used in a query condition", x.Op)
}

// containsSQL is `container contains item`, given their SQL: a list
// parameter holding a column value, or text containing text. NULL never
// matches.
func containsSQL(container operand, containerSQL, itemSQL string) (operand, error) {
	if _, isList := container.value.(*interp.List); isList {
		return operand{sql: fmt.Sprintf("COALESCE(%s = ANY(%s), false)", itemSQL, containerSQL)}, nil
	}
	return operand{sql: fmt.Sprintf("COALESCE(strpos(%s, %s) > 0, false)", containerSQL, itemSQL)}, nil
}

func mentionsColumn(x ast.Expr, bg *stack.Background) bool {
	switch x := x.(type) {
	case *ast.Ident:
		return bg.Field(x.Name) != nil
	case *ast.ParenExpr:
		return mentionsColumn(x.X, bg)
	case *ast.UnaryExpr:
		return mentionsColumn(x.X, bg)
	case *ast.BinaryExpr:
		return mentionsColumn(x.X, bg) || mentionsColumn(x.Y, bg)
	case *ast.TypeTest:
		return mentionsColumn(x.X, bg)
	}
	return false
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
	if len(items) == 0 {
		items = []*ast.OrderItem{{Column: &ast.Ident{Name: bg.Key}}}
	}
	parts := make([]string, len(items))
	for i, o := range items {
		if o.Desc {
			parts[i] = ident(o.Column.Name) + " DESC NULLS LAST"
		} else {
			parts[i] = ident(o.Column.Name) + " ASC NULLS FIRST"
		}
	}
	return " ORDER BY " + strings.Join(parts, ", ")
}
