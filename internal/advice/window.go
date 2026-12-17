package advice

import (
	"math"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
)

// Uncertainty of a run (report §4.5, SA R5).
const (
	// PeakShare is the share of the energy in the first or the last quarter
	// hour of the head and tail variants of an unknown shape.
	PeakShare = 0.6
	// noUsual marks a weekday without a usual start.
	noUsual = -1
)

// Window is one run of a profile: when it starts and ends (at the central
// duration), and what the whole run costs in the central scenario
// (costs.PriceSet.Run: the energy in its quarter hours, priced with the
// net-metering position that run creates).
type Window struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	EUR   float64   `json:"eur"`
	// Netted: part of its energy is netted against feed-in (salderen).
	Netted bool `json:"netted"`
	// Conditional: the cost rests on export that is not known yet (see
	// costs.Run). Not a final cost.
	Conditional bool `json:"conditional"`
}

// Reasons why a day has no best window.
const (
	ReasonOK         = "ok"
	ReasonNoFeasible = "no_feasible" // no run fits the availability, quiet hours and deadline
	ReasonNotDecided = "not_decided" // runs fit, but their prices are not known yet
)

// Kinds of reference: the usual start of the pattern, or the earliest
// decided run that fits (#143).
const (
	RefUsual    = "usual"
	RefEarliest = "earliest"
)

// Why the advice of a day with a best run is what it is (DayAdvice.Why):
// the engine's own verdict, which a screen only puts into words.
const (
	WhyShift          = "shift"           // the best run beats the reference in every scenario by the threshold
	WhyCheapest       = "cheapest"        // the reference is the cheapest run (no difference of a cent)
	WhyBelowThreshold = "below_threshold" // a cheaper run, but its central saving is below the threshold
	WhyUncertain      = "uncertain"       // the central saving reaches the threshold, a scenario's does not (or it rests on export)
	WhyIncomplete     = "incomplete"      // not every scenario could be priced: no shift
)

// NoDifferenceEUR: a saving below it rounds to € 0,00 and is no difference.
const NoDifferenceEUR = 0.005

// The uncertainty that decided against an advice.
const (
	DecisiveEnergy   = "energy"
	DecisiveDuration = "duration"
	DecisiveShape    = "shape"
)

// States of the usual start of an appliance on one day (DayUsual.State).
const (
	UsualPriced   = "priced"   // the usual start is the reference: its run fits and is decided
	UsualPassed   = "passed"   // today: the usual start has begun or passed
	UsualUnpriced = "unpriced" // its run fits, but not all its prices are known yet
	UsualOutside  = "outside"  // its run does not fit the windows, quiet hours or deadline
	UsualNotUsed  = "not_used" // the pattern shows no use on this weekday
	UsualNone     = "none"     // a pattern, but no usual start on this weekday
	UsualUnknown  = "unknown"  // no pattern with at least medium confidence
)

// DayUsual is the usual start of an appliance on one day, from its learned
// pattern: Start and End (at the central duration) are set for the states
// priced, passed, unpriced and outside.
type DayUsual struct {
	State string     `json:"state"`
	Start *time.Time `json:"start,omitempty"`
	End   *time.Time `json:"end,omitempty"`
}

// Range is the smallest and largest saving over the scenarios.
type Range struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

// DayAdvice is the advice for one local day. Reference is the usual start
// when the pattern makes it likely that day, else the earliest decided run
// that fits. Best is the cheapest decided run that starts on the day.
// Provisional: a fitting run of that day is not decided yet and could still
// be cheaper. Conditional: the costs rest on export that is not known yet.
// A shift is advised only when Best is neither and the smallest saving over
// all scenarios reaches the threshold.
type DayAdvice struct {
	Forecast    bool    `json:"forecast,omitempty"`
	Day         string  `json:"day"`
	Reason      string  `json:"reason"`
	Best        *Window `json:"best"`
	Reference   *Window `json:"reference"`
	Provisional bool    `json:"provisional"`
	Conditional bool    `json:"conditional"`
	// SavingEUR is Reference minus Best in the central scenario.
	SavingEUR    float64 `json:"saving_eur"`
	ShiftAdvised bool    `json:"shift_advised"`
	// ProvisionalShift: not all runs of the day are decided (Provisional),
	// but within the known prices Best beats Reference in every scenario
	// by the threshold, without resting on unknown export: the best known
	// shift, which may still get cheaper. Never notified.
	ProvisionalShift bool `json:"provisional_shift"`
	// Why is the verdict of a day with a best run (WhyShift ... ;
	// left out without one). Decisive names the uncertainty of WhyUncertain.
	Why string `json:"why,omitempty"`
	// RunAnyway: on a day the pattern shows no use, the best run is firm
	// (decided, not provisional, not conditional) and may be named in case
	// the user runs it anyway; never advised or notified.
	RunAnyway bool `json:"run_anyway,omitempty"`
	// SavingRange is the smallest and largest saving over the scenarios.
	SavingRange *Range  `json:"saving_range"`
	Scenarios   int     `json:"scenarios"`
	Decisive    *string `json:"decisive"`
	// ReferenceKind is how Reference was chosen; left out on a day without
	// a reference.
	ReferenceKind string `json:"reference_kind,omitempty"`
	// Feedback is the user's verdict on this day's advice (nil: none).
	Feedback *string `json:"feedback"`
	// Usual is the usual start on this day and whether it can be compared
	// (nil on a day of an appliance without an advice). On a day the
	// pattern shows no use (UsualNotUsed) no shift is advised.
	Usual *DayUsual `json:"usual"`
}

// Outlook is the advice for one profile: DecidedUntil is the first quarter hour
// without a known price (every run that ends by then is decided).
type Outlook struct {
	DecidedUntil time.Time
	Days         []DayAdvice
}

// Job is what is planned for one appliance: the energy (kWh) and the
// duration (quarter hours) as p10, p50 and p90, the shapes (nil: unknown,
// spread evenly with head and tail variants), when it may run, and the
// threshold of a shift.
type Job struct {
	Energy     [3]float64
	Quarters   [3]int
	Shapes     *appliance.Shapes
	Windows    []appliance.ClockWindow
	QuietFrom  string
	QuietUntil string
	Deadline   string
	MaxDelay   *time.Duration
	MinSaving  float64
	// UsualStarts is per weekday (0 = Monday) the usual start in minutes of
	// the day, noUsual when there is none.
	UsualStarts [7]int
	// NotUsed marks the weekdays on which the pattern shows no use.
	NotUsed [7]bool
}

// JobOf is the job of a #143 profile: one manual point, no pattern.
func JobOf(p Profile) Job {
	k := appliance.QuartersFor(float64(p.DurationMin))
	j := Job{Energy: [3]float64{p.Energy(), p.Energy(), p.Energy()}, Quarters: [3]int{k, k, k},
		QuietFrom: p.QuietFrom, QuietUntil: p.QuietUntil, Deadline: p.Deadline, MinSaving: p.MinSavingEUR}
	if p.From != "" {
		j.Windows = []appliance.ClockWindow{{From: p.From, Until: p.Until}}
	}
	if j.MinSaving <= 0 {
		j.MinSaving = DefaultMinSaving
	}
	for i := range j.UsualStarts {
		j.UsualStarts[i] = noUsual
	}
	return j
}

// scenario is one combination of energy, duration and shape.
type scenario struct {
	e, d, v int // indexes: 0 = p10 / front, 1 = central, 2 = p90 / back
	kwh     []float64
}

// shapeOf is the normalised shape v (0 front, 1 mid, 2 back) over k quarter
// hours.
func (j Job) shapeOf(v, k int) []float64 {
	if j.Shapes != nil && len(j.Shapes.Mid) > 0 {
		src := [3][]float64{j.Shapes.Front, j.Shapes.Mid, j.Shapes.Back}[v]
		if len(src) == 0 {
			src = j.Shapes.Mid
		}
		return appliance.Resample(src, k)
	}
	even := appliance.Resample(nil, k)
	if v == 1 || k == 1 {
		return even
	}
	out := make([]float64, k)
	rest := (1 - PeakShare) / float64(k-1)
	for i := range out {
		out[i] = rest
	}
	if v == 0 {
		out[0] = PeakShare
	} else {
		out[k-1] = PeakShare
	}
	return out
}

// scenarios is the central scenario and the corners (E10, E90) × (D10, D90)
// × (front, back), at most 9, without duplicates.
func (j Job) scenarios() []scenario {
	make1 := func(e, d, v int) scenario {
		k := j.Quarters[d]
		shape := j.shapeOf(v, k)
		kwh := make([]float64, k)
		for i := range kwh {
			kwh[i] = j.Energy[e] * shape[i]
		}
		return scenario{e: e, d: d, v: v, kwh: kwh}
	}
	out := []scenario{make1(1, 1, 1)}
	for _, e := range []int{0, 2} {
		for _, d := range []int{0, 2} {
			for _, v := range []int{0, 2} {
				sc := make1(e, d, v)
				dup := false
				for _, o := range out {
					if sameKWh(o.kwh, sc.kwh) {
						dup = true
						break
					}
				}
				if !dup {
					out = append(out, sc)
				}
			}
		}
	}
	return out
}

func sameKWh(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Abs(a[i]-b[i]) > 1e-12 {
			return false
		}
	}
	return true
}

// variants are the one-dimensional variants of the central scenario, to tell
// which uncertainty decides.
func (j Job) variant(dim string, lo bool) scenario {
	e, d, v := 1, 1, 1
	idx := 2
	if lo {
		idx = 0
	}
	switch dim {
	case DecisiveEnergy:
		e = idx
	case DecisiveDuration:
		d = idx
	default:
		v = idx
	}
	k := j.Quarters[d]
	shape := j.shapeOf(v, k)
	kwh := make([]float64, k)
	for i := range kwh {
		kwh[i] = j.Energy[e] * shape[i]
	}
	return scenario{e: e, d: d, v: v, kwh: kwh}
}

// Plan decides the runs of a job for each day in days, from now. A start
// fits when a run of the p90 duration lies inside a window and outside the
// quiet hours and ends by the deadline of its day: an overrun never breaks a
// hard condition. Every candidate is priced as a whole scenario by
// prices.Run. A gap blocks decisions for the rest of that local day.
// A later day with its own coverage can still be compared independently.
func Plan(j Job, prices costs.PriceSet, days []time.Time, now time.Time, loc *time.Location) Outlook {
	var first []costs.QuarterPrice
	start := ceilQuarter(now)
	for _, q := range prices.Quarters() {
		if !q.Start.Before(start) {
			first = append(first, q)
		}
	}
	decidedUntil := time.Time{}
	if len(first) > 0 {
		decidedUntil = first[len(first)-1].Start.Add(costs.SlotStep)
		for _, q := range first {
			if !q.Known {
				decidedUntil = q.Start
				break
			}
		}
	}
	scen := j.scenarios()
	central := scen[0]
	k90 := max(j.Quarters[0], j.Quarters[1], j.Quarters[2])
	type cand struct {
		w        Window
		decided  bool
		forecast bool
	}
	var all []cand
	var gapDay string
	for i := 0; i+k90 <= len(first); i++ {
		s := first[i].Start
		day := s.In(loc).Format("2006-01-02")
		if !first[i].Known {
			gapDay = day
		}
		if !j.fits(s, k90, loc) {
			continue
		}
		r, ok := prices.Run(s, central.kwh)
		if !ok {
			continue
		}
		w := Window{Start: s, End: s.Add(time.Duration(j.Quarters[1]) * costs.SlotStep), EUR: r.EUR, Netted: r.Netted, Conditional: r.Conditional}
		forecast := false
		covered := gapDay != day
		for _, q := range first[i : i+k90] {
			covered = covered && q.Known
			forecast = forecast || q.Forecast
		}
		all = append(all, cand{forecast: forecast, w: w, decided: r.Known && covered})
	}

	out := Outlook{DecidedUntil: decidedUntil, Days: make([]DayAdvice, 0, len(days))}
	for _, d := range days {
		da := DayAdvice{Day: d.In(loc).Format("2006-01-02")}
		feasible, undecided := 0, 0
		var decided []Window
		for _, c := range all {
			if c.w.Start.In(loc).Format("2006-01-02") != da.Day {
				continue
			}
			feasible++
			if !c.decided {
				undecided++
				continue
			}
			da.Forecast = da.Forecast || c.forecast
			decided = append(decided, c.w)
		}
		if len(decided) > 0 {
			ref, kind := j.reference(d, decided, loc)
			da.Reference, da.ReferenceKind = &ref, kind
			for _, w := range decided {
				if j.MaxDelay != nil && w.Start.Sub(ref.Start) > *j.MaxDelay {
					continue
				}
				if da.Best == nil || w.EUR < da.Best.EUR {
					b := w
					da.Best = &b
				}
			}
		}
		switch {
		case da.Best != nil:
			da.Reason = ReasonOK
			da.Provisional = undecided > 0 || da.Forecast
			j.decide(&da, prices, scen)
		case feasible == 0:
			da.Reason = ReasonNoFeasible
		default:
			da.Reason = ReasonNotDecided
		}
		da.Usual = j.usualOn(d, start, k90, da.ReferenceKind, loc)
		if da.Usual.State == UsualNotUsed {
			// no advice to run an appliance on a day it is normally not used
			da.ShiftAdvised, da.ProvisionalShift = false, false
			da.RunAnyway = da.Best != nil && !da.Provisional && !da.Conditional
		}
		out.Days = append(out.Days, da)
	}
	return out
}

// reference is the usual start of the day when the pattern has one that
// fits and is decided, else the earliest decided run.
func (j Job) reference(day time.Time, decided []Window, loc *time.Location) (Window, string) {
	if m := j.UsualStarts[weekday(day.In(loc))]; m != noUsual {
		at := usualAt(day, m, loc)
		for _, w := range decided {
			if w.Start.Equal(at) {
				return w, RefUsual
			}
		}
	}
	return decided[0], RefEarliest
}

// usualAt is the usual start m (minute of the day) on the local day of
// day. A clock time in the spring-forward gap does not exist that day: it
// becomes the same distance past the gap (02:30 is 03:30), as time.Date
// does; the reference and the usual state of the day use this one moment.
func usualAt(day time.Time, m int, loc *time.Location) time.Time {
	l := day.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), m/60, m%60, 0, 0, loc)
}

// usualOn is the usual start on day: from is the first start the advice
// considers, k the quarter hours a run must fit in (p90), kind how the
// day's reference was chosen.
func (j Job) usualOn(day, from time.Time, k int, kind string, loc *time.Location) *DayUsual {
	wd := weekday(day.In(loc))
	m := j.UsualStarts[wd]
	if m == noUsual {
		switch {
		case j.NotUsed[wd]:
			return &DayUsual{State: UsualNotUsed}
		case j.UsualStarts != [7]int{noUsual, noUsual, noUsual, noUsual, noUsual, noUsual, noUsual}:
			return &DayUsual{State: UsualNone}
		}
		return &DayUsual{State: UsualUnknown}
	}
	at := usualAt(day, m, loc)
	u := &DayUsual{Start: &at}
	if j.Quarters[1] > 0 {
		end := at.Add(time.Duration(j.Quarters[1]) * costs.SlotStep)
		u.End = &end
	}
	switch {
	case at.Before(from):
		u.State = UsualPassed
	case u.End == nil:
		u.State = UsualUnpriced // no duration: no run to price
	case kind == RefUsual:
		u.State = UsualPriced
	case !j.fits(at, k, loc):
		u.State = UsualOutside
	default:
		u.State = UsualUnpriced
	}
	return u
}

// decide prices the reference and the best run in every scenario: the
// saving is central, with the range over the scenarios, and a shift is
// advised only when the smallest saving reaches the threshold.
func (j Job) decide(da *DayAdvice, prices costs.PriceSet, scen []scenario) {
	saving := func(sc scenario) (float64, bool, bool) {
		ref, ok1 := prices.Run(da.Reference.Start, sc.kwh)
		best, ok2 := prices.Run(da.Best.Start, sc.kwh)
		if !ok1 || !ok2 || !ref.Known || !best.Known {
			return 0, false, false
		}
		return ref.EUR - best.EUR, ref.Conditional || best.Conditional, true
	}
	da.Scenarios = len(scen)
	da.SavingEUR = da.Reference.EUR - da.Best.EUR
	da.Conditional = da.Best.Conditional || da.Reference.Conditional
	lo, hi := da.SavingEUR, da.SavingEUR
	complete := true
	for _, sc := range scen {
		s, cond, ok := saving(sc)
		if !ok {
			complete = false
			continue
		}
		lo, hi = math.Min(lo, s), math.Max(hi, s)
		da.Conditional = da.Conditional || cond
	}
	da.SavingRange = &Range{Min: lo, Max: hi}
	same := da.Best.Start.Equal(da.Reference.Start)
	robust := complete && !same && !da.Conditional && lo >= j.MinSaving
	da.ShiftAdvised = robust && !da.Provisional
	da.ProvisionalShift = robust && da.Provisional
	da.Why = whyOf(same, robust, complete, da.SavingEUR, j.MinSaving)
	if same || robust || da.SavingEUR < j.MinSaving || !complete {
		return
	}
	// the central saving is enough, a scenario's is not: say which
	// uncertainty decides
	worst, which := math.Inf(1), ""
	for _, dim := range []string{DecisiveEnergy, DecisiveDuration, DecisiveShape} {
		for _, low := range []bool{true, false} {
			if s, _, ok := saving(j.variant(dim, low)); ok && s < worst {
				worst, which = s, dim
			}
		}
	}
	if which != "" && worst < da.SavingEUR {
		da.Decisive = &which
	}
}

// whyOf is the verdict of a day: same (best is the reference), robust (a
// shift holds in every scenario), complete (every scenario was priced), the
// central saving and the threshold.
func whyOf(same, robust, complete bool, saving, minSaving float64) string {
	switch {
	case same || saving < NoDifferenceEUR:
		return WhyCheapest
	case robust:
		return WhyShift
	case !complete:
		return WhyIncomplete
	case saving < minSaving:
		return WhyBelowThreshold
	}
	return WhyUncertain
}

// ceilQuarter is the first quarter hour at or after t.
func ceilQuarter(t time.Time) time.Time {
	c := t.Truncate(costs.SlotStep)
	if c.Before(t) {
		c = c.Add(costs.SlotStep)
	}
	return c
}

// weekday is 0 for Monday .. 6 for Sunday.
func weekday(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

// fits reports whether a run of k quarter hours from start lies inside one
// of the windows (none: any time), outside the quiet hours, and ends by the
// deadline of its day.
func (j Job) fits(start time.Time, k int, loc *time.Location) bool {
	for i := 0; i < k; i++ {
		at := start.Add(time.Duration(i) * costs.SlotStep).In(loc)
		if j.QuietFrom != "" && inClock(at, j.QuietFrom, j.QuietUntil) {
			return false
		}
	}
	if len(j.Windows) > 0 {
		ok := false
		for _, w := range j.Windows {
			in := true
			for i := 0; i < k; i++ {
				if !inClock(start.Add(time.Duration(i)*costs.SlotStep).In(loc), w.From, w.Until) {
					in = false
					break
				}
			}
			if in {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	end := start.Add(time.Duration(k) * costs.SlotStep)
	return j.Deadline == "" || !end.After(dayDeadline(start, j.Deadline, loc))
}

// dayDeadline is the moment the clock time d ("Klaar om") falls on in the
// local day of start: a run starting that day must end by it. 00:00 means the
// end of that day.
func dayDeadline(start time.Time, d string, loc *time.Location) time.Time {
	c, _ := appliance.ParseClock(d)
	s := start.In(loc)
	dl := time.Date(s.Year(), s.Month(), s.Day(), c/60, c%60, 0, 0, loc)
	if !dl.After(time.Date(s.Year(), s.Month(), s.Day(), 0, 0, 0, 0, loc)) {
		dl = dl.AddDate(0, 0, 1)
	}
	return dl
}
