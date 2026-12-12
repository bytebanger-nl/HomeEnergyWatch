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
func world(t testing.TB, from time.Time, eur ...float64) costs.PriceSet {
	t.Helper()
	return worldWith(t, from, true, eur...)
}

// worldWith is world with the import-only statement of the meter.
func worldWith(t testing.TB, from time.Time, importOnly bool, eur ...float64) costs.PriceSet {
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
func worldStore(t testing.TB, from time.Time, eur ...float64) (*store.Store, *costs.Calculator) {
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

// planProfile plans a #143 profile: one manual point, no pattern.
func planProfile(p Profile, set costs.PriceSet, days []time.Time, now time.Time, loc *time.Location) Outlook {
	return Plan(JobOf(p), set, days, now, loc)
}

// kwhCost is the import cost of one kWh at EUR/MWh p in a 2027 quarter hour
// (no netting): supply with VAT and markup, plus the energy tax.
func kwhCost(p float64) float64 { return p/1000*1.21 + 0.02 + 0.10 }

// --- planning

func TestCheapestWindowAndReference(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 100, 100, 300, 300, 300, 300)
	got := planProfile(Profile{Name: "Boiler", DurationMin: 30, PowerKW: 2}, set, []time.Time{d}, d, ams).Days[0]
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
	got := planProfile(p, set, []time.Time{d}, d, ams).Days[0]
	wantRef, wantBest := kwhCost(400), kwhCost(50)
	if got.Best == nil || !got.Best.Start.Equal(d.Add(time.Hour)) || !near(got.Best.EUR, wantBest) || !near(got.Reference.EUR, wantRef) {
		t.Fatalf("best %+v reference %+v", got.Best, got.Reference)
	}
	if !near(got.SavingEUR, wantRef-wantBest) || !got.ShiftAdvised {
		t.Fatalf("saving %v shift %v", got.SavingEUR, got.ShiftAdvised)
	}
	p.MinSavingEUR = 5
	if got = planProfile(p, set, []time.Time{d}, d, ams).Days[0]; got.ShiftAdvised || got.Best == nil {
		t.Fatalf("threshold 5: shift %v best %v", got.ShiftAdvised, got.Best)
	}
}

func TestNegativePricesAreWindows(t *testing.T) {
	d := day(2027, 6, 10)
	set := world(t, d, 100, -50, -50, 100)
	got := planProfile(Profile{Name: "Auto", DurationMin: 30, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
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
	out := planProfile(Profile{Name: "Boiler", DurationMin: 30, EnergyKWh: 1}, set, []time.Time{d}, d, ams)
	got := out.Days[0]
	if got.Best != nil || got.Reason != ReasonNotDecided {
		t.Fatalf("after a gap: %+v, want not decided", got)
	}
	if !out.DecidedUntil.Equal(d.Add(15 * time.Minute)) {
		t.Fatalf("decided until %v, want the gap at 00:15", out.DecidedUntil)
	}
	got = planProfile(Profile{Name: "Boiler", DurationMin: 15, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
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
	got := planProfile(Profile{Name: "Droger", DurationMin: 30, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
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
	got := planProfile(Profile{Name: "Boiler", DurationMin: 15, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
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
	got := planProfile(p, set, []time.Time{d}, now, ams).Days[0]
	if got.Best == nil || got.Best.Start.Format("15:04") != "23:00" {
		t.Fatalf("availability: %+v", got.Best)
	}
	// quiet until 23:00: only runs from 23:00 on fit
	q := Profile{Name: "Auto", DurationMin: 60, EnergyKWh: 1, QuietFrom: "00:00", QuietUntil: "23:00"}
	if got := planProfile(q, set, []time.Time{d}, d, ams).Days[0]; got.Best == nil || !got.Best.Start.Equal(d.Add(23*time.Hour)) {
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
	if got := planProfile(Profile{Name: "Vaatwas", DurationMin: 60, EnergyKWh: 1, Deadline: "01:00"}, set, []time.Time{d}, d, ams).Days[0]; got.Best == nil || !got.Best.Start.Equal(d) {
		t.Fatalf("deadline 01:00: %+v", got.Best)
	}
	// done by 00:45: no hour-long run ends in time
	if got := planProfile(Profile{Name: "Vaatwas", DurationMin: 60, EnergyKWh: 1, Deadline: "00:45"}, set, []time.Time{d}, d, ams).Days[0]; got.Best != nil || got.Reason != ReasonNoFeasible {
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
	got := planProfile(Profile{Name: "Droger", DurationMin: 15, EnergyKWh: 1, Deadline: "07:00"}, set, []time.Time{d}, now, ams).Days[0]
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
	got := planProfile(p, set, []time.Time{d}, d, ams).Days[0]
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
	got := planProfile(Profile{Name: "Boiler", DurationMin: 30, EnergyKWh: 1}, set, []time.Time{autumn}, autumn, ams).Days[0]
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
	got := planProfile(Profile{Name: "Boiler", DurationMin: 60, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
	if got.Best != nil || got.Reference != nil || got.ShiftAdvised {
		t.Fatalf("no known prices should give no advice: %+v", got)
	}
}

// B1: in 2026 a run is conditional (its import changes what later exports are
// netted against): the best window is shown, but no shift is advised.
func TestRunIn2026IsConditional(t *testing.T) {
	d := day(2026, 6, 10)
	set := worldWith(t, d, false, 300, 300, 10, 10)
	got := planProfile(Profile{Name: "Boiler", DurationMin: 30, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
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
	got := planProfile(Profile{Name: "Boiler", DurationMin: 60, EnergyKWh: 1}, set, []time.Time{d}, d, ams).Days[0]
	want := 0.25 * (kwhCost(100) + kwhCost(200) + kwhCost(300) + kwhCost(400))
	if got.Reference == nil || !near(got.Reference.EUR, want) {
		t.Fatalf("reference %+v, want %.6f", got.Reference, want)
	}
}

// --- settings

// The meter must be a P1 meter; the appliances are checked by package
// appliance.
func TestMeterMustBeP1(t *testing.T) {
	devs := func(id string) (DeviceInfo, bool) {
		switch id {
		case "skt":
			return DeviceInfo{Kind: "socket", Name: "Wasmachine-stekker"}, true
		case "p1":
			return DeviceInfo{Kind: "p1", Name: "P1"}, true
		}
		return DeviceInfo{}, false
	}
	if err := (&Settings{Meter: "skt"}).Validate(Settings{}, devs); err == nil {
		t.Fatal("socket as meter accepted")
	}
	if err := (&Settings{Meter: "p1"}).Validate(Settings{}, devs); err != nil {
		t.Fatalf("P1 meter refused: %v", err)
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

// Without the import-only statement a 2026 window is a scenario; stated
// import-only and with no export this year, the shift is a final advice.
func TestImportOnlyMakesTheShiftFinal(t *testing.T) {
	d := day(2026, 6, 10)
	p := Profile{Name: "Boiler", DurationMin: 30, EnergyKWh: 1}
	scenario := planProfile(p, worldWith(t, d, false, 300, 300, 10, 10), []time.Time{d}, d, ams).Days[0]
	if !scenario.Conditional || scenario.ShiftAdvised {
		t.Fatalf("not stated: %+v, want a conditional scenario without shift", scenario)
	}
	final := planProfile(p, worldWith(t, d, true, 300, 300, 10, 10), []time.Time{d}, d, ams).Days[0]
	if final.Conditional || final.Best == nil || final.Best.Conditional || !final.ShiftAdvised {
		t.Fatalf("import-only 2026: %+v, want a final shift", final)
	}
}
