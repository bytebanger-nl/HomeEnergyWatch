package advice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/thermal"
)

// --- fixtures: a zone with an air conditioner learned "redelijk" (rise,
// k, energy), modelled on the measured quantities of the research (§9).

const acKey = "airco:ac"

func fv(v float64) *float64 { return &v }

func climateModel(metered bool) thermal.Model {
	src := thermal.SourceModel{Key: acKey, Kind: thermal.SourceAirco, Mode: thermal.ModeHeat, DeviceID: "ac",
		Rise: [3]*thermal.Range{{Med: 0.8, P10: 0.6, P90: 1.0}, {Med: 1.5, P10: 1.2, P90: 1.8}, {Med: 2.2, P10: 1.8, P90: 2.6}}}
	src.Origins = map[string]string{thermal.FieldRise30: thermal.ValueLearned, thermal.FieldRise60: thermal.ValueLearned, thermal.FieldRise120: thermal.ValueLearned}
	if metered {
		src.KWhShape = []float64{0.3, 0.3, 0.25, 0.25}
		src.KWhPerH, src.KWhPerC, src.AfterKWh = fv(1.0), fv(0.5), fv(0.02)
		src.Metered = true
		for _, f := range []string{thermal.FieldKWhPerH, thermal.FieldKWhPerC, thermal.FieldAfterKWh} {
			src.Origins[f] = thermal.ValueLearned
		}
	}
	var hz []thermal.HorizonQuality
	for _, h := range []int{1, 3, 6, 12, 24} {
		hz = append(hz, thermal.HorizonQuality{Hours: h, Show: true, Scale: 1})
	}
	return thermal.Model{K: &thermal.Range{Med: 0.02, P10: 0.016, P90: 0.024}, KOrigin: thermal.ValueLearned, Sources: []thermal.SourceModel{src},
		SensorClass: thermal.SensorRoom, Representative: true, Horizons: hz}
}

// climateInputs are frozen inputs as of asOf over the climate horizon:
// indoor 19 °C, outdoor 5 °C with a p90 forecast error of 1 °C, from a
// forecast fetched issued before asOf.
func climateInputs(asOf time.Time, issued time.Time, m thermal.Model) thermal.Inputs {
	until := asOf.Add(ClimateHorizon)
	in := thermal.Inputs{ZoneID: "z1", AsOf: asOf, Until: until, Indoor: &thermal.Indoor{Value: 19, At: asOf.Add(-3 * time.Minute), Class: thermal.SensorRoom},
		States: []thermal.SourceState{{Key: acKey, Mode: thermal.ModeHeat, Known: true, OffFor: 3 * time.Hour}}, Model: m,
		OutdoorSource: thermal.OutdoorForecast, ProfileRevision: 7}
	rev := int64(42)
	in.Weather = thermal.WeatherRef{Revision: &rev, IssuedAt: &issued, Source: "open-meteo"}
	start, end := asOf, asOf.Truncate(thermal.Step).Add(thermal.Step)
	for !end.After(until) {
		in.Starts, in.Ends = append(in.Starts, start), append(in.Ends, end)
		in.Outdoor, in.OutdoorErr = append(in.Outdoor, 5), append(in.OutdoorErr, 1)
		start, end = end, end.Add(thermal.Step)
	}
	return in
}

func climateZone() thermal.ZoneView {
	return thermal.ZoneView{Zone: thermal.Zone{Config: thermal.Config{ID: "z1", Name: "Zolderkamer", Sensor: "ac",
		Sources: []thermal.Source{{Kind: thermal.SourceAirco, DeviceID: "ac"}},
		Comfort: thermal.Comfort{Schedule: []thermal.ComfortPeriod{{Days: []int{1, 2, 3, 4, 5, 6, 7}, At: "07:00", TargetC: 19},
			{Days: []int{1, 2, 3, 4, 5, 6, 7}, At: "22:00", TargetC: 15}}, BandC: 0.5, Flex: thermal.Flex{EarlierMin: 120}, Notify: true}}},
		Status: thermal.StatusReady, Progress: []thermal.Progress{}}
}

type recordCall struct {
	kind, strategy string
	v              thermal.Verdict
	plan           []thermal.PlanStep
}

// fakeClimate is the thermal port on frozen inputs: the reference plan and
// the prediction come from package thermal itself.
type fakeClimate struct {
	zone thermal.ZoneView
	in   thermal.Inputs
	// live: the inputs are made as of each Forecast's moment (indoor
	// 18 °C, a forecast issued 10 minutes before)
	live      bool
	records   []recordCall
	forecasts int
}

func (f *fakeClimate) Zones(context.Context) ([]thermal.ZoneView, error) {
	return []thermal.ZoneView{f.zone}, nil
}

func (f *fakeClimate) Forecast(_ context.Context, _ string, asOf, until time.Time, plan func(thermal.Inputs) []thermal.PlanStep, rev string) (thermal.Prediction, thermal.Inputs, error) {
	f.forecasts++
	in := f.in
	if f.live {
		in = climateInputs(asOf, asOf.Add(-10*time.Minute), f.in.Model)
		in.Indoor.Value = 18
	}
	in.PriceRevision = rev
	if plan == nil {
		c := f.zone.Config
		plan = func(in thermal.Inputs) []thermal.PlanStep {
			return thermal.ReferencePlan(in, c.Comfort, c.Sources, ams)
		}
	}
	in = in.WithPlan(plan(in))
	return thermal.Predict(in), in, nil
}

func (f *fakeClimate) Record(_ context.Context, kind, strategy string, p thermal.Prediction, in thermal.Inputs, v thermal.Verdict) (int64, bool, error) {
	if p.Gate != thermal.GateOK {
		return 0, false, nil
	}
	f.records = append(f.records, recordCall{kind, strategy, v, in.Plan})
	return int64(len(f.records)), true, nil
}

// climateWorld is the cost engine with three days of prices from d:
// base EUR/MWh everywhere, cheap from 02:00 to 04:00 and dear from 04:00 to
// 09:00 on the second day (the night before the 07:00 target).
func climateWorld(t *testing.T, d time.Time, base, cheap, dear float64) (*store.Store, *costs.Calculator) {
	t.Helper()
	eur := make([]float64, 3*96)
	for i := range eur {
		at := d.Add(time.Duration(i) * costs.SlotStep)
		h := at.Sub(d.AddDate(0, 0, 1)).Hours()
		switch {
		case h >= 2 && h < 4:
			eur[i] = cheap
		case h >= 4 && h < 9:
			eur[i] = dear
		default:
			eur[i] = base
		}
	}
	return worldStore(t, d, eur...)
}

// buildClimate runs Build with the fake port at now (18:00 on day d).
func buildClimate(t *testing.T, calc *costs.Calculator, f *fakeClimate, now time.Time, set Settings) *Result {
	t.Helper()
	env := Env{Calc: calc, Meter: "p1", Appliances: func(context.Context) ([]appliance.Effective, error) { return nil, nil }, Climate: f}
	res, err := Build(context.Background(), env, set, now, ams)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Climate) != 1 {
		t.Fatalf("climate %+v", res.Climate)
	}
	return res
}

func climateSetup(t *testing.T, base, cheap, dear float64, issuedAgo time.Duration, metered bool) (*costs.Calculator, *fakeClimate, time.Time) {
	t.Helper()
	d := day(2027, 1, 12)
	_, calc := climateWorld(t, d, base, cheap, dear)
	now := d.Add(18 * time.Hour)
	return calc, &fakeClimate{zone: climateZone(), in: climateInputs(now, now.Add(-issuedAgo), climateModel(metered))}, now
}

// Preheating in cheap quarter hours: the conservative scenario still
// reaches the target and keeps the advantage, so the advice is firm; both
// strategies end equally warm or the difference is settled; the prognosis
// and the advice are recorded with the advice's gate (R4).
func TestClimateEarlierStartFirm(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	res := buildClimate(t, calc, f, now, Settings{ImportOnly: true})
	c := res.Climate[0]
	if c.Gate != ClimateFirm || c.Advice == nil || c.Advice.Name != StrategyEarlier {
		t.Fatalf("gate %s %s %s advice %+v", c.Gate, c.ReasonCode, c.Reason, c.Advice)
	}
	a, r := c.Advice, c.Reference
	if r.Start == nil || a.Start == nil || !a.Start.Before(*r.Start) {
		t.Fatalf("start advice %v reference %v", a.Start, r.Start)
	}
	if !a.ReachesConservative || *a.ExpectedAdvantage.Conservative < ClimateMinSaving ||
		*a.ExpectedAdvantage.Conservative < ClimateMinShare*math.Abs(*r.ExpectedCost.Conservative) {
		t.Fatalf("gate rests on %+v", a)
	}
	// equal end state, or the difference settled as energy
	for _, k := range []func(Scenarios) *float64{func(s Scenarios) *float64 { return s.Median }, func(s Scenarios) *float64 { return s.Conservative }} {
		if d := *k(r.EndC) - *k(a.EndC); d > EndTolC && *k(a.SettledKWh) <= 0 {
			t.Fatalf("advice ends %.2f °C colder unsettled", d)
		}
	}
	// the extra loss of being warm earlier is in the vector: more energy
	if *a.ExpectedKWh.Median <= *r.ExpectedKWh.Median {
		t.Fatalf("preheat energy %v not above reference %v", *a.ExpectedKWh.Median, *r.ExpectedKWh.Median)
	}
	if c.ForecastID == nil || c.AdviceForecastID == nil || len(f.records) != 2 {
		t.Fatalf("recorded %+v", f.records)
	}
	if f.records[0].kind != thermal.KindPrognosis || f.records[1].kind != thermal.KindStrategy || f.records[1].strategy != StrategyEarlier ||
		f.records[1].v.Gate != ClimateFirm || f.records[0].v.Gate != ClimateFirm || f.records[1].v.ExpectedCost == nil {
		t.Fatalf("recorded %+v", f.records)
	}
	if f.forecasts != 1 {
		t.Fatalf("history read %d times, want once per zone", f.forecasts)
	}
	if c.PriceRevision == "" || c.Weather.Revision == nil || *c.Weather.Revision != 42 || c.ProfileRevision != 7 || !c.WeatherFresh {
		t.Fatalf("revisions %+v", c)
	}
	if c.ValidUntil.After(*a.ActAt) {
		t.Fatalf("valid until %v after the action %v", c.ValidUntil, a.ActAt)
	}
}

// Every amount is the cost engine's: the strategy's kWh vector (with a
// settled shortfall) priced by costs.PriceSet.Run, no second formula (R3).
func TestClimateCostCrossCheck(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	res := buildClimate(t, calc, f, now, Settings{ImportOnly: true})
	c := res.Climate[0]
	set, err := calc.PriceSet(context.Background(), "p1", now.Truncate(costs.SlotStep), now.Add(2*ClimateHorizon), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range []*ClimateStrategy{c.Reference, c.Advice} {
		vec := append([]float64(nil), st.KWh...)
		vec[len(vec)-1] += *st.SettledKWh.Median
		run, ok := set.Run(st.KWhStart, vec)
		if !ok || !run.Known || *st.ExpectedCost.Median != math.Round(run.EUR*100)/100 {
			t.Fatalf("%s: cost %v, engine %+v", st.Name, *st.ExpectedCost.Median, run)
		}
		sum := 0.0
		for _, x := range vec {
			sum += x
		}
		if math.Abs(sum-*st.ExpectedKWh.Median) > 1e-3 {
			t.Fatalf("%s: kWh %v vs vector %v", st.Name, *st.ExpectedKWh.Median, sum)
		}
	}
	if *c.Advice.ExpectedAdvantage.Median != math.Round((*c.Reference.ExpectedCost.Median-*c.Advice.ExpectedCost.Median)*100)/100 {
		t.Fatalf("advantage %+v", c.Advice.ExpectedAdvantage)
	}
	if c.Prognosis.ExpectedCost == nil || *c.Prognosis.ExpectedCost != *c.Reference.ExpectedCost.Median {
		t.Fatalf("prognosis cost %+v", c.Prognosis)
	}
}

// Flat prices: no strategy is cheaper enough. No saving advice, but the
// prognosis with the own schedule: temperature at the target, warm-up
// time, energy and cost (R1).
func TestClimatePrognosisWithoutAdvice(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 150, 150, 10*time.Minute, true)
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.Gate != ClimateNone || c.ReasonCode != ClimateReasonNoAdvantage || c.Advice != nil {
		t.Fatalf("gate %s %s", c.Gate, c.ReasonCode)
	}
	p := c.Prognosis
	if !p.Available || p.AtTarget == nil || p.WarmUp == nil || p.WarmUp.Minutes <= 0 || p.ExpectedKWh == nil || p.ExpectedCost == nil {
		t.Fatalf("prognosis %+v", p)
	}
	if p.AtTarget.Median < 19-c.BandC-1e-9 || p.AtTarget.Conservative > p.AtTarget.Median {
		t.Fatalf("at target %+v", p.AtTarget)
	}
	if len(f.records) != 1 || f.records[0].kind != thermal.KindPrognosis || f.records[0].v.Gate != ClimateNone {
		t.Fatalf("recorded %+v", f.records)
	}
}

// Where the model is not better than a baseline, the temperature at the
// target is unknown with its reason, never an estimate (§8).
func TestClimatePrognosisHiddenHorizon(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 150, 150, 10*time.Minute, true)
	for i := range f.in.Model.Horizons {
		f.in.Model.Horizons[i].Show = f.in.Model.Horizons[i].Hours < 12
	}
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.Prognosis.AtTarget != nil || c.Prognosis.AtTargetReason == "" {
		t.Fatalf("prognosis %+v", c.Prognosis)
	}
}

// No advice without a fresh forecast; the prognosis stays.
func TestClimateStaleForecast(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 4*time.Hour, true)
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.Gate != ClimateNone || c.ReasonCode != ClimateReasonStale || c.WeatherFresh || !c.Prognosis.Available {
		t.Fatalf("gate %s %s %+v", c.Gate, c.ReasonCode, c.Prognosis)
	}
	// a horizon the forecast does not cover (persistence) is not fresh either
	calc, f, now = climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	f.in.OutdoorSource = thermal.OutdoorPersistence
	if c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]; c.ReasonCode != ClimateReasonStale {
		t.Fatalf("persistence: %s", c.ReasonCode)
	}
}

// No advice without known prices for every quarter hour with energy; the
// prognosis says its cost is unknown.
func TestClimateUnknownPrices(t *testing.T) {
	d := day(2027, 1, 12)
	eur := make([]float64, 3*96)
	for i := range eur {
		eur[i] = 150
		if at := d.Add(time.Duration(i) * costs.SlotStep); at.Sub(d.AddDate(0, 0, 1)).Hours() >= 5 && at.Sub(d.AddDate(0, 0, 1)).Hours() < 6 {
			eur[i] = unknown
		}
	}
	_, calc := worldStore(t, d, eur...)
	now := d.Add(18 * time.Hour)
	f := &fakeClimate{zone: climateZone(), in: climateInputs(now, now.Add(-10*time.Minute), climateModel(true))}
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.Gate != ClimateNone || c.ReasonCode != ClimateReasonPrices || c.Prognosis.ExpectedCost != nil || c.Prognosis.CostReason == "" {
		t.Fatalf("gate %s %s %+v", c.Gate, c.ReasonCode, c.Prognosis)
	}
}

// Without a meter there is no energy and no amount: "onbekend" with the
// reason, never an estimate.
func TestClimateNoMeter(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, false)
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.Gate != ClimateNone || c.ReasonCode != ClimateReasonNoEnergy || c.Prognosis.ExpectedKWh != nil || c.Prognosis.EnergyReason == "" ||
		c.Prognosis.WarmUp == nil {
		t.Fatalf("gate %s %s %+v", c.Gate, c.ReasonCode, c.Prognosis)
	}
}

// Without the import-only statement the cost is conditional: the advice is
// shown with that flag, but never notified (as the appliance advice).
func TestClimateConditionalNotNotified(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	res := buildClimate(t, calc, f, now, Settings{})
	c := res.Climate[0]
	if c.Advice == nil || !c.Advice.Conditional {
		t.Fatalf("advice %+v", c.Advice)
	}
	if n := Notices(res, *c.Advice.ActAt, ams, map[string]bool{}); len(n) != 0 {
		t.Fatalf("conditional notified: %+v", n)
	}
}

// A firm, final advice of a zone that asked for it is notified within
// NoticeLead of its action, once per zone and day.
func TestClimateNotice(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	res := buildClimate(t, calc, f, now, Settings{ImportOnly: true})
	c := res.Climate[0]
	at := *c.Advice.ActAt
	if n := Notices(res, at.Add(-NoticeLead-time.Minute), ams, map[string]bool{}); len(n) != 0 {
		t.Fatalf("too early: %+v", n)
	}
	sent := map[string]bool{}
	n := Notices(res, at.Add(-time.Hour), ams, sent)
	if len(n) != 1 || n[0].ZoneID != "z1" || !strings.Contains(n[0].Body, "verwacht voordeel") || strings.Contains(strings.ToLower(n[0].Body), "bespaard") {
		t.Fatalf("notices %+v", n)
	}
	sent[n[0].Key] = true
	if n := Notices(res, at.Add(-30*time.Minute), ams, sent); len(n) != 0 {
		t.Fatalf("twice: %+v", n)
	}
	res.Climate[0].Notify = false
	if n := Notices(res, at.Add(-time.Hour), ams, map[string]bool{}); len(n) != 0 {
		t.Fatalf("not asked: %+v", n)
	}
}

// A coupled zone gets no firm advice (§5.4).
func TestClimateCoupledIndicative(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	f.zone.Config.CoupledWith = []string{"z2"}
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.Gate != ClimateIndicative || c.ReasonCode != ClimateReasonCoupled {
		t.Fatalf("gate %s %s", c.Gate, c.ReasonCode)
	}
}

// Only the median reaches the target: indicative, never firm; no
// percentages anywhere (scenarios, not probabilities).
func TestClimateConservativeMissesIndicative(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	// a slow conservative response: the p10 rise is far below the median
	f.in.Model.Sources[0].Rise = [3]*thermal.Range{{Med: 0.8, P10: 0.1, P90: 1.0}, {Med: 1.5, P10: 0.2, P90: 1.8}, {Med: 2.2, P10: 0.3, P90: 2.6}}
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.Gate == ClimateFirm {
		t.Fatalf("firm without the conservative scenario: %+v", c.Advice)
	}
	raw, _ := json.Marshal(c)
	if strings.Contains(string(raw), "%") {
		t.Fatalf("percentage in %s", raw)
	}
}

// A blocked prognosis (no k learned yet) gives no advice, says why, and is
// not recorded.
func TestClimateBlockedPrognosis(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	f.in.Model.K = nil
	f.zone.Status = thermal.StatusBuilding
	f.zone.Progress = []thermal.Progress{{Field: thermal.FieldK, Seen: 3, Needed: 5}}
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.Gate != ClimateNone || c.ReasonCode != ClimateReasonNoPrognosis || c.Prognosis.Available || c.Prognosis.Reason == "" ||
		len(c.Learning.Progress) != 1 || len(f.records) != 0 {
		t.Fatalf("%+v records %d", c, len(f.records))
	}
}

// The words of the climate advice: amounts are expected, never saved (R4).
func TestClimateWording(t *testing.T) {
	for _, prices := range [][3]float64{{150, 10, 600}, {150, 150, 150}} {
		calc, f, now := climateSetup(t, prices[0], prices[1], prices[2], 10*time.Minute, true)
		f.zone.Config.Sources = append(f.zone.Config.Sources, thermal.Source{Kind: thermal.SourceCV})
		c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		low := strings.ToLower(string(raw))
		for _, bad := range []string{"bespaard", "saved", "saving", "gerealiseerd", "realised"} {
			if strings.Contains(low, bad) {
				t.Fatalf("%q in %s", bad, raw)
			}
		}
		if !strings.Contains(low, "expected_advantage") || !strings.Contains(low, "expected_cost") {
			t.Fatalf("expected_* missing: %s", raw)
		}
		// the CV is listed, never compared (its gas is not measured)
		cv := false
		for _, a := range c.Alternatives {
			if a.Name == StrategyCV {
				cv = !a.Compared && a.Reason != ""
			}
		}
		if !cv {
			t.Fatalf("cv alternative %+v", c.Alternatives)
		}
	}
}

// A strategy that ends colder than the reference gets the energy to make
// the shortfall up (kWh per °C), priced in its last quarter hour; without
// that number it is not compared and gets no advantage.
func TestClimateEndStateSettled(t *testing.T) {
	d := day(2027, 1, 12)
	set := world(t, d, 100, 100, 100, 100)
	w := window{prices: set, n: 4, source: thermal.SourceModel{Key: acKey, KWhPerC: fv(0.5)}}
	pred := thermal.Prediction{KWhStart: d, KWh: []float64{1, 0, 0, 0}, KWhConservative: []float64{1, 0, 0, 0}, KWhFavourable: []float64{1, 0, 0, 0}}
	// the end states come from the internal path (shown or not)
	ending := func(med, cons, fav float64) thermal.Prediction {
		p := pred
		p.Path.Median, p.Path.Conservative, p.Path.Favourable = []float64{0, 0, 0, med}, []float64{0, 0, 0, cons}, []float64{0, 0, 0, fav}
		return p
	}
	ref := ClimateStrategy{pred: ending(20, 20, 20)}
	w.price(&ref, nil)
	cold := ClimateStrategy{pred: ending(19.5, 19.9, 19.0)}
	w.price(&cold, &ref)
	if !cold.Compared || *cold.SettledKWh.Median != 0.25 || *cold.SettledKWh.Conservative != 0 || *cold.SettledKWh.Favourable != 0.5 {
		t.Fatalf("settled %+v", cold.SettledKWh)
	}
	run, _ := set.Run(d, []float64{1, 0, 0, 0.25})
	if *cold.ExpectedCost.Median != math.Round(run.EUR*100)/100 || *cold.ExpectedAdvantage.Median >= 0 {
		t.Fatalf("cost %v want %v, advantage %v", *cold.ExpectedCost.Median, run.EUR, *cold.ExpectedAdvantage.Median)
	}
	w.source.KWhPerC = nil
	unknownC := ClimateStrategy{pred: cold.pred}
	w.price(&unknownC, &ref)
	if unknownC.Compared || unknownC.ExpectedAdvantage.Median != nil || w.gateOf(&unknownC, &ref, 0.1, true) != ClimateNone {
		t.Fatalf("compared without kWh per °C: %+v", unknownC)
	}
}

// Thresholds: at least max(€ 0,10, the user's) and 10 % of the reference,
// also with negative prices (a negative reference cost).
func TestClimateWorth(t *testing.T) {
	cases := []struct {
		adv, ref, min float64
		want          bool
	}{
		{0.15, 0.73, 0.10, true},
		{0.09, 0.73, 0.10, false},
		{0.15, 2.00, 0.10, false}, // under 10 %
		{0.15, 0.73, 0.20, false}, // the user's threshold
		{0.15, -0.40, 0.10, true}, // negative prices
	}
	for _, c := range cases {
		if got := worth(fv(c.adv), fv(c.ref), c.min); got != c.want {
			t.Errorf("worth(%v, %v, %v) = %v", c.adv, c.ref, c.min, got)
		}
	}
	if worth(nil, fv(1), 0.1) || worth(fv(1), nil, 0.1) {
		t.Fatal("unknown amounts are worth nothing")
	}
}

// Electricity and gas together: electricity through PriceSet.Run, gas
// through PriceSet.Gas, the sum and nothing else; without a gas price the
// cost is not known.
func TestClimatePriceRunGas(t *testing.T) {
	d := day(2027, 1, 12)
	st, calc := worldStore(t, d, 100, 120, 140, 160)
	ctx := context.Background()
	set, err := calc.PriceSet(ctx, "p1", d, d.Add(time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	if rc := priceRun(set, d, []float64{0.5, 0.5, 0, 0}, []float64{0.1, 0, 0, 0}); rc.Known {
		t.Fatalf("gas without a price is known: %+v", rc)
	}
	if err := st.SavePrices(ctx, prices.GasMarket, []store.MarketPrice{{Start: d.Add(-18 * time.Hour), Duration: 24 * time.Hour, Value: 0.5, Source: "test"},
		{Start: d.Add(6 * time.Hour), Duration: 24 * time.Hour, Value: 0.5, Source: "test"}}); err != nil {
		t.Fatal(err)
	}
	if set, err = calc.PriceSet(ctx, "p1", d, d.Add(time.Hour), true); err != nil {
		t.Fatal(err)
	}
	kwh, m3 := []float64{0.5, 0.5, 0, 0}, []float64{0.1, 0, 0.2, 0}
	rc := priceRun(set, d, kwh, m3)
	run, _ := set.Run(d, kwh)
	g0, ok0 := set.Gas(d)
	g2, ok2 := set.Gas(d.Add(30 * time.Minute))
	if !ok0 || !ok2 || !rc.Known || math.Abs(rc.EUR-(run.EUR+0.1*g0+0.2*g2)) > 1e-12 {
		t.Fatalf("got %+v, run %v gas %v %v", rc, run.EUR, g0, g2)
	}
}

// The heating source is already on: temporarily not heating within the
// night minimum is offered, resuming at the latest start for the target.
func TestClimatePause(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	f.in.States = []thermal.SourceState{{Key: acKey, Mode: thermal.ModeHeat, Known: true, On: true, OnFor: 3 * time.Hour, Setpoint: fv(20)}}
	f.zone.Config.Comfort.NightMinC = fv(15)
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	var pause *ClimateStrategy
	for i := range c.Alternatives {
		if c.Alternatives[i].Name == StrategyPause {
			pause = &c.Alternatives[i]
		}
	}
	if pause == nil || pause.Start == nil || !pause.Start.After(now) || pause.ActAt == nil || !pause.ActAt.Equal(f.in.AsOf) {
		t.Fatalf("pause %+v (alternatives %d, gate %s %s)", pause, len(c.Alternatives), c.ReasonCode, c.Reason)
	}
	if pause.Gate != ClimateNone && *pause.MinC.Median < 15 {
		t.Fatalf("pause below the night minimum: %+v", pause.MinC)
	}
	if pause.Compared && *pause.ExpectedKWh.Median >= *c.Reference.ExpectedKWh.Median {
		t.Fatalf("pause uses no less energy: %v vs %v", *pause.ExpectedKWh.Median, *c.Reference.ExpectedKWh.Median)
	}
}

// No flexibility: no alternative is generated.
func TestClimateNoFlex(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	f.zone.Config.Comfort.Flex = thermal.Flex{}
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.ReasonCode != ClimateReasonNoFlex || c.Advice != nil {
		t.Fatalf("%s %+v", c.ReasonCode, c.Advice)
	}
}

// The notifier sends a firm climate advice of a zone that asked for it
// once, recorded before it is sent, also when no appliance asks for
// notices.
func TestNotifierClimateOnce(t *testing.T) {
	ctx := context.Background()
	d := day(2027, 1, 12)
	st, calc := climateWorld(t, d, 150, 10, 600)
	f := &fakeClimate{zone: climateZone(), in: climateInputs(d, d, climateModel(true)), live: true}
	f.zone.Config.Comfort.Flex.EarlierMin = 240
	now := d.AddDate(0, 0, 1).Add(time.Hour + 30*time.Minute)
	var sent []Notice
	n := &Notifier{
		Env: func(Settings) (Env, error) {
			return Env{Calc: calc, Meter: "p1", Appliances: func(context.Context) ([]appliance.Effective, error) { return nil, nil }, Climate: f}, nil
		},
		Store: st,
		Send:  func(_ context.Context, nt Notice) error { sent = append(sent, nt); return nil },
		Loc:   ams,
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:   func() time.Time { return now },
	}
	set, err := LoadStored(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	set.Settings.ImportOnly = true
	if _, err := SaveStored(ctx, st, set.Revision, set.Settings, nil); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := n.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 1 || sent[0].ZoneID != "z1" || !strings.HasPrefix(sent[0].Key, "climate:z1|") {
		t.Fatalf("sent %+v", sent)
	}
	f.zone.Config.Comfort.Notify = false
	now = now.Add(24 * time.Hour)
	if err := n.Tick(ctx); err != nil || len(sent) != 1 {
		t.Fatalf("zone without notify: %v %d", err, len(sent))
	}
}

// The advice build with the climate of one zone stays well inside the
// 300 ms of §8 (strategies on frozen inputs, one history read per zone).
func BenchmarkClimateBuild(b *testing.B) {
	d := day(2027, 1, 12)
	eur := make([]float64, 3*96)
	for i := range eur {
		eur[i] = 150
	}
	_, calc := worldStore(b, d, eur...)
	now := d.Add(18 * time.Hour)
	f := &fakeClimate{zone: climateZone(), in: climateInputs(now, now.Add(-10*time.Minute), climateModel(true))}
	f.zone.Config.Comfort.Flex = thermal.Flex{EarlierMin: 240, LaterMin: 240}
	env := Env{Calc: calc, Meter: "p1", Appliances: func(context.Context) ([]appliance.Effective, error) { return nil, nil }, Climate: f}
	for b.Loop() {
		if _, err := Build(context.Background(), env, Settings{ImportOnly: true}, now, ams); err != nil {
			b.Fatal(err)
		}
	}
}

// Without the import-only statement the cost rests on feed-in not known
// yet: the advice is at most indicative, with its own reason code, and
// says it is conditional (the PWA's shared conditional text).
func TestClimateConditionalIndicative(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	c := buildClimate(t, calc, f, now, Settings{}).Climate[0]
	if c.Gate != ClimateIndicative || c.ReasonCode != ClimateReasonConditional || c.Advice == nil || !c.Advice.Conditional {
		t.Fatalf("gate %s %s advice %+v", c.Gate, c.ReasonCode, c.Advice)
	}
	for _, a := range c.Alternatives {
		if a.Gate == ClimateFirm {
			t.Fatalf("firm conditional alternative %+v", a)
		}
	}
}

// Where the model curve is not shown, the core hides every number there:
// no temperatures at the target or the end, no "reaches", never firm, and
// no warm-up from a hidden start.
func TestClimateHiddenValuesNull(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	for i := range f.in.Model.Horizons {
		f.in.Model.Horizons[i].Show = f.in.Model.Horizons[i].Hours < 12
	}
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.Gate != ClimateNone || c.Advice != nil {
		t.Fatalf("advice on a hidden horizon: %s %+v", c.Gate, c.Advice)
	}
	for _, st := range append([]ClimateStrategy{*c.Reference}, c.Alternatives...) {
		if st.AtTargetC != (Scenarios{}) || st.EndC != (Scenarios{}) || st.MinC != (Scenarios{}) || st.ReachesMedian || st.ReachesConservative {
			t.Fatalf("%s shows hidden values: %+v %+v %+v", st.Name, st.AtTargetC, st.EndC, st.MinC)
		}
	}
	if c.Prognosis.WarmUp != nil || c.Prognosis.WarmUpReason == "" {
		t.Fatalf("warm-up %+v %q", c.Prognosis.WarmUp, c.Prognosis.WarmUpReason)
	}
	// energy and cost do not hang on the shown curve (R1)
	if p := c.Prognosis; p.ExpectedKWh == nil || p.ExpectedCost == nil || p.EnergyReason != "" || c.Reference.ExpectedKWh.Median == nil ||
		c.Reference.ExpectedCost.Median == nil || !c.Reference.Compared {
		t.Fatalf("energy or cost hidden with the curve: %+v %+v", p, c.Reference)
	}
	// before any horizon backtest nothing is shown, yet energy and cost are
	calc, f, now = climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	f.in.Model.Horizons = nil
	c = buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if p := c.Prognosis; p.ExpectedKWh == nil || p.ExpectedCost == nil || p.AtTarget != nil {
		t.Fatalf("no backtest yet: %+v", p)
	}
}

// The lowest temperature before the target is unknown when a step before
// it is hidden.
func TestClimateMinCHiddenStep(t *testing.T) {
	w := window{n: 3, idx: 2, limitC: 18}
	p := thermal.Prediction{Gate: thermal.GateOK, Show: []bool{true, false, true}}
	p.Path.Median, p.Path.Conservative, p.Path.Favourable = []float64{19, 15, 19}, []float64{19, 15, 19}, []float64{19, 15, 19}
	st := w.scenarios(&ClimateStrategy{}, p)
	if st.MinC != (Scenarios{}) || st.AtTargetC.Median == nil {
		t.Fatalf("min over a hidden step: %+v", st.MinC)
	}
	p.Show[1] = true
	if st := w.scenarios(&ClimateStrategy{}, p); st.MinC.Median == nil || *st.MinC.Median != 15 {
		t.Fatalf("min %+v", st.MinC)
	}
}

// A zone that only cools says why there is no temperature at a target.
func TestClimateCoolingAtTargetReason(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 150, 150, 10*time.Minute, true)
	f.in.Model.Sources[0].Mode = thermal.ModeCool
	f.in.Model.Sources[0].Rise = [3]*thermal.Range{{Med: -0.8, P10: -0.6, P90: -1.0}, {Med: -1.5, P10: -1.2, P90: -1.8}, {Med: -2.2, P10: -1.8, P90: -2.6}}
	f.in.States[0].Mode = thermal.ModeCool
	f.zone.Config.Comfort.CoolMaxC = fv(18)
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.Prognosis.AtTarget != nil || c.Prognosis.AtTargetReason == "" {
		t.Fatalf("prognosis %+v", c.Prognosis)
	}
}

// An "off" point of the schedule (MinTargetC, or at or below the night
// minimum) is no target: the advice works for the next real one.
func TestClimateOffIsNoTarget(t *testing.T) {
	for _, offC := range []float64{thermal.MinTargetC, 16} {
		calc, f, now := climateSetup(t, 150, 150, 150, 10*time.Minute, true)
		every := []int{1, 2, 3, 4, 5, 6, 7}
		f.zone.Config.Comfort.Schedule = []thermal.ComfortPeriod{{Days: every, At: "07:00", TargetC: 19}, {Days: every, At: "20:00", TargetC: offC}}
		f.zone.Config.Comfort.NightMinC = fv(16)
		c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
		if c.Target == nil || c.Target.TargetC != 19 {
			t.Fatalf("off %v: target %+v", offC, c.Target)
		}
	}
}

// failingClimate is the thermal port failing where asked.
type failingClimate struct {
	*fakeClimate
	zones, record error
}

func (f failingClimate) Zones(ctx context.Context) ([]thermal.ZoneView, error) {
	if f.zones != nil {
		return nil, f.zones
	}
	return f.fakeClimate.Zones(ctx)
}

func (f failingClimate) Record(ctx context.Context, kind, strategy string, p thermal.Prediction, in thermal.Inputs, v thermal.Verdict) (int64, bool, error) {
	if f.record != nil {
		return 0, false, f.record
	}
	return f.fakeClimate.Record(ctx, kind, strategy, p, in, v)
}

// A failing climate port degrades the climate part only: the advice is
// built with an empty climate and its status; a failed record keeps the
// zone's advice; the notifier goes on for the appliances.
func TestClimateFailureDegrades(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	apps := func(context.Context) ([]appliance.Effective, error) { return nil, nil }
	env := Env{Calc: calc, Meter: "p1", Appliances: apps, Climate: failingClimate{fakeClimate: f, zones: errors.New("disk")}, Log: quiet}
	res, err := Build(context.Background(), env, Settings{ImportOnly: true}, now, ams)
	if err != nil || res.ClimateStatus != ClimateStatusError || res.ClimateReason == "" || res.Climate == nil || len(res.Climate) != 0 || res.Profiles == nil {
		t.Fatalf("%v %+v", err, res)
	}
	env.Climate = failingClimate{fakeClimate: f, record: errors.New("disk")}
	res, err = Build(context.Background(), env, Settings{ImportOnly: true}, now, ams)
	if err != nil || res.ClimateStatus != ClimateStatusOK || len(res.Climate) != 1 || res.Climate[0].Advice == nil || res.Climate[0].ForecastID != nil {
		t.Fatalf("record failure: %v %+v", err, res)
	}
	st, _ := climateWorld(t, day(2027, 1, 12), 150, 10, 600)
	n := &Notifier{
		Env: func(Settings) (Env, error) {
			return Env{Calc: calc, Meter: "p1", Appliances: apps, Climate: failingClimate{fakeClimate: f, zones: errors.New("disk")}}, nil
		},
		Store: st, Send: func(context.Context, Notice) error { return nil }, Loc: ams, Log: quiet, Now: func() time.Time { return now },
	}
	if err := n.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
}

// A zone without a meter and with only the user's own values says so:
// no "geleerd profiel", no meter, no spread of a single value; the energy
// and the cost say they rest on the user's assumption.
func TestClimateExplainOwnValues(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, false)
	m := &f.in.Model
	m.KOrigin = thermal.ValueManual
	m.K = &thermal.Range{Med: 0.02, P10: 0.02, P90: 0.02}
	s := &m.Sources[0]
	s.Rise = [3]*thermal.Range{nil, {Med: 1.5, P10: 1.5, P90: 1.5}, nil}
	s.KWhPerH, s.AfterKWh = fv(1.2), fv(0.02)
	s.Origins = map[string]string{thermal.FieldRise60: thermal.ValuePinned, thermal.FieldKWhPerH: thermal.ValueManual, thermal.FieldAfterKWh: thermal.ValueManual}
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	text := strings.Join(c.Explanation, " ")
	for _, bad := range []string{"geleerd", "eigen meter van", "gemeten", "spreiding"} {
		if strings.Contains(text, bad) {
			t.Fatalf("%q in %q", bad, text)
		}
	}
	if !strings.Contains(text, "aanname") || !strings.Contains(text, "geen eigen meter") || !strings.Contains(text, "1,20 kWh") {
		t.Fatalf("explanation %q", text)
	}
	if c.Prognosis.ExpectedKWh == nil || c.Prognosis.EnergyOrigin != thermal.ValueManual || c.Reference.EnergyOrigin != thermal.ValueManual {
		t.Fatalf("energy origin %+v / %q", c.Prognosis, c.Reference.EnergyOrigin)
	}
	// learned and metered: the meter, the spread and the profile
	calc, f, now = climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	c = buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	text = strings.Join(c.Explanation, " ")
	if !strings.Contains(text, "geleerd profiel") || !strings.Contains(text, "spreiding 1,2–1,8") || !strings.Contains(text, "eigen meter") ||
		c.Prognosis.EnergyOrigin != thermal.ValueLearned {
		t.Fatalf("learned explanation %q %q", text, c.Prognosis.EnergyOrigin)
	}
}

// A zone whose sensor is not representative (return air) carries that
// sensor and its own reason code, so every surface uses one rule.
func TestClimateSensorNotRepresentative(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	f.in.Model.SensorClass, f.in.Model.Representative = thermal.SensorReturnAir, false
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.ReasonCode != ClimateReasonSensor || c.Sensor.Class != thermal.SensorReturnAir || c.Sensor.Representative || c.Prognosis.Available {
		t.Fatalf("%s %+v %+v", c.ReasonCode, c.Sensor, c.Prognosis)
	}
	if !strings.Contains(c.Reason, "retourlucht") || c.Prognosis.Reason != c.Reason {
		t.Fatalf("reason %q / %q", c.Reason, c.Prognosis.Reason)
	}
	// also while the profile is still learning (the gate's first reason)
	calc, f, now = climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	f.in.Model.SensorClass, f.in.Model.Representative, f.in.Model.K = thermal.SensorReturnAir, false, nil
	if c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]; c.ReasonCode != ClimateReasonSensor ||
		!strings.Contains(c.Reason, "retourlucht") || strings.Contains(c.Reason, "geleerd") {
		t.Fatalf("learning zone: %s %q", c.ReasonCode, c.Reason)
	}
	calc, f, now = climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	c = buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	if c.Sensor.Class != thermal.SensorRoom || !c.Sensor.Representative {
		t.Fatalf("room sensor %+v", c.Sensor)
	}
}

// With the energy per hour known but the after-run not yet, the energy and
// cost reasons say exactly that (not "no meter").
func TestClimateEnergyReasonAfterrun(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
	f.in.Model.Sources[0].AfterKWh = nil
	every := []int{1, 2, 3, 4, 5, 6, 7}
	f.zone.Config.Comfort.Schedule = []thermal.ComfortPeriod{{Days: every, At: "07:00", TargetC: 19}, {Days: every, At: "12:00", TargetC: 15}}
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	p := c.Prognosis
	if p.ExpectedKWh != nil || !strings.Contains(p.EnergyReason, "naloop") || !strings.Contains(p.CostReason, "naloop") ||
		strings.Contains(p.EnergyReason, "meter") || c.ReasonCode != ClimateReasonNoEnergy || !strings.Contains(c.Reason, "naloop") {
		t.Fatalf("%q / %q / %q", p.EnergyReason, p.CostReason, c.Reason)
	}
	calc, f, now = climateSetup(t, 150, 10, 600, 10*time.Minute, false)
	if p := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0].Prognosis; !strings.Contains(p.EnergyReason, "geen eigen meter") {
		t.Fatalf("no meter: %q", p.EnergyReason)
	}
}

// A zone heated only by the CV has no energy or cost of its own (its gas
// counts house-wide): both stay unknown with that reason, and the advice
// stops at no energy, never "your schedule is already the cheapest".
func TestClimateCVOnlyNoEnergy(t *testing.T) {
	calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, false)
	cv := thermal.Source{Kind: thermal.SourceCV, DeviceID: "ketel"}
	f.zone.Config.Sources = []thermal.Source{cv}
	s := &f.in.Model.Sources[0]
	s.Key, s.Kind, s.DeviceID = cv.Key(), thermal.SourceCV, "ketel"
	f.in.States[0].Key = cv.Key()
	c := buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	p := c.Prognosis
	if !p.Available || p.ExpectedKWh != nil || p.ExpectedCost != nil || !strings.Contains(p.EnergyReason, "hele woning") ||
		!strings.Contains(p.CostReason, "hele woning") {
		t.Fatalf("prognosis %+v", p)
	}
	if c.ReasonCode != ClimateReasonNoEnergy || c.Gate != ClimateNone || strings.Contains(c.Reason, "goedkoopst") || !strings.Contains(c.Reason, "hele woning") {
		t.Fatalf("gate %s %s %q", c.Gate, c.ReasonCode, c.Reason)
	}
}

// SA #181: an after-run that falls while another source is on was never
// measured (the after-run is learned with every source off), so the
// advice that rests on it is at most indicative, with its own reason.
func TestClimateAfterrunOverlapIndicative(t *testing.T) {
	run := func(acOffFor time.Duration) ClimateAdvice {
		calc, f, now := climateSetup(t, 150, 10, 600, 10*time.Minute, true)
		// an electric radiator stays on at a low setpoint as background heat
		rad := thermal.Source{Kind: thermal.SourceRadiator, DeviceID: "rad"}
		f.zone.Config.Sources = append(f.zone.Config.Sources, rad)
		f.in.Model.Sources = append(f.in.Model.Sources, thermal.SourceModel{Key: rad.Key(), Kind: thermal.SourceRadiator, Mode: thermal.ModeHeat,
			DeviceID: "rad", Rise: [3]*thermal.Range{nil, {Med: 0.5, P10: 0.4, P90: 0.6}, nil}, KWhPerH: fv(0.5), AfterKWh: fv(0.05), Metered: true})
		f.in.States = append(f.in.States, thermal.SourceState{Key: rad.Key(), Mode: thermal.ModeHeat, Known: true, On: true, OnFor: time.Hour, Setpoint: fv(12)})
		f.in.States[0].OffFor = acOffFor
		return buildClimate(t, calc, f, now, Settings{ImportOnly: true}).Climate[0]
	}
	// the airco off for hours: its after-run is over, the advice stays firm
	if c := run(3 * time.Hour); c.Gate != ClimateFirm || c.ReasonCode != "" {
		t.Fatalf("without overlap: gate %s %s %q", c.Gate, c.ReasonCode, c.Reason)
	}
	// the airco switched off ten minutes ago: its after-run falls while the
	// radiator is on
	c := run(10 * time.Minute)
	if c.Gate != ClimateIndicative || c.ReasonCode != ClimateReasonAfterrun || !strings.Contains(c.Reason, "naloop") {
		t.Fatalf("gate %s %s %q", c.Gate, c.ReasonCode, c.Reason)
	}
	for _, a := range c.Alternatives {
		if a.Gate == ClimateFirm {
			t.Fatalf("firm alternative %s", a.Name)
		}
	}
}

func TestRuneFlowClimateAndApplianceRepriced(t *testing.T) {
	ctx := context.Background()
	d := day(2027, 1, 12)
	now := d.Add(18 * time.Hour)
	st, calc := worldStore(t, d)
	f := &fakeClimate{zone: climateZone(), in: climateInputs(now, now.Add(-time.Minute), climateModel(true))}
	r := &prices.Release{Generated: now.Add(-time.Hour), Fetched: now}
	var actual []store.MarketPrice
	for i := range 48 {
		at := now.Add(time.Duration(i) * time.Hour)
		v := .15
		if i >= 8 && i < 10 {
			v = .01
		} else if i >= 10 && i < 15 {
			v = .60
		}
		r.Hours = append(r.Hours, prices.ForecastHour{Start: at, Value: v})
		actual = append(actual, store.MarketPrice{Start: at, Value: v * 1000, Duration: time.Hour})
	}
	env := Env{Calc: calc, Meter: "p1", Climate: f, Forecast: prices.Outlook{Release: r}, Appliances: func(context.Context) ([]appliance.Effective, error) { return nil, nil }}
	build := func() (*Result, DayAdvice) {
		res, err := Build(ctx, env, Settings{ImportOnly: true, RuneFlow: true}, now, ams)
		if err != nil {
			t.Fatal(err)
		}
		set, err := calc.PriceSet(ctx, "p1", now, now.Add(48*time.Hour), true)
		if err != nil {
			t.Fatal(err)
		}
		j := job(4)
		j.Deadline = "12:00"
		pa := Plan(j, set.WithForecast(r, now), []time.Time{d.AddDate(0, 0, 1)}, now, ams).Days[0]
		if pa.Best == nil || pa.Best.End.Hour() > 12 {
			t.Fatalf("deadline: %+v", pa)
		}
		return res, pa
	}
	res, pa := build()
	c := res.Climate[0]
	if len(res.Week) != 3 || res.Week[1].Forecast != 96 || res.Week[1].Gas != nil || !c.Forecast || c.Gate != ClimateIndicative || c.Advice == nil || !pa.Forecast || !pa.Provisional || pa.ShiftAdvised {
		t.Fatalf("before: %s %s %+v", c.Gate, c.Reason, pa)
	}
	if err := st.SavePrices(ctx, prices.Market, actual); err != nil {
		t.Fatal(err)
	}
	after, confirmed := build()
	ac := after.Climate[0]
	if ac.Forecast || ac.Gate != ClimateFirm || ac.PriceRevision == c.PriceRevision || confirmed.Forecast || confirmed.Provisional || !near(pa.Best.EUR, confirmed.Best.EUR) {
		t.Fatalf("after: %s %s %+v", ac.Gate, ac.Reason, confirmed)
	}
}
