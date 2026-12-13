package appliance

import (
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// actStep is the poll interval of the simulated air conditioner.
const actStep = 4 * time.Minute

// series samples v(t) every actStep in [from, to), skipping the times
// skip reports (a gap in the history).
func series(from, to time.Time, v func(t time.Time) float64, skip func(t time.Time) bool) []plugin.Sample {
	var out []plugin.Sample
	for t := from; t.Before(to); t = t.Add(actStep) {
		if skip != nil && skip(t) {
			continue
		}
		out = append(out, plugin.Sample{T: t.UTC(), V: v(t)})
	}
	return out
}

// between reports whether t lies in [a, b) of the day of day.
func between(t, day time.Time, a, b time.Duration) bool {
	return !t.Before(day.Add(a)) && t.Before(day.Add(b))
}

func TestDetectActivityRunsSplitAtGaps(t *testing.T) {
	day := time.Date(2027, 3, 3, 0, 0, 0, 0, ams)
	to := day.AddDate(0, 0, 1)
	on := func(t time.Time) float64 {
		if between(t, day, 8*time.Hour, 12*time.Hour) {
			return 1
		}
		return 0
	}
	gap := func(t time.Time) bool { return between(t, day, 10*time.Hour, 10*time.Hour+40*time.Minute) }
	res := DetectActivity(ActivityInput{On: series(day.Add(-plugin.OnLeadIn), to, on, gap), From: day, To: to, Keep: day, Loc: ams})
	if len(res.Cycles) != 2 {
		t.Fatalf("%d periods, want 2 (split at the gap): %+v", len(res.Cycles), res.Cycles)
	}
	want := [][2]time.Time{{day.Add(8 * time.Hour), day.Add(10 * time.Hour)}, {day.Add(10*time.Hour + 40*time.Minute), day.Add(12 * time.Hour)}}
	for i, w := range want {
		if e := res.Cycles[i]; !e.Start.Equal(w[0]) || !e.End.Equal(w[1]) || e.Origin != EventActivity {
			t.Errorf("period %d: %s %s-%s, want %s-%s", i, e.Origin, e.Start.In(ams), e.End.In(ams), w[0], w[1])
		}
	}
	if !res.SafeTo.Equal(to) || len(res.Coverage) != 1 {
		t.Fatalf("safe to %s, %d days", res.SafeTo, len(res.Coverage))
	}
	c := res.Coverage[0]
	// the gap is unknown: hour 10 was seen only from 10:40
	if c.Measured[9] != 60 || c.Active[9] != 60 || c.Measured[10] != 20 || c.Active[10] != 20 || c.Measured[13] != 60 || c.Active[13] != 0 {
		t.Fatalf("coverage measured %v active %v", c.Measured, c.Active)
	}
	if c.measuredMinutes() != 24*60-40 {
		t.Fatalf("observed %d minutes, want the day without the gap", c.measuredMinutes())
	}
}

func TestDetectActivityModeWhileOn(t *testing.T) {
	day := time.Date(2027, 3, 3, 0, 0, 0, 0, ams)
	to := day.AddDate(0, 0, 1)
	on := func(t time.Time) float64 {
		if between(t, day, 8*time.Hour, 9*time.Hour) {
			return 1
		}
		return 0
	}
	// the mode stays "heat" while the unit is off all day; while it is on
	// it cools most of the time
	mode := func(t time.Time) float64 {
		switch {
		case between(t, day, 8*time.Hour, 8*time.Hour+40*time.Minute):
			return -1
		case between(t, day, 8*time.Hour, 9*time.Hour):
			return 1
		}
		return 1
	}
	res := DetectActivity(ActivityInput{On: series(day, to, on, nil), Mode: series(day, to, mode, nil), From: day, To: to,
		Keep: day, Loc: ams})
	if len(res.Cycles) != 1 || res.Cycles[0].Mode != ModeCool {
		t.Fatalf("periods %+v, want one cooling (the mode while off does not count)", res.Cycles)
	}
	res = DetectActivity(ActivityInput{On: series(day, to, on, nil), From: day, To: to, Keep: day, Loc: ams})
	if len(res.Cycles) != 1 || res.Cycles[0].Mode != "" {
		t.Fatalf("without mode samples: %+v, want an unknown mode", res.Cycles)
	}
}

func TestDetectActivityOpenAndRunning(t *testing.T) {
	day := time.Date(2027, 3, 3, 0, 0, 0, 0, ams)
	to := day.Add(20 * time.Hour)
	on := func(t time.Time) float64 {
		if t.Before(day.Add(3*time.Hour)) || !t.Before(day.Add(18*time.Hour)) {
			return 1
		}
		return 0
	}
	// the oldest stored sample is on: that period may have started before
	// it; the one at the end still runs
	smp := series(day, to, on, nil)
	res := DetectActivity(ActivityInput{On: smp, From: day, To: to, Keep: day, HistoryFrom: smp[0].T, Loc: ams})
	if len(res.Cycles) != 0 {
		t.Fatalf("periods %+v, want none", res.Cycles)
	}
	if !res.SafeTo.Equal(day.Add(18*time.Hour)) || !res.ReplaceFrom.Equal(day.Add(3*time.Hour)) {
		t.Fatalf("replace from %s safe to %s, want 03:00 and 18:00", res.ReplaceFrom.In(ams), res.SafeTo.In(ams))
	}
}

func TestDetectActivityEnergyOnlyFromOwnMeter(t *testing.T) {
	day := time.Date(2027, 3, 3, 0, 0, 0, 0, ams)
	to := day.AddDate(0, 0, 1)
	on := func(t time.Time) float64 {
		if between(t, day, 8*time.Hour, 10*time.Hour) {
			return 1
		}
		return 0
	}
	in := ActivityInput{On: series(day, to, on, nil), From: day, To: to, Keep: day, Loc: ams}
	res := DetectActivity(in)
	c := res.Coverage[0]
	if len(res.Cycles) != 1 || res.Cycles[0].KWh != nil || c.KWh != 0 || c.Metered == nil || c.meteredMinutes() != 0 {
		t.Fatalf("without a meter: %+v, coverage %+v: want no energy and nothing metered", res.Cycles, c)
	}
	var qs []store.Quarter
	for q := day; q.Before(to); q = q.Add(QuarterStep) {
		v := 0.001
		if between(q, day, 8*time.Hour, 10*time.Hour) {
			v = 0.3
		}
		qs = append(qs, store.Quarter{DeviceID: "skt", Start: q.UTC(), ImportKWh: &v, Quality: history.QualityComplete, Source: store.SourceMeasured})
	}
	in.Quarters, in.Metered = qs, true
	res = DetectActivity(in)
	if e := res.Cycles[0]; e.KWh == nil || *e.KWh != 2.4 || e.Quality != store.SourceMeasured {
		t.Fatalf("with a meter: %+v, want 2.4 kWh measured", e)
	}
	if c := res.Coverage[0]; c.meteredMinutes() != 24*60 || c.KWh != round(2.4+88*0.001, kwhDigits) {
		t.Fatalf("metered %d minutes %g kWh", c.meteredMinutes(), c.KWh)
	}
	// a quarter hour the meter missed: the energy of the period is unknown
	in.Quarters = append(append([]store.Quarter(nil), qs[:33]...), qs[34:]...)
	if res := DetectActivity(in); res.Cycles[0].KWh != nil {
		t.Fatalf("with a gap in the meter: %v kWh, want unknown", *res.Cycles[0].KWh)
	}
}
