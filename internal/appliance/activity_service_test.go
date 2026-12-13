package appliance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// acStep is the sample spacing of the simulated air conditioner "ac".
const acStep = 15 * time.Minute

// acWorld is a store with an air conditioner "ac" (MHI) that heats every
// evening from 18:00 for a while that shrinks as it gets warmer, cools the
// last days, and a socket "skt" that measures it.
type acWorld struct {
	st    *store.Store
	from  time.Time
	now   time.Time
	days  int
	temps map[string]float64
}

// acOn is how long the unit runs on day d.
// It stays at least two samples long (plugin.MinOnSamples).
func acOn(d int) time.Duration {
	return max(6*time.Hour-time.Duration(d)*15*time.Minute, plugin.MinOnSamples*acStep)
}

// acMode is the mode metric of day d: heat, the last two days cool.
func (w *acWorld) acMode(d int) float64 {
	if d >= w.days-2 {
		return -1
	}
	return 1
}

func newACWorld(t *testing.T, days int) *acWorld {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	from := time.Date(2027, 1, 4, 0, 0, 0, 0, ams)
	w := &acWorld{st: st, from: from, now: from.AddDate(0, 0, days), days: days, temps: map[string]float64{}}
	if err := st.SavePlugin(ctx, store.PluginInstance{ID: "mhi", Type: "mhi", Name: "MHI", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"ac", "ac2"} {
		if err := st.SavePluginDevice(ctx, store.PluginDevice{ID: id, PluginID: "mhi", Name: "Airco " + id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	var qs []store.Quarter
	for d := 0; d < days; d++ {
		day := from.AddDate(0, 0, d)
		w.temps[day.Format(time.DateOnly)] = float64(d) * 0.5
		for t0 := day; t0.Before(day.AddDate(0, 0, 1)); t0 = t0.Add(acStep) {
			on := between(t0, day, 18*time.Hour, 18*time.Hour+acOn(d))
			v, kwh := 0.0, 0.002
			if on {
				v, kwh = 1, 0.3
			}
			if err := st.AddPluginSamples(ctx, "ac", t0, []store.PluginSample{{Metric: "power", Value: v}, {Metric: "mode_heat_cool", Value: w.acMode(d)}}); err != nil {
				t.Fatal(err)
			}
			qs = append(qs, store.Quarter{DeviceID: "skt", Start: t0.UTC(), ImportKWh: &kwh, Quality: history.QualityComplete, Coverage: 1, Source: store.SourceMeasured})
		}
	}
	if err := st.SaveQuarters(ctx, qs); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *acWorld) service() *Service {
	return &Service{Store: w.st, Loc: ams, Now: func() time.Time { return w.now },
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Device: func(id string) (DeviceInfo, bool) { return DeviceInfo{Kind: "socket", Name: "Stekker"}, id == "skt" },
		Activity: func() []ActivitySource {
			return []ActivitySource{{ID: "ac", Name: "Airco ac", Plugin: "MHI", OnMetric: "power", ModeMetric: "mode_heat_cool"},
				{ID: "ac2", Name: "Airco ac2", Plugin: "MHI", OnMetric: "power", ModeMetric: "mode_heat_cool"}}
		},
		Temps: func(_ context.Context, _, _ time.Time) (map[string]float64, error) { return w.temps, nil }}
}

func (w *acWorld) create(t *testing.T, s *Service, c Config) Appliance {
	t.Helper()
	ctx := context.Background()
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := s.Create(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	s.Process(ctx)
	return a
}

func field(e Effective, key string) Field {
	for _, f := range e.Fields {
		if f.Key == key {
			return f
		}
	}
	return Field{}
}

func TestActivityWithoutMeterManualPower(t *testing.T) {
	w := newACWorld(t, 16)
	s := w.service()
	pw := 1.5
	a := w.create(t, s, Config{Name: "Airco", Type: TypeAirco, Activity: &ActivityRef{PluginDeviceID: "ac"}, Manual: Manual{PowerKW: &pw}})
	ctx := context.Background()
	evs, err := w.st.ApplianceEvents(ctx, a.Config.ID, w.from, w.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != w.days {
		t.Fatalf("%d activity moments, want one per day (%d)", len(evs), w.days)
	}
	for d, e := range evs {
		if e.Origin != EventActivity || e.KWh != nil || !e.Start.Equal(w.from.AddDate(0, 0, d).Add(18*time.Hour)) ||
			e.End.Sub(e.Start) != acOn(d) || e.Mode != ModeOther && e.Mode != ModeHeat && e.Mode != ModeCool {
			t.Fatalf("moment %d: %+v", d, e)
		}
	}
	eff, err := s.Effective(ctx, a.Config.ID)
	if err != nil {
		t.Fatal(err)
	}
	hours := field(eff, FieldActiveHoursDay)
	if hours.Origin != OriginMeasured || !hours.Confidence.AtLeast(ConfidenceMedium) || hours.Sample != w.days {
		t.Fatalf("active hours %+v", hours)
	}
	h, _ := number(hours.Value)
	if week, _ := number(field(eff, FieldActiveHoursWeek).Value); math.Abs(week-h*daysPerWeek) > 0.01 {
		t.Fatalf("hours per week %v, want 7 × %v", week, h)
	}
	if pw := field(eff, FieldPerWeek); pw.Origin != OriginMeasured || pw.Value != 7.0 {
		t.Fatalf("periods per week %+v, want 7 measured", pw)
	}
	// the energy is an assumption: the power × the hours on, never measured
	e := field(eff, FieldKWhPerDay)
	if e.Origin != OriginManual || e.Value != round(1.5*h, valueDigits) || eff.Energy.Origin != OriginManual || !eff.Energy.Known {
		t.Fatalf("energy %+v (%+v), want 1.5 kW × %v h as manual", e, eff.Energy, h)
	}
	if eff.Profile.Fields[FieldKWhPerDay].Origin != OriginUnknown || eff.Profile.Temp != nil {
		t.Fatalf("learned energy %+v / temperature %+v, want none without a meter", eff.Profile.Fields[FieldKWhPerDay], eff.Profile.Temp)
	}
	// without a manual power the energy is unknown
	cfg := eff.Config
	cfg.Manual.PowerKW = nil
	if _, err := s.Update(ctx, a.Config.ID, eff.Revision, cfg); err != nil {
		t.Fatal(err)
	}
	eff, _ = s.Effective(ctx, a.Config.ID)
	if eff.Energy.Known || field(eff, FieldKWhPerDay).Value != nil {
		t.Fatalf("energy without manual power %+v", field(eff, FieldKWhPerDay))
	}
}

func TestActivityWithMeterAndModes(t *testing.T) {
	w := newACWorld(t, 24)
	s := w.service()
	a := w.create(t, s, Config{Name: "Airco", Type: TypeAirco, Source: &SourceRef{DeviceID: "skt"}, Activity: &ActivityRef{PluginDeviceID: "ac"}})
	ctx := context.Background()
	evs, err := w.st.ApplianceEvents(ctx, a.Config.ID, w.from, w.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != w.days {
		t.Fatalf("%d moments, want %d", len(evs), w.days)
	}
	for d, e := range evs {
		want := round(acOn(d).Hours()*1.2, kwhDigits)
		mode := ModeHeat
		if d >= w.days-2 {
			mode = ModeCool
		}
		if e.KWh == nil || *e.KWh != want || e.Mode != mode {
			t.Fatalf("moment %d: kWh %v mode %q, want %g %q", d, e.KWh, e.Mode, want, mode)
		}
	}
	eff, err := s.Effective(ctx, a.Config.ID)
	if err != nil {
		t.Fatal(err)
	}
	if e := field(eff, FieldKWhPerDay); e.Origin != OriginMeasured || !e.Confidence.AtLeast(ConfidenceMedium) {
		t.Fatalf("energy per day %+v, want measured", e)
	}
	p := eff.Profile
	if p.Temp == nil || p.Temp.Mode == nil || *p.Temp.Mode != ModeHeat || p.Temp.Slope >= 0 || len(p.Temps) != 2 {
		t.Fatalf("temperature %+v (%d per mode), want heating dominant, falling with the temperature", p.Temp, len(p.Temps))
	}
	if *p.Temps[1].Mode != ModeCool {
		t.Fatalf("second relation %q, want cool", *p.Temps[1].Mode)
	}
	v, err := s.ProfileView(ctx, a.Config.ID, "")
	if err != nil || len(v.Temperatures) != 2 || v.Events[0].Mode != ModeCool || v.Events[0].Origin != EventActivity {
		t.Fatalf("view %v: %d relations, newest %+v", err, len(v.Temperatures), v.Events[0])
	}
}

func TestActivityRetentionIdempotent(t *testing.T) {
	w := newACWorld(t, 16)
	s := w.service()
	a := w.create(t, s, Config{Name: "Airco", Type: TypeAirco, Activity: &ActivityRef{PluginDeviceID: "ac"}})
	ctx := context.Background()
	before, err := w.st.ApplianceEvents(ctx, a.Config.ID, w.from, w.now)
	if err != nil {
		t.Fatal(err)
	}
	cov, err := w.st.ApplianceCoverage(ctx, a.Config.ID, "2000-01-01", "2100-01-01")
	if err != nil {
		t.Fatal(err)
	}
	// the samples are pruned with the minute data, to the middle of a day
	cut := w.from.AddDate(0, 0, 8).Add(12 * time.Hour)
	if _, err := w.st.PrunePluginSamples(ctx, cut); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := s.Learn(ctx, a.Config.ID, ActionReanalyse, false); err != nil {
			t.Fatal(err)
		}
		s.Process(ctx)
	}
	after, err := w.st.ApplianceEvents(ctx, a.Config.ID, w.from, w.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("%d moments after pruning, want %d", len(after), len(before))
	}
	for i := range before {
		b, n := before[i], after[i]
		if b.ID != n.ID || !b.Start.Equal(n.Start) || !b.End.Equal(n.End) || b.Mode != n.Mode {
			t.Fatalf("moment %d changed: %+v -> %+v", i, b, n)
		}
	}
	cov2, err := w.st.ApplianceCoverage(ctx, a.Config.ID, "2000-01-01", "2100-01-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(cov2) != len(cov) {
		t.Fatalf("%d days of coverage, want %d", len(cov2), len(cov))
	}
	for i := range cov {
		if cov[i].Measured != cov2[i].Measured || cov[i].Active != cov2[i].Active {
			t.Fatalf("coverage of %s changed: %v -> %v", cov[i].Day, cov[i].Measured, cov2[i].Measured)
		}
	}
	eff, _ := s.Effective(ctx, a.Config.ID)
	if eff.Status == StatusRelearning || field(eff, FieldActiveHoursDay).Sample != w.days {
		t.Fatalf("after pruning: status %s, hours %+v", eff.Status, field(eff, FieldActiveHoursDay))
	}
}

func TestActivityDueOnNewSamples(t *testing.T) {
	w := newACWorld(t, 3)
	s := w.service()
	w.create(t, s, Config{Name: "Airco", Type: TypeAirco, Activity: &ActivityRef{PluginDeviceID: "ac"}})
	ctx := context.Background()
	if due := s.due(ctx); len(due) != 0 {
		t.Fatalf("due %v right after the analysis", due)
	}
	// new samples come without a hook: the ticker finds them
	for t0 := w.now; t0.Before(w.now.Add(time.Hour)); t0 = t0.Add(acStep) {
		if err := w.st.AddPluginSamples(ctx, "ac", t0, []store.PluginSample{{Metric: "power", Value: 0}}); err != nil {
			t.Fatal(err)
		}
	}
	w.now = w.now.Add(time.Hour)
	if due := s.due(ctx); len(due) != 1 {
		t.Fatalf("due %v after new samples, want the airco", due)
	}
	s.Process(ctx)
	if due := s.due(ctx); len(due) != 0 {
		t.Fatalf("due %v after analysing them", due)
	}
}

func TestActivityValidation(t *testing.T) {
	w := newACWorld(t, 2)
	s := w.service()
	ctx := context.Background()
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	var inv InvalidError
	for name, c := range map[string]Config{
		"washer":     {Name: "W", Type: TypeWasher, Activity: &ActivityRef{PluginDeviceID: "ac"}},
		"unknown":    {Name: "U", Type: TypeAirco, Activity: &ActivityRef{PluginDeviceID: "nope"}},
		"no history": {Name: "H", Type: TypeAirco, Activity: &ActivityRef{PluginDeviceID: "ac2"}},
	} {
		if _, err := s.Create(ctx, c); !errors.As(err, &inv) {
			t.Errorf("%s: %v, want a Dutch refusal", name, err)
		}
	}
	a, err := s.Create(ctx, Config{Name: "Airco", Type: TypeAirco, Activity: &ActivityRef{PluginDeviceID: "ac"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, Config{Name: "Tweede", Type: TypeAirco, Activity: &ActivityRef{PluginDeviceID: "ac"}}); !errors.As(err, &inv) {
		t.Fatalf("a source of two appliances: %v", err)
	}
	// another activity source starts a new learning generation
	if err := w.st.AddPluginSamples(ctx, "ac2", w.now.Add(-time.Hour), []store.PluginSample{{Metric: "power", Value: 0}}); err != nil {
		t.Fatal(err)
	}
	c := a.Config
	c.Activity = &ActivityRef{PluginDeviceID: "ac2"}
	b, err := s.Update(ctx, a.Config.ID, a.Revision, c)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, a.Config.ID)
	if err != nil || got.LearnEpoch != a.LearnEpoch+1 || b.Config.Activity.PluginDeviceID != "ac2" {
		t.Fatalf("after another source: %v learn epoch %d (was %d)", err, got.LearnEpoch, a.LearnEpoch)
	}
}

// recordAC writes samples of an MHI unit the way plugin.Manager.record
// does: the on metric "power" (bool as 0/1) and plugin.ModeMetric
// ("mode_heat_cool", 1 heat, -1 cool), every spacing from from to to; on
// and mode give the state at a moment.
func recordAC(t *testing.T, st *store.Store, device string, from, to time.Time, spacing time.Duration, on func(time.Time) bool, mode func(time.Time) float64) {
	t.Helper()
	for at := from; at.Before(to); at = at.Add(spacing) {
		v := 0.0
		if on(at) {
			v = 1
		}
		if err := st.AddPluginSamples(context.Background(), device, at, []store.PluginSample{{Metric: "power", Value: v}, {Metric: "mode_heat_cool", Value: mode(at)}}); err != nil {
			t.Fatal(err)
		}
	}
}

// A new airco (as in the simulator): a gateway that runs for two hours,
// samples every 35 s, one heat run and one cool run in the last hour. The
// production settle of about an hour (the meters' quarter hours) must not
// hold the activity back: through the real store path and Process (the
// due-check), the moments appear with their mode, and the coverage counts.
func TestNewAircoShowsItsMomentsSoon(t *testing.T) {
	ctx := context.Background()
	w := newACWorld(t, 0)
	start := time.Date(2027, 1, 4, 13, 2, 11, 0, ams)
	w.now = start.Add(2 * time.Hour)
	heat := [2]time.Time{start.Add(65 * time.Minute), start.Add(85 * time.Minute)}
	cool := [2]time.Time{start.Add(95 * time.Minute), start.Add(110 * time.Minute)}
	in := func(at time.Time, r [2]time.Time) bool { return !at.Before(r[0]) && at.Before(r[1]) }
	recordAC(t, w.st, "ac", start, w.now, 35*time.Second,
		func(at time.Time) bool { return in(at, heat) || in(at, cool) },
		func(at time.Time) float64 {
			if at.Before(cool[0].Add(-5 * time.Minute)) {
				return 1
			}
			return -1 // persists while off: only counts while on
		})
	s := w.service()
	s.Settle = time.Hour + time.Minute // history.Recorder.Settle in production
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := s.Create(ctx, Config{Name: "Airco", Type: TypeAirco, Activity: &ActivityRef{PluginDeviceID: "ac"}})
	if err != nil {
		t.Fatal(err)
	}
	s.Process(ctx)
	evs, err := w.st.ApplianceEvents(ctx, a.Config.ID, start.Add(-time.Hour), w.now)
	if err != nil {
		t.Fatal(err)
	}
	var modes []string
	for _, e := range evs {
		if e.Origin != EventActivity || e.KWh != nil {
			t.Fatalf("event %+v: want an activity moment without energy", e)
		}
		modes = append(modes, e.Mode)
	}
	if fmt.Sprint(modes) != "[heat cool]" {
		t.Fatalf("moments %v, want [heat cool]", modes)
	}
	cov, err := w.st.ApplianceCoverage(ctx, a.Config.ID, start.Format(time.DateOnly), start.Format(time.DateOnly))
	if err != nil || len(cov) != 1 {
		t.Fatalf("coverage %v %v", cov, err)
	}
	measured := 0
	for _, m := range cov[0].Measured {
		measured += m
	}
	if measured < 90 {
		t.Fatalf("coverage %d minutes, want the sampled time", measured)
	}
	// two hours of history give no frequency yet (not hundreds a week)
	eff, err := s.Effective(ctx, a.Config.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pw := field(eff, FieldPerWeek); pw.Confidence != ConfidenceNone {
		t.Fatalf("per week after two hours %+v", pw)
	}
	// new samples make it due again through the due-check, without a hook
	recordAC(t, w.st, "ac", w.now, w.now.Add(30*time.Minute), 35*time.Second,
		func(at time.Time) bool {
			return at.After(w.now.Add(5*time.Minute)) && at.Before(w.now.Add(20*time.Minute))
		},
		func(time.Time) float64 { return 1 })
	w.now = w.now.Add(30 * time.Minute)
	if due := s.due(ctx); len(due) != 1 {
		t.Fatalf("due %v after new samples", due)
	}
	s.Process(ctx)
	if evs, _ = w.st.ApplianceEvents(ctx, a.Config.ID, start.Add(-time.Hour), w.now); len(evs) != 3 {
		t.Fatalf("%d moments after new samples, want 3", len(evs))
	}
}

// The running gateway (Service.Run with its ticker, a fake clock): an airco
// created after the start, samples every 30 s as plugin.Manager.record
// writes them. Without any kick or reanalysis the moments appear on their
// own: a heat run; a single sample on is noise (plugin.MinOnSamples); a cool
// run that ended in the quarter hour of the latest sample appears once a
// sample lies past that quarter (the horizon is the latest sample, rounded
// down to the quarter hour). A few hours of observation give no frequency.
func TestRunAnalysesActivityByItself(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := newACWorld(t, 0)
	t0 := time.Date(2027, 1, 4, 13, 0, 11, 0, ams)
	var clock atomic.Int64
	clock.Store(t0.UnixNano())
	s := w.service()
	s.Now = func() time.Time { return time.Unix(0, clock.Load()).In(ams) }
	s.Settle = time.Hour + time.Minute
	s.Tick = 5 * time.Millisecond
	const spacing = 30 * time.Second
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	heat, blip, cool := [2]time.Time{at(40), at(60)}, at(70), [2]time.Time{at(80), at(95)}
	sampled := t0
	feed := func(until time.Time) {
		recordAC(t, w.st, "ac", sampled, until, spacing,
			func(x time.Time) bool {
				return !x.Before(heat[0]) && x.Before(heat[1]) || x.Equal(blip) || !x.Before(cool[0]) && x.Before(cool[1])
			},
			func(x time.Time) float64 {
				if x.Before(cool[0]) {
					return 1
				}
				return -1
			})
		sampled = until
		clock.Store(until.UnixNano())
	}
	feed(at(10))
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	a, err := s.Create(ctx, Config{Name: "Airco", Type: TypeAirco, Activity: &ActivityRef{PluginDeviceID: "ac"}})
	if err != nil {
		t.Fatal(err)
	}
	modes := func() string {
		evs, err := w.st.ApplianceEvents(ctx, a.Config.ID, t0.Add(-time.Hour), t0.Add(24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range evs {
			out = append(out, e.Mode)
		}
		return fmt.Sprint(out)
	}
	settle := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for modes() != want {
			if time.Now().After(deadline) {
				t.Fatalf("moments %s, want %s", modes(), want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// minute by minute, as the gateway polls, with ticks in between
	for m := 11; m <= 100; m++ {
		feed(at(m))
		time.Sleep(time.Millisecond)
	}
	// the latest sample (14:40) lies in the quarter the cool run ended in
	settle("[heat]")
	time.Sleep(50 * time.Millisecond)
	if got := modes(); got != "[heat]" {
		t.Fatalf("moments %s before the quarter of the cool run's end is complete", got)
	}
	// one sample past the quarter boundary (14:46) is enough
	for m := 101; m <= 106; m++ {
		feed(at(m))
		time.Sleep(time.Millisecond)
	}
	settle("[heat cool]")
	// an idle quarter hour is analysed as soon as one sample lies past it
	// (not a quarter later)
	for m := 107; m <= 121; m++ {
		feed(at(m))
		time.Sleep(time.Millisecond)
	}
	want := time.Date(2027, 1, 4, 15, 0, 0, 0, ams)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		st, err := w.st.ApplianceState(ctx, a.Config.ID)
		if err != nil {
			t.Fatal(err)
		}
		if st.Profile.AnalysedTo.Equal(want) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("analysed to %v, want %v", st.Profile.AnalysedTo, want)
		}
	}
	cancel()
	<-done
	eff, err := s.Effective(context.Background(), a.Config.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pw := field(eff, FieldPerWeek); pw.Value != nil || pw.Confidence != ConfidenceNone {
		t.Fatalf("per week after two hours %+v, want unknown", pw)
	}
}
