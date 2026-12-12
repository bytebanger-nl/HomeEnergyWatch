package appliance

import (
	"context"
	"testing"
	"time"
)

// R2: through the service, an appliance without a meter learns from its
// registrations without counting their days as observed: the frequency is
// a lower bound with low confidence, no usual start reaches the advice and
// the pattern claims no measured hour.
func TestRegistrationOnlyServiceProfile(t *testing.T) {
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
	const weeks = 12
	for i := 1; i <= weeks; i++ {
		at := localMidnight(w.now, ams).AddDate(0, 0, -7*i).Add(19 * time.Hour)
		if _, err := s.Register(ctx, a.Config.ID, Registration{Start: at, DurationMin: intp(60), KWh: kwh(1)}); err != nil {
			t.Fatal(err)
		}
	}
	steps(t, s, a.Config.ID)
	e, err := s.Effective(ctx, a.Config.ID)
	if err != nil || e.Profile == nil {
		t.Fatalf("profile: %v", err)
	}
	p := e.Profile
	if f := p.Fields[FieldPerWeek]; f.Bound != BoundMin || f.Confidence != ConfidenceLow || f.Sample != weeks {
		t.Fatalf("per week %+v, want a lower bound with low confidence", f)
	}
	if u := p.Fields[FieldUsualStart]; u.Confidence.AtLeast(ConfidenceMedium) {
		t.Fatalf("usual start %+v from registrations alone", u)
	}
	if e.Usual != nil || e.UsualStarts != [7]int{-1, -1, -1, -1, -1, -1, -1} {
		t.Fatalf("effective usual %+v %v", e.Usual, e.UsualStarts)
	}
	if p.Days != 0 {
		t.Fatalf("observed days %.3f, want none", p.Days)
	}
	for d := 0; d < 7; d++ {
		for h := 0; h < 24; h++ {
			if p.Heatmap.Starts[d][h] != nil || p.Heatmap.Active[d][h] != nil {
				t.Fatalf("cell %d/%d claims a measurement", d, h)
			}
		}
	}
	if c := p.Heatmap.Registered[weekday(w.now.AddDate(0, 0, -7))][19]; c == nil || *c != weeks {
		t.Fatalf("registered count %v, want %d", c, weeks)
	}
}
