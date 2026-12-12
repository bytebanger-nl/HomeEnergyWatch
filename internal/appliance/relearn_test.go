package appliance

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// manualDuration is the unpinned manual duration (minutes) of the
// appliance of the R4 tests: learning wins over it while a profile of the
// current generation is known, it applies while learning starts over.
const manualDuration = 120

// learnedOrigin reports whether an origin is learned.
func learnedOrigin(o Origin) bool { return o == OriginMeasured || o == OriginDerived }

// checkRelearning asserts what every reader sees between a change that
// starts learning over and the publication of the new profile: the new
// configuration (want), no learned value (not as a field, not as a
// candidate, not in the profile screen), the manual value, and status
// (StatusRelearning; after a reset, which wipes the profile, the status of
// an appliance without a profile).
func checkRelearning(t *testing.T, s *Service, id string, want func(Config) bool, status string) {
	t.Helper()
	ctx := context.Background()
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	one, err := s.Effective(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range append(list, one) {
		if e.Config.ID != id {
			continue
		}
		if !want(e.Config) {
			t.Fatalf("reader sees the old configuration %+v", e.Config)
		}
		if e.Status != status || e.Profile != nil || e.Shapes != nil || e.Usual != nil || e.Cycles != 0 ||
			(status == StatusRelearning && e.Progress != nil) {
			t.Fatalf("status %s profile %v shapes %v usual %v progress %v cycles %d, want %s without learned values",
				e.Status, e.Profile != nil, e.Shapes != nil, e.Usual, e.Progress, e.Cycles, status)
		}
		for _, f := range e.Fields {
			if learnedOrigin(f.Origin) || (f.Candidate != nil && learnedOrigin(f.Candidate.Origin)) {
				t.Fatalf("new configuration with an old learned value: %+v", f)
			}
		}
		if !e.Duration.Known || e.Duration.Origin != OriginManual || e.Duration.P50 != manualDuration {
			t.Fatalf("manual duration does not apply: %+v", e.Duration)
		}
		if sum := Summarise(e, nil, nil); sum.Summary.KWhPerCycle != nil || sum.Status != status {
			t.Fatalf("summary %+v", sum)
		}
	}
	v, err := s.ProfileView(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != status || len(v.Months) != 0 || v.Usual != nil || v.Temperature != nil || v.Heatmap != (HeatmapView{}) {
		t.Fatalf("profile screen shows learned values while relearning: status %s months %d usual %v", v.Status, len(v.Months), v.Usual)
	}
}

// learnedWasher is a world with a washer on "dev" with an unpinned manual
// duration, fully analysed: its learned duration wins.
func learnedWasher(t *testing.T) (*world, *Service, string) {
	t.Helper()
	ctx := context.Background()
	w := newWorld(t, 40)
	s := w.service()
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := s.Create(ctx, Config{Name: "Wasmachine", Type: TypeWasher, Source: &SourceRef{DeviceID: "dev"},
		Manual: Manual{DurationMin: intp(manualDuration)}})
	if err != nil {
		t.Fatal(err)
	}
	id := a.Config.ID
	steps(t, s, id)
	checkLearned(t, s, id)
	checkUsed(t, s, id)
	return w, s, id
}

// checkUsed asserts that the learned values of the profile are used.
func checkUsed(t *testing.T, s *Service, id string) {
	t.Helper()
	e, err := s.Effective(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if e.Status == StatusRelearning || e.Profile == nil || e.Duration.Origin != OriginMeasured {
		t.Fatalf("learned values not used: status %s duration %+v", e.Status, e.Duration)
	}
}

// checkLearned asserts that the published profile is of the appliance's
// current generation and configuration, and that it is used.
func checkLearned(t *testing.T, s *Service, id string) {
	t.Helper()
	e, err := s.Effective(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if e.Profile == nil || e.Status == StatusRelearning {
		t.Fatalf("after the analysis: status %s, profile %v", e.Status, e.Profile != nil)
	}
	if e.Profile.LearnEpoch != a.LearnEpoch || e.Profile.ConfigRevision != a.Revision {
		t.Fatalf("profile of generation %d, revision %d; appliance at %d, %d", e.Profile.LearnEpoch, e.Profile.ConfigRevision, a.LearnEpoch, a.Revision)
	}
}

// R4: a change that starts learning over, made between the read of a step
// and its publication, makes that publication stale; until the new profile
// is published every reader sees the new configuration with the status
// "relearning" (a reset: no profile, so the status follows the manual
// values) and never an old learned value;
// after it the learned values are back, of the current generation.
func TestReadersNeverMixConfigAndOldProfile(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, s *Service, a Appliance)
		want   func(Config) bool
		status string
	}{
		{"source change", func(t *testing.T, s *Service, a Appliance) {
			c := a.Config
			c.Source = &SourceRef{DeviceID: "dev", Shared: true}
			if _, err := s.Update(context.Background(), a.Config.ID, a.Revision, c); err != nil {
				t.Fatal(err)
			}
		}, func(c Config) bool { return c.Source != nil && c.Source.Shared }, StatusRelearning},
		{"type change", func(t *testing.T, s *Service, a Appliance) {
			c := a.Config
			c.Type = TypeDryer
			if _, err := s.Update(context.Background(), a.Config.ID, a.Revision, c); err != nil {
				t.Fatal(err)
			}
		}, func(c Config) bool { return c.Type == TypeDryer }, StatusRelearning},
		{"re-analysis", func(t *testing.T, s *Service, a Appliance) {
			if err := s.Learn(context.Background(), a.Config.ID, ActionReanalyse, false); err != nil {
				t.Fatal(err)
			}
		}, func(Config) bool { return true }, StatusRelearning},
		{"reset", func(t *testing.T, s *Service, a Appliance) {
			if err := s.Learn(context.Background(), a.Config.ID, ActionReset, true); err != nil {
				t.Fatal(err)
			}
		}, func(Config) bool { return true }, StatusManual},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			w, s, id := learnedWasher(t)

			// the change comes after the step read the appliance
			s.afterRead = func(string) {
				s.afterRead = nil
				cur, err := s.Get(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				c.change(t, s, cur)
				checkRelearning(t, s, id, c.want, c.status)
			}
			w.now = w.now.Add(ProfileRefresh) // the step publishes, not only moves the range
			if _, err := s.Step(ctx, id); !errors.Is(err, store.ErrStale) {
				t.Fatalf("step over the change: %v, want stale", err)
			}
			checkRelearning(t, s, id, c.want, c.status)
			if c.status != StatusRelearning {
				return // a reset learns from now: nothing to analyse yet
			}

			// a step on the new configuration: readers wait for its publication
			s.beforePublish = func(string) {
				s.beforePublish = nil
				checkRelearning(t, s, id, c.want, c.status)
			}
			steps(t, s, id)
			if s.beforePublish != nil {
				t.Fatal("no profile was published after the change")
			}
			checkLearned(t, s, id)
		})
	}
}

// R4: a registration (a change of the moments) between the read of a step
// and its publication makes that publication stale through the profile
// epoch, but never puts the appliance in relearning: the profile stays of
// the current generation and its learned values stay in use.
func TestRegistrationDoesNotRelearn(t *testing.T) {
	ctx := context.Background()
	w, s, id := learnedWasher(t)
	register := func() {
		at := w.now.Add(-3 * time.Hour)
		if _, err := s.Register(ctx, id, Registration{Start: at, DurationMin: intp(manualDuration)}); err != nil {
			t.Fatal(err)
		}
	}
	s.afterRead = func(string) {
		s.afterRead = nil
		register()
		checkUsed(t, s, id)
	}
	if _, err := s.Step(ctx, id); !errors.Is(err, store.ErrStale) {
		t.Fatalf("step over a registration: %v, want stale", err)
	}
	checkUsed(t, s, id)
	steps(t, s, id)
	checkLearned(t, s, id)
	checkUsed(t, s, id)
	// after the analysis as well
	w.now = w.now.Add(2 * manualDuration * time.Minute) // past the first registration
	register()
	checkUsed(t, s, id)
}
