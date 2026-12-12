package advice

import (
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
)

// job is a job of 1 kWh over k quarter hours, no windows, with the default
// threshold.
func job(k int) Job {
	j := JobOf(Profile{Name: "J", DurationMin: k * 15, EnergyKWh: 1})
	return j
}

// R5: the central saving reaches the threshold, but with the energy in the
// head of the run (the unknown shape's front variant) it does not: no
// shift, and the shape is named as what decides. With a learned even shape
// there is no head variant and the shift is advised.
func TestHeadVariantKillsTheSaving(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 100, 100, 100, 900, 200, 200, 200, 200)
	got := Plan(job(4), set, []time.Time{d}, d, ams).Days[0]
	if got.Best == nil || !got.Best.Start.Equal(d.Add(time.Hour)) || got.SavingEUR < DefaultMinSaving {
		t.Fatalf("central: %+v", got)
	}
	if got.ShiftAdvised || got.Decisive == nil || *got.Decisive != DecisiveShape || got.SavingRange.Min >= DefaultMinSaving {
		t.Fatalf("head variant: shift %v decisive %v range %+v", got.ShiftAdvised, got.Decisive, got.SavingRange)
	}
	even := job(4)
	flat := []float64{0.25, 0.25, 0.25, 0.25}
	even.Shapes = &appliance.Shapes{Mid: flat, Front: flat, Back: flat}
	if got := Plan(even, set, []time.Time{d}, d, ams).Days[0]; !got.ShiftAdvised || got.Scenarios != 1 {
		t.Fatalf("learned even shape: shift %v scenarios %d", got.ShiftAdvised, got.Scenarios)
	}
}

// R5: a start fits only when a run of the p90 duration ends by the
// deadline: the cheap hour is out of reach when the run may take two hours.
func TestP90DurationKeepsTheDeadline(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 400, 400, 400, 400, 10, 10, 10, 10, 400, 400, 400, 400)
	fixed := job(4)
	fixed.Deadline = "02:00"
	if got := Plan(fixed, set, []time.Time{d}, d, ams).Days[0]; !got.ShiftAdvised || !got.Best.Start.Equal(d.Add(time.Hour)) {
		t.Fatalf("one hour: %+v", got)
	}
	spread := fixed
	spread.Quarters = [3]int{2, 4, 8}
	got := Plan(spread, set, []time.Time{d}, d, ams).Days[0]
	if got.ShiftAdvised || got.Best == nil || !got.Best.Start.Equal(d) {
		t.Fatalf("p90 of two hours: %+v, want only the start at 00:00", got)
	}
}

// R5: a manual point has one energy and one duration; only the unknown
// shape spreads it (central, head, tail).
func TestManualPointScenarios(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 300, 300, 300, 300, 50, 50, 50, 50)
	got := Plan(job(4), set, []time.Time{d}, d, ams).Days[0]
	if got.Scenarios != 3 || got.SavingRange == nil || !near(got.SavingRange.Min, got.SavingEUR) || !near(got.SavingRange.Max, got.SavingEUR) {
		t.Fatalf("flat prices per run: scenarios %d range %+v saving %v", got.Scenarios, got.SavingRange, got.SavingEUR)
	}
}

// R5: a negative price in the tail of the best run: the tail variant saves
// most, the head variant least, and the central saving lies between.
func TestNegativePriceTail(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 200, 200, 200, 200, -20, -20, -20, -400)
	got := Plan(job(4), set, []time.Time{d}, d, ams).Days[0]
	if got.Best == nil || !got.Best.Start.Equal(d.Add(time.Hour)) {
		t.Fatalf("best %+v", got.Best)
	}
	r := got.SavingRange
	if !(r.Min < got.SavingEUR && got.SavingEUR < r.Max) || !got.ShiftAdvised {
		t.Fatalf("range %+v central %v shift %v", r, got.SavingEUR, got.ShiftAdvised)
	}
}

// The usual start is the reference when it fits and is decided.
func TestUsualStartIsTheReference(t *testing.T) {
	d := day(2027, 6, 10) // a Thursday
	set := world(t, d, 300, 300, 300, 300, 300, 300, 300, 300, 50, 50, 50, 50)
	j := job(4)
	j.UsualStarts[weekday(d)] = 60 // 01:00
	got := Plan(j, set, []time.Time{d}, d, ams).Days[0]
	if got.ReferenceKind != RefUsual || !got.Reference.Start.Equal(d.Add(time.Hour)) {
		t.Fatalf("reference %v %+v", got.ReferenceKind, got.Reference)
	}
	none := job(4)
	if got := Plan(none, set, []time.Time{d}, d, ams).Days[0]; got.ReferenceKind != RefEarliest || !got.Reference.Start.Equal(d) {
		t.Fatalf("without a pattern: %v %+v", got.ReferenceKind, got.Reference)
	}
}

// The maximum delay keeps the best run near the reference.
func TestMaxDelay(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 300, 300, 300, 300, 300, 300, 300, 300, 50, 50, 50, 50)
	j := job(4)
	limit := time.Hour
	j.MaxDelay = &limit
	got := Plan(j, set, []time.Time{d}, d, ams).Days[0]
	if got.Best == nil || got.Best.Start.Sub(got.Reference.Start) > limit {
		t.Fatalf("best %+v beyond the delay", got.Best)
	}
}

func BenchmarkBuild(b *testing.B) {
	d := day(2027, 6, 10)
	eur := make([]float64, 3*96)
	for i := range eur {
		eur[i] = float64(50 + (i*37)%300)
	}
	set := world(b, d, eur...)
	jobs := make([]Job, appliance.MaxAppliances)
	for i := range jobs {
		jobs[i] = job(2 + i%8)
		jobs[i].Shapes = &appliance.Shapes{Mid: []float64{0.5, 0.3, 0.2}, Front: []float64{0.7, 0.2, 0.1}, Back: []float64{0.3, 0.3, 0.4}}
	}
	days := []time.Time{d, d.AddDate(0, 0, 1), d.AddDate(0, 0, 2)}
	b.ResetTimer()
	for b.Loop() {
		for _, j := range jobs {
			Plan(j, set, days, d, ams)
		}
	}
}

// UI-10: an appliance without its own threshold uses the settings' one.
func TestDefaultThreshold(t *testing.T) {
	e := manualApp("w", "W", 60, 1)
	if j := jobOf(e, 0.2); j.MinSaving != 0.2 {
		t.Fatalf("default threshold %v", j.MinSaving)
	}
	own := 0.1
	e.Config.MinSavingEUR = &own
	if j := jobOf(e, 0.2); j.MinSaving != own {
		t.Fatalf("own threshold %v", j.MinSaving)
	}
	if got := (Settings{}).DefaultSaving(); got != DefaultMinSaving {
		t.Fatalf("unset %v", got)
	}
}
