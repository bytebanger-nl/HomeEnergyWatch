package appliance

import (
	"math"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Activity detection rules (SA R5).
const (
	// ActivityGapFactor: a pause between two samples of an activity source
	// longer than this many times its sample spacing is a gap. What the
	// appliance did in a gap is unknown (no coverage), and a period of
	// activity ends at it.
	ActivityGapFactor = 3
	// ActivityFallbackSpacing is the sample spacing assumed while there are
	// too few samples to tell it from the series itself.
	ActivityFallbackSpacing = 5 * time.Minute
	// ActivityOnThreshold: a value of the on metric (0 or 1) above this is on.
	ActivityOnThreshold = 0.5
	// ActivityLeadIn is how far before a detection's window its samples are
	// read, so a period starting early in the window has the off sample (or
	// the gap) before it and its start is known. It is longer than the gap
	// of any poll interval of a plugin.
	ActivityLeadIn = 2 * time.Hour
	// MinActivitySamples: a period of activity needs this many samples on
	// in a row; a single sample on between samples off is noise (a poll
	// that caught a switch, or a test press) and counts as off, also for
	// the active time. Real runs last much longer than two poll intervals.
	MinActivitySamples = 2
	// modeHalf splits the mode metric (plugin.ModeMetric: 1 heats, -1 cools,
	// 0 otherwise) into its three values.
	modeHalf = 0.5
)

// ActivitySample is one stored value of an activity source's metric.
type ActivitySample struct {
	T time.Time
	V float64
}

// ActivityInput is what an activity detection runs on: the samples of the
// on metric and of the mode metric of the activity source, oldest first,
// from at most ActivityLeadIn before From (a local midnight) to To.
type ActivityInput struct {
	On, Mode []ActivitySample
	From, To time.Time
	// Keep: periods that end at or before Keep are not returned (they were
	// detected before and stay as they are).
	Keep time.Time
	// HistoryFrom is the oldest stored sample of the on metric (zero:
	// none). Older samples were pruned (or never there), so a period that
	// starts at it may have started before: its start is unknown.
	HistoryFrom time.Time
	// Quarters are the quarter hours of the appliance's own meter in
	// [From, To); Metered: it has one there (nil quarters then mean that
	// nothing was measured). Without a meter nothing is known of the
	// energy: activity never gives energy.
	Quarters []store.Quarter
	Metered  bool
	// DeviceID is the activity source, stored on the moments.
	DeviceID string
	Loc      *time.Location
}

// span is the time one sample of the on metric stands for: until the next
// sample, or one spacing when a gap follows.
type span struct {
	a, b time.Time
	on   bool
}

// DetectActivity finds the periods an appliance was on in the on/off
// history of its activity source (SA R5). A sample stands for the time up to
// the next one; after the last one before a gap (more than
// ActivityGapFactor × the median spacing) it stands for one spacing, and the
// gap itself is unknown. A period is a run of on samples without a gap; it
// is returned as an EventActivity moment with the majority of the mode
// samples taken while it was on, and the energy its own meter measured in
// it (nil without one, or when a quarter hour of it is missing). A period
// still on at To is not final (SafeTo is its start); one whose start is not
// in the samples (it runs from the first sample read, or from the oldest
// stored one) is not returned, and the stored moment of it stays. The
// coverage is per local day from the day of ReplaceFrom: the minutes the
// samples stood for (Measured), the minutes on (Active), and the complete
// quarter hours of its own meter (Metered, KWh).
func DetectActivity(in ActivityInput) DetectResult {
	spacing := sampleSpacing(in.On)
	gap := ActivityGapFactor * spacing
	spans := make([]span, 0, len(in.On))
	for i, s := range in.On {
		if !s.T.Before(in.To) {
			break
		}
		end := s.T.Add(spacing)
		switch {
		case i+1 < len(in.On) && in.On[i+1].T.Sub(s.T) <= gap:
			end = in.On[i+1].T
		case i+1 == len(in.On) && in.To.Sub(s.T) <= gap:
			end = in.To // the next sample is not due yet
		}
		if end.After(in.To) {
			end = in.To
		}
		spans = append(spans, span{a: s.T, b: end, on: s.V > ActivityOnThreshold})
	}
	dropBlips(spans, in.To)
	modes := make(map[int64]string, len(in.Mode))
	for _, m := range in.Mode {
		modes[m.T.UnixMilli()] = modeOf(m.V)
	}
	byStart := make(map[int64]store.Quarter, len(in.Quarters))
	for _, q := range in.Quarters {
		byStart[q.Start.Unix()] = q
	}

	res := DetectResult{SafeTo: in.To, ReplaceFrom: in.Keep}
	floor := in.From // no moment is replaced before it: its start is unknown
	var found []Event
	for i := 0; i < len(spans); {
		if !spans[i].on {
			i++
			continue
		}
		j := i + 1
		for j < len(spans) && spans[j].on && spans[j].a.Equal(spans[j-1].b) {
			j++
		}
		start, end := spans[i].a, spans[j-1].b
		open := i == 0 || start.Before(in.From) || (!in.HistoryFrom.IsZero() && !start.After(in.HistoryFrom))
		switch {
		case j == len(spans) && end.Equal(in.To):
			// still on: not final yet
			res.SafeTo = start
		case open:
			floor = maxTime(floor, end)
		default:
			for _, p := range pieces(start, end) {
				if !p.To.After(in.Keep) {
					continue
				}
				found = append(found, activityEvent(p, spans[i:j], modes, byStart, in))
			}
		}
		i = j
	}
	if !in.HistoryFrom.IsZero() {
		floor = maxTime(floor, in.HistoryFrom)
	}
	for _, ev := range found {
		if ev.Start.Before(res.ReplaceFrom) {
			res.ReplaceFrom = ev.Start
		}
	}
	res.ReplaceFrom = maxTime(res.ReplaceFrom, floor)
	if res.SafeTo.Before(res.ReplaceFrom) {
		res.ReplaceFrom = res.SafeTo
	}
	for _, ev := range found {
		if !ev.Start.Before(res.ReplaceFrom) && !ev.End.After(res.SafeTo) {
			res.Cycles = append(res.Cycles, ev)
		}
	}
	res.Coverage = activityCoverage(spans, byStart, in.Metered, res.ReplaceFrom, res.SafeTo, in.Loc)
	return res
}

// sampleSpacing is the median spacing of the samples (the poll interval
// of the source); ActivityFallbackSpacing with fewer than two.
func sampleSpacing(ss []ActivitySample) time.Duration {
	var d []time.Duration
	for i := 1; i < len(ss); i++ {
		if diff := ss[i].T.Sub(ss[i-1].T); diff > 0 {
			d = append(d, diff)
		}
	}
	if len(d) == 0 {
		return ActivityFallbackSpacing
	}
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[len(d)/2]
}

// pieces cuts a period into parts of at most MaxCycle from its start: a
// moment lasts at most a day.
func pieces(start, end time.Time) []Period {
	var out []Period
	for s := start; s.Before(end); s = s.Add(MaxCycle) {
		out = append(out, Period{From: s, To: minTime(s.Add(MaxCycle), end)})
	}
	return out
}

// modeOf reads a value of the mode metric.
func modeOf(v float64) string {
	switch {
	case v > modeHalf:
		return ModeHeat
	case v < -modeHalf:
		return ModeCool
	}
	return ModeOther
}

// activityEvent makes the moment of one period (or a part of it): its
// times to the second, the majority of the modes sampled while on (heat
// before cool before other on a tie; "" without any) and the energy of its
// own meter in it.
func activityEvent(p Period, run []span, modes map[int64]string, byStart map[int64]store.Quarter, in ActivityInput) Event {
	start, end := p.From.Truncate(time.Second), p.To.Truncate(time.Second)
	if !end.After(start) {
		end = start.Add(time.Second)
	}
	ev := Event{Origin: EventActivity, Start: start, End: end, DeviceID: in.DeviceID, UserState: StateNone}
	count := map[string]int{}
	for _, s := range run {
		if s.a.Before(p.From) || !s.a.Before(p.To) {
			continue
		}
		if m, ok := modes[s.a.UnixMilli()]; ok {
			count[m]++
		}
	}
	best := 0
	for _, m := range []string{ModeHeat, ModeCool, ModeOther} {
		if count[m] > best {
			ev.Mode, best = m, count[m]
		}
	}
	if in.Metered {
		ev.KWh, ev.Quality = meterEnergy(byStart, start, end)
	}
	return ev
}

// meterEnergy is the energy the own meter measured in [a, b): each quarter
// hour's share of the overlap. nil when a quarter hour of it is missing or
// incomplete; quality is the source of the quarter hours.
func meterEnergy(byStart map[int64]store.Quarter, a, b time.Time) (*float64, string) {
	sum, quality := 0.0, store.SourceMeasured
	for t := a.Truncate(QuarterStep); t.Before(b); t = t.Add(QuarterStep) {
		q, ok := byStart[t.Unix()]
		if !ok || q.Quality != history.QualityComplete || q.ImportKWh == nil {
			return nil, ""
		}
		lo, hi := maxTime(t, a), minTime(t.Add(QuarterStep), b)
		sum += math.Max(0, *q.ImportKWh) * float64(hi.Sub(lo)) / float64(QuarterStep)
		if q.Source == store.SourceImport {
			quality = store.SourceImport
		}
	}
	v := round(sum, kwhDigits)
	return &v, quality
}

// activityCoverage counts per local day from the day of from to to what the
// samples stood for: the observed and the active minutes per local clock
// hour, and the complete quarter hours of the own meter with their energy.
func activityCoverage(spans []span, byStart map[int64]store.Quarter, metered bool, from, to time.Time, loc *time.Location) []Coverage {
	type acc struct{ seen, on [24]time.Duration }
	byDay := map[string]*acc{}
	out := []Coverage{}
	first := localMidnight(from, loc)
	for d := first; d.Before(to); d = d.AddDate(0, 0, 1) {
		key := d.Format(time.DateOnly)
		byDay[key] = &acc{}
		out = append(out, Coverage{Day: key, Metered: new([24]int)})
	}
	add := func(a, b time.Time, on bool) {
		for t := maxTime(a, first); t.Before(b) && t.Before(to); {
			next := minTime(minTime(t.Truncate(time.Hour).Add(time.Hour), b), to)
			if c, ok := byDay[dayOf(t, loc)]; ok {
				h := t.In(loc).Hour()
				c.seen[h] += next.Sub(t)
				if on {
					c.on[h] += next.Sub(t)
				}
			}
			t = next
		}
	}
	for _, s := range spans {
		add(s.a, s.b, s.on)
	}
	index := make(map[string]int, len(out))
	for i, c := range out {
		index[c.Day] = i
		a := byDay[c.Day]
		for h := range a.seen {
			out[i].Measured[h] = int(math.Round(a.seen[h].Minutes()))
			out[i].Active[h] = int(math.Round(a.on[h].Minutes()))
		}
	}
	if metered {
		for _, q := range byStart {
			if q.Quality != history.QualityComplete || q.ImportKWh == nil || q.Start.Before(first) || q.Start.Add(QuarterStep).After(to) {
				continue
			}
			i, ok := index[dayOf(q.Start, loc)]
			if !ok {
				continue
			}
			out[i].Metered[q.Start.In(loc).Hour()] += int(QuarterStep / time.Minute)
			out[i].KWh += math.Max(0, *q.ImportKWh)
		}
		for i := range out {
			out[i].KWh = round(out[i].KWh, kwhDigits)
		}
	}
	return out
}

// dropBlips turns runs of fewer than MinActivitySamples samples on into off,
// except a run that is still on at to (it may grow).
func dropBlips(spans []span, to time.Time) {
	for i := 0; i < len(spans); {
		if !spans[i].on {
			i++
			continue
		}
		j := i + 1
		for j < len(spans) && spans[j].on && spans[j].a.Equal(spans[j-1].b) {
			j++
		}
		if j-i < MinActivitySamples && !(j == len(spans) && spans[j-1].b.Equal(to)) {
			for k := i; k < j; k++ {
				spans[k].on = false
			}
		}
		i = j
	}
}
