package thermal

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The comfort proposal from the setpoint history (§5.4 "Overnemen"): what
// the zone's devices usually did per quarter hour of the day over the
// last SuggestWindow, separately for weekdays and the weekend. It is a
// proposal only: nothing is saved until the user saves the comfort.
const (
	SuggestWindow = 28 * 24 * time.Hour
	// suggestMinDays: a group needs this many days with data at a slot.
	suggestMinDays = 3
	// suggestShare: the most common value of a slot must hold on more than
	// this share of the days, else the slot follows the one before it.
	suggestShare = 0.5
	// suggestMinSlots: shorter runs are merged into the one before.
	suggestMinSlots = 2
	// suggestRound rounds setpoints (°C).
	suggestRound = 0.5
	slotsPerDay  = 96
)

// SuggestedPeriod is one point of the proposal with its evidence: Off
// (the device is usually off from then; its target is the night minimum,
// or the lowest target without one), Seen (days with data) and Share (of
// those, the days it was so).
type SuggestedPeriod struct {
	ComfortPeriod
	Off   bool    `json:"off"`
	Seen  int     `json:"seen"`
	Share float64 `json:"share"`
}

// ComfortSuggestion is the proposal: Schedule can be saved as the zone's
// comfort schedule as it is; Details explain each point; Summary is the
// sentence the UI shows; Reason why there is none.
type ComfortSuggestion struct {
	ZoneID   string            `json:"zone_id"`
	From     time.Time         `json:"from"`
	To       time.Time         `json:"to"`
	Source   string            `json:"source"`
	Schedule []ComfortPeriod   `json:"schedule"`
	Details  []SuggestedPeriod `json:"details"`
	Summary  string            `json:"summary"`
	Reason   string            `json:"reason"`
}

// slotOff marks a slot in which the source was off.
const slotOff = -1000.0

// SuggestComfort proposes a comfort schedule for a zone from its sources'
// setpoint history (read-only).
func (s *Service) SuggestComfort(ctx context.Context, id string) (ComfortSuggestion, error) {
	st, err := s.Store.ThermalZone(ctx, id)
	if err != nil {
		return ComfortSuggestion{}, storeErr(err)
	}
	z, err := zoneOf(st.Row)
	if err != nil {
		return ComfortSuggestion{}, err
	}
	now := s.now()
	loc := s.loc()
	today := time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(), 0, 0, 0, 0, loc)
	from := today.AddDate(0, 0, -int(SuggestWindow/(24*time.Hour)))
	out := ComfortSuggestion{ZoneID: id, From: from.UTC(), To: today.UTC(), Schedule: []ComfortPeriod{}, Details: []SuggestedPeriod{}}
	devices := s.devices()
	rd := reader{st: s.Store, devices: devices}
	offTarget := MinTargetC
	if z.Config.Comfort.NightMinC != nil {
		offTarget = *z.Config.Comfort.NightMinC
	}
	for _, src := range z.Config.Sources {
		d, ok := devices[src.DeviceID]
		if !ok || d.SetpointMetric == "" {
			continue
		}
		h, err := rd.readSource(ctx, src, from, today)
		if err != nil {
			return out, err
		}
		if len(h.Setpoints) == 0 {
			continue
		}
		days := slotValues(h, from, today, loc)
		groups := [][]int{{1, 2, 3, 4, 5}, {6, 7}}
		var plans [][]SuggestedPeriod
		for _, g := range groups {
			plans = append(plans, groupPlan(days, g, offTarget))
		}
		var details []SuggestedPeriod
		if samePlan(plans[0], plans[1]) {
			for _, p := range plans[0] {
				p.Days = []int{1, 2, 3, 4, 5, 6, 7}
				details = append(details, p)
			}
		} else {
			details = append(plans[0], plans[1]...)
		}
		if len(details) == 0 || len(details) > MaxSchedule {
			continue
		}
		out.Source, out.Details = src.Key(), details
		for _, p := range details {
			out.Schedule = append(out.Schedule, p.ComfortPeriod)
		}
		out.Summary = summaryOf(d.Name, details)
		return out, nil
	}
	out.Reason = "Nog te weinig historie van de stand van de apparaten om een schema voor te stellen."
	return out, nil
}

// daySlots are the slot values of one day (NaN-free: ok marks data).
type daySlots struct {
	weekday int
	v       [slotsPerDay]float64
	ok      [slotsPerDay]bool
}

// slotValues reads per day and quarter hour what the source did: its
// setpoint while on (the central heating: its target whenever known),
// slotOff while off, nothing in a gap.
func slotValues(h SourceHistory, from, to time.Time, loc *time.Location) []daySlots {
	var out []daySlots
	for day := from; day.Before(to); day = day.AddDate(0, 0, 1) {
		ds := daySlots{weekday: int(day.Weekday())}
		if ds.weekday == 0 {
			ds.weekday = 7
		}
		for j := 0; j < slotsPerDay; j++ {
			t := time.Date(day.Year(), day.Month(), day.Day(), 0, j*15, 450, 0, loc)
			sp := setpointAt(h.Setpoints, t)
			if h.Source.Kind == SourceCV {
				if sp != nil {
					ds.v[j], ds.ok[j] = roundTo(*sp, suggestRound), true
				}
				continue
			}
			span, ok := spanAt(h.On, t)
			switch {
			case !ok:
			case !span.On || span.Mode == ModeCool:
				ds.v[j], ds.ok[j] = slotOff, true
			case sp != nil:
				ds.v[j], ds.ok[j] = roundTo(*sp, suggestRound), true
			}
		}
		out = append(out, ds)
	}
	return out
}

func roundTo(v, step float64) float64 {
	return float64(int64(v/step+0.5*sign(v))) * step
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

// groupPlan is the proposal for the days of one group: the most common
// value per slot, runs of equal values (a slot without a clear value
// follows the one before; short runs merge into the one before) and a
// point where the value changes (also across midnight).
func groupPlan(days []daySlots, group []int, offTarget float64) []SuggestedPeriod {
	vals := make([]float64, slotsPerDay)
	known := make([]bool, slotsPerDay)
	seen := make([]int, slotsPerDay)
	share := make([]float64, slotsPerDay)
	for j := 0; j < slotsPerDay; j++ {
		count := map[float64]int{}
		n := 0
		for _, d := range days {
			if slices.Contains(group, d.weekday) && d.ok[j] {
				count[d.v[j]]++
				n++
			}
		}
		best, bn := 0.0, 0
		for v, c := range count {
			if c > bn || (c == bn && v > best) {
				best, bn = v, c
			}
		}
		seen[j] = n
		if n >= suggestMinDays && float64(bn) > suggestShare*float64(n) {
			vals[j], known[j], share[j] = best, true, float64(bn)/float64(n)
		}
	}
	first := -1
	for j := range known {
		if known[j] {
			first = j
			break
		}
	}
	if first < 0 {
		return nil
	}
	// fill the unclear slots with the value before them (cyclic)
	for k := 1; k < slotsPerDay; k++ {
		j := (first + k) % slotsPerDay
		if !known[j] {
			vals[j] = vals[(j+slotsPerDay-1)%slotsPerDay]
		}
	}
	// runs, cyclic from first
	type run struct{ start, n int }
	var runs []run
	for k := 0; k < slotsPerDay; k++ {
		j := (first + k) % slotsPerDay
		if len(runs) > 0 && vals[j] == vals[runs[len(runs)-1].start] {
			runs[len(runs)-1].n++
			continue
		}
		runs = append(runs, run{j, 1})
	}
	// merge short runs into the one before, then equal neighbours
	for changed := true; changed && len(runs) > 1; {
		changed = false
		for i := 0; i < len(runs); i++ {
			if runs[i].n < suggestMinSlots {
				p := (i + len(runs) - 1) % len(runs)
				runs[p].n += runs[i].n
				runs = slices.Delete(runs, i, i+1)
				changed = true
				break
			}
		}
		for i := 0; i < len(runs) && len(runs) > 1; i++ {
			nx := (i + 1) % len(runs)
			if vals[runs[i].start] == vals[runs[nx].start] {
				runs[i].n += runs[nx].n
				runs = slices.Delete(runs, nx, nx+1)
				changed = true
				break
			}
		}
	}
	if len(runs) == 1 && vals[runs[0].start] == slotOff {
		return nil
	}
	var out []SuggestedPeriod
	for _, r := range runs {
		v := vals[r.start]
		p := SuggestedPeriod{ComfortPeriod: ComfortPeriod{Days: slices.Clone(group), At: clockOf(r.start), TargetC: v},
			Seen: seen[r.start], Share: round(share[r.start], 2)}
		if len(runs) == 1 {
			p.At = "00:00"
		}
		if v == slotOff {
			p.Off, p.TargetC = true, offTarget
		}
		if p.TargetC < MinTargetC || p.TargetC > MaxTargetC {
			continue
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b SuggestedPeriod) int { return strings.Compare(a.At, b.At) })
	return out
}

func clockOf(slot int) string { return fmt.Sprintf("%02d:%02d", slot/4, slot%4*15) }

// samePlan reports whether two proposals have the same points.
func samePlan(a, b []SuggestedPeriod) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].At != b[i].At || a[i].TargetC != b[i].TargetC || a[i].Off != b[i].Off {
			return false
		}
	}
	return true
}

// summaryOf is the sentence of the proposal: the first time the device
// usually goes on (on weekdays when they differ).
func summaryOf(name string, ps []SuggestedPeriod) string {
	for _, p := range ps {
		if !p.Off {
			return fmt.Sprintf("%s staat meestal op %s °C vanaf %s.", name, strings.Replace(strconv.FormatFloat(p.TargetC, 'f', -1, 64), ".", ",", 1), p.At)
		}
	}
	return ""
}
