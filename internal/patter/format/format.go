// Package format prints Patter source in its one canonical style, like gofmt.
//
// Style: two-space indentation; single spaces around operators; exactly one
// blank line between definitions and at most one inside bodies. Line breaks
// the author chose are kept but normalised: a multi-line list, record, call or
// query puts one item per line, and a broken expression keeps its break,
// placed where the grammar's continuation rules allow (before `and`, `or`,
// `&`, `+`, …; after `is`, `<`, …).
//
// Comments on their own lines and at the end of lines are kept in place. A
// comment inside a multi-line expression is moved above its statement.
//
// Format re-parses its output and checks the syntax tree is unchanged, so a
// formatter bug can never silently change a program's meaning.
package format

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/patter/token"
)

// SyntaxError reports that the source did not parse, so it was not formatted.
type SyntaxError struct{ Errors []parser.Error }

func (e *SyntaxError) Error() string {
	msgs := make([]string, len(e.Errors))
	for i, err := range e.Errors {
		msgs[i] = err.Error()
	}
	return strings.Join(msgs, "\n")
}

// Source formats Patter source text.
func Source(src []byte) ([]byte, error) {
	f, errs := parser.ParseFile(src)
	if len(errs) > 0 {
		return nil, &SyntaxError{Errors: errs}
	}
	out := File(f)

	g, errs := parser.ParseFile(out)
	if len(errs) > 0 {
		return nil, fmt.Errorf("internal formatter error: output does not parse: %v", errs[0])
	}
	if ast.SExpr(f) != ast.SExpr(g) {
		return nil, errors.New("internal formatter error: output parses differently from input")
	}
	return out, nil
}

// File prints a parsed file. It does not check the result; use Source for that.
func File(f *ast.File) []byte {
	p := &printer{comments: f.Comments}
	for i, d := range f.Defs {
		if i > 0 {
			p.forceBlank = true
		}
		p.def(d)
	}
	p.leading(int(^uint(0) >> 1)) // comments after the last definition
	out := bytes.TrimLeft(p.buf.Bytes(), "\n")
	if len(out) == 0 {
		return nil
	}
	return out
}

type printer struct {
	buf      bytes.Buffer
	comments []*ast.Comment
	ci       int // next comment to print

	indent     int  // indentation level of the current statement
	lineIndent int  // indentation level of the current output line
	needIndent bool // indentation not yet written for the current line

	lastLine   int  // last source line printed
	blockStart bool // next item is the first in a block: no blank line before it
	forceBlank bool // next item must be preceded by a blank line
}

// ---------------------------------------------------------------------------
// Output

func (p *printer) write(s string) {
	if p.needIndent {
		p.buf.WriteString(strings.Repeat("  ", p.lineIndent))
		p.needIndent = false
	}
	p.buf.WriteString(s)
}

// nl starts a new output line at the given indentation level.
func (p *printer) nl(level int) {
	p.buf.WriteByte('\n')
	p.lineIndent = level
	p.needIndent = true
}

// item starts a new top-level output line for something that begins on
// source line start, keeping (at most) one blank line from the source.
func (p *printer) item(start int, allowBlank bool) {
	blank := p.forceBlank || allowBlank && !p.blockStart && p.lastLine > 0 && start > p.lastLine+1
	if blank {
		p.buf.WriteByte('\n')
	}
	p.forceBlank = false
	p.blockStart = false
	p.lineIndent = p.indent
	p.needIndent = true
}

// endLine ends an item that finished on source line `line`, attaching a
// trailing comment from that line if there is one.
func (p *printer) endLine(line int) {
	if p.ci < len(p.comments) && p.comments[p.ci].Pos().Line == line {
		p.write(" --" + strings.TrimRight(p.comments[p.ci].Text, " \t"))
		p.ci++
	}
	p.buf.WriteByte('\n')
	p.lastLine = line
}

// leading prints, each on its own line, the pending comments that start
// before source offset limit.
func (p *printer) leading(limit int) {
	for p.ci < len(p.comments) && p.comments[p.ci].Pos().Offset < limit {
		c := p.comments[p.ci]
		p.ci++
		p.item(c.Pos().Line, true)
		p.write("--" + strings.TrimRight(c.Text, " \t"))
		p.buf.WriteByte('\n')
		p.lastLine = c.Pos().Line
	}
}

// ---------------------------------------------------------------------------
// Definitions and statements

func (p *printer) def(d *ast.Def) {
	header := d.Name.End()
	if n := len(d.Params); n > 0 {
		header = d.Params[n-1].End()
	}
	p.indent = 0
	p.leading(header.Offset)
	p.item(d.Pos().Line, true)
	if d.Kind == ast.FunctionDef {
		p.write("function ")
	} else {
		p.write("on ")
	}
	p.write(d.Name.Name)
	for i, prm := range d.Params {
		if i == 0 {
			p.write(" ")
		} else {
			p.write(", ")
		}
		p.write(prm.Name.Name)
		if prm.Type != nil {
			p.write(": ")
			p.typ(prm.Type)
		}
	}
	p.endLine(header.Line)
	p.block(d.Body, d.End())
	p.closer("end "+d.Name.Name, d.End())
}

// block prints a statement list one level deeper. Comments before end are
// printed inside the block.
func (p *printer) block(stmts []ast.Stmt, end token.Pos) {
	p.indent++
	p.blockStart = true
	for _, s := range stmts {
		p.stmt(s)
	}
	p.leadingBefore(end)
	p.indent--
}

// leadingBefore prints comments that come before a closing line such as
// `end if` or `else`, at the current (inner) indentation.
func (p *printer) leadingBefore(pos token.Pos) {
	for p.ci < len(p.comments) && p.comments[p.ci].Pos().Line < pos.Line {
		p.leading(p.comments[p.ci].Pos().Offset + 1)
	}
}

// closer prints a line such as `end if` or `else` that ends at pos.
func (p *printer) closer(text string, pos token.Pos) {
	p.item(pos.Line, false)
	p.write(text)
	p.endLine(pos.Line)
}

func (p *printer) stmt(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.IfStmt:
		for i, c := range s.Clauses {
			if i == 0 {
				p.leading(c.Cond.End().Offset)
				p.item(s.Pos().Line, true)
				p.write("if ")
			} else {
				p.item(c.Pos().Line, false)
				p.write("else if ")
			}
			p.expr(c.Cond)
			p.write(" then")
			p.endLine(c.Cond.End().Line)
			p.block(c.Body, nextPos(s, i))
		}
		if s.HasElse {
			p.closer("else", s.ElsePos)
			p.block(s.Else, s.End())
		}
		p.closer("end if", s.End())

	case *ast.RepeatStmt:
		p.leading(s.X.End().Offset)
		p.item(s.Pos().Line, true)
		switch s.Kind {
		case ast.RepeatForEach:
			p.write("repeat for each " + s.Var.Name + " in ")
			p.expr(s.X)
		case ast.RepeatWhile:
			p.write("repeat while ")
			p.expr(s.X)
		case ast.RepeatTimes:
			p.write("repeat ")
			p.expr(s.X)
			p.write(" times")
		}
		p.endLine(s.X.End().Line)
		p.block(s.Body, s.End())
		p.closer("end repeat", s.End())

	case *ast.TryStmt:
		p.leading(s.Pos().Offset + 1)
		p.item(s.Pos().Line, true)
		p.write("try")
		p.endLine(s.Pos().Line)
		p.block(s.Body, s.CatchPos)
		p.closer("catch "+s.ErrVar.Name, s.ErrVar.End())
		p.block(s.Catch, s.End())
		p.closer("end try", s.End())

	default:
		// Simple statements. Comments inside a multi-line statement are
		// printed above it.
		p.leading(s.End().Offset)
		p.item(s.Pos().Line, true)
		p.simple(s)
		p.endLine(s.End().Line)
	}
}

// nextPos is where the body of if-clause i ends: the next `else if`, the
// final `else`, or `end if`.
func nextPos(s *ast.IfStmt, i int) token.Pos {
	if i+1 < len(s.Clauses) {
		return s.Clauses[i+1].Pos()
	}
	if s.HasElse {
		return s.ElsePos
	}
	return s.End()
}

func (p *printer) simple(s ast.Stmt) {
	cont := p.indent + 1
	switch s := s.(type) {
	case *ast.SetStmt:
		p.write("set ")
		p.expr(s.Target)
		p.write(" to")
		if s.Value.Pos().Line > s.Target.End().Line {
			p.nl(cont)
		} else {
			p.write(" ")
		}
		p.expr(s.Value)
	case *ast.ExitRepeatStmt:
		p.write("exit repeat")
	case *ast.NextRepeatStmt:
		p.write("next repeat")
	case *ast.ReturnStmt:
		p.write("return")
		if s.Value != nil {
			p.write(" ")
			p.expr(s.Value)
		}
	case *ast.SendStmt:
		p.write("send " + s.Message.Name)
		if len(s.Args) > 0 {
			p.write(" with ")
			for i, a := range s.Args {
				if i > 0 {
					p.write(", ")
				}
				p.arg(a)
			}
		}
		if s.Target != nil {
			p.write(" to ")
			p.expr(s.Target)
		}
	case *ast.PassStmt:
		p.write("pass")
	case *ast.GoStmt:
		if s.Dir == ast.GoTo {
			p.write("go to ")
			p.expr(s.Dest)
		} else {
			p.write("go " + s.Dir.String())
		}
	case *ast.SaveStmt:
		p.write("save ")
		p.expr(s.X)
	case *ast.DeleteStmt:
		p.write("delete ")
		p.expr(s.X)
	case *ast.NotifyStmt:
		p.write("notify ")
		p.expr(s.X)
	case *ast.ThrowStmt:
		p.write("throw ")
		p.expr(s.X)
	case *ast.CallStmt:
		p.expr(s.Call)
	}
}

// ---------------------------------------------------------------------------
// Expressions

// breaksBefore are the operators a line may start with (grammar §2.3 rule 3);
// a broken expression using any other operator breaks after it instead.
var breaksBefore = map[ast.Op]bool{
	ast.OpOr: true, ast.OpAnd: true, ast.OpConcat: true,
	ast.OpAdd: true, ast.OpSub: true, ast.OpMul: true, ast.OpDiv: true, ast.OpMod: true,
}

func (p *printer) expr(x ast.Expr) {
	cont := p.indent + 1
	switch x := x.(type) {
	case *ast.Ident:
		p.write(x.Name)
	case *ast.NumberLit:
		p.write(x.Raw)
	case *ast.StringLit:
		p.write(quote(x.Value))
	case *ast.BoolLit:
		if x.Value {
			p.write("true")
		} else {
			p.write("false")
		}
	case *ast.EmptyLit:
		p.write("empty")
	case *ast.ParenExpr:
		p.write("(")
		p.expr(x.X)
		p.write(")")
	case *ast.BuiltIn:
		p.write("the " + x.Name.String())
	case *ast.PartRef:
		if x.NameExpr != nil {
			p.write(x.Kind + " named ")
			p.expr(x.NameExpr)
			break
		}
		p.write(x.Kind + " " + quote(x.Name))

	case *ast.UnaryExpr:
		if x.Op == ast.OpNot {
			p.write("not ")
			p.expr(x.X)
			return
		}
		p.write("-")
		if startsWithMinus(x.X) {
			p.write(" ") // "--" would start a comment
		}
		p.expr(x.X)

	case *ast.BinaryExpr:
		p.expr(x.X)
		broken := x.Y.Pos().Line > x.X.End().Line
		switch {
		case !broken:
			p.write(" " + x.Op.String() + " ")
		case breaksBefore[x.Op]:
			p.nl(cont)
			p.write(x.Op.String() + " ")
		default:
			p.write(" " + x.Op.String())
			p.nl(cont)
		}
		p.expr(x.Y)

	case *ast.TypeTest:
		p.expr(x.X)
		if x.Not {
			p.write(" is not ")
		} else {
			p.write(" is ")
		}
		if nt, ok := x.Type.(*ast.NamedType); ok && nt.Name == "any" {
			p.write("an ")
		} else {
			p.write("a ")
		}
		p.typ(x.Type)

	case *ast.SelectorExpr:
		p.expr(x.X)
		p.write("." + x.Name.Name)
	case *ast.IndexExpr:
		p.expr(x.X)
		p.write("[")
		p.expr(x.Index)
		p.write("]")
	case *ast.CallExpr:
		p.expr(x.Fun)
		p.list("(", ")", x.Pos(), x.End(), len(x.Args), func(i int) { p.arg(x.Args[i]) })
	case *ast.ListLit:
		p.list("[", "]", x.Pos(), x.End(), len(x.Elems), func(i int) { p.expr(x.Elems[i]) })
	case *ast.RecordLit:
		p.list("{", "}", x.Pos(), x.End(), len(x.Entries), func(i int) {
			p.write(key(x.Entries[i].Key) + ": ")
			p.expr(x.Entries[i].Value)
		})

	case *ast.QueryExpr:
		p.write("query " + quote(x.Background.Value))
		multi := x.Pos().Line != x.End().Line
		clause := func(text string) {
			if multi {
				p.nl(cont)
			} else {
				p.write(" ")
			}
			p.write(text)
		}
		if x.Where != nil {
			clause("where ")
			p.expr(x.Where)
		}
		if len(x.OrderBy) > 0 {
			clause("order by ")
			for i, o := range x.OrderBy {
				if i > 0 {
					p.write(", ")
				}
				p.write(o.Column.Name)
				if o.Desc {
					p.write(" desc")
				}
			}
		}
		if x.Limit != nil {
			clause("limit ")
			p.expr(x.Limit)
		}
		if x.Offset != nil {
			clause("offset ")
			p.expr(x.Offset)
		}

	case *ast.SQLExpr:
		p.write("sql " + quote(x.Query.Value))
		prev := ast.Node(x.Query)
		if x.Args != nil {
			p.clause("with ", prev, x.Args, cont)
			p.expr(x.Args)
			prev = x.Args
		}
		if x.Source != nil {
			p.clause("from ", prev, x.Source, cont)
			p.write(quote(x.Source.Value))
		}

	case *ast.RequestExpr:
		p.write("request " + x.Method + " ")
		p.expr(x.Path)
		p.clause("from ", x.Path, x.Source, cont)
		p.write(quote(x.Source.Value))
		if x.Data != nil {
			p.clause("with ", x.Source, x.Data, cont)
			p.expr(x.Data)
		}

	case *ast.AskAIExpr:
		p.write("ask ai ")
		p.expr(x.Prompt)
		prev := ast.Node(x.Prompt)
		if x.Context != nil {
			p.clause("with ", prev, x.Context, cont)
			p.expr(x.Context)
			prev = x.Context
		}
		if x.As != nil {
			p.clause("as ", prev, x.As, cont)
			p.typ(x.As)
		}
	case *ast.AskExpr:
		p.prompt("ask", x.Prompt)
	case *ast.ConfirmExpr:
		p.prompt("confirm", x.Prompt)
	case *ast.NewRecordExpr:
		p.write("new record in " + quote(x.Background.Value))
	}
}

// prompt prints `ask` or `confirm` and its prompt. A parenthesised prompt is
// printed call-style, `confirm("Sure?")`, as people naturally write it.
func (p *printer) prompt(kw string, x ast.Expr) {
	p.write(kw)
	if _, ok := x.(*ast.ParenExpr); !ok {
		p.write(" ")
	}
	p.expr(x)
}

// clause writes a keyword such as `with` that introduces next, starting a
// new continuation line if the author put next on a later line than prev.
// All such keywords are leading continuation tokens.
func (p *printer) clause(kw string, prev, next ast.Node, cont int) {
	if next.Pos().Line > prev.End().Line {
		p.nl(cont)
	} else {
		p.write(" ")
	}
	p.write(kw)
}

// list prints a bracketed, comma-separated list. If it spanned several
// source lines, it prints one item per line with a trailing comma.
func (p *printer) list(open, close string, start, end token.Pos, n int, item func(int)) {
	p.write(open)
	if n == 0 {
		p.write(close)
		return
	}
	if start.Line == end.Line {
		for i := 0; i < n; i++ {
			if i > 0 {
				p.write(", ")
			}
			item(i)
		}
		p.write(close)
		return
	}
	base := p.lineIndent
	for i := 0; i < n; i++ {
		p.nl(base + 1)
		item(i)
		p.write(",")
	}
	p.nl(base)
	p.write(close)
}

func (p *printer) arg(a *ast.Arg) {
	if a.Label != "" {
		p.write(a.Label + ": ")
	}
	p.expr(a.Value)
}

func (p *printer) typ(t ast.Type) {
	switch t := t.(type) {
	case *ast.NamedType:
		p.write(t.Name)
	case *ast.ListType:
		p.write("list of ")
		p.typ(t.Elem)
	case *ast.OneOfType:
		p.write("one of [")
		for i, e := range t.Options.Elems {
			if i > 0 {
				p.write(", ")
			}
			p.expr(e)
		}
		p.write("]")
	case *ast.ShapeType:
		p.write("{")
		for i, f := range t.Fields {
			if i > 0 {
				p.write(", ")
			}
			p.write(f.Name + ": ")
			p.typ(f.Type)
		}
		p.write("}")
	}
}

// startsWithMinus reports whether x prints with a leading "-".
func startsWithMinus(x ast.Expr) bool {
	for {
		switch e := x.(type) {
		case *ast.UnaryExpr:
			return e.Op == ast.OpNeg
		case *ast.BinaryExpr:
			x = e.X
		case *ast.TypeTest:
			x = e.X
		case *ast.SelectorExpr:
			x = e.X
		case *ast.IndexExpr:
			x = e.X
		case *ast.CallExpr:
			x = e.Fun
		default:
			return false
		}
	}
}

// key prints a record key bare if it is a valid name, otherwise quoted.
func key(k string) string {
	if k == "" {
		return quote(k)
	}
	for i, r := range k {
		if !(r == '_' || r < unicode.MaxASCII && unicode.IsLetter(r) || i > 0 && r < unicode.MaxASCII && unicode.IsDigit(r)) {
			return quote(k)
		}
	}
	return k
}

// quote writes a Patter string literal for s.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f || r == 0xFFFD || !unicode.IsPrint(r) && !unicode.IsSpace(r) {
				fmt.Fprintf(&b, `\u{%X}`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
