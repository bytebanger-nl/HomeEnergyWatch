package appliance

import (
	"math"
	"reflect"
	"sort"
	"testing"
	"time"
)

// learned detects and learns a simulated washer habit as the service does,
// with Now at the end of the simulation.
func learned(t testing.TB, s *sim, days int, drop func(day string) bool) (Profile, []Event, []Coverage) {
	t.Helper()
	res := detect(s, TypeWasher, false, nil)
	var evs []Event
	for i, c := range res.Cycles {
		if drop != nil && drop(c.Start.In(ams).Format(time.DateOnly)) {
			continue
		}
		c.ID = string(rune('a'+i%26)) + time.Duration(i).String()
		evs = append(evs, c)
	}
	var cov []Coverage
	for _, c := range res.Coverage {
		if drop != nil && drop(c.Day) {
			continue
		}
		cov = append(cov, c)
	}
	sb := Standby(s.quarters("dev")) * quarterKWhToW
	now := s.from.AddDate(0, 0, days)
	return Learn(LearnInput{Type: TypeWasher, Usage: UsageCycle, Events: evs, Coverage: cov, Now: now, Loc: ams, StandbyW: &sb}), evs, cov
}

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[len(s)/2]
}

// A washer measured for four months is learned with high confidence: its
// energy, duration, frequency and usual start.
func TestLearnAWasherHabit(t *testing.T) {
	from := time.Date(2027, 1, 4, 0, 0, 0, 0, ams) // a Monday
	const days = 120
	s, starts := washerHabit(7, from, days)
	p, evs, _ := learned(t, s, days, nil)
	if len(evs) != len(starts) {
		t.Fatalf("detected %d cycles of %d washes", len(evs), len(starts))
	}
	e := p.Fields[FieldEnergy]
	// the heating varies from 15 to 30 minutes at 1-2 kW: a spread too wide
	// for high confidence on energy, enough cycles for medium
	if e.Origin != OriginMeasured || e.Confidence != ConfidenceMedium || e.Value == nil || e.Sample < MinCyclesHigh {
		t.Fatalf("energy %+v", e)
	}
	d := p.Fields[FieldDuration]
	if v, _ := number(d.Value); v < 75 || v > 120 || d.Confidence != ConfidenceHigh {
		t.Fatalf("duration %+v, want 75-120 min", d)
	}
	// about one wash on Saturday and 3 of 5 weekday evenings: 4 a week
	if v, _ := number(p.Fields[FieldPerWeek].Value); v < 3 || v > 5 {
		t.Fatalf("per week %v", p.Fields[FieldPerWeek])
	}
	if p.Shift {
		t.Fatal("a stable habit flagged as a shift")
	}
	if p.Usual == nil || p.UsualStarts[5] < 9*60 || p.UsualStarts[5] > 10*60 {
		t.Fatalf("usual start on Saturday %d (%+v), want 09:00-10:00", p.UsualStarts[5], p.Usual)
	}
	// #191: every weekday was measured whole on several days of the base window
	for wd, n := range p.Heatmap.FullDays {
		if n < MinWeekdayDays {
			t.Fatalf("whole days per weekday %v (weekday %d)", p.Heatmap.FullDays, wd)
		}
	}
	half := func(v []float64) float64 { return sum(v[:len(v)/2]) }
	if p.Shapes == nil || half(p.Shapes.Front) < half(p.Shapes.Back) || half(p.Shapes.Mid) < 0.5 {
		t.Fatalf("shapes %+v: heating first, so front-loaded", p.Shapes)
	}
}

// Held out: the learned energy of the first three months predicts the next
// month better than the type's typical band.
func TestLearnedEnergyBeatsTheDefaultOnHeldOutData(t *testing.T) {
	from := time.Date(2027, 1, 4, 0, 0, 0, 0, ams)
	const train, total = 90, 120
	s, _ := washerHabit(11, from, total)
	cut := from.AddDate(0, 0, train).Format(time.DateOnly)
	p, _, _ := learned(t, s, train, func(day string) bool { return day >= cut })
	all := detect(s, TypeWasher, false, nil).Cycles
	var held []float64
	for _, c := range all {
		if c.Start.In(ams).Format(time.DateOnly) >= cut {
			held = append(held, *c.KWh)
		}
	}
	info, _ := Info(TypeWasher)
	def := (info.Band.KWhMin + info.Band.KWhMax) / 2
	got, _ := number(p.Fields[FieldEnergy].Value)
	mae := func(x float64) float64 {
		sum := 0.0
		for _, v := range held {
			sum += math.Abs(v - x)
		}
		return sum / float64(len(held))
	}
	if len(held) < 10 || mae(got) >= mae(def) {
		t.Fatalf("held out %d cycles: learned %.3f MAE %.3f, default %.3f MAE %.3f", len(held), got, mae(got), def, mae(def))
	}
	if math.Abs(got-median(held)) > 0.15 {
		t.Fatalf("learned %.3f, held-out median %.3f", got, median(held))
	}
}

// Two weeks without a meter (a vacation, or the socket unplugged) lower no
// frequency: the days are not observed, so they are not counted.
func TestUnobservedDaysDoNotLowerTheFrequency(t *testing.T) {
	from := time.Date(2027, 1, 4, 0, 0, 0, 0, ams)
	const days = 120
	s, _ := washerHabit(3, from, days)
	full, _, _ := learned(t, s, days, nil)
	gapFrom := from.AddDate(0, 0, 60).Format(time.DateOnly)
	gapTo := from.AddDate(0, 0, 74).Format(time.DateOnly)
	gap, _, _ := learned(t, s, days, func(day string) bool { return day >= gapFrom && day < gapTo })
	a, _ := number(full.Fields[FieldPerWeek].Value)
	b, _ := number(gap.Fields[FieldPerWeek].Value)
	if math.Abs(a-b) > 0.6 {
		t.Fatalf("per week %.2f with all days, %.2f without the two weeks", a, b)
	}
}

// A habit that changes (one wash a week, then one a day) is flagged.
func TestFrequencyShiftIsFlagged(t *testing.T) {
	from := time.Date(2027, 1, 4, 0, 0, 0, 0, ams)
	const days = 91
	s := newSim(from, from.AddDate(0, 0, days), 1)
	for d := 0; d < days; d++ {
		if d < days-28 && d%7 != 5 {
			continue
		}
		s.wash(from.AddDate(0, 0, d).Add(19*time.Hour), 20, 1500, 60, 50)
	}
	p, _, _ := learned(t, s, days, nil)
	if !p.Shift {
		t.Fatalf("shift not flagged: %+v", p.Fields[FieldPerWeek])
	}
}

// Too few cycles: the energy is learned with low confidence (in opbouw).
func TestFewCyclesAreLowConfidence(t *testing.T) {
	from := time.Date(2027, 5, 3, 0, 0, 0, 0, ams)
	s := newSim(from, from.AddDate(0, 0, 10), 1)
	for d := 0; d < 3; d++ {
		s.wash(from.AddDate(0, 0, 3*d).Add(19*time.Hour), 20, 1500, 60, 50)
	}
	p, _, _ := learned(t, s, 10, nil)
	if c := p.Fields[FieldEnergy].Confidence; c != ConfidenceLow {
		t.Fatalf("3 cycles: %s", c)
	}
	e := Resolve(Appliance{Config: Config{Name: "W", Type: TypeWasher, Usage: UsageCycle}, Sources: []Source{{DeviceID: "dev"}}}, &p, 1)
	if e.Energy.Known || e.Status != StatusLearning || e.Progress == nil || e.Progress.Usable != 3 || e.Progress.Needed != MinCyclesMedium {
		t.Fatalf("effective %+v progress %+v", e.Energy, e.Progress)
	}
}

// Learning across both DST days counts the days by their real length.
func TestLearnAcrossDST(t *testing.T) {
	from := time.Date(2027, 3, 1, 0, 0, 0, 0, ams)
	days := int(time.Date(2027, 11, 15, 0, 0, 0, 0, ams).Sub(from).Hours()/24 + 0.5)
	s, _ := washerHabit(5, from, days)
	p, _, cov := learned(t, s, days, nil)
	for _, c := range cov {
		if c.Day == "2027-10-31" && c.measuredMinutes() != 25*60 {
			t.Fatalf("25-hour day measured %d minutes", c.measuredMinutes())
		}
		if c.Day == "2027-03-28" && c.measuredMinutes() != 23*60 {
			t.Fatalf("23-hour day measured %d minutes", c.measuredMinutes())
		}
	}
	if p.Why.Coverage < 0.99 {
		t.Fatalf("coverage %.3f, want complete", p.Why.Coverage)
	}
}

func BenchmarkLearnOneYear(b *testing.B) {
	from := time.Date(2027, 1, 4, 0, 0, 0, 0, ams)
	const days = 365
	s, _ := washerHabit(1, from, days)
	res := detect(s, TypeWasher, false, nil)
	sb := 1.0
	in := LearnInput{Type: TypeWasher, Usage: UsageCycle, Events: res.Cycles, Coverage: res.Coverage, Now: from.AddDate(0, 0, days), Loc: ams, StandbyW: &sb}
	b.ResetTimer()
	for b.Loop() {
		Learn(in)
	}
}

// R2: a registration outside measured coverage adds no exposure and no
// measured start: a day in a meter gap and an unmeasured night of a measured
// day keep the observed days, the frequency and the pattern as they were;
// the registrations show in the registered counts only.
func TestRegistrationInAGapAddsNoExposure(t *testing.T) {
	from := time.Date(2027, 1, 4, 0, 0, 0, 0, ams)
	const days = 120
	s, _ := washerHabit(7, from, days)
	gap := from.AddDate(0, 0, days-10)
	_, evs, cov := learned(t, s, days, func(day string) bool { return day == gap.Format(time.DateOnly) })
	night := from.AddDate(0, 0, days-5)
	for i := range cov {
		if cov[i].Day == night.Format(time.DateOnly) {
			for h := 0; h < 6; h++ {
				cov[i].Measured[h], cov[i].Active[h] = 0, 0
			}
		}
	}
	in := LearnInput{Type: TypeWasher, Usage: UsageCycle, Events: evs, Coverage: cov, Now: from.AddDate(0, 0, days), Loc: ams}
	before := Learn(in)
	reg := func(id string, at time.Time) Event {
		return Event{ID: id, Origin: EventRegistered, Start: at, End: at.Add(time.Hour), KWh: kwh(1), UserState: StateNone}
	}
	gapAt, nightAt := gap.Add(10*time.Hour), night.Add(3*time.Hour)
	in.Events = append(append([]Event(nil), evs...), reg("gap", gapAt), reg("night", nightAt))
	after := Learn(in)
	if after.Days != before.Days {
		t.Fatalf("observed days %.3f, without the registrations %.3f", after.Days, before.Days)
	}
	bf, af := before.Fields[FieldPerWeek], after.Fields[FieldPerWeek]
	if !same(af.Value, bf.Value) || af.Sample != bf.Sample || af.Bound != "" {
		t.Fatalf("per week %+v, without the registrations %+v", af, bf)
	}
	if !reflect.DeepEqual(after.Heatmap.Starts, before.Heatmap.Starts) || !reflect.DeepEqual(after.Heatmap.Active, before.Heatmap.Active) {
		t.Fatal("a registration outside measured coverage changed the measured pattern")
	}
	for _, at := range []time.Time{gapAt, nightAt} {
		wd, h := weekday(at), at.Hour()
		if c := after.Heatmap.Registered[wd][h]; c == nil || *c != 1 {
			t.Fatalf("registered count at %s: %v, want 1", at, c)
		}
		if after.Heatmap.Starts[wd][h] != nil && at.Equal(gapAt) && before.Heatmap.Starts[wd][h] == nil {
			t.Fatalf("the gap hour at %s claims a measured start", at)
		}
	}
}

// R2: an appliance known from registrations alone: the frequency is a lower
// bound with low confidence, the usual start has at most low confidence (so
// it is never the advice reference), the pattern claims no measured hour
// and the months show the registrations without coverage.
func TestRegistrationOnlyIsALowerBound(t *testing.T) {
	now := time.Date(2027, 6, 10, 12, 0, 0, 0, ams)
	start := localMidnight(now, ams)
	var evs []Event
	const weeks = 12
	for w := 1; w <= weeks; w++ {
		at := start.AddDate(0, 0, -7*w).Add(19 * time.Hour)
		evs = append(evs, Event{ID: time.Duration(w).String(), Origin: EventRegistered, Start: at, End: at.Add(time.Hour), KWh: kwh(1), UserState: StateNone})
	}
	p := Learn(LearnInput{Type: TypeDishwasher, Usage: UsageCycle, Events: evs, Now: now, Loc: ams, LearnFrom: now.Add(-BaseWindow)})
	f := p.Fields[FieldPerWeek]
	if v, _ := number(f.Value); f.Bound != BoundMin || f.Confidence != ConfidenceLow || f.Origin != OriginDerived || f.Sample != weeks || v <= 0 {
		t.Fatalf("per week %+v, want a lower bound with low confidence", f)
	}
	if u := p.Fields[FieldUsualStart]; u.Value == nil || u.Confidence != ConfidenceLow || u.Origin != OriginDerived {
		t.Fatalf("usual start %+v, want low confidence", u)
	}
	if e := p.Fields[FieldEnergy]; e.Value == nil || e.Sample != weeks {
		t.Fatalf("energy %+v: a registration's energy is evidence", e)
	}
	if p.Days != 0 {
		t.Fatalf("observed days %.3f, want none", p.Days)
	}
	wd := weekday(evs[0].Start)
	for d := 0; d < 7; d++ {
		if p.UsualStarts[d] != -1 {
			t.Fatalf("usual start on weekday %d: %d", d, p.UsualStarts[d])
		}
		for h := 0; h < 24; h++ {
			if p.Heatmap.Starts[d][h] != nil || p.Heatmap.Active[d][h] != nil {
				t.Fatalf("cell %d/%d claims a measurement", d, h)
			}
			c := p.Heatmap.Registered[d][h]
			if want := d == wd && h == 19; want != (c != nil) || want && *c != weeks {
				t.Fatalf("registered %d/%d: %v", d, h, c)
			}
		}
	}
	n := 0
	for _, m := range p.Months {
		if m.Coverage != 0 || m.Complete {
			t.Fatalf("month %+v claims coverage", m)
		}
		if m.Count != nil {
			n += *m.Count
		}
	}
	if n != weeks {
		t.Fatalf("months count %d registrations, want %d", n, weeks)
	}
	e := Resolve(Appliance{Config: Config{Name: "V", Type: TypeDishwasher, Usage: UsageCycle}}, &p, 1)
	if e.Usual != nil || e.UsualStarts != [7]int{-1, -1, -1, -1, -1, -1, -1} {
		t.Fatalf("effective usual %+v %v", e.Usual, e.UsualStarts)
	}
}

// #191 SA R1: only whole measured local days count for "not used": three
// Mondays with a two-hour fragment count nothing, three whole Sundays
// count three (one of them the 23-hour day of the switch to summer time),
// a day just short of FullDay and today (not over yet) count nothing.
func TestFullDaysCountOnlyWholeDays(t *testing.T) {
	now := time.Date(2027, 3, 31, 23, 0, 0, 0, ams) // a Wednesday evening
	full := func(day string, hours int) Coverage {
		c := Coverage{Day: day}
		for h := 0; h < 24; h++ {
			c.Measured[h] = 60
		}
		if hours == 23 {
			c.Measured[2] = 0 // 02:00-03:00 does not exist that day
		}
		return c
	}
	frag := func(day string) Coverage {
		c := Coverage{Day: day}
		c.Measured[9], c.Measured[10] = 60, 60
		return c
	}
	short := full("2027-03-20", 24) // a Saturday, 2 hours missing: below FullDay
	short.Measured[3], short.Measured[4], short.Measured[5] = 0, 0, 0
	cov := []Coverage{
		full("2027-03-14", 24), full("2027-03-21", 24), full("2027-03-28", 23),
		frag("2027-03-15"), frag("2027-03-22"), frag("2027-03-29"),
		short,
		full("2027-03-31", 24), // today
	}
	p := Learn(LearnInput{Type: TypeWasher, Usage: UsageCycle, Coverage: cov, Now: now, Loc: ams})
	want := [7]int{0, 0, 0, 0, 0, 0, 3}
	if p.Heatmap.FullDays != want {
		t.Fatalf("whole days per weekday %v, want %v", p.Heatmap.FullDays, want)
	}
	// autumn: the 25-hour day of 31 October 2027 counts when measured whole
	// (its repeated hour holds 120 minutes), and not with an hour missing
	autumn := full("2027-10-31", 24)
	autumn.Measured[2] = 120
	gap := full("2027-10-24", 24)
	for h := 3; h < 6; h++ {
		gap.Measured[h] = 0 // 21 of 24 hours: below FullDay
	}
	late := Learn(LearnInput{Type: TypeWasher, Usage: UsageCycle, Coverage: []Coverage{full("2027-10-17", 24), gap, autumn},
		Now: time.Date(2027, 11, 3, 12, 0, 0, 0, ams), Loc: ams})
	if got := late.Heatmap.FullDays[6]; got != 2 {
		t.Fatalf("autumn Sundays: %d whole days, want 2 (17 and 31 October)", got)
	}
	// the fragments are still measured hours of the pattern: zero, not unknown
	if c := p.Heatmap.Starts[0][9]; c == nil || *c != 0 {
		t.Fatalf("Monday 09:00: %v", c)
	}
	if c := p.Heatmap.Starts[0][15]; c != nil {
		t.Fatalf("Monday 15:00 was never measured: %v", *c)
	}
}
