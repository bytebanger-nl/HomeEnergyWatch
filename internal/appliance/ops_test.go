package appliance

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// setup is a world with a learned washer.
func setup(t *testing.T, days int) (*world, *Service, string) {
	t.Helper()
	w := newWorld(t, days)
	s := w.service()
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.create(t, s)
	steps(t, s, a.Config.ID)
	return w, s, a.Config.ID
}

func TestRegisterChecks(t *testing.T) {
	_, s, id := setup(t, 20)
	ctx := context.Background()
	now := s.now()
	at := now.Add(-5 * time.Hour)
	ev, err := s.Register(ctx, id, Registration{Start: at, DurationMin: intp(60), KWh: kwh(1)})
	if err != nil || ev.Origin != EventRegistered {
		t.Fatalf("register: %+v %v", ev, err)
	}
	var overlap OverlapError
	if _, err := s.Register(ctx, id, Registration{Start: at.Add(30 * time.Minute), DurationMin: intp(60)}); !errors.As(err, &overlap) || overlap.Existing.ID != ev.ID {
		t.Fatalf("overlap: %v", err)
	}
	var inv InvalidError
	for name, r := range map[string]Registration{
		"future":     {Start: now.Add(time.Hour), DurationMin: intp(30)},
		"too long":   {Start: at.Add(-48 * time.Hour), DurationMin: intp(25 * 60)},
		"both":       {Start: at.Add(-24 * time.Hour), DurationMin: intp(30), End: &now},
		"no end":     {Start: at.Add(-24 * time.Hour)},
		"no energy":  {Start: at.Add(-24 * time.Hour), DurationMin: intp(30), KWh: kwh(0)},
		"over limit": {Start: at.Add(-24 * time.Hour), DurationMin: intp(30), KWh: kwh(MaxEnergyKWh + 1)},
	} {
		if _, err := s.Register(ctx, id, r); !errors.As(err, &inv) {
			t.Errorf("%s: %v, want invalid", name, err)
		}
	}
	if _, err := s.Register(ctx, "missing", Registration{Start: at.Add(-24 * time.Hour), DurationMin: intp(30)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown appliance: %v", err)
	}
	// a measured event cannot be deleted; a registration can
	if err := s.DeleteEvent(ctx, id, ev.ID); err != nil {
		t.Fatal(err)
	}
}

// A rejected measurement stays rejected when the detection runs again; a
// split gives two corrected moments with the energy divided by the shape.
func TestJudgementsSurviveReanalysis(t *testing.T) {
	w, s, id := setup(t, 30)
	ctx := context.Background()
	evs := w.measured(t, id)
	if len(evs) < 3 {
		t.Fatalf("%d events", len(evs))
	}
	rej, cut := evs[0], evs[1]
	if _, err := s.Judge(ctx, id, rej.ID, Judgement{Action: ActionReject}); err != nil {
		t.Fatal(err)
	}
	at := cut.Start.Add(QuarterStep)
	parts, err := s.Judge(ctx, id, cut.ID, Judgement{Action: ActionSplit, At: &at})
	if err != nil || len(parts) != 2 {
		t.Fatalf("split: %v %v", parts, err)
	}
	if got := *parts[0].UserKWh + *parts[1].UserKWh; !near(got, *cut.KWh, 0.002) || *parts[0].UserKWh <= *parts[1].UserKWh {
		t.Fatalf("split energy %v + %v of %v: the heating quarter holds most", *parts[0].UserKWh, *parts[1].UserKWh, *cut.KWh)
	}
	if err := s.Learn(ctx, id, ActionReanalyse, false); err != nil {
		t.Fatal(err)
	}
	steps(t, s, id)
	after := map[string]string{}
	for _, e := range w.measured(t, id) {
		after[e.ID] = e.UserState
	}
	if after[rej.ID] != StateRejected || after[cut.ID] != StateCorrected || after[parts[1].ID] != StateCorrected {
		t.Fatalf("after re-analysis: %v", after)
	}
	if len(after) != len(evs)+1 {
		t.Fatalf("%d events after re-analysis, want %d", len(after), len(evs)+1)
	}
	// the measured event cannot be deleted
	var inv InvalidError
	if err := s.DeleteEvent(ctx, id, rej.ID); !errors.As(err, &inv) {
		t.Fatalf("delete measured: %v", err)
	}
}

// The profile screen pages its events by EventsPage, newest first.
func TestProfileViewPages(t *testing.T) {
	w, s, id := setup(t, 120)
	ctx := context.Background()
	first, err := s.ProfileView(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Events) != EventsPage || first.NextBefore == nil {
		t.Fatalf("first page %d events, next %v", len(first.Events), first.NextBefore)
	}
	second, err := s.ProfileView(ctx, id, *first.NextBefore)
	if err != nil {
		t.Fatal(err)
	}
	if total := len(first.Events) + len(second.Events); total != len(w.measured(t, id)) || second.NextBefore != nil {
		t.Fatalf("pages %d + %d, next %v", len(first.Events), len(second.Events), second.NextBefore)
	}
	if !first.Events[0].Start.After(first.Events[1].Start) || !first.Events[len(first.Events)-1].Start.After(second.Events[0].Start) {
		t.Fatal("not newest first")
	}
}

// Configuration rules: unique names, one appliance per own meter, a stale
// revision is refused, a deleted appliance takes its events along.
func TestConfigurationRules(t *testing.T) {
	w, s, id := setup(t, 20)
	ctx := context.Background()
	var inv InvalidError
	if _, err := s.Create(ctx, Config{Name: "wasmachine", Type: TypeDryer}); !errors.As(err, &inv) {
		t.Fatalf("same name: %v", err)
	}
	if _, err := s.Create(ctx, Config{Name: "Droger", Type: TypeDryer, Source: &SourceRef{DeviceID: "dev"}}); !errors.As(err, &inv) {
		t.Fatalf("second appliance on an own meter: %v", err)
	}
	if _, err := s.Create(ctx, Config{Name: "Droger", Type: TypeDryer, Source: &SourceRef{DeviceID: "gone"}}); !errors.As(err, &inv) {
		t.Fatalf("unknown meter: %v", err)
	}
	a, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	c := a.Config
	c.Notify = true
	if _, err := s.Update(ctx, id, a.Revision, c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, id, a.Revision, c); !errors.Is(err, ErrStale) {
		t.Fatalf("stale update: %v", err)
	}
	if err := s.Delete(ctx, id, a.Revision); !errors.Is(err, ErrStale) {
		t.Fatalf("stale delete: %v", err)
	}
	if err := s.Delete(ctx, id, a.Revision+1); err != nil {
		t.Fatal(err)
	}
	if evs := w.measured(t, id); len(evs) != 0 {
		t.Fatalf("%d events left after delete", len(evs))
	}
	if _, err := s.Get(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted: %v", err)
	}
}

// S4: an appliance whose meter disappeared can still be edited; only a new
// or changed meter is checked.
func TestEditWithAGoneMeter(t *testing.T) {
	_, s, id := setup(t, 10)
	ctx := context.Background()
	s.Device = func(string) (DeviceInfo, bool) { return DeviceInfo{}, false }
	a, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	c := a.Config
	c.Name = "Wasmachine boven"
	if _, err := s.Update(ctx, id, a.Revision, c); err != nil {
		t.Fatalf("rename with a gone meter: %v", err)
	}
	c.Source = &SourceRef{DeviceID: "other"}
	var inv InvalidError
	if _, err := s.Update(ctx, id, a.Revision+1, c); !errors.As(err, &inv) {
		t.Fatalf("link to an unknown meter: %v", err)
	}
}

// N2: the page cursor is a position, so it survives the removal of the
// event it was taken from.
func TestPageCursorSurvivesARemoval(t *testing.T) {
	w := newWorld(t, 1)
	s := w.service()
	ctx := context.Background()
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := s.Create(ctx, Config{Name: "Droger", Type: TypeDryer})
	if err != nil {
		t.Fatal(err)
	}
	id := a.Config.ID
	for i := range EventsPage + 5 {
		if _, err := s.Register(ctx, id, Registration{Start: w.now.Add(-time.Duration(i+1) * 2 * time.Hour), DurationMin: intp(60)}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.ProfileView(ctx, id, "")
	if err != nil || first.NextBefore == nil {
		t.Fatalf("first page: %v", err)
	}
	if err := s.DeleteEvent(ctx, id, first.Events[len(first.Events)-1].ID); err != nil {
		t.Fatal(err)
	}
	second, err := s.ProfileView(ctx, id, *first.NextBefore)
	if err != nil || len(second.Events) != 5 {
		t.Fatalf("second page after removing the cursor event: %d events, %v", len(second.Events), err)
	}
	var inv InvalidError
	if _, err := s.ProfileView(ctx, id, "garbage"); !errors.As(err, &inv) {
		t.Fatalf("bad cursor: %v", err)
	}
}

// UI-B4: a merged-away event is listed with the id it was merged into, not
// linked, and the moments count the merged pair once.
func TestMergedEventsAreListedOnce(t *testing.T) {
	w, s, id := setup(t, 30)
	ctx := context.Background()
	evs := w.measured(t, id)
	var a, b store.ApplianceEvent
	for i := 0; i+1 < len(evs); i++ {
		if evs[i+1].End.Sub(evs[i].Start) <= MaxCycle {
			a, b = evs[i], evs[i+1]
			break
		}
	}
	if a.ID == "" {
		t.Fatal("no two events within a day")
	}
	if _, err := s.Judge(ctx, id, a.ID, Judgement{Action: ActionMerge, With: b.ID}); err != nil {
		t.Fatal(err)
	}
	all, err := w.st.ApplianceEvents(ctx, id, w.sim.from.AddDate(0, 0, -1), w.now)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(Moments(fromEvents(all))); got != len(all)-1 {
		t.Fatalf("%d moments of %d events with one merge, want %d", got, len(all), len(all)-1)
	}
	v, err := s.ProfileView(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range v.Events {
		switch e.ID {
		case b.ID:
			if e.Merged == nil || *e.Merged != a.ID || e.Linked {
				t.Fatalf("merged-away event %+v", e)
			}
		case a.ID:
			if e.Merged != nil {
				t.Fatalf("target %+v", e)
			}
		}
	}
	steps(t, s, id)
	e, err := s.Effective(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if e.Profile.Cycles != len(evs)-1 {
		t.Fatalf("learned %d cycles of %d events with one merge", e.Profile.Cycles, len(evs))
	}
}

// SF4: a new meter's history (a link in the service, or a migrated #143
// profile) is learned from its first quarter hour, at most a year and a
// cycle back, never after now.
func TestBackfillStart(t *testing.T) {
	now := time.Date(2027, 6, 10, 12, 7, 0, 0, time.UTC)
	floor := now.Add(-YearWindow - MaxCycle).Truncate(QuarterStep)
	for _, c := range []struct {
		name     string
		measured time.Time
		ok       bool
		want     time.Time
	}{
		{"recent history", now.Add(-48 * time.Hour), true, now.Add(-48 * time.Hour).Truncate(QuarterStep)},
		{"older than a year", now.AddDate(-3, 0, 0), true, floor},
		{"nothing measured", time.Time{}, false, now.Truncate(QuarterStep)},
		{"measured after now", now.Add(time.Hour), true, now.Truncate(QuarterStep)},
	} {
		if got := BackfillStart(c.measured, c.ok, now); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
