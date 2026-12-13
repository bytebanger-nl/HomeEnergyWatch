package thermal

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

func cutSamples(ss []plugin.Sample, at time.Time) []plugin.Sample {
	var out []plugin.Sample
	for _, s := range ss {
		if !s.T.After(at) {
			out = append(out, s)
		}
	}
	return out
}

// world is a gateway with one room sensor and one metered air
// conditioner, filled from a fixture.
type world struct {
	st  *store.Store
	svc *Service
	fx  fixture
	wx  *fakeWeather
	now time.Time
}

var testDevices = []Device{
	{ID: "room", Name: "Kamersensor", Plugin: "tado", RoomSensor: true, RoomMetric: "temp"},
	{ID: "airco", Name: "Airco", Plugin: "mhi", Kind: SourceAirco, LinkSensor: true, OnMetric: "power", ModeMetric: "mode_heat_cool",
		SetpointMetric: "preset", Meter: "meter"},
}

func newWorld(t testing.TB, o fixOpts) *world {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	o.step = 5 * time.Minute
	f := genFixture(11, o)
	ctx := context.Background()
	if err := st.SavePlugin(ctx, store.PluginInstance{ID: "p", Type: "mhi", Name: "P", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"room", "airco"} {
		if err := st.SavePluginDevice(ctx, store.PluginDevice{ID: id, PluginID: "p", Name: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range f.room {
		if err := st.AddPluginSamples(ctx, "room", s.T, []store.PluginSample{{Metric: "temp", Value: s.V}}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range f.on {
		at := f.on[i].T
		if err := st.AddPluginSamples(ctx, "airco", at, []store.PluginSample{{Metric: "power", Value: f.on[i].V},
			{Metric: "mode_heat_cool", Value: f.mode[i].V}, {Metric: "preset", Value: f.setpoint[i].V}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SaveQuarters(ctx, f.quarters); err != nil {
		t.Fatal(err)
	}
	w := &world{st: st, fx: f, wx: newFakeWeather(f.obs), now: f.end.Add(3 * time.Hour)}
	w.svc = &Service{Store: st, Weather: w.wx, Devices: func() []Device { return testDevices }, Loc: time.UTC,
		Now: func() time.Time { return w.now }, ChunkPause: time.Millisecond, Retention: 365 * 24 * time.Hour}
	if err := w.svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) create(t testing.TB) ZoneView {
	t.Helper()
	v, err := w.svc.Create(context.Background(), Config{Name: "Woonkamer", Sensor: "room", Sources: []Source{aircoSrc}})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (w *world) profile(t testing.TB, id string) ProfileView {
	t.Helper()
	p, err := w.svc.Profile(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func deref(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func fv(f appliance.Field) float64 {
	v, _ := f.Value.(float64)
	return v
}

func TestServiceLearnsZone(t *testing.T) {
	w := newWorld(t, fixOpts{days: 14, kTrue: 0.019, riseFirst: 1.6, evenings: true})
	z := w.create(t)
	if z.Status != StatusLearning || !z.LearnFrom.Equal(fixStart) || z.Config.Location != w.wx.loc.Key {
		t.Fatalf("new zone %+v", z)
	}
	ctx := context.Background()
	// the backfill goes in chunks of at most ChunkDays
	more, err := w.svc.Step(ctx, z.Config.ID)
	if err != nil || !more {
		t.Fatalf("first step more=%v err=%v", more, err)
	}
	// (an episode open at the chunk's end is detected again by the next)
	if v := w.profile(t, z.Config.ID); !v.AnalysedTo.After(fixStart.AddDate(0, 0, ChunkDays-1)) || v.AnalysedTo.After(fixStart.AddDate(0, 0, ChunkDays)) {
		t.Fatalf("first chunk to %v", v.AnalysedTo)
	}
	w.svc.Process(ctx)
	p := w.profile(t, z.Config.ID)
	if p.Status != StatusReady || p.Profile == nil {
		t.Fatalf("status %s", p.Status)
	}
	if k := fv(p.Profile.K); k < 0.014 || k > 0.024 || p.Profile.K.Origin != appliance.OriginMeasured {
		t.Fatalf("k %+v", p.Profile.K)
	}
	if len(p.Profile.Sources) != 1 {
		t.Fatalf("sources %+v", p.Profile.Sources)
	}
	sp := p.Profile.Sources[0]
	r, _ := sp.field(FieldRise60)
	if v := fv(r); v < 1.3 || v > 1.7 || !sp.Capability.Prognosis || sp.Capability.Energy != EnergyMetered || sp.Capability.Cost != CostRun {
		t.Fatalf("source %+v", sp)
	}
	if len(p.Episodes) == 0 || len(p.Episodes) > MaxEpisodesShown || p.Episodes[0].Start.Before(p.Episodes[len(p.Episodes)-1].Start) {
		t.Fatalf("episodes %d", len(p.Episodes))
	}
	if p.Profile.Backtest == nil || len(p.Profile.Backtest.Horizons) != len(Horizons) || p.Profile.Backtest.HorizonsAt == nil {
		t.Fatalf("backtest %+v", p.Profile.Backtest)
	}
	for _, h := range p.Profile.Backtest.Horizons {
		t.Logf("%+v model=%v pers=%v yest=%v cov=%v", h, deref(h.Model), deref(h.Persistence), deref(h.Yesterday), deref(h.Coverage))
	}
	if h := p.Profile.Backtest.Horizons[0]; h.N < minHorizonN || h.Model == nil || p.Profile.Backtest.Outdoor[OutdoorPersistence] == 0 {
		t.Fatalf("1 h horizon %+v, outdoor %v", h, p.Profile.Backtest.Outdoor)
	}
	// caught up: another pass publishes nothing new
	rev := p.ProfileRevision
	w.svc.Process(ctx)
	if p2 := w.profile(t, z.Config.ID); p2.ProfileRevision != rev {
		t.Fatalf("revision %d -> %d without new data", rev, p2.ProfileRevision)
	}
}

// A pinned manual value wins over what is learned and survives a
// re-analysis and a reset without clear_manual; reset with clear_manual
// drops it. The measurements are never touched.
func TestServiceManualPinned(t *testing.T) {
	w := newWorld(t, fixOpts{days: 10, kTrue: 0.019, riseFirst: 1.6})
	z := w.create(t)
	ctx := context.Background()
	w.svc.Process(ctx)
	learned := fv(w.profile(t, z.Config.ID).Profile.K)
	c := z.Config
	c.Manual = map[string]float64{FieldK: 0.03}
	c.Pinned = []string{FieldK}
	cur, _ := w.svc.ZoneView(ctx, z.Config.ID)
	if _, err := w.svc.Update(ctx, z.Config.ID, cur.Revision, c); err != nil {
		t.Fatal(err)
	}
	check := func(want float64, origin appliance.Origin) {
		t.Helper()
		p := w.profile(t, z.Config.ID)
		if fv(p.Profile.K) != want || p.Profile.K.Origin != origin {
			t.Fatalf("k %+v, want %v %s", p.Profile.K, want, origin)
		}
	}
	check(0.03, appliance.OriginManual)
	if err := w.svc.Learn(ctx, z.Config.ID, ActionReanalyse, false); err != nil {
		t.Fatal(err)
	}
	w.svc.Process(ctx)
	check(0.03, appliance.OriginManual)
	if err := w.svc.Learn(ctx, z.Config.ID, ActionReset, false); err != nil {
		t.Fatal(err)
	}
	if p := w.profile(t, z.Config.ID); p.Status != StatusLearning || len(p.Episodes) != 0 {
		t.Fatalf("after reset %s, %d episodes", p.Status, len(p.Episodes))
	}
	w.svc.Process(ctx)
	check(0.03, appliance.OriginManual)
	if err := w.svc.Learn(ctx, z.Config.ID, ActionReset, true); err != nil {
		t.Fatal(err)
	}
	w.svc.Process(ctx)
	check(learned, appliance.OriginMeasured)
	if n, err := w.st.PluginSamples(ctx, "room", "temp", fixStart, w.now); err != nil || len(n) != len(w.fx.room) {
		t.Fatalf("measurements %d, %v", len(n), err)
	}
}

func TestServicePauseResume(t *testing.T) {
	w := newWorld(t, fixOpts{days: 3, kTrue: 0.019, riseFirst: 1.6})
	z := w.create(t)
	ctx := context.Background()
	if err := w.svc.Learn(ctx, z.Config.ID, ActionPause, false); err != nil {
		t.Fatal(err)
	}
	w.svc.Process(ctx)
	p := w.profile(t, z.Config.ID)
	if p.Status != StatusPaused || p.Profile != nil {
		t.Fatalf("paused %s %v", p.Status, p.Profile)
	}
	if err := w.svc.Learn(ctx, z.Config.ID, ActionResume, false); err != nil {
		t.Fatal(err)
	}
	w.svc.Process(ctx)
	if p := w.profile(t, z.Config.ID); p.Profile == nil || p.Status == StatusPaused {
		t.Fatalf("resumed %s", p.Status)
	}
	if err := w.svc.Learn(ctx, z.Config.ID, "wipe", false); !errors.As(err, new(InvalidError)) {
		t.Fatalf("unknown action: %v", err)
	}
}

// A late or corrected KNMI hour before the watermark analyses that range
// again; one after it changes nothing.
func TestServiceTouchLateWeather(t *testing.T) {
	w := newWorld(t, fixOpts{days: 4, kTrue: 0.019, riseFirst: 1.6})
	z := w.create(t)
	ctx := context.Background()
	w.svc.Process(ctx)
	before := w.profile(t, z.Config.ID)
	if len(w.svc.due(ctx)) != 0 {
		t.Fatal("due after the backfill")
	}
	w.svc.Touch(w.wx.loc.Key, w.now.Add(time.Hour))
	w.svc.Touch("knmi:999", fixStart)
	if len(w.svc.due(ctx)) != 0 {
		t.Fatal("touched by a later hour or another location")
	}
	// a corrected hour: the outdoor temperature of day 2 was 3 °C higher
	at := fixStart.Add(2 * 24 * time.Hour)
	for i := range w.wx.obs {
		if !w.wx.obs[i].At.Before(at) && w.wx.obs[i].At.Before(at.Add(24*time.Hour)) {
			w.wx.obs[i].TempC = fptr(*w.wx.obs[i].TempC + 3)
		}
	}
	w.svc.Touch(w.wx.loc.Key, at)
	st, err := w.st.ThermalZone(ctx, z.Config.ID)
	if err != nil || st.Profile.DirtyFrom == nil || !st.Profile.DirtyFrom.Equal(at) {
		t.Fatalf("dirty not stored %+v %v", st.Profile, err)
	}
	w.svc.Process(ctx)
	after := w.profile(t, z.Config.ID)
	if after.ProfileRevision == before.ProfileRevision {
		t.Fatal("not analysed again")
	}
	changed := false
	for _, e := range after.Episodes {
		if e.Kind == EpisodePassive && !e.Start.Before(at) && e.Start.Before(at.Add(24*time.Hour)) {
			for _, b := range before.Episodes {
				if b.Start.Equal(e.Start) && b.Kind == e.Kind && *b.TOut != *e.TOut {
					changed = true
				}
			}
		}
	}
	if !changed {
		t.Fatal("the corrected outdoor temperature was not used")
	}
}

// A change marked while a step runs is not lost: the step publishes, the
// zone stays dirty and the next pass analyses again.
func TestServiceTouchDuringStep(t *testing.T) {
	w := newWorld(t, fixOpts{days: 3, kTrue: 0.019, riseFirst: 1.6})
	z := w.create(t)
	ctx := context.Background()
	w.svc.Process(ctx)
	if err := w.svc.Learn(ctx, z.Config.ID, ActionReanalyse, false); err != nil {
		t.Fatal(err)
	}
	touched := false
	w.svc.beforePublish = func(id string) {
		if !touched {
			touched = true
			w.svc.Touch(w.wx.loc.Key, fixStart.Add(24*time.Hour))
		}
	}
	if _, err := w.svc.Step(ctx, z.Config.ID); err != nil {
		t.Fatal(err)
	}
	st, err := w.st.ThermalZone(ctx, z.Config.ID)
	if err != nil || st.Profile.DirtyFrom == nil {
		t.Fatalf("the change during the step was lost: %+v %v", st.Profile, err)
	}
	w.svc.Process(ctx)
	if st, _ := w.st.ThermalZone(ctx, z.Config.ID); st.Profile.DirtyFrom != nil {
		t.Fatal("still dirty after the next pass")
	}
}

// A reset while a step runs wins: the step's publication is refused.
func TestServiceResetDuringStep(t *testing.T) {
	w := newWorld(t, fixOpts{days: 3, kTrue: 0.019, riseFirst: 1.6})
	z := w.create(t)
	ctx := context.Background()
	w.svc.beforePublish = func(id string) {
		w.svc.beforePublish = nil
		if err := w.svc.Learn(ctx, id, ActionReset, false); err != nil {
			t.Error(err)
		}
	}
	if _, err := w.svc.Step(ctx, z.Config.ID); !errors.Is(err, store.ErrStale) {
		t.Fatalf("publication after a reset: %v", err)
	}
	if p := w.profile(t, z.Config.ID); p.Profile != nil || len(p.Episodes) != 0 {
		t.Fatal("published over a reset")
	}
}

func TestServiceZoneValidation(t *testing.T) {
	w := newWorld(t, fixOpts{days: 1, kTrue: 0.019, riseFirst: 1.6})
	ctx := context.Background()
	for _, c := range []Config{
		{Name: "", Sensor: "room"},
		{Name: "X", Sensor: "nope"},
		{Name: "X", Sensor: "airco"}, // no room metric
		{Name: "X", Sensor: "room", Sources: []Source{{Kind: SourceRadiator, DeviceID: "airco"}}},
		{Name: "X", Sensor: "room", CoupledWith: []string{"other"}},
	} {
		if _, err := w.svc.Create(ctx, c); !errors.As(err, new(InvalidError)) {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	z := w.create(t)
	if _, err := w.svc.Create(ctx, Config{Name: "woonkamer", Sensor: "room"}); !errors.As(err, new(InvalidError)) {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := w.svc.Update(ctx, z.Config.ID, z.Revision+1, z.Config); !errors.Is(err, ErrStale) {
		t.Fatalf("stale update: %v", err)
	}
	if err := w.svc.Delete(ctx, z.Config.ID, z.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.ZoneView(ctx, z.Config.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
	if w.svc.HasZones() {
		t.Fatal("zones after delete")
	}
}

// The backtest reads nothing after its origin: with the history and the
// weather cut at the origin it gives exactly the same prognosis as with
// everything stored after it, and a read past the origin fails.
func TestBacktestNoLookAhead(t *testing.T) {
	f := genFixture(12, fixOpts{days: 10, step: time.Minute, kTrue: 0.019, riseFirst: 1.6, evenings: true})
	res := f.detect(fixStart.Add(6*time.Hour), f.end, false)
	p := Learn(LearnInput{Now: f.end, Episodes: res.Episodes, Sources: []Source{aircoSrc}, Sensor: SensorState{Class: SensorRoom, Representative: true}})
	m := modelOf(&p, false, MinEvidence)
	if m.K == nil {
		t.Fatal("no model")
	}
	full := newMemHistory(zoneData{temps: blocks(f.room, SensorRoom), outdoor: f.obs, sources: []SourceHistory{f.sourceHistory(f.end)}})
	wxFull := newFakeWeather(f.obs)
	loc := wxFull.loc.Key
	for _, o := range []time.Time{fixStart.Add(5*24*time.Hour + 6*time.Hour), fixStart.Add(6*24*time.Hour + 7*time.Hour), fixStart.Add(7*24*time.Hour + 22*time.Hour)} {
		cut := newMemHistory(zoneData{temps: blocks(cutSamples(f.room, o), SensorRoom), sources: []SourceHistory{f.sourceHistory(o.Add(time.Nanosecond))}})
		var wo = newFakeWeather(nil)
		for _, x := range f.obs {
			if !x.At.After(o) {
				wo.obs = append(wo.obs, x)
			}
		}
		wxFull.forecasts = []*weather.Forecast{forecastFrom(loc, f.obs, o.Add(-2*time.Hour), 0.5, 1), forecastFrom(loc, f.obs, o.Add(time.Hour), -3, 2)}
		wo.forecasts = wxFull.forecasts[:1]
		a, err := backtestPath(context.Background(), AsOfHistory(full, o), wxFull, loc, o, m, 24*time.Hour)
		if err != nil || a == nil {
			t.Fatalf("full %v %v", a, err)
		}
		b, err := backtestPath(context.Background(), AsOfHistory(cut, o), wo, loc, o, m, 24*time.Hour)
		if err != nil || b == nil {
			t.Fatalf("cut %v %v", b, err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("origin %v: the prognosis used later data", o)
		}
		if a.outdoor != OutdoorForecast {
			t.Fatalf("outdoor %s", a.outdoor)
		}
		if _, err := AsOfHistory(full, o).Temp(context.Background(), o.Add(time.Minute)); !errors.Is(err, ErrAfterAsOf) {
			t.Fatalf("read after the origin: %v", err)
		}
	}
}

// The zones learn from the measurement source (the KNMI station), not the
// forecast point: setting, moving or clearing the user's own place keeps
// the profile, its epoch and status, also for a zone stored before the
// point existed and after a restart; another station analyses again.
func TestServiceWeatherPointKeepsProfile(t *testing.T) {
	w := newWorld(t, fixOpts{days: 10, kTrue: 0.019, riseFirst: 1.6})
	z := w.create(t)
	ctx := context.Background()
	w.svc.Process(ctx)
	before := w.profile(t, z.Config.ID)
	if before.Status == StatusLearning || before.Status == StatusRelearning || before.Config.Location != "knmi:260" {
		t.Fatalf("before: %s at %q", before.Status, before.Config.Location)
	}
	same := func(step string) {
		t.Helper()
		if due := w.svc.due(ctx); len(due) != 0 {
			t.Fatalf("%s: due %v", step, due)
		}
		w.svc.Process(ctx)
		p := w.profile(t, z.Config.ID)
		if p.LearnEpoch != before.LearnEpoch || p.Status != before.Status || p.ProfileRevision != before.ProfileRevision ||
			p.Revision != before.Revision || p.Config.Location != "knmi:260" {
			t.Fatalf("%s: epoch %d->%d status %s->%s profile %d->%d zone %d->%d at %q", step, before.LearnEpoch, p.LearnEpoch,
				before.Status, p.Status, before.ProfileRevision, p.ProfileRevision, before.Revision, p.Revision, p.Config.Location)
		}
	}
	station := w.wx.loc
	w.wx.loc = station.At(weather.Point{Lat: 52.09, Lon: 5.12})
	same("place set")
	w.wx.loc = station.At(weather.Point{Lat: 52.37, Lon: 4.89})
	same("place moved")
	// a measured hour of the station still reaches the zone
	w.svc.Touch(w.wx.loc.MeasureKey(), fixStart.Add(24*time.Hour))
	if due := w.svc.due(ctx); len(due) != 1 {
		t.Fatalf("touch under the station key: due %v", due)
	}
	w.svc.Process(ctx)
	before = w.profile(t, z.Config.ID)
	// a restart with a place set: the stored zone ("knmi:260", as every zone
	// before this change) is at the same source
	w.svc = &Service{Store: w.st, Weather: w.wx, Devices: func() []Device { return testDevices }, Loc: time.UTC,
		Now: func() time.Time { return w.now }, ChunkPause: time.Millisecond, Retention: 365 * 24 * time.Hour}
	if err := w.svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	same("restart with a place")
	w.wx.loc = station
	same("place cleared")

	// another station is another source: learning starts over
	w.wx.loc = weather.StationLocation(344).At(weather.Point{Lat: 52.09, Lon: 5.12})
	if due := w.svc.due(ctx); len(due) != 1 {
		t.Fatalf("other station: due %v", due)
	}
	if _, err := w.svc.Step(ctx, z.Config.ID); err != nil {
		t.Fatal(err)
	}
	p := w.profile(t, z.Config.ID)
	if p.LearnEpoch == before.LearnEpoch || p.Config.Location != "knmi:344" {
		t.Fatalf("other station: epoch %d->%d at %q status %s", before.LearnEpoch, p.LearnEpoch, p.Config.Location, p.Status)
	}
}
