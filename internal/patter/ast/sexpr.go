package ast

import (
	"fmt"
	"strconv"
	"strings"
)

// SExpr renders a node as a compact S-expression showing its structure, for
// tests and debugging. Parentheses in the source are not shown; the tree
// shape makes grouping explicit.
//
//	set x to 1 + 2 * 3   →   (set x (+ 1 (* 2 3)))
func SExpr(n Node) string {
	var b strings.Builder
	w := sexprWriter{&b}
	w.node(n)
	return b.String()
}

type sexprWriter struct{ b *strings.Builder }

func (w sexprWriter) s(parts ...string) {
	for _, p := range parts {
		w.b.WriteString(p)
	}
}

// list writes "(head item item …)" where items are written by fn.
func (w sexprWriter) list(head string, items ...func()) {
	w.s("(", head)
	for _, it := range items {
		w.s(" ")
		it()
	}
	w.s(")")
}

func (w sexprWriter) n(n Node) func() { return func() { w.node(n) } }

func (w sexprWriter) stmts(ss []Stmt) []func() {
	fs := make([]func(), len(ss))
	for i, s := range ss {
		fs[i] = w.n(s)
	}
	return fs
}

func (w sexprWriter) args(head string, args []*Arg) func() {
	return func() {
		fs := make([]func(), len(args))
		for i, a := range args {
			fs[i] = w.n(a)
		}
		w.list(head, fs...)
	}
}

func (w sexprWriter) opt(head string, n Node) []func() {
	if isNil(n) {
		return nil
	}
	return []func(){func() { w.list(head, w.n(n)) }}
}

// isNil reports whether n is nil. Optional *StringLit fields arrive as a
// non-nil interface holding a nil pointer, so they are checked explicitly.
func isNil(n Node) bool {
	if s, ok := n.(*StringLit); ok {
		return s == nil
	}
	return n == nil
}

func (w sexprWriter) node(n Node) {
	switch n := n.(type) {
	case nil:
		w.s("nil")

	case *File:
		fs := make([]func(), len(n.Defs))
		for i, d := range n.Defs {
			fs[i] = w.n(d)
		}
		w.list("file", fs...)
	case *Def:
		head := "on"
		if n.Kind == FunctionDef {
			head = "function"
		}
		items := []func(){w.n(n.Name)}
		if len(n.Params) > 0 {
			ps := make([]func(), len(n.Params))
			for i, p := range n.Params {
				ps[i] = w.n(p)
			}
			items = append(items, func() { w.list("params", ps...) })
		}
		w.list(head, append(items, w.stmts(n.Body)...)...)
	case *Param:
		if n.Type == nil {
			w.node(n.Name)
		} else {
			w.list(":", w.n(n.Name), w.n(n.Type))
		}

	// Statements
	case *SetStmt:
		w.list("set", w.n(n.Target), w.n(n.Value))
	case *IfStmt:
		var items []func()
		for _, c := range n.Clauses {
			c := c
			items = append(items, func() { w.list(SExpr(c.Cond), w.stmts(c.Body)...) })
		}
		if n.HasElse {
			items = append(items, func() { w.list("else", w.stmts(n.Else)...) })
		}
		w.list("if", items...)
	case *RepeatStmt:
		switch n.Kind {
		case RepeatForEach:
			w.list("repeat-each", append([]func(){w.n(n.Var), w.n(n.X)}, w.stmts(n.Body)...)...)
		case RepeatWhile:
			w.list("repeat-while", append([]func(){w.n(n.X)}, w.stmts(n.Body)...)...)
		case RepeatTimes:
			w.list("repeat-times", append([]func(){w.n(n.X)}, w.stmts(n.Body)...)...)
		}
	case *ExitRepeatStmt:
		w.s("(exit-repeat)")
	case *NextRepeatStmt:
		w.s("(next-repeat)")
	case *ReturnStmt:
		if n.Value == nil {
			w.s("(return)")
		} else {
			w.list("return", w.n(n.Value))
		}
	case *SendStmt:
		items := []func(){w.n(n.Message)}
		if len(n.Args) > 0 {
			items = append(items, w.args("with", n.Args))
		}
		items = append(items, w.opt("to", n.Target)...)
		w.list("send", items...)
	case *PassStmt:
		w.s("(pass)")
	case *GoStmt:
		if n.Dir == GoTo {
			w.list("go-to", w.n(n.Dest))
		} else {
			w.list("go", func() { w.s(n.Dir.String()) })
		}
	case *SaveStmt:
		w.list("save", w.n(n.X))
	case *DeleteStmt:
		w.list("delete", w.n(n.X))
	case *NotifyStmt:
		w.list("notify", w.n(n.X))
	case *TryStmt:
		w.list("try",
			func() { w.list("do", w.stmts(n.Body)...) },
			func() { w.list("catch", append([]func(){w.n(n.ErrVar)}, w.stmts(n.Catch)...)...) })
	case *ThrowStmt:
		w.list("throw", w.n(n.X))
	case *CallStmt:
		w.node(n.Call)
	case *BadStmt:
		w.s("BAD")

	// Expressions
	case *Ident:
		w.s(n.Name)
	case *NumberLit:
		w.s(n.Raw)
	case *StringLit:
		w.s(strconv.Quote(n.Value))
	case *BoolLit:
		w.s(strconv.FormatBool(n.Value))
	case *EmptyLit:
		w.s("empty")
	case *ListLit:
		fs := make([]func(), len(n.Elems))
		for i, e := range n.Elems {
			fs[i] = w.n(e)
		}
		w.list("list", fs...)
	case *RecordLit:
		fs := make([]func(), len(n.Entries))
		for i, e := range n.Entries {
			fs[i] = w.n(e)
		}
		w.list("record", fs...)
	case *Entry:
		w.list(n.Key+":", w.n(n.Value))
	case *ParenExpr:
		w.node(n.X)
	case *BuiltIn:
		w.s("(the ", n.Name.String(), ")")
	case *PartRef:
		if n.NameExpr != nil {
			w.list(n.Kind+" named", w.n(n.NameExpr))
			break
		}
		w.s("(", n.Kind, " ", strconv.Quote(n.Name), ")")
	case *UnaryExpr:
		w.list(n.Op.String(), w.n(n.X))
	case *BinaryExpr:
		w.list(n.Op.String(), w.n(n.X), w.n(n.Y))
	case *TypeTest:
		head := "is a"
		if n.Not {
			head = "is not a"
		}
		w.list(head, w.n(n.X), w.n(n.Type))
	case *SelectorExpr:
		w.list(".", w.n(n.X), w.n(n.Name))
	case *IndexExpr:
		w.list("index", w.n(n.X), w.n(n.Index))
	case *CallExpr:
		fs := []func(){w.n(n.Fun)}
		for _, a := range n.Args {
			fs = append(fs, w.n(a))
		}
		w.list("call", fs...)
	case *Arg:
		if n.Label == "" {
			w.node(n.Value)
		} else {
			w.list(n.Label+":", w.n(n.Value))
		}
	case *QueryExpr:
		items := []func(){w.n(n.Background)}
		items = append(items, w.opt("where", n.Where)...)
		if len(n.OrderBy) > 0 {
			fs := make([]func(), len(n.OrderBy))
			for i, o := range n.OrderBy {
				fs[i] = w.n(o)
			}
			items = append(items, func() { w.list("order-by", fs...) })
		}
		items = append(items, w.opt("limit", n.Limit)...)
		items = append(items, w.opt("offset", n.Offset)...)
		w.list("query", items...)
	case *OrderItem:
		w.s(n.Column.Name)
		if n.Desc {
			w.s(" desc")
		}
	case *SQLExpr:
		items := []func(){w.n(n.Query)}
		items = append(items, w.opt("with", n.Args)...)
		if n.Source != nil {
			items = append(items, w.opt("from", n.Source)...)
		}
		w.list("sql", items...)
	case *RequestExpr:
		items := []func(){func() { w.s(n.Method) }, w.n(n.Path), w.n(n.Source)}
		items = append(items, w.opt("with", n.Data)...)
		w.list("request", items...)
	case *AskAIExpr:
		items := []func(){w.n(n.Prompt)}
		items = append(items, w.opt("with", n.Context)...)
		items = append(items, w.opt("as", n.As)...)
		w.list("ask-ai", items...)
	case *AskExpr:
		w.list("ask", w.n(n.Prompt))
	case *ConfirmExpr:
		w.list("confirm", w.n(n.Prompt))
	case *NewRecordExpr:
		w.list("new-record", w.n(n.Background))
	case *BadExpr:
		w.s("BAD")

	// Types
	case *NamedType:
		w.s(n.Name)
	case *ListType:
		w.list("list-of", w.n(n.Elem))
	case *OneOfType:
		w.list("one-of", w.n(n.Options))
	case *ShapeType:
		fs := make([]func(), len(n.Fields))
		for i, f := range n.Fields {
			f := f
			fs[i] = func() { w.list(f.Name+":", w.n(f.Type)) }
		}
		w.list("shape", fs...)
	case *BadType:
		w.s("BAD")

	default:
		w.s(fmt.Sprintf("<%T>", n))
	}
}
