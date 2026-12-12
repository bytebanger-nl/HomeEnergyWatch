package appliance

import (
	"math"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// detect runs a detection of a whole simulated window.
func detect(s *sim, typ Type, minutes bool, known []Event) DetectResult {
	qs := s.quarters("dev")
	to := s.from.Add(time.Duration(len(s.watts)) * time.Minute)
	in := DetectInput{Quarters: qs, From: s.from, To: to, Keep: s.from, Standby: Standby(qs), Type: typ, Usage: UsageCycle, Loc: ams, Known: known}
	if minutes {
		in.Minutes = s.minuteFunc()
	}
	return DetectCycles(in)
}

func TestStandbyAndThreshold(t *testing.T) {
	from := time.Date(2027, 5, 3, 0, 0, 0, 0, ams)
	s := newSim(from, from.AddDate(0, 0, 2), 4) // 4 W standby: 0.001 kWh per quarter
	s.wash(from.Add(10*time.Hour), 20, 2000, 60, 50)
	sb := Standby(s.quarters("dev"))
	if !near(sb, 0.001, 1e-9) {
		t.Fatalf("standby %v, want 0.001", sb)
	}
	if thr := Threshold(sb); !near(thr, 0.005, 1e-9) {
		t.Fatalf("threshold %v, want standby + 0.004", thr)
	}
	if thr := Threshold(0.01); !near(thr, 0.02, 1e-9) {
		t.Fatalf("threshold of a high standby %v, want twice the standby", thr)
	}
}

// A wash whose drum runs at 40-60 W is one cycle of its whole length: the
// threshold sits just above the device's own standby, not at 80 W (#143).
func TestDrumPhaseBelongsToTheCycle(t *testing.T) {
	from := time.Date(2027, 5, 3, 0, 0, 0, 0, ams)
	s := newSim(from, from.AddDate(0, 0, 1), 1)
	start := from.Add(19 * time.Hour)
	s.wash(start, 30, 1500, 75, 45)
	res := detect(s, TypeWasher, false, nil)
	if len(res.Cycles) != 1 {
		t.Fatalf("cycles %d, want 1", len(res.Cycles))
	}
	c := res.Cycles[0]
	want := 0.75 + 75.0/60*0.045 + 0 // heating 0.75 kWh, drum 56 Wh
	if !c.Start.Equal(start) || !c.End.Equal(start.Add(105*time.Minute)) || !near(*c.KWh, want, 0.002) || len(c.Shape) != 7 {
		t.Fatalf("cycle %v-%v %.3f kWh shape %v, want 19:00-20:45 %.3f kWh", c.Start, c.End, *c.KWh, c.Shape, want)
	}
}

// standby below the threshold is not a cycle
func TestStandbyIsNotACycle(t *testing.T) {
	from := time.Date(2027, 5, 3, 0, 0, 0, 0, ams)
	s := newSim(from, from.AddDate(0, 0, 3), 3)
	if res := detect(s, TypeWasher, false, nil); len(res.Cycles) != 0 {
		t.Fatalf("standby gave %d cycles", len(res.Cycles))
	}
}

// A quarter hour that is not complete, or missing altogether, drops the
// cycle it cuts; it is counted as dropped by a gap on its day.
func TestGapDropsTheCycle(t *testing.T) {
	from := time.Date(2027, 5, 3, 0, 0, 0, 0, ams)
	s := newSim(from, from.AddDate(0, 0, 1), 1)
	s.wash(from.Add(9*time.Hour), 20, 2000, 60, 50)
	s.wash(from.Add(19*time.Hour), 20, 2000, 60, 50)
	qs := s.quarters("dev")
	qs[9*4+2].Quality = history.QualityPartial // inside the morning wash
	qs = append(qs[:19*4+1], qs[19*4+2:]...)   // a missing row inside the evening wash
	res := DetectCycles(DetectInput{Quarters: qs, From: from, To: from.AddDate(0, 0, 1), Keep: from, Standby: 0.00025, Type: TypeWasher, Usage: UsageCycle, Loc: ams})
	if len(res.Cycles) != 0 {
		t.Fatalf("cycles cut by gaps were counted: %d", len(res.Cycles))
	}
	if len(res.Coverage) != 1 || res.Coverage[0].Dropped != 2 {
		t.Fatalf("coverage %+v, want 2 dropped on the day", res.Coverage)
	}
	if got := res.Coverage[0].Measured[9]; got != 45 {
		t.Fatalf("measured minutes of 09:00 %d, want 45 (one quarter partial)", got)
	}
}

// A cycle still running at the end of the window is not final: the result
// is final up to its start, and it is not returned.
func TestOpenCycleIsNotFinal(t *testing.T) {
	from := time.Date(2027, 5, 3, 0, 0, 0, 0, ams)
	s := newSim(from, from.Add(20*time.Hour), 1)
	s.wash(from.Add(9*time.Hour), 20, 2000, 60, 50)
	s.wash(from.Add(19*time.Hour), 20, 2000, 60, 50) // runs past 20:00
	res := detect(s, TypeWasher, false, nil)
	if len(res.Cycles) != 1 || !res.SafeTo.Equal(from.Add(19*time.Hour)) {
		t.Fatalf("cycles %d safe to %v, want 1 and 19:00", len(res.Cycles), res.SafeTo)
	}
}

// R2: two washes 20 minutes apart with a standstill in between are two
// cycles, also with minute data.
func TestTwoWashesWithAStandstillAreTwo(t *testing.T) {
	from := time.Date(2027, 5, 3, 0, 0, 0, 0, ams)
	s := newSim(from, from.AddDate(0, 0, 1), 1)
	s.wash(from.Add(9*time.Hour), 20, 2000, 55, 50)                 // 09:00-10:15
	s.wash(from.Add(10*time.Hour+35*time.Minute), 20, 2000, 55, 50) // after 20 minutes standstill
	for _, minutes := range []bool{false, true} {
		if res := detect(s, TypeWasher, minutes, nil); len(res.Cycles) != 2 {
			t.Fatalf("minutes %v: %d cycles, want 2", minutes, len(res.Cycles))
		}
	}
}

// R2: one wash with a soak pause without a standstill is one cycle, but only
// with minute data; without minutes it is never merged.
func TestPauseWithoutStandstillIsOneWithMinutes(t *testing.T) {
	from := time.Date(2027, 5, 3, 0, 0, 0, 0, ams)
	s := newSim(from, from.AddDate(0, 0, 1), 1)
	s.wash(from.Add(9*time.Hour), 20, 2000, 25, 50) // 09:00-09:45
	s.soak(from.Add(9*time.Hour+45*time.Minute), 15)
	s.set(from.Add(10*time.Hour), 45, 50)
	if res := detect(s, TypeWasher, true, nil); len(res.Cycles) != 1 || !res.Cycles[0].End.Equal(from.Add(10*time.Hour+45*time.Minute)) {
		t.Fatalf("with minutes: %+v, want one cycle 09:00-10:45", res.Cycles)
	}
	res := detect(s, TypeWasher, false, nil)
	if len(res.Cycles) != 2 {
		t.Fatalf("without minutes: %d cycles, want 2 (never merged)", len(res.Cycles))
	}
	// a dryer never bridges a pause
	if res := detect(s, TypeDryer, true, nil); len(res.Cycles) != 2 {
		t.Fatalf("dryer: %d cycles, want 2", len(res.Cycles))
	}
}

// A detection after the minutes were pruned gives the same cycles: the
// stored cycle keeps a bridge that minute data proved.
func TestDetectionIsIdempotentAfterMinutePruning(t *testing.T) {
	from := time.Date(2027, 5, 3, 0, 0, 0, 0, ams)
	s := newSim(from, from.AddDate(0, 0, 1), 1)
	s.wash(from.Add(9*time.Hour), 20, 2000, 25, 50)
	s.soak(from.Add(9*time.Hour+45*time.Minute), 15)
	s.set(from.Add(10*time.Hour), 45, 50)
	first := detect(s, TypeWasher, true, nil)
	if len(first.Cycles) != 1 {
		t.Fatalf("with minutes: %d cycles", len(first.Cycles))
	}
	again := detect(s, TypeWasher, false, first.Cycles)
	if len(again.Cycles) != 1 || !again.Cycles[0].Start.Equal(first.Cycles[0].Start) || !again.Cycles[0].End.Equal(first.Cycles[0].End) ||
		*again.Cycles[0].KWh != *first.Cycles[0].KWh {
		t.Fatalf("after pruning: %+v, want %+v", again.Cycles, first.Cycles)
	}
}

// A bridged cycle much longer than the learned p90 is split again at its
// pause.
func TestLongBridgedCycleIsSplit(t *testing.T) {
	from := time.Date(2027, 5, 3, 0, 0, 0, 0, ams)
	s := newSim(from, from.AddDate(0, 0, 1), 1)
	s.wash(from.Add(9*time.Hour), 20, 2000, 40, 50) // 09:00-10:00
	s.soak(from.Add(10*time.Hour), 15)
	s.wash(from.Add(10*time.Hour+15*time.Minute), 20, 2000, 40, 50)
	qs := s.quarters("dev")
	in := DetectInput{Quarters: qs, From: from, To: from.AddDate(0, 0, 1), Keep: from, Standby: Standby(qs), Type: TypeWasher,
		Usage: UsageCycle, Minutes: s.minuteFunc(), Loc: ams}
	if res := DetectCycles(in); len(res.Cycles) != 1 {
		t.Fatalf("no p90: %d cycles, want 1", len(res.Cycles))
	}
	in.P90 = time.Hour // 1.5 × 1 h < 2 h 15 m
	res := DetectCycles(in)
	if len(res.Cycles) != 2 || !res.Cycles[0].End.Equal(from.Add(10*time.Hour)) || !res.Cycles[1].Start.Equal(from.Add(10*time.Hour+15*time.Minute)) {
		t.Fatalf("split: %+v", res.Cycles)
	}
}

// A day of 23 or 25 hours (92 or 100 quarter hours) is counted by the local
// clock: the repeated hour holds 120 measured minutes.
func TestCoverageOnDSTDays(t *testing.T) {
	for _, c := range []struct {
		day     time.Time
		minutes int
		hour2   int
	}{
		{time.Date(2027, 3, 28, 0, 0, 0, 0, ams), 23 * 60, 0},
		{time.Date(2027, 10, 31, 0, 0, 0, 0, ams), 25 * 60, 120},
	} {
		s := newSim(c.day, c.day.AddDate(0, 0, 1), 1)
		qs := s.quarters("dev")
		if want := c.minutes / 15; len(qs) != want {
			t.Fatalf("%s: %d quarters, want %d", c.day.Format(time.DateOnly), len(qs), want)
		}
		res := DetectCycles(DetectInput{Quarters: qs, From: c.day, To: c.day.AddDate(0, 0, 1), Keep: c.day, Standby: Standby(qs),
			Type: TypeWasher, Usage: UsageCycle, Loc: ams})
		cov := res.Coverage[0]
		if cov.measuredMinutes() != c.minutes || cov.Measured[2] != c.hour2 {
			t.Fatalf("%s: %d minutes, 02:00 %d; want %d and %d", cov.Day, cov.measuredMinutes(), cov.Measured[2], c.minutes, c.hour2)
		}
	}
}

// Cycles that ended before Keep are not returned; one across Keep is, and
// moves where the replacement starts.
func TestKeepAndReplaceFrom(t *testing.T) {
	from := time.Date(2027, 5, 3, 0, 0, 0, 0, ams)
	s := newSim(from, from.AddDate(0, 0, 1), 1)
	s.wash(from.Add(9*time.Hour), 20, 2000, 60, 50)
	s.wash(from.Add(19*time.Hour), 20, 2000, 60, 50)
	qs := s.quarters("dev")
	keep := from.Add(19*time.Hour + 30*time.Minute)
	res := DetectCycles(DetectInput{Quarters: qs, From: from, To: from.AddDate(0, 0, 1), Keep: keep, Standby: Standby(qs), Type: TypeWasher, Usage: UsageCycle, Loc: ams})
	if len(res.Cycles) != 1 || !res.ReplaceFrom.Equal(from.Add(19*time.Hour)) {
		t.Fatalf("cycles %d replace from %v", len(res.Cycles), res.ReplaceFrom)
	}
}

// S3: minutes pruned in the middle of a pause (older ones gone) are no
// evidence either way: a stored bridged cycle keeps the bridge. A minute
// missing after the oldest stored minute is evidence against it.
func TestPartlyPrunedPauseKeepsTheBridge(t *testing.T) {
	b := time.Date(2027, 2, 1, 10, 0, 0, 0, time.UTC)
	from, to := b, b.Add(15*time.Minute)
	w := 40.0
	oldest := b.Add(7 * time.Minute)
	mins := func(lo, hi time.Time) []store.Minute {
		var out []store.Minute
		for t := oldest; t.Before(hi); t = t.Add(time.Minute) {
			out = append(out, store.Minute{Minute: t, Samples: 6, RateAvg: &w})
		}
		return out
	}
	known := []Event{{Start: b.Add(-time.Hour), End: b.Add(time.Hour)}}
	if !bridged(from, to, b.Add(-time.Hour), b.Add(time.Hour), 0.01, mins, oldest, known) {
		t.Fatal("partly pruned pause: the stored bridge was not kept")
	}
	if bridged(from, to, b.Add(-time.Hour), b.Add(time.Hour), 0.01, mins, b.Add(-24*time.Hour), known) {
		t.Fatal("minutes missing after the oldest stored minute were taken as no evidence")
	}
}
