package appliance

import (
	"math"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// ActivityInput is what an activity detection runs on: the samples of the
// on metric and of the mode metric of the activity source, oldest first,
// from at most plugin.OnLeadIn before From (a local midnight) to To.
type ActivityInput struct {
	On, Mode []plugin.Sample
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

// DetectActivity finds the periods an appliance was on in the on/off
// history of its activity source (SA R5), with the shared plugin.OnPeriods:
// a sample stands for the time up to the next one; after the last one
// before a gap (more than plugin.OnGapFactor × the median spacing) it stands
// for one spacing, and the gap itself is unknown. A period is a run of on
// samples without a gap; it is returned as an EventActivity moment with the
// majority of the mode samples taken while it was on, and the energy its
// own meter measured in it (nil without one, or when a quarter hour of it
// is missing). A period still on at To is not final (SafeTo is its start);
// one whose start is not in the samples (it runs from the first sample
// read, or from the oldest stored one) is not returned, and the stored
// moment of it stays. The coverage is per local day from the day of
// ReplaceFrom: the minutes the samples stood for (Measured), the minutes on
// (Active), and the complete quarter hours of its own meter (Metered, KWh).
func DetectActivity(in ActivityInput) DetectResult {
	h := plugin.OnPeriods(in.On, in.Mode, in.To)
	byStart := make(map[int64]store.Quarter, len(in.Quarters))
	for _, q := range in.Quarters {
		byStart[q.Start.Unix()] = q
	}

	res := DetectResult{SafeTo: in.To, ReplaceFrom: in.Keep}
	floor := in.From // no moment is replaced before it: its start is unknown
	var found []Event
	for _, op := range h.Periods {
		open := op.Leading || op.From.Before(in.From) || (!in.HistoryFrom.IsZero() && !op.From.After(in.HistoryFrom))
		switch {
		case op.Running:
			// still on: not final yet
			res.SafeTo = op.From
		case open:
			floor = maxTime(floor, op.To)
		default:
			for _, p := range pieces(op.From, op.To) {
				if !p.To.After(in.Keep) {
					continue
				}
				found = append(found, activityEvent(p, h.Spans[op.First:op.End], byStart, in))
			}
		}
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
	res.Coverage = activityCoverage(h.Spans, byStart, in.Metered, res.ReplaceFrom, res.SafeTo, in.Loc)
	return res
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

// activityEvent makes the moment of one period (or a part of it): its
// times to the second, the majority of the modes sampled while on
// (plugin.MajorityMode) and the energy of its own meter in it.
func activityEvent(p Period, run []plugin.Span, byStart map[int64]store.Quarter, in ActivityInput) Event {
	start, end := p.From.Truncate(time.Second), p.To.Truncate(time.Second)
	if !end.After(start) {
		end = start.Add(time.Second)
	}
	ev := Event{Origin: EventActivity, Start: start, End: end, DeviceID: in.DeviceID, UserState: StateNone,
		Mode: plugin.MajorityMode(run, p.From, p.To)}
	if in.Metered {
		ev.KWh, ev.Quality = meterEnergy(byStart, start, end)
	}
	return ev
}

// MeterEnergy is the energy that the quarter hours qs of one meter measured
// in [a, b): each quarter hour's share of the overlap. nil when a quarter
// hour of it is missing or incomplete; quality is the source of the
// quarter hours. The thermal profile prices its heating episodes with it,
// so an episode and an activity moment get the same energy.
func MeterEnergy(qs []store.Quarter, a, b time.Time) (*float64, string) {
	byStart := make(map[int64]store.Quarter, len(qs))
	for _, q := range qs {
		byStart[q.Start.Unix()] = q
	}
	return meterEnergy(byStart, a, b)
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
func activityCoverage(spans []plugin.Span, byStart map[int64]store.Quarter, metered bool, from, to time.Time, loc *time.Location) []Coverage {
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
		add(s.From, s.To, s.On)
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
