package appliance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// spy counts the quarter-hour and minute reads of the service.
type spy struct {
	*store.Store
	quarters, minutes       atomic.Int64
	quarterRows, minuteRows atomic.Int64
	marks                   atomic.Int64
}

func (s *spy) Quarters(ctx context.Context, id string, from, to time.Time) ([]store.Quarter, error) {
	s.quarters.Add(1)
	qs, err := s.Store.Quarters(ctx, id, from, to)
	s.quarterRows.Add(int64(len(qs)))
	return qs, err
}

func (s *spy) Minutes(ctx context.Context, id string, from, to time.Time) ([]store.Minute, error) {
	s.minutes.Add(1)
	ms, err := s.Store.Minutes(ctx, id, from, to)
	s.minuteRows.Add(int64(len(ms)))
	return ms, err
}

func (s *spy) MarkApplianceDirty(ctx context.Context, id string, from time.Time, seq int64) error {
	s.marks.Add(1)
	return s.Store.MarkApplianceDirty(ctx, id, from, seq)
}

// world is a store with a simulated washer socket "dev" and a service at
// the end of the simulation.
type world struct {
	st    *spy
	path  string
	now   time.Time
	sim   *sim
	start []time.Time
}

func newWorld(t *testing.T, days int) *world {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	from := time.Date(2027, 1, 4, 0, 0, 0, 0, ams)
	s, starts := washerHabit(9, from, days)
	if err := st.SaveQuarters(context.Background(), s.quarters("dev")); err != nil {
		t.Fatal(err)
	}
	return &world{st: &spy{Store: st}, path: path, now: from.AddDate(0, 0, days), sim: s, start: starts}
}

func (w *world) service() *Service {
	return &Service{Store: w.st, Loc: ams, Now: func() time.Time { return w.now },
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Device: func(id string) (DeviceInfo, bool) { return DeviceInfo{Kind: "socket", Name: "Stekker"}, id == "dev" }}
}

func (w *world) create(t *testing.T, s *Service) Appliance {
	t.Helper()
	a, err := s.Create(context.Background(), Config{Name: "Wasmachine", Type: TypeWasher, Source: &SourceRef{DeviceID: "dev"}})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// steps runs analysis steps until none is needed.
func steps(t *testing.T, s *Service, id string) int {
	t.Helper()
	n := 0
	for more := true; more; n++ {
		if n > 100 {
			t.Fatal("analysis does not end")
		}
		var err error
		if more, err = s.Step(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	return n
}

func (w *world) measured(t *testing.T, id string) []store.ApplianceEvent {
	t.Helper()
	evs, err := w.st.ApplianceEvents(context.Background(), id, w.sim.from.AddDate(-1, 0, 0), w.now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

// A new appliance on a socket with four months of history learns them in
// steps of at most ChunkDays, and finds every wash once.
func TestBackfillInChunks(t *testing.T) {
	w := newWorld(t, 120)
	s := w.service()
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	var published atomic.Int64
	s.OnChange = func(string, int64) { published.Add(1) }
	a := w.create(t, s)
	if n := steps(t, s, a.Config.ID); n < 120/ChunkDays {
		t.Fatalf("%d steps for 120 days", n)
	}
	evs := w.measured(t, a.Config.ID)
	if len(evs) != len(w.start) {
		t.Fatalf("%d events of %d washes", len(evs), len(w.start))
	}
	e, err := s.Effective(context.Background(), a.Config.ID)
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != StatusAuto || !e.Energy.Known || e.Profile == nil {
		t.Fatalf("status %s energy %+v", e.Status, e.Energy)
	}
	// nothing new: a further step changes no event
	before := w.measured(t, a.Config.ID)
	if more, err := s.Step(context.Background(), a.Config.ID); err != nil || more {
		t.Fatalf("idle step: more %v err %v", more, err)
	}
	after := w.measured(t, a.Config.ID)
	for i := range before {
		if before[i].ID != after[i].ID || !before[i].Start.Equal(after[i].Start) {
			t.Fatalf("idle step changed event %d", i)
		}
	}
}

// R1: quarter hours that change while an analysis runs (a CSV import into
// the analysed range) are analysed again: the mark is neither lost in
// memory nor in the store.
func TestTouchDuringAnalysisIsNotLost(t *testing.T) {
	w := newWorld(t, 40)
	s := w.service()
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	id := a.Config.ID
	changed := w.sim.from.AddDate(0, 0, 5)
	fired := false
	s.beforePublish = func(string) {
		if !fired {
			fired = true
			s.Touch("dev", changed)
		}
	}
	if _, err := s.Step(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	dirty, from := s.state[id].dirty, s.state[id].from
	s.mu.Unlock()
	if !dirty || !from.Equal(changed) {
		t.Fatalf("after the step: dirty %v from %v, want dirty from %v", dirty, from, changed)
	}
	row, err := w.st.ApplianceProfileRow(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if row.DirtyFrom == nil || row.DirtyFrom.After(changed) {
		t.Fatalf("stored dirty from %v, want at or before %v (kept across a restart)", row.DirtyFrom, changed)
	}
	// a restarted gateway picks it up
	r := w.service()
	if err := r.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if due := r.due(context.Background()); len(due) != 1 || due[0] != id {
		t.Fatalf("after a restart due %v", due)
	}
	steps(t, r, id)
	if len(w.measured(t, id)) != countBefore(w.start, w.now) {
		t.Fatalf("events %d", len(w.measured(t, id)))
	}
}

func countBefore(ts []time.Time, end time.Time) int {
	n := 0
	for _, t := range ts {
		if t.Add(3 * time.Hour).Before(end) {
			n++
		}
	}
	return n
}

// R1: a reset while an analysis runs drops that analysis: nothing of it is
// published.
func TestResetDuringAnalysisDropsTheResult(t *testing.T) {
	w := newWorld(t, 40)
	s := w.service()
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	id := a.Config.ID
	s.beforePublish = func(string) {
		s.beforePublish = nil
		if err := s.Learn(context.Background(), id, ActionReset, false); err != nil {
			t.Error(err)
		}
	}
	if _, err := s.Step(context.Background(), id); !errors.Is(err, store.ErrStale) {
		t.Fatalf("step over a reset: %v, want stale", err)
	}
	if evs := w.measured(t, id); len(evs) != 0 {
		t.Fatalf("%d events published after a reset", len(evs))
	}
	row, err := w.st.ApplianceProfileRow(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if row.Profile != "" {
		t.Fatal("a profile was published after a reset")
	}
}

// A restart between two steps of a backfill continues where it was and
// ends with the same events as one run.
func TestRestartBetweenSteps(t *testing.T) {
	w := newWorld(t, 100)
	s := w.service()
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	if more, err := s.Step(context.Background(), a.Config.ID); err != nil || !more {
		t.Fatalf("first step: more %v err %v", more, err)
	}
	r := w.service()
	if err := r.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.Process(context.Background())
	if got := len(w.measured(t, a.Config.ID)); got != len(w.start) {
		t.Fatalf("%d events after a restart, want %d", got, len(w.start))
	}
}

// Touches, user changes and reads while the analysis runs: no race, and
// the analysis ends with every wash found.
func TestConcurrentTouchesAndChanges(t *testing.T) {
	w := newWorld(t, 70)
	s := w.service()
	s.ChunkPause = time.Millisecond
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	id := a.Config.ID
	ctx := context.Background()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 20 {
			s.Touch("dev", w.sim.from.AddDate(0, 0, i))
			if _, err := s.List(ctx); err != nil {
				t.Error(err)
			}
			at := w.now.Add(-time.Duration(i+1) * 3 * time.Hour)
			if _, err := s.Register(ctx, id, Registration{Start: at, DurationMin: intp(30)}); err != nil {
				t.Error(err)
			}
		}
	}()
	for {
		s.Process(ctx)
		select {
		case <-done:
			s.Process(ctx)
			if due := s.due(context.Background()); len(due) != 0 {
				t.Fatalf("still due: %v", due)
			}
			n := 0
			for _, e := range w.measured(t, id) {
				if e.Origin == EventMeasured {
					n++
				}
			}
			if n != len(w.start) {
				t.Fatalf("%d measured events of %d washes", n, len(w.start))
			}
			return
		default:
		}
	}
}

// Reading the appliances for the advice reads no quarter hours or minutes.
func TestListReadsNoMeasurements(t *testing.T) {
	w := newWorld(t, 40)
	s := w.service()
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	steps(t, s, a.Config.ID)
	q, m := w.st.quarters.Load(), w.st.minutes.Load()
	for range 3 {
		if _, err := s.List(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Effective(context.Background(), a.Config.ID); err != nil {
			t.Fatal(err)
		}
	}
	if w.st.quarters.Load() != q || w.st.minutes.Load() != m {
		t.Fatal("List or Effective read measurements")
	}
}

// B3: a change of the configuration after the read of a step (the
// appliance with its profile row) makes the publication stale, and the
// appliance stays marked for a new analysis.
func TestUpdateBetweenReadsMakesTheStepStale(t *testing.T) {
	w := newWorld(t, 20)
	s := w.service()
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	id := a.Config.ID
	s.afterRead = func(string) {
		s.afterRead = nil
		c := a.Config
		c.Type = TypeDryer
		if _, err := s.Update(context.Background(), id, a.Revision, c); err != nil {
			t.Error(err)
		}
	}
	if _, err := s.Step(context.Background(), id); !errors.Is(err, store.ErrStale) {
		t.Fatalf("step over an update: %v, want stale", err)
	}
	if due := s.due(context.Background()); len(due) != 1 {
		t.Fatalf("due after a stale step: %v", due)
	}
	steps(t, s, id)
	e, err := s.Effective(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if e.Config.Type != TypeDryer || e.Profile == nil {
		t.Fatalf("after the update: %s %v", e.Config.Type, e.Profile)
	}
}

// S1: the recorder touches the quarter in progress on every pass; that
// marks nothing and writes nothing, and a step that finds nothing new
// publishes no revision and tells nobody.
func TestNothingNewIsNotPublished(t *testing.T) {
	w := newWorld(t, 40)
	s := w.service()
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	id := a.Config.ID
	steps(t, s, id)
	before, err := w.st.ApplianceProfileRow(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var pub int
	s.OnChange = func(string, int64) { pub++ }
	marks := w.st.marks.Load()
	for range 3 {
		w.now = w.now.Add(time.Minute) // nothing new measured
		s.Touch("dev", w.now.Truncate(QuarterStep))
		s.Process(context.Background())
	}
	if pub != 0 || w.st.marks.Load() != marks {
		t.Fatalf("touches of the quarter in progress: %d publications, %d stored marks", pub, w.st.marks.Load()-marks)
	}
	// a change before the watermark that changes nothing: analysed again,
	// still no new revision
	s.Touch("dev", w.now.Add(-20*time.Hour))
	if due := s.due(context.Background()); len(due) != 1 {
		t.Fatalf("an old change is not marked: %v", due)
	}
	s.Process(context.Background())
	after, err := w.st.ApplianceProfileRow(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if pub != 0 || after.Revision != before.Revision || after.DirtyFrom != nil {
		t.Fatalf("re-analysis without change: %d publications, revision %d -> %d, dirty %v", pub, before.Revision, after.Revision, after.DirtyFrom)
	}
	// a day later the profile is published again (windows follow the clock)
	w.now = w.now.Add(ProfileRefresh)
	s.Touch("dev", w.now.Add(-time.Hour))
	s.Process(context.Background())
	if pub == 0 {
		t.Fatal("no publication after a day")
	}
}

// S2: the standby is measured again once a day, also by short steps.
func TestStandbyIsRefreshedDaily(t *testing.T) {
	w := newWorld(t, 40)
	s := w.service()
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	id := a.Config.ID
	steps(t, s, id)
	profile := func() *Profile {
		e, err := s.Effective(context.Background(), id)
		if err != nil || e.Profile == nil {
			t.Fatalf("profile: %v", err)
		}
		return e.Profile
	}
	first := profile()
	// the socket now draws 20 W in standby
	from := w.now
	for d := 0; d < 6; d++ {
		next := newSim(w.now, w.now.Add(24*time.Hour), 20)
		if err := w.st.SaveQuarters(context.Background(), next.quarters("dev")); err != nil {
			t.Fatal(err)
		}
		w.now = w.now.Add(24 * time.Hour)
		s.Process(context.Background())
	}
	got := profile()
	if !got.StandbyAt.After(first.StandbyAt) || *got.StandbyKWh <= *first.StandbyKWh {
		t.Fatalf("standby %v at %v, before %v at %v", *got.StandbyKWh, got.StandbyAt, *first.StandbyKWh, first.StandbyAt)
	}
	if got.StandbyAt.Before(from.Add(5 * 24 * time.Hour)) {
		t.Fatalf("standby measured at %v, not daily", got.StandbyAt)
	}
}

// S6: an incremental step reads at most the local day before its start and
// what is new; no cycle length of history.
func TestIncrementalStepReadsAboutADay(t *testing.T) {
	w := newWorld(t, 40)
	s := w.service()
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	id := a.Config.ID
	steps(t, s, id)
	next := newSim(w.now, w.now.Add(time.Hour), 1)
	if err := w.st.SaveQuarters(context.Background(), next.quarters("dev")); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.Add(time.Hour)
	rows := w.st.quarterRows.Load()
	if _, err := s.Step(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	day := int64(24 * time.Hour / QuarterStep)
	if got := w.st.quarterRows.Load() - rows; got > day+4 {
		t.Fatalf("incremental step read %d quarter rows, want at most %d", got, day+4)
	}
}

// S6: a writer of measurements is not held up by a backfill (the single
// connection is shared): every write finishes within writerLimit.
func TestWriterIsNotBlockedByABackfill(t *testing.T) {
	if raceEnabled {
		t.Skip("timing is not measured under the race detector")
	}
	const writerLimit = 100 * time.Millisecond
	w := newWorld(t, 365)
	s := w.service()
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	done := make(chan struct{})
	go func() {
		defer close(done)
		steps(t, s, a.Config.ID)
	}()
	var worst time.Duration
	v := 0.1
	for i := 0; ; i++ {
		select {
		case <-done:
			if worst > writerLimit {
				t.Fatalf("a write waited %v during the backfill, want under %v", worst, writerLimit)
			}
			t.Logf("longest write during the backfill: %v (%d writes)", worst, i)
			return
		default:
		}
		q := store.Quarter{DeviceID: "other", Start: w.now.Add(time.Duration(i) * QuarterStep), ImportKWh: &v, Quality: "complete", Coverage: 1}
		t0 := time.Now()
		if err := w.st.SaveQuarters(context.Background(), []store.Quarter{q}); err != nil {
			t.Fatal(err)
		}
		worst = max(worst, time.Since(t0))
		time.Sleep(5 * time.Millisecond)
	}
}

// S6: a one-year backfill (§4.8: under 2 s CPU).
func BenchmarkBackfillOneYear(b *testing.B) {
	from := time.Date(2027, 1, 4, 0, 0, 0, 0, ams)
	sm, _ := washerHabit(9, from, 365)
	for b.Loop() {
		b.StopTimer()
		st, err := store.Open(filepath.Join(b.TempDir(), "t.db"))
		if err != nil {
			b.Fatal(err)
		}
		if err := st.SaveQuarters(context.Background(), sm.quarters("dev")); err != nil {
			b.Fatal(err)
		}
		now := from.AddDate(0, 0, 365)
		s := &Service{Store: st, Loc: ams, Now: func() time.Time { return now }, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			Device: func(string) (DeviceInfo, bool) { return DeviceInfo{Kind: "socket"}, true }}
		if err := s.Load(context.Background()); err != nil {
			b.Fatal(err)
		}
		a, err := s.Create(context.Background(), Config{Name: "W", Type: TypeWasher, Source: &SourceRef{DeviceID: "dev"}})
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		for more := true; more; {
			if more, err = s.Step(context.Background(), a.Config.ID); err != nil {
				b.Fatal(err)
			}
		}
		b.StopTimer()
		st.Close()
		b.StartTimer()
	}
}

// UI-9: registrations made before the appliance was created count; the
// observation starts at the day of the earliest one, and the heatmap shows
// the registered start without claiming measured hours.
func TestRegistrationBeforeCreationCounts(t *testing.T) {
	w := newWorld(t, 1)
	ctx := context.Background()
	w.now = time.Date(2027, 1, 4, 12, 45, 0, 0, ams)
	s := w.service()
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := s.Create(ctx, Config{Name: "Vaatwasser", Type: TypeDishwasher})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2027, 1, 4, 9, 0, 0, 0, ams)
	if _, err := s.Register(ctx, a.Config.ID, Registration{Start: at, DurationMin: intp(120), KWh: kwh(1.1)}); err != nil {
		t.Fatal(err)
	}
	steps(t, s, a.Config.ID)
	e, err := s.Effective(ctx, a.Config.ID)
	if err != nil || e.Profile == nil {
		t.Fatalf("profile: %v", err)
	}
	p := e.Profile
	// registrations of less than a day: no rate yet, but a lower bound
	if f := p.Fields[FieldPerWeek]; f.Value != nil || f.Bound != BoundMin || f.Sample != 1 {
		t.Fatalf("per week %+v", f)
	}
	if sum := Summarise(e, nil, nil); sum.Summary.PerWeek != nil || sum.Summary.PerWeekBound != BoundMin {
		t.Fatalf("summary per week %v bound %q", sum.Summary.PerWeek, sum.Summary.PerWeekBound)
	}
	wd := weekday(at)
	// R2: the registered start shows in registered; the hour is not measured
	if c := p.Heatmap.Registered[wd][9]; c == nil || *c != 1 || p.Heatmap.Starts[wd][9] != nil || p.Heatmap.Active[wd][9] != nil {
		t.Fatalf("09:00 cell registered %v, starts %v, active %v: want 1 registration and no measured hour", c, p.Heatmap.Starts[wd][9], p.Heatmap.Active[wd][9])
	}
	if c := p.Heatmap.Starts[wd][10]; c != nil {
		t.Fatalf("an hour without measurement or registration claims %v", *c)
	}
}

// SF2: an appliance without a meter (registrations only) is analysed again
// ProfileRefresh after its last publication, like one with a meter.
func TestRegistrationOnlyIsRefreshedDaily(t *testing.T) {
	w := newWorld(t, 1)
	ctx := context.Background()
	w.now = time.Date(2027, 1, 4, 12, 45, 0, 0, ams)
	s := w.service()
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := s.Create(ctx, Config{Name: "Vaatwasser", Type: TypeDishwasher})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(ctx, a.Config.ID, Registration{Start: time.Date(2027, 1, 4, 9, 0, 0, 0, ams), DurationMin: intp(120)}); err != nil {
		t.Fatal(err)
	}
	s.Process(ctx)
	if due := s.due(context.Background()); len(due) != 0 {
		t.Fatalf("due right after the analysis: %v", due)
	}
	w.now = w.now.Add(ProfileRefresh - time.Minute)
	if due := s.due(context.Background()); len(due) != 0 {
		t.Fatalf("due before ProfileRefresh: %v", due)
	}
	var pub int
	s.OnChange = func(string, int64) { pub++ }
	w.now = w.now.Add(time.Minute)
	if due := s.due(context.Background()); len(due) != 1 {
		t.Fatalf("not due after ProfileRefresh: %v", due)
	}
	s.Process(ctx)
	if pub != 1 || len(s.due(context.Background())) != 0 {
		t.Fatalf("%d publications, due %v", pub, s.due(context.Background()))
	}
	// after a restart too
	s2 := w.service()
	if err := s2.Load(ctx); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.Add(ProfileRefresh)
	if due := s2.due(context.Background()); len(due) != 1 {
		t.Fatalf("not due after a restart: %v", due)
	}
}

// SF6: steps that only add idle quarter hours store the coverage, but
// publish nothing: no new revision, no OnChange.
func TestIdleQuartersAreNotPublished(t *testing.T) {
	w := newWorld(t, 40)
	ctx := context.Background()
	s := w.service()
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	id := w.create(t, s).Config.ID
	steps(t, s, id)
	before, err := w.st.ApplianceProfileRow(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	day := w.now.In(ams).Format(time.DateOnly)
	cov := func() string {
		cs, err := w.st.ApplianceCoverage(ctx, id, day, day)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(cs)
	}
	var pub int
	s.OnChange = func(string, int64) { pub++ }
	covs := []string{cov()}
	const passes = 4
	for range passes {
		idle := newSim(w.now, w.now.Add(time.Hour), 1)
		if err := w.st.SaveQuarters(ctx, idle.quarters("dev")); err != nil {
			t.Fatal(err)
		}
		w.now = w.now.Add(time.Hour)
		s.Touch("dev", w.now.Add(-time.Hour))
		s.Process(ctx)
		covs = append(covs, cov())
	}
	after, err := w.st.ApplianceProfileRow(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if pub != 0 || after.Revision != before.Revision {
		t.Fatalf("idle quarters: %d publications, revision %d -> %d", pub, before.Revision, after.Revision)
	}
	if covs[len(covs)-1] == covs[0] || !after.AnalysedTo.After(before.AnalysedTo) {
		t.Fatalf("coverage not stored: %v, analysed to %v -> %v", covs, before.AnalysedTo, after.AnalysedTo)
	}
}

// A step that ends after a reset leaves the learning state as the reset
// made it: its settle does not move the watermark back.
func TestResetWinsOverASettle(t *testing.T) {
	w := newWorld(t, 10)
	ctx := context.Background()
	s := w.service()
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	id := w.create(t, s).Config.ID
	steps(t, s, id)
	s.mu.Lock()
	st := s.state[id]
	gen0, seq0, old := st.gen, st.seq, st.watermark
	s.mu.Unlock()
	w.now = w.now.Add(time.Hour)
	if err := s.Learn(ctx, id, ActionReset, true); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	reset := st.watermark
	s.mu.Unlock()
	if s.settle(st, gen0, seq0, old, w.now, old, w.now) {
		t.Fatal("a stale settle asks for more")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !st.watermark.Equal(reset) || !st.analysedAt.IsZero() {
		t.Fatalf("watermark %v analysed %v after the reset, want %v", st.watermark, st.analysedAt, reset)
	}
}

// The standby belongs to the local day of its measurement: a backfill over
// the same data gives what the incremental steps gave.
func TestStandbyIsTheSameAfterABackfill(t *testing.T) {
	ctx := context.Background()
	grow := func(w *world) {
		// three days with a 20 W standby, measured in steps of 5 hours
		next := newSim(w.now, w.now.Add(3*24*time.Hour), 20)
		if err := w.st.SaveQuarters(ctx, next.quarters("dev")); err != nil {
			t.Fatal(err)
		}
	}
	inc := newWorld(t, 30)
	s := inc.service()
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	id := inc.create(t, s).Config.ID
	steps(t, s, id)
	end := inc.now.Add(3*24*time.Hour - 2*time.Hour)
	grow(inc)
	for inc.now.Before(end) {
		inc.now = inc.now.Add(5 * time.Hour)
		s.Touch("dev", inc.now.Add(-5*time.Hour))
		s.Process(ctx)
	}
	bf := newWorld(t, 30)
	grow(bf)
	bf.now = inc.now
	s2 := bf.service()
	if err := s2.Load(ctx); err != nil {
		t.Fatal(err)
	}
	id2 := bf.create(t, s2).Config.ID
	steps(t, s2, id2)
	a, err := s.Effective(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s2.Effective(ctx, id2)
	if err != nil {
		t.Fatal(err)
	}
	if a.Profile == nil || b.Profile == nil || a.Profile.StandbyKWh == nil || b.Profile.StandbyKWh == nil {
		t.Fatal("no standby")
	}
	if *a.Profile.StandbyKWh != *b.Profile.StandbyKWh || !a.Profile.StandbyAt.Equal(b.Profile.StandbyAt) {
		t.Fatalf("incremental %v at %v, backfill %v at %v", *a.Profile.StandbyKWh, a.Profile.StandbyAt, *b.Profile.StandbyKWh, b.Profile.StandbyAt)
	}
}

// Blocker R4: a new generation (here a type change) rewinds in chunks; until
// it has caught up no profile is published, so readers keep relearning and
// never see a profile learned from events of the old generation.
func TestNewGenerationPublishesWhenCaughtUp(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 3*ChunkDays)
	s := w.service()
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	id := a.Config.ID
	steps(t, s, id)
	if e, err := s.Effective(ctx, id); err != nil || e.Status == StatusRelearning {
		t.Fatalf("status %v %v", e.Status, err)
	}
	cur, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	c := cur.Config
	c.Type, c.Usage = TypeDryer, ""
	if _, err := s.Update(ctx, id, cur.Revision, c); err != nil {
		t.Fatal(err)
	}
	before, err := w.st.ApplianceState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	more, err := s.Step(ctx, id)
	if err != nil || !more {
		t.Fatalf("first chunk: more %v %v", more, err)
	}
	mid, err := w.st.ApplianceState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if mid.Profile.Revision != before.Profile.Revision || !mid.Profile.AnalysedTo.After(before.Profile.AnalysedTo.AddDate(0, 0, -3*ChunkDays)) {
		t.Fatalf("first chunk published: revision %d -> %d", before.Profile.Revision, mid.Profile.Revision)
	}
	if e, err := s.Effective(ctx, id); err != nil || e.Status != StatusRelearning || e.Profile != nil {
		t.Fatalf("while rewinding: status %v profile %v %v", e.Status, e.Profile != nil, err)
	}
	steps(t, s, id)
	e, err := s.Effective(ctx, id)
	got, gerr := s.Get(ctx, id)
	if gerr != nil {
		t.Fatal(gerr)
	}
	if err != nil || e.Status == StatusRelearning || e.Profile == nil || e.Profile.LearnEpoch != got.LearnEpoch {
		t.Fatalf("after catching up: status %v %v", e.Status, err)
	}
}

// SF1: a profile of an earlier generation gives the detection nothing:
// after a reanalysis the standby is measured again, not taken over from
// the old profile (here made wrong on purpose), also on the same day.
func TestNewGenerationMeasuresStandbyAgain(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 20)
	s := w.service()
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	id := w.create(t, s).Config.ID
	steps(t, s, id)
	row, err := w.st.ApplianceState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal([]byte(row.Profile.Profile), &p); err != nil {
		t.Fatal(err)
	}
	const wrong = 99.0
	p["standby_kwh"] = wrong
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.st.PublishAnalysis(ctx, store.Publication{ApplianceID: id, Revision: row.Profile.Revision, Epoch: row.Profile.Epoch,
		DirtySeq: row.Profile.DirtySeq, AnalysedTo: row.Profile.AnalysedTo, Profile: string(raw), AnalysedAt: w.now}); err != nil {
		t.Fatal(err)
	}
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Learn(ctx, id, ActionReanalyse, false); err != nil {
		t.Fatal(err)
	}
	steps(t, s, id)
	e, err := s.Effective(ctx, id)
	if err != nil || e.Profile == nil || e.Profile.StandbyKWh == nil {
		t.Fatalf("profile %v", err)
	}
	if *e.Profile.StandbyKWh == wrong {
		t.Fatal("the standby of the old generation was taken over")
	}
}
