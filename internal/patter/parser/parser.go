// Package parser builds a Patter syntax tree from source text.
//
// It is a hand-written recursive-descent parser whose functions mirror the
// productions in docs/patter-grammar.md §3–§6. It never stops at the first
// error: it reports at most one error per line, skips to the end of the
// statement, and carries on, so editors get a complete tree to work with.
package parser

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/lexer"
	"github.com/richardwooding/elmsley/internal/patter/token"
)

// Error is a syntax error at a source position.
type Error = lexer.Error

// ParseFile parses a .pat file. It always returns a File; if errors is
// non-empty, parts of the tree may be Bad nodes.
func ParseFile(src []byte) (*ast.File, []Error) {
	p := newParser(src)
	f := p.parseFile()
	return f, p.errors()
}

// ParseExpr parses a single expression, as used in tests and tools.
func ParseExpr(src []byte) (ast.Expr, []Error) {
	p := newParser(src)
	x := p.parseExpr()
	p.got(token.NL)
	if !p.is(token.EOF) {
		p.unexpected("end of input")
	}
	return x, p.errors()
}

type parser struct {
	lx      *lexer.Lexer
	tok     token.Token   // current token
	ahead   []token.Token // tokens after tok, filled by peek
	prevEnd token.Pos     // end of the last consumed token

	errs        []Error
	lastErrLine int

	def         *ast.Def // definition being parsed, nil at top level
	repeatDepth int

	// unclosed is set when closeBlock finds no matching `end`, so endStmt
	// leaves the current token for an enclosing construct instead of skipping it.
	unclosed bool

	depth int // current syntax tree depth; see enter
}

// maxDepth bounds the depth of the syntax tree: nested expressions, types and
// blocks, plus each operator in a flat chain such as `a + b + c`, since each
// one deepens the tree. It keeps pathological input from exhausting the
// stack here or in the tools that walk the tree.
const maxDepth = 256

// enter reserves one level of depth. If the limit is reached it reports an
// error and returns false, and the caller must not call leave.
func (p *parser) enter() bool {
	if p.depth >= maxDepth {
		p.errorAt(p.tok.Pos, "too deeply nested (more than %d levels)", maxDepth)
		return false
	}
	p.depth++
	return true
}

func (p *parser) leave() { p.depth-- }

func newParser(src []byte) *parser {
	p := &parser{lx: lexer.New(src)}
	p.tok = p.lx.Next()
	return p
}

// errors merges lexer and parser errors in source order.
func (p *parser) errors() []Error {
	all := append(append([]Error(nil), p.lx.Errors()...), p.errs...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Pos.Offset < all[j].Pos.Offset })
	return all
}

// ---------------------------------------------------------------------------
// Token handling

func (p *parser) next() {
	p.prevEnd = p.tok.End
	if len(p.ahead) > 0 {
		p.tok = p.ahead[0]
		p.ahead = p.ahead[1:]
	} else {
		p.tok = p.lx.Next()
	}
}

// peek returns the nth token after the current one (n ≥ 1).
func (p *parser) peek(n int) token.Token {
	for len(p.ahead) < n {
		p.ahead = append(p.ahead, p.lx.Next())
	}
	return p.ahead[n-1]
}

func (p *parser) is(k token.Kind) bool { return p.tok.Kind == k }

func (p *parser) isWord(w string) bool { return isWord(p.tok, w) }

func isWord(t token.Token, w string) bool { return t.Kind == token.IDENT && t.Lit == w }

func (p *parser) got(k token.Kind) bool {
	if p.is(k) {
		p.next()
		return true
	}
	return false
}

func (p *parser) expect(k token.Kind) bool {
	if p.got(k) {
		return true
	}
	p.unexpected("`" + k.String() + "`")
	return false
}

func (p *parser) expectWord(w string) bool {
	if p.isWord(w) {
		p.next()
		return true
	}
	p.unexpected("`" + w + "`")
	return false
}

func (p *parser) span(start token.Pos) ast.Span { return ast.Span{Start: start, Stop: p.prevEnd} }

// ---------------------------------------------------------------------------
// Errors and recovery

// errorAt records an error unless one was already reported on that line.
func (p *parser) errorAt(pos token.Pos, format string, args ...any) {
	if pos.Line == p.lastErrLine {
		return
	}
	p.lastErrLine = pos.Line
	p.errs = append(p.errs, Error{Pos: pos, Msg: fmt.Sprintf(format, args...)})
}

// unexpected reports that the current token is not what was wanted. ILLEGAL
// tokens were already reported by the lexer.
func (p *parser) unexpected(want string) {
	if p.is(token.ILLEGAL) {
		p.lastErrLine = p.tok.Pos.Line
		return
	}
	p.errorAt(p.tok.Pos, "expected %s, found %s", want, describe(p.tok))
}

// reserved reports a reserved word where a name was wanted, e.g. a variable
// called `each`, and suggests renaming it.
func (p *parser) reserved(want string) {
	if want == "a name" {
		want = "a handler or function name"
	}
	p.errorAt(p.tok.Pos, "`%s` is a reserved word and can't be %s; try another name", p.tok.Lit, want)
}

func describe(t token.Token) string {
	switch t.Kind {
	case token.NL:
		return "end of line"
	case token.EOF:
		return "end of file"
	case token.IDENT:
		return "`" + t.Lit + "`"
	case token.NUMBER:
		return "number " + t.Lit
	case token.STRING:
		return "string " + t.Lit
	}
	return "`" + t.Kind.String() + "`"
}

// skipLine advances to the NL ending the current statement, without consuming it.
func (p *parser) skipLine() {
	for !p.is(token.NL) && !p.is(token.EOF) {
		p.next()
	}
}

// endStmt requires the statement to end here and consumes its NL.
func (p *parser) endStmt() {
	if p.unclosed {
		p.unclosed = false
		return
	}
	if !p.is(token.NL) && !p.is(token.EOF) {
		p.unexpected("end of line")
		p.skipLine()
	}
	p.got(token.NL)
}

// ---------------------------------------------------------------------------
// Files and definitions (grammar §3)

func (p *parser) parseFile() *ast.File {
	f := &ast.File{}
	f.Start = p.tok.Pos
	seen := map[ast.DefKind]map[string]token.Pos{ast.HandlerDef: {}, ast.FunctionDef: {}}
	for !p.is(token.EOF) {
		switch p.tok.Kind {
		case token.ON, token.FUNCTION:
			d := p.parseDef()
			if prev, dup := seen[d.Kind][d.Name.Name]; dup && d.Name.Name != "" {
				p.errorAt(d.Name.Pos(), "%s %q is already defined at %s", defNoun(d.Kind), d.Name.Name, prev)
			} else {
				seen[d.Kind][d.Name.Name] = d.Name.Pos()
			}
			f.Defs = append(f.Defs, d)
		case token.NL:
			p.next()
		default:
			p.unexpected("`on` or `function`")
			p.skipLine()
			p.got(token.NL)
		}
	}
	f.Stop = p.tok.Pos
	for _, c := range p.lx.Comments() {
		f.Comments = append(f.Comments, &ast.Comment{
			Span: ast.Span{Start: c.Pos, Stop: token.Pos{Offset: c.Pos.Offset + 2 + len(c.Text), Line: c.Pos.Line, Col: c.Pos.Col + 2 + len(c.Text)}},
			Text: c.Text,
		})
	}
	return f
}

func defNoun(k ast.DefKind) string {
	if k == ast.FunctionDef {
		return "function"
	}
	return "handler"
}

func (p *parser) parseDef() *ast.Def {
	start := p.tok.Pos
	d := &ast.Def{Kind: ast.HandlerDef}
	if p.is(token.FUNCTION) {
		d.Kind = ast.FunctionDef
	}
	opener := p.tok.Lit
	p.next()
	d.Name = p.parseIdent("a name")
	if !p.is(token.NL) {
		d.Params = p.parseParams()
	}
	p.endStmt()

	p.def = d
	defer func() { p.def = nil }()
	header := fmt.Sprintf("`%s %s` at %s", opener, d.Name.Name, start)

	for {
		d.Body = append(d.Body, p.parseBlock()...)
		switch {
		case p.is(token.END) && (p.peek(1).Kind == token.IDENT || p.peek(1).Kind == token.NL):
			p.next()
			if p.is(token.IDENT) {
				if p.tok.Lit != d.Name.Name {
					p.errorAt(p.tok.Pos, "`end %s` does not match %s", p.tok.Lit, header)
				}
				p.next()
			} else {
				p.unexpected("`" + d.Name.Name + "`")
			}
			d.Span = p.span(start)
			p.endStmt()
			return d
		case p.is(token.EOF), p.is(token.ON), p.is(token.FUNCTION):
			p.errorAt(p.tok.Pos, "missing `end %s` for %s", d.Name.Name, header)
			d.Span = p.span(start)
			return d
		default:
			// A stray else, catch, or end <keyword>: report it and keep going.
			p.errorAt(p.tok.Pos, "%s", strayMessage(p.tok, p.peek(1)))
			p.skipLine()
			p.got(token.NL)
		}
	}
}

func strayMessage(t, next token.Token) string {
	switch t.Kind {
	case token.ELSE:
		return "`else` without a matching `if`"
	case token.CATCH:
		return "`catch` without a matching `try`"
	}
	switch next.Kind {
	case token.IF, token.REPEAT, token.TRY:
		return fmt.Sprintf("`end %s` without a matching `%s`", next.Kind, next.Kind)
	}
	return fmt.Sprintf("expected a name after `end`, found %s", describe(next))
}

func (p *parser) parseParams() []*ast.Param {
	var params []*ast.Param
	for {
		start := p.tok.Pos
		prm := &ast.Param{Name: p.parseIdent("a parameter name")}
		if p.got(token.COLON) {
			prm.Type = p.parseType()
		}
		prm.Span = p.span(start)
		params = append(params, prm)
		if !p.got(token.COMMA) {
			return params
		}
	}
}

func (p *parser) parseIdent(want string) *ast.Ident {
	start := p.tok.Pos
	if !p.is(token.IDENT) {
		if p.tok.Kind.IsKeyword() && want != "" {
			p.reserved(want)
		}
		p.unexpected(want)
		return &ast.Ident{Span: ast.Span{Start: start, Stop: start}}
	}
	id := &ast.Ident{Name: p.tok.Lit, Span: ast.Span{Start: start, Stop: p.tok.End}}
	p.next()
	return id
}

// parseName parses a `name`: an identifier or a reserved keyword, as allowed
// after `.`, as a label, and as a record key (grammar §2.5).
func (p *parser) parseName(want string) *ast.Ident {
	if p.tok.Kind.IsKeyword() {
		id := &ast.Ident{Name: p.tok.Lit, Span: ast.Span{Start: p.tok.Pos, Stop: p.tok.End}}
		p.next()
		return id
	}
	return p.parseIdent(want)
}

func isName(t token.Token) bool { return t.Kind == token.IDENT || t.Kind.IsKeyword() }

// ---------------------------------------------------------------------------
// Statements (grammar §4)

// parseBlock parses statements until a token that closes or continues the
// enclosing construct. ON and FUNCTION stop it too, so a missing `end` does
// not swallow the next definition.
func (p *parser) parseBlock() []ast.Stmt {
	var list []ast.Stmt
	for {
		switch p.tok.Kind {
		case token.END, token.ELSE, token.CATCH, token.EOF, token.ON, token.FUNCTION:
			return list
		case token.NL:
			p.next()
			continue
		}
		list = append(list, p.parseStmt())
		p.endStmt()
	}
}

// closeBlock consumes `end <kw>`, or reports it missing. A mismatched `end`
// is left in place for an enclosing construct to claim.
func (p *parser) closeBlock(kw token.Kind, openPos token.Pos) {
	if p.is(token.END) && p.peek(1).Kind == kw {
		p.next()
		p.next()
		return
	}
	p.errorAt(p.tok.Pos, "missing `end %s` for `%s` at %s", kw, kw, openPos)
	p.unclosed = true
}

func (p *parser) parseStmt() ast.Stmt {
	start := p.tok.Pos
	switch p.tok.Kind {
	case token.SET:
		p.next()
		if p.tok.Kind.IsKeyword() && p.peek(1).Kind == token.TO {
			p.reserved("a variable name")
		}
		s := &ast.SetStmt{Target: p.parsePostfix()}
		p.expect(token.TO)
		s.Value = p.parseExpr()
		s.Span = p.span(start)
		return s

	case token.IF, token.REPEAT, token.TRY:
		if !p.enter() {
			// Skip the header line so the block loop makes progress.
			p.skipLine()
			return &ast.BadStmt{Span: p.span(start)}
		}
		defer p.leave()
		switch p.tok.Kind {
		case token.IF:
			return p.parseIf()
		case token.REPEAT:
			return p.parseRepeat()
		default:
			return p.parseTry()
		}

	case token.EXIT, token.NEXT:
		kind := p.tok.Kind
		p.next()
		p.expect(token.REPEAT)
		if p.repeatDepth == 0 {
			p.errorAt(start, "`%s repeat` outside a `repeat` loop", kind)
		}
		if kind == token.EXIT {
			return &ast.ExitRepeatStmt{Span: p.span(start)}
		}
		return &ast.NextRepeatStmt{Span: p.span(start)}

	case token.RETURN:
		p.next()
		s := &ast.ReturnStmt{}
		if !p.is(token.NL) && !p.is(token.EOF) {
			s.Value = p.parseExpr()
			if p.def != nil && p.def.Kind == ast.HandlerDef {
				p.errorAt(start, "a handler cannot return a value; use a function")
			}
		}
		s.Span = p.span(start)
		return s

	case token.SEND:
		p.next()
		s := &ast.SendStmt{Message: p.parseIdent("a message name")}
		if p.got(token.WITH) {
			s.Args = p.parseArgList(false)
		}
		if p.got(token.TO) {
			s.Target = p.parseExpr()
		}
		s.Span = p.span(start)
		return s

	case token.PASS:
		p.next()
		if p.def != nil && p.def.Kind == ast.FunctionDef {
			p.errorAt(start, "`pass` is only valid in a handler")
		}
		return &ast.PassStmt{Span: p.span(start)}

	case token.GO:
		p.next()
		s := &ast.GoStmt{}
		switch {
		case p.got(token.TO):
			s.Dir = ast.GoTo
			s.Dest = p.parseExpr()
		case p.got(token.NEXT):
			s.Dir = ast.GoNext
		case p.isWord("previous"):
			p.next()
			s.Dir = ast.GoPrevious
		case p.isWord("first"):
			p.next()
			s.Dir = ast.GoFirst
		case p.isWord("last"):
			p.next()
			s.Dir = ast.GoLast
		default:
			p.unexpected("`to`, `next`, `previous`, `first` or `last`")
			return &ast.BadStmt{Span: p.span(start)}
		}
		s.Span = p.span(start)
		return s

	case token.SAVE:
		p.next()
		return &ast.SaveStmt{X: p.parseExpr(), Span: p.span(start)}
	case token.DELETE:
		p.next()
		return &ast.DeleteStmt{X: p.parseExpr(), Span: p.span(start)}
	case token.NOTIFY:
		p.next()
		return &ast.NotifyStmt{X: p.parseExpr(), Span: p.span(start)}
	case token.THROW:
		p.next()
		return &ast.ThrowStmt{X: p.parseExpr(), Span: p.span(start)}
	}

	if !canStartPrimary(p.tok) {
		p.unexpected("a statement")
		return &ast.BadStmt{Span: ast.Span{Start: start, Stop: start}}
	}
	x := p.parsePostfix()
	if call, ok := x.(*ast.CallExpr); ok {
		return &ast.CallStmt{Call: call, Span: p.span(start)}
	}
	if p.is(token.IS) {
		p.errorAt(start, "only calls can be used as statements; to assign, write `set … to …`")
	} else {
		p.errorAt(start, "only calls can be used as statements")
	}
	p.skipLine()
	return &ast.BadStmt{Span: p.span(start)}
}

func (p *parser) parseIf() ast.Stmt {
	start := p.tok.Pos
	p.next()
	s := &ast.IfStmt{}
	clauseStart := start
	for {
		c := &ast.IfClause{Cond: p.parseExpr()}
		p.expect(token.THEN)
		p.endStmt()
		c.Body = p.parseBlock()
		c.Span = p.span(clauseStart)
		s.Clauses = append(s.Clauses, c)

		if p.is(token.ELSE) && p.peek(1).Kind == token.IF {
			clauseStart = p.tok.Pos
			p.next()
			p.next()
			continue
		}
		if p.is(token.ELSE) {
			s.ElsePos = p.tok.Pos
			p.next()
			s.HasElse = true
			p.endStmt()
			s.Else = p.parseBlock()
		}
		break
	}
	p.closeBlock(token.IF, start)
	s.Span = p.span(start)
	return s
}

func (p *parser) parseRepeat() ast.Stmt {
	start := p.tok.Pos
	p.next()
	s := &ast.RepeatStmt{}
	switch {
	case p.got(token.FOR):
		s.Kind = ast.RepeatForEach
		p.expect(token.EACH)
		s.Var = p.parseIdent("a loop variable")
		p.expect(token.IN)
		s.X = p.parseExpr()
	case p.got(token.WHILE):
		s.Kind = ast.RepeatWhile
		s.X = p.parseExpr()
	default:
		s.Kind = ast.RepeatTimes
		s.X = p.parseExpr()
		p.expect(token.TIMES)
	}
	p.endStmt()

	p.repeatDepth++
	s.Body = p.parseBlock()
	p.repeatDepth--

	p.closeBlock(token.REPEAT, start)
	s.Span = p.span(start)
	return s
}

func (p *parser) parseTry() ast.Stmt {
	start := p.tok.Pos
	p.next()
	p.endStmt()
	s := &ast.TryStmt{Body: p.parseBlock()}
	s.CatchPos = p.tok.Pos
	if p.expect(token.CATCH) {
		s.ErrVar = p.parseIdent("an error variable name")
		p.endStmt()
		s.Catch = p.parseBlock()
	} else {
		s.ErrVar = &ast.Ident{Span: ast.Span{Start: p.tok.Pos, Stop: p.tok.Pos}}
	}
	p.closeBlock(token.TRY, start)
	s.Span = p.span(start)
	return s
}

// ---------------------------------------------------------------------------
// Expressions (grammar §5)

func (p *parser) parseExpr() ast.Expr {
	if !p.enter() {
		return &ast.BadExpr{Span: ast.Span{Start: p.tok.Pos, Stop: p.tok.Pos}}
	}
	defer p.leave()
	return p.parseOr()
}

func (p *parser) binary(op ast.Op, x, y ast.Expr) ast.Expr {
	return &ast.BinaryExpr{Op: op, X: x, Y: y, Span: ast.Span{Start: x.Pos(), Stop: y.End()}}
}

// Each operator in a chain takes one level of depth (see maxDepth), released
// when the chain is complete.

func (p *parser) parseOr() ast.Expr {
	x := p.parseAnd()
	n := 0
	defer func() { p.depth -= n }()
	for p.is(token.OR) && p.enter() {
		n++
		p.next()
		x = p.binary(ast.OpOr, x, p.parseAnd())
	}
	return x
}

func (p *parser) parseAnd() ast.Expr {
	x := p.parseNot()
	n := 0
	defer func() { p.depth -= n }()
	for p.is(token.AND) && p.enter() {
		n++
		p.next()
		x = p.binary(ast.OpAnd, x, p.parseNot())
	}
	return x
}

func (p *parser) parseNot() ast.Expr {
	if p.is(token.NOT) && p.enter() {
		defer p.leave()
		start := p.tok.Pos
		p.next()
		x := p.parseNot()
		return &ast.UnaryExpr{Op: ast.OpNot, X: x, Span: p.span(start)}
	}
	return p.parseCmp()
}

func isCmpStart(k token.Kind) bool {
	switch k {
	case token.IS, token.LT, token.GT, token.LE, token.GE, token.CONTAINS:
		return true
	}
	return false
}

func (p *parser) parseCmp() ast.Expr {
	x := p.parseConcat()
	if !isCmpStart(p.tok.Kind) {
		return x
	}
	x = p.parseCmpTail(x)
	if isCmpStart(p.tok.Kind) {
		p.errorAt(p.tok.Pos, "comparisons cannot be chained; combine them with `and`")
		x = p.parseCmpTail(x)
	}
	return x
}

var cmpOps = map[token.Kind]ast.Op{
	token.LT: ast.OpLt, token.GT: ast.OpGt, token.LE: ast.OpLe, token.GE: ast.OpGe,
	token.CONTAINS: ast.OpContains,
}

func (p *parser) parseCmpTail(x ast.Expr) ast.Expr {
	if op, ok := cmpOps[p.tok.Kind]; ok {
		p.next()
		return p.binary(op, x, p.parseConcat())
	}

	p.next() // is
	not := p.got(token.NOT)
	if p.got(token.IN) {
		op := ast.OpIn
		if not {
			op = ast.OpNotIn
		}
		return p.binary(op, x, p.parseConcat())
	}
	if (p.isWord("a") || p.isWord("an")) && canStartType(p.peek(1)) {
		p.next()
		t := p.parseType()
		return &ast.TypeTest{X: x, Not: not, Type: t, Span: ast.Span{Start: x.Pos(), Stop: t.End()}}
	}
	op := ast.OpIs
	if not {
		op = ast.OpIsNot
	}
	return p.binary(op, x, p.parseConcat())
}

func (p *parser) parseConcat() ast.Expr {
	x := p.parseAdd()
	n := 0
	defer func() { p.depth -= n }()
	for p.is(token.AMP) && p.enter() {
		n++
		p.next()
		x = p.binary(ast.OpConcat, x, p.parseAdd())
	}
	return x
}

func (p *parser) parseAdd() ast.Expr {
	x := p.parseMul()
	n := 0
	defer func() { p.depth -= n }()
	for (p.is(token.PLUS) || p.is(token.MINUS)) && p.enter() {
		n++
		op := ast.OpAdd
		if p.is(token.MINUS) {
			op = ast.OpSub
		}
		p.next()
		x = p.binary(op, x, p.parseMul())
	}
	return x
}

func (p *parser) parseMul() ast.Expr {
	x := p.parseUnary()
	n := 0
	defer func() { p.depth -= n }()
	for {
		var op ast.Op
		switch p.tok.Kind {
		case token.STAR:
			op = ast.OpMul
		case token.SLASH:
			op = ast.OpDiv
		case token.MOD:
			op = ast.OpMod
		default:
			return x
		}
		if !p.enter() {
			return x
		}
		n++
		p.next()
		x = p.binary(op, x, p.parseUnary())
	}
}

func (p *parser) parseUnary() ast.Expr {
	if p.is(token.MINUS) && p.enter() {
		defer p.leave()
		start := p.tok.Pos
		p.next()
		x := p.parseUnary()
		return &ast.UnaryExpr{Op: ast.OpNeg, X: x, Span: p.span(start)}
	}
	return p.parsePostfix()
}

func (p *parser) parsePostfix() ast.Expr {
	x := p.parsePrimary()
	n := 0
	defer func() { p.depth -= n }()
	for {
		switch p.tok.Kind {
		case token.DOT, token.LBRACK, token.LPAREN:
			if !p.enter() {
				return x
			}
			n++
		}
		switch p.tok.Kind {
		case token.DOT:
			p.next()
			name := p.parseName("a field or property name")
			x = &ast.SelectorExpr{X: x, Name: name, Span: ast.Span{Start: x.Pos(), Stop: p.prevEnd}}
		case token.LBRACK:
			p.next()
			idx := p.parseExpr()
			p.expect(token.RBRACK)
			x = &ast.IndexExpr{X: x, Index: idx, Span: ast.Span{Start: x.Pos(), Stop: p.prevEnd}}
		case token.LPAREN:
			p.next()
			var args []*ast.Arg
			if !p.is(token.RPAREN) {
				args = p.parseArgList(true)
			}
			p.expect(token.RPAREN)
			x = &ast.CallExpr{Fun: x, Args: args, Span: ast.Span{Start: x.Pos(), Stop: p.prevEnd}}
		default:
			return x
		}
	}
}

// parseArgList parses Arg { "," Arg }. In a call, a trailing comma before ")"
// is allowed.
func (p *parser) parseArgList(inCall bool) []*ast.Arg {
	var args []*ast.Arg
	named := false
	for {
		start := p.tok.Pos
		a := &ast.Arg{}
		if isName(p.tok) && p.peek(1).Kind == token.COLON {
			a.Label = p.tok.Lit
			p.next()
			p.next()
		}
		a.Value = p.parseExpr()
		a.Span = p.span(start)
		if a.Label == "" && named {
			p.errorAt(start, "positional argument after named argument")
		}
		named = named || a.Label != ""
		args = append(args, a)
		if !p.got(token.COMMA) || inCall && p.is(token.RPAREN) {
			return args
		}
	}
}

var partKinds = map[string]bool{
	"field": true, "button": true, "table": true, "chart": true, "image": true,
	"text": true, "embed": true, "audio": true, "video": true, "card": true, "background": true, "stack": true,
}

func canStartPrimary(t token.Token) bool {
	switch t.Kind {
	case token.IDENT, token.NUMBER, token.STRING, token.TRUE, token.FALSE, token.EMPTY,
		token.LBRACK, token.LBRACE, token.LPAREN, token.THE,
		token.QUERY, token.SQL, token.REQUEST, token.ASK, token.CONFIRM, token.NEW:
		return true
	}
	return false
}

func (p *parser) parsePrimary() ast.Expr {
	start := p.tok.Pos
	switch p.tok.Kind {
	case token.NUMBER:
		raw, val := p.tok.Lit, p.tok.Val
		p.next()
		v, err := strconv.ParseFloat(val, 64)
		if err != nil {
			p.errorAt(start, "number %s is out of range", raw)
		}
		return &ast.NumberLit{Raw: raw, Value: v, Span: p.span(start)}
	case token.STRING:
		return p.parseStringLit("")
	case token.TRUE, token.FALSE:
		v := p.is(token.TRUE)
		p.next()
		return &ast.BoolLit{Value: v, Span: p.span(start)}
	case token.EMPTY:
		p.next()
		return &ast.EmptyLit{Span: p.span(start)}
	case token.LBRACK:
		return p.parseList()
	case token.LBRACE:
		return p.parseRecord()
	case token.LPAREN:
		p.next()
		x := p.parseExpr()
		p.expect(token.RPAREN)
		return &ast.ParenExpr{X: x, Span: p.span(start)}
	case token.THE:
		return p.parseBuiltIn()
	case token.IDENT:
		if partKinds[p.tok.Lit] && p.peek(1).Kind == token.STRING {
			kind := p.tok.Lit
			p.next()
			name := p.tok.Val
			p.next()
			return &ast.PartRef{Kind: kind, Name: name, Span: p.span(start)}
		}
		if partKinds[p.tok.Lit] && p.peek(1).Kind == token.IDENT && p.peek(1).Lit == "named" && canStartPrimary(p.peek(2)) {
			kind := p.tok.Lit
			p.next()
			p.next()
			name := p.parsePrimary()
			return &ast.PartRef{Kind: kind, NameExpr: name, Span: p.span(start)}
		}
		return p.parseIdent("")
	case token.QUERY:
		return p.parseQuery()
	case token.SQL:
		return p.parseSQL()
	case token.REQUEST:
		return p.parseRequest()
	case token.ASK:
		return p.parseAsk()
	case token.CONFIRM:
		p.next()
		return &ast.ConfirmExpr{Prompt: p.parseExpr(), Span: p.span(start)}
	case token.NEW:
		p.next()
		p.expectWord("record")
		p.expect(token.IN)
		bg := p.parseStringLit("a background name")
		return &ast.NewRecordExpr{Background: bg, Span: p.span(start)}
	case token.ILLEGAL:
		p.unexpected("") // already reported; marks the line
		p.next()
		return &ast.BadExpr{Span: p.span(start)}
	}
	p.unexpected("an expression")
	return &ast.BadExpr{Span: ast.Span{Start: start, Stop: start}}
}

// parseStringLit parses a string literal where the grammar requires one.
// want describes it for the error message.
func (p *parser) parseStringLit(want string) *ast.StringLit {
	start := p.tok.Pos
	if !p.is(token.STRING) {
		p.unexpected(want + " (a string literal)")
		return &ast.StringLit{Span: ast.Span{Start: start, Stop: start}}
	}
	s := &ast.StringLit{Value: p.tok.Val, Span: ast.Span{Start: start, Stop: p.tok.End}}
	p.next()
	return s
}

func (p *parser) parseList() *ast.ListLit {
	start := p.tok.Pos
	p.next() // [
	l := &ast.ListLit{}
	for !p.is(token.RBRACK) && !p.is(token.EOF) {
		l.Elems = append(l.Elems, p.parseExpr())
		if !p.got(token.COMMA) {
			break
		}
	}
	p.expect(token.RBRACK)
	l.Span = p.span(start)
	return l
}

func (p *parser) parseRecord() *ast.RecordLit {
	start := p.tok.Pos
	p.next() // {
	r := &ast.RecordLit{}
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		estart := p.tok.Pos
		e := &ast.Entry{}
		if p.is(token.STRING) {
			e.Key = p.tok.Val
			p.next()
		} else {
			e.Key = p.parseName("a field name").Name
		}
		p.expect(token.COLON)
		e.Value = p.parseExpr()
		e.Span = p.span(estart)
		r.Entries = append(r.Entries, e)
		if !p.got(token.COMMA) {
			break
		}
	}
	p.expect(token.RBRACE)
	r.Span = p.span(start)
	return r
}

func (p *parser) parseBuiltIn() ast.Expr {
	start := p.tok.Pos
	p.next() // the
	var name ast.BuiltInName
	switch {
	case p.isWord("current"):
		p.next()
		switch {
		case p.isWord("record"):
			name = ast.CurrentRecord
		case p.isWord("card"):
			name = ast.CurrentCard
		case p.isWord("background"):
			name = ast.CurrentBackground
		case p.isWord("stack"):
			name = ast.CurrentStack
		default:
			p.unexpected("`record`, `card`, `background` or `stack` after `the current`")
			return &ast.BadExpr{Span: p.span(start)}
		}
	case p.isWord("user"):
		name = ast.User
	case p.isWord("date"):
		name = ast.Date
	case p.isWord("time"):
		name = ast.Time
	case p.isWord("target"):
		name = ast.Target
	default:
		p.unexpected("a built-in after `the` (`current record`, `user`, `date`, `time`, `target`, …)")
		return &ast.BadExpr{Span: p.span(start)}
	}
	p.next()
	return &ast.BuiltIn{Name: name, Span: p.span(start)}
}

// clause reports whether a query clause starting with w1 (and w2, if given)
// comes next. A clause may begin on the following line (grammar §5.6), in
// which case the NL before it is consumed.
func (p *parser) clause(w1, w2 string) bool {
	match := func(a, b token.Token) bool { return isWord(a, w1) && (w2 == "" || isWord(b, w2)) }
	if match(p.tok, p.peek(1)) {
		return true
	}
	if p.is(token.NL) && match(p.peek(1), p.peek(2)) {
		p.next()
		return true
	}
	return false
}

func (p *parser) parseQuery() ast.Expr {
	start := p.tok.Pos
	p.next() // query
	q := &ast.QueryExpr{Background: p.parseStringLit("a background name")}
	if p.clause("where", "") {
		p.next()
		q.Where = p.parseExpr()
	}
	if p.clause("order", "by") {
		p.next()
		p.next()
		for {
			istart := p.tok.Pos
			item := &ast.OrderItem{Column: p.parseIdent("a column name")}
			if p.isWord("desc") {
				item.Desc = true
				p.next()
			} else if p.isWord("asc") {
				p.next()
			}
			item.Span = p.span(istart)
			q.OrderBy = append(q.OrderBy, item)
			if !p.got(token.COMMA) {
				break
			}
		}
	}
	if p.clause("limit", "") {
		p.next()
		q.Limit = p.parseExpr()
	}
	if p.clause("offset", "") {
		p.next()
		q.Offset = p.parseExpr()
	}
	q.Span = p.span(start)
	return q
}

func (p *parser) parseSQL() ast.Expr {
	start := p.tok.Pos
	p.next() // sql
	s := &ast.SQLExpr{Query: p.parseStringLit("SQL text")}
	if p.got(token.WITH) {
		s.Args = p.parseExpr()
	}
	if p.got(token.FROM) {
		s.Source = p.parseStringLit("a source name")
	}
	s.Span = p.span(start)
	return s
}

var httpMethods = map[string]bool{"get": true, "post": true, "put": true, "patch": true}

func (p *parser) parseRequest() ast.Expr {
	start := p.tok.Pos
	p.next() // request
	r := &ast.RequestExpr{}
	switch {
	case p.is(token.IDENT) && httpMethods[p.tok.Lit], p.is(token.DELETE):
		r.Method = p.tok.Lit
		p.next()
	default:
		p.unexpected("an HTTP method (`get`, `post`, `put`, `patch` or `delete`)")
		return &ast.BadExpr{Span: p.span(start)}
	}
	r.Path = p.parseExpr()
	p.expect(token.FROM)
	r.Source = p.parseStringLit("a source name")
	if p.got(token.WITH) {
		r.Data = p.parseExpr()
	}
	r.Span = p.span(start)
	return r
}

func (p *parser) parseAsk() ast.Expr {
	start := p.tok.Pos
	p.next() // ask
	if !p.got(token.AI) {
		return &ast.AskExpr{Prompt: p.parseExpr(), Span: p.span(start)}
	}
	a := &ast.AskAIExpr{Prompt: p.parseExpr()}
	if p.got(token.WITH) {
		a.Context = p.parseExpr()
	}
	if p.got(token.AS) {
		a.As = p.parseType()
	}
	a.Span = p.span(start)
	return a
}

// ---------------------------------------------------------------------------
// Types (grammar §6)

var namedTypes = map[string]bool{
	"text": true, "number": true, "boolean": true, "date": true, "record": true, "any": true,
}

func canStartType(t token.Token) bool {
	if t.Kind == token.LBRACE {
		return true
	}
	return t.Kind == token.IDENT && (namedTypes[t.Lit] || t.Lit == "list" || t.Lit == "one")
}

func (p *parser) parseType() ast.Type {
	start := p.tok.Pos
	if !p.enter() {
		return &ast.BadType{Span: ast.Span{Start: start, Stop: start}}
	}
	defer p.leave()
	switch {
	case p.is(token.IDENT) && namedTypes[p.tok.Lit]:
		name := p.tok.Lit
		p.next()
		return &ast.NamedType{Name: name, Span: p.span(start)}

	case p.isWord("list"):
		p.next()
		p.expect(token.OF)
		elem := p.parseType()
		return &ast.ListType{Elem: elem, Span: p.span(start)}

	case p.isWord("one"):
		p.next()
		p.expect(token.OF)
		if !p.is(token.LBRACK) {
			p.unexpected("a list of options, e.g. [\"low\", \"high\"]")
			return &ast.BadType{Span: p.span(start)}
		}
		opts := p.parseList()
		for _, e := range opts.Elems {
			if !isOptionLiteral(e) {
				p.errorAt(e.Pos(), "`one of` options must be text or number literals")
				break
			}
		}
		return &ast.OneOfType{Options: opts, Span: p.span(start)}

	case p.is(token.LBRACE):
		p.next()
		s := &ast.ShapeType{}
		for !p.is(token.RBRACE) && !p.is(token.EOF) {
			fstart := p.tok.Pos
			f := &ast.ShapeField{Name: p.parseName("a field name").Name}
			p.expect(token.COLON)
			f.Type = p.parseType()
			f.Span = p.span(fstart)
			s.Fields = append(s.Fields, f)
			if !p.got(token.COMMA) {
				break
			}
		}
		if len(s.Fields) == 0 {
			p.errorAt(start, "a record shape needs at least one field")
		}
		p.expect(token.RBRACE)
		s.Span = p.span(start)
		return s
	}
	p.unexpected("a type (`text`, `number`, `boolean`, `date`, `record`, `any`, `list of …`, `one of […]` or `{…}`)")
	return &ast.BadType{Span: ast.Span{Start: start, Stop: start}}
}

func isOptionLiteral(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.StringLit, *ast.NumberLit:
		return true
	case *ast.UnaryExpr:
		_, ok := e.X.(*ast.NumberLit)
		return e.Op == ast.OpNeg && ok
	}
	return false
}
