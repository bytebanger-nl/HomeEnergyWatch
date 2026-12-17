package advice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/thermal"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// Climate is the port of the advice to the thermal zones (*thermal.Service):
// the zones with the state of their published profile, the as-of
// prognosis of a plan and its recording (R4). The advice never switches a
// device: it gets no Manager, no plugin controls and no rule engine.
type Climate interface {
	Zones(ctx context.Context) ([]thermal.ZoneView, error)
	Forecast(ctx context.Context, zoneID string, asOf, until time.Time, plan func(thermal.Inputs) []thermal.PlanStep, priceRevision string) (thermal.Prediction, thermal.Inputs, error)
	Record(ctx context.Context, kind, strategy string, p thermal.Prediction, in thermal.Inputs, v thermal.Verdict) (int64, bool, error)
}

// Thresholds of the climate advice (§5.5, §8; start values, revised by
// the prospective validation).
const (
	// ClimateMinSaving: an advice is firm only when its expected advantage
	// in the conservative scenario is at least the larger of this and the
	// user's threshold, and at least ClimateMinShare of the reference's
	// cost in that scenario.
	ClimateMinSaving = 0.10
	ClimateMinShare  = 0.10
	// GoalTolC: a strategy reaches the comfort target when it is at most
	// this far below it (above it when cooling) at the target time.
	GoalTolC = 0.3
	// EndTolC: strategies that end further apart than this are settled:
	// the shortfall of the colder one is priced as the energy to make it
	// up (kWh per °C), or the strategy gets no advantage.
	EndTolC = 0.2
	// ClimateHorizon is the horizon of the climate prognosis and the
	// strategies.
	ClimateHorizon = thermal.PrognosisHorizon
)

// Gates of a climate advice: firm (the conservative scenario reaches the
// target and keeps the advantage), indicative (only the median does), or
// none (no saving advice; the prognosis is still shown, R1).
const (
	ClimateFirm       = "firm"
	ClimateIndicative = "indicative"
	ClimateNone       = "none"
)

// Reason codes of a climate advice without a firm advice.
const (
	ClimateReasonOK          = ""
	ClimateReasonNoPrognosis = "no_prognosis"   // the profile, the sensor or the room temperature do not allow a prognosis
	ClimateReasonStale       = "forecast_stale" // no fresh weather forecast over the horizon
	ClimateReasonNoTarget    = "no_target"      // no comfort target in the horizon that needs heating
	ClimateReasonNoSource    = "no_source"      // no source whose response is known
	ClimateReasonNoEnergy    = "no_energy"      // the energy of the source is not known: no amount
	ClimateReasonPrices      = "prices_unknown" // a quarter hour with energy has no known price
	ClimateReasonNoFlex      = "no_flex"        // no flexibility to start earlier or later
	ClimateReasonNoAdvantage = "no_advantage"   // no strategy is cheaper enough
	ClimateReasonUncertain   = "uncertain"      // only the median scenario holds: indicative
	ClimateReasonCoupled     = "coupled"        // a coupled zone: at most indicative
	ClimateReasonConditional = "conditional"    // the cost rests on feed-in not known yet: at most indicative
	ClimateReasonAfterrun    = "afterrun"       // an after-run falls while another source is on, never observed: at most indicative
	ClimateReasonSensor      = "sensor"         // the zone's sensor is not representative for the room (return air): no prognosis
	ClimateReasonError       = "error"
)

// Strategy names.
const (
	StrategyReference = "reference"
	StrategyEarlier   = "earlier"
	StrategyLater     = "later"
	StrategyPause     = "pause"
	StrategyPrecool   = "precool"
	StrategyCV        = "cv"
)

// Scenarios holds a value per scenario (nil: not known).
type Scenarios struct {
	Median       *float64 `json:"median"`
	Conservative *float64 `json:"conservative"`
	Favourable   *float64 `json:"favourable"`
}

// ClimateStrategy is one strategy of a zone over the comparison window:
// its plan, the temperature at the target and at the window's end per
// scenario, its energy (with the settled shortfall of a colder end) and
// its expected cost through costs.PriceSet.Run. Amounts are expected,
// never a saving: an alternative that is not carried out has no measured
// cost (R4).
type ClimateStrategy struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Source string `json:"source"`
	Mode   string `json:"mode"`
	// Start is when the source switches on for the target (nil: it does
	// not switch on, or it was already on); ActAt when the user acts.
	Start *time.Time `json:"start"`
	ActAt *time.Time `json:"act_at"`
	// Compared: the strategy could be priced and compared; otherwise
	// Reason says why not (e.g. the CV's gas is not measured).
	Compared  bool               `json:"compared"`
	Reason    string             `json:"reason,omitempty"`
	Gate      string             `json:"gate"`
	Intervals []thermal.Interval `json:"intervals"`
	AtTargetC Scenarios          `json:"at_target_c"`
	EndC      Scenarios          `json:"end_c"`
	// MinC is the lowest temperature before the target (median and
	// conservative), for the night minimum of a pause.
	MinC Scenarios `json:"min_c"`
	// ReachesTarget per scenario (median, conservative).
	ReachesMedian       bool `json:"reaches_median"`
	ReachesConservative bool `json:"reaches_conservative"`
	// SettledKWh is the energy added for a colder end state (0: none).
	SettledKWh        Scenarios `json:"settled_kwh"`
	ExpectedKWh       Scenarios `json:"expected_kwh"`
	ExpectedCost      Scenarios `json:"expected_cost"`
	ExpectedAdvantage Scenarios `json:"expected_advantage"`
	// Conditional: the cost rests on feed-in not known yet (as the
	// appliance advice); Netted: part is netted against feed-in.
	Conditional bool `json:"conditional"`
	Netted      bool `json:"netted"`
	// EnergyOrigin is where the energy (and so the cost) rests on:
	// thermal.ValueLearned, or ValueManual/ValuePinned for the user's own
	// value (an assumption); "" without energy.
	EnergyOrigin string `json:"energy_origin,omitempty"`
	// KWhStart and KWh: the median energy per quarter hour of the window.
	KWhStart time.Time `json:"kwh_start"`
	KWh      []float64 `json:"kwh"`
	// Path is the prognosis of the strategy (reference and advice only).
	Path *thermal.Path `json:"path,omitempty"`

	pred thermal.Prediction
	plan []thermal.PlanStep
}

// ClimatePoint is the expected room temperature at a moment per scenario.
type ClimatePoint struct {
	At           time.Time `json:"at"`
	Median       float64   `json:"median"`
	Conservative float64   `json:"conservative"`
	Favourable   float64   `json:"favourable"`
}

// ClimateWarmUp is the expected warm-up to the next target.
type ClimateWarmUp struct {
	Minutes  int     `json:"minutes"`
	FromC    float64 `json:"from_c"`
	ToC      float64 `json:"to_c"`
	Source   string  `json:"source"`
	Episodes int     `json:"episodes"`
}

// ClimatePrognosis is the prognosis of a zone with its own schedule (R1),
// also without a saving advice: every part that is not reliable enough is
// nil with its reason ("onbekend"), never an estimated number.
type ClimatePrognosis struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	// Path is the reference plan's prognosis; Show per step whether the
	// model curve may be shown there (§8).
	Path *thermal.Path `json:"path"`
	Show []bool        `json:"show"`
	// AtTarget is the expected temperature at the next target.
	AtTarget       *ClimatePoint  `json:"at_target"`
	AtTargetReason string         `json:"at_target_reason,omitempty"`
	WarmUp         *ClimateWarmUp `json:"warm_up"`
	WarmUpReason   string         `json:"warm_up_reason,omitempty"`
	ExpectedKWh    *float64       `json:"expected_kwh"`
	EnergyReason   string         `json:"energy_reason,omitempty"`
	// EnergyOrigin: as ClimateStrategy.EnergyOrigin, for the energy and the
	// cost of the prognosis.
	EnergyOrigin string   `json:"energy_origin,omitempty"`
	ExpectedCost *float64 `json:"expected_cost"`
	CostReason   string   `json:"cost_reason,omitempty"`
	Conditional  bool     `json:"conditional"`
}

// ClimatePrice is the all-in price of one more kWh in a quarter hour of
// the window (nil: not known), for the price panel.
type ClimatePrice struct {
	Forecast  bool      `json:"forecast,omitempty"`
	Start     time.Time `json:"start"`
	EURPerKWh *float64  `json:"eur_per_kwh"`
}

// ClimateLearning is how far the zone's profile is.
type ClimateLearning struct {
	Status   string             `json:"status"`
	Progress []thermal.Progress `json:"progress"`
	Counts   thermal.Counts     `json:"counts"`
}

// ClimateAdvice is the climate advice of one zone: the prognosis with the
// own schedule (always, as far as reliable), the reference and the
// alternatives over one window with an equal end state, the gate and its
// reason, and the revisions of weather, profile and prices it rests on.
type ClimateAdvice struct {
	Forecast   bool      `json:"forecast,omitempty"`
	ZoneID     string    `json:"zone_id"`
	Zone       string    `json:"zone"`
	Gate       string    `json:"gate"`
	ReasonCode string    `json:"reason_code"`
	Reason     string    `json:"reason"`
	ValidUntil time.Time `json:"valid_until"`
	Notify     bool      `json:"notify"`
	// ForecastID is the recorded prognosis, AdviceForecastID the recorded
	// advised strategy (nil: not recorded).
	ForecastID       *int64 `json:"forecast_id"`
	AdviceForecastID *int64 `json:"advice_forecast_id"`
	// Weather is the forecast revision used; WeatherFresh whether it is
	// fresh and covers the horizon (no fresh forecast: no saving advice).
	Weather         thermal.WeatherRef `json:"weather"`
	WeatherFresh    bool               `json:"weather_fresh"`
	OutdoorSource   string             `json:"outdoor_source"`
	ProfileRevision int64              `json:"profile_revision"`
	PriceRevision   string             `json:"price_revision"`
	Target          *thermal.Target    `json:"target"`
	BandC           float64            `json:"band_c"`
	WindowFrom      time.Time          `json:"window_from"`
	WindowTo        time.Time          `json:"window_to"`
	Prognosis       ClimatePrognosis   `json:"prognosis"`
	Reference       *ClimateStrategy   `json:"reference"`
	Advice          *ClimateStrategy   `json:"advice"`
	Alternatives    []ClimateStrategy  `json:"alternatives"`
	Prices          []ClimatePrice     `json:"prices"`
	Explanation     []string           `json:"explanation"`
	Learning        ClimateLearning    `json:"learning"`
	// Sensor is the zone's sensor as the profile judged it (one rule for
	// every surface): its class and whether it is representative for the
	// room; a non-representative one blocks the prognosis (ReasonCode
	// ClimateReasonSensor).
	Sensor ClimateSensor `json:"sensor"`
}

// ClimateSensor is the sensor class (thermal.SensorRoom,
// thermal.SensorReturnAir, ...; "" while no profile judged it) and whether
// it is representative for the room.
type ClimateSensor struct {
	Class          string `json:"class"`
	Representative bool   `json:"representative"`
}

// sensorReason says why a non-representative sensor allows no prognosis.
func sensorReason(class string) string {
	if class == thermal.SensorReturnAir {
		return "De temperatuur komt van de retourlucht van het apparaat en is niet representatief voor de kamer; koppel een kamersensor."
	}
	return "De temperatuursensor is niet representatief voor de kamer; koppel een kamersensor."
}

// sensorBlocks reports whether the model's sensor blocks a prognosis (as
// thermal's gate).
func sensorBlocks(m thermal.Model) bool { return !m.Representative && m.SensorClass != "" }

// climateAdvice builds the climate advice of every zone at now from the
// build's price set: one as-of prognosis per zone (one history read), the
// strategies on the same frozen inputs (pure), and the recording of what is
// shown.
func climateAdvice(ctx context.Context, env Env, set Settings, prices costs.PriceSet, now time.Time, loc *time.Location) ([]ClimateAdvice, error) {
	c := env.Climate
	zones, err := c.Zones(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ClimateAdvice, 0, len(zones))
	if len(zones) == 0 {
		return out, nil
	}
	asOf := now.Truncate(time.Second)
	until := asOf.Add(ClimateHorizon)
	priceRev := priceRevision(prices, asOf.Truncate(costs.SlotStep), until, set.Meter, set.ImportOnly)
	minSaving := math.Max(ClimateMinSaving, set.DefaultSaving())
	for _, z := range zones {
		ref, in, err := c.Forecast(ctx, z.Config.ID, asOf, until, nil, priceRev)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			out = append(out, ClimateAdvice{ZoneID: z.Config.ID, Zone: z.Config.Name, Gate: ClimateNone, ReasonCode: ClimateReasonError,
				Reason: "De klimaatprognose kon niet worden berekend.", ValidUntil: asOf.Add(costs.SlotStep), Alternatives: []ClimateStrategy{},
				Prices: []ClimatePrice{}, Explanation: []string{}, Learning: learningOf(z), Notify: z.Config.Comfort.Notify})
			continue
		}
		in.PriceRevision = priceRev
		ca := decideClimate(z, ref, in, prices, minSaving, now, loc)
		if err := record(ctx, c, &ca, in); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// the advice stands; only its record (for judging it later) is missing
			env.log().Warn("klimaatprognose niet vastgelegd", "zone", z.Config.ID, "err", err)
		}
		out = append(out, ca)
	}
	return out, nil
}

// record stores the shown prognosis and the advised strategy (R4) and
// sets their ids.
func record(ctx context.Context, c Climate, ca *ClimateAdvice, in thermal.Inputs) error {
	if ref := ca.Reference; ref != nil && ref.pred.Gate == thermal.GateOK {
		id, _, err := c.Record(ctx, thermal.KindPrognosis, "", ref.pred, in.WithPlan(ref.plan),
			thermal.Verdict{ExpectedCost: ca.Prognosis.ExpectedCost, Gate: ca.Gate, Reason: ca.Reason})
		if err != nil {
			return err
		}
		if id > 0 {
			ca.ForecastID = &id
		}
	}
	if a := ca.Advice; a != nil {
		id, _, err := c.Record(ctx, thermal.KindStrategy, a.Name, a.pred, in.WithPlan(a.plan),
			thermal.Verdict{ExpectedCost: a.ExpectedCost.Median, Gate: ca.Gate, Reason: ca.Reason})
		if err != nil {
			return err
		}
		if id > 0 {
			ca.AdviceForecastID = &id
		}
	}
	return nil
}

// priceRevision identifies the prices of a horizon: the meter, the
// import-only statement and every quarter's price, known flag and
// contract.
func priceRevision(prices costs.PriceSet, from, to time.Time, meter string, importOnly bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%v", meter, importOnly)
	for _, q := range prices.Quarters() {
		if q.Start.Before(from) || !q.Start.Before(to) {
			continue
		}
		fmt.Fprintf(&b, "|%d:%d:%v:%v:%.6f", q.Start.Unix(), q.ContractID, q.Known, q.Forecast, q.EURPerKWh)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}

func learningOf(z thermal.ZoneView) ClimateLearning {
	l := ClimateLearning{Status: z.Status, Progress: z.Progress, Counts: z.Counts}
	if l.Progress == nil {
		l.Progress = []thermal.Progress{}
	}
	return l
}

// heatSource is the zone's source a strategy uses: the first of the
// configuration whose response in mode is known.
func heatSource(z thermal.ZoneView, m thermal.Model, mode string) (thermal.SourceModel, bool) {
	for _, src := range z.Config.Sources {
		for _, sm := range m.Sources {
			if sm.Key == src.Key() && sm.Mode == mode && sm.Rise[1] != nil {
				return sm, true
			}
		}
	}
	return thermal.SourceModel{}, false
}

// sourceName is the Dutch name of a source kind.
func sourceName(kind string) string {
	switch kind {
	case thermal.SourceAirco:
		return "airco"
	case thermal.SourceRadiator:
		return "radiator"
	case thermal.SourceCV:
		return "CV"
	}
	return kind
}

func useOf(s thermal.PlanStep, key, mode string) (thermal.PlanUse, bool) {
	for _, u := range s.On {
		if u.Source == key && u.Mode == mode {
			return u, true
		}
	}
	return thermal.PlanUse{}, false
}

func clonePlan(p []thermal.PlanStep) []thermal.PlanStep {
	out := make([]thermal.PlanStep, len(p))
	for i, s := range p {
		out[i] = thermal.PlanStep{At: s.At, On: slices.Clone(s.On)}
	}
	return out
}

func setUse(s *thermal.PlanStep, u thermal.PlanUse) {
	dropUse(s, u.Source)
	s.On = append(s.On, u)
}

func dropUse(s *thermal.PlanStep, key string) {
	s.On = slices.DeleteFunc(slices.Clone(s.On), func(x thermal.PlanUse) bool { return x.Source == key })
}

// intervalsOf describes a plan as the periods each source is on.
func intervalsOf(plan []thermal.PlanStep, ends []time.Time) []thermal.Interval {
	out := []thermal.Interval{}
	open := map[string]int{}
	for i, s := range plan {
		seen := map[string]bool{}
		for _, u := range s.On {
			k := u.Source + "/" + u.Mode
			seen[k] = true
			if j, ok := open[k]; ok && out[j].To.Equal(s.At) && sameSetpoint(out[j].Setpoint, u.Setpoint) {
				out[j].To = ends[i]
				continue
			}
			open[k] = len(out)
			out = append(out, thermal.Interval{Source: u.Source, Mode: u.Mode, Setpoint: u.Setpoint, From: s.At, To: ends[i]})
		}
		for k := range open {
			if !seen[k] {
				delete(open, k)
			}
		}
	}
	return out
}

func sameSetpoint(a, b *float64) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// runCost is a strategy's energy priced through costs: electricity with
// PriceSet.Run (netting, conditional, unknown prices), gas with
// PriceSet.Gas (house level). No second price formula.
type runCost struct {
	EUR                        float64
	Known, Conditional, Netted bool
}

// priceRun prices kwh (and m3 of gas) per quarter hour from start.
func priceRun(prices costs.PriceSet, start time.Time, kwh, m3 []float64) runCost {
	rc := runCost{Known: true}
	if len(kwh) > 0 {
		r, ok := prices.Run(start, kwh)
		if !ok {
			return runCost{}
		}
		rc = runCost{EUR: r.EUR, Known: r.Known, Conditional: r.Conditional, Netted: r.Netted}
	}
	for j, m := range m3 {
		if m == 0 {
			continue
		}
		g, ok := prices.Gas(start.Add(time.Duration(j) * costs.SlotStep))
		if !ok {
			rc.Known = false
			continue
		}
		rc.EUR += m * g
	}
	return rc
}

func fp(v float64) *float64 { return &v }

func r2(v float64) float64 { return math.Round(v*100) / 100 }
func r3(v float64) float64 { return math.Round(v*1000) / 1000 }

// window is the comparison of one zone: the frozen inputs, the comfort
// target, the step of the target and the steps the window covers.
type window struct {
	in      thermal.Inputs
	prices  costs.PriceSet
	target  *thermal.Target
	idx     int // step whose end is the target time (-1: none)
	n       int // steps in the window
	cooling bool
	limitC  float64 // the comfort limit at idx: target - tol (heat), max + tol (cool)
	source  thermal.SourceModel
	night   *float64
}

// better reports whether a is on the comfortable side of b.
func (w window) better(a, b float64) bool {
	if w.cooling {
		return a <= b
	}
	return a >= b
}

// ends are a prediction's temperatures at the end of the window per
// scenario (median, conservative, favourable), shown or not (internal).
func (w window) ends(p thermal.Prediction) [3]*float64 {
	last := w.n - 1
	paths := [3][]float64{p.Path.Median, p.Path.Conservative, p.Path.Favourable}
	var out [3]*float64
	for k, path := range paths {
		if last >= 0 && last < len(path) {
			out[k] = fp(path[last])
		}
	}
	return out
}

// scenarios sets the temperatures of st from p per scenario where the
// curve is shown (hidden: nil and not reaching).
func (w window) scenarios(st *ClimateStrategy, p thermal.Prediction) *ClimateStrategy {
	last := w.n - 1
	paths := [3][]float64{p.Path.Median, p.Path.Conservative, p.Path.Favourable}
	shown := func(i int) bool { return i >= 0 && i < len(p.Show) && p.Show[i] }
	vals := func(i int) Scenarios {
		if !shown(i) {
			return Scenarios{} // the model is not shown there: unknown
		}
		return Scenarios{fp(paths[0][i]), fp(paths[1][i]), fp(paths[2][i])}
	}
	st.EndC = vals(last)
	if shown(w.idx) {
		st.AtTargetC = vals(w.idx)
		st.ReachesMedian = w.better(paths[0][w.idx], w.limitC)
		st.ReachesConservative = w.better(paths[1][w.idx], w.limitC)
		// the lowest before the target: unknown when a step of it is hidden
		lo := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
		all := true
		for i := 0; i <= w.idx; i++ {
			all = all && shown(i)
			for k := range 3 {
				lo[k] = math.Min(lo[k], paths[k][i])
			}
		}
		if all {
			st.MinC = Scenarios{fp(lo[0]), fp(lo[1]), fp(lo[2])}
		}
	}
	return st
}

// evaluate predicts and prices one plan over the window.
func (w window) evaluate(name, label string, plan []thermal.PlanStep) ClimateStrategy {
	in := w.in.WithPlan(plan)
	p := thermal.Predict(in)
	st := ClimateStrategy{Name: name, Label: label, Source: w.source.Key, Mode: w.source.Mode, pred: p, plan: in.Plan,
		Intervals: intervalsOf(in.Plan, in.Ends), KWhStart: p.KWhStart, KWh: []float64{}}
	if p.Gate != thermal.GateOK {
		st.Reason = p.GateReason
		return st
	}
	w.scenarios(&st, p)
	if p.KWh != nil {
		st.KWh = slices.Clone(p.KWh[:w.n])
		st.EnergyOrigin = w.source.EnergyOrigin()
	}
	return st
}

// price settles the end state of st against the reference and prices both
// per scenario: a strategy that ends less comfortable than the reference
// by more than EndTolC gets the energy to make the difference up (kWh per
// °C of its source) in its last quarter hour; without that number it is
// not compared. Compared is set when every scenario could be priced. The
// end states are the internal path values: the API hides temperatures
// where the curve is not shown (EndC), but energy and cost stay known.
func (w window) price(st, ref *ClimateStrategy) {
	vectors := [3][]float64{st.pred.KWh, st.pred.KWhConservative, st.pred.KWhFavourable}
	ends := w.ends(st.pred)
	var refEnds [3]*float64
	if ref != nil {
		refEnds = w.ends(ref.pred)
	}
	var kwh, settled, cost [3]*float64
	known, conditional, netted := true, false, false
	for k := range 3 {
		if vectors[k] == nil || ends[k] == nil {
			known = false
			continue
		}
		vec := slices.Clone(vectors[k][:w.n])
		extra := 0.0
		if refEnds[k] != nil {
			short := *refEnds[k] - *ends[k]
			if w.cooling {
				short = -short
			}
			if short > EndTolC {
				if w.source.KWhPerC == nil {
					st.Reason = "Eindigt minder warm dan de referentie en de energie om dat in te halen is onbekend."
					known = false
					continue
				}
				extra = short * *w.source.KWhPerC
				vec[len(vec)-1] += extra
			}
		}
		total := 0.0
		for _, x := range vec {
			total += x
		}
		kwh[k], settled[k] = fp(r3(total)), fp(r3(extra))
		rc := priceRun(w.prices, st.pred.KWhStart, vec, nil)
		if !rc.Known {
			known = false
			continue
		}
		cost[k] = fp(r2(rc.EUR))
		conditional = conditional || rc.Conditional
		netted = netted || rc.Netted
	}
	st.ExpectedKWh = Scenarios{kwh[0], kwh[1], kwh[2]}
	st.SettledKWh = Scenarios{settled[0], settled[1], settled[2]}
	st.ExpectedCost = Scenarios{cost[0], cost[1], cost[2]}
	st.Conditional, st.Netted = conditional, netted
	st.Compared = known
	if !known && st.Reason == "" {
		st.Reason = "Niet vergeleken: energie of prijs niet bekend voor alle kwartieren."
	}
	if ref != nil && known {
		adv := func(a, b *float64) *float64 {
			if a == nil || b == nil {
				return nil
			}
			return fp(r2(*a - *b))
		}
		st.ExpectedAdvantage = Scenarios{adv(ref.ExpectedCost.Median, cost[0]), adv(ref.ExpectedCost.Conservative, cost[1]),
			adv(ref.ExpectedCost.Favourable, cost[2])}
	}
}

// worth reports whether an advantage clears the thresholds against the
// reference's cost in the same scenario.
func worth(adv, refCost *float64, minSaving float64) bool {
	return adv != nil && refCost != nil && *adv >= minSaving && *adv >= ClimateMinShare*math.Abs(*refCost)
}

// gateOf decides a compared alternative: firm when the conservative
// scenario reaches the target (and keeps the night minimum) and keeps the
// advantage, indicative when only the median does. A conditional cost
// (feed-in not known yet), a coupled zone or a path with an after-run
// next to another source on (never observed) is at most indicative.
func (w window) gateOf(st *ClimateStrategy, ref *ClimateStrategy, minSaving float64, firmAllowed bool) string {
	if !st.Compared {
		return ClimateNone
	}
	nightOK := func(v *float64) bool {
		return w.night == nil || st.Name != StrategyPause || (v != nil && *v >= *w.night)
	}
	overlap := st.pred.Path.AfterrunOverlap || ref.pred.Path.AfterrunOverlap
	if firmAllowed && !overlap && !st.Conditional && !ref.Conditional && st.ReachesConservative && nightOK(st.MinC.Conservative) &&
		worth(st.ExpectedAdvantage.Conservative, ref.ExpectedCost.Conservative, minSaving) {
		return ClimateFirm
	}
	if st.ReachesMedian && nightOK(st.MinC.Median) && worth(st.ExpectedAdvantage.Median, ref.ExpectedCost.Median, minSaving) {
		return ClimateIndicative
	}
	return ClimateNone
}

// decideClimate decides one zone from its reference prognosis and the
// frozen inputs (pure: every strategy runs on in through thermal.Predict
// and is priced from prices).
func decideClimate(z thermal.ZoneView, ref thermal.Prediction, in thermal.Inputs, prices costs.PriceSet, minSaving float64, now time.Time, loc *time.Location) ClimateAdvice {
	c := z.Config.Comfort
	ca := ClimateAdvice{ZoneID: z.Config.ID, Zone: z.Config.Name, Gate: ClimateNone, Weather: in.Weather, OutdoorSource: in.OutdoorSource,
		ProfileRevision: in.ProfileRevision, PriceRevision: in.PriceRevision, BandC: c.BandC, WindowFrom: in.AsOf, WindowTo: in.Until,
		Alternatives: []ClimateStrategy{}, Prices: []ClimatePrice{}, Explanation: []string{}, Learning: learningOf(z), Notify: c.Notify,
		ValidUntil: in.Until}
	ca.WeatherFresh = in.Weather.IssuedAt != nil && now.Sub(*in.Weather.IssuedAt) <= weather.FreshFor && in.OutdoorSource == thermal.OutdoorForecast
	if in.Weather.IssuedAt != nil {
		if v := in.Weather.IssuedAt.Add(weather.FreshFor); v.Before(ca.ValidUntil) && v.After(now) {
			ca.ValidUntil = v
		}
	}
	none := func(code, reason string) ClimateAdvice {
		ca.Gate, ca.ReasonCode, ca.Reason = ClimateNone, code, reason
		return ca
	}
	ca.Sensor = ClimateSensor{Class: in.Model.SensorClass, Representative: in.Model.Representative}
	if ref.Gate != thermal.GateOK {
		ca.Prognosis = ClimatePrognosis{Reason: ref.GateReason, Show: []bool{}}
		if sensorBlocks(in.Model) {
			// the sensor decides, whatever else is still missing
			ca.Prognosis.Reason = sensorReason(in.Model.SensorClass)
			return none(ClimateReasonSensor, ca.Prognosis.Reason)
		}
		return none(ClimateReasonNoPrognosis, ref.GateReason)
	}

	w := window{in: in.WithPlan(in.Plan), prices: prices, idx: -1, n: len(in.Starts), night: c.NightMinC}
	heat, hasHeat := heatSource(z, in.Model, thermal.ModeHeat)
	cool, hasCool := heatSource(z, in.Model, thermal.ModeCool)
	// the comfort target: the first the reference heats for, else the first
	stepOf := func(at time.Time) int {
		for i, e := range in.Ends {
			if !e.Before(at) {
				return i
			}
		}
		return -1
	}
	for _, t := range thermal.Targets(c, in.AsOf, in.Until, loc) {
		i := stepOf(t.At)
		if i < 0 || !thermal.ComfortTarget(t.TargetC, c.NightMinC) {
			continue // an "off" point is no target
		}
		heats := false
		if hasHeat {
			_, heats = useOf(in.Plan[i], heat.Key, thermal.ModeHeat)
		}
		if w.target == nil || heats {
			t := t
			w.target, w.idx = &t, i
		}
		if heats {
			break
		}
	}
	if w.target != nil {
		ca.Target = w.target
		for i, e := range in.Ends {
			if e.After(w.target.Until) {
				break
			}
			w.n = i + 1
		}
		w.limitC = w.target.TargetC - GoalTolC
	}
	if hasHeat {
		w.source = heat
	}
	refPlan := clonePlan(in.Plan)

	// cooling: no heating target to work for, a cooling source and a
	// maximum: the reference cools from the step it would get too warm
	if (w.target == nil || !hasHeat) && hasCool && c.CoolMaxC != nil {
		limit := *c.CoolMaxC
		first := -1
		for i, v := range ref.Path.Median {
			if v > limit {
				first = i
				break
			}
		}
		if first >= 0 {
			w.cooling, w.source, w.idx, w.n, w.target = true, cool, first, len(in.Starts), nil
			w.limitC = limit + GoalTolC
			for i := max(0, first-1); i < len(refPlan); i++ {
				setUse(&refPlan[i], thermal.PlanUse{Source: cool.Key, Mode: thermal.ModeCool, Setpoint: fp(limit)})
			}
		}
	}
	ca.WindowTo = in.Ends[w.n-1]

	reference := w.evaluate(StrategyReference, "Referentie: je eigen schema", refPlan)
	if w.target != nil {
		reference.Label = "Referentie: op tijd voor " + w.target.At.In(loc).Format("15:04")
	}
	if w.cooling {
		reference.Label = "Referentie: koelen zodra het te warm wordt"
	}
	w.price(&reference, nil)
	reference.Gate = ClimateNone
	p := reference.pred.Path
	reference.Path = &p
	ca.Reference = &reference
	for _, q := range prices.Quarters() {
		if q.Start.Before(in.AsOf.Truncate(costs.SlotStep)) || !q.Start.Before(ca.WindowTo) {
			continue
		}
		ca.Forecast = ca.Forecast || q.Forecast
		cp := ClimatePrice{Start: q.Start, Forecast: q.Forecast}
		if q.Known {
			cp.EURPerKWh = fp(math.Round(q.ImportEUR*10000) / 10000)
		}
		ca.Prices = append(ca.Prices, cp)
	}

	// the prognosis with the own schedule (R1)
	pg := ClimatePrognosis{Available: true, Path: &p, Show: reference.pred.Show}
	refStart := -1
	switch {
	case w.cooling:
		pg.AtTargetReason = "Geen opwarmdoel: de prognose gaat over koelen onder je maximum."
	case w.idx < 0:
		pg.AtTargetReason = "Geen comfortdoel in de komende 24 uur."
	}
	if w.idx >= 0 && !w.cooling {
		if pg.Show[w.idx] {
			pg.AtTarget = &ClimatePoint{At: w.target.At, Median: p.Median[w.idx], Conservative: p.Conservative[w.idx], Favourable: p.Favourable[w.idx]}
		} else {
			pg.AtTargetReason = "Onbekend: het model is hier niet beter dan een eenvoudige voorspelling (gelijk blijven)."
		}
		if hasHeat {
			if _, on := useOf(refPlan[w.idx], heat.Key, thermal.ModeHeat); on {
				refStart = w.idx
				for refStart > 0 {
					if _, on := useOf(refPlan[refStart-1], heat.Key, thermal.ModeHeat); !on {
						break
					}
					refStart--
				}
			}
		}
	}
	if refStart >= 0 {
		on := false
		for _, s := range in.States {
			on = on || (s.Key == heat.Key && s.Known && s.On)
		}
		if at := in.Starts[refStart]; refStart > 0 || !on {
			reference.Start, reference.ActAt = &at, &at
		}
	}
	switch {
	case w.target == nil:
		pg.WarmUpReason = "Geen comfortdoel in de komende 24 uur."
	case !hasHeat:
		pg.WarmUpReason = warmUpUnknown(z)
	case refStart < 0:
		pg.WarmUp = &ClimateWarmUp{Minutes: 0, FromC: in.Indoor.Value, ToC: w.target.TargetC, Source: heat.Key}
	case refStart > 0 && !pg.Show[refStart-1]:
		pg.WarmUpReason = "Onbekend: het model is bij de start niet beter dan een eenvoudige voorspelling (gelijk blijven)."
	default:
		from := in.Indoor.Value // measured now
		if refStart > 0 {
			from = p.Median[refStart-1]
		}
		pg.WarmUp = &ClimateWarmUp{Minutes: int(w.target.At.Sub(in.Starts[refStart]) / time.Minute), FromC: from, ToC: w.target.TargetC,
			Source: heat.Key, Episodes: episodes(z, heat.Key)}
	}
	switch {
	case reference.ExpectedKWh.Median == nil:
		pg.EnergyReason, pg.CostReason = energyUnknown(w.source)
	default:
		pg.ExpectedKWh, pg.EnergyOrigin = reference.ExpectedKWh.Median, reference.EnergyOrigin
		if reference.ExpectedCost.Median != nil {
			pg.ExpectedCost, pg.Conditional = reference.ExpectedCost.Median, reference.Conditional
		} else {
			pg.CostReason = "Onbekend: niet alle prijzen in de periode zijn bekend."
		}
	}
	ca.Prognosis = pg
	ca.Explanation = explain(z, in, w, reference)

	// the alternatives
	alts := w.alternatives(z, refPlan, refStart)
	for _, src := range z.Config.Sources {
		if src.Kind == thermal.SourceCV && hasHeat && heat.Kind != thermal.SourceCV {
			reason := "CV-kosten onbekend: het gas van de CV wordt niet per graad gemeten; geen vergelijking met de CV."
			if src.DeviceID == "" {
				reason = "CV niet gemeten: alleen achtergrondwarmte; geen vergelijking met de CV."
			}
			ca.Alternatives = append(ca.Alternatives, ClimateStrategy{Name: StrategyCV, Label: "CV in plaats van " + sourceName(heat.Kind),
				Source: src.Key(), Mode: thermal.ModeHeat, Reason: reason, Gate: ClimateNone, Intervals: []thermal.Interval{}, KWh: []float64{}})
		}
	}

	// the gate
	switch {
	case w.target == nil && !w.cooling:
		return none(ClimateReasonNoTarget, "Geen comfortdoel in de komende 24 uur waarvoor opgewarmd moet worden.")
	case w.source.Key == "":
		return none(ClimateReasonNoSource, warmUpUnknown(z))
	case !w.cooling && refStart < 0:
		return none(ClimateReasonNoTarget, "Het doel wordt met je eigen schema zonder opwarmen gehaald.")
	case !ca.WeatherFresh:
		return none(ClimateReasonStale, "Weersverwachting niet actueel: zonder actuele verwachting geen klimaatadvies.")
	case reference.ExpectedKWh.Median == nil:
		why, _ := energyUnknown(w.source)
		return none(ClimateReasonNoEnergy, "Geen besparingsadvies, want geen bedrag: "+strings.TrimPrefix(why, "Onbekend: "))
	case !reference.Compared:
		return none(ClimateReasonPrices, "Geen besparingsadvies: niet alle prijzen in de periode zijn bekend.")
	case len(alts) == 0:
		return none(ClimateReasonNoFlex, "Geen besparingsadvies: er is geen ruimte om eerder of later te starten (flexibiliteit).")
	}
	firmAllowed := len(z.Config.CoupledWith) == 0
	var best *ClimateStrategy
	for i := range alts {
		st := &alts[i]
		w.price(st, &reference)
		st.Gate = w.gateOf(st, &reference, minSaving, firmAllowed && !ca.Forecast)
		switch {
		case st.Gate == ClimateNone:
		case best == nil || rank(st) > rank(best):
			best = st
		}
	}
	for _, st := range alts {
		ca.Alternatives = append(ca.Alternatives, st)
	}
	if best == nil {
		ca.Alternatives = trimPaths(ca.Alternatives)
		return none(ClimateReasonNoAdvantage, fmt.Sprintf("Geen besparingsadvies: eerder of later %s levert in het conservatieve scenario minder op dan %s. Je eigen schema is al (bijna) het goedkoopst.",
			verb(w.cooling), euro(minSaving)))
	}
	adv := *best
	ap := adv.pred.Path
	adv.Path = &ap
	ca.Advice = &adv
	ca.Alternatives = trimPaths(ca.Alternatives)
	ca.Gate = adv.Gate
	if adv.ActAt != nil && adv.ActAt.Before(ca.ValidUntil) && adv.ActAt.After(now) {
		ca.ValidUntil = *adv.ActAt
	}
	if adv.Gate == ClimateIndicative {
		ca.ReasonCode = ClimateReasonUncertain
		ca.Reason = fmt.Sprintf("Indicatief: mogelijk %s–%s verwacht voordeel, onzeker (het conservatieve scenario haalt het doel of de drempel niet).",
			euro(math.Max(0, deref(adv.ExpectedAdvantage.Conservative))), euro(math.Max(deref(adv.ExpectedAdvantage.Median), deref(adv.ExpectedAdvantage.Favourable))))
		if ca.Forecast {
			ca.Reason = "Voorlopig advies op basis van voorspelde stroomprijzen."
		}
		if !firmAllowed {
			ca.ReasonCode = ClimateReasonCoupled
			ca.Reason = "Indicatief: de zone is gekoppeld aan een andere zone, daarom geen stellig advies."
		}
		if adv.pred.Path.AfterrunOverlap || reference.pred.Path.AfterrunOverlap {
			ca.ReasonCode = ClimateReasonAfterrun
			ca.Reason = "Indicatief: de naloop van een bron valt samen met een andere bron die aan staat. Dat is nog nooit zo gemeten, daarom geen stellig advies."
		}
		if adv.Conditional || reference.Conditional {
			ca.ReasonCode = ClimateReasonConditional
			ca.Reason = "Indicatief: de kosten hangen af van teruglevering die nog niet bekend is, daarom geen stellig advies."
		}
	}
	return ca
}

func deref(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

func verb(cooling bool) string {
	if cooling {
		return "koelen"
	}
	return "verwarmen"
}

// rank orders gated alternatives: firm before indicative, then by the
// advantage the gate rests on.
func rank(st *ClimateStrategy) float64 {
	if st.Gate == ClimateFirm {
		return 1e6 + deref(st.ExpectedAdvantage.Conservative)
	}
	return deref(st.ExpectedAdvantage.Median)
}

// trimPaths drops the internal state of listed alternatives (their path
// only goes with the advice).
func trimPaths(sts []ClimateStrategy) []ClimateStrategy {
	for i := range sts {
		sts[i].Path = nil
	}
	return sts
}

// alternatives builds the technically possible plans beside the
// reference: earlier and later starts within the user's flexibility,
// temporarily not heating within the night minimum, and pre-cooling.
func (w window) alternatives(z thermal.ZoneView, refPlan []thermal.PlanStep, refStart int) []ClimateStrategy {
	c := z.Config.Comfort
	var out []ClimateStrategy
	in := w.in
	steps := func(min int) int { return min / int(costs.SlotStep/time.Minute) }
	if w.cooling {
		sp := *c.CoolMaxC - c.BandC
		for k := 1; k <= steps(c.Flex.EarlierMin); k++ {
			from := w.idx - 1 - k
			if from < 0 {
				break
			}
			plan := clonePlan(refPlan)
			for i := from; i < max(0, w.idx-1); i++ {
				setUse(&plan[i], thermal.PlanUse{Source: w.source.Key, Mode: thermal.ModeCool, Setpoint: fp(sp)})
			}
			st := w.evaluate(StrategyPrecool, "Voorkoelen", plan)
			at := in.Starts[from]
			st.Start, st.ActAt = &at, &at
			out = append(out, st)
		}
		return out
	}
	if refStart < 0 || w.idx < 0 {
		return nil
	}
	use, _ := useOf(refPlan[w.idx], w.source.Key, thermal.ModeHeat)
	onNow := false
	for _, s := range in.States {
		if s.Key == w.source.Key && s.Known && s.On {
			onNow = true
		}
	}
	for k := 1; k <= steps(c.Flex.EarlierMin); k++ {
		from := refStart - k
		if from < 0 {
			break
		}
		plan := clonePlan(refPlan)
		for i := from; i < refStart; i++ {
			setUse(&plan[i], use)
		}
		st := w.evaluate(StrategyEarlier, "Eerder starten", plan)
		at := in.Starts[from]
		st.Start, st.ActAt = &at, &at
		out = append(out, st)
	}
	if refStart == 0 && onNow {
		// already on: temporarily not heating, within the night minimum
		if c.NightMinC == nil {
			return out
		}
		off := clonePlan(refPlan)
		for i := 0; i <= w.idx; i++ {
			dropUse(&off[i], w.source.Key)
		}
		at, reached := thermal.LatestStart(in.WithPlan(off), use, w.target.At, w.target.TargetC-c.BandC)
		switch {
		case !reached:
			return out
		case at == nil:
			// the target is reached without it: off until the target
			end := in.Ends[w.idx]
			at = &end
		case !at.After(in.Starts[0]):
			return out
		}
		plan := clonePlan(off)
		for i, s := range in.Starts {
			if !s.Before(*at) && i <= w.idx {
				setUse(&plan[i], use)
			}
		}
		st := w.evaluate(StrategyPause, "Tijdelijk niet verwarmen", plan)
		now, resume := in.AsOf, *at
		st.Start, st.ActAt = &resume, &now
		return append(out, st)
	}
	for k := 1; k <= steps(c.Flex.LaterMin); k++ {
		from := refStart + k
		if from > w.idx {
			break
		}
		plan := clonePlan(refPlan)
		for i := refStart; i < from; i++ {
			dropUse(&plan[i], w.source.Key)
		}
		st := w.evaluate(StrategyLater, "Later starten", plan)
		at := in.Starts[from]
		st.Start, st.ActAt = &at, &at
		out = append(out, st)
	}
	return out
}

// episodes is how many heating episodes of a source the profile saw.
func episodes(z thermal.ZoneView, key string) int {
	for _, p := range z.Progress {
		if p.Field == thermal.SourceField(key, thermal.ModeHeat, thermal.FieldRise60) {
			return p.Seen
		}
	}
	return z.Counts.Heat
}

// warmUpUnknown says why the warm-up time is not known yet.
func warmUpUnknown(z thermal.ZoneView) string {
	for _, src := range z.Config.Sources {
		key := thermal.SourceField(src.Key(), thermal.ModeHeat, thermal.FieldRise60)
		for _, p := range z.Progress {
			if p.Field == key {
				return fmt.Sprintf("Opwarmtijd nog onbekend: %d van minstens %d opwarmmomenten met de %s gezien.", p.Seen, p.Needed, sourceName(src.Kind))
			}
		}
	}
	if len(z.Config.Sources) == 0 {
		return "Opwarmtijd onbekend: de zone heeft geen bron."
	}
	return "Opwarmtijd nog onbekend: de reactie van de bronnen is nog niet betrouwbaar genoeg."
}

// energyUnknown says why the energy of a plan with source s is unknown,
// and so its cost: the after-run not known yet, no energy learned yet by
// its meter, or no meter and no own value.
func energyUnknown(s thermal.SourceModel) (energy, cost string) {
	switch {
	case s.Key == "":
		return "Onbekend: de energie van de bron is niet bekend.", "Onbekend zonder energie."
	case s.Kind == thermal.SourceCV:
		return "Onbekend: de CV stookt gas, en dat wordt alleen voor de hele woning geteld, niet per zone.",
			"Onbekend: het gas van de CV telt alleen voor de hele woning, niet per zone."
	case s.KWhPerH != nil && s.AfterKWh == nil:
		return "Onbekend: het verbruik na het uitzetten (naloop) is nog niet bekend.", "Onbekend zolang de naloop niet bekend is."
	case s.KWhPerH != nil:
		return "Onbekend: de energie van een andere bron in het plan is niet bekend.", "Onbekend zonder energie."
	case s.Metered:
		return "Onbekend: de meter heeft nog niet genoeg energie per uur geleerd.", "Onbekend zonder energie."
	}
	return "Onbekend: geen eigen meter en geen eigen waarde voor de energie.", "Onbekend zonder energie."
}

// originText says in Dutch where a model value comes from.
func originText(origin string) string {
	switch origin {
	case thermal.ValueManual:
		return "je eigen waarde, een aanname"
	case thermal.ValuePinned:
		return "je eigen vastgezette waarde, een aanname"
	}
	return "geleerd profiel"
}

// explain lists the assumptions and the missing data of a zone's advice
// (Dutch, for "Waarom dit advies?").
func explain(z thermal.ZoneView, in thermal.Inputs, w window, ref ClimateStrategy) []string {
	var out []string
	nl := func(v float64, digits int) string {
		return strings.Replace(strconv.FormatFloat(v, 'f', digits, 64), ".", ",", 1)
	}
	if k := in.Model.K; k != nil {
		out = append(out, fmt.Sprintf("Afkoelen zonder verwarming: %s per uur van het verschil binnen–buiten (%s).", nl(k.Med, 3), originText(in.Model.KOrigin)))
	}
	if s := w.source; s.Key != "" && s.Rise[1] != nil {
		what := "Opwarmen"
		if s.Mode == thermal.ModeCool {
			what = "Koelen"
		}
		r := s.Rise[1]
		how := originText(s.Origin(thermal.FieldRise60))
		if s.Origin(thermal.FieldRise60) == thermal.ValueLearned && r.P10 != r.P90 {
			how = fmt.Sprintf("geleerd, spreiding %s–%s", nl(r.P10, 1), nl(r.P90, 1))
		}
		out = append(out, fmt.Sprintf("%s met de %s: %s °C in het eerste uur (%s).", what, sourceName(s.Kind), nl(r.Med, 1), how))
		switch {
		case s.KWhPerH != nil && s.Origin(thermal.FieldKWhPerH) == thermal.ValueLearned:
			out = append(out, fmt.Sprintf("Stroom: gemeten met de eigen meter van de %s, %s kWh per uur aan.", sourceName(s.Kind), nl(*s.KWhPerH, 2)))
		case s.KWhPerH != nil:
			meter := "geen eigen meter"
			if s.Metered {
				meter = "de meter heeft nog niet genoeg geleerd of je waarde gaat voor"
			}
			out = append(out, fmt.Sprintf("Stroom: %s kWh per uur aan, %s (%s): verbruik en bedragen rusten op die aanname.",
				nl(*s.KWhPerH, 2), originText(s.Origin(thermal.FieldKWhPerH)), meter))
		case s.Metered:
			out = append(out, "Meter gekoppeld, maar nog geen energie per uur geleerd: geen bedrag.")
		default:
			out = append(out, "Geen meter en geen eigen waarde voor de energie: geen bedrag.")
		}
		if s.KWhPerH != nil && s.AfterKWh == nil {
			out = append(out, "Het verbruik na het uitzetten (naloop) is nog niet bekend: zolang telt een plan met naloop zonder bedrag.")
		}
	}
	out = append(out, "Bedragen uit de centrale kostenberekening: all-in per kwartier, inclusief het extra verlies van eerder warm zijn en het naloopverbruik; vaste kosten tellen nooit als voordeel.")
	out = append(out, "Conservatief scenario: tragere reactie en ongunstiger weer. Dit is een scenario, geen kans; percentages pas na voldoende nagerekende prognoses.")
	if ref.Conditional {
		out = append(out, "De kosten zijn voorwaardelijk: ze hangen af van teruglevering die nog niet bekend is.")
	}
	if z.Config.CVUnknown() {
		out = append(out, "De CV-warmte wordt niet gemeten: daarom een bredere marge en geen vergelijking met de CV.")
	}
	if len(z.Config.CoupledWith) > 0 {
		out = append(out, "De zone is gekoppeld aan een andere zone: bredere onzekerheid en geen stellig advies.")
	}
	if z.Sensor.Class == thermal.SensorInDevice {
		out = append(out, "De temperatuursensor zit in het apparaat: hoogstens redelijk betrouwbaar.")
	}
	return append(out, "Beide strategieën lopen tot hetzelfde moment en eindigen even warm (of het verschil is als energie verrekend). HEW stuurt geen apparaat aan; dit is een advies.")
}
