package stdlib

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// date: calendar arithmetic and formatting. A date from `the date` (a
// calendar day) stays a calendar day.
var dateFuncs = map[string]builtinFn{
	// addDays(d, n) is n days later (earlier if n is negative).
	"addDays": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		d, n, err := dateAndCount(pos, "days")
		if err != nil {
			return nil, err
		}
		return interp.Date{T: d.T.AddDate(0, 0, n), DateOnly: d.DateOnly}, nil
	}),

	// addMonths(d, n) is n months later, on the same day of the month or
	// the month's last day if it is shorter: Jan 31 plus 1 month is Feb 28.
	"addMonths": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		d, n, err := dateAndCount(pos, "months")
		if err != nil {
			return nil, err
		}
		return interp.Date{T: addMonths(d.T, n), DateOnly: d.DateOnly}, nil
	}),

	// daysBetween(a, b) counts calendar days from a to b: positive if b is
	// later. Times of day are ignored.
	"daysBetween": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		a, err := dateArg(pos[0], "the first argument")
		if err != nil {
			return nil, err
		}
		b, err := dateArg(pos[1], "the second argument")
		if err != nil {
			return nil, err
		}
		return interp.Number(calendarDay(b).Sub(calendarDay(a)).Hours() / 24), nil
	}),

	// format(d, pattern) writes a date using these codes; other characters,
	// and anything in [brackets], are copied as they are:
	// YYYY 2026, YY 26, MMMM November, MMM Nov, MM 03, M 3, DD 07, D 7,
	// dddd Saturday, ddd Sat, HH 09 (24-hour), mm 05 (minutes), ss 30.
	"format": args(2, 2, func(pos []interp.Value) (interp.Value, error) {
		d, err := dateArg(pos[0], "the first argument")
		if err != nil {
			return nil, err
		}
		pattern, err := textArg(pos[1], "the pattern")
		if err != nil {
			return nil, err
		}
		return interp.Text(formatDate(d.T, pattern)), nil
	}),

	// parse(text) reads YYYY-MM-DD as a calendar day, or an RFC 3339 time
	// such as 2026-11-28T09:30:00Z.
	"parse": args(1, 1, func(pos []interp.Value) (interp.Value, error) {
		s, err := textArg(pos[0], "the argument")
		if err != nil {
			return nil, err
		}
		s = strings.TrimSpace(s)
		if t, err := time.Parse(time.DateOnly, s); err == nil { // UTC midnight, like every calendar day
			return interp.Date{T: t, DateOnly: true}, nil
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return interp.Date{T: t}, nil
		}
		return nil, errors.New(strconv.Quote(s) + " is not a date; write YYYY-MM-DD")
	}),
}

// calendarDay is the day a date falls on, at UTC midnight: a calendar day's
// own day, or the local day of a time.
func calendarDay(d interp.Date) time.Time {
	t := d.T.UTC()
	if !d.DateOnly {
		t = d.T.In(time.Local)
	}
	y, m, day := t.Date()
	return time.Date(y, m, day, 0, 0, 0, 0, time.UTC)
}

func dateAndCount(pos []interp.Value, unit string) (interp.Date, int, error) {
	d, err := dateArg(pos[0], "the first argument")
	if err != nil {
		return interp.Date{}, 0, err
	}
	n, err := wholeArg(pos[1], "the number of "+unit, 1_000_000)
	return d, n, err
}

func addMonths(t time.Time, n int) time.Time {
	y, m, d := t.Date()
	first := time.Date(y, m+time.Month(n), 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(d, last)-1)
}

// dateCodes are format's codes, longest first so that MMMM wins over MM.
var dateCodes = []struct {
	code string
	f    func(time.Time) string
}{
	{"YYYY", func(t time.Time) string { return t.Format("2006") }},
	{"MMMM", func(t time.Time) string { return t.Format("January") }},
	{"dddd", func(t time.Time) string { return t.Format("Monday") }},
	{"MMM", func(t time.Time) string { return t.Format("Jan") }},
	{"ddd", func(t time.Time) string { return t.Format("Mon") }},
	{"YY", func(t time.Time) string { return t.Format("06") }},
	{"MM", func(t time.Time) string { return t.Format("01") }},
	{"DD", func(t time.Time) string { return t.Format("02") }},
	{"HH", func(t time.Time) string { return t.Format("15") }},
	{"mm", func(t time.Time) string { return t.Format("04") }},
	{"ss", func(t time.Time) string { return t.Format("05") }},
	{"M", func(t time.Time) string { return strconv.Itoa(int(t.Month())) }},
	{"D", func(t time.Time) string { return strconv.Itoa(t.Day()) }},
}

func formatDate(t time.Time, pattern string) string {
	var b strings.Builder
next:
	for i := 0; i < len(pattern); {
		if pattern[i] == '[' {
			if end := strings.IndexByte(pattern[i:], ']'); end > 0 {
				b.WriteString(pattern[i+1 : i+end])
				i += end + 1
				continue
			}
		}
		for _, c := range dateCodes {
			if strings.HasPrefix(pattern[i:], c.code) {
				b.WriteString(c.f(t))
				i += len(c.code)
				continue next
			}
		}
		b.WriteByte(pattern[i])
		i++
	}
	return b.String()
}
