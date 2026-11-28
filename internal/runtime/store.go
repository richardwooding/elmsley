package runtime

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Store holds the records of bound backgrounds. Records it returns are
// copies the caller may change; their Origin is the *stack.Background.
type Store interface {
	// List returns the background's records matching q (all records if q is
	// nil), ordered by q's order or else by key.
	List(ctx context.Context, bg *stack.Background, q *interp.Query) (*interp.List, error)
	// Get returns the record with the given key, or nil if there is none.
	Get(ctx context.Context, bg *stack.Background, key interp.Value) (*interp.Record, error)
	// Put inserts or updates a record by key, assigning a key to a new
	// record whose key is empty, and returns the stored record.
	Put(ctx context.Context, bg *stack.Background, r *interp.Record) (*interp.Record, error)
	// Delete removes the record with the given key, if present.
	Delete(ctx context.Context, bg *stack.Background, key interp.Value) error
}

// MemStore is an in-memory Store, filled from a stack's seed data. It is
// safe for concurrent use.
type MemStore struct {
	mu     sync.Mutex
	tables map[string][]*interp.Record // background ID → records in insertion order
}

// NewMemStore returns a store holding the seed records of every bound
// background in s.
func NewMemStore(s *stack.Stack) *MemStore {
	m := &MemStore{tables: map[string][]*interp.Record{}}
	for _, bg := range s.Backgrounds {
		if !bg.IsBound() {
			continue
		}
		var rows []*interp.Record
		for _, seed := range bg.Seed {
			r := newRecord(bg)
			for _, f := range bg.Fields {
				if v, ok := seed[f.Name]; ok {
					r.Set(f.Name, fromYAML(v, f.Type))
				}
			}
			rows = append(rows, r)
		}
		m.tables[bg.ID] = rows
	}
	return m
}

// EmptyRecord returns a record of bg with every field empty, in schema
// order, and Origin set to bg. Stores build their records from it.
func EmptyRecord(bg *stack.Background) *interp.Record { return newRecord(bg) }

// newRecord returns an empty record with every field of bg, in schema order.
func newRecord(bg *stack.Background) *interp.Record {
	r := interp.NewRecord()
	for _, f := range bg.Fields {
		r.Set(f.Name, interp.Empty{})
	}
	r.Origin = bg
	return r
}

func (m *MemStore) List(_ context.Context, bg *stack.Background, q *interp.Query) (*interp.List, error) {
	m.mu.Lock()
	rows := append([]*interp.Record(nil), m.tables[bg.ID]...)
	m.mu.Unlock()
	rows, err := FilterRecords(rows, bg, q)
	if err != nil {
		return nil, err
	}
	out := &interp.List{Elems: make([]interp.Value, len(rows))}
	for i, r := range rows {
		out.Elems[i] = r.Clone()
	}
	return out, nil
}

// FilterRecords applies a query's condition, order, limit and offset to
// records held in memory, with the same meaning a database would give them.
// With a nil query it orders by key. It is for stores that cannot run
// queries themselves.
func FilterRecords(rows []*interp.Record, bg *stack.Background, q *interp.Query) ([]*interp.Record, error) {
	order := []*ast.OrderItem{{Column: &ast.Ident{Name: bg.Key}}}
	if q != nil {
		if q.Where != nil {
			pred, err := compileWhere(q.Where, bg, q.Eval)
			if err != nil {
				return nil, err
			}
			var kept []*interp.Record
			for _, r := range rows {
				v, err := pred(r)
				if err != nil {
					return nil, err
				}
				b, ok := v.(interp.Bool)
				if !ok {
					return nil, fmt.Errorf("query condition must be true or false, got %s", v.TypeName())
				}
				if b {
					kept = append(kept, r)
				}
			}
			rows = kept
		}
		if len(q.OrderBy) > 0 {
			order = q.OrderBy
		}
	}
	rows = append([]*interp.Record(nil), rows...)
	sortRecords(rows, order)
	if q == nil {
		return rows, nil
	}
	offset, err := whole(q.Offset, "offset")
	if err != nil {
		return nil, err
	}
	limit, err := whole(q.Limit, "limit")
	if err != nil {
		return nil, err
	}
	rows = rows[min(offset, len(rows)):]
	if limit >= 0 && limit < len(rows) {
		rows = rows[:limit]
	}
	return rows, nil
}

// whole converts a limit or offset to an int; Empty means none (-1 for
// limit, 0 for offset).
func whole(v interp.Value, what string) (int, error) {
	if _, none := v.(interp.Empty); none || v == nil {
		if what == "limit" {
			return -1, nil
		}
		return 0, nil
	}
	n, ok := v.(interp.Number)
	if !ok || n < 0 || float64(n) != math.Trunc(float64(n)) {
		return 0, fmt.Errorf("query %s must be a whole number of at least 0, got %s", what, interp.FormatText(v))
	}
	return int(n), nil
}

// sortRecords orders records by the given columns. Empty values sort first;
// values that cannot be compared keep their relative order.
func sortRecords(rows []*interp.Record, order []*ast.OrderItem) {
	sort.SliceStable(rows, func(i, j int) bool {
		for _, o := range order {
			a, b := rows[i].Get(o.Column.Name), rows[j].Get(o.Column.Name)
			c := compareForSort(a, b)
			if c == 0 {
				continue
			}
			if o.Desc {
				return c > 0
			}
			return c < 0
		}
		return false
	})
}

func compareForSort(a, b interp.Value) int {
	_, aEmpty := a.(interp.Empty)
	_, bEmpty := b.(interp.Empty)
	switch {
	case aEmpty && bEmpty:
		return 0
	case aEmpty:
		return -1
	case bEmpty:
		return 1
	}
	c, _ := interp.Compare(a, b)
	return c
}

func (m *MemStore) Get(_ context.Context, bg *stack.Background, key interp.Value) (*interp.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := m.find(bg, key); i >= 0 {
		return m.tables[bg.ID][i].Clone(), nil
	}
	return nil, nil
}

func (m *MemStore) find(bg *stack.Background, key interp.Value) int {
	for i, r := range m.tables[bg.ID] {
		if interp.Equal(r.Get(bg.Key), key) {
			return i
		}
	}
	return -1
}

func (m *MemStore) Put(_ context.Context, bg *stack.Background, r *interp.Record) (*interp.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stored := newRecord(bg)
	for _, f := range bg.Fields {
		stored.Set(f.Name, r.Get(f.Name))
	}
	key := stored.Get(bg.Key)
	if _, isEmpty := key.(interp.Empty); isEmpty {
		if bg.Field(bg.Key).Type != stack.Number {
			return nil, fmt.Errorf("a new %s record needs a %s before it can be saved", bg.ID, bg.Key)
		}
		next := 1.0
		for _, row := range m.tables[bg.ID] {
			if n, ok := row.Get(bg.Key).(interp.Number); ok && float64(n) >= next {
				next = float64(n) + 1
			}
		}
		stored.Set(bg.Key, interp.Number(next))
	}
	if i := m.find(bg, stored.Get(bg.Key)); i >= 0 {
		m.tables[bg.ID][i] = stored
	} else {
		m.tables[bg.ID] = append(m.tables[bg.ID], stored)
	}
	return stored.Clone(), nil
}

func (m *MemStore) Delete(_ context.Context, bg *stack.Background, key interp.Value) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := m.find(bg, key); i >= 0 {
		rows := m.tables[bg.ID]
		m.tables[bg.ID] = append(rows[:i:i], rows[i+1:]...)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Query conditions

// pred evaluates a compiled condition against one record.
type pred func(r *interp.Record) (interp.Value, error)

// compileWhere turns a `where` expression into a per-record function. Bare
// identifiers naming fields of bg are columns (grammar §5.6); every subtree
// without a column is evaluated once, up front, by eval.
//
// An empty column value behaves like SQL NULL, so results match a real
// database: arithmetic on it is empty and comparisons with it are false.
func compileWhere(x ast.Expr, bg *stack.Background, eval func(ast.Expr) (interp.Value, error)) (pred, error) {
	if !mentionsColumn(x, bg) {
		v, err := eval(x)
		if err != nil {
			return nil, err
		}
		return func(*interp.Record) (interp.Value, error) { return v, nil }, nil
	}
	switch x := x.(type) {
	case *ast.Ident:
		name := x.Name
		return func(r *interp.Record) (interp.Value, error) { return r.Get(name), nil }, nil
	case *ast.ParenExpr:
		return compileWhere(x.X, bg, eval)
	case *ast.UnaryExpr:
		inner, err := compileWhere(x.X, bg, eval)
		if err != nil {
			return nil, err
		}
		op := x.Op
		return func(r *interp.Record) (interp.Value, error) {
			v, err := inner(r)
			if err != nil {
				return nil, err
			}
			if op == ast.OpNot {
				b, ok := v.(interp.Bool)
				if !ok {
					return nil, fmt.Errorf("`not` needs true or false, got %s", v.TypeName())
				}
				return !b, nil
			}
			if _, isEmpty := v.(interp.Empty); isEmpty {
				return v, nil // like SQL NULL
			}
			n, ok := v.(interp.Number)
			if !ok {
				return nil, fmt.Errorf("cannot negate %s", v.TypeName())
			}
			return -n, nil
		}, nil
	case *ast.BinaryExpr:
		left, err := compileWhere(x.X, bg, eval)
		if err != nil {
			return nil, err
		}
		right, err := compileWhere(x.Y, bg, eval)
		if err != nil {
			return nil, err
		}
		op := x.Op
		return func(r *interp.Record) (interp.Value, error) {
			a, err := left(r)
			if err != nil {
				return nil, err
			}
			if op == ast.OpAnd || op == ast.OpOr {
				ab, ok := a.(interp.Bool)
				if !ok {
					return nil, fmt.Errorf("`%s` needs true or false, got %s", op, a.TypeName())
				}
				if bool(ab) == (op == ast.OpOr) {
					return ab, nil
				}
			}
			b, err := right(r)
			if err != nil {
				return nil, err
			}
			return binary(op, a, b)
		}, nil
	}
	return nil, fmt.Errorf("this kind of expression cannot be used with a column in a query condition")
}

func binary(op ast.Op, a, b interp.Value) (interp.Value, error) {
	switch op {
	case ast.OpAnd, ast.OpOr:
		bb, ok := b.(interp.Bool)
		if !ok {
			return nil, fmt.Errorf("`%s` needs true or false, got %s", op, b.TypeName())
		}
		return bb, nil
	case ast.OpIs:
		return interp.Bool(interp.Equal(a, b)), nil
	case ast.OpIsNot:
		return interp.Bool(!interp.Equal(a, b)), nil
	case ast.OpLt, ast.OpGt, ast.OpLe, ast.OpGe:
		if _, isEmpty := a.(interp.Empty); isEmpty {
			return interp.Bool(false), nil // like SQL NULL: never matches
		}
		if _, isEmpty := b.(interp.Empty); isEmpty {
			return interp.Bool(false), nil
		}
		c, ok := interp.Compare(a, b)
		if !ok {
			return nil, fmt.Errorf("cannot compare %s with %s", a.TypeName(), b.TypeName())
		}
		switch op {
		case ast.OpLt:
			return interp.Bool(c < 0), nil
		case ast.OpGt:
			return interp.Bool(c > 0), nil
		case ast.OpLe:
			return interp.Bool(c <= 0), nil
		}
		return interp.Bool(c >= 0), nil
	case ast.OpContains:
		return contains(a, b)
	case ast.OpIn:
		return contains(b, a)
	case ast.OpNotIn:
		v, err := contains(b, a)
		return !v, err
	case ast.OpConcat:
		return interp.Text(interp.FormatText(a) + interp.FormatText(b)), nil
	}
	// Arithmetic with an empty column value is empty, like SQL NULL.
	_, aEmpty := a.(interp.Empty)
	_, bEmpty := b.(interp.Empty)
	if aEmpty || bEmpty {
		if op == ast.OpMod {
			return nil, fmt.Errorf("`%s` cannot be used in a query condition", op)
		}
		return interp.Empty{}, nil
	}
	an, aok := a.(interp.Number)
	bn, bok := b.(interp.Number)
	if !aok || !bok {
		return nil, fmt.Errorf("`%s` needs two numbers, got %s and %s", op, a.TypeName(), b.TypeName())
	}
	switch op {
	case ast.OpAdd:
		return an + bn, nil
	case ast.OpSub:
		return an - bn, nil
	case ast.OpMul:
		return an * bn, nil
	case ast.OpDiv:
		if bn == 0 {
			return nil, fmt.Errorf("division by zero")
		}
		return an / bn, nil
	}
	return nil, fmt.Errorf("`%s` cannot be used in a query condition", op)
}

func contains(a, b interp.Value) (interp.Bool, error) {
	switch a := a.(type) {
	case interp.Text:
		s, ok := b.(interp.Text)
		if !ok {
			return false, fmt.Errorf("text can only contain text, got %s", b.TypeName())
		}
		return interp.Bool(strings.Contains(string(a), string(s))), nil
	case *interp.List:
		for _, e := range a.Elems {
			if interp.Equal(e, b) {
				return true, nil
			}
		}
		return false, nil
	case interp.Empty:
		return false, nil
	}
	return false, fmt.Errorf("`contains` needs text or a list, got %s", a.TypeName())
}

// MentionsField reports whether x refers to a field of bg as a bare
// identifier, as a query condition does; other names are script values.
func MentionsField(x ast.Expr, bg *stack.Background) bool { return mentionsColumn(x, bg) }

// mentionsColumn reports whether x refers to a field of bg as a bare identifier.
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
