// Package check finds errors in Patter scripts before they run.
//
// A script is checked against an Env describing what it can see: parts,
// backgrounds and their fields, the current record, functions along its
// message path, built-ins, modules and data sources. Any part of the Env left
// nil is unknown and not checked, so the same checker serves a lone .pat file
// and a script inside a stack.
//
// Record fields are checked through light type inference: variables holding
// `the current record`, `new record in …`, `query …` results, and loop
// variables over them carry their background's schema.
package check

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/token"
)

// Severity of a diagnostic.
type Severity int

const (
	Error Severity = iota
	Warning
)

func (s Severity) String() string {
	if s == Warning {
		return "warning"
	}
	return "error"
}

// Diagnostic is a problem found in a script.
type Diagnostic struct {
	Pos      token.Pos
	Severity Severity
	Msg      string
}

func (d Diagnostic) String() string { return fmt.Sprintf("%s: %s: %s", d.Pos, d.Severity, d.Msg) }

// Env describes what a script can see. Nil fields are unknown and unchecked.
type Env struct {
	// Parts on the script's card and background. Nil: unknown.
	Parts []Part
	// Cards and Backgrounds in the stack, for `card "…"`, `query "…"`, etc.
	// Nil: unknown.
	Cards       []Object
	Backgrounds []*Background
	// Record is the schema of `the current record`. RecordKnown false means
	// it depends on where the script runs (e.g. the stack script); Record nil
	// with RecordKnown true means there is no current record here.
	Record      *Background
	RecordKnown bool
	// Functions callable by name: the script's own and those further out on
	// its message path. Nil: only the script's own are known.
	Functions map[string]*ast.Def
	// Globals are built-in function names. Nil: not checked.
	Globals []string
	// Modules maps module names to their function names. Nil: not checked.
	Modules map[string][]string
	// Sources maps data source names to kinds (postgres, rest). Nil: unknown.
	Sources map[string]string
	// Templates are the stack's email template names, for
	// email.send(template: …). Nil: unknown.
	Templates []string
}

// Part is a part visible to a script.
type Part struct{ Kind, ID, Label string }

// Object is a card (or other named object) in the stack.
type Object struct{ ID, Name string }

// Background is a background's schema.
type Background struct {
	ID, Name string
	Bound    bool
	Fields   []Field // in declaration order
}

// Field is a background field.
type Field struct{ Name, Type string }

func (b *Background) field(name string) *Field {
	for i := range b.Fields {
		if b.Fields[i].Name == name {
			return &b.Fields[i]
		}
	}
	return nil
}

func (b *Background) fieldNames() []string {
	names := make([]string, len(b.Fields))
	for i, f := range b.Fields {
		names[i] = f.Name
	}
	return names
}

// File checks a parsed script. The file must have parsed without errors.
func File(f *ast.File, env *Env) []Diagnostic {
	c := &checker{env: env, funcs: map[string]*ast.Def{}}
	for name, d := range env.Functions {
		c.funcs[name] = d
	}
	for _, d := range f.Defs {
		if d.Kind == ast.FunctionDef {
			c.funcs[d.Name.Name] = d // the script's own functions come first
		}
	}
	for _, d := range f.Defs {
		c.def(d)
	}
	sort.SliceStable(c.diags, func(i, j int) bool { return c.diags[i].Pos.Offset < c.diags[j].Pos.Offset })
	return c.diags
}

type checker struct {
	env   *Env
	funcs map[string]*ast.Def
	diags []Diagnostic

	// Per definition.
	defined  map[string]bool // variables assigned so far, in source order
	types    map[string]typ  // inferred variable types
	kinds    map[string]kind // inferred variable kinds
	modified map[string]token.Pos
	saved    map[string]bool // saved, or passed somewhere that might save it
	current  map[string]bool // names for `the current record`: itself, and variables set only from it
}

func (c *checker) errorf(pos token.Pos, format string, args ...any) {
	c.diags = append(c.diags, Diagnostic{Pos: pos, Severity: Error, Msg: fmt.Sprintf(format, args...)})
}

func (c *checker) warnf(pos token.Pos, format string, args ...any) {
	c.diags = append(c.diags, Diagnostic{Pos: pos, Severity: Warning, Msg: fmt.Sprintf(format, args...)})
}

// ---------------------------------------------------------------------------
// Types

type typKind int

const (
	unknown typKind = iota
	recordOf
	listOf
)

// typ is what the checker knows about a value: nothing, or that it is a
// record (or list of records) of a background.
type typ struct {
	kind typKind
	bg   *Background
}

// infer returns the type of x, using the variable types found so far.
func (c *checker) infer(x ast.Expr) typ {
	switch x := x.(type) {
	case *ast.ParenExpr:
		return c.infer(x.X)
	case *ast.BuiltIn:
		if x.Name == ast.CurrentRecord && c.env.Record != nil {
			return typ{recordOf, c.env.Record}
		}
	case *ast.NewRecordExpr:
		if bg := c.background(x.Background.Value); bg != nil {
			return typ{recordOf, bg}
		}
	case *ast.QueryExpr:
		if bg := c.background(x.Background.Value); bg != nil {
			return typ{listOf, bg}
		}
	case *ast.Ident:
		return c.types[x.Name]
	case *ast.IndexExpr:
		if t := c.infer(x.X); t.kind == listOf {
			return typ{recordOf, t.bg}
		}
	}
	return typ{}
}

// inferVars computes variable types for a definition, flow-insensitively: a
// variable has a type only if every assignment to it agrees.
func (c *checker) inferVars(d *ast.Def) {
	c.types = map[string]typ{}
	conflict := map[string]bool{}
	merge := func(name string, t typ) bool {
		if conflict[name] {
			return false
		}
		old, seen := c.types[name]
		switch {
		case !seen:
			c.types[name] = t
			return t.kind != unknown
		case old != t:
			conflict[name] = true
			c.types[name] = typ{}
			return true
		}
		return false
	}
	// Iterate to a fixed point, since loop variables depend on other variables.
	for changed := true; changed; {
		changed = false
		walkStmts(d.Body, func(s ast.Stmt) {
			switch s := s.(type) {
			case *ast.SetStmt:
				if id, ok := s.Target.(*ast.Ident); ok {
					changed = merge(id.Name, c.infer(s.Value)) || changed
				}
			case *ast.RepeatStmt:
				if s.Kind == ast.RepeatForEach {
					t := c.infer(s.X)
					elem := typ{}
					if t.kind == listOf {
						elem = typ{recordOf, t.bg}
					}
					changed = merge(s.Var.Name, elem) || changed
				}
			}
		})
	}
}

// kind is what the checker knows about a value's runtime type, for the
// checks that follow from Patter never converting between types.
type kind struct {
	name     string // number, text, boolean, date, list or record; "" if unknown
	canEmpty bool   // it may be empty, or equal to it ("", [], {})
}

// kindOf returns the kind of x, using the variable kinds found so far.
func (c *checker) kindOf(x ast.Expr) kind {
	switch x := x.(type) {
	case *ast.ParenExpr:
		return c.kindOf(x.X)
	case *ast.NumberLit:
		return kind{name: "number"}
	case *ast.StringLit:
		return kind{"text", x.Value == ""}
	case *ast.BoolLit:
		return kind{name: "boolean"}
	case *ast.ListLit:
		return kind{"list", len(x.Elems) == 0}
	case *ast.RecordLit:
		return kind{"record", len(x.Entries) == 0}
	case *ast.UnaryExpr:
		if x.Op == ast.OpNot {
			return kind{name: "boolean"}
		}
		return kind{name: "number"}
	case *ast.BinaryExpr:
		switch x.Op {
		case ast.OpConcat:
			return kind{"text", true}
		case ast.OpAdd, ast.OpSub, ast.OpMul, ast.OpDiv, ast.OpMod:
			return kind{name: "number"}
		}
		return kind{name: "boolean"}
	case *ast.TypeTest, *ast.ConfirmExpr:
		return kind{name: "boolean"}
	case *ast.Ident:
		return c.kinds[x.Name]
	case *ast.BuiltIn:
		if x.Name == ast.Date || x.Name == ast.Time {
			return kind{name: "date"}
		}
	case *ast.QueryExpr:
		return kind{"list", true}
	case *ast.NewRecordExpr:
		return kind{name: "record"}
	case *ast.SelectorExpr:
		if t := c.infer(x.X); t.kind == recordOf {
			if f := t.bg.field(x.Name.Name); f != nil {
				return kind{f.Type, true} // field types are kind names
			}
			return kind{}
		}
		if k := c.kindOf(x.X); x.Name.Name == "length" && (k.name == "list" || k.name == "text") {
			return kind{name: "number"}
		}
	case *ast.CallExpr:
		if fn, ok := x.Fun.(*ast.Ident); ok && !c.defined[fn.Name] && c.funcs[fn.Name] == nil {
			switch fn.Name {
			case "length", "round":
				return kind{name: "number"}
			case "text":
				return kind{"text", true}
			case "keys":
				return kind{"list", true}
			}
		}
	}
	return kind{}
}

// paramKind is the kind an annotated parameter has. A missing argument is
// empty, so it may be empty.
func paramKind(t ast.Type) kind {
	switch t := t.(type) {
	case *ast.NamedType:
		switch t.Name {
		case "number", "text", "boolean", "date":
			return kind{t.Name, true}
		}
	case *ast.ListType:
		return kind{"list", true}
	case *ast.ShapeType:
		return kind{"record", true}
	}
	return kind{}
}

// inferKinds computes variable kinds for a definition, flow-insensitively
// like inferVars: a variable has a kind only if every assignment agrees.
func (c *checker) inferKinds(d *ast.Def) {
	c.kinds = map[string]kind{}
	conflict := map[string]bool{}
	for _, p := range d.Params {
		c.kinds[p.Name.Name] = paramKind(p.Type)
	}
	merge := func(name string, k kind) bool {
		if conflict[name] {
			return false
		}
		old, seen := c.kinds[name]
		switch {
		case !seen:
			c.kinds[name] = k
			return true
		case old.name != k.name:
			conflict[name] = true
			c.kinds[name] = kind{}
			return true
		case k.canEmpty && !old.canEmpty:
			old.canEmpty = true
			c.kinds[name] = old
			return true
		}
		return false
	}
	for changed := true; changed; {
		changed = false
		walkStmts(d.Body, func(s ast.Stmt) {
			switch s := s.(type) {
			case *ast.SetStmt:
				if id, ok := s.Target.(*ast.Ident); ok {
					changed = merge(id.Name, c.kindOf(s.Value)) || changed
				}
			case *ast.RepeatStmt:
				if s.Var != nil {
					changed = merge(s.Var.Name, kind{}) || changed
				}
			case *ast.TryStmt:
				changed = merge(s.ErrVar.Name, kind{}) || changed
			}
		})
	}
}

// noun names a kind in a message.
func noun(name string) string {
	switch name {
	case "text":
		return "text"
	case "number", "boolean", "date", "list", "record":
		return "a " + name
	}
	return name
}

// walkStmts calls fn for every statement, including nested ones.
func walkStmts(stmts []ast.Stmt, fn func(ast.Stmt)) {
	for _, s := range stmts {
		fn(s)
		switch s := s.(type) {
		case *ast.IfStmt:
			for _, cl := range s.Clauses {
				walkStmts(cl.Body, fn)
			}
			walkStmts(s.Else, fn)
		case *ast.RepeatStmt:
			walkStmts(s.Body, fn)
		case *ast.TryStmt:
			walkStmts(s.Body, fn)
			walkStmts(s.Catch, fn)
		}
	}
}

// ---------------------------------------------------------------------------
// Definitions and statements

func (c *checker) def(d *ast.Def) {
	c.defined = map[string]bool{}
	c.modified = map[string]token.Pos{}
	c.saved = map[string]bool{}
	for _, p := range d.Params {
		c.defined[p.Name.Name] = true
	}
	c.current = map[string]bool{"the current record": true}
	c.inferVars(d)
	c.inferKinds(d)
	c.stmts(d.Body)

	names := make([]string, 0, len(c.modified))
	for name := range c.modified {
		names = append(names, name)
	}
	sort.Strings(names)
	// In beforeSave, the save in progress stores changes to the record it is
	// saving, which is `the current record` there.
	inBeforeSave := d.Kind == ast.HandlerDef && d.Name.Name == "beforeSave"
	for _, name := range names {
		if inBeforeSave && c.current[name] {
			continue
		}
		if !c.saved[name] {
			c.warnf(c.modified[name], "%s is changed but never saved; add `save %s`", name, name)
		}
	}
}

func (c *checker) stmts(list []ast.Stmt) {
	for _, s := range list {
		c.stmt(s)
	}
}

func (c *checker) stmt(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.SetStmt:
		c.expr(s.Value)
		c.target(s.Target, s.Value)
	case *ast.IfStmt:
		for _, cl := range s.Clauses {
			c.expr(cl.Cond)
			c.condition(cl.Cond, "`if` condition")
			c.stmts(cl.Body)
		}
		c.stmts(s.Else)
	case *ast.RepeatStmt:
		c.expr(s.X)
		if s.Kind == ast.RepeatWhile {
			c.condition(s.X, "`repeat while` condition")
		}
		if s.Var != nil {
			c.defined[s.Var.Name] = true
		}
		c.stmts(s.Body)
	case *ast.ReturnStmt:
		if s.Value != nil {
			c.expr(s.Value)
			c.escapes(s.Value)
		}
	case *ast.SendStmt:
		for _, a := range s.Args {
			c.expr(a.Value)
			c.escapes(a.Value)
		}
		if s.Target != nil {
			c.expr(s.Target)
		}
	case *ast.GoStmt:
		if s.Dest != nil {
			c.expr(s.Dest)
		}
	case *ast.SaveStmt:
		c.expr(s.X)
		c.escapes(s.X)
	case *ast.DeleteStmt:
		c.expr(s.X)
		c.escapes(s.X)
	case *ast.NotifyStmt:
		c.expr(s.X)
	case *ast.ThrowStmt:
		c.expr(s.X)
	case *ast.TryStmt:
		c.stmts(s.Body)
		c.defined[s.ErrVar.Name] = true
		c.stmts(s.Catch)
	case *ast.CallStmt:
		c.call(s.Call) // not c.expr: its result is not used
	}
}

// recordKey names a record-valued expression for the unsaved-changes
// warning: a variable, or `the current record`.
func recordKey(x ast.Expr) string {
	switch x := x.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.BuiltIn:
		if x.Name == ast.CurrentRecord {
			return "the current record"
		}
	case *ast.ParenExpr:
		return recordKey(x.X)
	}
	return ""
}

// escapes notes that a record was saved or handed to code that might save
// it, which silences the unsaved-changes warning.
func (c *checker) escapes(x ast.Expr) {
	if k := recordKey(x); k != "" {
		c.saved[k] = true
	}
}

func (c *checker) target(t ast.Expr, value ast.Expr) {
	switch t := t.(type) {
	case *ast.Ident:
		c.defined[t.Name] = true
		c.escapes(value) // aliasing: set b to a
		if k := recordKey(value); k != "" && c.current[k] {
			c.current[t.Name] = true
		} else {
			delete(c.current, t.Name) // flow-insensitive enough: any other assignment ends it
		}
		return
	case *ast.SelectorExpr:
		c.expr(t.X)
		bt := c.infer(t.X)
		if bt.kind == recordOf {
			c.recordField(t, bt.bg)
			if f := bt.bg.field(t.Name.Name); f != nil {
				c.literalType(value, f, bt.bg)
			}
			if bt.bg.Bound {
				if k := recordKey(t.X); k != "" {
					if _, seen := c.modified[k]; !seen {
						c.modified[k] = t.Pos()
					}
				}
			}
		}
		return
	}
	c.expr(t)
}

// literalType reports assigning an obviously wrong literal to a field.
func (c *checker) literalType(x ast.Expr, f *Field, bg *Background) {
	var got string
	switch x.(type) {
	case *ast.NumberLit:
		got = "number"
	case *ast.StringLit:
		got = "text"
	case *ast.BoolLit:
		got = "boolean"
	default:
		return
	}
	if got != f.Type {
		c.errorf(x.Pos(), "field %s of %s is %s, not %s", f.Name, bg.ID, f.Type, got)
	}
}

// ---------------------------------------------------------------------------
// Expressions

func (c *checker) expr(x ast.Expr) {
	switch x := x.(type) {
	case *ast.Ident:
		c.ident(x)
	case *ast.ParenExpr:
		c.expr(x.X)
	case *ast.ListLit:
		for _, e := range x.Elems {
			c.expr(e)
		}
	case *ast.RecordLit:
		for _, e := range x.Entries {
			c.expr(e.Value)
		}
	case *ast.UnaryExpr:
		c.expr(x.X)
		if x.Op == ast.OpNot {
			c.condition(x.X, "`not` operand")
		}
	case *ast.BinaryExpr:
		c.expr(x.X)
		c.expr(x.Y)
		switch x.Op {
		case ast.OpAnd, ast.OpOr:
			what := fmt.Sprintf("`%s` operand", x.Op)
			c.condition(x.X, what)
			c.condition(x.Y, what)
		case ast.OpIs, ast.OpIsNot:
			c.equality(x)
		}
	case *ast.TypeTest:
		c.expr(x.X)
	case *ast.IndexExpr:
		c.expr(x.X)
		c.expr(x.Index)
	case *ast.SelectorExpr:
		c.selector(x)
	case *ast.CallExpr:
		c.call(x)
		c.noResult(x)
	case *ast.BuiltIn:
		if x.Name == ast.CurrentRecord && c.env.RecordKnown && c.env.Record == nil {
			c.errorf(x.Pos(), "there is no current record here; only scripts on a background bound to a data source have one")
		}
	case *ast.PartRef:
		c.partRef(x)
	case *ast.QueryExpr:
		c.query(x)
	case *ast.NewRecordExpr:
		c.boundBackground(x.Background, "new record in")
	case *ast.SQLExpr:
		if x.Args != nil {
			c.expr(x.Args)
		}
		if x.Source != nil {
			c.source(x.Source, "sql", "postgres", "sqlite")
		}
	case *ast.RequestExpr:
		c.expr(x.Path)
		c.source(x.Source, "request", "rest")
		if x.Data != nil {
			c.expr(x.Data)
		}
	case *ast.AskAIExpr:
		c.expr(x.Prompt)
		if x.Context != nil {
			c.expr(x.Context)
		}
	case *ast.AskExpr:
		c.expr(x.Prompt)
	case *ast.ConfirmExpr:
		c.expr(x.Prompt)
	}
}

func (c *checker) ident(x *ast.Ident) {
	if c.defined[x.Name] {
		return
	}
	if _, isModule := c.env.Modules[x.Name]; isModule {
		return
	}
	c.errorf(x.Pos(), "%s is not set", x.Name)
}

func (c *checker) selector(x *ast.SelectorExpr) {
	// module.function: check against known modules. If modules are unknown,
	// an unset name before a dot may be one, so it is not reported.
	if id, ok := x.X.(*ast.Ident); ok && !c.defined[id.Name] {
		if c.env.Modules == nil {
			return
		}
		if funcs, isModule := c.env.Modules[id.Name]; isModule {
			if !contains(funcs, x.Name.Name) {
				msg := fmt.Sprintf("%s has no function %q", id.Name, x.Name.Name)
				if s := suggest(x.Name.Name, funcs); s != "" {
					msg += fmt.Sprintf("; did you mean %q?", s)
				}
				c.errorf(x.Name.Pos(), "%s", msg)
			}
			return
		}
	}
	c.expr(x.X)
	if t := c.infer(x.X); t.kind == recordOf {
		c.recordField(x, t.bg)
	}
}

// recordField reports a field the background does not have.
func (c *checker) recordField(x *ast.SelectorExpr, bg *Background) {
	name := x.Name.Name
	if bg.field(name) != nil {
		return
	}
	msg := fmt.Sprintf("%s has no field %q", bg.ID, name)
	if s := suggest(name, bg.fieldNames()); s != "" {
		msg += fmt.Sprintf("; did you mean %s?", s)
	}
	c.errorf(x.Name.Pos(), "%s", msg)
}

func (c *checker) call(x *ast.CallExpr) {
	for _, a := range x.Args {
		c.expr(a.Value)
		c.escapes(a.Value)
	}
	switch fn := x.Fun.(type) {
	case *ast.Ident:
		if c.defined[fn.Name] {
			c.expr(fn) // calling a variable fails at runtime, but it is defined
			return
		}
		if def := c.funcs[fn.Name]; def != nil {
			c.arguments(x, def)
			return
		}
		if c.env.Globals != nil && !contains(c.env.Globals, fn.Name) {
			c.errorf(fn.Pos(), "unknown function %q", fn.Name)
		}
	default:
		c.expr(x.Fun)
		c.emailTemplate(x)
	}
}

// emailTemplate checks the template named in email.send(template: "…").
func (c *checker) emailTemplate(x *ast.CallExpr) {
	sel, ok := x.Fun.(*ast.SelectorExpr)
	if !ok || sel.Name.Name != "send" || c.env.Templates == nil {
		return
	}
	if mod, ok := sel.X.(*ast.Ident); !ok || mod.Name != "email" || c.defined["email"] {
		return
	}
	for _, a := range x.Args {
		lit, ok := a.Value.(*ast.StringLit)
		if a.Label != "template" || !ok || contains(c.env.Templates, lit.Value) {
			continue
		}
		msg := fmt.Sprintf("there is no email template %q (emails/%s.yaml)", lit.Value, lit.Value)
		if s := suggest(lit.Value, c.env.Templates); s != "" {
			msg += fmt.Sprintf("; did you mean %q?", s)
		}
		c.errorf(lit.Pos(), "%s", msg)
	}
}

// arguments checks a call against a user function's parameters.
func (c *checker) arguments(x *ast.CallExpr, def *ast.Def) {
	params := map[string]int{}
	for i, p := range def.Params {
		params[p.Name.Name] = i
	}
	positional := 0
	for _, a := range x.Args {
		if a.Label == "" {
			positional++
			continue
		}
		i, ok := params[a.Label]
		switch {
		case !ok:
			c.errorf(a.Pos(), "%s has no parameter named %q", def.Name.Name, a.Label)
		case i < positional:
			c.errorf(a.Pos(), "%s: parameter %q is also given by position", def.Name.Name, a.Label)
		}
	}
	if positional > len(def.Params) {
		c.errorf(x.Pos(), "%s takes %d argument(s), got %d", def.Name.Name, len(def.Params), positional)
	}
}

func (c *checker) partRef(x *ast.PartRef) {
	if x.NameExpr != nil {
		// named takes one primary, so `card named random.pick(names)` names
		// the card with the module itself, then calls pick on the card.
		if id, ok := x.NameExpr.(*ast.Ident); ok && !c.defined[id.Name] {
			if _, isModule := c.env.Modules[id.Name]; isModule {
				c.errorf(id.Pos(), "%s is a module, not a name; put a computed name in parentheses: %s named (%s.…)", id.Name, x.Kind, id.Name)
				return
			}
		}
		c.expr(x.NameExpr)
		k := c.kindOf(x.NameExpr)
		if k.name != "" && k.name != "text" && k.name != "number" {
			c.errorf(x.NameExpr.Pos(), "a %s's name must be text, not a %s", x.Kind, k.name)
			return
		}
		// A name computed at run time can't be checked; a constant one can.
		name := x.NameExpr
		for {
			p, ok := name.(*ast.ParenExpr)
			if !ok {
				break
			}
			name = p.X
		}
		lit, ok := name.(*ast.StringLit)
		if !ok {
			return
		}
		x = &ast.PartRef{Span: x.Span, Kind: x.Kind, Name: lit.Value}
	}
	switch x.Kind {
	case "card":
		if c.env.Cards != nil && !c.hasObject(c.env.Cards, x.Name) {
			msg := fmt.Sprintf("no card %q in this stack", x.Name)
			var names []string
			for _, o := range c.env.Cards {
				names = append(names, o.Name, o.ID)
			}
			if s := suggest(x.Name, names); s != "" {
				msg += fmt.Sprintf("; did you mean %q?", s)
			}
			c.errorf(x.Pos(), "%s", msg)
		}
		return
	case "background":
		if c.env.Backgrounds != nil && c.backgroundByName(x.Name) == nil {
			c.errorf(x.Pos(), "no background %q in this stack", x.Name)
		}
		return
	case "stack":
		return
	}
	if c.env.Parts == nil {
		return
	}
	var labels []string
	for _, p := range c.env.Parts {
		if p.Kind != x.Kind {
			continue
		}
		if p.Label == x.Name || p.ID == x.Name {
			return
		}
		if p.Label != "" {
			labels = append(labels, p.Label)
		}
	}
	msg := fmt.Sprintf("no %s %q on this card or background", x.Kind, x.Name)
	if s := suggest(x.Name, labels); s != "" {
		msg += fmt.Sprintf("; did you mean %q?", s)
	}
	c.errorf(x.Pos(), "%s", msg)
}

func (c *checker) query(x *ast.QueryExpr) {
	bg := c.boundBackground(x.Background, "query")
	if x.Where != nil {
		c.where(x.Where, bg, map[string]bool{})
	}
	for _, o := range x.OrderBy {
		if bg != nil && bg.field(o.Column.Name) == nil {
			c.errorf(o.Column.Pos(), "%s has no field %q to order by", bg.ID, o.Column.Name)
		}
	}
	if x.Limit != nil {
		c.expr(x.Limit)
	}
	if x.Offset != nil {
		c.expr(x.Offset)
	}
}

// where checks a query condition, in which bare identifiers name columns
// (grammar §5.6). If the background is unknown, identifiers are not checked.
// reported holds names already reported as ambiguous in this query.
func (c *checker) where(x ast.Expr, bg *Background, reported map[string]bool) {
	switch x := x.(type) {
	case *ast.Ident:
		if bg == nil {
			return
		}
		isColumn := bg.field(x.Name) != nil
		switch {
		case isColumn && c.defined[x.Name]:
			if !reported[x.Name] {
				c.errorf(x.Pos(), "%s is both a field of %s and a variable; rename the variable", x.Name, bg.ID)
				reported[x.Name] = true
			}
		case !isColumn:
			c.ident(x)
		}
	case *ast.BinaryExpr:
		c.where(x.X, bg, reported)
		c.where(x.Y, bg, reported)
	case *ast.UnaryExpr:
		c.where(x.X, bg, reported)
	case *ast.ParenExpr:
		c.where(x.X, bg, reported)
	default:
		c.expr(x)
	}
}

// boundBackground checks a background named in `query` or `new record in`
// exists and is bound, and returns its schema.
func (c *checker) boundBackground(name *ast.StringLit, what string) *Background {
	if c.env.Backgrounds == nil {
		return nil
	}
	bg := c.background(name.Value)
	switch {
	case bg == nil:
		msg := fmt.Sprintf("no background %q in this stack", name.Value)
		var ids []string
		for _, b := range c.env.Backgrounds {
			ids = append(ids, b.ID)
		}
		if s := suggest(name.Value, ids); s != "" {
			msg += fmt.Sprintf("; did you mean %q?", s)
		}
		c.errorf(name.Pos(), "%s", msg)
	case !bg.Bound:
		c.errorf(name.Pos(), "`%s` needs a background bound to a data source; %s is not", what, bg.ID)
		return nil
	}
	return bg
}

func (c *checker) source(name *ast.StringLit, what string, kinds ...string) {
	if c.env.Sources == nil {
		return
	}
	got, ok := c.env.Sources[name.Value]
	switch {
	case !ok:
		c.errorf(name.Pos(), "no data source %q in this stack", name.Value)
	case !slices.Contains(kinds, got):
		c.errorf(name.Pos(), "`%s` needs a %s source; %s is %s", what, strings.Join(kinds, " or "), name.Value, got)
	}
}

// background finds a background by ID (as used in `query` and `new record`).
func (c *checker) background(id string) *Background {
	for _, b := range c.env.Backgrounds {
		if b.ID == id {
			return b
		}
	}
	return nil
}

// backgroundByName finds a background by ID or display name (as in
// `background "…"`).
func (c *checker) backgroundByName(name string) *Background {
	for _, b := range c.env.Backgrounds {
		if b.ID == name || b.Name == name {
			return b
		}
	}
	return nil
}

func (c *checker) hasObject(objs []Object, name string) bool {
	for _, o := range objs {
		if o.ID == name || o.Name == name {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// condition reports a value that must be true or false but is known to be
// something else: Patter has no truthiness.
func (c *checker) condition(x ast.Expr, what string) {
	if k := c.kindOf(x); k.name != "" && k.name != "boolean" {
		c.errorf(x.Pos(), "%s must be true or false, not %s", what, noun(k.name))
	}
}

// equality reports `is` or `is not` between values of different kinds:
// `is` never converts, so the result is fixed. Values of different kinds
// are equal only when both are empty (or "", [] or {}).
func (c *checker) equality(x *ast.BinaryExpr) {
	a, b := c.kindOf(x.X), c.kindOf(x.Y)
	if a.name == "" || b.name == "" || a.name == b.name || a.canEmpty && b.canEmpty {
		return
	}
	result := "false"
	if x.Op == ast.OpIsNot {
		result = "true"
	}
	c.warnf(x.Pos(), "%s is never equal to %s, so this is always %s", noun(a.name), noun(b.name), result)
}

// noResult reports using the result of a call that returns nothing.
func (c *checker) noResult(x *ast.CallExpr) {
	fn, ok := x.Fun.(*ast.Ident)
	if !ok || c.defined[fn.Name] {
		return
	}
	if def := c.funcs[fn.Name]; def != nil {
		if !returnsValue(def) {
			c.warnf(fn.Pos(), "%s returns nothing, since it has no `return` with a value", fn.Name)
		}
		return
	}
	if fn.Name == "append" {
		c.warnf(fn.Pos(), "append adds to the list in place and returns nothing; call it on its own line")
	}
}

// returnsValue reports whether a function has a `return` with a value.
func returnsValue(d *ast.Def) bool {
	found := false
	walkStmts(d.Body, func(s ast.Stmt) {
		if r, ok := s.(*ast.ReturnStmt); ok && r.Value != nil {
			found = true
		}
	})
	return found
}
