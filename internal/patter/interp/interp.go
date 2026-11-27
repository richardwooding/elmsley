// Package interp runs Patter syntax trees.
//
// It is a tree-walking interpreter (DESIGN.md §4.5). Message dispatch follows
// HyperCard: a message travels along a chain of scripts, innermost first,
// until a handler takes it; `pass` hands it on to the next script.
// Everything outside pure computation goes through a Host.
//
// Runtime semantics not fixed by the grammar are recorded in
// docs/patter-semantics.md.
package interp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/token"
)

// Script is a parsed .pat file attached to an object (a part, card,
// background or stack).
type Script struct {
	Name     string // for error messages, e.g. "background Refund Request"
	handlers map[string]*ast.Def
	funcs    map[string]*ast.Def
}

// NewScript indexes a parsed file's handlers and functions. The file should
// have parsed without errors.
func NewScript(name string, f *ast.File) *Script {
	s := &Script{Name: name, handlers: map[string]*ast.Def{}, funcs: map[string]*ast.Def{}}
	for _, d := range f.Defs {
		if d.Kind == ast.FunctionDef {
			s.funcs[d.Name.Name] = d
		} else {
			s.handlers[d.Name.Name] = d
		}
	}
	return s
}

// HasHandler reports whether the script handles message name.
func (s *Script) HasHandler(name string) bool { return s.handlers[name] != nil }

// HasFunction reports whether the script defines function name.
func (s *Script) HasFunction(name string) bool { return s.funcs[name] != nil }

// Options configures an Interp. Zero values select the defaults.
type Options struct {
	Host     Host             // defaults to BaseHost
	Now      func() time.Time // defaults to time.Now
	MaxSteps int              // statements and loop iterations per Dispatch/Call; default 1,000,000
	MaxDepth int              // nested handler/function calls; default 100

	// Globals are extra functions callable by bare name. They take
	// precedence over the core builtins.
	Globals map[string]*Builtin
	// Modules are namespaces such as `email`, used as `email.send(…)`.
	Modules map[string]*Module
}

// Interp runs scripts. It holds no per-run state and is safe for
// concurrent use if its Host is.
type Interp struct {
	host     Host
	now      func() time.Time
	maxSteps int
	maxDepth int
	globals  map[string]*Builtin
	modules  map[string]*Module
}

// New returns an interpreter configured by opts.
func New(opts Options) *Interp {
	i := &Interp{
		host:     opts.Host,
		now:      opts.Now,
		maxSteps: opts.MaxSteps,
		maxDepth: opts.MaxDepth,
		globals:  map[string]*Builtin{},
		modules:  opts.Modules,
	}
	if i.host == nil {
		i.host = BaseHost{}
	}
	if i.now == nil {
		i.now = time.Now
	}
	if i.maxSteps <= 0 {
		i.maxSteps = 1_000_000
	}
	if i.maxDepth <= 0 {
		i.maxDepth = 100
	}
	for name, b := range coreBuiltins {
		i.globals[name] = b
	}
	for name, b := range opts.Globals {
		i.globals[name] = b
	}
	return i
}

// Dispatch sends a message along chain, innermost first. It reports whether
// any handler took the message. target is what `the target` returns.
func (i *Interp) Dispatch(ctx context.Context, chain []*Script, target Object, msg string, args ...Value) (bool, error) {
	r := &run{i: i}
	return r.dispatch(ctx, chain, 0, target, msg, args, nil)
}

// Call calls a function defined in chain, or a global builtin, by name.
func (i *Interp) Call(ctx context.Context, chain []*Script, name string, args ...Value) (Value, error) {
	r := &run{i: i}
	fr := &frame{r: r, chain: chain, vars: map[string]Value{}}
	return fr.callByName(ctx, token.Pos{}, name, args, nil)
}

// ---------------------------------------------------------------------------
// Errors

// Error is a Patter runtime error. Scripts can catch it with try/catch.
type Error struct {
	Pos    token.Pos
	Script string
	Msg    string
	Thrown Value // the value given to `throw`; nil for errors raised by the runtime
}

func (e *Error) Error() string {
	if e.Script != "" {
		return fmt.Sprintf("%s:%s: %s", e.Script, e.Pos, e.Msg)
	}
	return fmt.Sprintf("%s: %s", e.Pos, e.Msg)
}

// LimitError reports that a run exceeded MaxSteps or MaxDepth. Scripts cannot
// catch it, so a runaway loop inside `try` still stops.
type LimitError struct{ Msg string }

func (e *LimitError) Error() string { return e.Msg }

// ---------------------------------------------------------------------------
// Runs and frames

// run is the state of one Dispatch or Call, shared by nested calls and sends.
type run struct {
	i     *Interp
	steps int
	depth int
}

// frame is one handler or function activation.
type frame struct {
	r      *run
	chain  []*Script
	level  int // index in chain of the script that defines def
	def    *ast.Def
	vars   map[string]Value
	target Object
	ret    Value
}

func (fr *frame) script() string {
	if fr.level < len(fr.chain) {
		return fr.chain[fr.level].Name
	}
	return ""
}

func (fr *frame) errorf(pos token.Pos, format string, args ...any) *Error {
	return &Error{Pos: pos, Script: fr.script(), Msg: fmt.Sprintf(format, args...)}
}

// wrap turns a host or builtin error into a catchable Patter error at pos.
// Patter errors, limit errors and context errors pass through unchanged.
func (fr *frame) wrap(pos token.Pos, err error) error {
	if err == nil {
		return nil
	}
	var pe *Error
	var le *LimitError
	if errors.As(err, &pe) || errors.As(err, &le) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fr.errorf(pos, "%s", err.Error())
}

// step counts one unit of work and checks for cancellation.
func (fr *frame) step(ctx context.Context) error {
	fr.r.steps++
	if fr.r.steps > fr.r.i.maxSteps {
		return &LimitError{Msg: fmt.Sprintf("script stopped after %d steps (possible infinite loop)", fr.r.i.maxSteps)}
	}
	return ctx.Err()
}

func (r *run) enter() error {
	r.depth++
	if r.depth > r.i.maxDepth {
		return &LimitError{Msg: fmt.Sprintf("calls nested more than %d deep (possible infinite recursion)", r.i.maxDepth)}
	}
	return nil
}

func (r *run) leave() { r.depth-- }

func (r *run) dispatch(ctx context.Context, chain []*Script, start int, target Object, msg string, pos []Value, named map[string]Value) (bool, error) {
	for lvl := start; lvl < len(chain); lvl++ {
		def := chain[lvl].handlers[msg]
		if def == nil {
			continue
		}
		if err := r.enter(); err != nil {
			return true, err
		}
		fr := &frame{r: r, chain: chain, level: lvl, def: def, vars: map[string]Value{}, target: target}
		err := fr.bind(ctx, def, pos, named)
		var c ctrl
		if err == nil {
			c, err = fr.execBlock(ctx, def.Body)
		}
		r.leave()
		if err != nil {
			return true, err
		}
		if c == ctrlPass {
			continue
		}
		return true, nil
	}
	return false, nil
}

// bind assigns arguments to a definition's parameters: positional first,
// then named. Missing parameters are empty. Annotated parameters are
// checked against their types.
func (fr *frame) bind(ctx context.Context, def *ast.Def, pos []Value, named map[string]Value) error {
	if len(pos) > len(def.Params) {
		return fr.errorf(def.Pos(), "%s takes %d argument(s), got %d", def.Name.Name, len(def.Params), len(pos)+len(named))
	}
	index := map[string]int{}
	for i, p := range def.Params {
		index[p.Name.Name] = i
		fr.vars[p.Name.Name] = Empty{}
	}
	for i, v := range pos {
		fr.vars[def.Params[i].Name.Name] = v
	}
	for _, name := range sortedKeys(named) {
		i, ok := index[name]
		if !ok {
			return fr.errorf(def.Pos(), "%s has no parameter named %q", def.Name.Name, name)
		}
		if i < len(pos) {
			return fr.errorf(def.Pos(), "%s: parameter %q given twice", def.Name.Name, name)
		}
		fr.vars[name] = named[name]
	}
	for _, p := range def.Params {
		if p.Type != nil && !matches(fr.vars[p.Name.Name], p.Type) {
			return fr.errorf(p.Pos(), "%s: parameter %s must be %s, got %s",
				def.Name.Name, p.Name.Name, ast.SExpr(p.Type), fr.vars[p.Name.Name].TypeName())
		}
	}
	return nil
}

// callByName resolves name to a user function along the chain (from the
// calling script outward), then to a global builtin.
func (fr *frame) callByName(ctx context.Context, pos token.Pos, name string, args []Value, named map[string]Value) (Value, error) {
	for lvl := fr.level; lvl < len(fr.chain); lvl++ {
		def := fr.chain[lvl].funcs[name]
		if def == nil {
			continue
		}
		r := fr.r
		if err := r.enter(); err != nil {
			return nil, err
		}
		defer r.leave()
		callee := &frame{r: r, chain: fr.chain, level: lvl, def: def, vars: map[string]Value{}, target: fr.target}
		if err := callee.bind(ctx, def, args, named); err != nil {
			return nil, err
		}
		if _, err := callee.execBlock(ctx, def.Body); err != nil {
			return nil, err
		}
		if callee.ret == nil {
			return Empty{}, nil
		}
		return callee.ret, nil
	}
	if b := fr.r.i.globals[name]; b != nil {
		return fr.callBuiltin(ctx, pos, b, args, named)
	}
	return nil, fr.errorf(pos, "unknown function %q", name)
}

func (fr *frame) callBuiltin(ctx context.Context, pos token.Pos, b *Builtin, args []Value, named map[string]Value) (Value, error) {
	v, err := b.Fn(ctx, args, named)
	if err != nil {
		return nil, fr.wrap(pos, fmt.Errorf("%s: %w", b.Name, err))
	}
	if v == nil {
		return Empty{}, nil
	}
	return v, nil
}
