package thermal

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// Rolling backtest (§5.4, §8).
const (
	// BacktestWindow is what the backtest judges: the last 28 days.
	BacktestWindow = 28 * 24 * time.Hour
	// BacktestEvery: the horizons are tested again at least this often.
	BacktestEvery = 24 * time.Hour
	// minHorizonN: a horizon is shown only with this many test origins.
	minHorizonN = 24
	// coverageLo and coverageHi: the band should hold this share of the
	// measurements; outside it the band is scaled to bandTarget.
	coverageLo = 0.75
	coverageHi = 0.95
	bandTarget = 0.85
	minScale   = 0.5
	maxScale   = 4.0
	// PlanAtOrigin is the plan of the backtest: every source keeps the
	// state it had at the origin (known then), never what it did later.
	PlanAtOrigin = "state_at_origin"
)

// Horizons are the lead times (hours) the prognosis is judged on.
var Horizons = []int{1, 3, 6, 12, 24}

// RiseBacktest is the forward-tested error of the rise after 2 h of one
// source and mode: each episode predicted by the median of the ones before
// it (at least MinEvidence), without later evidence.
type RiseBacktest struct {
	Key  string  `json:"key"`
	Mode string  `json:"mode"`
	N    int     `json:"n"`
	MAE  float64 `json:"mae"`
	Max  float64 `json:"max"`
}

// PassiveBacktest is the forward-tested error of the end temperature of a
// passive period (°C), with k from the periods before it.
type PassiveBacktest struct {
	N   int     `json:"n"`
	MAE float64 `json:"mae"`
	Max float64 `json:"max"`
}

// HorizonQuality is the rolling backtest of the zone's prognosis at one
// horizon against persistence and "same hour yesterday" (MAE, °C), with the
// band's coverage and scale. Show: the model is not worse than the best
// baseline there (§4.3 point 4); otherwise only measurements and the
// baseline are shown.
type HorizonQuality struct {
	Hours       int      `json:"hours"`
	N           int      `json:"n"`
	Model       *float64 `json:"model"`
	Persistence *float64 `json:"persistence"`
	Yesterday   *float64 `json:"yesterday"`
	Coverage    *float64 `json:"coverage"`
	Scale       float64  `json:"scale"`
	Show        bool     `json:"show"`
}

// Backtest is the model quality the profile shows and the advice gates on.
type Backtest struct {
	At      time.Time        `json:"at"`
	From    time.Time        `json:"from"`
	Rise    []RiseBacktest   `json:"rise"`
	Passive *PassiveBacktest `json:"passive"`
	// Horizons and when they were tested (they are tested at most every
	// BacktestEvery; the rest at every publication).
	Horizons   []HorizonQuality `json:"horizons"`
	HorizonsAt *time.Time       `json:"horizons_at"`
	// Outdoor counts the origins by their outdoor input (OutdoorForecast,
	// OutdoorPersistence); Plan is PlanAtOrigin.
	Outdoor map[string]int `json:"outdoor"`
	Plan    string         `json:"plan"`
}

// rise returns the rise backtest of a source and mode (nil: none).
func (b *Backtest) rise(key, mode string) *RiseBacktest {
	if b == nil {
		return nil
	}
	for i := range b.Rise {
		if b.Rise[i].Key == key && b.Rise[i].Mode == mode {
			return &b.Rise[i]
		}
	}
	return nil
}

// modeOf is the mode of a heating or cooling episode.
func modeOf(e Episode) string {
	if e.Kind == EpisodeCool {
		return ModeCool
	}
	return ModeHeat
}

// BacktestEpisodes tests the rise after 2 h and the passive end
// temperature of the episodes of the last BacktestWindow forward: each with
// the median of the episodes before it only.
func BacktestEpisodes(eps []Episode, now time.Time) ([]RiseBacktest, *PassiveBacktest) {
	es := append([]Episode(nil), eps...)
	sortEpisodes(es)
	from := now.Add(-BacktestWindow)
	type acc struct {
		prior []float64
		errs  []float64
	}
	rises := map[[2]string]*acc{}
	var order [][2]string
	passive := &acc{}
	for _, e := range es {
		if !usable(e) {
			continue
		}
		switch e.Kind {
		case EpisodePassive:
			if e.K == nil || e.TOut == nil {
				continue
			}
			if len(passive.prior) >= MinEvidence && !e.Start.Before(from) {
				k := median(passive.prior)
				pred := *e.TOut + (e.TStart-*e.TOut)*math.Exp(-k*e.Hours)
				passive.errs = append(passive.errs, math.Abs(pred-e.TEnd))
			}
			passive.prior = append(passive.prior, *e.K)
		case EpisodeHeat, EpisodeCool:
			r := e.Rise[2]
			if r == nil {
				continue
			}
			key := [2]string{e.Source, modeOf(e)}
			a := rises[key]
			if a == nil {
				a = &acc{}
				rises[key] = a
				order = append(order, key)
			}
			if len(a.prior) >= MinEvidence && !e.Start.Before(from) {
				a.errs = append(a.errs, math.Abs(*r-median(a.prior)))
			}
			a.prior = append(a.prior, *r)
		}
	}
	summary := func(errs []float64) (n int, mae, mx float64) {
		for _, x := range errs {
			mae += x
			mx = math.Max(mx, x)
		}
		if n = len(errs); n > 0 {
			mae /= float64(n)
		}
		return n, round(mae, 3), round(mx, 3)
	}
	out := []RiseBacktest{}
	for _, key := range order {
		n, mae, mx := summary(rises[key].errs)
		out = append(out, RiseBacktest{Key: key[0], Mode: key[1], N: n, MAE: mae, Max: mx})
	}
	n, mae, mx := summary(passive.errs)
	return out, &PassiveBacktest{N: n, MAE: mae, Max: mx}
}

// horizonInput is what the horizon backtest runs on: the zone's measured
// history in memory (read through AsOfHistory per origin), the weather
// (read through weather.ObservedAsOf per origin) and the model as it was learned
// before each origin.
type horizonInput struct {
	hist     *memHistory
	weather  weather.Reader
	location string
	origins  []time.Time
	modelAt  func(origin time.Time) Model
}

// backtestHorizons judges the prognosis without look-ahead: at each origin
// the room temperature, the sources' states and the weather are read
// through as-of readers (a later read fails), the plan is the state at the
// origin, and the three scenarios run like an operational prognosis. The
// result is compared with the measurement h hours later, next to
// persistence and the same hour yesterday.
func backtestHorizons(ctx context.Context, in horizonInput) ([]HorizonQuality, map[string]int, error) {
	type acc struct {
		model, pers, yest []float64
		covered, n        int
		ratios            []float64
	}
	accs := make([]acc, len(Horizons))
	counts := map[string]int{}
	maxH := time.Duration(Horizons[len(Horizons)-1]) * time.Hour
	for _, o := range in.origins {
		g := AsOfHistory(in.hist, o)
		bp, err := backtestPath(ctx, g, in.weather, in.location, o, in.modelAt(o), maxH)
		if err != nil {
			return nil, nil, err
		}
		if bp == nil {
			continue
		}
		counts[bp.outdoor]++
		p, ind := bp.path, bp.indoor
		for hi, h := range Horizons {
			at := o.Add(time.Duration(h) * time.Hour)
			i := sort.Search(len(p.Ends), func(i int) bool { return !p.Ends[i].Before(at) })
			if i >= len(p.Ends) || !p.Ends[i].Equal(at) {
				continue
			}
			truth, ok := in.hist.temps.value(at)
			if !ok {
				continue
			}
			a := &accs[hi]
			a.n++
			med := p.Median[i]
			a.model = append(a.model, math.Abs(med-truth))
			a.pers = append(a.pers, math.Abs(ind.Value-truth))
			if y, err := g.Temp(ctx, at.Add(-24*time.Hour)); err != nil {
				return nil, nil, err
			} else if y != nil {
				a.yest = append(a.yest, math.Abs(*y-truth))
			}
			lo, hi2 := math.Min(p.Conservative[i], p.Favourable[i]), math.Max(p.Conservative[i], p.Favourable[i])
			if truth >= lo && truth <= hi2 {
				a.covered++
			}
			switch {
			case truth < med && med-lo > 0:
				a.ratios = append(a.ratios, (med-truth)/(med-lo))
			case truth > med && hi2-med > 0:
				a.ratios = append(a.ratios, (truth-med)/(hi2-med))
			case truth != med:
				a.ratios = append(a.ratios, maxScale)
			default:
				a.ratios = append(a.ratios, 0)
			}
		}
	}
	mae := func(xs []float64) *float64 {
		if len(xs) == 0 {
			return nil
		}
		s := 0.0
		for _, x := range xs {
			s += x
		}
		return fptr(round(s/float64(len(xs)), 3))
	}
	out := make([]HorizonQuality, len(Horizons))
	for i, h := range Horizons {
		a := accs[i]
		q := HorizonQuality{Hours: h, N: a.n, Model: mae(a.model), Persistence: mae(a.pers), Yesterday: mae(a.yest), Scale: 1}
		if a.n > 0 {
			cov := float64(a.covered) / float64(a.n)
			q.Coverage = fptr(round(cov, 3))
			if cov < coverageLo || cov > coverageHi {
				q.Scale = round(math.Min(maxScale, math.Max(minScale, quantile(a.ratios, bandTarget))), 3)
			}
		}
		if q.N >= minHorizonN && q.Model != nil {
			best := math.Inf(1)
			for _, b := range []*float64{q.Persistence, q.Yesterday} {
				if b != nil {
					best = math.Min(best, *b)
				}
			}
			q.Show = *q.Model <= best
		}
		out[i] = q
	}
	return out, counts, nil
}

// btPath is the prognosis of one backtest origin.
type btPath struct {
	path    Path
	indoor  Indoor
	outdoor string
}

// backtestPath is the prognosis at origin o as an operational one would
// have been made then: everything read through as-of readers (g must be
// AsOfHistory at o; the weather is wrapped in weather.ObservedAsOf here), the plan
// the state at the origin. nil when no prognosis was possible.
func backtestPath(ctx context.Context, g History, w weather.Reader, location string, o time.Time, m Model, horizon time.Duration) (*btPath, error) {
	if m.K == nil || w == nil {
		return nil, nil
	}
	ind, err := g.Indoor(ctx, o)
	if err != nil || ind == nil {
		return nil, err
	}
	states, err := g.States(ctx, o)
	if err != nil {
		return nil, err
	}
	starts, ends := stepTimes(o, o.Add(horizon))
	// the measured hours up to o, also those stored later (a backfill):
	// the backtest judges the model, not what was fetched in time
	temps, errs, _, source, ok, err := outdoorPath(ctx, weather.ObservedAsOf(w, o), location, o, ends)
	if err != nil || !ok {
		return nil, err
	}
	steps := planAtState(m, states, starts)
	if !planUsable(m, steps) {
		return nil, nil
	}
	p := runScenarios(scenarioIn{model: m, t0: ind.Value, asOf: o, steps: steps, states: states, outdoor: temps, outErr: errs})
	return &btPath{path: p, indoor: *ind, outdoor: source}, nil
}

// planAtState is the plan that keeps every source in the state it has at
// the origin (with its setpoint then) for every step.
func planAtState(m Model, states []SourceState, starts []time.Time) []PlanStep {
	var on []PlanUse
	for _, st := range states {
		if st.Known && st.On {
			on = append(on, PlanUse{Source: st.Key, Mode: st.Mode, Setpoint: st.Setpoint})
		}
	}
	steps := make([]PlanStep, len(starts))
	for i, t := range starts {
		steps[i] = PlanStep{At: t, On: on}
	}
	return steps
}

// planUsable reports whether every source the plan switches on can be
// simulated (its rise is known); a source the model does not know makes
// the prognosis impossible, never a guess.
func planUsable(m Model, steps []PlanStep) bool {
	for _, s := range steps {
		for _, u := range s.On {
			sm, ok := m.source(u.Source, u.Mode)
			if !ok || !sm.usable() {
				return false
			}
		}
	}
	return true
}
