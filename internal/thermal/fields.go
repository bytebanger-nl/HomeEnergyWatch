package thermal

// Field keys of a profile. A source field is "<source key>/<mode>/<name>",
// e.g. "airco:abc/heat/rise_60".
const (
	FieldK        = "k"        // passive loss coefficient, 1/h
	FieldRise30   = "rise_30"  // rise (°C, negative when cooling) 30 min after switching on
	FieldRise60   = "rise_60"  // after 60 min
	FieldRise120  = "rise_120" // after 120 min
	FieldAfterrun = "afterrun" // further rise after switching off (°C)
	FieldKWhPerC  = "kwh_per_c"
	FieldKWhPerH  = "kwh_per_h"
	// FieldAfterKWh is the energy the source's meter measured in the
	// after-run window after switching off (kWh, run-on of a fan or pump).
	FieldAfterKWh = "afterrun_kwh"
)

// Modes of a heating or cooling episode.
const (
	ModeHeat = "heat"
	ModeCool = "cool"
)

// SourceField is the key of a field of one source and mode.
func SourceField(source, mode, name string) string { return source + "/" + mode + "/" + name }

// fieldLimits are the allowed manual values per field name.
var fieldLimits = map[string][2]float64{
	FieldK:        {0, 0.5},
	FieldRise30:   {-10, 10},
	FieldRise60:   {-10, 10},
	FieldRise120:  {-15, 15},
	FieldAfterrun: {-3, 3},
	FieldKWhPerC:  {0, 20},
	FieldKWhPerH:  {0, 10},
	FieldAfterKWh: {0, 5},
}

// fieldKeys lists every field key of a zone with these sources and its
// allowed range.
func fieldKeys(sources []Source) map[string][2]float64 {
	out := map[string][2]float64{FieldK: fieldLimits[FieldK]}
	for _, s := range sources {
		modes := []string{ModeHeat}
		if s.Kind == SourceAirco {
			modes = append(modes, ModeCool)
		}
		for _, m := range modes {
			for _, n := range []string{FieldRise30, FieldRise60, FieldRise120, FieldAfterrun, FieldKWhPerC, FieldKWhPerH, FieldAfterKWh} {
				out[SourceField(s.Key(), m, n)] = fieldLimits[n]
			}
		}
	}
	return out
}
