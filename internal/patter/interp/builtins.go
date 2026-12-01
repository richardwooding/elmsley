package interp

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// coreBuiltins are always available by bare name. This is a deliberately
// small, provisional set; the standard library proper (DESIGN.md §3.2
// stdlib/) will replace and extend it.
var coreBuiltins = map[string]*Builtin{
	"length": {Name: "length", Fn: builtinLength},
	"text":   {Name: "text", Fn: builtinText},
	"number": {Name: "number", Fn: builtinNumber},
	"round":  {Name: "round", Fn: builtinRound},
	"abs":    {Name: "abs", Fn: builtinAbs},
	"min":    {Name: "min", Fn: extreme(-1)},
	"max":    {Name: "max", Fn: extreme(1)},
	"keys":   {Name: "keys", Fn: builtinKeys},
	"append": {Name: "append", Fn: builtinAppend},
}

// CoreBuiltins returns the names of the functions every script can call by
// bare name, sorted.
func CoreBuiltins() []string {
	names := make([]string, 0, len(coreBuiltins))
	for name := range coreBuiltins {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// args checks a builtin's argument count; builtins take positional arguments only.
func args(pos []Value, named map[string]Value, min, max int) error {
	if len(named) > 0 {
		return fmt.Errorf("takes no named arguments")
	}
	if len(pos) < min || len(pos) > max {
		if min == max {
			return fmt.Errorf("takes %d argument(s), got %d", min, len(pos))
		}
		return fmt.Errorf("takes %d to %d arguments, got %d", min, max, len(pos))
	}
	return nil
}

// length(x) is the number of characters in text, elements in a list, or
// fields in a record. length(empty) is 0.
func builtinLength(_ context.Context, pos []Value, named map[string]Value) (Value, error) {
	if err := args(pos, named, 1, 1); err != nil {
		return nil, err
	}
	switch v := pos[0].(type) {
	case Text:
		return Number(len([]rune(string(v)))), nil
	case *List:
		return Number(len(v.Elems)), nil
	case *Record:
		return Number(v.Len()), nil
	case Empty:
		return Number(0), nil
	}
	return nil, fmt.Errorf("needs text, a list or a record, got %s", pos[0].TypeName())
}

// text(x) converts any value to text, as `&` does.
func builtinText(_ context.Context, pos []Value, named map[string]Value) (Value, error) {
	if err := args(pos, named, 1, 1); err != nil {
		return nil, err
	}
	return Text(FormatText(pos[0])), nil
}

// number(x) parses text as a number. Surrounding spaces are ignored;
// anything else that is not a number is an error.
func builtinNumber(_ context.Context, pos []Value, named map[string]Value) (Value, error) {
	if err := args(pos, named, 1, 1); err != nil {
		return nil, err
	}
	switch v := pos[0].(type) {
	case Number:
		return v, nil
	case Text:
		f, err := strconv.ParseFloat(strings.TrimSpace(string(v)), 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return nil, fmt.Errorf("%q is not a number", string(v))
		}
		return Number(f), nil
	}
	return nil, fmt.Errorf("needs text, got %s", pos[0].TypeName())
}

// round(n) rounds to a whole number; round(n, places) to that many decimal
// places. Halves round away from zero.
func builtinRound(_ context.Context, pos []Value, named map[string]Value) (Value, error) {
	if err := args(pos, named, 1, 2); err != nil {
		return nil, err
	}
	n, ok := pos[0].(Number)
	if !ok {
		return nil, fmt.Errorf("needs a number, got %s", pos[0].TypeName())
	}
	places := 0.0
	if len(pos) == 2 {
		p, ok := pos[1].(Number)
		if !ok || p < 0 || p > 15 || float64(p) != math.Trunc(float64(p)) {
			return nil, fmt.Errorf("places must be a whole number from 0 to 15")
		}
		places = float64(p)
	}
	scale := math.Pow(10, places)
	return Number(math.Round(float64(n)*scale) / scale), nil
}

// abs(n) is n without its sign.
func builtinAbs(_ context.Context, pos []Value, named map[string]Value) (Value, error) {
	if err := args(pos, named, 1, 1); err != nil {
		return nil, err
	}
	n, ok := pos[0].(Number)
	if !ok {
		return nil, fmt.Errorf("needs a number, got %s", pos[0].TypeName())
	}
	return Number(math.Abs(float64(n))), nil
}

// extreme makes min and max: min(a, b, …) is the smallest of its numbers
// (sign -1), max the largest (sign 1). Given one list, they look inside it:
// max([3, 9, 4]) is 9.
func extreme(sign float64) func(context.Context, []Value, map[string]Value) (Value, error) {
	return func(_ context.Context, pos []Value, named map[string]Value) (Value, error) {
		if len(named) > 0 {
			return nil, fmt.Errorf("takes no named arguments")
		}
		nums := pos
		if len(pos) == 1 {
			if l, ok := pos[0].(*List); ok {
				nums = l.Elems
				if len(nums) == 0 {
					return nil, fmt.Errorf("the list is empty")
				}
			}
		}
		if len(nums) == 0 {
			return nil, fmt.Errorf("needs at least one number")
		}
		var best Number
		for i, v := range nums {
			n, ok := v.(Number)
			if !ok {
				return nil, fmt.Errorf("needs numbers, got %s", v.TypeName())
			}
			if i == 0 || float64(n-best)*sign > 0 {
				best = n
			}
		}
		return best, nil
	}
}

// keys(r) lists a record's field names in order.
func builtinKeys(_ context.Context, pos []Value, named map[string]Value) (Value, error) {
	if err := args(pos, named, 1, 1); err != nil {
		return nil, err
	}
	r, ok := pos[0].(*Record)
	if !ok {
		return nil, fmt.Errorf("needs a record, got %s", pos[0].TypeName())
	}
	l := &List{}
	for _, k := range r.Keys() {
		l.Elems = append(l.Elems, Text(k))
	}
	return l, nil
}

// append(list, value) adds value to the end of list, in place.
func builtinAppend(_ context.Context, pos []Value, named map[string]Value) (Value, error) {
	if err := args(pos, named, 2, 2); err != nil {
		return nil, err
	}
	l, ok := pos[0].(*List)
	if !ok {
		return nil, fmt.Errorf("needs a list, got %s", pos[0].TypeName())
	}
	l.Elems = append(l.Elems, pos[1])
	return Empty{}, nil
}
