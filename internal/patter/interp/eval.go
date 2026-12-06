package interp

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/token"
)

// eval evaluates an expression. The result may be an Object; callers that
// need a plain value use evalValue.
func (fr *frame) eval(ctx context.Context, x ast.Expr) (Value, error) {
	switch x := x.(type) {
	case *ast.NumberLit:
		return Number(x.Value), nil
	case *ast.StringLit:
		return Text(x.Value), nil
	case *ast.BoolLit:
		return Bool(x.Value), nil
	case *ast.EmptyLit:
		return Empty{}, nil
	case *ast.ParenExpr:
		return fr.eval(ctx, x.X)

	case *ast.Ident:
		if v, ok := fr.vars[x.Name]; ok {
			return v, nil
		}
		if m := fr.r.i.modules[x.Name]; m != nil {
			return m, nil
		}
		return nil, fr.errorf(x.Pos(), "%s is not set", x.Name)

	case *ast.ListLit:
		l := &List{Elems: make([]Value, len(x.Elems))}
		for i, e := range x.Elems {
			v, err := fr.evalValue(ctx, e)
			if err != nil {
				return nil, err
			}
			l.Elems[i] = v
		}
		return l, nil

	case *ast.RecordLit:
		r := NewRecord()
		for _, e := range x.Entries {
			if r.Has(e.Key) {
				return nil, fr.errorf(e.Pos(), "field %q appears twice", e.Key)
			}
			v, err := fr.evalValue(ctx, e.Value)
			if err != nil {
				return nil, err
			}
			r.Set(e.Key, v)
		}
		return r, nil

	case *ast.BuiltIn:
		return fr.evalBuiltIn(ctx, x)

	case *ast.PartRef:
		obj, err := fr.part(ctx, x)
		if err != nil {
			return nil, err
		}
		return obj, nil

	case *ast.UnaryExpr:
		v, err := fr.evalValue(ctx, x.X)
		if err != nil {
			return nil, err
		}
		if x.Op == ast.OpNot {
			b, ok := v.(Bool)
			if !ok {
				return nil, fr.errorf(x.Pos(), "`not` needs true or false, got %s", v.TypeName())
			}
			return !b, nil
		}
		n, ok := v.(Number)
		if !ok {
			return nil, fr.errorf(x.Pos(), "cannot negate %s", v.TypeName())
		}
		return -n, nil

	case *ast.BinaryExpr:
		return fr.evalBinary(ctx, x)

	case *ast.TypeTest:
		v, err := fr.evalValue(ctx, x.X)
		if err != nil {
			return nil, err
		}
		return Bool(matches(v, x.Type) != x.Not), nil

	case *ast.SelectorExpr:
		base, err := fr.eval(ctx, x.X)
		if err != nil {
			return nil, err
		}
		return fr.selector(ctx, x, base)

	case *ast.IndexExpr:
		base, err := fr.evalValue(ctx, x.X)
		if err != nil {
			return nil, err
		}
		idx, err := fr.evalValue(ctx, x.Index)
		if err != nil {
			return nil, err
		}
		return fr.index(x, base, idx)

	case *ast.CallExpr:
		return fr.evalCall(ctx, x)

	case *ast.QueryExpr:
		return fr.evalQuery(ctx, x)

	case *ast.SQLExpr:
		var args []Value
		if x.Args != nil {
			v, err := fr.evalValue(ctx, x.Args)
			if err != nil {
				return nil, err
			}
			l, ok := v.(*List)
			if !ok {
				return nil, fr.errorf(x.Args.Pos(), "sql parameters must be a list, got %s", v.TypeName())
			}
			args = l.Elems
		}
		source := ""
		if x.Source != nil {
			source = x.Source.Value
		}
		rows, err := fr.r.i.host.SQL(ctx, x.Query.Value, args, source)
		if err != nil {
			return nil, fr.wrap(x.Pos(), err)
		}
		return rows, nil

	case *ast.RequestExpr:
		path, err := fr.evalValue(ctx, x.Path)
		if err != nil {
			return nil, err
		}
		p, ok := path.(Text)
		if !ok {
			return nil, fr.errorf(x.Path.Pos(), "request path must be text, got %s", path.TypeName())
		}
		var data Value = Empty{}
		if x.Data != nil {
			if data, err = fr.evalValue(ctx, x.Data); err != nil {
				return nil, err
			}
		}
		v, err := fr.r.i.host.Request(ctx, x.Method, string(p), x.Source.Value, data)
		return v, fr.wrap(x.Pos(), err)

	case *ast.AskAIExpr:
		prompt, err := fr.evalText(ctx, x.Prompt)
		if err != nil {
			return nil, err
		}
		var aiContext Value = Empty{}
		if x.Context != nil {
			if aiContext, err = fr.evalValue(ctx, x.Context); err != nil {
				return nil, err
			}
		}
		v, err := fr.r.i.host.AskAI(ctx, prompt, aiContext, x.As)
		if err != nil {
			return nil, fr.wrap(x.Pos(), err)
		}
		if x.As != nil && !matches(v, x.As) {
			return nil, fr.errorf(x.Pos(), "AI answer %s does not match %s", FormatText(v), ast.SExpr(x.As))
		}
		return v, nil

	case *ast.AskExpr:
		prompt, err := fr.evalText(ctx, x.Prompt)
		if err != nil {
			return nil, err
		}
		answer, ok, err := fr.r.i.host.Ask(ctx, prompt)
		if err != nil {
			return nil, fr.wrap(x.Pos(), err)
		}
		if !ok {
			return Empty{}, nil
		}
		return Text(answer), nil

	case *ast.ConfirmExpr:
		prompt, err := fr.evalText(ctx, x.Prompt)
		if err != nil {
			return nil, err
		}
		ok, err := fr.r.i.host.Confirm(ctx, prompt)
		return Bool(ok), fr.wrap(x.Pos(), err)

	case *ast.NewRecordExpr:
		r, err := fr.r.i.host.NewRecord(ctx, x.Background.Value)
		if err != nil {
			return nil, fr.wrap(x.Pos(), err)
		}
		return r, nil

	case *ast.BadExpr:
		return nil, fr.errorf(x.Pos(), "cannot run code with syntax errors")
	}
	return nil, fr.errorf(x.Pos(), "internal error: unknown expression %T", x)
}

// evalValue evaluates x in a value context: an Object stands for its value.
func (fr *frame) evalValue(ctx context.Context, x ast.Expr) (Value, error) {
	v, err := fr.eval(ctx, x)
	if err != nil {
		return nil, err
	}
	return fr.deref(ctx, x.Pos(), v)
}

func (fr *frame) deref(ctx context.Context, pos token.Pos, v Value) (Value, error) {
	obj, ok := v.(Object)
	if !ok {
		return v, nil
	}
	val, err := obj.GetValue(ctx)
	if err != nil {
		return nil, fr.wrap(pos, err)
	}
	if val == nil {
		return Empty{}, nil
	}
	return val, nil
}

func (fr *frame) evalBool(ctx context.Context, x ast.Expr, what string) (bool, error) {
	v, err := fr.evalValue(ctx, x)
	if err != nil {
		return false, err
	}
	b, ok := v.(Bool)
	if !ok {
		return false, fr.errorf(x.Pos(), "%s must be true or false, got %s", what, v.TypeName())
	}
	return bool(b), nil
}

// evalText evaluates x and converts the result to text, as for prompts.
func (fr *frame) evalText(ctx context.Context, x ast.Expr) (string, error) {
	v, err := fr.evalValue(ctx, x)
	if err != nil {
		return "", err
	}
	return FormatText(v), nil
}

func (fr *frame) evalBuiltIn(ctx context.Context, x *ast.BuiltIn) (Value, error) {
	switch x.Name {
	case ast.Date:
		// Today's calendar day where the server is. Calendar days are held
		// at UTC midnight, as dates read from data are, so they compare equal.
		y, m, d := fr.r.i.now().Date()
		return Date{T: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), DateOnly: true}, nil
	case ast.Time:
		return Date{T: fr.r.i.now()}, nil
	case ast.Target:
		if fr.target == nil {
			return Empty{}, nil
		}
		return fr.target, nil
	}
	v, err := fr.r.i.host.BuiltIn(ctx, x.Name)
	if err != nil {
		return nil, fr.wrap(x.Pos(), err)
	}
	if v == nil {
		return Empty{}, nil
	}
	return v, nil
}

func (fr *frame) evalBinary(ctx context.Context, x *ast.BinaryExpr) (Value, error) {
	switch x.Op {
	case ast.OpAnd, ast.OpOr:
		a, err := fr.evalBool(ctx, x.X, "`"+x.Op.String()+"` operand")
		if err != nil {
			return nil, err
		}
		if a == (x.Op == ast.OpOr) {
			return Bool(a), nil // short-circuit
		}
		b, err := fr.evalBool(ctx, x.Y, "`"+x.Op.String()+"` operand")
		return Bool(b), err

	case ast.OpIs, ast.OpIsNot:
		// Two objects compare by identity; otherwise objects stand for their values.
		a, err := fr.eval(ctx, x.X)
		if err != nil {
			return nil, err
		}
		b, err := fr.eval(ctx, x.Y)
		if err != nil {
			return nil, err
		}
		_, aObj := a.(Object)
		_, bObj := b.(Object)
		if !aObj || !bObj {
			if a, err = fr.deref(ctx, x.X.Pos(), a); err != nil {
				return nil, err
			}
			if b, err = fr.deref(ctx, x.Y.Pos(), b); err != nil {
				return nil, err
			}
		}
		return Bool(equal(a, b) == (x.Op == ast.OpIs)), nil
	}

	a, err := fr.evalValue(ctx, x.X)
	if err != nil {
		return nil, err
	}
	b, err := fr.evalValue(ctx, x.Y)
	if err != nil {
		return nil, err
	}

	switch x.Op {
	case ast.OpConcat:
		return Text(FormatText(a) + FormatText(b)), nil
	case ast.OpContains:
		return fr.contains(x, a, b)
	case ast.OpIn, ast.OpNotIn:
		in, err := fr.contains(x, b, a)
		if err != nil {
			return nil, err
		}
		return Bool(bool(in) == (x.Op == ast.OpIn)), nil
	case ast.OpLt, ast.OpGt, ast.OpLe, ast.OpGe:
		return fr.compare(x, a, b)
	}

	an, aok := a.(Number)
	bn, bok := b.(Number)
	if !aok || !bok {
		return nil, fr.errorf(x.Pos(), "`%s` needs two numbers, got %s and %s", x.Op, a.TypeName(), b.TypeName())
	}
	var r float64
	switch x.Op {
	case ast.OpAdd:
		r = float64(an + bn)
	case ast.OpSub:
		r = float64(an - bn)
	case ast.OpMul:
		r = float64(an * bn)
	case ast.OpDiv, ast.OpMod:
		if bn == 0 {
			return nil, fr.errorf(x.Pos(), "division by zero")
		}
		if x.Op == ast.OpDiv {
			r = float64(an / bn)
		} else {
			// Floored modulo: the result takes the sign of the divisor.
			r = float64(an) - float64(bn)*math.Floor(float64(an)/float64(bn))
		}
	}
	if math.IsInf(r, 0) || math.IsNaN(r) {
		return nil, fr.errorf(x.Pos(), "number out of range")
	}
	return Number(r), nil
}

// contains implements `a contains b`.
func (fr *frame) contains(x *ast.BinaryExpr, a, b Value) (Bool, error) {
	switch a := a.(type) {
	case Text:
		s, ok := b.(Text)
		if !ok {
			return false, fr.errorf(x.Pos(), "text can only contain text, got %s", b.TypeName())
		}
		return Bool(strings.Contains(string(a), string(s))), nil
	case *List:
		for _, e := range a.Elems {
			if equal(e, b) {
				return true, nil
			}
		}
		return false, nil
	case *Record:
		k, ok := b.(Text)
		if !ok {
			return false, fr.errorf(x.Pos(), "record field names are text, got %s", b.TypeName())
		}
		return Bool(a.Has(string(k))), nil
	case Empty:
		return false, nil
	}
	return false, fr.errorf(x.Pos(), "`%s` needs text, a list or a record, got %s", x.Op, a.TypeName())
}

func (fr *frame) compare(x *ast.BinaryExpr, a, b Value) (Value, error) {
	c, ok := Compare(a, b)
	if !ok {
		return nil, fr.cmpErr(x, a, b)
	}
	switch x.Op {
	case ast.OpLt:
		return Bool(c < 0), nil
	case ast.OpGt:
		return Bool(c > 0), nil
	case ast.OpLe:
		return Bool(c <= 0), nil
	default:
		return Bool(c >= 0), nil
	}
}

func (fr *frame) cmpErr(x *ast.BinaryExpr, a, b Value) error {
	return fr.errorf(x.Pos(), "cannot compare %s with %s", a.TypeName(), b.TypeName())
}

func (fr *frame) selector(ctx context.Context, x *ast.SelectorExpr, base Value) (Value, error) {
	name := x.Name.Name
	switch b := base.(type) {
	case Object:
		v, err := b.Get(ctx, name)
		if err != nil {
			return nil, fr.wrap(x.Pos(), err)
		}
		if v == nil {
			return Empty{}, nil
		}
		return v, nil
	case *Record:
		return b.Get(name), nil
	case Empty:
		return Empty{}, nil // a field of an absent record is absent
	case *Module:
		if f := b.Funcs[name]; f != nil {
			return f, nil
		}
		return nil, fr.errorf(x.Name.Pos(), "%s has no function %q", b.Name, name)
	case *List:
		if name == "length" {
			return Number(len(b.Elems)), nil
		}
	case Text:
		if name == "length" {
			return Number(len([]rune(string(b)))), nil
		}
	}
	return nil, fr.errorf(x.Name.Pos(), "%s has no field %q", base.TypeName(), name)
}

func (fr *frame) index(x *ast.IndexExpr, base, idx Value) (Value, error) {
	switch b := base.(type) {
	case *List:
		i, err := fr.listIndex(x, b, idx)
		if err != nil {
			return nil, err
		}
		return b.Elems[i], nil
	case *Record:
		k, ok := idx.(Text)
		if !ok {
			return nil, fr.errorf(x.Index.Pos(), "record field names are text, got %s", idx.TypeName())
		}
		return b.Get(string(k)), nil
	}
	return nil, fr.errorf(x.Pos(), "cannot index %s", base.TypeName())
}

// listIndex checks idx is a whole number within the list (0-based).
func (fr *frame) listIndex(x *ast.IndexExpr, l *List, idx Value) (int, error) {
	n, ok := idx.(Number)
	if !ok || n != Number(math.Trunc(float64(n))) {
		return 0, fr.errorf(x.Index.Pos(), "list index must be a whole number, got %s", FormatText(idx))
	}
	if n < 0 || int(n) >= len(l.Elems) {
		return 0, fr.errorf(x.Index.Pos(), "list index %s out of range (length %d)", FormatText(n), len(l.Elems))
	}
	return int(n), nil
}

func (fr *frame) evalCall(ctx context.Context, x *ast.CallExpr) (Value, error) {
	var pos []Value
	var named map[string]Value
	for _, a := range x.Args {
		v, err := fr.evalValue(ctx, a.Value)
		if err != nil {
			return nil, err
		}
		if a.Label == "" {
			pos = append(pos, v)
			continue
		}
		if named == nil {
			named = map[string]Value{}
		}
		if _, dup := named[a.Label]; dup {
			return nil, fr.errorf(a.Pos(), "argument %q given twice", a.Label)
		}
		named[a.Label] = v
	}

	if id, ok := x.Fun.(*ast.Ident); ok {
		if _, isVar := fr.vars[id.Name]; !isVar {
			return fr.callByName(ctx, x.Pos(), id.Name, pos, named)
		}
	}
	fn, err := fr.eval(ctx, x.Fun)
	if err != nil {
		return nil, err
	}
	b, ok := fn.(*Builtin)
	if !ok {
		return nil, fr.errorf(x.Fun.Pos(), "cannot call %s", fn.TypeName())
	}
	return fr.callBuiltin(ctx, x.Pos(), b, pos, named)
}

func (fr *frame) evalQuery(ctx context.Context, x *ast.QueryExpr) (Value, error) {
	q := &Query{
		Background: x.Background.Value,
		Where:      x.Where,
		OrderBy:    x.OrderBy,
		Limit:      Empty{},
		Offset:     Empty{},
		Eval:       func(e ast.Expr) (Value, error) { return fr.evalValue(ctx, e) },
	}
	var err error
	if x.Limit != nil {
		if q.Limit, err = fr.evalValue(ctx, x.Limit); err != nil {
			return nil, err
		}
	}
	if x.Offset != nil {
		if q.Offset, err = fr.evalValue(ctx, x.Offset); err != nil {
			return nil, err
		}
	}
	rows, err := fr.r.i.host.Query(ctx, q)
	if err != nil {
		return nil, fr.wrap(x.Pos(), err)
	}
	return rows, nil
}

// matches reports whether v belongs to type t (used by `is a`, typed
// parameters, and `ask ai … as`).
func matches(v Value, t ast.Type) bool {
	switch t := t.(type) {
	case *ast.NamedType:
		switch t.Name {
		case "any":
			return true
		case "text":
			_, ok := v.(Text)
			return ok
		case "number":
			_, ok := v.(Number)
			return ok
		case "boolean":
			_, ok := v.(Bool)
			return ok
		case "date":
			_, ok := v.(Date)
			return ok
		case "record":
			_, ok := v.(*Record)
			return ok
		}
	case *ast.ListType:
		l, ok := v.(*List)
		if !ok {
			return false
		}
		for _, e := range l.Elems {
			if !matches(e, t.Elem) {
				return false
			}
		}
		return true
	case *ast.OneOfType:
		for _, o := range t.Options.Elems {
			if equal(v, literalValue(o)) {
				return true
			}
		}
		return false
	case *ast.ShapeType:
		r, ok := v.(*Record)
		if !ok {
			return false
		}
		for _, f := range t.Fields {
			if !r.Has(f.Name) || !matches(r.Get(f.Name), f.Type) {
				return false
			}
		}
		return true
	}
	return false
}

// literalValue evaluates a `one of` option, which the parser guarantees is a
// text or number literal, possibly negated.
func literalValue(x ast.Expr) Value {
	switch x := x.(type) {
	case *ast.StringLit:
		return Text(x.Value)
	case *ast.NumberLit:
		return Number(x.Value)
	case *ast.UnaryExpr:
		if n, ok := literalValue(x.X).(Number); ok {
			return -n
		}
	}
	return Empty{}
}

// part finds the part, card, background or stack x refers to. A computed
// name (`button named x`) must be text, or a number, which is written as
// text: `card named 3` is the card with ID "3".
func (fr *frame) part(ctx context.Context, x *ast.PartRef) (Object, error) {
	name := x.Name
	if x.NameExpr != nil {
		v, err := fr.evalValue(ctx, x.NameExpr)
		if err != nil {
			return nil, err
		}
		switch v := v.(type) {
		case Text:
			name = string(v)
		case Number:
			name = FormatText(v)
		default:
			if v.TypeName() == "module" {
				return nil, fr.errorf(x.NameExpr.Pos(), "a %s's name must be text, got a module; put a computed name in parentheses: %s named (…)", x.Kind, x.Kind)
			}
			return nil, fr.errorf(x.NameExpr.Pos(), "a %s's name must be text, got %s", x.Kind, v.TypeName())
		}
	}
	obj, err := fr.r.i.host.Part(ctx, x.Kind, name)
	if err != nil {
		return nil, fr.wrap(x.Pos(), err)
	}
	return obj, nil
}
