package stdlib

import (
	"errors"
	"strings"

	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// text: working with text. Comparisons are case-sensitive, as `is` is.
var textFuncs = map[string]builtinFn{
	"upper": args(1, 1, textMap(strings.ToUpper)),
	"lower": args(1, 1, textMap(strings.ToLower)),
	"trim":  args(1, 1, textMap(strings.TrimSpace)),

	// split(s, separator) lists the pieces of s; an empty separator splits
	// it into characters, and empty text gives an empty list.
	"split": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		s, err := textArg(pos[0], "the text")
		if err != nil {
			return nil, err
		}
		sep, err := textArg(pos[1], "the separator")
		if err != nil {
			return nil, err
		}
		l := &interp.List{}
		if s == "" {
			return l, nil
		}
		for _, piece := range strings.Split(s, sep) {
			l.Elems = append(l.Elems, interp.Text(piece))
		}
		return l, nil
	}),

	// join(list, separator) joins the elements as text, as `&` would.
	"join": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		var elems []interp.Value
		switch l := pos[0].(type) {
		case *interp.List:
			elems = l.Elems
		case interp.Empty:
		default:
			return nil, errors.New("the first argument must be a list, got " + pos[0].TypeName())
		}
		sep, err := textArg(pos[1], "the separator")
		if err != nil {
			return nil, err
		}
		parts := make([]string, len(elems))
		for i, e := range elems {
			parts[i] = interp.FormatText(e)
		}
		return interp.Text(strings.Join(parts, sep)), nil
	}),

	// replace(s, old, new) replaces every occurrence of old.
	"replace": args(3, 3, func(pos []interp.Value) (interp.Value, error) {
		s, err := textArg(pos[0], "the text")
		if err != nil {
			return nil, err
		}
		old, err := textArg(pos[1], "the text to replace")
		if err != nil {
			return nil, err
		}
		if old == "" {
			return nil, errors.New("the text to replace must not be empty")
		}
		repl, err := textArg(pos[2], "the replacement")
		if err != nil {
			return nil, err
		}
		return interp.Text(strings.ReplaceAll(s, old, repl)), nil
	}),

	"startsWith": args(2, 2, textTest(strings.HasPrefix)),
	"endsWith":   args(2, 2, textTest(strings.HasSuffix)),
}

func textMap(f func(string) string) func([]interp.Value) (interp.Value, error) {
	return func(pos []interp.Value) (interp.Value, error) {
		s, err := textArg(pos[0], "the argument")
		if err != nil {
			return nil, err
		}
		return interp.Text(f(s)), nil
	}
}

func textTest(f func(s, affix string) bool) func([]interp.Value) (interp.Value, error) {
	return func(pos []interp.Value) (interp.Value, error) {
		s, err := textArg(pos[0], "the text")
		if err != nil {
			return nil, err
		}
		affix, err := textArg(pos[1], "the second argument")
		if err != nil {
			return nil, err
		}
		return interp.Bool(f(s, affix)), nil
	}
}
