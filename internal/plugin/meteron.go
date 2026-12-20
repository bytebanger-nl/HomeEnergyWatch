package plugin

import "time"

// A device that switches itself (HeatHours HeatMeter, an electric radiator
// with its own thermostat) heats while its linked meter draws power: in a
// minute whose mean power is more than MeterOnW. The threshold is fixed, so
// a minute is on or off whatever period is read with it (a share of the
// period's peak changed with the chunk read and made a period without
// heating unknown). MeterOn is the one implementation, used by the climate
// report (hours heated).
const MeterOnW = 50.0

// Sample is one value of a series in time: a meter's mean power of a minute,
// or an on metric made from it.
type Sample struct {
	T time.Time
	V float64
}

// MeterOn turns the mean power per minute of a meter (W, oldest first) into
// an on metric: 1 for a minute it heated, 0 otherwise (also
// when the meter drew nothing: then it was off, not unknown). nil only
// without any minute.
func MeterOn(rates []Sample) []Sample {
	if len(rates) == 0 {
		return nil // no minutes read: unknown
	}
	out := make([]Sample, len(rates))
	for i, r := range rates {
		out[i] = Sample{T: r.T}
		if r.V > MeterOnW {
			out[i].V = 1
		}
	}
	return out
}
