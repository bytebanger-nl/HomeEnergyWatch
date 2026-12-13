package thermal

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// cutStore is the store as it was at cut: measurements after it are not
// there (and every measurement read is counted).
type cutStore struct {
	*store.Store
	cut   time.Time
	reads atomic.Int64
}

func (c *cutStore) clamp(to time.Time) time.Time {
	if !c.cut.IsZero() && to.After(c.cut.Add(time.Millisecond)) {
		return c.cut.Add(time.Millisecond)
	}
	return to
}

func (c *cutStore) PluginSeries(ctx context.Context, id, metric string, from, to time.Time, step time.Duration) ([]store.PluginPoint, error) {
	c.reads.Add(1)
	return c.Store.PluginSeries(ctx, id, metric, from, c.clamp(to), step)
}

func (c *cutStore) PluginSamples(ctx context.Context, id, metric string, from, to time.Time) ([]store.PluginSampleAt, error) {
	c.reads.Add(1)
	return c.Store.PluginSamples(ctx, id, metric, from, c.clamp(to))
}

func (c *cutStore) Minutes(ctx context.Context, id string, from, to time.Time) ([]store.Minute, error) {
	c.reads.Add(1)
	return c.Store.Minutes(ctx, id, from, c.clamp(to))
}

func (c *cutStore) Quarters(ctx context.Context, id string, from, to time.Time) ([]store.Quarter, error) {
	c.reads.Add(1)
	return c.Store.Quarters(ctx, id, from, c.clamp(to))
}

func (c *cutStore) ThermalZone(ctx context.Context, id string) (store.ThermalZoneState, error) {
	c.reads.Add(1)
	return c.Store.ThermalZone(ctx, id)
}

// learnedWorld is a world with one zone learned over 14 days and a comfort
// target of 21 °C at 07:00 every day.
func learnedWorld(t *testing.T) (*world, Zone) {
	t.Helper()
	w := newWorld(t, fixOpts{days: 14, kTrue: 0.019, riseFirst: 1.6, evenings: true})
	z := w.create(t)
	ctx := context.Background()
	w.svc.Process(ctx)
	c := z.Config
	c.Comfort.Schedule = []ComfortPeriod{{Days: []int{1, 2, 3, 4, 5, 6, 7}, At: "07:00", TargetC: 21}, {Days: []int{1, 2, 3, 4, 5, 6, 7}, At: "23:00", TargetC: 17}}
	v, err := w.svc.ZoneView(ctx, z.Config.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v, err = w.svc.Update(ctx, z.Config.ID, v.Revision, c); err != nil {
		t.Fatal(err)
	}
	return w, v.Zone
}

// A prognosis as of a past moment is bit for bit what it was with only
// the data known then: later measurements, observations and forecast
// revisions in the store change nothing (§9).
func TestForecastAsOfBitEqual(t *testing.T) {
	w, z := learnedWorld(t)
	ctx := context.Background()
	asOf := fixStart.Add(10*24*time.Hour + 4*time.Hour + 7*time.Minute + 13*time.Second)
	loc := w.wx.loc.Key
	early := forecastFrom(loc, w.fx.obs, asOf.Add(-90*time.Minute), 0.7, 1)
	late := forecastFrom(loc, w.fx.obs, asOf.Add(30*time.Minute), -4, 2)
	w.wx.forecasts = append(w.wx.forecasts, early, late)
	until := asOf.Add(PrognosisHorizon)
	full, fullIn, err := w.svc.Forecast(ctx, z.Config.ID, asOf, until, nil, "prices:1")
	if err != nil {
		t.Fatal(err)
	}
	if full.Gate != GateOK || len(full.Path.Ends) != 96 || full.KWh == nil {
		t.Fatalf("prognosis %s %q, %d steps", full.Gate, full.GateReason, len(full.Path.Ends))
	}
	if fullIn.Weather.Revision == nil || *fullIn.Weather.Revision != 1 || fullIn.OutdoorSource != OutdoorForecast {
		t.Fatalf("weather %+v %s", fullIn.Weather, fullIn.OutdoorSource)
	}
	// the reference plan heats before the 07:00 target
	on := false
	for _, s := range fullIn.Plan {
		if len(s.On) > 0 && s.At.Before(asOf.Truncate(24*time.Hour).Add(7*time.Hour)) {
			on = true
		}
	}
	if !on {
		t.Fatal("the reference plan does not heat for the target")
	}

	// the same as of the moment, with nothing later in the store or the
	// weather
	cs := &cutStore{Store: w.st, cut: asOf}
	past := newFakeWeather(nil)
	for _, o := range w.fx.obs {
		if !o.At.After(asOf) {
			past.obs = append(past.obs, o)
		}
	}
	past.forecasts = append(past.forecasts, early)
	svc := &Service{Store: cs, Weather: past, Devices: w.svc.Devices, Loc: time.UTC, Now: w.svc.Now}
	cut, cutIn, err := svc.Forecast(ctx, z.Config.ID, asOf, until, nil, "prices:1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(full, cut) || !reflect.DeepEqual(fullIn, cutIn) {
		t.Fatal("the prognosis as of a past moment used later data")
	}

	// Predict reads nothing: no store, no weather, the same result
	cs.reads.Store(0)
	past.reads = 0
	if again := Predict(cutIn); !reflect.DeepEqual(again, cut) {
		t.Fatal("Predict is not deterministic")
	}
	if cs.reads.Load() != 0 || past.reads != 0 {
		t.Fatalf("Predict read the store %d and the weather %d times", cs.reads.Load(), past.reads)
	}
}

// BuildInputs reads only through as-of readers: a forecast issued after
// the moment is never used, a history read after it fails.
func TestBuildInputsGated(t *testing.T) {
	f := genFixture(13, fixOpts{days: 3, step: time.Minute, kTrue: 0.019, riseFirst: 1.6})
	h := newMemHistory(zoneData{temps: blocks(f.room, SensorRoom), sources: []SourceHistory{f.sourceHistory(f.end)}})
	asOf := fixStart.Add(30 * time.Hour)
	wx := newFakeWeather(f.obs)
	wx.forecasts = []*weather.Forecast{forecastFrom(wx.loc.Key, f.obs, asOf.Add(-time.Hour), 0, 7), forecastFrom(wx.loc.Key, f.obs, asOf.Add(time.Minute), 9, 8)}
	k := Range{Med: 0.019, P10: 0.015, P90: 0.023}
	in, err := BuildInputs(context.Background(), h, wx, wx.loc.Key, asOf, asOf.Add(6*time.Hour), Model{K: &k, Representative: true})
	if err != nil {
		t.Fatal(err)
	}
	if in.Weather.Revision == nil || *in.Weather.Revision != 7 || in.Indoor == nil || in.Indoor.At.After(asOf) {
		t.Fatalf("inputs %+v", in)
	}
	if p := Predict(in); p.Gate != GateOK || len(p.Path.Median) != 24 {
		t.Fatalf("prediction %s %q", p.Gate, p.GateReason)
	}
	if _, err := AsOfHistory(h, asOf).States(context.Background(), asOf.Add(time.Second)); err == nil {
		t.Fatal("a state after the moment was read")
	}
}

func TestPredictGates(t *testing.T) {
	k := Range{Med: 0.019, P10: 0.015, P90: 0.023}
	asOf := fixStart
	starts, ends := stepTimes(asOf, asOf.Add(2*time.Hour))
	base := Inputs{AsOf: asOf, Until: asOf.Add(2 * time.Hour), Starts: starts, Ends: ends, Indoor: &Indoor{Value: 19, At: asOf},
		Outdoor: make([]float64, len(starts)), OutdoorErr: make([]float64, len(starts)), Model: Model{K: &k, Representative: true}}
	if p := Predict(base); p.Gate != GateOK || p.TotalKWh == nil || *p.TotalKWh != 0 {
		t.Fatalf("passive %+v", p)
	}
	for name, in := range map[string]Inputs{
		"no k": func() Inputs { x := base; x.Model.K = nil; return x }(),
		"return air": func() Inputs {
			x := base
			x.Model.SensorClass, x.Model.Representative = SensorReturnAir, false
			return x
		}(),
		"no indoor":      func() Inputs { x := base; x.Indoor = nil; return x }(),
		"no outdoor":     func() Inputs { x := base; x.Outdoor = nil; return x }(),
		"unknown source": base.WithPlan([]PlanStep{{At: starts[0], On: []PlanUse{{Source: "airco:x", Mode: ModeHeat}}}}),
	} {
		if p := Predict(in); p.Gate != GateBlocked || p.GateReason == "" || len(p.Path.Median) != 0 {
			t.Fatalf("%s: %+v", name, p)
		}
	}
}

// Prognoses are recorded at most once an hour per zone, evaluated after
// their horizon, and judged in the quality view.
func TestRecordEvaluateQuality(t *testing.T) {
	w, z := learnedWorld(t)
	ctx := context.Background()
	w.now = fixStart.Add(11*24*time.Hour + 3*time.Hour)
	count := func() int {
		t.Helper()
		fs, err := w.svc.Forecasts(ctx, z.Config.ID, fixStart, fixStart.Add(30*24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return len(fs)
	}
	if err := w.svc.recordPrognoses(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 1 {
		t.Fatalf("%d forecasts", n)
	}
	w.now = w.now.Add(30 * time.Minute)
	_ = w.svc.recordPrognoses(ctx)
	if n := count(); n != 1 {
		t.Fatalf("%d forecasts within the hour", n)
	}
	w.now = w.now.Add(45 * time.Minute)
	_ = w.svc.recordPrognoses(ctx)
	if n := count(); n != 2 {
		t.Fatalf("%d forecasts after the hour", n)
	}
	// nothing is evaluated before its horizon
	if err := w.svc.Evaluate(ctx); err != nil {
		t.Fatal(err)
	}
	fs, _ := w.svc.Forecasts(ctx, z.Config.ID, fixStart, fixStart.Add(30*24*time.Hour))
	if fs[0].Outcome != nil {
		t.Fatal("evaluated before the horizon")
	}
	f0 := fs[0]
	if f0.Weather.Revision != nil || f0.ProfileRevision == 0 || f0.ExpectedKWh == nil || len(f0.Series.Targets) == 0 || f0.Gate != GateOK {
		t.Fatalf("recorded %+v", f0)
	}
	w.now = f0.HorizonEnd.Add(time.Hour + 30*time.Minute)
	if err := w.svc.Evaluate(ctx); err != nil {
		t.Fatal(err)
	}
	fs, _ = w.svc.Forecasts(ctx, z.Config.ID, fixStart, fixStart.Add(30*24*time.Hour))
	for _, f := range fs {
		o := f.Outcome
		if o == nil {
			t.Fatal("not evaluated")
		}
		if len(o.TempErr) != len(Horizons) || o.Coverage == nil || *o.Coverage != 1 || o.MeasuredKWh == nil {
			t.Fatalf("outcome %+v", o)
		}
		if o.Executed != ExecutedReference && o.Executed != ExecutedOther {
			t.Fatalf("executed %s", o.Executed)
		}
		// (a plan that was not followed is judged, not excused)
		if e := o.TempErr["1h"]; o.Executed == ExecutedReference && (e > 1 || e < -1) {
			t.Fatalf("1 h error %.2f", e)
		}
	}
	q, err := w.svc.Quality(ctx, z.Config.ID)
	if err != nil {
		t.Fatal(err)
	}
	if q.Evaluated != 2 || q.Calibrated || q.Reason == "" || len(q.Horizons) != len(Horizons) || q.Horizons[0].N != 2 || q.Backtest == nil {
		t.Fatalf("quality %+v", q)
	}
	if _, err := w.svc.Forecasts(ctx, z.Config.ID, fixStart, fixStart.Add(60*24*time.Hour)); err == nil {
		t.Fatal("a too long period was accepted")
	}
	// old forecasts are pruned with their outcomes
	w.now = w.now.Add(ForecastRetention + 24*time.Hour)
	w.svc.afterProcess(ctx)
	if n := count(); n != 0 {
		t.Fatalf("%d forecasts after the retention", n)
	}
}

func TestTargets(t *testing.T) {
	ams, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Skip(err)
	}
	c := Comfort{BandC: 0.5, Schedule: []ComfortPeriod{{Days: []int{1, 2, 3, 4, 5}, At: "07:00", TargetC: 20}, {Days: []int{1, 2, 3, 4, 5, 6, 7}, At: "22:00", TargetC: 16}},
		Away: []Away{{From: time.Date(2026, 12, 16, 0, 0, 0, 0, ams), To: time.Date(2026, 12, 17, 0, 0, 0, 0, ams)}}}
	// Monday 14 .. Thursday 17 December 2026
	ts := Targets(c, time.Date(2026, 12, 14, 0, 0, 0, 0, ams), time.Date(2026, 12, 18, 0, 0, 0, 0, ams), ams)
	var got []string
	for _, x := range ts {
		got = append(got, x.At.In(ams).Format("Mon 15:04")+"-"+x.Until.In(ams).Format("Mon 15:04"))
	}
	want := []string{"Mon 07:00-Mon 22:00", "Mon 22:00-Tue 07:00", "Tue 07:00-Tue 22:00", "Tue 22:00-Wed 07:00", "Thu 07:00-Thu 22:00", "Thu 22:00-Fri 07:00"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("targets %v", got)
	}
}
