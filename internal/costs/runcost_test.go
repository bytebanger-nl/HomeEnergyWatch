package costs

import (
	"context"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// The prices of the tests: dynamic, market 0.100 EUR/kWh (100 EUR/MWh), 21%
// VAT on the market price, markup 2 ct, energy tax 10 ct. One kWh imported
// costs 0.100*1.21+0.02 supply plus 0.10 tax; netting cancels the tax of the
// netted kWh.
const (
	supplyKWh = 0.100*1.21 + 0.02
	taxKWh    = 0.10
)

func dynamic2026(t *testing.T, fx *fixture) {
	t.Helper()
	fx.contract(t, Contract{Name: "Dynamisch", Start: "2026-01-01", Type: TypeDynamic,
		Electricity: Electricity{MarkupCt: 2, TaxCt: 10}})
}

// A run of 1 kWh in a quarter hour with 0.25 kWh of netting room: only that
// 0.25 kWh is netted, so only its tax is credited. The same 1 kWh spread over
// four quarter hours nets the same 0.25 kWh once; a linear price per kWh would
// credit it per quarter hour and get this wrong.
func TestRunNettingIsPricedOncePerPool(t *testing.T) {
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	dynamic2026(t, fx)
	fx.prices(t, prices.Market, day.Add(10*time.Hour), 15*time.Minute, 100, 100, 100, 100, 100, 100, 100, 100)
	measuredUpTo(t, fx, day.Add(10*time.Hour))
	fx.quarters(t, store.Quarter{Start: day.Add(10 * time.Hour), ExportKWh: f(0.25), ImportKWh: f(0)})
	from := day.Add(11 * time.Hour)
	set, err := fx.c.PriceSet(context.Background(), "p1", from, from.Add(time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	want := supplyKWh + taxKWh - 0.25*taxKWh // netting credits 0.25 kWh of tax

	one, ok := set.Run(from, []float64{1})
	if !ok || !one.Known || !one.Netted || !near(one.EUR, want) {
		t.Fatalf("1 kWh in one quarter: %+v, want %.6f", one, want)
	}
	spread, ok := set.Run(from, []float64{0.25, 0.25, 0.25, 0.25})
	if !ok || !near(spread.EUR, want) {
		t.Fatalf("1 kWh over four quarters: %+v, want the same %.6f (the pool is 0.25 kWh)", spread, want)
	}
	// a run of 0.5 kWh nets the same pool: the cost is not linear in the energy
	half, _ := set.Run(from, []float64{0.5})
	if !near(half.EUR, 0.5*(supplyKWh+taxKWh)-0.25*taxKWh) {
		t.Fatalf("0.5 kWh: %+v", half)
	}
	// the netting decision is the same as the overview: 2026 with the same
	// quarters, costed by the chain of quarter() calls
	if !near(oracleRun(t, fx, from, []float64{0.25, 0.25, 0.25, 0.25}), spread.EUR) {
		t.Fatal("run pricing differs from the chain of quarter() calls")
	}
}

// oracleRun prices the same energy with the overview's rules: the measured
// quarters of the year, then the run's quarters added to the same meter.
func oracleRun(t *testing.T, fx *fixture, start time.Time, kwh []float64) float64 {
	t.Helper()
	ctx := context.Background()
	in, err := fx.c.load(ctx, "p1", start.AddDate(0, 0, -400), start.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	loc := fx.c.loc()
	measured := map[int64]store.Quarter{}
	for _, q := range in.quarters {
		measured[q.Start.Unix()] = q
	}
	var cumI, cumE, with float64
	for q := floor(start, BucketYear, loc); q.Before(start.Add(time.Duration(len(kwh)) * SlotStep)); q = q.Add(SlotStep) {
		contract := in.timeline.At(q.In(loc).Format(dateLayout))
		m, ok := measured[q.Unix()]
		if !q.Before(start) {
			i := int(q.Sub(start) / SlotStep)
			m = store.Quarter{Start: q}
			imp := kwh[i]
			m.ImportKWh = &imp
			var b Bucket
			cumI, cumE = quarter(&b, m, contract, in.power, nil, cumI, cumE, loc, 0)
			with += electricityNet(&b)
			continue
		}
		if !ok {
			m = store.Quarter{Start: q}
		}
		// the history only moves the position; the run's cost is what it adds
		cumI, cumE = quarter(&Bucket{}, m, contract, in.power, nil, cumI, cumE, loc, 0)
	}
	return with
}

// Without any export this year nothing is netted, but the run still creates a
// netting position for later exports: the result is conditional.
func TestRunWithoutNettingIsConditionalBefore2027(t *testing.T) {
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	dynamic2026(t, fx)
	fx.prices(t, prices.Market, day.Add(10*time.Hour), 15*time.Minute, 100, 100, 100, 100, 100, 100, 100, 100)
	measuredUpTo(t, fx, day.Add(11*time.Hour))
	from := day.Add(11 * time.Hour)
	set, err := fx.c.PriceSet(context.Background(), "p1", from, from.Add(time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := set.Run(from, []float64{1})
	if !ok || r.Netted || !r.Conditional || !near(r.EUR, supplyKWh+taxKWh) {
		t.Fatalf("2026 without export: %+v, want the full import price, conditional", r)
	}
}

// From 2027 there is no netting and no own generation is measured: the run is
// a final cost of the import, as the overview charges it.
func TestRunFrom2027IsFinalWhenImportOnly(t *testing.T) {
	day := time.Date(2027, 3, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	fx.contract(t, Contract{Name: "Dynamisch", Start: "2027-01-01", Type: TypeDynamic,
		Electricity: Electricity{MarkupCt: 2, TaxCt: 10}})
	fx.prices(t, prices.Market, day.Add(10*time.Hour), 15*time.Minute, 100, -50)
	measuredUpTo(t, fx, day.Add(10*time.Hour))
	from := day.Add(10 * time.Hour)
	set, err := fx.c.PriceSet(context.Background(), "p1", from, from.Add(30*time.Minute), true)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := set.Run(from, []float64{1})
	if !ok || !r.Known || r.Netted || r.Conditional || !near(r.EUR, supplyKWh+taxKWh) {
		t.Fatalf("2027 without export: %+v", r)
	}
	// a negative price is a credit for the import, not a netting effect
	neg, _ := set.Run(from.Add(15*time.Minute), []float64{1})
	if !near(neg.EUR, -0.050*1.21+0.02+taxKWh) {
		t.Fatalf("negative quarter hour: %+v", neg)
	}
}

// Without the import-only statement the feed-in after the run is not known, so
// the cost is a scenario even from 2027, also with export two days ago.
func TestRunFrom2027WithoutImportOnlyIsConditional(t *testing.T) {
	day := time.Date(2027, 3, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	fx.contract(t, Contract{Name: "Dynamisch", Start: "2027-01-01", Type: TypeDynamic,
		Electricity: Electricity{MarkupCt: 2, TaxCt: 10}})
	fx.prices(t, prices.Market, day.Add(10*time.Hour), 15*time.Minute, 100)
	measuredUpTo(t, fx, day.Add(10*time.Hour))
	fx.quarters(t, store.Quarter{Start: day.AddDate(0, 0, -2).Add(12 * time.Hour), ExportKWh: f(1), ImportKWh: f(0)})
	from := day.Add(10 * time.Hour)
	set, err := fx.c.PriceSet(context.Background(), "p1", from, from.Add(15*time.Minute), false)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := set.Run(from, []float64{1}); !r.Conditional {
		t.Fatalf("export two days ago: %+v, want conditional", r)
	}
	// stated import-only: the export two days ago is netted nowhere from 2027
	only, _ := fx.c.PriceSet(context.Background(), "p1", from, from.Add(15*time.Minute), true)
	if r, _ := only.Run(from, []float64{1}); r.Conditional {
		t.Fatalf("import-only from 2027: %+v, want final", r)
	}
}

// A quarter hour of the year that was not measured completely makes the netting
// position unsure: the run is conditional, and no zero is assumed for it.
func TestRunWithAGapBeforeIsConditional(t *testing.T) {
	day := time.Date(2027, 3, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	fx.contract(t, Contract{Name: "Dynamisch", Start: "2027-01-01", Type: TypeDynamic,
		Electricity: Electricity{MarkupCt: 2, TaxCt: 10}})
	fx.prices(t, prices.Market, day.Add(10*time.Hour), 15*time.Minute, 100)
	// all quarters of the year except one at 04:00 on 2 March
	measuredUpTo(t, fx, day.Add(10*time.Hour))
	gap := day.AddDate(0, 0, -8).Add(4 * time.Hour)
	fx.quarters(t, store.Quarter{Start: gap, Quality: "partial", Coverage: 0.5, ImportKWh: f(0), ExportKWh: f(0)})
	from := day.Add(10 * time.Hour)
	set, err := fx.c.PriceSet(context.Background(), "p1", from, from.Add(15*time.Minute), false)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := set.Run(from, []float64{1}); !r.Conditional {
		t.Fatalf("partial quarter in the year: %+v, want conditional", r)
	}
}

// measuredUpTo stores measured, complete quarter hours with no energy from 1 January
// up to at (not including it): the net-metering position starts at zero, and
// the test adds its own energy after it.
func measuredUpTo(t *testing.T, fx *fixture, at time.Time) {
	t.Helper()
	var qs []store.Quarter
	for q := time.Date(at.Year(), 1, 1, 0, 0, 0, 0, ams); q.Before(at); q = q.Add(15 * time.Minute) {
		qs = append(qs, store.Quarter{Start: q, ImportKWh: f(0), ExportKWh: f(0)})
	}
	fx.quarters(t, qs...)
}

// A run in a quarter hour without a market price is not known, and its cost is
// never a zero that looks like a price.
func TestRunWithoutAPriceIsUnknown(t *testing.T) {
	day := time.Date(2027, 3, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	fx.contract(t, Contract{Name: "Dynamisch", Start: "2027-01-01", Type: TypeDynamic,
		Electricity: Electricity{MarkupCt: 2, TaxCt: 10}})
	measuredUpTo(t, fx, day.Add(10*time.Hour))
	from := day.Add(10 * time.Hour)
	set, err := fx.c.PriceSet(context.Background(), "p1", from, from.Add(30*time.Minute), false)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := set.Run(from, []float64{1, 1}); !ok || r.Known {
		t.Fatalf("no market prices: %+v", r)
	}
}

// A run only prices quarter hours inside the set, aligned to quarter hours.
func TestRunOutsideTheSetIsRefused(t *testing.T) {
	day := time.Date(2027, 3, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	fx.contract(t, Contract{Name: "Dynamisch", Start: "2027-01-01", Type: TypeDynamic,
		Electricity: Electricity{MarkupCt: 2, TaxCt: 10}})
	from := day.Add(10 * time.Hour)
	set, _ := fx.c.PriceSet(context.Background(), "p1", from, from.Add(time.Hour), false)
	if _, ok := set.Run(from, []float64{1, 1, 1, 1, 1}); ok {
		t.Fatal("run beyond the set accepted")
	}
	if _, ok := set.Run(from.Add(5*time.Minute), []float64{1}); ok {
		t.Fatal("run off the quarter hour accepted")
	}
	if _, ok := set.Run(from.Add(-time.Hour), []float64{1}); ok {
		t.Fatal("run before the set accepted")
	}
}

// Unit prices (rules) price one kWh as bought, without the position.
func TestUnitPricesIsTheImportPrice(t *testing.T) {
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	dynamic2026(t, fx)
	fx.prices(t, prices.Market, day.Add(10*time.Hour), 15*time.Minute, 100)
	fx.quarters(t, store.Quarter{Start: day.Add(9 * time.Hour), ExportKWh: f(5)})
	u, err := fx.c.UnitPrices(context.Background(), day.Add(10*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !u.HasElectricity || !near(u.ElectricityEUR, supplyKWh+taxKWh) {
		t.Fatalf("unit price %+v, want the import price, not netted", u)
	}
}

// Import-only in 2026: no export was measured this year, so nothing is netted
// and the run's cost is final, the full import price.
func TestRunIn2026ImportOnlyIsFinal(t *testing.T) {
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	dynamic2026(t, fx)
	fx.prices(t, prices.Market, day.Add(11*time.Hour), 15*time.Minute, 100, 100, 100, 100)
	measuredUpTo(t, fx, day.Add(11*time.Hour))
	from := day.Add(11 * time.Hour)
	set, err := fx.c.PriceSet(context.Background(), "p1", from, from.Add(time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := set.Run(from, []float64{1})
	if !ok || r.Netted || r.Conditional || !r.Known || !near(r.EUR, supplyKWh+taxKWh) {
		t.Fatalf("2026 import-only: %+v, want the full import price, final", r)
	}
}

// Import-only in 2026 with history that was not measured (here: the first
// months of the year, as when the P1 meter was added in April, plus a partial
// quarter) and no export: import-only means the unmeasured quarters had no
// export either, so nothing can be netted and the cost is final, the full
// import price.
func TestRunIn2026ImportOnlyWithUnmeasuredHistoryIsFinal(t *testing.T) {
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	dynamic2026(t, fx)
	fx.prices(t, prices.Market, day.Add(11*time.Hour), 15*time.Minute, 100, 100, 100, 100)
	var qs []store.Quarter
	for q := time.Date(2026, 4, 1, 0, 0, 0, 0, ams); q.Before(day.Add(11 * time.Hour)); q = q.Add(15 * time.Minute) {
		qs = append(qs, store.Quarter{Start: q, ImportKWh: f(0.05), ExportKWh: f(0)})
	}
	fx.quarters(t, qs...)
	fx.quarters(t, store.Quarter{Start: day.AddDate(0, 0, -20).Add(4 * time.Hour), Quality: "partial", Coverage: 0.5, ImportKWh: f(0), ExportKWh: f(0)})
	from := day.Add(11 * time.Hour)
	set, err := fx.c.PriceSet(context.Background(), "p1", from, from.Add(time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := set.Run(from, []float64{1})
	if !ok || r.Conditional || r.Netted || !r.Known || !near(r.EUR, supplyKWh+taxKWh) {
		t.Fatalf("2026 import-only, unmeasured history, no export: %+v, want the full import price, final", r)
	}
	// without the statement the same run is a scenario
	all, _ := fx.c.PriceSet(context.Background(), "p1", from, from.Add(time.Hour), false)
	if r, _ := all.Run(from, []float64{1}); !r.Conditional {
		t.Fatalf("without import-only: %+v, want conditional", r)
	}
}

// Import-only in 2026 with a gap, but more export measured this year than
// import: the import of the gap is unknown, and it could still be netted
// against that export, so the run stays conditional.
func TestRunIn2026ImportOnlyWithAGapAndNettingRoomIsConditional(t *testing.T) {
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	dynamic2026(t, fx)
	fx.prices(t, prices.Market, day.Add(11*time.Hour), 15*time.Minute, 100, 100, 100, 100)
	measuredUpTo(t, fx, day.Add(11*time.Hour))
	fx.quarters(t, store.Quarter{Start: day.AddDate(0, 0, -30).Add(12 * time.Hour), ExportKWh: f(3), ImportKWh: f(0)})
	fx.quarters(t, store.Quarter{Start: day.AddDate(0, 0, -20).Add(4 * time.Hour), Quality: "partial", Coverage: 0.5, ImportKWh: f(0), ExportKWh: f(0)})
	from := day.Add(11 * time.Hour)
	set, err := fx.c.PriceSet(context.Background(), "p1", from, from.Add(time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := set.Run(from, []float64{1}); !r.Conditional {
		t.Fatalf("2026 gap with netting room, import-only: %+v, want conditional", r)
	}
}

// Import-only from 2027: a gap in the year's history does not block the cost,
// because no netting applies after 2026.
func TestRunFrom2027GapIsNotBlockingWhenImportOnly(t *testing.T) {
	day := time.Date(2027, 3, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	fx.contract(t, Contract{Name: "Dynamisch", Start: "2027-01-01", Type: TypeDynamic,
		Electricity: Electricity{MarkupCt: 2, TaxCt: 10}})
	fx.prices(t, prices.Market, day.Add(10*time.Hour), 15*time.Minute, 100)
	measuredUpTo(t, fx, day.Add(10*time.Hour))
	fx.quarters(t, store.Quarter{Start: day.AddDate(0, 0, -8).Add(4 * time.Hour), Quality: "partial", Coverage: 0.5, ImportKWh: f(0), ExportKWh: f(0)})
	from := day.Add(10 * time.Hour)
	set, err := fx.c.PriceSet(context.Background(), "p1", from, from.Add(15*time.Minute), true)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := set.Run(from, []float64{1}); r.Conditional || !r.Known {
		t.Fatalf("2027 gap import-only: %+v, want final", r)
	}
}
