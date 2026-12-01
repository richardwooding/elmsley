// Package stackcheck checks every script in a stack against the stack: the
// parts each script can see, the schema of its current record, the functions
// along its message path, and the stack's backgrounds and data sources.
package stackcheck

import (
	"fmt"
	"path/filepath"
	"sort"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/patter/stdlib"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Diagnostic is a problem in one of a stack's scripts.
type Diagnostic struct {
	File string // path including the stack directory
	check.Diagnostic
}

func (d Diagnostic) String() string {
	return fmt.Sprintf("%s:%s: %s: %s", d.File, d.Pos, d.Severity, d.Msg)
}

// Stack checks all scripts in s, which should have loaded without errors.
// Syntax errors are reported as diagnostics too.
func Stack(s *stack.Stack) []Diagnostic {
	c := &stackChecker{s: s, files: map[*stack.Script]*ast.File{}}
	c.parseAll()
	c.buildShared()

	c.check(s.Script, check.Env{RecordKnown: false}, s.Chain("", "", ""))
	for _, b := range s.Backgrounds {
		env := check.Env{Parts: parts(b.Parts), RecordKnown: true}
		if b.IsBound() {
			env.Record = c.schema(b.ID)
		}
		c.check(b.Script, env, s.Chain(b.ID, "", ""))
		for _, p := range b.Parts {
			c.check(p.Script, env, s.Chain(b.ID, "", p.ID))
		}
	}
	for _, cd := range s.Cards {
		scope := cd.Parts
		if bg := s.Background(cd.Background); bg != nil {
			scope = append(append([]*stack.Part(nil), bg.Parts...), cd.Parts...)
		}
		env := check.Env{Parts: parts(scope), RecordKnown: true} // cards never have records
		c.check(cd.Script, env, s.Chain("", cd.ID, ""))
		for _, p := range cd.Parts {
			c.check(p.Script, env, s.Chain("", cd.ID, p.ID))
		}
	}

	sort.SliceStable(c.diags, func(i, j int) bool {
		if c.diags[i].File != c.diags[j].File {
			return c.diags[i].File < c.diags[j].File
		}
		return c.diags[i].Pos.Offset < c.diags[j].Pos.Offset
	})
	return c.diags
}

type stackChecker struct {
	s     *stack.Stack
	files map[*stack.Script]*ast.File // nil entry: did not parse
	diags []Diagnostic

	backgrounds []*check.Background
	cards       []check.Object
	sources     map[string]string
	templates   []string
}

func (c *stackChecker) path(sc *stack.Script) string { return filepath.Join(c.s.Dir, sc.Path) }

// parseAll parses every script once, reporting syntax errors.
func (c *stackChecker) parseAll() {
	var all []*stack.Script
	add := func(sc *stack.Script) {
		if sc != nil {
			all = append(all, sc)
		}
	}
	add(c.s.Script)
	for _, b := range c.s.Backgrounds {
		add(b.Script)
		for _, p := range b.Parts {
			add(p.Script)
		}
	}
	for _, cd := range c.s.Cards {
		add(cd.Script)
		for _, p := range cd.Parts {
			add(p.Script)
		}
	}
	for _, sc := range all {
		f, errs := parser.ParseFile(sc.Source)
		for _, e := range errs {
			c.diags = append(c.diags, Diagnostic{File: c.path(sc), Diagnostic: check.Diagnostic{Pos: e.Pos, Severity: check.Error, Msg: e.Msg}})
		}
		if len(errs) == 0 {
			c.files[sc] = f
		} else {
			c.files[sc] = nil
		}
	}
}

// buildShared converts the stack's backgrounds, cards and sources for the checker.
func (c *stackChecker) buildShared() {
	for _, b := range c.s.Backgrounds {
		cb := &check.Background{ID: b.ID, Name: b.Name, Bound: b.IsBound()}
		for _, f := range b.Fields {
			cb.Fields = append(cb.Fields, check.Field{Name: f.Name, Type: f.Type})
		}
		c.backgrounds = append(c.backgrounds, cb)
	}
	c.cards = []check.Object{}
	for _, cd := range c.s.Cards {
		c.cards = append(c.cards, check.Object{ID: cd.ID, Name: cd.Name})
	}
	c.templates = []string{}
	for _, e := range c.s.Emails {
		c.templates = append(c.templates, e.Name)
	}
	c.sources = map[string]string{}
	for name, src := range c.s.Sources {
		c.sources[name] = src.Kind
	}
}

func (c *stackChecker) schema(id string) *check.Background {
	for _, b := range c.backgrounds {
		if b.ID == id {
			return b
		}
	}
	return nil
}

// check checks one script. chain is its message path, innermost (the
// script itself) first.
func (c *stackChecker) check(sc *stack.Script, env check.Env, chain []*stack.Script) {
	if sc == nil {
		return
	}
	f := c.files[sc]
	if f == nil {
		return // syntax errors already reported
	}
	env.Backgrounds = c.backgrounds
	env.Cards = c.cards
	env.Sources = c.sources
	env.Globals = interp.CoreBuiltins()
	env.Modules = stdlib.Names()
	env.Templates = c.templates
	// Functions further out on the path; nearer scripts take precedence.
	env.Functions = map[string]*ast.Def{}
	for i := len(chain) - 1; i >= 0; i-- {
		if chain[i] == sc || c.files[chain[i]] == nil {
			continue
		}
		for _, d := range c.files[chain[i]].Defs {
			if d.Kind == ast.FunctionDef {
				env.Functions[d.Name.Name] = d
			}
		}
	}
	for _, d := range check.File(f, &env) {
		c.diags = append(c.diags, Diagnostic{File: c.path(sc), Diagnostic: d})
	}
}

func parts(ps []*stack.Part) []check.Part {
	out := []check.Part{}
	for _, p := range ps {
		out = append(out, check.Part{Kind: p.Kind, ID: p.ID, Label: p.Label})
	}
	return out
}
