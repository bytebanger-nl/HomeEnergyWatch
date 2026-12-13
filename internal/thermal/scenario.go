package thermal

import (
	"context"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// coupledWiden widens the band of a zone coupled to another (§5.4).
const coupledWiden = 1.5

// Path is a prognosis per quarter hour: the median, conservative and
// favourable scenario (temperatures at the end of each step) and the energy
// of the plan per step (nil: not known). Scenarios, no probabilities: the
// UI calls them "conservatief scenario", never "90 % kans".
type Path struct {
	Ends         []time.Time `json:"ends"`
	Median       []float64   `json:"median"`
	Conservative []float64   `json:"conservative"`
	Favourable   []float64   `json:"favourable"`
	KWh          []*float64  `json:"kwh"`
	// ConservativeKWh and FavourableKWh are the energy of the plan in
	// those scenarios (a slower response holds a source on longer at full
	// effect; the advice gates on the conservative one).
	ConservativeKWh []*float64 `json:"conservative_kwh"`
	FavourableKWh   []*float64 `json:"favourable_kwh"`
	// AfterrunOverlap: in some scenario a source's after-run falls while
	// another source is on, a combination the model never observed (see
	// simulate); an advice on this path is at most indicative.
	AfterrunOverlap bool `json:"afterrun_overlap,omitempty"`
}

// scenarioIn is what the three scenarios of a plan run on.
type scenarioIn struct {
	model  Model
	t0     float64
	asOf   time.Time
	steps  []PlanStep
	states []SourceState
	// outdoor per step (the forecast or its fallback) and the p90 forecast
	// error per step (0 where not measured)
	outdoor []float64
	outErr  []float64
}

// stepTimes are the quarter-hour steps of a horizon from asOf: the first
// ends at the next quarter-hour boundary (a whole quarter when asOf is on
// one), each next one a quarter later, up to until.
func stepTimes(asOf, until time.Time) (starts, ends []time.Time) {
	end := asOf.Truncate(Step).Add(Step)
	start := asOf
	for !end.After(until) {
		starts, ends = append(starts, start), append(ends, end)
		start, end = end, end.Add(Step)
	}
	return starts, ends
}

// cooling reports whether a plan cools.
func cooling(steps []PlanStep) bool {
	for _, s := range steps {
		for _, u := range s.On {
			if u.Mode == ModeCool {
				return true
			}
		}
	}
	return false
}

// runScenarios runs the median, conservative and favourable scenario of a
// plan (§5.5): conservative is a slow response (p10 of the rise, p90 of k)
// in unfavourable weather (the forecast minus the p90 forecast error when
// heating, plus when cooling), favourable the other side. The band is
// scaled per horizon by the backtest's coverage and widened for a coupled
// zone. The energy is given per scenario.
func runScenarios(in scenarioIn) Path {
	n := len(in.steps)
	p := Path{Ends: make([]time.Time, n)}
	for i, s := range in.steps {
		p.Ends[i] = s.At.Truncate(Step).Add(Step)
	}
	since, off := map[string]time.Duration{}, map[string]time.Duration{}
	for _, st := range in.states {
		if !st.Known {
			continue
		}
		key := st.Key + "/" + st.Mode
		if st.On {
			since[key] = st.OnFor
		} else if st.OffFor >= 0 {
			off[key] = st.OffFor
		}
	}
	first := Step
	if n > 0 {
		first = p.Ends[0].Sub(in.asOf)
	}
	cool := cooling(in.steps)
	run := func(scenario string) ([]float64, []*float64) {
		var temps []float64
		var kwh []*float64
		var overlap bool
		out := make([]float64, n)
		for i := range out {
			out[i] = in.outdoor[i]
			e := 0.0
			if i < len(in.outErr) {
				e = in.outErr[i]
			}
			switch {
			case scenario == ScenarioConservative && !cool, scenario == ScenarioFavourable && cool:
				out[i] -= e
			case scenario == ScenarioConservative, scenario == ScenarioFavourable:
				out[i] += e
			}
		}
		temps, kwh, overlap = simulate(simIn{model: in.model, t0: in.t0, steps: in.steps, first: first, outdoor: out, since: since,
			offSince: off, scenario: scenario})
		p.AfterrunOverlap = p.AfterrunOverlap || overlap
		return temps, kwh
	}
	p.Median, p.KWh = run(ScenarioMedian)
	p.Conservative, p.ConservativeKWh = run(ScenarioConservative)
	p.Favourable, p.FavourableKWh = run(ScenarioFavourable)
	for i := range p.Median {
		scale := in.model.scaleAt(p.Ends[i].Sub(in.asOf))
		if in.model.Coupled {
			scale *= coupledWiden
		}
		if scale != 1 {
			m := p.Median[i]
			p.Conservative[i] = round(m+(p.Conservative[i]-m)*scale, 3)
			p.Favourable[i] = round(m+(p.Favourable[i]-m)*scale, 3)
		}
	}
	return p
}

// scaleAt is the band scale of the backtest for a lead time (the first
// horizon at or after it; 1 without a backtest).
func (m Model) scaleAt(lead time.Duration) float64 {
	for _, h := range m.Horizons {
		if time.Duration(h.Hours)*time.Hour >= lead {
			if h.Scale > 0 {
				return h.Scale
			}
			return 1
		}
	}
	return 1
}

// Outdoor inputs of a prognosis.
const (
	OutdoorForecast    = "forecast"    // the stored forecast revision as of the moment
	OutdoorPersistence = "persistence" // no forecast covered it: the last measured hour, held
)

// outdoorPath is the outdoor temperature per step end from the forecast
// known at asOf (read through r, which must be an as-of reader), the last
// observation held where it does not reach, and the p90 forecast error per
// lead time. ok is false without any outdoor value.
func outdoorPath(ctx context.Context, r weather.Reader, location string, asOf time.Time, ends []time.Time) (temps, errs []float64, f *weather.Forecast, source string, ok bool, err error) {
	f, err = r.ForecastAsOf(ctx, location, time.Time{})
	if err != nil {
		return nil, nil, nil, "", false, err
	}
	var hours series
	if f != nil {
		pts := make([]Point, 0, len(f.Hours))
		for _, h := range f.Hours {
			if h.TempC != nil {
				pts = append(pts, Point{At: h.ValidAt, V: *h.TempC})
			}
		}
		hours = series{pts: pts, near: time.Minute, gap: outdoorGap}
	}
	obs, err := r.Observations(ctx, location, asOf.Add(-outdoorGap), asOf)
	if err != nil {
		return nil, nil, nil, "", false, err
	}
	var last *float64
	for _, o := range obs {
		if o.TempC != nil {
			last = o.TempC
		}
	}
	var horizonErr []weather.HorizonError
	if f != nil {
		if horizonErr, err = r.ForecastErrors(ctx, location, asOf, ForecastErrorWindow); err != nil {
			return nil, nil, nil, "", false, err
		}
	}
	source = OutdoorForecast
	temps, errs = make([]float64, len(ends)), make([]float64, len(ends))
	for i, t := range ends {
		if v, ok := hours.value(t); ok {
			temps[i] = v
			last = fptr(v)
			lead := t.Sub(f.IssuedAt)
			for _, e := range horizonErr {
				if lead >= e.From && lead < e.To && e.N > 0 {
					errs[i] = e.P90
				}
			}
			continue
		}
		if last == nil {
			return nil, nil, f, "", false, nil
		}
		temps[i] = *last
		source = OutdoorPersistence
	}
	return temps, errs, f, source, true, nil
}

// ForecastErrorWindow is how far back the forecast error is measured.
const ForecastErrorWindow = 30 * 24 * time.Hour
