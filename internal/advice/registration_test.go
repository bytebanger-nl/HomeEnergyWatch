package advice

import (
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
)

// R2: a usual start learned from registrations alone has at most low
// confidence, so it never becomes the reference: the plan compares with the
// earliest start, also when every registration was at the same hour.
func TestRegistrationOnlyIsNoUsualReference(t *testing.T) {
	d := day(2027, 6, 10) // a Thursday
	var evs []appliance.Event
	const weeks = 12
	for w := 1; w <= weeks; w++ {
		at := d.AddDate(0, 0, -7*w).Add(time.Hour)
		e := 1.0
		evs = append(evs, appliance.Event{ID: time.Duration(w).String(), Origin: appliance.EventRegistered,
			Start: at, End: at.Add(time.Hour), KWh: &e, UserState: appliance.StateNone})
	}
	p := appliance.Learn(appliance.LearnInput{Type: appliance.TypeDishwasher, Usage: appliance.UsageCycle, Events: evs,
		Now: d, Loc: ams, LearnFrom: d.Add(-appliance.BaseWindow)})
	a := appliance.Appliance{Config: appliance.Config{Name: "Vaatwasser", Type: appliance.TypeDishwasher, Usage: appliance.UsageCycle}}
	e := appliance.Resolve(a, &p, 1)
	if !e.Energy.Known || !e.Duration.Known {
		t.Fatalf("energy %+v duration %+v: the registrations should make the appliance plannable", e.Energy, e.Duration)
	}
	set := world(t, d, 300, 300, 300, 300, 300, 300, 300, 300, 50, 50, 50, 50)
	got := Plan(jobOf(e, DefaultMinSaving), set, []time.Time{d}, d, ams).Days[0]
	if got.ReferenceKind != RefEarliest {
		t.Fatalf("reference %q %+v, want the earliest start", got.ReferenceKind, got.Reference)
	}
}
