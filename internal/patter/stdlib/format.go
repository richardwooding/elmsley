package stdlib

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// format: numbers as text for people, with "," between thousands and "." for
// decimals. Rounding is half away from zero, as round() does.
var formatFuncs = map[string]builtinFn{
	// number(n) groups thousands, keeping the decimals n has;
	// number(n, places) also rounds to that many places, padding with zeros.
	"number": args(1, 2, func(pos []interp.Value) (interp.Value, error) {
		n, err := numberArg(pos[0], "the number")
		if err != nil {
			return nil, err
		}
		places, err := placesArg(pos, 1, -1)
		if err != nil {
			return nil, err
		}
		return interp.Text(grouped(n, places)), nil
	}),

	// money(n, currency) formats an amount in a currency named by its ISO
	// 4217 code, e.g. money(-1234.5, "USD") is "-$1,234.50".
	// money(n, currency, places) rounds to that many places instead of the
	// currency's usual ones: money(34019, "USD", 0) is "$34,019".
	"money": args(2, 3, func(pos []interp.Value) (interp.Value, error) {
		n, err := numberArg(pos[0], "the amount")
		if err != nil {
			return nil, err
		}
		code, err := textArg(pos[1], "the currency")
		if err != nil {
			return nil, err
		}
		if !currencyCode.MatchString(code) {
			return nil, errors.New(`the currency must be a three-letter code such as "USD", got "` + code + `"`)
		}
		c, known := currencies[code]
		if !known {
			c = currency{prefix: code + " ", places: 2}
		}
		if c.places, err = placesArg(pos, 2, c.places); err != nil {
			return nil, err
		}
		amount := grouped(math.Abs(n), c.places)
		sign := ""
		if n < 0 && strings.Trim(amount, "0.,") != "" {
			sign = "-"
		}
		return interp.Text(sign + c.prefix + amount), nil
	}),

	// percent(n) shows a fraction as a percentage: percent(0.25) is "25%".
	// percent(n, places) keeps that many decimals.
	"percent": args(1, 2, func(pos []interp.Value) (interp.Value, error) {
		n, err := numberArg(pos[0], "the number")
		if err != nil {
			return nil, err
		}
		places, err := placesArg(pos, 1, 0)
		if err != nil {
			return nil, err
		}
		return interp.Text(grouped(n*100, places) + "%"), nil
	}),
}

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

type currency struct {
	prefix string
	places int
}

// currencies are the codes with a well-known symbol; others are written as
// a code before the amount ("CHF 12.00").
var currencies = map[string]currency{
	"USD": {"$", 2}, "EUR": {"€", 2}, "GBP": {"£", 2}, "ZAR": {"R", 2},
	"AUD": {"A$", 2}, "CAD": {"CA$", 2}, "NZD": {"NZ$", 2}, "INR": {"₹", 2},
	"JPY": {"¥", 0}, "KRW": {"₩", 0},
}

// grouped writes n with thousands separators and, if places ≥ 0, rounded
// to that many decimal places.
func grouped(n float64, places int) string {
	var s string
	if places < 0 {
		s = strconv.FormatFloat(n, 'f', -1, 64)
	} else {
		scale := math.Pow(10, float64(places))
		s = strconv.FormatFloat(math.Round(n*scale)/scale, 'f', places, 64)
	}
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	whole, frac, hasFrac := strings.Cut(s, ".")
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if hasFrac {
		b.WriteString("." + frac)
	}
	out := b.String()
	if sign == "-" && strings.Trim(out, "0.,") != "" {
		out = sign + out // no "-0.00"
	}
	return out
}
