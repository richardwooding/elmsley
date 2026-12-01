package stdlib

import (
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// Business days: Monday to Friday, less any holidays given as a list of
// dates. They join the date module.
func init() { maps.Copy(dateFuncs, businessFuncs) }

// holidaysArg reads an optional list of dates, as calendar days.
func holidaysArg(pos []interp.Value, i int) (map[time.Time]bool, error) {
	out := map[time.Time]bool{}
	if len(pos) <= i {
		return out, nil
	}
	l, err := listArg(pos[i])
	if err != nil {
		return nil, fmt.Errorf("holidays: %w", err)
	}
	for k, v := range l {
		d, ok := v.(interp.Date)
		if !ok {
			return nil, fmt.Errorf("holidays: element %d is %s, not a date", k+1, v.TypeName())
		}
		out[calendarDay(d)] = true
	}
	return out, nil
}

func isBusinessDay(day time.Time, holidays map[time.Time]bool) bool {
	w := day.Weekday()
	return w != time.Saturday && w != time.Sunday && !holidays[day]
}

// calendar is a calendar day as a Patter date.
func calendar(t time.Time) interp.Date { return interp.Date{T: t, DateOnly: true} }

var businessFuncs = map[string]builtinFn{
	// addBusinessDays(d, n[, holidays]) is n business days after d (before,
	// if n is negative), skipping weekends and holidays.
	"addBusinessDays": args(2, 3, func(pos []interp.Value) (interp.Value, error) {
		d, n, err := dateAndCount(pos, "business days")
		if err != nil {
			return nil, err
		}
		holidays, err := holidaysArg(pos, 2)
		if err != nil {
			return nil, err
		}
		step := 1
		if n < 0 {
			step, n = -1, -n
		}
		day, t := calendarDay(d), d.T
		for n > 0 {
			day, t = day.AddDate(0, 0, step), t.AddDate(0, 0, step)
			if isBusinessDay(day, holidays) {
				n--
			}
		}
		return interp.Date{T: t, DateOnly: d.DateOnly}, nil
	}),
	// businessDaysBetween(a, b[, holidays]) counts the business days after
	// a up to and including b: negative if b is earlier.
	"businessDaysBetween": args(2, 3, func(pos []interp.Value) (interp.Value, error) {
		a, err := dateArg(pos[0], "the first argument")
		if err != nil {
			return nil, err
		}
		b, err := dateArg(pos[1], "the second argument")
		if err != nil {
			return nil, err
		}
		holidays, err := holidaysArg(pos, 2)
		if err != nil {
			return nil, err
		}
		from, to, sign := calendarDay(a), calendarDay(b), 1
		if to.Before(from) {
			from, to, sign = to, from, -1
		}
		if to.Sub(from) > 100*366*24*time.Hour {
			return nil, errors.New("the dates are more than 100 years apart")
		}
		n := 0
		for day := from.AddDate(0, 0, 1); !day.After(to); day = day.AddDate(0, 0, 1) {
			if isBusinessDay(day, holidays) {
				n++
			}
		}
		return interp.Number(sign * n), nil
	}),
	"isWeekend": args(1, 1, func(pos []interp.Value) (interp.Value, error) {
		d, err := dateArg(pos[0], "the date")
		if err != nil {
			return nil, err
		}
		w := calendarDay(d).Weekday()
		return interp.Bool(w == time.Saturday || w == time.Sunday), nil
	}),
	"isBusinessDay": args(1, 2, func(pos []interp.Value) (interp.Value, error) {
		d, err := dateArg(pos[0], "the date")
		if err != nil {
			return nil, err
		}
		holidays, err := holidaysArg(pos, 1)
		if err != nil {
			return nil, err
		}
		return interp.Bool(isBusinessDay(calendarDay(d), holidays)), nil
	}),
	// startOfMonth(d) and endOfMonth(d) are the first and last calendar
	// days of d's month.
	"startOfMonth": args(1, 1, func(pos []interp.Value) (interp.Value, error) {
		d, err := dateArg(pos[0], "the date")
		if err != nil {
			return nil, err
		}
		day := calendarDay(d)
		return calendar(day.AddDate(0, 0, 1-day.Day())), nil
	}),
	"endOfMonth": args(1, 1, func(pos []interp.Value) (interp.Value, error) {
		d, err := dateArg(pos[0], "the date")
		if err != nil {
			return nil, err
		}
		day := calendarDay(d)
		return calendar(day.AddDate(0, 1, -day.Day())), nil
	}),
}
