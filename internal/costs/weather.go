package costs

import (
	"context"
	"math"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// Weather serves degree days for the forecast (weather.Service); nil
// Degrees means none are available.
type Weather interface {
	DegreeDays(ctx context.Context, from, to time.Time) (*weather.Degrees, error)
}

// WeatherMethod tells how a field of the forecast followed the weather:
// gas, or the electricity of the climate devices' meters.
type WeatherMethod struct {
	Station     int    `json:"station"`
	StationName string `json:"station_name"`
	Unit        string `json:"unit"` // "m³" or "kWh"
	// Usage per day = Base + PerDegreeDay × degree days + PerCoolingDegreeDay
	// × cooling degree days, fitted on the measured days of the previous
	// period.
	Base                float64 `json:"base"`
	PerDegreeDay        float64 `json:"per_degree_day"`
	PerCoolingDegreeDay float64 `json:"per_cooling_degree_day,omitempty"`
	Days                int     `json:"days"`             // days of the fit
	Meters              int     `json:"meters,omitempty"` // electricity: the climate meters
	// NormalFrom..NormalTo: the years the normal degree days are the mean of.
	NormalFrom int `json:"normal_from"`
	NormalTo   int `json:"normal_to"`
	// The expected (cooling) degree days of the rest of the period, and of
	// the same days of the previous period.
	DegreeDays            float64 `json:"degree_days"`
	LastDegreeDays        float64 `json:"last_degree_days"`
	CoolingDegreeDays     float64 `json:"cooling_degree_days,omitempty"`
	LastCoolingDegreeDays float64 `json:"last_cooling_degree_days,omitempty"`
	// Applied is false when the setting switched the correction off.
	Applied bool `json:"applied"`
}

// dayModel is the usage of a day by its weather: a + b × degree days + c ×
// cooling degree days.
type dayModel struct {
	dd      *weather.Degrees
	a, b, c float64
	n       int
	// degree days summed by note, for WeatherMethod
	h, h0, k, k0 float64
}

// weather fit limits
const (
	weatherMinDays   = 60  // measured days of the previous period with degree days
	weatherMinSpread = 3.0 // standard deviation of their degree days
	weatherMinCool   = 1.0 // or of their cooling degree days
	weatherMinFactor = 0.2
	weatherMaxFactor = 5.0
)

// fitDays fits usage per day on degree days (and with cooling on cooling
// degree days) by least squares. A term that comes out below zero is left
// out and the rest fitted again (no base usage: through zero). ok is false
// with too few days, too little spread in the weather, or when usage does
// not rise with the cold or the heat.
func fitDays(dd *weather.Degrees, days []string, usage []float64, cooling bool) (*dayModel, bool) {
	var hs, ks, ys []float64
	for i, d := range days {
		h, ok := dd.Actual[d]
		if !ok {
			continue
		}
		hs, ks, ys = append(hs, h), append(ks, dd.CoolActual[d]), append(ys, usage[i])
	}
	if len(ys) < weatherMinDays {
		return nil, false
	}
	useH := stddev(hs) >= weatherMinSpread
	useK := cooling && stddev(ks) >= weatherMinCool
	useA := true
	for useH || useK {
		var cols [][]float64
		if useA {
			cols = append(cols, nil) // the constant
		}
		if useH {
			cols = append(cols, hs)
		}
		if useK {
			cols = append(cols, ks)
		}
		coef, ok := leastSquares(cols, ys)
		if !ok {
			return nil, false
		}
		var a, b, c float64
		i := 0
		if useA {
			a, i = coef[0], 1
		}
		if useH {
			b, i = coef[i], i+1
		}
		if useK {
			c = coef[i]
		}
		switch {
		case useK && c <= 0:
			useK = false
		case useH && b <= 0:
			useH = false
		case useA && a < 0:
			useA = false
		default:
			return &dayModel{dd: dd, a: a, b: b, c: c, n: len(ys)}, true
		}
	}
	return nil, false
}

// leastSquares solves y ≈ Σ coef_j × col_j (a nil column is the constant 1)
// through the normal equations.
func leastSquares(cols [][]float64, ys []float64) ([]float64, bool) {
	n := len(cols)
	x := func(j, i int) float64 {
		if cols[j] == nil {
			return 1
		}
		return cols[j][i]
	}
	m := make([][]float64, n)
	for r := range m {
		m[r] = make([]float64, n+1)
		for c := 0; c < n; c++ {
			for i := range ys {
				m[r][c] += x(r, i) * x(c, i)
			}
		}
		for i := range ys {
			m[r][n] += x(r, i) * ys[i]
		}
	}
	for p := 0; p < n; p++ { // Gauss-Jordan with partial pivoting
		best := p
		for r := p + 1; r < n; r++ {
			if math.Abs(m[r][p]) > math.Abs(m[best][p]) {
				best = r
			}
		}
		m[p], m[best] = m[best], m[p]
		if math.Abs(m[p][p]) < 1e-9 {
			return nil, false
		}
		for r := 0; r < n; r++ {
			if r == p {
				continue
			}
			f := m[r][p] / m[p][p]
			for c := p; c <= n; c++ {
				m[r][c] -= f * m[p][c]
			}
		}
	}
	out := make([]float64, n)
	for r := range out {
		out[r] = m[r][n] / m[r][r]
	}
	return out, true
}

func stddev(v []float64) float64 {
	var s, ss float64
	for _, x := range v {
		s += x
		ss += x * x
	}
	n := float64(len(v))
	return math.Sqrt(math.Max(0, ss/n-(s/n)*(s/n)))
}

// at is the model's usage of a day with h degree days and k cooling degree
// days.
func (m *dayModel) at(h, k float64) float64 { return m.a + m.b*h + m.c*k }

// days returns the weather of day d (measured when it passed, else normal)
// and the measured weather of lyd a year earlier; ok is false when either
// is not known.
func (m *dayModel) days(d, lyd string) (h, k, h0, k0 float64, ok bool) {
	h, ok1 := m.dd.Expected(d)
	k, _ = m.dd.ExpectedCool(d)
	h0, ok2 := m.dd.Actual[lyd]
	k0 = m.dd.CoolActual[lyd]
	return h, k, h0, k0, ok1 && ok2
}

// factor returns how much day d uses compared to the day lyd a year
// earlier, by their weather; 1 when it is not known.
func (m *dayModel) factor(d, lyd string) float64 {
	h, k, h0, k0, ok := m.days(d, lyd)
	if !ok {
		return 1
	}
	m0 := m.at(h0, k0)
	if m0 <= 0 {
		return 1
	}
	return math.Min(weatherMaxFactor, math.Max(weatherMinFactor, m.at(h, k)/m0))
}

// delta returns how much more day d uses than the day lyd a year earlier
// by their weather (negative: less); 0 when it is not known.
func (m *dayModel) delta(d, lyd string) float64 {
	h, k, h0, k0, ok := m.days(d, lyd)
	if !ok {
		return 0
	}
	return m.at(h, k) - m.at(h0, k0)
}

// note adds the weather of a day still to come and of its day a year
// earlier to the sums of WeatherMethod.
func (m *dayModel) note(d, lyd string) {
	h, k, h0, k0, ok := m.days(d, lyd)
	if ok {
		m.h, m.k, m.h0, m.k0 = m.h+h, m.k+k, m.h0+h0, m.k0+k0
	}
}

// method describes the model for the forecast.
func (m *dayModel) method(unit string, applied bool) *WeatherMethod {
	r := func(v float64, dec float64) float64 { return math.Round(v*dec) / dec }
	return &WeatherMethod{
		Station: m.dd.Station, StationName: m.dd.StationName, Unit: unit,
		Base: r(m.a, 100), PerDegreeDay: r(m.b, 1000), PerCoolingDegreeDay: r(m.c, 1000), Days: m.n,
		NormalFrom: m.dd.NormalFrom, NormalTo: m.dd.NormalTo,
		DegreeDays: math.Round(m.h), LastDegreeDays: math.Round(m.h0),
		CoolingDegreeDays: math.Round(m.k), LastCoolingDegreeDays: math.Round(m.k0),
		Applied: applied,
	}
}
