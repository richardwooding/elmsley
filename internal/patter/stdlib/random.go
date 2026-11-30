package stdlib

import (
	"errors"
	"math/rand/v2"

	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// intN returns a number in [0, n); float returns one in [0, 1). Tests
// replace them with a seeded generator.
var (
	intN  = rand.IntN
	float = rand.Float64
)

// maxWhole bounds random.number's arguments, so the range stays exact.
const maxWhole = 1e15

// random: chance, for games and sampling. Not for secrets.
var randomFuncs = map[string]builtinFn{
	// number(min, max) is a whole number from min to max, both included.
	"number": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		lo, err := wholeArg(pos[0], "min", maxWhole)
		if err != nil {
			return nil, err
		}
		hi, err := wholeArg(pos[1], "max", maxWhole)
		if err != nil {
			return nil, err
		}
		if lo > hi {
			return nil, errors.New("min must not be more than max")
		}
		return interp.Number(lo + intN(hi-lo+1)), nil
	}),

	// pick(list) is one element of a list, chosen at random.
	"pick": args(1, 1, func(pos []interp.Value) (interp.Value, error) {
		l, err := listArg(pos[0])
		if err != nil {
			return nil, err
		}
		if len(l) == 0 {
			return nil, errors.New("cannot pick from an empty list")
		}
		return l[intN(len(l))], nil
	}),

	// shuffle(list) is a new list with the same elements in random order;
	// the list given is unchanged.
	"shuffle": args(1, 1, func(pos []interp.Value) (interp.Value, error) {
		l, err := listArg(pos[0])
		if err != nil {
			return nil, err
		}
		out := append([]interp.Value(nil), l...)
		for i := len(out) - 1; i > 0; i-- { // Fisher–Yates
			j := intN(i + 1)
			out[i], out[j] = out[j], out[i]
		}
		return &interp.List{Elems: out}, nil
	}),

	// chance(p) is true with probability p, from 0 (never) to 1 (always).
	"chance": args(1, 1, func(pos []interp.Value) (interp.Value, error) {
		p, err := numberArg(pos[0], "the probability")
		if err != nil {
			return nil, err
		}
		if p < 0 || p > 1 {
			return nil, errors.New("the probability must be from 0 to 1")
		}
		return interp.Bool(float() < p), nil
	}),
}

// listArg is a list's elements; empty counts as an empty list.
func listArg(v interp.Value) ([]interp.Value, error) {
	switch l := v.(type) {
	case *interp.List:
		return l.Elems, nil
	case interp.Empty:
		return nil, nil
	}
	return nil, errors.New("needs a list, got " + v.TypeName())
}
