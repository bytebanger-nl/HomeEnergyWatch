package advice

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

var ams = prices.Amsterdam

// unknown marks a quarter hour without a market price in world().
var unknown = math.NaN()

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, ams) }

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// world is the real cost engine on a fresh store: a dynamic contract from 1
// January of from's year (markup 2 ct, energy tax 10 ct, VAT 21%), complete
// measured quarter hours with no energy from 1 January up to from (so no
// netting position is unsure and no export is pending), and the market prices
// eur (EUR/MWh) from from in quarter hours, unknown ones left out. It returns the
// price set of those quarter hours.
// world is the set of a meter that takes power from the grid only, the
// assumption the shift tests rest on; scenario tests use worldWith.
func world(t *testing.T, from time.Time, eur ...float64) costs.PriceSet {
	t.Helper()
	return worldWith(t, from, true, eur...)
}

// worldWith is world with the import-only statement of the meter.
func worldWith(t *testing.T, from time.Time, importOnly bool, eur ...float64) costs.PriceSet {
	t.Helper()
	_, calc := worldStore(t, from, eur...)
	set, err := calc.PriceSet(context.Background(), "p1", from, from.Add(time.Duration(len(eur))*costs.SlotStep), importOnly)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// worldStore is world with the store and the calculator, for the Build and
// notifier tests.
func worldStore(t *testing.T, from time.Time, eur ...float64) (*store.Store, *costs.Calculator) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cs := &costs.Contracts{Store: st}
	if _, err := cs.Save(ctx, costs.Contract{Name: "Dynamisch", Start: from.Format("2006") + "-01-01", Type: costs.TypeDynamic,
		Electricity: costs.Electricity{MarkupCt: 2, TaxCt: 10}}); err != nil {
		t.Fatal(err)
	}
	// measured history (zero energy) from 1 January to the end of the prices:
	// the advice is computed at a moment inside that range
	var zeros []store.Quarter
	zero := 0.0
	end := from.Add(time.Duration(len(eur)) * costs.SlotStep)
	for q := time.Date(from.Year(), 1, 1, 0, 0, 0, 0, ams); q.Before(end); q = q.Add(costs.SlotStep) {
		zeros = append(zeros, store.Quarter{DeviceID: "p1", Start: q, ImportKWh: &zero, ExportKWh: &zero, Quality: "complete", Coverage: 1})
	}
	if err := st.SaveQuarters(ctx, zeros); err != nil {
		t.Fatal(err)
	}
	var rows []store.MarketPrice
	for i, v := range eur {
		if math.IsNaN(v) {
			continue
		}
		rows = append(rows, store.MarketPrice{Start: from.Add(time.Duration(i) * costs.SlotStep), Duration: costs.SlotStep, Value: v, Source: "test"})
	}
	if err := st.SavePrices(ctx, prices.Market, rows); err != nil {
		t.Fatal(err)
	}
	return st, &costs.Calculator{Store: st, Contracts: cs, Loc: ams, Now: func() time.Time { return from }}
}

// kwhCost is the import cost of one kWh at EUR/MWh p in a 2027 quarter hour
// (no netting): supply with VAT and markup, plus the energy tax.
func kwhCost(p float64) float64 { return p/1000*1.21 + 0.02 + 0.10 }

// --- planning

func TestCheapestWindowAndReference(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 100, 100, 300, 300, 300, 300)
	got := Plan(Profile{Name: "Boiler", DurationMin: 30, PowerKW: 2}, set, []time.Time{d}, d, ams).Days[0]
	// a 30 minute run of 1 kWh: the first two quarters at 100 EUR/MWh
	if got.Best == nil || !got.Best.Start.Equal(d) || !near(got.Best.EUR, 2*0.5*kwhCost(100)) {
		t.Fatalf("best %+v", got.Best)
	}
	if got.Reference == nil || !got.Reference.Start.Equal(d) || got.Provisional || got.Conditional || got.Reason != ReasonOK {
		t.Fatalf("day %+v", got)
	}
}

func TestSavingAndShiftThreshold(t *testing.T) {
	d := day(2027, 6, 10)
	// hour 1 is cheap, hour 0 expensive
	set := world(t, d, 400, 400, 400, 400, 50, 50, 50, 50)
	p := Profile{Name: "Wasmachine", DurationMin: 60, EnergyKWh: 1}
	got := Plan(p, set, []time.Time{d}, d, ams).Days[0]
	wantRef, wantBest := kwhCost(400), kwhCost(50)
	if got.Best == nil || !got.Best.Start.Equal(d.Add(time.Hour)) || !near(got.Best.EUR, wantBest) || !near(got.Reference.EUR, wantRef) {
		t.Fatalf("best %+v reference %+v", got.Best, got.Reference)
	}
	if !near(got.SavingEUR, wantRef-wantBest) || !got.ShiftAdvised {
		t.Fatalf("saving %v shift %v", got.SavingEUR, got.ShiftAdvised)
	}
	p.MinSavingEUR = 5
	if got = Plan(p, set, []time.Time{d}, d, ams).Days[0]; got.ShiftAdvised || got.Best == nil {
		t.Fatalf("threshold 5: shift %v best %v", got.ShiftAdvised, got.Best)
	}
}

func TestNegativePricesAreWindows(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 100, -50, -50, 100)
	got := Plan(Profile{Name: "Auto", DurationMin: 30, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
	// the two negative quarter hours; the tax and markup still apply, so the
	// cost is low but not below zero
	if got.Best == nil || !got.Best.Start.Equal(d.Add(15*time.Minute)) || !near(got.Best.EUR, kwhCost(-50)) {
		t.Fatalf("negative window %+v, want %.6f", got.Best, kwhCost(-50))
	}
}

// An unknown price is never part of a best window: runs after it are not
// decided, and the day says so instead of guessing.
func TestUnknownPriceStopsTheDecision(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 50, unknown, 50, 50)
	out := Plan(Profile{Name: "Boiler", DurationMin: 30, EnergyKWh: 1}, set, []time.Time{d}, d, ams)
	got := out.Days[0]
	if got.Best != nil || got.Reason != ReasonNotDecided {
		t.Fatalf("after a gap: %+v, want not decided", got)
	}
	if !out.DecidedUntil.Equal(d.Add(15 * time.Minute)) {
		t.Fatalf("decided until %v, want the gap at 00:15", out.DecidedUntil)
	}
	got = Plan(Profile{Name: "Boiler", DurationMin: 15, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
	if got.Best == nil || !got.Best.Start.Equal(d) {
		t.Fatalf("before the gap: %+v, want 00:00", got.Best)
	}
}

// A decided best run is provisional while a fitting run of the same day is
// still undecided: it could be cheaper, so it is not presented as cheapest and
// no shift is advised.
func TestBestIsProvisionalWhileCompetitorsAreUndecided(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 300, 300, 100, 100, unknown, 10, 10)
	got := Plan(Profile{Name: "Droger", DurationMin: 30, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
	if got.Best == nil || !got.Best.Start.Equal(d.Add(30*time.Minute)) {
		t.Fatalf("best %+v, want 00:30 among the decided runs", got.Best)
	}
	if !got.Provisional || got.ShiftAdvised {
		t.Fatalf("undecided competitors: provisional %v shift %v", got.Provisional, got.ShiftAdvised)
	}
}

// Reference is the earliest decided run; with the first price unknown there is
// no reference, never a later run standing in for "start now".
func TestReferenceIsEarliestDecided(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, unknown, 300, 100)
	got := Plan(Profile{Name: "Boiler", DurationMin: 15, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
	if got.Reference != nil {
		t.Fatalf("reference on an unknown price: %+v", got.Reference)
	}
}

func TestAvailabilityAndQuietHours(t *testing.T) {
	d := day(2027, 6, 10)
	values := make([]float64, 96)
	for i := range values {
		values[i] = 100
	}
	set := world(t, d, values...)
	now := d.Add(22 * time.Hour)
	// available 23:00-02:00: a run from 23:00 wraps midnight and is the first
	// of equal runs
	p := Profile{Name: "Vaatwas", DurationMin: 60, EnergyKWh: 1, From: "23:00", Until: "02:00"}
	got := Plan(p, set, []time.Time{d}, now, ams).Days[0]
	if got.Best == nil || got.Best.Start.Format("15:04") != "23:00" {
		t.Fatalf("availability: %+v", got.Best)
	}
	// quiet until 23:00: only runs from 23:00 on fit
	q := Profile{Name: "Auto", DurationMin: 60, EnergyKWh: 1, QuietFrom: "00:00", QuietUntil: "23:00"}
	if got := Plan(q, set, []time.Time{d}, d, ams).Days[0]; got.Best == nil || !got.Best.Start.Equal(d.Add(23*time.Hour)) {
		t.Fatalf("quiet until 23:00: %+v", got.Best)
	}
}

// B3 deadline: a run is judged against the deadline of the day it starts.
func TestDeadlineOfTheStartDay(t *testing.T) {
	d := day(2027, 6, 10)
	values := make([]float64, 96)
	for i := range values {
		values[i] = 100
	}
	set := world(t, d, values...)
	// done by 01:00: the first hour fits exactly
	if got := Plan(Profile{Name: "Vaatwas", DurationMin: 60, EnergyKWh: 1, Deadline: "01:00"}, set, []time.Time{d}, d, ams).Days[0]; got.Best == nil || !got.Best.Start.Equal(d) {
		t.Fatalf("deadline 01:00: %+v", got.Best)
	}
	// done by 00:45: no hour-long run ends in time
	if got := Plan(Profile{Name: "Vaatwas", DurationMin: 60, EnergyKWh: 1, Deadline: "00:45"}, set, []time.Time{d}, d, ams).Days[0]; got.Best != nil || got.Reason != ReasonNoFeasible {
		t.Fatalf("impossible deadline gave %+v", got)
	}
}

func TestDeadlineBelongsToTheStartDay(t *testing.T) {
	d := day(2026, 6, 10)
	if dl := dayDeadline(d.AddDate(0, 0, 1).Add(time.Hour), "01:00", ams); !dl.Equal(d.AddDate(0, 0, 1).Add(time.Hour)) {
		t.Fatalf("tomorrow's 01:00 deadline is %v", dl)
	}
	if dl := dayDeadline(d.Add(23*time.Hour), "00:00", ams); !dl.Equal(d.AddDate(0, 0, 1)) {
		t.Fatalf("00:00 deadline is %v", dl)
	}
}

// At 06:59 with deadline 07:00 the 07:00 run ends after the deadline.
func TestDeadlineUsesRealNow(t *testing.T) {
	d := day(2027, 6, 10)
	now := d.Add(6*time.Hour + 59*time.Minute)
	set := world(t, d.Add(6*time.Hour+45*time.Minute), 100, 100, 100, 100, 100)
	got := Plan(Profile{Name: "Droger", DurationMin: 15, EnergyKWh: 1, Deadline: "07:00"}, set, []time.Time{d}, now, ams).Days[0]
	if got.Best != nil || got.Reason != ReasonNoFeasible {
		t.Fatalf("06:59 with deadline 07:00: %+v", got)
	}
}

// A run that starts before midnight and ends after it is found.
func TestRunAcrossMidnight(t *testing.T) {
	d := day(2027, 6, 10)
	values := make([]float64, 3*96)
	for i := range values {
		values[i] = 200
	}
	for i := 95; i < 99; i++ { // 23:45 .. 00:45 cheap
		values[i] = 10
	}
	set := world(t, d, values...)
	p := Profile{Name: "Vaatwas", DurationMin: 60, EnergyKWh: 1, From: "22:00", Until: "02:00"}
	got := Plan(p, set, []time.Time{d}, d, ams).Days[0]
	if got.Best == nil || got.Best.Start.Format("15:04") != "23:45" || got.Best.End.Format("2006-01-02") != "2027-06-11" {
		t.Fatalf("across midnight: %+v", got.Best)
	}
}

// DST: on the long day (25 hours, 100 quarter hours) a run is found on the
// absolute time, and the spring day has 92 quarter hours.
func TestDSTDays(t *testing.T) {
	autumn := day(2027, 10, 31)
	if n := int(day(2027, 11, 1).Sub(autumn) / costs.SlotStep); n != 100 {
		t.Fatalf("autumn day has %d quarters, want 100", n)
	}
	values := make([]float64, 100)
	for i := range values {
		values[i] = 200
	}
	values[12], values[13] = 10, 10 // the quarter hours at 01:00 and 01:15 CEST
	set := world(t, autumn, values...)
	got := Plan(Profile{Name: "Boiler", DurationMin: 30, EnergyKWh: 1}, set, []time.Time{autumn}, autumn, ams).Days[0]
	if got.Best == nil || !got.Best.Start.Equal(autumn.Add(3*time.Hour)) {
		t.Fatalf("long day best %+v", got.Best)
	}
	spring := day(2027, 3, 28)
	if n := int(day(2027, 3, 29).Sub(spring) / costs.SlotStep); n != 92 {
		t.Fatalf("spring day has %d quarters, want 92", n)
	}
}

// With no known price for any candidate there is no window and no invented winner.
func TestMissingDataIsNoWindow(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, unknown, unknown, unknown, unknown)
	got := Plan(Profile{Name: "Boiler", DurationMin: 60, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
	if got.Best != nil || got.Reference != nil || got.ShiftAdvised {
		t.Fatalf("no known prices should give no advice: %+v", got)
	}
}

// B1: in 2026 a run is conditional (its import changes what later exports are
// netted against): the best window is shown, but no shift is advised.
func TestRunIn2026IsConditional(t *testing.T) {
	d := day(2026, 6, 10)
	set := worldWith(t, d, false, 300, 300, 10, 10)
	got := Plan(Profile{Name: "Boiler", DurationMin: 30, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
	if got.Best == nil || !got.Best.Conditional || !got.Conditional || got.ShiftAdvised {
		t.Fatalf("2026 run: %+v, want conditional without a shift", got)
	}
}

// B1 scenario: a run of several quarter hours is priced as a whole, so its EUR
// is the sum over its quarters with the energy of each, not one unit price
// times the energy.
func TestRunCostIsTheWholeScenario(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 100, 200, 300, 400)
	got := Plan(Profile{Name: "Boiler", DurationMin: 60, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
	want := 0.25 * (kwhCost(100) + kwhCost(200) + kwhCost(300) + kwhCost(400))
	if got.Reference == nil || !near(got.Reference.EUR, want) {
		t.Fatalf("reference %+v, want %.6f", got.Reference, want)
	}
}

// --- settings

func withIDs(ps ...Profile) []Profile {
	for i := range ps {
		ps[i].ID = string(rune('a' + i))
	}
	return ps
}

func TestDerivedLimitsAndInput(t *testing.T) {
	for _, p := range []Profile{
		{Name: "b", DurationMin: 15, EnergyKWh: 200},              // 800 kW
		{Name: "c", DurationMin: 60, PowerKW: -1},                 // negative
		{Name: "d", DurationMin: 60, EnergyKWh: -2},               // negative
		{Name: "e", DurationMin: 60},                              // nothing set
		{Name: "f", DurationMin: 60, PowerKW: 1, EnergyKWh: 1},    // both set
		{Name: "g", DeviceID: "dev", DurationMin: 60, PowerKW: 1}, // linked: no manual energy
		{Name: "h", DurationMin: 1440, PowerKW: 51},               // over 50 kW
	} {
		s := Settings{Profiles: withIDs(p)}
		if err := s.Validate(Settings{}, nil); err == nil {
			t.Errorf("%s accepted: %+v", p.Name, p)
		}
	}
	ok := Settings{Profiles: withIDs(Profile{Name: "ok", DurationMin: 120, EnergyKWh: 10})}
	if err := ok.Validate(Settings{}, nil); err != nil {
		t.Errorf("valid profile refused: %v", err)
	}
}

// A linked device must exist and be a socket or kWh meter; the meter must be P1.
func TestDeviceLinksAreChecked(t *testing.T) {
	devs := func(id string) (DeviceInfo, bool) {
		switch id {
		case "skt":
			return DeviceInfo{Kind: "socket", Name: "Wasmachine-stekker"}, true
		case "p1":
			return DeviceInfo{Kind: "p1", Name: "P1"}, true
		case "wtr":
			return DeviceInfo{Kind: "water", Name: "Water"}, true
		}
		return DeviceInfo{}, false
	}
	link := func(id string) Settings {
		return Settings{Profiles: withIDs(Profile{Name: "Droger", DeviceID: id, DurationMin: 60})}
	}
	if s := link("skt"); s.Validate(Settings{}, devs) != nil {
		t.Fatal("socket refused")
	}
	for _, id := range []string{"gone", "p1", "wtr"} {
		if l := link(id); l.Validate(Settings{}, devs) == nil {
			t.Errorf("link to %s accepted", id)
		}
	}
	// a link that was saved and whose device is gone does not block other changes
	base := link("gone")
	base.Profiles[0].ID = "a"
	edited := base
	edited.Profiles = append([]Profile{}, base.Profiles...)
	edited.Profiles[0].DurationMin = 90
	if err := edited.Validate(base, devs); err != nil {
		t.Fatalf("unrelated change refused because of a gone device: %v", err)
	}
	// the meter must be a P1 meter
	m := &Settings{Meter: "skt"}
	if err := m.Validate(Settings{}, devs); err == nil {
		t.Fatal("socket as meter accepted")
	}
	if err := (&Settings{Meter: "p1"}).Validate(Settings{}, devs); err != nil {
		t.Fatalf("P1 meter refused: %v", err)
	}
}

func TestProfileIDsAreUnique(t *testing.T) {
	s := Settings{Profiles: []Profile{
		{ID: "x", Name: "A", DurationMin: 60, EnergyKWh: 1},
		{ID: "x", Name: "B", DurationMin: 60, EnergyKWh: 1},
	}}
	if err := s.Validate(Settings{}, nil); err == nil {
		t.Fatal("duplicate ids accepted")
	}
}

func TestHeatingBoundsAreInclusive(t *testing.T) {
	for _, h := range []HeatingAssumptions{
		{GasKWhPerM3: 8, BoilerEfficiency: 0.5, COP: 1},
		{GasKWhPerM3: 12, BoilerEfficiency: 1.1, COP: 8},
	} {
		s := Settings{Heating: &h}
		if err := s.Validate(Settings{}, nil); err != nil {
			t.Errorf("%+v refused: %v", h, err)
		}
	}
	for _, h := range []HeatingAssumptions{
		{GasKWhPerM3: 7.9, BoilerEfficiency: 0.9, COP: 3},
		{GasKWhPerM3: 9.7, BoilerEfficiency: 0.45, COP: 3},
		{GasKWhPerM3: 9.7, BoilerEfficiency: 1.15, COP: 3},
		{GasKWhPerM3: 9.7, BoilerEfficiency: 0.9, COP: 0.9},
	} {
		s := Settings{Heating: &h}
		if err := s.Validate(Settings{}, nil); err == nil {
			t.Errorf("%+v accepted", h)
		}
	}
}

// --- heating

func TestHeatingCompareAndEdges(t *testing.T) {
	a := HeatingAssumptions{GasKWhPerM3: 9.77, BoilerEfficiency: 0.9, COP: 3}
	h := CompareHeating(HeatingPrices{GasEURPerM3: 1.2, ElecEURPerKWh: 0.30}, a)
	if h.BreakevenCOP == nil {
		t.Fatal("breakeven COP missing with positive prices")
	}
	for _, pr := range []HeatingPrices{{GasEURPerM3: 0, ElecEURPerKWh: 0.25}, {GasEURPerM3: 1.2, ElecEURPerKWh: 0}, {GasEURPerM3: 1.2, ElecEURPerKWh: -0.1}} {
		if got := CompareHeating(pr, a); got.BreakevenCOP != nil {
			t.Errorf("%+v: breakeven COP %v, want nil", pr, *got.BreakevenCOP)
		}
	}
	edge := HeatingAssumptions{GasKWhPerM3: 9.7, BoilerEfficiency: 0.5, COP: 1}
	for _, c := range CompareHeating(HeatingPrices{GasEURPerM3: 1.2, ElecEURPerKWh: 0.25}, edge).Cases {
		if c.Boiler < minBoiler || c.Boiler > maxBoiler || c.COP < minCOP || c.COP > maxCOP {
			t.Errorf("case outside limits: %+v", c)
		}
	}
}

func TestEqualCostsAreEqual(t *testing.T) {
	a := HeatingAssumptions{GasKWhPerM3: 10, BoilerEfficiency: 1, COP: 1}
	if h := CompareHeating(HeatingPrices{GasEURPerM3: 1, ElecEURPerKWh: 0.1}, a); h.Verdict != "gelijk" {
		t.Fatalf("equal costs: %s", h.Verdict)
	}
}

// --- measured runs of a linked device

// window returns complete, zero quarter hours of [from, to), with the runs
// of energy set over them.
func window(from, to time.Time, runs ...[]float64) []store.Quarter {
	var qs []store.Quarter
	for q := from; q.Before(to); q = q.Add(costs.SlotStep) {
		v := 0.0
		qs = append(qs, store.Quarter{Start: q, ImportKWh: &v, Quality: "complete", Coverage: 1})
	}
	return qs
}

// setRun writes a run of energies (kWh per quarter hour) starting at start.
func setRun(qs []store.Quarter, startIdx int, energies ...float64) {
	for j, e := range energies {
		v := e
		qs[startIdx+j].ImportKWh = &v
	}
}

func TestEstimateRunIsTheMedianOfCompleteRuns(t *testing.T) {
	from := day(2027, 5, 1)
	to := from.AddDate(0, 0, 14)
	qs := window(from, to)
	// three runs of 8 quarter hours: 2, 2.5 and 3 kWh
	setRun(qs, 10, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	setRun(qs, 300, 0.3, 0.3, 0.3, 0.3, 0.3, 0.3, 0.3, 0.3)
	setRun(qs, 600, 0.375, 0.375, 0.375, 0.375, 0.375, 0.375, 0.375, 0.375)
	est, reason := EstimateRun(qs, 120, from, to)
	if reason != "" || est.Runs != 3 || !near(est.KWhPerRun, 0.3*8) || est.RunMinutes != 120 {
		t.Fatalf("estimate %+v reason %q", est, reason)
	}
	if est.Coverage < 0.99 {
		t.Fatalf("coverage %v", est.Coverage)
	}
	if !est.MeasuredFrom.Equal(from.Add(10*costs.SlotStep)) || !est.MeasuredTo.Equal(from.Add(608*costs.SlotStep)) {
		t.Fatalf("measured period %v - %v", est.MeasuredFrom, est.MeasuredTo)
	}
}

// eight loose quarter hours are not eight runs: the estimate needs runs
func TestSeparateQuarterHoursAreNotA2HourRun(t *testing.T) {
	from := day(2027, 5, 1)
	to := from.AddDate(0, 0, 14)
	qs := window(from, to)
	for i := 0; i < 8; i++ { // eight separate running quarter hours of 0.5 kWh
		v := 0.5
		qs[10+2*i].ImportKWh = &v
	}
	// as 15 minute runs they are eight runs; as a 2 hour profile they are not runs of that length
	if _, reason := EstimateRun(qs, 120, from, to); reason == "" {
		t.Fatal("15 minute runs gave an estimate for a 2 hour profile")
	}
}

// an incomplete quarter hour inside a run discards that run
func TestIncompleteQuarterDiscardsItsRun(t *testing.T) {
	from := day(2027, 5, 1)
	to := from.AddDate(0, 0, 14)
	qs := window(from, to)
	setRun(qs, 10, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	setRun(qs, 300, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	setRun(qs, 600, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	qs[603].Quality, qs[603].Coverage = "partial", 0.5 // inside the third run
	if _, reason := EstimateRun(qs, 120, from, to); reason == "" {
		t.Fatal("two complete runs (one broken) gave an estimate")
	}
}

func TestEstimateCoverageAndRunLength(t *testing.T) {
	from := day(2027, 5, 1)
	to := from.AddDate(0, 0, 14)
	// half the window measured: no estimate
	half := window(from, from.AddDate(0, 0, 7))
	setRun(half, 10, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	setRun(half, 300, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	setRun(half, 600, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	if _, reason := EstimateRun(half, 120, from, to); reason == "" {
		t.Fatal("half the window measured gave an estimate")
	}
	// runs of two hours, but the profile says 30 minutes
	qs := window(from, to)
	setRun(qs, 10, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	setRun(qs, 300, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	setRun(qs, 600, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	if _, reason := EstimateRun(qs, 30, from, to); reason == "" {
		t.Fatal("run length 2 h against a 30 minute profile gave an estimate")
	}
}

// standby below the active threshold is not a run
func TestStandbyIsNotARun(t *testing.T) {
	from := day(2027, 5, 1)
	to := from.AddDate(0, 0, 14)
	qs := window(from, to)
	for i := 0; i < 300; i++ {
		v := 0.005
		qs[i].ImportKWh = &v
	}
	if _, reason := EstimateRun(qs, 15, from, to); reason == "" {
		t.Fatal("standby gave an estimate")
	}
}

// Without the import-only statement a 2026 window is a scenario; stated
// import-only and with no export this year, the shift is a final advice.
func TestImportOnlyMakesTheShiftFinal(t *testing.T) {
	d := day(2026, 6, 10)
	p := Profile{Name: "Boiler", DurationMin: 30, EnergyKWh: 1}
	scenario := Plan(p, worldWith(t, d, false, 300, 300, 10, 10), []time.Time{d}, d, ams).Days[0]
	if !scenario.Conditional || scenario.ShiftAdvised {
		t.Fatalf("not stated: %+v, want a conditional scenario without shift", scenario)
	}
	final := Plan(p, worldWith(t, d, true, 300, 300, 10, 10), []time.Time{d}, d, ams).Days[0]
	if final.Conditional || final.Best == nil || final.Best.Conditional || !final.ShiftAdvised {
		t.Fatalf("import-only 2026: %+v, want a final shift", final)
	}
}

// A run that spans a quarter hour with no row is not a run of that length: the
// gap cuts it, and the rest of it is not counted either.
func TestGapWithoutARowCutsARun(t *testing.T) {
	from := day(2027, 5, 1)
	to := from.AddDate(0, 0, 14)
	qs := window(from, to)
	setRun(qs, 10, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	setRun(qs, 300, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	setRun(qs, 600, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	// the row of the 4th quarter hour of the first run is missing altogether
	qs = append(qs[:13], qs[14:]...)
	if _, reason := EstimateRun(qs, 120, from, to); reason == "" {
		t.Fatal("a run cut by a missing row was counted: two runs only, no estimate expected")
	}
	setRun(qs, 900, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	est, reason := EstimateRun(qs, 120, from, to)
	if reason != "" || est.Runs != 3 || !near(est.KWhPerRun, 2) {
		t.Fatalf("with a third whole run: %+v %q, want 3 runs of 2 kWh", est, reason)
	}
}

// A run still open at the end of the window has no closing quarter hour: it is
// not counted.
func TestRunOpenAtTheEndIsNotCounted(t *testing.T) {
	from := day(2027, 5, 1)
	to := from.AddDate(0, 0, 14)
	qs := window(from, to)
	setRun(qs, 10, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	setRun(qs, 300, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	setRun(qs, 600, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25)
	n := len(qs)
	setRun(qs, n-8, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25) // runs to the last quarter hour
	est, reason := EstimateRun(qs, 120, from, to)
	if reason != "" || est.Runs != 3 {
		t.Fatalf("open run at the end: %+v %q, want the three closed runs", est, reason)
	}
}
