package interp

import (
	"context"
	"errors"

	"github.com/richardwooding/elmsley/internal/patter/ast"
)

// ErrUnsupported is returned by host operations that are not available in
// the current environment. Patter code sees it as a catchable error.
var ErrUnsupported = errors.New("not supported here")

// Host is the environment a script runs in. Everything with side effects or
// outside dependencies — dialogs, parts, navigation, records, data sources,
// HTTP, AI — goes through it, so the interpreter itself stays pure. The web
// runtime, `elmsley run`, and tests each provide their own Host.
//
// Embed BaseHost to get ErrUnsupported for everything not implemented.
type Host interface {
	Notify(ctx context.Context, msg string) error
	Ask(ctx context.Context, prompt string) (answer string, ok bool, err error)
	Confirm(ctx context.Context, prompt string) (bool, error)

	// BuiltIn returns `the current record|card|background|stack` and
	// `the user`. The interpreter itself handles date, time and target.
	BuiltIn(ctx context.Context, name ast.BuiltInName) (Value, error)

	// Part resolves `field "Total"` etc. against the current card.
	Part(ctx context.Context, kind, name string) (Object, error)

	// Chain returns the scripts a message sent to target passes through,
	// innermost first (part, card, background, stack). A nil target means
	// the current card.
	Chain(ctx context.Context, target Object) ([]*Script, error)

	Go(ctx context.Context, dir ast.GoDir, dest Value) error

	NewRecord(ctx context.Context, background string) (*Record, error)
	Save(ctx context.Context, r *Record) error
	Delete(ctx context.Context, r *Record) error

	Query(ctx context.Context, q *Query) (*List, error)
	SQL(ctx context.Context, query string, args []Value, source string) (*List, error)
	Request(ctx context.Context, method, path, source string, data Value) (Value, error)

	// AskAI returns the model's answer. The interpreter checks it against
	// `as` (if given) after the call.
	AskAI(ctx context.Context, prompt string, context Value, as ast.Type) (Value, error)
}

// Query is a `query` expression handed to the host. Where is left as syntax
// because only the host knows which identifiers are columns; it calls Eval
// for the parts that refer to script values.
type Query struct {
	Background string
	Where      ast.Expr // nil if absent
	OrderBy    []*ast.OrderItem
	Limit      Value // Empty if absent
	Offset     Value // Empty if absent
	Eval       func(ast.Expr) (Value, error)
}

// BaseHost implements Host with every operation returning ErrUnsupported.
type BaseHost struct{}

var _ Host = BaseHost{}

func (BaseHost) Notify(context.Context, string) error { return ErrUnsupported }
func (BaseHost) Ask(context.Context, string) (string, bool, error) {
	return "", false, ErrUnsupported
}
func (BaseHost) Confirm(context.Context, string) (bool, error) { return false, ErrUnsupported }
func (BaseHost) BuiltIn(context.Context, ast.BuiltInName) (Value, error) {
	return nil, ErrUnsupported
}
func (BaseHost) Part(context.Context, string, string) (Object, error) { return nil, ErrUnsupported }
func (BaseHost) Chain(context.Context, Object) ([]*Script, error)     { return nil, ErrUnsupported }
func (BaseHost) Go(context.Context, ast.GoDir, Value) error           { return ErrUnsupported }
func (BaseHost) NewRecord(context.Context, string) (*Record, error)   { return nil, ErrUnsupported }
func (BaseHost) Save(context.Context, *Record) error                  { return ErrUnsupported }
func (BaseHost) Delete(context.Context, *Record) error                { return ErrUnsupported }
func (BaseHost) Query(context.Context, *Query) (*List, error)         { return nil, ErrUnsupported }
func (BaseHost) SQL(context.Context, string, []Value, string) (*List, error) {
	return nil, ErrUnsupported
}
func (BaseHost) Request(context.Context, string, string, string, Value) (Value, error) {
	return nil, ErrUnsupported
}
func (BaseHost) AskAI(context.Context, string, Value, ast.Type) (Value, error) {
	return nil, ErrUnsupported
}
