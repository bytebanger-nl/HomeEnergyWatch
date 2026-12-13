package thermal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// Gates of a prediction.
const (
	GateOK      = "ok"
	GateBlocked = "blocked"
)

// Inputs is everything a prediction runs on, read as of one moment (§9):
// built only by BuildInputs, which reads the zone's history through
// AsOfHistory and the weather through weather.AsOf, so nothing measured or
// issued after AsOf can enter. Predict takes nothing else (no store, no
// clock).
type Inputs struct {
	ZoneID string    `json:"zone_id"`
	AsOf   time.Time `json:"as_of"`
	Until  time.Time `json:"until"`
	// Indoor is the last room temperature (nil: none recent enough).
	Indoor *Indoor       `json:"indoor"`
	States []SourceState `json:"states"`
	// Starts and Ends are the quarter-hour steps; Outdoor and OutdoorErr
	// the outdoor temperature at each end and its p90 forecast error.
	Starts        []time.Time `json:"starts"`
	Ends          []time.Time `json:"ends"`
	Outdoor       []float64   `json:"outdoor"`
	OutdoorErr    []float64   `json:"outdoor_err"`
	OutdoorSource string      `json:"outdoor_source"`
	// Weather is the forecast revision used (nil Revision: none).
	Weather WeatherRef `json:"weather"`
	Model   Model      `json:"model"`
	// ProfileRevision and PriceRevision identify the profile and the
	// prices (set by the caller; "" without prices).
	ProfileRevision int64  `json:"profile_revision"`
	PriceRevision   string `json:"price_revision"`
	// ConfigRevision is the zone's configuration revision (its manual and
	// pinned values, comfort and sources).
	ConfigRevision int64 `json:"config_revision"`
	// Plan is the plan of the prediction, one step per quarter hour (see
	// WithPlan); nil: every source off.
	Plan []PlanStep `json:"plan"`
}

// WeatherRef names the forecast revision a prediction used.
type WeatherRef struct {
	Revision *int64     `json:"revision"`
	IssuedAt *time.Time `json:"issued_at"`
	Source   string     `json:"source"`
}

// BuildInputs reads the inputs of a prediction as of asOf up to until.
// Every read goes through as-of readers: h is wrapped in AsOfHistory and w
// in weather.AsOf here, so a caller cannot pass a reader that sees later.
// Without an outdoor temperature (no forecast and no recent measured hour)
// Outdoor is nil and Predict blocks.
func BuildInputs(ctx context.Context, h History, w weather.Reader, location string, asOf, until time.Time, m Model) (Inputs, error) {
	in := Inputs{AsOf: asOf, Until: until, Model: m, States: []SourceState{}}
	g := AsOfHistory(h, asOf)
	var err error
	if in.Indoor, err = g.Indoor(ctx, asOf); err != nil {
		return in, err
	}
	if in.States, err = g.States(ctx, asOf); err != nil {
		return in, err
	}
	if in.States == nil {
		in.States = []SourceState{}
	}
	in.Starts, in.Ends = stepTimes(asOf, until)
	if w != nil && location != "" {
		temps, errs, f, source, ok, err := outdoorPath(ctx, weather.AsOf(w, asOf), location, asOf, in.Ends)
		if err != nil {
			return in, err
		}
		if ok {
			in.Outdoor, in.OutdoorErr, in.OutdoorSource = temps, errs, source
		}
		if f != nil {
			rev, at := f.Revision, f.IssuedAt
			in.Weather = WeatherRef{Revision: &rev, IssuedAt: &at, Source: f.Source}
		}
	}
	return in, nil
}

// WithPlan returns the inputs with a plan: steps aligned to Starts (a step
// whose At is not one of the inputs' steps is ignored; a missing one is
// all off).
func (in Inputs) WithPlan(steps []PlanStep) Inputs {
	at := map[int64]PlanStep{}
	for _, s := range steps {
		at[s.At.UnixNano()] = s
	}
	plan := make([]PlanStep, len(in.Starts))
	for i, t := range in.Starts {
		s := at[t.UnixNano()]
		s.At = t
		plan[i] = s
	}
	in.Plan = plan
	return in
}

// Interval is a source on in a plan from From to To (as K8's strategies
// describe them).
type Interval struct {
	Source   string    `json:"source"`
	Mode     string    `json:"mode"`
	Setpoint *float64  `json:"setpoint"`
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
}

// PlanOf turns intervals into plan steps for the inputs' steps: a source is
// on in a step when its interval covers the step's start (the first,
// partial step starts at AsOf).
func (in Inputs) PlanOf(intervals []Interval) []PlanStep {
	plan := make([]PlanStep, len(in.Starts))
	for i, t := range in.Starts {
		plan[i].At = t
		for _, iv := range intervals {
			if !t.Before(iv.From) && t.Before(iv.To) {
				plan[i].On = append(plan[i].On, PlanUse{Source: iv.Source, Mode: iv.Mode, Setpoint: iv.Setpoint})
			}
		}
	}
	return plan
}

// Prediction is the outcome of Predict: the three scenarios of the plan
// per quarter hour, where the model curve may be shown, the gate and the
// energy of the plan.
type Prediction struct {
	ZoneID string    `json:"zone_id"`
	AsOf   time.Time `json:"as_of"`
	Until  time.Time `json:"until"`
	Path   Path      `json:"path"`
	// Show per step: the rolling backtest allows the model curve at that
	// lead time (§4.3 point 4); otherwise only measured and baseline.
	Show []bool `json:"show"`
	// Gate is GateOK or GateBlocked with GateReason (Dutch, for the UI).
	Gate       string `json:"gate"`
	GateReason string `json:"gate_reason"`
	// KWhStart is the quarter hour of the first step; KWh the plan's
	// energy per quarter hour from there (median scenario), nil when a
	// source on has no energy known. Pass them to costs.PriceSet.Run.
	KWhStart time.Time `json:"kwh_start"`
	KWh      []float64 `json:"kwh"`
	TotalKWh *float64  `json:"total_kwh"`
	// KWhConservative and KWhFavourable are the energy per quarter hour
	// in those scenarios (nil as KWh).
	KWhConservative []float64 `json:"kwh_conservative"`
	KWhFavourable   []float64 `json:"kwh_favourable"`
}

// blocked makes a blocked prediction.
func blocked(in Inputs, reason string) Prediction {
	return Prediction{ZoneID: in.ZoneID, AsOf: in.AsOf, Until: in.Until, Gate: GateBlocked, GateReason: reason, Show: []bool{},
		Path: Path{Ends: []time.Time{}, Median: []float64{}, Conservative: []float64{}, Favourable: []float64{}, KWh: []*float64{},
			ConservativeKWh: []*float64{}, FavourableKWh: []*float64{}}}
}

// gate checks whether a prediction can be made at all.
func gate(in Inputs) string {
	m := in.Model
	switch {
	case m.K == nil:
		return "Nog te weinig afkoelperioden geleerd voor een verwachting."
	case !m.Representative && m.SensorClass != "":
		return "De temperatuursensor is niet representatief voor de kamer."
	case in.Indoor == nil:
		return "Geen actuele kamertemperatuur."
	case len(in.Outdoor) != len(in.Starts):
		return "Geen buitentemperatuur bekend."
	case len(in.Starts) == 0:
		return "De periode is te kort."
	}
	for _, s := range in.Plan {
		for _, u := range s.On {
			if sm, ok := m.source(u.Source, u.Mode); !ok || !sm.usable() {
				return fmt.Sprintf("De reactie van de bron %s is nog niet bekend.", u.Source)
			}
		}
	}
	return ""
}

// Predict runs the plan of in through the model (pure: the same inputs
// give the same prediction, bit for bit).
func Predict(in Inputs) Prediction {
	if reason := gate(in); reason != "" {
		return blocked(in, reason)
	}
	plan := in.Plan
	if len(plan) != len(in.Starts) {
		plan = in.WithPlan(nil).Plan
	}
	p := runScenarios(scenarioIn{model: in.Model, t0: in.Indoor.Value, asOf: in.AsOf, steps: plan, states: in.States,
		outdoor: in.Outdoor, outErr: in.OutdoorErr})
	out := Prediction{ZoneID: in.ZoneID, AsOf: in.AsOf, Until: in.Until, Path: p, Gate: GateOK, KWhStart: in.AsOf.Truncate(Step)}
	out.Show = make([]bool, len(p.Ends))
	for i, e := range p.Ends {
		out.Show[i] = in.Model.showAt(e.Sub(in.AsOf))
	}
	if kwh, total := known(p.KWh); kwh != nil {
		out.KWh, out.TotalKWh = kwh, fptr(round(total, 4))
	}
	out.KWhConservative, _ = known(p.ConservativeKWh)
	out.KWhFavourable, _ = known(p.FavourableKWh)
	return out
}

// known is an energy vector with its total; nil when a quarter is unknown.
func known(qs []*float64) ([]float64, float64) {
	out, total := make([]float64, len(qs)), 0.0
	for i, q := range qs {
		if q == nil {
			return nil, 0
		}
		out[i] = *q
		total += *q
	}
	return out, total
}

// showAt reports whether the backtest allows the model curve at a lead
// time (the first horizon at or after it).
func (m Model) showAt(lead time.Duration) bool {
	for _, h := range m.Horizons {
		if time.Duration(h.Hours)*time.Hour >= lead {
			return h.Show
		}
	}
	return false
}

// Target is a comfort target of the schedule: TargetC from At until Until
// (the next schedule point).
type Target struct {
	At      time.Time `json:"at"`
	Until   time.Time `json:"until"`
	TargetC float64   `json:"target_c"`
}

// Targets are the comfort targets that start in [from, to), outside the
// away periods, in loc.
func Targets(c Comfort, from, to time.Time, loc *time.Location) []Target {
	type point struct {
		at time.Time
		c  float64
	}
	var pts []point
	day := time.Date(from.In(loc).Year(), from.In(loc).Month(), from.In(loc).Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -1)
	for ; day.Before(to.AddDate(0, 0, 8)); day = day.AddDate(0, 0, 1) {
		wd := int(day.Weekday())
		if wd == 0 {
			wd = 7
		}
		for _, p := range c.Schedule {
			if !slices.Contains(p.Days, wd) {
				continue
			}
			mins, err := clockMinutes(p.At)
			if err != nil {
				continue
			}
			at := time.Date(day.Year(), day.Month(), day.Day(), mins/60, mins%60, 0, 0, loc)
			pts = append(pts, point{at, p.TargetC})
		}
	}
	slices.SortFunc(pts, func(a, b point) int { return a.at.Compare(b.at) })
	var out []Target
	for i, p := range pts {
		if p.at.Before(from) || !p.at.Before(to) {
			continue
		}
		until := p.at.Add(24 * time.Hour)
		for _, q := range pts[i+1:] {
			if q.at.After(p.at) {
				until = q.at
				break
			}
		}
		away := false
		for _, a := range c.Away {
			if !p.at.Before(a.From) && p.at.Before(a.To) {
				away = true
			}
		}
		if !away {
			out = append(out, Target{At: p.at, Until: until, TargetC: p.c})
		}
	}
	return out
}

// ComfortTarget reports whether a schedule temperature is a comfort target
// to reach: one at or below the night minimum or MinTargetC is an "off"
// point (the schedule only stops heating there), never a target to heat
// for, advise on or judge a forecast by.
func ComfortTarget(targetC float64, nightMinC *float64) bool {
	return targetC > MinTargetC && (nightMinC == nil || targetC > *nightMinC)
}

// MaxLead is the longest a reference start is moved ahead of a target.
const MaxLead = 6 * time.Hour

// ReferencePlan is the plan the user would follow without advice (§5.5):
// every source keeps the state it has at AsOf; for each comfort target the
// prognosis could miss, the zone's first heating source switches on at
// the latest start that still reaches the target (median scenario) and
// holds it until the next schedule point. Pure.
func ReferencePlan(in Inputs, c Comfort, sources []Source, loc *time.Location) []PlanStep {
	plan := planAtState(in.Model, in.States, in.Starts)
	if gate(in.WithPlan(plan)) != "" {
		return plan
	}
	var heat *SourceModel
	for _, src := range sources {
		if sm, ok := in.Model.source(src.Key(), ModeHeat); ok && sm.usable() {
			heat = &sm
			break
		}
	}
	if heat == nil || len(in.Starts) == 0 {
		return plan
	}
	for _, t := range Targets(c, in.AsOf, in.Until, loc) {
		if !ComfortTarget(t.TargetC, c.NightMinC) {
			continue
		}
		target := t.TargetC
		sp := fptr(target)
		// not reachable in time: the user would start as early as possible
		at, _ := LatestStart(in.WithPlan(plan), PlanUse{Source: heat.Key, Mode: ModeHeat, Setpoint: sp}, t.At, target-c.BandC)
		if at == nil {
			continue
		}
		for i, s := range in.Starts {
			if !s.Before(*at) && s.Before(t.Until) {
				plan[i].On = withUse(plan[i].On, PlanUse{Source: heat.Key, Mode: ModeHeat, Setpoint: sp})
			}
		}
	}
	return plan
}

func withUse(on []PlanUse, u PlanUse) []PlanUse {
	out := []PlanUse{}
	for _, x := range on {
		if x.Source != u.Source {
			out = append(out, x)
		}
	}
	return append(out, u)
}

// LatestStart is the latest step start from which switching use on (until
// at) makes the median scenario reach min at at, given the plan of in.
// nil: not needed (the plan reaches it already) or no prediction; reached
// false: not reachable within MaxLead (or from AsOf), start is then the
// earliest start tried. Pure; K8 uses it for "latest start" strategies.
func LatestStart(in Inputs, use PlanUse, at time.Time, min float64) (start *time.Time, reached bool) {
	idx := -1
	for i, e := range in.Ends {
		if !e.Before(at) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, false
	}
	reach := func(p Prediction) bool { return p.Gate == GateOK && p.Path.Median[idx] >= min }
	if base := Predict(in); base.Gate != GateOK || reach(base) {
		return nil, base.Gate == GateOK
	}
	var earliest *time.Time
	for j := idx; j >= 0 && at.Sub(in.Starts[j]) <= MaxLead; j-- {
		plan := slices.Clone(in.Plan)
		for i := j; i <= idx; i++ {
			plan[i].On = withUse(plan[i].On, use)
		}
		t := in.Starts[j]
		earliest = &t
		if reach(Predict(in.WithPlan(plan))) {
			return &t, true
		}
	}
	return earliest, false
}

// hash identifies the inputs of a recorded forecast apart from the moment:
// the same room temperature (0.1 °C), states, revisions and plan (relative
// to AsOf) give the same hash, so they are recorded once.
func (in Inputs) hash(kind, strategy string) string {
	type use struct {
		Min  int64
		Uses []PlanUse
	}
	var plan []use
	for _, s := range in.Plan {
		if len(s.On) > 0 {
			plan = append(plan, use{int64(s.At.Sub(in.AsOf) / time.Minute), s.On})
		}
	}
	var indoor *float64
	if in.Indoor != nil {
		indoor = fptr(round(in.Indoor.Value, 1))
	}
	states := make([]string, 0, len(in.States))
	for _, s := range in.States {
		states = append(states, fmt.Sprintf("%s/%s/%v/%v", s.Key, s.Mode, s.Known, s.On))
	}
	raw := marshal(struct {
		Zone, Kind, Strategy string
		Indoor               *float64
		States               []string
		Weather              *int64
		Profile              int64
		Config               int64
		Price                string
		Plan                 []use
		Hours                int64
	}{in.ZoneID, kind, strategy, indoor, states, in.Weather.Revision, in.ProfileRevision, in.ConfigRevision, in.PriceRevision, plan,
		int64(in.Until.Sub(in.AsOf) / time.Hour)})
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
