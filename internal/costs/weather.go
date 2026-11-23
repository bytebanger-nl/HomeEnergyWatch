package costs

import (
	"context"
	"math"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// Weather serves degree days for the gas forecast (weather.Service); nil
// Degrees means none are available.
type Weather interface {
	DegreeDays(ctx context.Context, from, to time.Time) (*weather.Degrees, error)
}

// WeatherMethod tells how the gas forecast followed the weather.
type WeatherMethod struct {
	Station     int    `json:"station"`
	StationName string `json:"station_name"`
	// Gas per day = BaseM3 + PerDegreeDayM3 × degree days, fitted on the
	// measured days of the previous period.
	BaseM3         float64 `json:"base_m3"`
	PerDegreeDayM3 float64 `json:"per_degree_day_m3"`
	Days           int     `json:"days"` // days of the fit
	// NormalFrom..NormalTo: the years the normal degree days are the mean of.
	NormalFrom int `json:"normal_from"`
	NormalTo   int `json:"normal_to"`
	// DegreeDays: the expected degree days of the rest of the period, and of
	// the same days of the previous period.
	DegreeDays     float64 `json:"degree_days"`
	LastDegreeDays float64 `json:"last_degree_days"`
	// Applied is false when the setting switched the correction off.
	Applied bool `json:"applied"`
}

// gasModel is the gas usage of a day by its degree days: a + b × degree days.
type gasModel struct {
	dd   *weather.Degrees
	a, b float64
	n    int
}

// weather fit limits
const (
	weatherMinDays   = 60  // measured days of the previous period with degree days
	weatherMinSpread = 3.0 // standard deviation of their degree days
	weatherMinFactor = 0.2
	weatherMaxFactor = 5.0
)

// fitGas fits gas per day on degree days by least squares. Without base
// usage (a fit below zero) it fits through zero. ok is false with too few or
// too similar days, or when gas does not rise with the cold (no gas
// heating).
func fitGas(dd *weather.Degrees, days []string, gas []float64) (*gasModel, bool) {
	var xs, ys []float64
	for i, d := range days {
		if h, ok := dd.Actual[d]; ok {
			xs = append(xs, h)
			ys = append(ys, gas[i])
		}
	}
	n := float64(len(xs))
	if len(xs) < weatherMinDays {
		return nil, false
	}
	var sx, sy, sxx, sxy float64
	for i := range xs {
		sx += xs[i]
		sy += ys[i]
		sxx += xs[i] * xs[i]
		sxy += xs[i] * ys[i]
	}
	vx := sxx/n - (sx/n)*(sx/n)
	if vx < weatherMinSpread*weatherMinSpread {
		return nil, false
	}
	b := (sxy/n - sx/n*sy/n) / vx
	a := sy/n - b*sx/n
	if a < 0 {
		a, b = 0, sxy/sxx
	}
	if b <= 0 {
		return nil, false
	}
	return &gasModel{dd: dd, a: a, b: b, n: len(xs)}, true
}

// factor returns how much gas day d uses compared to the day lyd a year
// earlier, by their degree days: measured for days that passed, normal for
// days to come. 1 when the degree days of either day are not known.
func (m *gasModel) factor(d, lyd string) float64 {
	h, ok := m.dd.Expected(d)
	h0, ok0 := m.dd.Actual[lyd]
	if !ok || !ok0 {
		return 1
	}
	m0 := m.a + m.b*h0
	if m0 <= 0 {
		return 1
	}
	return math.Min(weatherMaxFactor, math.Max(weatherMinFactor, (m.a+m.b*h)/m0))
}
