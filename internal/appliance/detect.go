package appliance

import (
	"math"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Detection rules (report §3.1, SA R2).
const (
	// StandbyShare: the standby use is the median of the lowest StandbyShare
	// of the complete quarter hours.
	StandbyShare = 0.5
	// ActiveMarginKWh and ActiveStandbyFactor: a quarter hour is active when
	// it uses at least max(standby + ActiveMarginKWh, ActiveStandbyFactor ×
	// standby) (16 W above standby).
	ActiveMarginKWh     = 0.004
	ActiveStandbyFactor = 2.0
	// StandbyWindow is how much history before a detection the standby use is
	// taken from, so it does not depend on where a step starts.
	StandbyWindow = 7 * 24 * time.Hour
	// Standstill: this many consecutive minutes at standby level end a cycle;
	// a pause with such a standstill is never bridged.
	Standstill = 10 * time.Minute
	// SplitFactor: a bridged cycle longer than SplitFactor × the learned p90
	// duration is split again at its longest pause.
	SplitFactor = 1.5
	// MaxCycle is the longest a cycle can last; detection looks this far
	// back so a cycle across the start of a step stays one cycle.
	MaxCycle = 24 * time.Hour
	// quarterKWhToW converts energy per quarter hour to average power.
	quarterKWhToW = 4 * 1000
)

// Standby returns the standby use per quarter hour of a device: the median
// of the lowest StandbyShare of its complete quarter hours; 0 without any.
func Standby(qs []store.Quarter) float64 {
	var v []float64
	for _, q := range qs {
		if q.Quality == history.QualityComplete && q.ImportKWh != nil {
			v = append(v, math.Max(0, *q.ImportKWh))
		}
	}
	if len(v) == 0 {
		return 0
	}
	sort.Float64s(v)
	low := v[:max(1, int(float64(len(v))*StandbyShare))]
	return low[len(low)/2]
}

// Threshold is the energy per quarter hour from which a device is active.
func Threshold(standby float64) float64 {
	return math.Max(standby+ActiveMarginKWh, ActiveStandbyFactor*standby)
}

// DetectInput is what a detection runs on: the quarter hours of one meter
// that measures the appliance alone, from From (a local midnight at least
// MaxCycle before Keep) to To.
type DetectInput struct {
	Quarters []store.Quarter
	From, To time.Time
	// Keep: cycles that end at or before Keep are not returned (they were
	// detected before and stay as they are).
	Keep    time.Time
	Standby float64 // kWh per quarter hour
	Type    Type
	Usage   Usage
	// P90 is the learned p90 duration of a cycle (0: unknown, no split).
	P90 time.Duration
	// Minutes returns the minute data of the meter in [from, to) (nil: none).
	Minutes func(from, to time.Time) []store.Minute
	// Known are the measured cycles stored before. A pause inside one of
	// them was bridged on minute evidence; once those minutes are pruned it
	// stays bridged, so a detection gives the same cycles again.
	Known []Event
	// MinutesFrom is the oldest minute still stored for the meter (zero:
	// unknown). Minutes before it were pruned, not missing.
	MinutesFrom time.Time
	Loc         *time.Location
}

// DetectResult is what a detection found: the cycles that end after Keep,
// the coverage of the local days from the day of ReplaceFrom to the day of
// SafeTo, where the stored cycles are to be replaced from, and how far the
// result is final (the start of a cycle still running at To, else To).
type DetectResult struct {
	Cycles      []Event
	Coverage    []Coverage
	ReplaceFrom time.Time
	SafeTo      time.Time
}

// slot is one quarter hour of the detection grid.
type slot struct {
	start    time.Time
	complete bool
	active   bool
	kwh      float64
	imported bool
}

// run is a block of active quarter hours [a, b) of the grid; bridges are the
// grid indexes of the quarter hours a bridged pause consisted of.
type run struct {
	a, b    int
	bridges []int
}

// DetectCycles finds the cycles of an appliance in its own meter's quarter
// hours. A cycle is a block of active complete quarter hours closed on both
// sides by a complete quarter hour that is not active; a block next to a
// quarter hour that is missing or not complete is dropped (counted as
// dropped by a gap). A pause between two cycles is bridged only when the type
// allows a pause that long and minute data show no standstill in it; a
// bridged cycle much longer than the learned p90 is split again. The
// boundaries always come from the quarter hours, so a detection gives the
// same cycles after the minutes were pruned (with bridges only where minutes
// were). Continuous and variable appliances get no cycles, only coverage.
func DetectCycles(in DetectInput) DetectResult {
	thr := Threshold(in.Standby)
	n := int(in.To.Sub(in.From) / QuarterStep)
	if n < 0 {
		n = 0
	}
	grid := make([]slot, n)
	byStart := make(map[int64]store.Quarter, len(in.Quarters))
	for _, q := range in.Quarters {
		byStart[q.Start.Unix()] = q
	}
	for i := range grid {
		t := in.From.Add(time.Duration(i) * QuarterStep)
		s := slot{start: t}
		if q, ok := byStart[t.Unix()]; ok && q.Quality == history.QualityComplete && q.ImportKWh != nil {
			s.complete = true
			s.kwh = math.Max(0, *q.ImportKWh)
			s.active = s.kwh >= thr
			s.imported = q.Source == store.SourceImport
		}
		grid[i] = s
	}

	res := DetectResult{SafeTo: in.To, ReplaceFrom: in.Keep}
	dropped := map[string]int{}
	var closed []run
	for i := 0; i < n; {
		if !grid[i].active {
			i++
			continue
		}
		j := i
		for j < n && grid[j].active {
			j++
		}
		switch {
		case j == n:
			// still running at the end of the window: not final yet
			res.SafeTo = grid[i].start
		case i == 0 || !grid[i-1].complete || !grid[j].complete:
			if i > 0 && !cutBefore(grid, i) {
				dropped[dayOf(grid[i].start, in.Loc)]++
			}
		default:
			closed = append(closed, run{a: i, b: j})
		}
		if j == n {
			break
		}
		i = j
	}
	if in.Usage == UsageCycle {
		maxPause := int(MaxPause(in.Type) / QuarterStep)
		merged := bridge(closed, grid, maxPause, thr, in.Minutes, in.MinutesFrom, in.Known)
		var limit int
		if in.P90 > 0 {
			limit = int(math.Ceil(SplitFactor * float64(in.P90) / float64(QuarterStep)))
		}
		for _, r := range merged {
			for _, part := range split(r, limit, grid) {
				if part.b <= part.a || grid[part.b-1].start.Add(QuarterStep).After(res.SafeTo) {
					continue
				}
				ev := cycle(part, grid)
				if !ev.End.After(in.Keep) {
					continue
				}
				if ev.Start.Before(res.ReplaceFrom) {
					res.ReplaceFrom = ev.Start
				}
				res.Cycles = append(res.Cycles, ev)
			}
		}
	}
	if res.SafeTo.Before(res.ReplaceFrom) {
		res.ReplaceFrom = res.SafeTo
	}
	res.Coverage = coverage(grid, res.ReplaceFrom, res.SafeTo, dropped, in.Loc)
	return res
}

// bridge joins closed runs whose pause is short enough for the type and that
// minute data prove had no standstill.
func bridge(runs []run, grid []slot, maxPause int, thr float64, minutes func(from, to time.Time) []store.Minute, minutesFrom time.Time, known []Event) []run {
	if len(runs) == 0 {
		return nil
	}
	out := []run{runs[0]}
	for _, r := range runs[1:] {
		last := &out[len(out)-1]
		gap := r.a - last.b
		from, to := grid[last.b].start, grid[r.a].start
		if maxPause > 0 && gap <= maxPause && quiet(grid[last.b:r.a]) &&
			bridged(from, to, grid[last.a].start, grid[r.b-1].start.Add(QuarterStep), thr, minutes, minutesFrom, known) {
			for k := last.b; k < r.a; k++ {
				last.bridges = append(last.bridges, k)
			}
			last.bridges = append(last.bridges, r.bridges...)
			last.b = r.b
			continue
		}
		out = append(out, r)
	}
	return out
}

// bridged reports whether the pause [from, to) between two runs that span
// [a, b) is part of one cycle: minute data cover it and show no standstill,
// or, without minute evidence of the pause (none, or partly pruned before
// minutesFrom), a stored cycle spanning both runs was bridged when its
// minutes were there. Minute data that show a standstill always win.
func bridged(from, to, a, b time.Time, thr float64, minutes func(from, to time.Time) []store.Minute, minutesFrom time.Time, known []Event) bool {
	if minutes != nil {
		switch noStandstill(from, to, thr, minutes, minutesFrom) {
		case evidenceYes:
			return true
		case evidenceNo:
			return false
		}
	}
	for _, k := range known {
		if !k.Start.After(a) && !k.End.Before(b) {
			return true
		}
	}
	return false
}

// Minute evidence of a pause.
const (
	evidenceNone = iota // no minute data of the pause
	evidenceYes         // minute data cover it: no standstill
	evidenceNo          // a standstill, or the pause only partly covered
)

// quiet reports whether every quarter hour of a pause is complete and not
// active: only such a pause can be bridged.
func quiet(pause []slot) bool {
	for _, s := range pause {
		if !s.complete || s.active {
			return false
		}
	}
	return true
}

// noStandstill tells whether minute data cover the pause [from, to)
// completely and show no Standstill minutes in a row at standby level that
// touch it (evidenceYes), show such a standstill or miss minutes that should
// be stored (evidenceNo), or hold nothing of the pause or only the part
// after minutesFrom, the minutes before it being pruned (evidenceNone).
func noStandstill(from, to time.Time, thr float64, minutes func(from, to time.Time) []store.Minute, minutesFrom time.Time) int {
	ms := minutes(from.Add(-Standstill), to.Add(Standstill))
	at := make(map[int64]store.Minute, len(ms))
	for _, m := range ms {
		at[m.Minute.Unix()] = m
	}
	seen, missing, pruned := 0, 0, 0
	for t := from; t.Before(to); t = t.Add(time.Minute) {
		m, ok := at[t.Unix()]
		switch {
		case ok && m.Samples > 0 && m.RateAvg != nil:
			seen++
		case !minutesFrom.IsZero() && t.Before(minutesFrom):
			pruned++
		default:
			missing++
		}
	}
	switch {
	case seen == 0:
		return evidenceNone
	case missing > 0:
		return evidenceNo
	}
	thrW := thr * quarterKWhToW
	need := int(Standstill / time.Minute)
	streak := 0
	var streakStart time.Time
	for t := from.Add(-Standstill); t.Before(to.Add(Standstill)); t = t.Add(time.Minute) {
		m, ok := at[t.Unix()]
		if !ok || m.RateAvg == nil || *m.RateAvg >= thrW {
			streak = 0
			continue
		}
		if streak == 0 {
			streakStart = t
		}
		streak++
		end := t.Add(time.Minute)
		if streak >= need && end.After(from) && streakStart.Before(to) {
			return evidenceNo
		}
	}
	if pruned > 0 {
		return evidenceNone
	}
	return evidenceYes
}

// split cuts a bridged run longer than limit quarter hours at its longest
// pause (nearest the middle on a tie) until every part fits or no bridge is
// left. limit 0: no split.
func split(r run, limit int, grid []slot) []run {
	if limit <= 0 || r.b-r.a <= limit || len(r.bridges) == 0 {
		return []run{r}
	}
	// pauses are consecutive bridged quarter hours
	type pause struct{ a, b int }
	var ps []pause
	for _, k := range r.bridges {
		if len(ps) > 0 && ps[len(ps)-1].b == k {
			ps[len(ps)-1].b++
			continue
		}
		ps = append(ps, pause{k, k + 1})
	}
	mid := float64(r.a+r.b) / 2
	best := ps[0]
	for _, p := range ps[1:] {
		lp, lb := p.b-p.a, best.b-best.a
		if lp > lb || (lp == lb && math.Abs(float64(p.a+p.b)/2-mid) < math.Abs(float64(best.a+best.b)/2-mid)) {
			best = p
		}
	}
	var left, right run
	left = run{a: r.a, b: best.a}
	right = run{a: best.b, b: r.b}
	for _, k := range r.bridges {
		switch {
		case k < best.a:
			left.bridges = append(left.bridges, k)
		case k >= best.b:
			right.bridges = append(right.bridges, k)
		}
	}
	return append(split(left, limit, grid), split(right, limit, grid)...)
}

// cycle makes the measured event of a run: its boundaries, energy and shape
// come from the quarter hours.
func cycle(r run, grid []slot) Event {
	ev := Event{Origin: EventMeasured, Start: grid[r.a].start, End: grid[r.b-1].start.Add(QuarterStep),
		Quality: store.SourceMeasured, UserState: StateNone}
	sum := 0.0
	ev.Shape = make([]float64, 0, r.b-r.a)
	for k := r.a; k < r.b; k++ {
		sum += grid[k].kwh
		ev.Shape = append(ev.Shape, round(grid[k].kwh, kwhDigits))
		if grid[k].imported {
			ev.Quality = store.SourceImport
		}
	}
	sum = round(sum, kwhDigits)
	ev.KWh = &sum
	return ev
}

// cutBefore reports whether the run starting at i is the rest of a run that
// a gap cut: incomplete quarter hours right before it, with activity before
// them. That cycle was counted as dropped once already.
func cutBefore(grid []slot, i int) bool {
	k := i - 1
	for k >= 0 && !grid[k].complete {
		k--
	}
	return k < i-1 && k >= 0 && grid[k].active
}

// coverage counts per local day from the day of from to the day of to what
// was measured completely before to: minutes per local clock hour, active
// minutes, energy and dropped cycles. The grid starts at a local midnight at
// or before the first day.
func coverage(grid []slot, from, to time.Time, dropped map[string]int, loc *time.Location) []Coverage {
	byDay := map[string]*Coverage{}
	var order []string
	for d := localMidnight(from, loc); d.Before(to); d = d.AddDate(0, 0, 1) {
		key := d.Format(time.DateOnly)
		byDay[key] = &Coverage{Day: key, Dropped: dropped[key]}
		order = append(order, key)
	}
	for _, s := range grid {
		if !s.complete || !s.start.Before(to) {
			continue
		}
		c, ok := byDay[dayOf(s.start, loc)]
		if !ok {
			continue
		}
		h := s.start.In(loc).Hour()
		c.Measured[h] += int(QuarterStep / time.Minute)
		if s.active {
			c.Active[h] += int(QuarterStep / time.Minute)
		}
		c.KWh += s.kwh
	}
	out := make([]Coverage, 0, len(order))
	for _, k := range order {
		c := *byDay[k]
		c.KWh = round(c.KWh, kwhDigits)
		out = append(out, c)
	}
	return out
}

// kwhDigits: stored energies are rounded to Wh.
const kwhDigits = 3

func round(v float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(v*p) / p
}

// dayOf is the local day of t.
func dayOf(t time.Time, loc *time.Location) string { return t.In(loc).Format(time.DateOnly) }

// localMidnight is the start of the local day of t.
func localMidnight(t time.Time, loc *time.Location) time.Time {
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
}
