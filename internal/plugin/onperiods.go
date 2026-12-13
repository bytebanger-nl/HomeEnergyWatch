package plugin

import (
	"sort"
	"time"
)

// On-period detection: when a plugin device was on, from the stored history
// of its on metric (a RoleOn value, 0 or 1) and of ModeMetric. OnPeriods is
// the one implementation; the appliance profiles (activity moments) and the
// thermal profile (heating and cooling episodes) both read on-periods
// through it, so a device is on for the same time everywhere.
const (
	// OnGapFactor: a pause between two samples longer than this many times
	// their spacing (the median spacing, OnHistory.Spacing) is a gap. What
	// the device did in a gap is unknown (not off), and an on-period ends
	// at it.
	OnGapFactor = 3
	// OnFallbackSpacing is the sample spacing assumed while there are too
	// few samples (fewer than two) to tell it from the series itself.
	OnFallbackSpacing = 5 * time.Minute
	// OnThreshold: a value of the on metric above this is on.
	OnThreshold = 0.5
	// OnLeadIn is how far before the start of the window a caller is
	// interested in it should read samples, so an on-period starting early
	// in that window has the off sample (or the gap) before it and its
	// start is known (OnPeriod.Leading is false). It is longer than the gap
	// (OnGapFactor × spacing) of any poll interval of a plugin.
	OnLeadIn = 2 * time.Hour
	// MinOnSamples: an on-period needs this many samples on in a row; a
	// shorter run between samples off is noise (a poll that caught a
	// switch, or a test press) and counts as off, also in Span.On. A run
	// still on at the end of the history (OnPeriod.Running) is kept, as it
	// may grow. Real runs last much longer than two poll intervals.
	MinOnSamples = 2
	// modeHalf splits a ModeMetric value (1 heats, -1 cools, 0 otherwise)
	// into its three modes.
	modeHalf = 0.5
)

// ModeOther is what ModeOf and MajorityMode return for a mode that neither
// heats nor cools (fan, dry, auto); see ModeHeat and ModeCool.
const ModeOther = "other"

// Sample is one stored value of a metric of a plugin device's history
// (store.PluginSample read back with its time).
type Sample struct {
	T time.Time
	V float64
}

// Span is the time one sample of the on metric stands for: [From, To) runs
// from the sample to the next one, or for one spacing when a gap (or the end
// of the history) follows, so the time between two spans is a gap and
// unknown. On is the sample's value after noise is removed (MinOnSamples).
// Mode is ModeOf the mode sample taken at exactly the same time (the poll
// that stored both), "" when there is none.
type Span struct {
	From, To time.Time
	On       bool
	Mode     string
}

// OnPeriod is a run of spans on without a gap: Spans[First:End] of its
// OnHistory, from the start of the first to the end of the last.
type OnPeriod struct {
	From, To   time.Time
	First, End int
	// Leading: the period starts at the first sample read, so it may have
	// started before it and From is not its real start. Read samples from
	// OnLeadIn before the window of interest to avoid this.
	Leading bool
	// Running: the period is still on at the end of the history (To equals
	// the to given to OnPeriods), so it is not final.
	Running bool
}

// OnHistory is what OnPeriods finds in a history.
type OnHistory struct {
	// Spacing is the median spacing of the on samples (the poll interval),
	// OnFallbackSpacing with fewer than two; a pause longer than
	// OnGapFactor × Spacing is a gap.
	Spacing time.Duration
	// Spans are the observed times, oldest first; together with the gaps
	// between them they cover [first sample, to).
	Spans []Span
	// Periods are the on-periods, oldest first.
	Periods []OnPeriod
}

// OnPeriods finds when a device was on. on holds the samples of its on
// metric and mode those of ModeMetric (nil when it has no mode), both oldest
// first; samples at or after to are ignored, and to is the end of the
// history (usually now). A sample stands for the time up to the next one;
// after the last one before a gap (more than OnGapFactor × the median
// spacing) it stands for one spacing, and the gap itself is unknown. The
// last sample stands until to when the next one is not due yet (to is
// within the gap), else for one spacing. Runs of fewer than MinOnSamples
// samples on are noise and count as off, except one still on at to. An
// on-period is a run of spans on without a gap. The function is pure: the
// same input gives the same output.
func OnPeriods(on, mode []Sample, to time.Time) OnHistory {
	spacing := sampleSpacing(on)
	gap := OnGapFactor * spacing
	modes := make(map[int64]string, len(mode))
	for _, m := range mode {
		modes[m.T.UnixMilli()] = ModeOf(m.V)
	}
	spans := make([]Span, 0, len(on))
	for i, s := range on {
		if !s.T.Before(to) {
			break
		}
		end := s.T.Add(spacing)
		switch {
		case i+1 < len(on) && on[i+1].T.Sub(s.T) <= gap:
			end = on[i+1].T
		case i+1 == len(on) && to.Sub(s.T) <= gap:
			end = to // the next sample is not due yet
		}
		if end.After(to) {
			end = to
		}
		spans = append(spans, Span{From: s.T, To: end, On: s.V > OnThreshold, Mode: modes[s.T.UnixMilli()]})
	}
	h := OnHistory{Spacing: spacing, Spans: spans}
	for _, r := range onRuns(spans) {
		running := r[1] == len(spans) && spans[r[1]-1].To.Equal(to)
		if r[1]-r[0] < MinOnSamples && !running {
			for k := r[0]; k < r[1]; k++ {
				spans[k].On = false
			}
			continue
		}
		h.Periods = append(h.Periods, OnPeriod{From: spans[r[0]].From, To: spans[r[1]-1].To,
			First: r[0], End: r[1], Leading: r[0] == 0, Running: running})
	}
	return h
}

// onRuns lists the runs of spans on without a gap, as [first, end) indices.
func onRuns(spans []Span) [][2]int {
	var out [][2]int
	for i := 0; i < len(spans); {
		if !spans[i].On {
			i++
			continue
		}
		j := i + 1
		for j < len(spans) && spans[j].On && spans[j].From.Equal(spans[j-1].To) {
			j++
		}
		out = append(out, [2]int{i, j})
		i = j
	}
	return out
}

// sampleSpacing is the median spacing of the samples (the poll interval of
// the device); OnFallbackSpacing with fewer than two.
func sampleSpacing(ss []Sample) time.Duration {
	var d []time.Duration
	for i := 1; i < len(ss); i++ {
		if diff := ss[i].T.Sub(ss[i-1].T); diff > 0 {
			d = append(d, diff)
		}
	}
	if len(d) == 0 {
		return OnFallbackSpacing
	}
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[len(d)/2]
}

// ModeOf reads a stored ModeMetric value: ModeHeat above 0.5, ModeCool below
// -0.5, ModeOther otherwise.
func ModeOf(v float64) string {
	switch {
	case v > modeHalf:
		return ModeHeat
	case v < -modeHalf:
		return ModeCool
	}
	return ModeOther
}

// MajorityMode is the mode of most spans that start in [from, to) and have a
// mode (ModeHeat before ModeCool before ModeOther on a tie; "" when none
// has one). Pass the spans of one on-period (Spans[p.First:p.End]) and its
// times, or a part of it, to get the mode it ran in.
func MajorityMode(spans []Span, from, to time.Time) string {
	count := map[string]int{}
	for _, s := range spans {
		if s.From.Before(from) || !s.From.Before(to) || s.Mode == "" {
			continue
		}
		count[s.Mode]++
	}
	mode, best := "", 0
	for _, m := range []string{ModeHeat, ModeCool, ModeOther} {
		if count[m] > best {
			mode, best = m, count[m]
		}
	}
	return mode
}
