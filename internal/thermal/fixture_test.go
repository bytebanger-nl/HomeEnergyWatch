package thermal

import (
	"context"
	"math"
	"math/rand"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// The fixtures are generated (fixed seed), modelled on the measured
// quantities of the research (§4): k 0.019/h ± 20 %, an air conditioner
// heating about +1.5 °C in the first hour, its return air +3.3 °C above the
// room while heating, optionally unmeasured central heating by day. No real
// measurements are in the repository.

var fixStart = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

// fixOpts are the knobs of a fixture.
type fixOpts struct {
	start     time.Time      // first day (zero: fixStart)
	loc       *time.Location // the zone's time zone for detection (nil: UTC)
	days      int
	step      time.Duration // sample spacing
	cvByDay   bool          // unmeasured heat 09-17
	cool      bool          // the air conditioner cools in the afternoons (summer)
	gapDay    int           // a day (index) with a gap in the room samples (0: none)
	gapFrom   int           // its hours [gapFrom, gapTo)
	gapTo     int
	noMeter   bool
	evenings  bool // a second heating run 18:00-20:00 every third day
	kTrue     float64
	riseFirst float64 // °C/h in the first hour on
}

func defaultOpts() fixOpts {
	return fixOpts{days: 21, step: time.Minute, kTrue: 0.019, riseFirst: 1.6, evenings: true}
}

// fixture is a generated history of one room with an air conditioner.
type fixture struct {
	opts      fixOpts
	room      []plugin.Sample // the room sensor (external)
	returnAir []plugin.Sample // the air conditioner's own sensor
	on, mode  []plugin.Sample
	setpoint  []plugin.Sample
	quarters  []store.Quarter
	obs       []weather.Obs
	end       time.Time
}

// outdoorAt is the fixture's outdoor temperature.
func outdoorAt(t time.Time, cool bool) float64 {
	h := float64(t.Hour()) + float64(t.Minute())/60
	base := 4.0
	if cool {
		base = 24
	}
	return base + 4*math.Sin(2*math.Pi*(h-9)/24)
}

// heatingOn reports the fixture's schedule: 06:30-08:45 every day, and
// with evenings 18:00-20:00 every third day; when cooling 13:00-15:00.
func (o fixOpts) heatingOn(t time.Time, day int) (on bool, mode float64) {
	m := t.Hour()*60 + t.Minute()
	if o.cool {
		return m >= 13*60 && m < 15*60, -1
	}
	if m >= 6*60+30 && m < 8*60+45 {
		return true, 1
	}
	if o.evenings && day%3 == 0 && m >= 18*60 && m < 20*60 {
		return true, 1
	}
	return false, 1
}

func genFixture(seed int64, o fixOpts) fixture {
	rng := rand.New(rand.NewSource(seed))
	start := fixStart
	if !o.start.IsZero() {
		start = o.start
	}
	f := fixture{opts: o, end: start.Add(time.Duration(o.days) * 24 * time.Hour)}
	temp := 19.0
	if o.cool {
		temp = 25
	}
	var onFor, offFor time.Duration
	wasOn := false
	kDay := o.kTrue
	quarterKWh := 0.0
	for t := start; t.Before(f.end); t = t.Add(time.Minute) {
		day := int(t.Sub(start) / (24 * time.Hour))
		if t.Hour() == 0 && t.Minute() == 0 {
			kDay = o.kTrue * (1 + 0.2*(2*rng.Float64()-1))
		}
		on, mode := o.heatingOn(t, day)
		tout := outdoorAt(t, o.cool)
		dt := time.Minute.Hours()
		d := -kDay * (temp - tout) * dt
		switch {
		case on && mode > 0:
			rate := o.riseFirst
			if onFor >= time.Hour {
				rate = 0.6
			}
			d = rate*dt - 0.2*kDay*(temp-tout)*dt
			if temp >= 21.5 {
				d = 0
			}
		case on:
			rate := -1.2
			if onFor >= time.Hour {
				rate = -0.5
			}
			d = rate * dt
		case wasOn && offFor < 15*time.Minute:
			d += 0.4 * dt // the fan runs on
		}
		if o.cvByDay && t.Hour() >= 9 && t.Hour() < 17 {
			d += 0.3 * dt
		}
		temp += d
		if on {
			onFor += time.Minute
			offFor = 0
			quarterKWh += 1.0 / 60 // 1 kW
		} else {
			if wasOn {
				offFor = 0
			}
			offFor += time.Minute
			onFor = 0
		}
		wasOn = on
		if t.Minute()%15 == 14 {
			qs := t.Truncate(15 * time.Minute)
			kwh := quarterKWh + 0.002 // standby
			f.quarters = append(f.quarters, store.Quarter{DeviceID: "meter", Start: qs, ImportKWh: fptr(round(kwh, 4)),
				Quality: history.QualityComplete, Coverage: 1, Source: store.SourceMeasured})
			quarterKWh = 0
		}
		if t.Minute() == 0 {
			f.obs = append(f.obs, weather.Obs{At: t, TempC: fptr(round(tout, 1)), Origin: weather.OriginMeasured, Source: "knmi"})
		}
		if t.Sub(t.Truncate(o.step)) != 0 {
			continue
		}
		v := 0.0
		if on {
			v = 1
		}
		f.on = append(f.on, plugin.Sample{T: t, V: v})
		f.mode = append(f.mode, plugin.Sample{T: t, V: mode})
		f.setpoint = append(f.setpoint, plugin.Sample{T: t, V: 21})
		ra := temp - 2.5
		if on {
			ra = temp + 3.3
		}
		f.returnAir = append(f.returnAir, plugin.Sample{T: t, V: round(ra, 2)})
		if o.gapDay > 0 && day == o.gapDay && t.Hour() >= o.gapFrom && t.Hour() < o.gapTo {
			continue
		}
		f.room = append(f.room, plugin.Sample{T: t, V: round(temp+0.03*rng.NormFloat64(), 2)})
	}
	if o.noMeter {
		f.quarters = nil
	}
	return f
}

// blocks turns samples into 5-minute block means (as store.PluginSeries).
func blocks(ss []plugin.Sample, cls string) []Point {
	sum := map[int64][2]float64{}
	var keys []int64
	for _, s := range ss {
		b := s.T.Truncate(Block).Unix()
		v, ok := sum[b]
		if !ok {
			keys = append(keys, b)
		}
		sum[b] = [2]float64{v[0] + s.V, v[1] + 1}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	out := make([]Point, 0, len(keys))
	for _, k := range keys {
		v := sum[k]
		out = append(out, Point{At: time.Unix(k, 0).UTC().Add(Block / 2), V: v[0] / v[1], Class: cls})
	}
	return out
}

var aircoSrc = Source{Kind: SourceAirco, DeviceID: "airco"}

// sourceHistory is the air conditioner's history of the fixture up to to.
func (f fixture) sourceHistory(to time.Time) SourceHistory {
	cut := func(ss []plugin.Sample) []plugin.Sample {
		var out []plugin.Sample
		for _, s := range ss {
			if s.T.Before(to) {
				out = append(out, s)
			}
		}
		return out
	}
	on, mode := cut(f.on), cut(f.mode)
	h := SourceHistory{Source: aircoSrc, Has: len(on) > 0, Raw: on, Mode: mode, Setpoints: cut(f.setpoint),
		Metered: f.quarters != nil}
	h.On = plugin.OnPeriods(on, mode, to)
	for _, q := range f.quarters {
		if q.Start.Before(to) {
			h.Quarters = append(h.Quarters, q)
		}
	}
	return h
}

// detectAll runs one detection over the fixture's whole history.
func (f fixture) detect(from, to time.Time, cvUnknown bool) DetectResult {
	return Detect(DetectInput{From: from, To: to, Temps: blocks(f.room, SensorRoom), Outdoor: f.obs,
		Sources: []SourceHistory{f.sourceHistory(to)}, CVUnknown: cvUnknown, Loc: f.location()})
}

// location is the time zone detection runs in.
func (f fixture) location() *time.Location {
	if f.opts.loc != nil {
		return f.opts.loc
	}
	return time.UTC
}

// fakeWeather is a weather.Reader on fixed data.
type fakeWeather struct {
	loc       weather.Location
	obs       []weather.Obs
	forecasts []*weather.Forecast
	reads     int
}

func newFakeWeather(obs []weather.Obs) *fakeWeather {
	return &fakeWeather{loc: weather.StationLocation(260), obs: obs}
}

func (w *fakeWeather) Location(context.Context) weather.Location { return w.loc }

func (w *fakeWeather) ForecastAsOf(_ context.Context, location string, asOf time.Time) (*weather.Forecast, error) {
	w.reads++
	var best *weather.Forecast
	for _, f := range w.forecasts {
		// like weather.Service: the forecasts of the measurement source
		// (the station or any point of it)
		if weather.MeasureKeyOf(f.Location) == weather.MeasureKeyOf(location) && (asOf.IsZero() || !f.IssuedAt.After(asOf)) && (best == nil || f.IssuedAt.After(best.IssuedAt)) {
			best = f
		}
	}
	return best, nil
}

func (w *fakeWeather) Observations(_ context.Context, location string, from, to time.Time) ([]weather.Obs, error) {
	w.reads++
	if weather.MeasureKeyOf(location) != w.loc.MeasureKey() {
		return nil, nil
	}
	var out []weather.Obs
	for _, o := range w.obs {
		if o.At.After(from) && !o.At.After(to) {
			out = append(out, o)
		}
	}
	return out, nil
}

func (w *fakeWeather) ForecastErrors(context.Context, string, time.Time, time.Duration) ([]weather.HorizonError, error) {
	return nil, nil
}

// forecastFrom makes a forecast revision issued at t from the fixture's
// truth (the hours after t), shifted by bias.
func forecastFrom(loc string, obs []weather.Obs, t time.Time, bias float64, rev int64) *weather.Forecast {
	f := &weather.Forecast{Revision: rev, Location: loc, Source: "openmeteo", Model: "knmi_seamless", IssuedAt: t, FetchedAt: t}
	for _, o := range obs {
		if !o.At.Before(t.Truncate(time.Hour)) && o.At.Before(t.Add(48*time.Hour)) && o.TempC != nil {
			f.Hours = append(f.Hours, weather.Hour{ValidAt: o.At, TempC: fptr(*o.TempC + bias)})
		}
	}
	return f
}
