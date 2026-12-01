package stdlib

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// finite turns a computed result into a Patter number, refusing NaN and
// infinities, which Patter has no way to show: a result that large or
// undefined is an error instead.
func finite(f float64) (interp.Value, error) {
	if math.IsNaN(f) {
		return nil, errors.New("the result is not a number")
	}
	if math.IsInf(f, 0) {
		return nil, errors.New("the result is too large")
	}
	return interp.Number(f), nil
}

// tidy is finite, rounded to 12 significant digits: enough for money and
// measurements, and it hides binary noise (100 * 1.15 is 114.99999999999999).
func tidy(f float64) (interp.Value, error) {
	if _, err := finite(f); err != nil {
		return nil, err
	}
	t, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'g', 12, 64), 64)
	return interp.Number(t), nil
}

// unary makes a function of one number, checked by ok (which says what the
// number must be, or "" if it is fine).
func unary(f func(float64) float64, ok func(float64) string) builtinFn {
	return args(1, 1, func(pos []interp.Value) (interp.Value, error) {
		n, err := numberArg(pos[0], "the number")
		if err != nil {
			return nil, err
		}
		if ok != nil {
			if why := ok(n); why != "" {
				return nil, errors.New(why)
			}
		}
		return finite(f(n))
	})
}

func atLeast(min float64, what string) func(float64) string {
	return func(n float64) string {
		if n < min {
			return fmt.Sprintf("needs %s, got %g", what, n)
		}
		return ""
	}
}

func above(min float64, what string) func(float64) string {
	return func(n float64) string {
		if n <= min {
			return fmt.Sprintf("needs %s, got %g", what, n)
		}
		return ""
	}
}

func within(lo, hi float64) func(float64) string {
	return func(n float64) string {
		if n < lo || n > hi {
			return fmt.Sprintf("needs a number from %g to %g, got %g", lo, hi, n)
		}
		return ""
	}
}

// rounder makes floor and ceil, which take optional decimal places.
func rounder(f func(float64) float64) builtinFn {
	return args(1, 2, func(pos []interp.Value) (interp.Value, error) {
		n, err := numberArg(pos[0], "the number")
		if err != nil {
			return nil, err
		}
		places, err := placesArg(pos, 1, 0)
		if err != nil {
			return nil, err
		}
		if places == 0 {
			return finite(f(n))
		}
		scale := math.Pow(10, float64(places))
		// Scaling can land a hair off (2.675 * 100 is 267.49999…), so the
		// scaled value is first rounded to 9 decimals.
		return finite(f(math.Round(n*scale*1e9)/1e9) / scale)
	})
}

// wholes reads two or more whole numbers, or one list of them.
func wholes(pos []interp.Value) ([]int, error) {
	vals := pos
	if len(pos) == 1 {
		if l, ok := pos[0].(*interp.List); ok {
			vals = l.Elems
		}
	}
	if len(vals) == 0 {
		return nil, errors.New("needs at least one whole number")
	}
	out := make([]int, len(vals))
	for i, v := range vals {
		n, err := wholeArg(v, "each number", 1e15)
		if err != nil {
			return nil, err
		}
		out[i] = n
	}
	return out, nil
}

func gcd(a, b int) int {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// math: numbers for science and engineering. Angles are in radians.
var mathFuncs = map[string]builtinFn{
	"pi": args(0, 0, func([]interp.Value) (interp.Value, error) { return interp.Number(math.Pi), nil }),
	"e":  args(0, 0, func([]interp.Value) (interp.Value, error) { return interp.Number(math.E), nil }),

	"sqrt":  unary(math.Sqrt, atLeast(0, "a number of 0 or more")),
	"cbrt":  unary(math.Cbrt, nil),
	"exp":   unary(math.Exp, nil),
	"log10": unary(math.Log10, above(0, "a number above 0")),
	"log2":  unary(math.Log2, above(0, "a number above 0")),
	// log(n) is the natural logarithm; log(n, base) uses that base.
	"log": args(1, 2, func(pos []interp.Value) (interp.Value, error) {
		n, err := numberArg(pos[0], "the number")
		if err != nil {
			return nil, err
		}
		if n <= 0 {
			return nil, fmt.Errorf("needs a number above 0, got %g", n)
		}
		if len(pos) == 1 {
			return finite(math.Log(n))
		}
		base, err := numberArg(pos[1], "the base")
		if err != nil {
			return nil, err
		}
		if base <= 0 || base == 1 {
			return nil, fmt.Errorf("the base must be above 0 and not 1, got %g", base)
		}
		return finite(math.Log(n) / math.Log(base))
	}),
	"pow": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		x, err := numberArg(pos[0], "the base")
		if err != nil {
			return nil, err
		}
		y, err := numberArg(pos[1], "the power")
		if err != nil {
			return nil, err
		}
		if x < 0 && y != math.Trunc(y) {
			return nil, fmt.Errorf("a negative number has no %g power", y)
		}
		return finite(math.Pow(x, y))
	}),
	"hypot": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		a, err := numberArg(pos[0], "the first side")
		if err != nil {
			return nil, err
		}
		b, err := numberArg(pos[1], "the second side")
		if err != nil {
			return nil, err
		}
		return finite(math.Hypot(a, b))
	}),

	"sin":     unary(math.Sin, nil),
	"cos":     unary(math.Cos, nil),
	"tan":     unary(math.Tan, nil),
	"asin":    unary(math.Asin, within(-1, 1)),
	"acos":    unary(math.Acos, within(-1, 1)),
	"atan":    unary(math.Atan, nil),
	"radians": unary(func(d float64) float64 { return d * math.Pi / 180 }, nil),
	"degrees": unary(func(r float64) float64 { return r * 180 / math.Pi }, nil),
	"atan2": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		y, err := numberArg(pos[0], "y")
		if err != nil {
			return nil, err
		}
		x, err := numberArg(pos[1], "x")
		if err != nil {
			return nil, err
		}
		return finite(math.Atan2(y, x))
	}),

	"floor": rounder(math.Floor),
	"ceil":  rounder(math.Ceil),
	"trunc": unary(math.Trunc, nil),
	"sign": unary(func(n float64) float64 {
		switch {
		case n > 0:
			return 1
		case n < 0:
			return -1
		}
		return 0
	}, nil),
	// clamp(n, lo, hi) is n, kept from lo to hi.
	"clamp": args(3, 3, func(pos []interp.Value) (interp.Value, error) {
		n, err := numberArg(pos[0], "the number")
		if err != nil {
			return nil, err
		}
		lo, err := numberArg(pos[1], "the lowest")
		if err != nil {
			return nil, err
		}
		hi, err := numberArg(pos[2], "the highest")
		if err != nil {
			return nil, err
		}
		if lo > hi {
			return nil, errors.New("the lowest must not be more than the highest")
		}
		return interp.Number(math.Min(math.Max(n, lo), hi)), nil
	}),

	// Number theory, on whole numbers.
	"gcd": func(_ context.Context, pos []interp.Value, named map[string]interp.Value) (interp.Value, error) {
		if len(named) > 0 {
			return nil, errors.New("takes no named arguments")
		}
		ns, err := wholes(pos)
		if err != nil {
			return nil, err
		}
		g := 0
		for _, n := range ns {
			g = gcd(g, n)
		}
		return interp.Number(g), nil
	},
	"lcm": func(_ context.Context, pos []interp.Value, named map[string]interp.Value) (interp.Value, error) {
		if len(named) > 0 {
			return nil, errors.New("takes no named arguments")
		}
		ns, err := wholes(pos)
		if err != nil {
			return nil, err
		}
		l := 1.0
		for _, n := range ns {
			if n == 0 {
				return interp.Number(0), nil
			}
			a := math.Abs(float64(n))
			l = l / float64(gcd(int(l), int(a))) * a
			if l > 1e15 {
				return nil, errors.New("the result is too large")
			}
		}
		return interp.Number(l), nil
	},
	"factorial": args(1, 1, func(pos []interp.Value) (interp.Value, error) {
		n, err := wholeArg(pos[0], "the number", 170)
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, errors.New("needs a whole number from 0 to 170")
		}
		f := 1.0
		for i := 2; i <= n; i++ {
			f *= float64(i)
		}
		return interp.Number(f), nil
	}),
	// binomial(n, k) is how many ways to choose k things from n.
	"binomial": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		n, err := wholeArg(pos[0], "n", 1e9)
		if err != nil {
			return nil, err
		}
		k, err := wholeArg(pos[1], "k", 1e9)
		if err != nil {
			return nil, err
		}
		if n < 0 || k < 0 || k > n {
			return nil, fmt.Errorf("needs 0 ≤ k ≤ n, got n %d and k %d", n, k)
		}
		k = min(k, n-k)
		r := 1.0
		for i := 1; i <= k; i++ {
			r = r * float64(n-k+i) / float64(i)
		}
		return finite(math.Round(r))
	}),
	"isPrime": args(1, 1, func(pos []interp.Value) (interp.Value, error) {
		n, err := wholeArg(pos[0], "the number", 1e15)
		if err != nil {
			return nil, err
		}
		if n < 2 {
			return interp.Bool(false), nil
		}
		for d := 2; d*d <= n; d++ {
			if n%d == 0 {
				return interp.Bool(false), nil
			}
		}
		return interp.Bool(true), nil
	}),
}
