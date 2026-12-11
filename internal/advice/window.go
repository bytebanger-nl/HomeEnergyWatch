package advice

import (
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
)

// Window is one run of a profile: when it starts and ends, and what the whole
// run costs as a scenario (costs.PriceSet.Run: the energy in its quarter hours,
// priced with the net-metering position that run creates).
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

// DayAdvice is the advice for one local day. Reference is the earliest decided
// run that fits. Best is the cheapest decided run that starts on the day.
// Provisional: a fitting run of that day is not decided yet and could still be
// cheaper. Conditional: the costs rest on export that is not known yet. Only
// a best run that is neither is advised as a shift.
type DayAdvice struct {
	Day         string  `json:"day"`
	Reason      string  `json:"reason"`
	Best        *Window `json:"best"`
	Reference   *Window `json:"reference"`
	Provisional bool    `json:"provisional"`
	Conditional bool    `json:"conditional"`
	// SavingEUR is Reference minus Best, both scenario costs (zero without both).
	SavingEUR    float64 `json:"saving_eur"`
	ShiftAdvised bool    `json:"shift_advised"`
}

// Outlook is the advice for one profile: DecidedUntil is the first quarter hour
// without a known price (every run that ends by then is decided).
type Outlook struct {
	DecidedUntil time.Time
	Days         []DayAdvice
}

// Plan decides the runs of p for each day in days, from now. A run fits when
// it lies inside the availability and outside the quiet hours, and ends by the
// profile's deadline on the day it starts. Every candidate is priced as a whole
// scenario by prices.Run; fitting and decided are separate: a fitting run that
// ends after the first unknown price is neither best nor reference.
func Plan(p Profile, prices costs.PriceSet, days []time.Time, now time.Time, loc *time.Location) Outlook {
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

	k := p.DurationMin / int(ClockStep/time.Minute) // quarter hours per run
	perSlot := p.Energy() / float64(k)
	kwh := make([]float64, k)
	for i := range kwh {
		kwh[i] = perSlot
	}
	type cand struct {
		w       Window
		decided bool
	}
	var all []cand
	for i := 0; i+k <= len(first); i++ {
		s := first[i].Start
		if !fitsClock(p, s, k, loc) {
			continue
		}
		r, ok := prices.Run(s, kwh)
		if !ok {
			continue
		}
		w := Window{Start: s, End: s.Add(time.Duration(k) * costs.SlotStep), EUR: r.EUR, Netted: r.Netted, Conditional: r.Conditional}
		all = append(all, cand{w: w, decided: r.Known && !w.End.After(decidedUntil)})
	}

	out := Outlook{DecidedUntil: decidedUntil, Days: make([]DayAdvice, 0, len(days))}
	for _, d := range days {
		da := DayAdvice{Day: d.In(loc).Format("2006-01-02")}
		feasible, undecided := 0, 0
		for _, c := range all {
			if c.w.Start.In(loc).Format("2006-01-02") != da.Day {
				continue
			}
			feasible++
			if !c.decided {
				undecided++
				continue
			}
			if da.Reference == nil {
				r := c.w
				da.Reference = &r
			}
			if da.Best == nil || c.w.EUR < da.Best.EUR {
				b := c.w
				da.Best = &b
			}
		}
		switch {
		case da.Best != nil:
			da.Reason = ReasonOK
			da.Provisional = undecided > 0
			da.Conditional = da.Best.Conditional || da.Reference.Conditional
			da.SavingEUR = da.Reference.EUR - da.Best.EUR
			da.ShiftAdvised = !da.Provisional && !da.Conditional && da.SavingEUR >= p.minSaving()
		case feasible == 0:
			da.Reason = ReasonNoFeasible
		default:
			da.Reason = ReasonNotDecided
		}
		out.Days = append(out.Days, da)
	}
	return out
}

// ceilQuarter is the first quarter hour at or after t.
func ceilQuarter(t time.Time) time.Time {
	c := t.Truncate(costs.SlotStep)
	if c.Before(t) {
		c = c.Add(costs.SlotStep)
	}
	return c
}

// fitsClock reports whether a run of k quarter hours from start lies inside the
// availability, outside the quiet hours, and ends by the deadline of its day.
func fitsClock(p Profile, start time.Time, k int, loc *time.Location) bool {
	for j := 0; j < k; j++ {
		at := start.Add(time.Duration(j) * costs.SlotStep).In(loc)
		if !inClock(at, p.From, p.Until) || (p.QuietFrom != "" && inClock(at, p.QuietFrom, p.QuietUntil)) {
			return false
		}
	}
	end := start.Add(time.Duration(k) * costs.SlotStep)
	return p.Deadline == "" || !end.After(dayDeadline(start, p.Deadline, loc))
}

// dayDeadline is the moment the clock time d ("Klaar om") falls on in the
// local day of start: a run starting that day must end by it. 00:00 means the
// end of that day.
func dayDeadline(start time.Time, d string, loc *time.Location) time.Time {
	c, _ := parseClock(d)
	s := start.In(loc)
	dl := time.Date(s.Year(), s.Month(), s.Day(), int(c)/60, int(c)%60, 0, 0, loc)
	if !dl.After(time.Date(s.Year(), s.Month(), s.Day(), 0, 0, 0, 0, loc)) {
		dl = dl.AddDate(0, 0, 1)
	}
	return dl
}
