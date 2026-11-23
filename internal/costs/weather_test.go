package costs

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/forecast"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

type fakeWeather struct{ dd *weather.Degrees }

func (w fakeWeather) DegreeDays(context.Context, time.Time, time.Time) (*weather.Degrees, error) {
	return w.dd, nil
}

// The gas forecast follows degree days: last year's days are scaled from
// last year's weather to normal weather, and the trend compares this period
// with what last year's days would have used in this period's weather.
func TestForecastFollowsWeather(t *testing.T) {
	now := date(2026, 3, 5)
	// degree days of a day of the year: cold in winter, none in summer
	season := func(d time.Time) float64 {
		return math.Max(0, 9+9*math.Cos(2*math.Pi*float64(d.YearDay()-15)/365))
	}
	lastYear := func(d time.Time) float64 { return season(d) }
	thisYear := func(d time.Time) float64 { return math.Max(0, season(d)-3) } // a mild winter
	normal := func(d time.Time) float64 { return season(d) + 2 }              // colder than last year
	gasOf := func(h float64) float64 { return 1 + 0.5*h }                     // m³ per day

	dd := &weather.Degrees{Station: 260, StationName: "De Bilt", Actual: map[string]float64{}, Normal: map[string]float64{}, NormalFrom: 2006, NormalTo: 2025}
	for d := date(2024, 1, 1); d.Year() == 2024; d = d.AddDate(0, 0, 1) {
		dd.Normal[d.Format("01-02")] = normal(d)
	}
	setup := func(t *testing.T) *fixture {
		fx := newFixture(t, now)
		fx.contract(t, Contract{Name: "Vast", Start: "2026-01-01", Type: TypeFixed,
			Electricity: Electricity{RateCt: 30, TaxCt: 10}, Gas: Gas{RateCt: 120, TaxCt: 60},
			Advance: &Advance{Amounts: []AdvanceAmount{{From: "2026-01-01", EUR: 150}}}})
		var qs []store.Quarter
		add := func(d time.Time, gas float64) {
			for q := d; q.Before(d.AddDate(0, 0, 1)); q = q.Add(15 * time.Minute) {
				qs = append(qs, store.Quarter{Start: q, ImportKWh: f(0.1), ExportKWh: f(0), GasM3: f(gas / 96)})
			}
		}
		for d := date(2025, 1, 1); d.Before(date(2026, 1, 1)); d = d.AddDate(0, 0, 1) {
			dd.Actual[d.Format(dateLayout)] = lastYear(d)
			add(d, gasOf(lastYear(d)))
		}
		for d := date(2026, 1, 1); d.Before(now); d = d.AddDate(0, 0, 1) {
			dd.Actual[d.Format(dateLayout)] = thisYear(d)
			add(d, 0.9*gasOf(thisYear(d))) // 10% less in the same weather
		}
		fx.quarters(t, qs...)
		fx.c.Forecast = &forecast.Service{Store: fx.st}
		fx.c.Weather = fakeWeather{dd}
		return fx
	}
	var want, plain float64 // the rest of the period
	for d := now; d.Before(date(2027, 1, 1)); d = d.AddDate(0, 0, 1) {
		want += 0.9 * gasOf(normal(d))
		plain += gasOf(lastYear(d.AddDate(-1, 0, 0)))
	}

	t.Run("on", func(t *testing.T) {
		fx := setup(t)
		st, err := fx.c.Advance(context.Background(), "p1")
		if err != nil || st.Forecast == nil {
			t.Fatalf("%v %+v", err, st)
		}
		fc := st.Forecast
		if math.Abs(fc.GasM3-want) > 0.005*want {
			t.Fatalf("gas %v, want %v", fc.GasM3, want)
		}
		if u := used(fc.Method.Percentages, "trend_gas"); u == nil || math.Abs(u.Pct+10) > 0.15 {
			t.Fatalf("trend %+v", u)
		}
		u := used(fc.Method.Percentages, "weather_gas")
		if u == nil || u.Source != forecast.SourceComputed || u.Pct <= 0 {
			t.Fatalf("weather %+v", u)
		}
		w := fc.Method.Weather
		if w == nil || !w.Applied || math.Abs(w.BaseM3-1) > 0.01 || math.Abs(w.PerDegreeDayM3-0.5) > 0.001 || w.Days != 365 || w.DegreeDays <= w.LastDegreeDays {
			t.Fatalf("method %+v", w)
		}
	})
	t.Run("off", func(t *testing.T) {
		fx := setup(t)
		off := false
		if err := fx.c.Forecast.Save(context.Background(), forecast.Settings{Weather: &off}); err != nil {
			t.Fatal(err)
		}
		st, _ := fx.c.Advance(context.Background(), "p1")
		fc := st.Forecast
		// the trend is then the plain ratio of the compared days, the rest
		// follows last year's weather
		var cur, ly float64
		for d := date(2026, 1, 1); d.Before(now); d = d.AddDate(0, 0, 1) {
			cur += 0.9 * gasOf(thisYear(d))
			ly += gasOf(lastYear(d.AddDate(-1, 0, 0)))
		}
		if exp := plain * cur / ly; math.Abs(fc.GasM3-exp) > 0.005*exp {
			t.Fatalf("gas %v, want %v", fc.GasM3, exp)
		}
		if u := used(fc.Method.Percentages, "weather_gas"); u == nil || u.Source != forecast.SourceSetting || u.Auto == nil || *u.Auto <= 0 {
			t.Fatalf("weather %+v", u)
		}
		if fc.Method.Weather == nil || fc.Method.Weather.Applied {
			t.Fatalf("method %+v", fc.Method.Weather)
		}
	})
	t.Run("no degree days", func(t *testing.T) {
		fx := setup(t)
		fx.c.Weather = fakeWeather{}
		st, _ := fx.c.Advance(context.Background(), "p1")
		if used(st.Forecast.Method.Percentages, "weather_gas") != nil || st.Forecast.Method.Weather != nil {
			t.Fatalf("%+v", st.Forecast.Method)
		}
	})
}
