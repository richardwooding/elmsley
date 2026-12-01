package stdlib

import "testing"

// Business and scientific functions (issue #56). eval formats a number as
// Patter would write it, a list as [..], and an error as "error: …".
func TestMathStatsFinanceUnits(t *testing.T) {
	tests := []struct{ expr, want string }{
		// math
		{`math.pi()`, "3.141592653589793"},
		{`math.sqrt(2)`, "1.4142135623730951"},
		{`math.sqrt(-1)`, "error: math.sqrt: needs a number of 0 or more, got -1"},
		{`math.cbrt(-27)`, "-3"},
		{`math.pow(2, 10)`, "1024"},
		{`math.pow(-8, 0.5)`, "error: math.pow: a negative number has no 0.5 power"},
		{`math.pow(10, 400)`, "error: math.pow: the result is too large"},
		{`math.log(math.e())`, "1"},
		{`math.log(8, 2)`, "3"},
		{`math.log(0)`, "error: math.log: needs a number above 0, got 0"},
		{`math.log(8, 1)`, "error: math.log: the base must be above 0 and not 1, got 1"},
		{`math.log10(1000)`, "3"},
		{`math.hypot(3, 4)`, "5"},
		{`round(math.sin(math.radians(30)), 10)`, "0.5"},
		{`math.degrees(math.pi())`, "180"},
		{`math.asin(2)`, "error: math.asin: needs a number from -1 to 1, got 2"},
		{`math.floor(-2.5)`, "-3"},
		{`math.floor(2.675, 2)`, "2.67"},
		{`math.ceil(2.001, 2)`, "2.01"},
		{`math.floor(2.9999999999)`, "2"},
		{`math.trunc(-2.7)`, "-2"},
		{`math.sign(-3)`, "-1"},
		{`math.clamp(15, 0, 10)`, "10"},
		{`math.clamp(1, 5, 0)`, "error: math.clamp: the lowest must not be more than the highest"},
		{`math.gcd(12, 18, 30)`, "6"},
		{`math.gcd([12, 18])`, "6"},
		{`math.lcm(4, 6)`, "12"},
		{`math.factorial(5)`, "120"},
		{`math.factorial(171)`, "error: math.factorial: the number must be a whole number from -170 to 170"},
		{`math.binomial(5, 2)`, "10"},
		{`math.binomial(2, 5)`, "error: math.binomial: needs 0 ≤ k ≤ n, got n 2 and k 5"},
		{`math.isPrime(97)`, "true"},
		{`math.isPrime(91)`, "false"},

		// stats
		{`stats.sum([1, 2, 3.5])`, "6.5"},
		{`stats.sum([])`, "0"},
		{`stats.count([1, empty, 3])`, "2"},
		{`stats.mean([2, 4, empty, 9])`, "5"},
		{`stats.mean([])`, "error: stats.mean: needs at least one number"},
		{`stats.median([5, 1, 3])`, "3"},
		{`stats.median([4, 1, 3, 2])`, "2.5"},
		{`stats.mode([3, 1, 3, 1, 2])`, "1"},
		{`stats.variance([2, 4, 4, 4, 5, 5, 7, 9])`, "4.571428571428571"},
		{`round(stats.stdev([2, 4, 4, 4, 5, 5, 7, 9]), 4)`, "2.1381"},
		{`stats.stdev([1])`, "error: stats.stdev: needs at least 2 numbers"},
		{`stats.percentile([1, 2, 3, 4, 5], 90)`, "4.6"},
		{`stats.percentile([1, 2], 101)`, "error: stats.percentile: the percentile must be from 0 to 100, got 101"},
		{`stats.correlation([1, 2, 3], [2, 4, 6])`, "1"},
		{`stats.correlation([1, 2, 3], [3, 2, 1])`, "-1"},
		{`stats.correlation([1, 2], [1, 2, 3])`, "error: stats.correlation: the lists must be the same length, got 2 and 3"},
		{`stats.sum([{amount: 10}, {amount: 5.5}, {amount: empty}], "amount")`, "15.5"},
		{`stats.mean([{n: 1}, {m: 2}], "n")`, `error: stats.mean: element 2 has no field "n"`},
		{`stats.sum([1, "two"])`, "error: stats.sum: element 2 is text, not a number"},
		{`stats.sum([{n: "x"}], "n")`, "error: stats.sum: element 1's n is text, not a number"},

		// finance
		{`round(finance.payment(0.05 / 12, 360, 200000), 2)`, "1073.64"},
		{`finance.payment(0, 10, 1000)`, "100"},
		{`round(finance.futureValue(0.05, 10, 100), 2)`, "1257.79"},
		{`round(finance.futureValue(0.05, 10, 0, 1000), 2)`, "1628.89"},
		{`round(finance.presentValue(0.05, 10, 100), 2)`, "772.17"},
		{`round(finance.npv(0.1, [-1000, 500, 500, 500]), 2)`, "243.43"},
		{`round(finance.irr([-1000, 500, 500, 500]), 4)`, "0.2338"},
		{`finance.irr([100, 200])`, "error: finance.irr: the cash flows need money both out (negative) and in (positive)"},
		{`finance.percentChange(80, 100)`, "0.25"},
		{`finance.percentChange(0, 5)`, "error: finance.percentChange: there is no percentage change from 0"},
		{`finance.margin(60, 100)`, "0.4"},
		{`round(finance.markup(60, 100), 4)`, "0.6667"},
		{`finance.withTax(100, 0.15)`, "115"},
		{`round(finance.withoutTax(115, 0.15), 2)`, "100"},
		{`finance.payment(-1, 10, 100)`, "error: finance.payment: the rate must be above -1 (-100%), got -1"},
		{`finance.round(2.675)`, "2.68"},
		{`finance.round(2.665)`, "2.66"},
		{`finance.round(2.5, 0)`, "2"},
		{`finance.round(3.5, 0)`, "4"},
		{`finance.allocate(100, 3)`, "[33.34,33.33,33.33]"},
		{`finance.allocate(10, [1, 1, 1])`, "[3.34,3.33,3.33]"},
		{`finance.allocate(100, [3, 1], 0)`, "[75,25]"},
		{`finance.allocate(-10, 3)`, "[-3.34,-3.33,-3.33]"},
		{`finance.allocate(5, [0, 0])`, "error: finance.allocate: needs at least one part with a weight above 0"},

		// units
		{`round(units.convert(10, "km", "mi"), 4)`, "6.2137"},
		{`units.convert(100, "C", "F")`, "212"},
		{`round(units.convert(32, "F", "C"), 10)`, "0"},
		{`units.convert(0, "C", "K")`, "273.15"},
		{`units.convert(1, "GiB", "MiB")`, "1024"},
		{`units.convert(90, "min", "h")`, "1.5"},
		{`units.convert(1, "km", "kg")`, "error: units.convert: can't convert km to kg: length and mass"},
		{`units.convert(1, "kgg", "g")`, `error: units.convert: there is no unit "kgg"; did you mean "kg"?`},
		{`units.list("temperature")`, `["C","F","K"]`},
		{`units.list("colour")`, `error: units.list: there is no kind of unit "colour"; the kinds are length, mass, volume, area, temperature, time, speed, data`},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			if got := eval(t, tt.expr, nil); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// Business days skip weekends and given holidays (issue #56). 4 December
// 2026 is a Friday.
func TestBusinessDays(t *testing.T) {
	tests := []struct{ expr, want string }{
		{`date.addBusinessDays(date.parse("2026-12-04"), 1)`, "2026-12-07"},
		{`date.addBusinessDays(date.parse("2026-12-07"), -1)`, "2026-12-04"},
		{`date.addBusinessDays(date.parse("2026-12-24"), 1, [date.parse("2026-12-25")])`, "2026-12-28"},
		{`date.addBusinessDays(date.parse("2026-12-04"), 0)`, "2026-12-04"},
		{`date.businessDaysBetween(date.parse("2026-12-04"), date.parse("2026-12-11"))`, "5"},
		{`date.businessDaysBetween(date.parse("2026-12-11"), date.parse("2026-12-04"))`, "-5"},
		{`date.businessDaysBetween(date.parse("2026-12-21"), date.parse("2026-12-28"), [date.parse("2026-12-25")])`, "4"},
		{`date.isWeekend(date.parse("2026-12-05"))`, "true"},
		{`date.isBusinessDay(date.parse("2026-12-25"), [date.parse("2026-12-25")])`, "false"},
		{`date.startOfMonth(date.parse("2026-02-17"))`, "2026-02-01"},
		{`date.endOfMonth(date.parse("2028-02-10"))`, "2028-02-29"},
		{`date.endOfMonth(date.parse("2026-01-31"))`, "2026-01-31"},
		{`date.addBusinessDays(date.parse("2026-12-04"), 1, ["x"])`, "error: date.addBusinessDays: holidays: element 1 is text, not a date"},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			if got := eval(t, tt.expr, nil); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}
