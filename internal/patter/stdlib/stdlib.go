// Package stdlib is Patter's standard library: the modules scripts call as
// module.function(…). text, date and format are pure functions; random draws
// on a shared generator; email hands messages to a Mailer that the host
// supplies.
//
// Functions take positional arguments, except email.send, whose arguments
// are all named. Wherever text is expected, empty counts as "", since a
// missing field reads as empty.
package stdlib

import (
	"context"
	"fmt"
	"math"
	"sort"

	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// Modules returns the standard modules. Mail goes to m; if m is nil,
// email.send fails with an error saying email is not set up. Email
// templates come from t, which may be nil where there are none.
func Modules(m Mailer, t Templates) map[string]*interp.Module {
	return map[string]*interp.Module{
		"text":    module("text", textFuncs),
		"date":    module("date", dateFuncs),
		"format":  module("format", formatFuncs),
		"email":   module("email", emailFuncs(m, t)),
		"random":  module("random", randomFuncs),
		"math":    module("math", mathFuncs),
		"stats":   module("stats", statsFuncs),
		"finance": module("finance", financeFuncs),
		"units":   module("units", unitsFuncs),
	}
}

// Names maps each module to its function names, sorted, for the checker.
func Names() map[string][]string {
	out := map[string][]string{}
	for name, mod := range Modules(nil, nil) {
		for fn := range mod.Funcs {
			out[name] = append(out[name], fn)
		}
		sort.Strings(out[name])
	}
	return out
}

// builtinFn is the Go signature of a Patter builtin.
type builtinFn = func(ctx context.Context, pos []interp.Value, named map[string]interp.Value) (interp.Value, error)

// module makes builtins named module.function.
func module(name string, funcs map[string]builtinFn) *interp.Module {
	m := &interp.Module{Name: name, Funcs: map[string]*interp.Builtin{}}
	for fname, f := range funcs {
		m.Funcs[fname] = &interp.Builtin{Name: name + "." + fname, Fn: f}
	}
	return m
}

// args wraps a function taking min to max positional arguments.
func args(min, max int, f func(pos []interp.Value) (interp.Value, error)) builtinFn {
	return func(_ context.Context, pos []interp.Value, named map[string]interp.Value) (interp.Value, error) {
		if len(named) > 0 {
			return nil, fmt.Errorf("takes no named arguments")
		}
		if len(pos) < min || len(pos) > max {
			if min == max {
				return nil, fmt.Errorf("takes %d argument(s), got %d", min, len(pos))
			}
			return nil, fmt.Errorf("takes %d to %d arguments, got %d", min, max, len(pos))
		}
		return f(pos)
	}
}

// ---------------------------------------------------------------------------
// Argument conversion. what names the argument in errors.

func textArg(v interp.Value, what string) (string, error) {
	switch v := v.(type) {
	case interp.Text:
		return string(v), nil
	case interp.Empty:
		return "", nil
	}
	return "", fmt.Errorf("%s must be text, got %s", what, v.TypeName())
}

func numberArg(v interp.Value, what string) (float64, error) {
	if n, ok := v.(interp.Number); ok {
		return float64(n), nil
	}
	return 0, fmt.Errorf("%s must be a number, got %s", what, v.TypeName())
}

// wholeArg is a whole number with an absolute value of at most limit.
func wholeArg(v interp.Value, what string, limit float64) (int, error) {
	n, err := numberArg(v, what)
	if err != nil {
		return 0, err
	}
	if n != math.Trunc(n) || math.Abs(n) > limit {
		return 0, fmt.Errorf("%s must be a whole number from %g to %g", what, -limit, limit)
	}
	return int(n), nil
}

// placesArg is an optional number of decimal places, 0 to 15.
func placesArg(pos []interp.Value, i int, def int) (int, error) {
	if len(pos) <= i {
		return def, nil
	}
	n, err := numberArg(pos[i], "places")
	if err != nil {
		return 0, err
	}
	if n < 0 || n > 15 || n != math.Trunc(n) {
		return 0, fmt.Errorf("places must be a whole number from 0 to 15")
	}
	return int(n), nil
}

func dateArg(v interp.Value, what string) (interp.Date, error) {
	if d, ok := v.(interp.Date); ok {
		return d, nil
	}
	return interp.Date{}, fmt.Errorf("%s must be a date, got %s", what, v.TypeName())
}
