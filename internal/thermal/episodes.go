package thermal

import (
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// Kinds of an episode.
const (
	EpisodePassive = "passive"
	EpisodeHeat    = "heat"
	EpisodeCool    = "cool"
)

// Labels of an episode: what makes it less certain.
const (
	LabelCVUnknown      = "cv_unknown"       // central heating may have heated, unmeasured
	LabelCVActive       = "cv_active"        // the measured central heating heated at the same time
	LabelSensorInDevice = "sensor_in_device" // the room value came from a sensor in a heater
	LabelReturnAir      = "return_air"       // the room value was an air conditioner's return air
	LabelModelOutdoor   = "model_outdoor"    // the outdoor temperature was a model value
)

// Episode rules (§5.4, §4.1).
const (
	// PassiveMin and PassiveMax: a passive period counts from 3 hours;
	// its first 6 hours are used.
	PassiveMin = 3 * time.Hour
	PassiveMax = 6 * time.Hour
	// PassiveMinDelta: inside and outside differ at least this much (°C),
	// or the loss is too small to measure.
	PassiveMinDelta = 5.0
	// NightFrom and NightTo bound the passive periods of a zone with
	// unmeasured central heating (local hours).
	NightFrom = 0
	NightTo   = 6
	// AfterrunWindow is how long after switching off the after-run is
	// looked for.
	AfterrunWindow = time.Hour
	// ShapeQuarters is the length of the energy shape of a run (quarter
	// hours from switching on).
	ShapeQuarters = 8
	// detectStep is the step of the state walk.
	detectStep = Block
	// checkStep is the step at which a period's temperatures must all be
	// known.
	checkStep = 15 * time.Minute
)

// RiseAfter are the times after switching on at which the rise is
// measured.
var RiseAfter = [3]time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour}

// Episode is one observation of a zone: a passive period (all sources
// demonstrably off) or a heating or cooling run of one source. Unknown
// values are nil, never 0.
type Episode struct {
	Kind   string    `json:"kind"`
	Source string    `json:"source"` // source key; "" for a passive period
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	TStart float64   `json:"t_start"`
	TEnd   float64   `json:"t_end"`
	TOut   *float64  `json:"t_out"`
	// KWh is what the source's own meter measured in the run (nil: no
	// meter, or a quarter hour of it missing).
	KWh     *float64 `json:"kwh"`
	Quality string   `json:"quality"` // "complete", or "uncertain" with Labels
	Epoch   int64    `json:"epoch"`
	Detail
}

// Detail holds the further figures of an episode (stored as JSON).
type Detail struct {
	Labels []string `json:"labels,omitempty"`
	// Rise after RiseAfter (nil: not observed that long, or a gap).
	Rise [3]*float64 `json:"rise,omitempty"`
	// Afterrun is the further change in AfterrunWindow after switching
	// off (nil: not observed).
	Afterrun *float64 `json:"afterrun,omitempty"`
	// K is the loss coefficient of a passive period (1/h) and Hours its
	// length.
	K     *float64 `json:"k,omitempty"`
	Hours float64  `json:"hours,omitempty"`
	// Setpoint is the device's setting when it was switched on.
	Setpoint *float64 `json:"setpoint,omitempty"`
	// KWhQ is the energy per quarter hour from switching on (at most
	// ShapeQuarters; nil without a complete meter).
	KWhQ []float64 `json:"kwh_q,omitempty"`
	// AfterKWh is what the meter measured in the AfterrunWindow after
	// switching off, while every source stayed off (nil: not observed or no
	// complete meter).
	AfterKWh *float64 `json:"after_kwh,omitempty"`
}

func (e *Episode) label(l string) {
	for _, x := range e.Labels {
		if x == l {
			return
		}
	}
	e.Labels = append(e.Labels, l)
	e.Quality = "uncertain"
}

// SourceHistory is the stored history of one source in a detection window.
type SourceHistory struct {
	Source Source
	// Has: there is an on/off history (CV without a demand device has
	// none: unknown, never off).
	Has bool
	On  plugin.OnHistory
	// Raw are the on samples (1 on, 0 off) of an air conditioner or the
	// central heating, Mode an air conditioner's mode samples, Rates a
	// radiator's meter power per minute (W): the input of On, kept for the
	// state at a moment (stateAt).
	Raw, Mode, Rates []plugin.Sample
	// Quarters of the source's own meter; Metered: it has one.
	Quarters  []store.Quarter
	Metered   bool
	Setpoints []plugin.Sample
}

// DetectInput is what a detection runs on: episodes starting in [From, To)
// are found; the history goes back further (to see what came before).
type DetectInput struct {
	From, To time.Time
	// Temps are the room temperature blocks (sensor periods already
	// applied, the return air dropped where a room sensor counts).
	Temps []Point
	// Outdoor are the hourly weather values of the zone's location.
	Outdoor []weather.Obs
	Sources []SourceHistory
	// CVUnknown: the zone has unmeasured central heating.
	CVUnknown bool
	Loc       *time.Location
}

// DetectResult: the episodes starting in [From, SafeTo); after SafeTo an
// episode may still change (it runs on), so the watermark stops there.
type DetectResult struct {
	Episodes []Episode
	SafeTo   time.Time
}

// Detect finds the episodes of a zone (pure: the same input gives the same
// output, so a re-analysis gives what the incremental steps gave).
//   - Passive: every source with a history demonstrably off (no gap), at
//     least PassiveMin, inside and outside at least PassiveMinDelta apart;
//     its first PassiveMax are used. With unmeasured central heating only
//     at night (NightFrom-NightTo), labelled cv_unknown.
//   - Heating and cooling per source: a switch from off to on, in the mode
//     it ran (an air conditioner heats or cools; a radiator and the central
//     heating heat); the rise after 30/60/120 min against the block before
//     the start, the after-run, the energy of its own meter.
//
// A gap in the sensor or the state breaks an episode: what happened in it
// is unknown, not zero.
func Detect(in DetectInput) DetectResult {
	temps := tempSeries(append([]Point(nil), in.Temps...))
	out := outdoorSeries(in.Outdoor)
	res := DetectResult{SafeTo: in.To}
	loc := in.Loc
	if loc == nil {
		loc = time.UTC
	}
	var eps []Episode
	eps = append(eps, detectPassive(in, temps, out, loc, &res)...)
	for _, src := range in.Sources {
		if src.Has {
			eps = append(eps, detectRuns(in, src, temps, out, &res)...)
		}
	}
	for _, e := range eps {
		if !e.Start.Before(in.From) && e.Start.Before(res.SafeTo) {
			res.Episodes = append(res.Episodes, e)
		}
	}
	sort.SliceStable(res.Episodes, func(i, j int) bool {
		a, b := res.Episodes[i], res.Episodes[j]
		if !a.Start.Equal(b.Start) {
			return a.Start.Before(b.Start)
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Source < b.Source
	})
	return res
}

// state is what the sources of a zone did at a moment.
type state int

const (
	stateUnknown state = iota
	stateOff
	stateOn
)

// spanAt returns the span of an on-history containing t.
func spanAt(h plugin.OnHistory, t time.Time) (plugin.Span, bool) {
	i := sort.Search(len(h.Spans), func(i int) bool { return h.Spans[i].To.After(t) })
	if i < len(h.Spans) && !h.Spans[i].From.After(t) {
		return h.Spans[i], true
	}
	return plugin.Span{}, false
}

// zoneState: on when a source is on; off when every source with a
// history is known off; unknown otherwise. A source without a history
// (Has false) never makes the zone off.
func zoneState(sources []SourceHistory, t time.Time) state {
	off := true
	for _, s := range sources {
		if !s.Has {
			off = false
			continue
		}
		sp, ok := spanAt(s.On, t)
		switch {
		case !ok:
			off = false
		case sp.On:
			return stateOn
		}
	}
	if off {
		return stateOff
	}
	return stateUnknown
}

// hasUnmeasured reports whether a source without history counts against
// passive periods: every source but unmeasured CV (handled at night).
func passiveSources(in DetectInput) ([]SourceHistory, bool) {
	var out []SourceHistory
	for _, s := range in.Sources {
		if s.Source.Kind == SourceCV && s.Source.DeviceID == "" {
			continue
		}
		out = append(out, s)
	}
	return out, in.CVUnknown
}

// detectPassive walks the zone's state and finds the passive periods.
func detectPassive(in DetectInput, temps, out series, loc *time.Location, res *DetectResult) []Episode {
	sources, cvUnknown := passiveSources(in)
	if len(temps.pts) == 0 {
		return nil
	}
	start := temps.pts[0].At.Truncate(detectStep)
	var eps []Episode
	var runFrom time.Time
	inRun, known := false, false
	flush := func(runTo time.Time, final bool) {
		if !inRun {
			return
		}
		inRun = false
		for _, w := range passiveWindows(runFrom, runTo, cvUnknown, loc) {
			// a window that starts where the off run starts needs that
			// start in the history; a night window that starts after it
			// does not (its start is the night's)
			if !known && !w[0].After(runFrom) {
				continue
			}
			e, open := passiveEpisode(w[0], w[1], final || w[1].Before(runTo), temps, out, in, cvUnknown)
			if open {
				// detected again from here: a night window from the
				// night's start (the run is then off before it), else from
				// the off run's real start, so the next step sees it begin
				safe := w[0]
				if !w[0].After(runFrom) {
					safe = runFrom
				}
				if safe.Before(res.SafeTo) && !safe.Before(in.From) {
					res.SafeTo = safe
				}
				continue
			}
			if e != nil {
				eps = append(eps, *e)
			}
		}
	}
	for t := start; t.Before(in.To); t = t.Add(detectStep) {
		st := zoneState(sources, t)
		if st == stateOff {
			if !inRun {
				// an off run at the start of the history: its start is
				// not in the history (it began at or before it)
				inRun, runFrom, known = true, t, !t.Equal(start)
			}
			continue
		}
		flush(t, true)
	}
	flush(in.To, false)
	return eps
}

// passiveWindows cuts an off run [a, b) to the parts a passive period may
// use: all of it, or with unmeasured central heating only the nights.
func passiveWindows(a, b time.Time, cvUnknown bool, loc *time.Location) [][2]time.Time {
	if !cvUnknown {
		return [][2]time.Time{{a, b}}
	}
	var out [][2]time.Time
	day := time.Date(a.In(loc).Year(), a.In(loc).Month(), a.In(loc).Day(), 0, 0, 0, 0, loc)
	for ; day.Before(b); day = day.AddDate(0, 0, 1) {
		lo := time.Date(day.Year(), day.Month(), day.Day(), NightFrom, 0, 0, 0, loc)
		hi := time.Date(day.Year(), day.Month(), day.Day(), NightTo, 0, 0, 0, loc)
		lo, hi = maxTime(lo, a), minTime(hi, b)
		if hi.After(lo) {
			out = append(out, [2]time.Time{lo, hi})
		}
	}
	return out
}

// passiveEpisode makes the passive period of an off window [a, b): from a
// for as long as the temperatures are known, up to PassiveMax. final: b is
// a real end (a source switched on, a gap, the end of the night); without
// it a window shorter than PassiveMax may still grow (open).
func passiveEpisode(a, b time.Time, final bool, temps, out series, in DetectInput, cvUnknown bool) (*Episode, bool) {
	end := a
	for t := a; !t.After(minTime(b, a.Add(PassiveMax))); t = t.Add(checkStep) {
		if _, ok := temps.value(t); !ok {
			final = true // a gap ends it
			break
		}
		if _, ok := out.value(t); !ok {
			final = true
			break
		}
		end = t
	}
	if !final && end.Sub(a) < PassiveMax {
		return nil, true
	}
	if end.Sub(a) < PassiveMin {
		return nil, false
	}
	tStart, ok1 := temps.mean3(a)
	tEnd, ok2 := temps.mean3(end)
	tOut, model, ok3 := out.mean(a, end, checkStep)
	if !ok1 || !ok2 || !ok3 {
		// the block after the end is not known yet: wait, unless the
		// period ended for good
		if !final {
			return nil, true
		}
		return nil, false
	}
	if abs(tStart-tOut) < PassiveMinDelta {
		return nil, false
	}
	ratio := (tEnd - tOut) / (tStart - tOut)
	if ratio <= 0 {
		return nil, false
	}
	hours := end.Sub(a).Hours()
	k := -ln(ratio) / hours
	e := &Episode{Kind: EpisodePassive, Start: a, End: end, TStart: round(tStart, 2), TEnd: round(tEnd, 2), TOut: fptr(round(tOut, 2)),
		Quality: "complete"}
	e.K, e.Hours = fptr(round(k, 5)), round(hours, 2)
	if cvUnknown {
		e.label(LabelCVUnknown)
	}
	if model {
		e.label(LabelModelOutdoor)
	}
	labelSensor(e, temps, a, end)
	return e, false
}

// labelSensor labels an episode by the sensor class of its blocks.
func labelSensor(e *Episode, temps series, a, b time.Time) {
	for t := a; !t.After(b); t = t.Add(checkStep) {
		switch _, cls, _ := temps.at(t); cls {
		case SensorInDevice:
			e.label(LabelSensorInDevice)
		case SensorReturnAir:
			e.label(LabelReturnAir)
		}
	}
}

// detectRuns finds the heating and cooling runs of one source.
func detectRuns(in DetectInput, src SourceHistory, temps, out series, res *DetectResult) []Episode {
	var eps []Episode
	h := src.On
	for _, p := range h.Periods {
		if p.Leading || p.First == 0 || !p.From.Before(in.To) {
			continue
		}
		prev := h.Spans[p.First-1]
		if prev.On || !prev.To.Equal(p.From) {
			continue // what came before is a gap: the switch-on is not seen
		}
		if p.From.Before(in.From) {
			continue
		}
		// the run must be over, with its after-run, to be final
		if p.Running || p.To.Add(AfterrunWindow).After(in.To) {
			if p.From.Before(res.SafeTo) {
				res.SafeTo = p.From
			}
			continue
		}
		mode := ModeHeat
		if src.Source.Kind == SourceAirco {
			switch plugin.MajorityMode(h.Spans[p.First:p.End], p.From, minTime(p.To, p.From.Add(RiseAfter[2]))) {
			case plugin.ModeHeat:
			case plugin.ModeCool:
				mode = ModeCool
			default:
				continue // fan, dry, auto or unknown: neither heats nor cools for sure
			}
		}
		tStart, ok := temps.value(p.From.Add(-Block))
		if !ok {
			continue
		}
		tEnd, ok := temps.value(p.To)
		if !ok {
			continue
		}
		kind := EpisodeHeat
		if mode == ModeCool {
			kind = EpisodeCool
		}
		e := Episode{Kind: kind, Source: src.Source.Key(), Start: p.From.Truncate(time.Second), End: p.To.Truncate(time.Second),
			TStart: round(tStart, 2), TEnd: round(tEnd, 2), Quality: "complete"}
		if v, cls, ok := out.at(p.From); ok {
			e.TOut = fptr(round(v, 2))
			if cls == weather.OriginModel {
				e.label(LabelModelOutdoor)
			}
		}
		// the rises, as long as the source stayed on and every quarter
		// hour since the start is known
		for i, d := range RiseAfter {
			at := p.From.Add(d)
			if p.To.Before(at) || !temps.known(p.From, at, checkStep) {
				break
			}
			v, _ := temps.value(at)
			e.Rise[i] = fptr(round(v-tStart, 2))
		}
		e.Afterrun = afterrun(in.Sources, temps, p.To, mode)
		if src.Metered {
			e.KWh, _ = appliance.MeterEnergy(src.Quarters, p.From, p.To)
			e.KWhQ = energyShape(src.Quarters, p.From, p.To)
			if e.Afterrun != nil {
				e.AfterKWh, _ = appliance.MeterEnergy(src.Quarters, p.To, p.To.Add(AfterrunWindow))
			}
		}
		e.Setpoint = setpointAt(src.Setpoints, p.From)
		if src.Source.Kind != SourceCV {
			if in.CVUnknown {
				e.label(LabelCVUnknown)
			} else if cvOn(in.Sources, p.From, minTime(p.To, p.From.Add(RiseAfter[2]))) {
				e.label(LabelCVActive)
			}
		}
		labelSensor(&e, temps, p.From.Add(-Block), minTime(p.To, p.From.Add(RiseAfter[2])))
		eps = append(eps, e)
	}
	return eps
}

// afterrun is the furthest the room went on in the direction of mode in
// the AfterrunWindow after the source switched off at t, while every
// source stayed off; nil when that is not observed.
func afterrun(sources []SourceHistory, temps series, t time.Time, mode string) *float64 {
	base, ok := temps.value(t)
	if !ok {
		return nil
	}
	best := 0.0
	for d := detectStep; d <= AfterrunWindow; d += detectStep {
		at := t.Add(d)
		if zoneState(sources, at) == stateOn {
			return nil
		}
		v, ok := temps.value(at)
		if !ok {
			return nil
		}
		x := v - base
		if mode == ModeCool {
			x = -x
		}
		if x > best {
			best = x
		}
	}
	if mode == ModeCool {
		best = -best
	}
	return fptr(round(best, 2))
}

// cvOn reports whether a measured central heating source was on in [a, b).
func cvOn(sources []SourceHistory, a, b time.Time) bool {
	for _, s := range sources {
		if s.Source.Kind != SourceCV || !s.Has {
			continue
		}
		for t := a; t.Before(b); t = t.Add(detectStep) {
			if sp, ok := spanAt(s.On, t); ok && sp.On {
				return true
			}
		}
	}
	return false
}

// energyShape is the energy of the source's meter per quarter hour from
// the start of a run (at most ShapeQuarters); nil when one is missing.
func energyShape(qs []store.Quarter, from, to time.Time) []float64 {
	var out []float64
	for j := 0; j < ShapeQuarters; j++ {
		a := from.Add(time.Duration(j) * checkStep)
		if !a.Before(to) {
			break
		}
		b := minTime(a.Add(checkStep), to)
		v, _ := appliance.MeterEnergy(qs, a, b)
		if v == nil {
			return nil
		}
		out = append(out, *v)
	}
	return out
}

// setpointAt is the last setpoint sample at most an hour before t.
func setpointAt(ss []plugin.Sample, t time.Time) *float64 {
	i := sort.Search(len(ss), func(i int) bool { return ss[i].T.After(t) })
	if i == 0 || t.Sub(ss[i-1].T) > time.Hour {
		return nil
	}
	return fptr(ss[i-1].V)
}
