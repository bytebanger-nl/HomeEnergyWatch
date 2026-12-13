package thermal

import (
	"context"
	"math"
	"strconv"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Recording and evaluation of the prognoses (§8, §9).
const (
	// KindPrognosis is the zone's prognosis with the reference plan;
	// KindStrategy a strategy of the advice (K8).
	KindPrognosis = "prognosis"
	KindStrategy  = "strategy"
	// Horizon of a recorded prognosis.
	PrognosisHorizon = 24 * time.Hour
	// RecordEvery: at most one forecast per zone, kind and strategy per
	// this period (and none with the same inputs).
	RecordEvery = time.Hour
	// EvalDelay: a forecast is evaluated this long after its horizon (the
	// last measurements are in).
	EvalDelay = 15 * time.Minute
	// ForecastRetention: recorded forecasts are kept this long.
	ForecastRetention = 180 * 24 * time.Hour
	evalBatch         = 50
	// planMatch: share of the steps in which the measured states must
	// equal the plan to count as executed.
	planMatch = 0.9
	// Calibration (§8): at least calibrationN evaluations, the band holds
	// coverageMin..coverageMax of the measurements and the conservative
	// scenario's target was met in at least targetHitMin.
	calibrationN = 30
	coverageMin  = 0.75
	coverageMax  = 0.90
	targetHitMin = 0.95
)

// Executed: what was done in a forecast's horizon.
const (
	ExecutedAdvised   = "advised"   // the strategy's plan was followed
	ExecutedReference = "reference" // the reference plan was followed
	ExecutedOther     = "other"
	ExecutedUnknown   = "unknown" // the sources' states were not measured
)

// Series is what a recorded forecast expected: the prediction with the
// comfort targets in its horizon.
type Series struct {
	Prediction
	Targets []Target `json:"targets"`
	BandC   float64  `json:"band_c"`
	// NightMinC is the zone's night minimum then (targets at or below it
	// are not judged; ComfortTarget).
	NightMinC *float64 `json:"night_min_c"`
	// ConfigRevision, Manual and Pinned: the zone's configuration the
	// forecast was made with (the user's values count in the model).
	ConfigRevision int64              `json:"config_revision"`
	Manual         map[string]float64 `json:"manual"`
	Pinned         []string           `json:"pinned"`
}

// zoneModel is a zone with the model of its published profile.
type zoneModel struct {
	zone    Zone
	model   Model
	profile int64
	paused  bool
}

func (s *Service) zoneModel(ctx context.Context, id string) (zoneModel, error) {
	st, err := s.Store.ThermalZone(ctx, id)
	if err != nil {
		return zoneModel{}, storeErr(err)
	}
	z, err := zoneOf(st.Row)
	if err != nil {
		return zoneModel{}, err
	}
	zm := zoneModel{zone: z, profile: st.Profile.Revision, paused: z.Config.Learning == LearningPaused}
	p := decodeProfile(st.Profile.Profile)
	if p != nil && p.LearnEpoch != z.LearnEpoch {
		p = nil
	}
	zm.model = ModelOf(Effective(p, z.Config), len(z.Config.CoupledWith) > 0)
	if p != nil {
		zm.model.SensorClass, zm.model.Representative = p.Sensor.Class, p.Sensor.Representative
	}
	return zm, nil
}

// history reads a zone's measured history up to asOf (bounded: nothing
// after it is read; the weather is not read here).
func (s *Service) history(ctx context.Context, z Zone, from, to time.Time) (*memHistory, error) {
	rd := reader{st: s.Store, devices: s.devices()}
	data, err := rd.readZone(ctx, z, from.Truncate(Block), to)
	if err != nil {
		return nil, err
	}
	return newMemHistory(data), nil
}

// Forecast predicts a zone as of asOf (a moment in the past gives what
// would have been predicted then; the store is read up to asOf only)
// until until, with the published profile and the plan that plan makes of
// the inputs (nil: ReferencePlan). priceRevision identifies the prices the
// caller will price the energy with. This is the Go API of the advice
// (K8): per strategy, Prediction.KWhStart and Prediction.KWh go to
// costs.PriceSet.Run; Record stores the forecast.
func (s *Service) Forecast(ctx context.Context, zoneID string, asOf, until time.Time, plan func(Inputs) []PlanStep, priceRevision string) (Prediction, Inputs, error) {
	zm, err := s.zoneModel(ctx, zoneID)
	if err != nil {
		return Prediction{}, Inputs{}, err
	}
	return s.forecast(ctx, zm, asOf, until, plan, priceRevision)
}

func (s *Service) forecast(ctx context.Context, zm zoneModel, asOf, until time.Time, plan func(Inputs) []PlanStep, priceRevision string) (Prediction, Inputs, error) {
	asOf = asOf.Truncate(time.Second)
	h, err := s.history(ctx, zm.zone, asOf.Add(-StateWindow), asOf.Add(time.Millisecond))
	if err != nil {
		return Prediction{}, Inputs{}, err
	}
	in, err := BuildInputs(ctx, h, s.Weather, zm.zone.Config.Location, asOf, until, zm.model)
	if err != nil {
		return Prediction{}, Inputs{}, err
	}
	in.ZoneID, in.ProfileRevision, in.PriceRevision = zm.zone.Config.ID, zm.profile, priceRevision
	in.ConfigRevision = zm.zone.Revision
	if plan == nil {
		c := zm.zone.Config
		plan = func(in Inputs) []PlanStep { return ReferencePlan(in, c.Comfort, c.Sources, s.loc()) }
	}
	in = in.WithPlan(plan(in))
	return Predict(in), in, nil
}

// Verdict is what the caller decided of a recorded forecast: its expected
// cost (through costs) and the gate of the advice (firm, indicative or
// none, with its reason; empty: the prediction's own gate, "ok").
type Verdict struct {
	ExpectedCost *float64
	Gate         string
	Reason       string
}

// Record stores a forecast (kind KindPrognosis or KindStrategy with its
// strategy name) with its expected cost, the advice's gate and the
// revisions of its inputs, unless the same inputs were recorded or one was
// recorded within RecordEvery; id is the new row, or the one that made it
// redundant. A blocked prediction, or one made with another zone
// configuration revision than the stored one, is not recorded (id 0).
func (s *Service) Record(ctx context.Context, kind, strategy string, p Prediction, in Inputs, v Verdict) (id int64, recorded bool, err error) {
	if p.Gate != GateOK {
		return 0, false, nil
	}
	zm, err := s.zoneModel(ctx, in.ZoneID)
	if err != nil {
		return 0, false, err
	}
	if zm.zone.Revision != in.ConfigRevision {
		// the zone changed since the inputs: its targets and values would
		// not be the ones the forecast was made with
		return 0, false, nil
	}
	gate, reason := p.Gate, p.GateReason
	if v.Gate != "" {
		gate, reason = v.Gate, v.Reason
	}
	series := Series{Prediction: p, Targets: Targets(zm.zone.Config.Comfort, in.AsOf, in.Until, s.loc()), BandC: zm.zone.Config.Comfort.BandC,
		NightMinC: zm.zone.Config.Comfort.NightMinC, ConfigRevision: in.ConfigRevision, Manual: zm.zone.Config.Manual, Pinned: zm.zone.Config.Pinned}
	if series.Targets == nil {
		series.Targets = []Target{}
	}
	return s.Store.RecordClimateForecast(ctx, store.ClimateForecast{ZoneID: in.ZoneID, IssuedAt: in.AsOf, Kind: kind, Strategy: strategy,
		WeatherRevision: in.Weather.Revision, WeatherIssuedAt: in.Weather.IssuedAt, WeatherSource: in.Weather.Source,
		ProfileRevision: in.ProfileRevision, PriceRevision: in.PriceRevision, Plan: marshal(in.Plan), Series: marshal(series),
		ExpectedKWh: p.TotalKWh, ExpectedCost: v.ExpectedCost, Gate: gate, GateReason: reason, InputHash: in.hash(kind, strategy),
		HorizonEnd: in.Until, CreatedAt: s.now().UTC()}, RecordEvery)
}

// afterProcess records the zones' prognoses, evaluates the forecasts whose
// horizon passed and prunes old ones (once per pass of Run).
func (s *Service) afterProcess(ctx context.Context) {
	if err := s.recordPrognoses(ctx); err != nil {
		s.log().Warn("klimaatprognose niet vastgelegd", "err", err)
	}
	if err := s.Evaluate(ctx); err != nil {
		s.log().Warn("klimaatprognoses niet beoordeeld", "err", err)
	}
	if _, err := s.Store.PruneClimateForecasts(ctx, s.now().Add(-ForecastRetention)); err != nil {
		s.log().Warn("oude klimaatprognoses niet opgeruimd", "err", err)
	}
}

// recordPrognoses records every learning zone's prognosis now.
func (s *Service) recordPrognoses(ctx context.Context) error {
	states, err := s.Store.ThermalZones(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, st := range states {
		zm, err := s.zoneModel(ctx, st.Row.ID)
		if err != nil {
			return err
		}
		if zm.paused || zm.model.K == nil {
			continue
		}
		p, in, err := s.forecast(ctx, zm, now, now.Add(PrognosisHorizon), nil, "")
		if err != nil {
			return err
		}
		var cost *float64
		if s.Cost != nil && p.KWh != nil && p.TotalKWh != nil && *p.TotalKWh > 0 {
			if cost, err = s.Cost(ctx, p.KWhStart, p.KWh); err != nil {
				return err
			}
		}
		if _, _, err := s.Record(ctx, KindPrognosis, "", p, in, Verdict{ExpectedCost: cost}); err != nil {
			return err
		}
	}
	return nil
}

// Outcome is the evaluation of a forecast as the API shows it: the
// measured temperature error per horizon (expected - measured, °C),
// whether the measurement lay in the band, whether the comfort target was
// met where the conservative scenario expected it, and the measured energy
// and cost of the horizon.
type Outcome struct {
	EvaluatedAt  time.Time          `json:"evaluated_at"`
	Executed     string             `json:"executed"`
	TempErr      map[string]float64 `json:"temp_err"`
	BandHits     map[string]bool    `json:"band_hits"`
	TargetHit    *bool              `json:"target_hit"`
	MeasuredKWh  *float64           `json:"measured_kwh"`
	MeasuredCost *float64           `json:"measured_cost"`
	Coverage     *float64           `json:"coverage"`
}

// Evaluate judges the forecasts whose horizon ended at least EvalDelay
// ago against the measurements (a batch per call).
func (s *Service) Evaluate(ctx context.Context) error {
	now := s.now()
	pending, err := s.Store.PendingClimateForecasts(ctx, now.Add(-EvalDelay), evalBatch)
	if err != nil {
		return err
	}
	for _, f := range pending {
		o, err := s.evaluate(ctx, f, now)
		if err != nil {
			return err
		}
		if err := s.Store.SaveClimateOutcome(ctx, o); err != nil {
			return err
		}
	}
	return nil
}

func hoursKey(h int) string { return strconv.Itoa(h) + "h" }

// evaluate judges one forecast.
func (s *Service) evaluate(ctx context.Context, f store.ClimateForecast, now time.Time) (store.ClimateOutcome, error) {
	o := store.ClimateOutcome{ForecastID: f.ID, EvaluatedAt: now.UTC(), Executed: ExecutedUnknown, TempErr: "{}", BandHits: "{}"}
	var series Series
	var plan []PlanStep
	if unmarshal(f.Series, &series) != nil || unmarshal(f.Plan, &plan) != nil {
		return o, nil
	}
	st, err := s.Store.ThermalZone(ctx, f.ZoneID)
	if err != nil {
		return o, err
	}
	z, err := zoneOf(st.Row)
	if err != nil {
		return o, err
	}
	h, err := s.history(ctx, z, f.IssuedAt.Add(-StateWindow), f.HorizonEnd.Add(Block))
	if err != nil {
		return o, err
	}
	p := series.Path
	stepAt := func(at time.Time) int {
		for i, e := range p.Ends {
			if !e.Before(at) {
				return i
			}
		}
		return -1
	}
	errs, hits := map[string]float64{}, map[string]bool{}
	possible, measured := 0, 0
	for _, hr := range Horizons {
		at := f.IssuedAt.Add(time.Duration(hr) * time.Hour)
		i := stepAt(at)
		if i < 0 || at.After(f.HorizonEnd) {
			continue
		}
		possible++
		v, err := h.Temp(ctx, p.Ends[i])
		if err != nil {
			return o, err
		}
		if v == nil {
			continue
		}
		measured++
		errs[hoursKey(hr)] = round(p.Median[i]-*v, 3)
		lo, hi := math.Min(p.Conservative[i], p.Favourable[i]), math.Max(p.Conservative[i], p.Favourable[i])
		hits[hoursKey(hr)] = *v >= lo && *v <= hi
	}
	o.TempErr, o.BandHits = marshal(errs), marshal(hits)
	if possible > 0 {
		o.Coverage = fptr(round(float64(measured)/float64(possible), 3))
	}
	// the target where the conservative scenario expected to reach it
	var expected, met int
	for _, t := range series.Targets {
		i := stepAt(t.At)
		if !ComfortTarget(t.TargetC, series.NightMinC) || i < 0 || p.Conservative[i] < t.TargetC-series.BandC {
			continue
		}
		v, err := h.Temp(ctx, p.Ends[i])
		if err != nil {
			return o, err
		}
		if v == nil {
			continue
		}
		expected++
		if *v >= t.TargetC-series.BandC {
			met++
		}
	}
	if expected > 0 {
		hit := met == expected
		o.TargetHit = &hit
	}
	if o.Executed, err = s.executed(ctx, h, f.Kind, plan); err != nil {
		return o, err
	}
	o.EnergyMeasured, o.CostMeasured, err = s.measuredEnergy(ctx, z, f.IssuedAt, f.HorizonEnd)
	return o, err
}

// executed compares the measured states of the sources with the plan per
// step.
func (s *Service) executed(ctx context.Context, h History, kind string, plan []PlanStep) (string, error) {
	known, match := 0, 0
	for _, step := range plan {
		states, err := h.States(ctx, step.At)
		if err != nil {
			return "", err
		}
		planned := map[string]string{}
		for _, u := range step.On {
			planned[u.Source] = u.Mode
		}
		seen, same := false, true
		for _, st := range states {
			if !st.Known {
				continue
			}
			seen = true
			mode, on := planned[st.Key]
			if on != st.On || (on && st.Mode != "" && mode != st.Mode) {
				same = false
			}
		}
		if !seen {
			continue
		}
		known++
		if same {
			match++
		}
	}
	switch {
	case known == 0 || float64(known) < planMatch*float64(len(plan)):
		return ExecutedUnknown, nil
	case float64(match) < planMatch*float64(known):
		return ExecutedOther, nil
	case kind == KindStrategy:
		return ExecutedAdvised, nil
	}
	return ExecutedReference, nil
}

// measuredEnergy is the energy the zone's metered sources used in [from,
// to) per quarter hour, with its cost (nil: a source without a meter, a
// quarter not measured, or no prices).
func (s *Service) measuredEnergy(ctx context.Context, z Zone, from, to time.Time) (*float64, *float64, error) {
	devices := s.devices()
	start := from.Truncate(Step)
	n := int(to.Sub(start) / Step)
	if n <= 0 {
		return nil, nil, nil
	}
	kwh := make([]float64, n)
	metered := false
	for _, src := range z.Config.Sources {
		if src.Kind == SourceCV {
			continue // its gas is not measured per zone
		}
		d, ok := devices[src.DeviceID]
		if !ok || d.Meter == "" {
			return nil, nil, nil
		}
		metered = true
		qs, err := s.Store.Quarters(ctx, d.Meter, start, start.Add(time.Duration(n)*Step))
		if err != nil {
			return nil, nil, err
		}
		seen := make([]bool, n)
		for _, q := range qs {
			i := int(q.Start.Sub(start) / Step)
			if i < 0 || i >= n || q.ImportKWh == nil || q.Quality != history.QualityComplete {
				continue
			}
			kwh[i] += *q.ImportKWh
			seen[i] = true
		}
		for _, ok := range seen {
			if !ok {
				return nil, nil, nil
			}
		}
	}
	if !metered {
		return nil, nil, nil
	}
	total := 0.0
	for _, x := range kwh {
		total += x
	}
	var cost *float64
	if s.Cost != nil {
		var err error
		if cost, err = s.Cost(ctx, start, kwh); err != nil {
			return nil, nil, err
		}
	}
	return fptr(round(total, 4)), cost, nil
}

// ForecastView is a recorded forecast as the API shows it: expected_* is
// what was expected, measured_* (in outcome) what was measured; never a
// "saving".
type ForecastView struct {
	ID              int64      `json:"id"`
	IssuedAt        time.Time  `json:"issued_at"`
	Kind            string     `json:"kind"`
	Strategy        string     `json:"strategy"`
	Weather         WeatherRef `json:"weather"`
	ProfileRevision int64      `json:"profile_revision"`
	PriceRevision   string     `json:"price_revision"`
	Plan            []PlanStep `json:"plan"`
	Series          Series     `json:"series"`
	ExpectedKWh     *float64   `json:"expected_kwh"`
	ExpectedCost    *float64   `json:"expected_cost"`
	Gate            string     `json:"gate"`
	GateReason      string     `json:"gate_reason"`
	HorizonEnd      time.Time  `json:"horizon_end"`
	Outcome         *Outcome   `json:"outcome"`
}

func viewOf(f store.ClimateForecast) ForecastView {
	v := ForecastView{ID: f.ID, IssuedAt: f.IssuedAt, Kind: f.Kind, Strategy: f.Strategy,
		Weather:         WeatherRef{Revision: f.WeatherRevision, IssuedAt: f.WeatherIssuedAt, Source: f.WeatherSource},
		ProfileRevision: f.ProfileRevision, PriceRevision: f.PriceRevision, ExpectedKWh: f.ExpectedKWh, ExpectedCost: f.ExpectedCost,
		Gate: f.Gate, GateReason: f.GateReason, HorizonEnd: f.HorizonEnd, Plan: []PlanStep{}}
	_ = unmarshal(f.Plan, &v.Plan)
	_ = unmarshal(f.Series, &v.Series)
	if o := f.Outcome; o != nil {
		out := &Outcome{EvaluatedAt: o.EvaluatedAt, Executed: o.Executed, TempErr: map[string]float64{}, BandHits: map[string]bool{},
			TargetHit: o.TargetHit, MeasuredKWh: o.EnergyMeasured, MeasuredCost: o.CostMeasured, Coverage: o.Coverage}
		_ = unmarshal(o.TempErr, &out.TempErr)
		_ = unmarshal(o.BandHits, &out.BandHits)
		v.Outcome = out
	}
	return v
}

// MaxForecastRange is the longest period GET /forecasts lists.
const MaxForecastRange = 31 * 24 * time.Hour

// Forecasts lists a zone's recorded forecasts issued in [from, to).
func (s *Service) Forecasts(ctx context.Context, zoneID string, from, to time.Time) ([]ForecastView, error) {
	if _, err := s.Store.ThermalZone(ctx, zoneID); err != nil {
		return nil, storeErr(err)
	}
	if !to.After(from) || to.Sub(from) > MaxForecastRange {
		return nil, invalid("periode ongeldig (hoogstens 31 dagen)")
	}
	rows, err := s.Store.ClimateForecasts(ctx, zoneID, from, to)
	if err != nil {
		return nil, err
	}
	out := make([]ForecastView, 0, len(rows))
	for _, f := range rows {
		out = append(out, viewOf(f))
	}
	return out, nil
}

// HorizonOutcome is the measured quality of the recorded prognoses at one
// horizon.
type HorizonOutcome struct {
	Hours    int      `json:"hours"`
	N        int      `json:"n"`
	MAE      *float64 `json:"mae"`
	Bias     *float64 `json:"bias"`
	Coverage *float64 `json:"coverage"`
}

// Quality is how good a zone's prognoses turned out (§8): per horizon,
// the conservative scenario's target hits and whether the prognosis is
// calibrated (only then may the UI speak of reliability), with the
// rolling backtest of the profile beside it.
type Quality struct {
	ZoneID     string           `json:"zone_id"`
	From       time.Time        `json:"from"`
	To         time.Time        `json:"to"`
	Evaluated  int              `json:"evaluated"`
	Horizons   []HorizonOutcome `json:"horizons"`
	TargetN    int              `json:"target_n"`
	TargetHit  *float64         `json:"target_hit"`
	Calibrated bool             `json:"calibrated"`
	Reason     string           `json:"reason"`
	Backtest   *Backtest        `json:"backtest"`
}

// Quality judges the evaluated prognoses of a zone over the retention.
func (s *Service) Quality(ctx context.Context, zoneID string) (Quality, error) {
	st, err := s.Store.ThermalZone(ctx, zoneID)
	if err != nil {
		return Quality{}, storeErr(err)
	}
	now := s.now()
	q := Quality{ZoneID: zoneID, From: now.Add(-ForecastRetention).UTC(), To: now.UTC(), Horizons: []HorizonOutcome{}}
	if p := decodeProfile(st.Profile.Profile); p != nil {
		q.Backtest = p.Backtest
	}
	rows, err := s.Store.ClimateForecasts(ctx, zoneID, q.From, now.Add(time.Second))
	if err != nil {
		return q, err
	}
	type acc struct {
		sum, abs float64
		n, hits  int
	}
	accs := map[string]*acc{}
	targets, hits := 0, 0
	for _, f := range rows {
		if f.Kind != KindPrognosis || f.Outcome == nil {
			continue
		}
		v := viewOf(f)
		q.Evaluated++
		for k, e := range v.Outcome.TempErr {
			a := accs[k]
			if a == nil {
				a = &acc{}
				accs[k] = a
			}
			a.n++
			a.sum += e
			a.abs += math.Abs(e)
			if v.Outcome.BandHits[k] {
				a.hits++
			}
		}
		if v.Outcome.TargetHit != nil {
			targets++
			if *v.Outcome.TargetHit {
				hits++
			}
		}
	}
	calibrated := q.Evaluated >= calibrationN
	for _, hr := range Horizons {
		ho := HorizonOutcome{Hours: hr}
		if a := accs[hoursKey(hr)]; a != nil && a.n > 0 {
			ho.N = a.n
			ho.MAE = fptr(round(a.abs/float64(a.n), 3))
			ho.Bias = fptr(round(a.sum/float64(a.n), 3))
			cov := float64(a.hits) / float64(a.n)
			ho.Coverage = fptr(round(cov, 3))
			if cov < coverageMin || cov > coverageMax {
				calibrated = false
			}
		}
		q.Horizons = append(q.Horizons, ho)
	}
	q.TargetN = targets
	if targets > 0 {
		r := float64(hits) / float64(targets)
		q.TargetHit = fptr(round(r, 3))
		if r < targetHitMin {
			calibrated = false
		}
	} else {
		calibrated = false
	}
	switch {
	case q.Evaluated < calibrationN:
		q.Reason = "Nog te weinig beoordeelde verwachtingen (" + strconv.Itoa(q.Evaluated) + " van " + strconv.Itoa(calibrationN) + ")."
	case targets == 0:
		q.Reason = "Nog geen comfortdoel om aan te toetsen."
	case !calibrated:
		q.Reason = "De bandbreedte of het halen van het doel valt buiten de grenzen."
	}
	q.Calibrated = calibrated
	return q, nil
}
