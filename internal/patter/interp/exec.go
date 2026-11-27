package interp

import (
	"context"
	"errors"
	"math"

	"github.com/richardwooding/elmsley/internal/patter/ast"
)

// ctrl is how a statement finished.
type ctrl int

const (
	ctrlNone   ctrl = iota
	ctrlExit        // exit repeat
	ctrlNext        // next repeat
	ctrlReturn      // return
	ctrlPass        // pass
)

func (fr *frame) execBlock(ctx context.Context, stmts []ast.Stmt) (ctrl, error) {
	for _, s := range stmts {
		if err := fr.step(ctx); err != nil {
			return ctrlNone, err
		}
		c, err := fr.exec(ctx, s)
		if err != nil || c != ctrlNone {
			return c, err
		}
	}
	return ctrlNone, nil
}

func (fr *frame) exec(ctx context.Context, s ast.Stmt) (ctrl, error) {
	switch s := s.(type) {
	case *ast.SetStmt:
		v, err := fr.evalValue(ctx, s.Value)
		if err != nil {
			return ctrlNone, err
		}
		return ctrlNone, fr.assign(ctx, s.Target, v)

	case *ast.IfStmt:
		for _, c := range s.Clauses {
			ok, err := fr.evalBool(ctx, c.Cond, "`if` condition")
			if err != nil {
				return ctrlNone, err
			}
			if ok {
				return fr.execBlock(ctx, c.Body)
			}
		}
		if s.HasElse {
			return fr.execBlock(ctx, s.Else)
		}
		return ctrlNone, nil

	case *ast.RepeatStmt:
		return fr.execRepeat(ctx, s)

	case *ast.ExitRepeatStmt:
		return ctrlExit, nil
	case *ast.NextRepeatStmt:
		return ctrlNext, nil

	case *ast.ReturnStmt:
		fr.ret = Empty{}
		if s.Value != nil {
			v, err := fr.evalValue(ctx, s.Value)
			if err != nil {
				return ctrlNone, err
			}
			fr.ret = v
		}
		return ctrlReturn, nil

	case *ast.PassStmt:
		return ctrlPass, nil

	case *ast.SendStmt:
		return ctrlNone, fr.execSend(ctx, s)

	case *ast.GoStmt:
		var dest Value = Empty{}
		if s.Dest != nil {
			v, err := fr.eval(ctx, s.Dest)
			if err != nil {
				return ctrlNone, err
			}
			dest = v
		}
		return ctrlNone, fr.wrap(s.Pos(), fr.r.i.host.Go(ctx, s.Dir, dest))

	case *ast.SaveStmt, *ast.DeleteStmt:
		var x ast.Expr
		if ss, ok := s.(*ast.SaveStmt); ok {
			x = ss.X
		} else {
			x = s.(*ast.DeleteStmt).X
		}
		v, err := fr.evalValue(ctx, x)
		if err != nil {
			return ctrlNone, err
		}
		r, ok := v.(*Record)
		if !ok {
			return ctrlNone, fr.errorf(x.Pos(), "only records can be saved or deleted, got %s", v.TypeName())
		}
		if _, ok := s.(*ast.SaveStmt); ok {
			err = fr.r.i.host.Save(ctx, r)
		} else {
			err = fr.r.i.host.Delete(ctx, r)
		}
		return ctrlNone, fr.wrap(s.Pos(), err)

	case *ast.NotifyStmt:
		msg, err := fr.evalText(ctx, s.X)
		if err != nil {
			return ctrlNone, err
		}
		return ctrlNone, fr.wrap(s.Pos(), fr.r.i.host.Notify(ctx, msg))

	case *ast.TryStmt:
		c, err := fr.execBlock(ctx, s.Body)
		var pe *Error
		if err == nil || !errors.As(err, &pe) {
			return c, err
		}
		fr.vars[s.ErrVar.Name] = errorRecord(pe)
		return fr.execBlock(ctx, s.Catch)

	case *ast.ThrowStmt:
		v, err := fr.evalValue(ctx, s.X)
		if err != nil {
			return ctrlNone, err
		}
		e := fr.errorf(s.Pos(), "%s", FormatText(v))
		e.Thrown = v
		return ctrlNone, e

	case *ast.CallStmt:
		_, err := fr.evalCall(ctx, s.Call)
		return ctrlNone, err

	case *ast.BadStmt:
		return ctrlNone, fr.errorf(s.Pos(), "cannot run code with syntax errors")
	}
	return ctrlNone, fr.errorf(s.Pos(), "internal error: unknown statement %T", s)
}

// errorRecord is what `catch err` binds: {message, line} plus `value` when
// the thrown value was not text.
func errorRecord(e *Error) *Record {
	r := NewRecord().Set("message", Text(e.Msg)).Set("line", Number(e.Pos.Line))
	if e.Thrown != nil {
		if _, isText := e.Thrown.(Text); !isText {
			r.Set("value", e.Thrown)
		}
	}
	return r
}

func (fr *frame) execRepeat(ctx context.Context, s *ast.RepeatStmt) (ctrl, error) {
	// body runs one iteration and reports whether the loop should stop.
	body := func() (stop bool, c ctrl, err error) {
		c, err = fr.execBlock(ctx, s.Body)
		switch {
		case err != nil:
			return true, ctrlNone, err
		case c == ctrlExit:
			return true, ctrlNone, nil
		case c == ctrlReturn, c == ctrlPass:
			return true, c, nil
		}
		return false, ctrlNone, nil
	}

	switch s.Kind {
	case ast.RepeatForEach:
		v, err := fr.evalValue(ctx, s.X)
		if err != nil {
			return ctrlNone, err
		}
		l, ok := v.(*List)
		if !ok {
			if _, isEmpty := v.(Empty); isEmpty {
				return ctrlNone, nil
			}
			return ctrlNone, fr.errorf(s.X.Pos(), "`repeat for each` needs a list, got %s", v.TypeName())
		}
		// Iterate over a snapshot so the body may modify the list.
		for _, e := range append([]Value(nil), l.Elems...) {
			if err := fr.step(ctx); err != nil {
				return ctrlNone, err
			}
			fr.vars[s.Var.Name] = e
			if stop, c, err := body(); stop {
				return c, err
			}
		}

	case ast.RepeatWhile:
		for {
			if err := fr.step(ctx); err != nil {
				return ctrlNone, err
			}
			ok, err := fr.evalBool(ctx, s.X, "`repeat while` condition")
			if err != nil || !ok {
				return ctrlNone, err
			}
			if stop, c, err := body(); stop {
				return c, err
			}
		}

	case ast.RepeatTimes:
		v, err := fr.evalValue(ctx, s.X)
		if err != nil {
			return ctrlNone, err
		}
		n, ok := v.(Number)
		if !ok || n < 0 || float64(n) != math.Trunc(float64(n)) {
			return ctrlNone, fr.errorf(s.X.Pos(), "`repeat … times` needs a whole number of at least 0, got %s", FormatText(v))
		}
		for i := 0; i < int(n); i++ {
			if err := fr.step(ctx); err != nil {
				return ctrlNone, err
			}
			if stop, c, err := body(); stop {
				return c, err
			}
		}
	}
	return ctrlNone, nil
}

func (fr *frame) execSend(ctx context.Context, s *ast.SendStmt) error {
	var target Object
	if s.Target != nil {
		v, err := fr.eval(ctx, s.Target)
		if err != nil {
			return err
		}
		obj, ok := v.(Object)
		if !ok {
			return fr.errorf(s.Target.Pos(), "can only send to a card, background, stack or part, got %s", v.TypeName())
		}
		target = obj
	}
	var pos []Value
	var named map[string]Value
	for _, a := range s.Args {
		v, err := fr.evalValue(ctx, a.Value)
		if err != nil {
			return err
		}
		if a.Label == "" {
			pos = append(pos, v)
		} else {
			if named == nil {
				named = map[string]Value{}
			}
			named[a.Label] = v
		}
	}
	chain, err := fr.r.i.host.Chain(ctx, target)
	if err != nil {
		return fr.wrap(s.Pos(), err)
	}
	_, err = fr.r.dispatch(ctx, chain, 0, target, s.Message.Name, pos, named)
	return err
}

// assign implements `set target to v`.
func (fr *frame) assign(ctx context.Context, target ast.Expr, v Value) error {
	switch t := target.(type) {
	case *ast.Ident:
		fr.vars[t.Name] = v
		return nil

	case *ast.ParenExpr:
		return fr.assign(ctx, t.X, v)

	case *ast.PartRef:
		obj, err := fr.r.i.host.Part(ctx, t.Kind, t.Name)
		if err != nil {
			return fr.wrap(t.Pos(), err)
		}
		return fr.wrap(t.Pos(), obj.SetValue(ctx, v))

	case *ast.SelectorExpr:
		base, err := fr.eval(ctx, t.X)
		if err != nil {
			return err
		}
		switch b := base.(type) {
		case Object:
			return fr.wrap(t.Pos(), b.Set(ctx, t.Name.Name, v))
		case *Record:
			b.Set(t.Name.Name, v)
			return nil
		}
		return fr.errorf(t.Pos(), "cannot set field %q of %s", t.Name.Name, base.TypeName())

	case *ast.IndexExpr:
		base, err := fr.evalValue(ctx, t.X)
		if err != nil {
			return err
		}
		idx, err := fr.evalValue(ctx, t.Index)
		if err != nil {
			return err
		}
		switch b := base.(type) {
		case *List:
			i, err := fr.listIndex(t, b, idx)
			if err != nil {
				return err
			}
			b.Elems[i] = v
			return nil
		case *Record:
			k, ok := idx.(Text)
			if !ok {
				return fr.errorf(t.Index.Pos(), "record field names are text, got %s", idx.TypeName())
			}
			b.Set(string(k), v)
			return nil
		}
		return fr.errorf(t.Pos(), "cannot index %s", base.TypeName())
	}
	return fr.errorf(target.Pos(), "cannot assign to this expression")
}
