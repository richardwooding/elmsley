package stdlib

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// rateArg is an interest or tax rate per period: 0.05 is 5%. Below -100%
// makes no sense.
func rateArg(v interp.Value, what string) (float64, error) {
	r, err := numberArg(v, what)
	if err != nil {
		return 0, err
	}
	if r <= -1 {
		return 0, fmt.Errorf("%s must be above -1 (-100%%), got %g", what, r)
	}
	return r, nil
}

// periodsArg is a number of periods: whole, 1 to 10,000.
func periodsArg(v interp.Value) (float64, error) {
	n, err := wholeArg(v, "the number of periods", 10000)
	if err != nil {
		return 0, err
	}
	if n < 1 {
		return 0, errors.New("the number of periods must be 1 or more")
	}
	return float64(n), nil
}

// optional is pos[i] as a number, or 0 if it isn't given.
func optional(pos []interp.Value, i int, what string) (float64, error) {
	if len(pos) <= i {
		return 0, nil
	}
	return numberArg(pos[i], what)
}

// npv is the net present value of flows, the first today, one per period.
func npv(rate float64, flows []float64) float64 {
	v := 0.0
	for t, f := range flows {
		v += f / math.Pow(1+rate, float64(t))
	}
	return v
}

// roundHalfEven rounds to places decimals, halves to the even neighbour
// (banker's rounding), working on the decimal digits rather than the
// binary fraction, so 2.675 rounds to 2.68 as written.
func roundHalfEven(n float64, places int) float64 {
	scale := math.Pow(10, float64(places))
	// The scaled value to 9 decimals: 2.675 * 100 is 267.49999…9, which is
	// meant as 267.5.
	x := math.Round(n*scale*1e9) / 1e9
	r := math.RoundToEven(x)
	return r / scale
}

// finance: money, loans and growth. Rates are per period (0.05 is 5%), and
// amounts are positive: unlike a spreadsheet, nothing is negative to mean
// "paid out".
var financeFuncs = map[string]builtinFn{
	// payment(rate, periods, principal) is what each period's payment must
	// be to repay principal with interest over that many periods.
	"payment": args(3, 3, func(pos []interp.Value) (interp.Value, error) {
		r, err := rateArg(pos[0], "the rate")
		if err != nil {
			return nil, err
		}
		n, err := periodsArg(pos[1])
		if err != nil {
			return nil, err
		}
		p, err := numberArg(pos[2], "the principal")
		if err != nil {
			return nil, err
		}
		if r == 0 {
			return tidy(p / n)
		}
		return tidy(p * r / (1 - math.Pow(1+r, -n)))
	}),
	// futureValue(rate, periods, payment[, present]) is what paying in
	// payment each period, on top of present now, grows to.
	"futureValue": args(3, 4, func(pos []interp.Value) (interp.Value, error) {
		r, err := rateArg(pos[0], "the rate")
		if err != nil {
			return nil, err
		}
		n, err := periodsArg(pos[1])
		if err != nil {
			return nil, err
		}
		pmt, err := numberArg(pos[2], "the payment")
		if err != nil {
			return nil, err
		}
		pv, err := optional(pos, 3, "the present value")
		if err != nil {
			return nil, err
		}
		g := math.Pow(1+r, n)
		if r == 0 {
			return tidy(pv + pmt*n)
		}
		return tidy(pv*g + pmt*(g-1)/r)
	}),
	// presentValue(rate, periods, payment[, future]) is what a payment each
	// period, plus future at the end, is worth today.
	"presentValue": args(3, 4, func(pos []interp.Value) (interp.Value, error) {
		r, err := rateArg(pos[0], "the rate")
		if err != nil {
			return nil, err
		}
		n, err := periodsArg(pos[1])
		if err != nil {
			return nil, err
		}
		pmt, err := numberArg(pos[2], "the payment")
		if err != nil {
			return nil, err
		}
		fv, err := optional(pos, 3, "the future value")
		if err != nil {
			return nil, err
		}
		g := math.Pow(1+r, n)
		if r == 0 {
			return tidy(fv + pmt*n)
		}
		return tidy(fv/g + pmt*(1-1/g)/r)
	}),
	// npv(rate, flows) is the net present value of cash flows one period
	// apart, the first today (so it isn't discounted; a spreadsheet's NPV
	// discounts the first too). Money out is negative.
	"npv": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		r, err := rateArg(pos[0], "the rate")
		if err != nil {
			return nil, err
		}
		flows, err := numbers(pos[1:], 1)
		if err != nil {
			return nil, err
		}
		if len(flows) == 0 {
			return nil, errors.New("needs at least one cash flow")
		}
		return tidy(npv(r, flows))
	}),
	// irr(flows) is the internal rate of return: the rate at which the
	// flows' net present value is 0.
	"irr": args(1, 1, func(pos []interp.Value) (interp.Value, error) {
		flows, err := numbers(pos, 1)
		if err != nil {
			return nil, err
		}
		pos_, neg := false, false
		for _, f := range flows {
			pos_ = pos_ || f > 0
			neg = neg || f < 0
		}
		if !pos_ || !neg {
			return nil, errors.New("the cash flows need money both out (negative) and in (positive)")
		}
		// Find a bracket where the NPV changes sign, then bisect.
		lo, hi := -0.9999, 0.1
		for npv(hi, flows)*npv(lo, flows) > 0 && hi < 1e6 {
			hi *= 2
		}
		if npv(hi, flows)*npv(lo, flows) > 0 {
			return nil, errors.New("no rate makes these cash flows break even")
		}
		for range 200 {
			mid := (lo + hi) / 2
			if npv(lo, flows)*npv(mid, flows) <= 0 {
				hi = mid
			} else {
				lo = mid
			}
		}
		return finite(math.Round((lo+hi)/2*1e10) / 1e10)
	}),

	// percentChange(old, new) is the change as a fraction of old: 0.25 for
	// up a quarter, ready for format.percent.
	"percentChange": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		old, err := numberArg(pos[0], "the old value")
		if err != nil {
			return nil, err
		}
		now, err := numberArg(pos[1], "the new value")
		if err != nil {
			return nil, err
		}
		if old == 0 {
			return nil, errors.New("there is no percentage change from 0")
		}
		return tidy((now - old) / math.Abs(old))
	}),
	// margin(cost, price) is the profit as a fraction of the price;
	// markup(cost, price) is it as a fraction of the cost.
	"margin": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		cost, price, err := costPrice(pos)
		if err != nil {
			return nil, err
		}
		if price == 0 {
			return nil, errors.New("there is no margin on a price of 0")
		}
		return tidy((price - cost) / price)
	}),
	"markup": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		cost, price, err := costPrice(pos)
		if err != nil {
			return nil, err
		}
		if cost == 0 {
			return nil, errors.New("there is no markup on a cost of 0")
		}
		return tidy((price - cost) / cost)
	}),
	// withTax(net, rate) adds tax at that rate; withoutTax(gross, rate)
	// takes it back out.
	"withTax": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		n, err := numberArg(pos[0], "the amount")
		if err != nil {
			return nil, err
		}
		r, err := rateArg(pos[1], "the tax rate")
		if err != nil {
			return nil, err
		}
		return tidy(n * (1 + r))
	}),
	"withoutTax": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		n, err := numberArg(pos[0], "the amount")
		if err != nil {
			return nil, err
		}
		r, err := rateArg(pos[1], "the tax rate")
		if err != nil {
			return nil, err
		}
		return tidy(n / (1 + r))
	}),

	// round(n[, places]) rounds money to places decimals (2 unless given),
	// halves to even (banker's rounding), so rounding many amounts doesn't
	// drift upwards.
	"round": args(1, 2, func(pos []interp.Value) (interp.Value, error) {
		n, err := numberArg(pos[0], "the amount")
		if err != nil {
			return nil, err
		}
		places, err := placesArg(pos, 1, 2)
		if err != nil {
			return nil, err
		}
		return finite(roundHalfEven(n, places))
	}),
	// allocate(total, parts[, places]) splits total into parts that add up
	// to it exactly at that many decimals (2 unless given): parts is a count
	// (equal shares) or a list of weights. Leftover cents go to the largest
	// remainders, then the first parts.
	"allocate": args(2, 3, func(pos []interp.Value) (interp.Value, error) {
		total, err := numberArg(pos[0], "the total")
		if err != nil {
			return nil, err
		}
		var weights []float64
		switch p := pos[1].(type) {
		case interp.Number:
			n, err := wholeArg(p, "the number of parts", 10000)
			if err != nil {
				return nil, err
			}
			if n < 1 {
				return nil, errors.New("the number of parts must be 1 or more")
			}
			weights = slices.Repeat([]float64{1}, n)
		case *interp.List:
			if weights, err = numbers(pos[1:2], 1); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("parts must be a number or a list of weights, got %s", p.TypeName())
		}
		places, err := placesArg(pos, 2, 2)
		if err != nil {
			return nil, err
		}
		wsum := 0.0
		for _, w := range weights {
			if w < 0 {
				return nil, errors.New("weights must not be negative")
			}
			wsum += w
		}
		if len(weights) == 0 || wsum == 0 {
			return nil, errors.New("needs at least one part with a weight above 0")
		}
		// Work in whole units of the last place (cents), so the parts add up
		// exactly.
		scale := math.Pow(10, float64(places))
		units := math.Round(total * scale)
		if math.Abs(units) > 1e15 {
			return nil, errors.New("the total is too large to split exactly")
		}
		shares := make([]float64, len(weights))
		rems := make([]float64, len(weights))
		given := 0.0
		for i, w := range weights {
			exact := units * w / wsum
			shares[i] = math.Trunc(exact)
			rems[i] = math.Abs(exact - shares[i])
			given += shares[i]
		}
		order := make([]int, len(weights))
		for i := range order {
			order[i] = i
		}
		slices.SortStableFunc(order, func(a, b int) int {
			switch {
			case rems[a] > rems[b]:
				return -1
			case rems[a] < rems[b]:
				return 1
			}
			return 0
		})
		step := 1.0
		if units < 0 {
			step = -1
		}
		for left, k := units-given, 0; left != 0; k++ {
			shares[order[k%len(order)]] += step
			left -= step
		}
		out := make([]interp.Value, len(shares))
		for i, s := range shares {
			out[i] = interp.Number(s / scale)
		}
		return &interp.List{Elems: out}, nil
	}),
}

func costPrice(pos []interp.Value) (cost, price float64, err error) {
	if cost, err = numberArg(pos[0], "the cost"); err != nil {
		return 0, 0, err
	}
	price, err = numberArg(pos[1], "the price")
	return cost, price, err
}
