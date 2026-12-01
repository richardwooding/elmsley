package stdlib

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// numbers reads a stats function's data: a list of numbers, or a list of
// records and the name of the field to use (pos[at]). Empty values are
// skipped; anything else that isn't a number is an error.
func numbers(pos []interp.Value, at int) ([]float64, error) {
	l, err := listArg(pos[0])
	if err != nil {
		return nil, err
	}
	field := ""
	if len(pos) > at {
		if field, err = textArg(pos[at], "the field"); err != nil {
			return nil, err
		}
	}
	out := make([]float64, 0, len(l))
	for i, v := range l {
		if field != "" {
			r, ok := v.(*interp.Record)
			if !ok {
				return nil, fmt.Errorf("element %d is %s, not a record with a %s", i+1, v.TypeName(), field)
			}
			if !r.Has(field) {
				return nil, fmt.Errorf("element %d has no field %q", i+1, field)
			}
			v = r.Get(field)
		}
		switch n := v.(type) {
		case interp.Number:
			out = append(out, float64(n))
		case interp.Empty:
		default:
			what := fmt.Sprintf("element %d", i+1)
			if field != "" {
				what += "'s " + field
			}
			return nil, fmt.Errorf("%s is %s, not a number", what, v.TypeName())
		}
	}
	return out, nil
}

// aggregate makes a stats function of the data, and an optional field.
// need is the fewest values it needs.
func aggregate(need int, f func(xs []float64) float64) builtinFn {
	return args(1, 2, func(pos []interp.Value) (interp.Value, error) {
		xs, err := numbers(pos, 1)
		if err != nil {
			return nil, err
		}
		if len(xs) < need {
			if need == 1 {
				return nil, errors.New("needs at least one number")
			}
			return nil, fmt.Errorf("needs at least %d numbers", need)
		}
		return finite(f(xs))
	})
}

func sum(xs []float64) float64 {
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s
}

func mean(xs []float64) float64 { return sum(xs) / float64(len(xs)) }

// variance is the sample variance (dividing by n - 1).
func variance(xs []float64) float64 {
	m := mean(xs)
	s := 0.0
	for _, x := range xs {
		s += (x - m) * (x - m)
	}
	return s / float64(len(xs)-1)
}

// percentile is the p-th percentile (0 to 100) of sorted xs, interpolated
// linearly between the values either side.
func percentile(sorted []float64, p float64) float64 {
	pos := p / 100 * float64(len(sorted)-1)
	lo := math.Floor(pos)
	if int(lo) >= len(sorted)-1 {
		return sorted[len(sorted)-1]
	}
	return sorted[int(lo)] + (sorted[int(lo)+1]-sorted[int(lo)])*(pos-lo)
}

// stats: summaries of a list of numbers, or of one field of a list of
// records (stats.sum(rows, "amount")). Empty values are left out.
var statsFuncs = map[string]builtinFn{
	"count": aggregate(0, func(xs []float64) float64 { return float64(len(xs)) }),
	"sum":   aggregate(0, sum),
	"mean":  aggregate(1, mean),
	"median": aggregate(1, func(xs []float64) float64 {
		s := slices.Sorted(slices.Values(xs))
		return percentile(s, 50)
	}),
	// mode is the most common value; on a tie, the smallest.
	"mode": aggregate(1, func(xs []float64) float64 {
		counts := map[float64]int{}
		for _, x := range xs {
			counts[x]++
		}
		best, most := 0.0, 0
		for x, c := range counts {
			if c > most || c == most && x < best {
				best, most = x, c
			}
		}
		return best
	}),
	"variance": aggregate(2, variance),
	"stdev":    aggregate(2, func(xs []float64) float64 { return math.Sqrt(variance(xs)) }),
	// percentile(data, p[, field]): p from 0 to 100; 50 is the median.
	"percentile": args(2, 3, func(pos []interp.Value) (interp.Value, error) {
		p, err := numberArg(pos[1], "the percentile")
		if err != nil {
			return nil, err
		}
		if p < 0 || p > 100 {
			return nil, fmt.Errorf("the percentile must be from 0 to 100, got %g", p)
		}
		xs, err := numbers(append([]interp.Value{pos[0]}, pos[2:]...), 1)
		if err != nil {
			return nil, err
		}
		if len(xs) == 0 {
			return nil, errors.New("needs at least one number")
		}
		return finite(percentile(slices.Sorted(slices.Values(xs)), p))
	}),
	// correlation(xs, ys) is Pearson's r, from -1 to 1: how closely the two
	// lists move together.
	"correlation": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		xs, err := numbers(pos[:1], 1)
		if err != nil {
			return nil, err
		}
		ys, err := numbers(pos[1:2], 1)
		if err != nil {
			return nil, err
		}
		if len(xs) != len(ys) {
			return nil, fmt.Errorf("the lists must be the same length, got %d and %d", len(xs), len(ys))
		}
		if len(xs) < 2 {
			return nil, errors.New("needs at least 2 pairs")
		}
		mx, my := mean(xs), mean(ys)
		var sxy, sxx, syy float64
		for i := range xs {
			dx, dy := xs[i]-mx, ys[i]-my
			sxy += dx * dy
			sxx += dx * dx
			syy += dy * dy
		}
		if sxx == 0 || syy == 0 {
			return nil, errors.New("a list whose values are all the same has no correlation")
		}
		return finite(sxy / math.Sqrt(sxx*syy))
	}),
}
