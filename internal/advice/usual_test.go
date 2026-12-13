package advice

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// #191: every day says where the usual start stands, so a screen can show
// the usual and the advised time side by side, or why it cannot.
func TestUsualOnEachDay(t *testing.T) {
	d := day(2027, 6, 10) // a Thursday
	wd := weekday(d)
	// 01:00-02:00 is cheap; prices for 12 quarter hours only
	set := world(t, d, 300, 300, 300, 300, 50, 50, 50, 50, 300, 300, 300, 300)
	plan := func(j Job, now time.Time) DayAdvice { return Plan(j, set, []time.Time{d}, now, ams).Days[0] }

	cases := []struct {
		name  string
		usual int // minute of the day, noUsual: none
		quiet [2]string
		now   time.Time
		want  string
	}{
		{"priced", 0, [2]string{}, d, UsualPriced},
		{"passed", 0, [2]string{}, d.Add(30 * time.Minute), UsualPassed},
		{"unpriced", 4 * 60, [2]string{}, d, UsualUnpriced},
		{"outside", 2 * 60, [2]string{"02:00", "03:00"}, d, UsualOutside},
	}
	for _, c := range cases {
		j := job(4)
		j.UsualStarts[wd] = c.usual
		j.QuietFrom, j.QuietUntil = c.quiet[0], c.quiet[1]
		got := plan(j, c.now)
		if got.Usual == nil || got.Usual.State != c.want || got.Usual.Start == nil || got.Usual.End == nil {
			t.Fatalf("%s: usual %+v, want %s", c.name, got.Usual, c.want)
		}
		at := d.Add(time.Duration(c.usual) * time.Minute)
		if !got.Usual.Start.Equal(at) || !got.Usual.End.Equal(at.Add(time.Hour)) {
			t.Fatalf("%s: usual %v-%v, want %v and one hour", c.name, got.Usual.Start, got.Usual.End, at)
		}
		if c.want == UsualPriced && (got.ReferenceKind != RefUsual || !got.ShiftAdvised) {
			t.Fatalf("priced: the usual start is the reference of the shift: %+v", got)
		}
	}

	// no pattern at all, or a pattern without a usual start that weekday
	if got := plan(job(4), d); got.Usual == nil || got.Usual.State != UsualUnknown || got.Usual.Start != nil {
		t.Fatalf("no pattern: %+v", got.Usual)
	}
	other := job(4)
	other.UsualStarts[(wd+1)%7] = 60
	if got := plan(other, d); got.Usual.State != UsualNone || !got.ShiftAdvised {
		t.Fatalf("other weekday: %+v shift %v", got.Usual, got.ShiftAdvised)
	}

	// a day the pattern shows no use: the cheapest run is still priced, but
	// no shift is advised
	other.NotUsed[wd] = true
	got := plan(other, d)
	if got.Usual.State != UsualNotUsed || got.ShiftAdvised || got.Best == nil || !got.RunAnyway {
		t.Fatalf("not used: %+v shift %v best %+v run anyway %v", got.Usual, got.ShiftAdvised, got.Best, got.RunAnyway)
	}
	// a provisional best run is not named on such a day
	nan := math.NaN()
	partial := world(t, d, 300, 300, 300, 300, 50, 50, 50, 50, 300, 300, 300, 300, nan, nan, nan, nan)
	if got := Plan(other, partial, []time.Time{d}, d, ams).Days[0]; got.Usual.State != UsualNotUsed || !got.Provisional || got.RunAnyway {
		t.Fatalf("not used, provisional: %+v", got)
	}
}

// #191: a weekday is "not used" only when it was measured and shows no
// start, measured or registered; a weekday with a usual start never is.
func TestNotUsedWeekdays(t *testing.T) {
	zero, one, n := 0.0, 0.4, 1
	var h appliance.Heatmap
	h.Starts[0][9] = &one  // Monday: a start, usual
	h.Starts[1][9] = &zero // Tuesday: measured, no start
	h.Starts[2][9] = &zero // Wednesday: measured, a registered start
	h.Registered[2][20] = &n
	h.Starts[3][9] = &one  // Thursday: a start below the usual threshold
	h.Starts[4][9] = &zero // Friday: measured, no start, but too few days
	// Saturday and Sunday: never measured
	h.FullDays = [7]int{8, 8, 8, 8, appliance.MinWeekdayDays - 1, 0, 0}
	usual := [7]int{9 * 60, noUsual, noUsual, noUsual, noUsual, noUsual, noUsual}
	got := notUsed(usual, h)
	want := [7]bool{false, true, false, false, false, false, false}
	if got != want {
		t.Fatalf("not used %v, want %v", got, want)
	}
	// a profile analysed before the whole-day count: never "not used"
	h.FullDays = [7]int{}
	if got := notUsed(usual, h); got != [7]bool{} {
		t.Fatalf("without day counts: %v", got)
	}
}

// #191 review: a learned usual start in the spring-forward gap (02:30 on
// 28 March 2027) is the moment past the gap, 03:30, for the reference and
// the usual state alike: still priced, never another state.
func TestUsualStartInTheDSTGap(t *testing.T) {
	d := day(2027, 3, 28) // a Sunday, 23 hours
	eur := make([]float64, 92)
	for i := range eur {
		eur[i] = 300
	}
	set := world(t, d, eur...)
	j := job(4)
	j.UsualStarts[weekday(d)] = 2*60 + 30
	got := Plan(j, set, []time.Time{d}, d, ams).Days[0]
	want := time.Date(2027, 3, 28, 3, 30, 0, 0, ams)
	if got.Usual == nil || got.Usual.State != UsualPriced || !got.Usual.Start.Equal(want) || got.ReferenceKind != RefUsual || !got.Reference.Start.Equal(want) {
		t.Fatalf("gap: usual %+v reference %v %+v, want priced at %v", got.Usual, got.ReferenceKind, got.Reference, want)
	}
}

// fixedWorld is the price set of a fixed contract c from from for n
// quarter hours, on measured history without energy (no netting doubt).
func fixedWorld(t testing.TB, from time.Time, n int, c costs.Contract) costs.PriceSet {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cs := &costs.Contracts{Store: st}
	if _, err := cs.Save(ctx, c); err != nil {
		t.Fatal(err)
	}
	var zeros []store.Quarter
	zero := 0.0
	end := from.Add(time.Duration(n) * costs.SlotStep)
	for q := time.Date(from.Year(), 1, 1, 0, 0, 0, 0, ams); q.Before(end); q = q.Add(costs.SlotStep) {
		zeros = append(zeros, store.Quarter{DeviceID: "p1", Start: q, ImportKWh: &zero, ExportKWh: &zero, Quality: "complete", Coverage: 1})
	}
	if err := st.SaveQuarters(ctx, zeros); err != nil {
		t.Fatal(err)
	}
	calc := &costs.Calculator{Store: st, Contracts: cs, Loc: ams, Now: func() time.Time { return from }}
	set, err := calc.PriceSet(ctx, "p1", from, end, true)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// #191 review: fixed contracts through the same Plan. A flat rate makes
// every start cost the same: no saving, the usual start is the advice. A
// day/night rate (low from 23:00 on weekdays) moves a usual 21:00 run to
// 23:00 when the saving reaches the threshold.
func TestFixedContracts(t *testing.T) {
	d := day(2027, 6, 10) // a Thursday
	now := d.Add(20 * time.Hour)
	j := job(4) // 1 kWh in one hour
	j.UsualStarts[weekday(d)] = 21 * 60
	flat := fixedWorld(t, d, 30*4, costs.Contract{Name: "Vast", Start: "2027-01-01", Type: costs.TypeFixed, Electricity: costs.Electricity{RateCt: 30, TaxCt: 10}})
	got := Plan(j, flat, []time.Time{d}, now, ams).Days[0]
	if got.ShiftAdvised || got.ReferenceKind != RefUsual || got.Usual.State != UsualPriced || got.Best == nil || !near(got.SavingEUR, 0) {
		t.Fatalf("flat: %+v usual %+v", got, got.Usual)
	}
	dual := fixedWorld(t, d, 30*4, costs.Contract{Name: "Dag/nacht", Start: "2027-01-01", Type: costs.TypeFixed, Electricity: costs.Electricity{NormalCt: 30, LowCt: 20, TaxCt: 10}})
	got = Plan(j, dual, []time.Time{d}, now, ams).Days[0]
	if !got.ShiftAdvised || !got.Best.Start.Equal(d.Add(23*time.Hour)) || !got.Reference.Start.Equal(d.Add(21*time.Hour)) || !near(got.SavingEUR, 0.10) {
		t.Fatalf("day/night: %+v", got)
	}
}

// #191 review: a manual profile is advised by the same Plan (its energy is
// an assumption); continuous and variable use get no shift and no days with
// a run, never an invented time.
func TestManualAndContinuousProfiles(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 300, 300, 300, 300, 50, 50, 50, 50)
	manual := profileAdvice(Env{}, manualApp("m", "M", 60, 1), 0.05, set, set.Quarters(), []time.Time{d}, d, ams)
	if manual.Status != StatusOK || manual.Energy.Kind != string(appliance.OriginManual) || !manual.Days[0].ShiftAdvised || manual.Days[0].Usual.State != UsualUnknown {
		t.Fatalf("manual: %+v", manual)
	}
	for _, usage := range []appliance.Usage{appliance.UsageContinuous, appliance.UsageVariable} {
		e := manualApp("c", "C", 60, 1)
		e.Config.Usage = usage
		pa := profileAdvice(Env{}, e, 0.05, set, set.Quarters(), []time.Time{d}, d, ams)
		if pa.Status != StatusNoShift || len(pa.Days) != 1 || pa.Days[0].Best != nil || pa.Days[0].ShiftAdvised || pa.MinSavingEUR != 0 {
			t.Fatalf("%s: %+v", usage, pa)
		}
	}
}

// #191: the threshold of each appliance is in the advice, so a screen can
// say why a cheaper moment is no reason to shift.
func TestThresholdInTheAdvice(t *testing.T) {
	e := manualApp("w", "W", 60, 1)
	own := 0.3
	e.Config.MinSavingEUR = &own
	d := day(2027, 6, 10)
	set := world(t, d, 300, 300, 300, 300, 50, 50, 50, 50)
	pa := profileAdvice(Env{}, e, 0.05, set, set.Quarters(), []time.Time{d}, d, ams)
	if pa.Status != StatusOK || pa.MinSavingEUR != own {
		t.Fatalf("status %s threshold %v", pa.Status, pa.MinSavingEUR)
	}
}

// #191 SA R1: a stored profile from before the whole-day count (no
// full_days, or the earlier "days" of any measured fragment) never makes a
// weekday "not used".
func TestNotUsedFromAnOlderProfile(t *testing.T) {
	var h appliance.Heatmap
	zero := 0.0
	for hr := range 24 {
		h.Starts[0][hr] = &zero
	}
	raw := []byte(`{"starts":[],"days":[9,9,9,9,9,9,9]}`)
	var old appliance.Heatmap
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	h.FullDays = old.FullDays
	usual := [7]int{noUsual, noUsual, noUsual, noUsual, noUsual, noUsual, 9 * 60}
	if got := notUsed(usual, h); got != [7]bool{} {
		t.Fatalf("older profile: %v", got)
	}
}

// #191 SA R2: a provisional day (later runs not decided yet) gets a
// provisional shift only when the best known run beats the reference in
// every scenario by the threshold; with a scenario below it, the cheaper
// run is only a candidate. Neither is a firm shift.
func TestProvisionalShiftNeedsEveryScenario(t *testing.T) {
	d := day(2027, 6, 10)
	nan := math.NaN()
	robust := world(t, d, 300, 300, 300, 300, 50, 50, 50, 50, 300, 300, 300, 300, nan, nan, nan, nan)
	j := job(4)
	flat := []float64{0.25, 0.25, 0.25, 0.25}
	j.Shapes = &appliance.Shapes{Mid: flat, Front: flat, Back: flat}
	got := Plan(j, robust, []time.Time{d}, d, ams).Days[0]
	if !got.Provisional || got.ShiftAdvised || !got.ProvisionalShift || got.SavingRange.Min < j.MinSaving {
		t.Fatalf("robust: %+v range %+v", got, got.SavingRange)
	}
	// the head variant (unknown shape) loses the saving: a candidate only
	unsure := world(t, d, 100, 100, 100, 900, 200, 200, 200, 200, 300, 300, 300, 300, nan, nan, nan, nan)
	got = Plan(job(4), unsure, []time.Time{d}, d, ams).Days[0]
	if !got.Provisional || got.ShiftAdvised || got.ProvisionalShift || got.SavingEUR < DefaultMinSaving || got.SavingRange.Min >= DefaultMinSaving {
		t.Fatalf("unsure: %+v range %+v", got, got.SavingRange)
	}
}

// #191 SA R3: an appliance the user does not let shift still shows its
// usual start per day, priced by the same Plan when it can be, without a
// best run, a saving or an earliest reference; without a duration only the
// start, unpriced.
func TestNotShiftableKeepsTheUsualStart(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 300, 300, 300, 300, 50, 50, 50, 50)
	e := manualApp("n", "N", 60, 1)
	e.Config.Flex.Shiftable = false
	e.UsualStarts[weekday(d)] = 0
	pa := profileAdvice(Env{}, e, 0.05, set, set.Quarters(), []time.Time{d}, d, ams)
	day0 := pa.Days[0]
	if pa.Status != StatusNotShiftable || day0.Usual == nil || day0.Usual.State != UsualPriced || day0.Reference == nil || day0.ReferenceKind != RefUsual ||
		day0.Best != nil || day0.ShiftAdvised || day0.ProvisionalShift || day0.SavingRange != nil || !day0.Reference.Start.Equal(d) {
		t.Fatalf("not shiftable: %+v usual %+v", day0, day0.Usual)
	}
	// no usual start: no time at all, never the earliest run
	e.UsualStarts[weekday(d)] = noUsual
	if got := profileAdvice(Env{}, e, 0.05, set, set.Quarters(), []time.Time{d}, d, ams).Days[0]; got.Reference != nil || got.Usual.State != UsualUnknown {
		t.Fatalf("no usual start: %+v", got)
	}
	// unknown energy and duration: the start only
	e.UsualStarts[weekday(d)] = 60
	e.Energy.Known, e.Duration.Known = false, false
	e.Duration.P10, e.Duration.P50, e.Duration.P90 = 0, 0, 0
	got := profileAdvice(Env{}, e, 0.05, set, set.Quarters(), []time.Time{d}, d, ams).Days[0]
	if got.Usual == nil || got.Usual.State != UsualUnpriced || got.Usual.End != nil || !got.Usual.Start.Equal(d.Add(time.Hour)) || got.Reference != nil {
		t.Fatalf("unknown duration: %+v", got.Usual)
	}
}

// #191 master review: the engine's verdict per day, so a screen never
// compares amounts itself: the cheapest reference (also within a cent), a
// shift, an unpriced scenario, a saving below the threshold (also when it
// rounds to it) and an uncertain one.
func TestWhyOf(t *testing.T) {
	cases := []struct {
		name                   string
		same, robust, complete bool
		saving, min            float64
		want                   string
	}{
		{"same start", true, false, true, 0, 0.1, WhyCheapest},
		{"less than a cent", false, false, true, 0.004, 0.1, WhyCheapest},
		{"shift", false, true, true, 0.2, 0.1, WhyShift},
		{"a scenario unpriced", false, false, false, 0.2, 0.1, WhyIncomplete},
		{"below the threshold", false, false, true, 0.04, 0.1, WhyBelowThreshold},
		{"rounds to the threshold", false, false, true, 0.0996, 0.1, WhyBelowThreshold},
		{"uncertain", false, false, true, 0.15, 0.1, WhyUncertain},
	}
	for _, c := range cases {
		if got := whyOf(c.same, c.robust, c.complete, c.saving, c.min); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	// through Plan: below the threshold, and the head variant (uncertain)
	d := day(2027, 6, 10)
	if got := Plan(job(4), world(t, d, 300, 300, 300, 300, 290, 290, 290, 290), []time.Time{d}, d, ams).Days[0]; got.Why != WhyBelowThreshold || got.ShiftAdvised {
		t.Fatalf("below: %+v", got)
	}
	if got := Plan(job(4), world(t, d, 100, 100, 100, 900, 200, 200, 200, 200), []time.Time{d}, d, ams).Days[0]; got.Why != WhyUncertain || got.Decisive == nil {
		t.Fatalf("uncertain: %+v", got)
	}
}
