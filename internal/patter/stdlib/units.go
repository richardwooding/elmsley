package stdlib

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// unit is one unit of a kind of quantity: how many of the kind's base unit
// it is. Temperatures aren't plain multiples, so they convert through
// kelvin with an offset too.
type unit struct {
	kind   string
	factor float64 // base units per unit
	offset float64 // temperatures: base = value*factor + offset
}

// units maps each unit's name to it. Volumes are US measures.
var units = map[string]unit{}

// unitDef is a unit as listed: its name, factor and offset.
type unitDef struct {
	name           string
	factor, offset float64
}

// unitKind is a kind of quantity and its units, in a sensible order.
type unitKind struct {
	kind  string
	units []unitDef
}

// unitKinds are the kinds, in the order units.list shows them.
var unitKinds []unitKind

// addKind adds a kind's units, given as name, factor pairs; a temperature's
// factor is [factor, offset].
func addKind(kind string, us ...any) {
	k := unitKind{kind: kind}
	for i := 0; i < len(us); i += 2 {
		d := unitDef{name: us[i].(string)}
		switch v := us[i+1].(type) {
		case float64:
			d.factor = v
		case [2]float64:
			d.factor, d.offset = v[0], v[1]
		}
		units[d.name] = unit{kind, d.factor, d.offset}
		k.units = append(k.units, d)
	}
	unitKinds = append(unitKinds, k)
}

func init() {
	addKind("length", "mm", 0.001, "cm", 0.01, "m", 1.0, "km", 1000.0, "in", 0.0254, "ft", 0.3048, "yd", 0.9144, "mi", 1609.344, "nmi", 1852.0)
	addKind("mass", "mg", 1e-6, "g", 0.001, "kg", 1.0, "t", 1000.0, "oz", 0.028349523125, "lb", 0.45359237, "st", 6.35029318)
	addKind("volume", "ml", 0.001, "l", 1.0, "m3", 1000.0, "tsp", 0.00492892159375, "tbsp", 0.01478676478125, "cup", 0.2365882365, "floz", 0.0295735295625, "pt", 0.473176473, "qt", 0.946352946, "gal", 3.785411784)
	addKind("area", "m2", 1.0, "km2", 1e6, "ha", 1e4, "acre", 4046.8564224, "ft2", 0.09290304)
	// Kelvin is the base: C = K - 273.15, F = (K - 273.15) * 9/5 + 32.
	addKind("temperature", "C", [2]float64{1, 273.15}, "F", [2]float64{5.0 / 9, 273.15 - 32*5.0/9}, "K", [2]float64{1, 0})
	addKind("time", "ms", 0.001, "s", 1.0, "min", 60.0, "h", 3600.0, "day", 86400.0, "week", 604800.0)
	addKind("speed", "m/s", 1.0, "km/h", 1/3.6, "mph", 0.44704, "kn", 1852.0/3600)
	addKind("data", "B", 1.0, "KB", 1e3, "MB", 1e6, "GB", 1e9, "TB", 1e12, "KiB", 1024.0, "MiB", 1048576.0, "GiB", 1073741824.0, "TiB", 1099511627776.0)
}

// unitArg reads a unit's name, suggesting the closest on a typo.
func unitArg(v interp.Value, what string) (string, unit, error) {
	name, err := textArg(v, what)
	if err != nil {
		return "", unit{}, err
	}
	if u, ok := units[name]; ok {
		return name, u, nil
	}
	names := make([]string, 0, len(units))
	for n := range units {
		names = append(names, n)
	}
	slices.Sort(names)
	msg := fmt.Sprintf("there is no unit %q", name)
	if s := check.Suggest(name, names); s != "" {
		msg += fmt.Sprintf("; did you mean %q?", s)
	}
	return "", unit{}, errors.New(msg)
}

// units: converting quantities between units of the same kind: length,
// mass, volume, area, temperature, time, speed and data.
var unitsFuncs = map[string]builtinFn{
	// convert(value, from, to): units.convert(10, "km", "mi") is 6.2137….
	"convert": args(3, 3, func(pos []interp.Value) (interp.Value, error) {
		v, err := numberArg(pos[0], "the value")
		if err != nil {
			return nil, err
		}
		fromName, from, err := unitArg(pos[1], "the unit to convert from")
		if err != nil {
			return nil, err
		}
		toName, to, err := unitArg(pos[2], "the unit to convert to")
		if err != nil {
			return nil, err
		}
		if from.kind != to.kind {
			return nil, fmt.Errorf("can't convert %s to %s: %s and %s", fromName, toName, from.kind, to.kind)
		}
		base := v*from.factor + from.offset
		return tidy((base - to.offset) / to.factor)
	}),
	// list(kind) names a kind's units; list() names the kinds.
	"list": args(0, 1, func(pos []interp.Value) (interp.Value, error) {
		var out []interp.Value
		if len(pos) == 0 {
			for _, k := range unitKinds {
				out = append(out, interp.Text(k.kind))
			}
			return &interp.List{Elems: out}, nil
		}
		kind, err := textArg(pos[0], "the kind")
		if err != nil {
			return nil, err
		}
		var kinds []string
		for _, k := range unitKinds {
			kinds = append(kinds, k.kind)
			if k.kind == strings.ToLower(kind) {
				for _, u := range k.units {
					out = append(out, interp.Text(u.name))
				}
				return &interp.List{Elems: out}, nil
			}
		}
		return nil, fmt.Errorf("there is no kind of unit %q; the kinds are %s", kind, strings.Join(kinds, ", "))
	}),
}
