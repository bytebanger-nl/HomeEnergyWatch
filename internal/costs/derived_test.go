package costs

import (
	"context"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// The parts the pages show side by side add up to the total: electricity
// (net of credits, with its fixed costs) and gas (with its fixed costs) make
// TotalEUR together with water (the total also carries water on a water-less
// contract as zero).
func TestPartsAddUpToTotal(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.contract(t, Contract{
		Name: "Vast", Start: "2026-09-07", Type: TypeFixed, Split: true, GasType: TypeFixed,
		Electricity: Electricity{RateCt: 30, TaxCt: 10, ExportCt: 5},
		Gas:         Gas{RateCt: 60, TaxCt: 70},
		Monthly: []MonthlyCost{
			{Name: "Vast stroom", EUR: 6, Part: PartElectricity},
			{Name: "Vast gas", EUR: 4, Part: PartGas},
		},
	})
	q := day.Add(10 * time.Hour)
	fx.measuredUntil(t, day, day.Add(24*time.Hour))
	fx.quarters(t,
		store.Quarter{Start: q, ImportKWh: f(2), ExportKWh: f(0.5), GasM3: f(0.3)},
		store.Quarter{Start: q.Add(15 * time.Minute), ImportKWh: f(0), ExportKWh: f(1), GasM3: f(0.1)},
	)
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.Add(24*time.Hour), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	b := res.Buckets[0]
	if !near(b.ElectricityPartEUR+b.GasPartEUR, b.TotalEUR) {
		t.Fatalf("parts %v + %v != total %v", b.ElectricityPartEUR, b.GasPartEUR, b.TotalEUR)
	}
	if !near(b.ElectricityNetEUR, b.ElectricityGrossEUR-b.CreditEUR) || !near(b.GasGrossEUR, b.GasEUR+b.GasTaxEUR) {
		t.Fatalf("net %v gross %v credit %v", b.ElectricityNetEUR, b.ElectricityGrossEUR, b.CreditEUR)
	}
	if !near(b.FixedElectricityEUR+b.FixedGasEUR, b.FixedEUR) {
		t.Fatalf("fixed split %v + %v != %v", b.FixedElectricityEUR, b.FixedGasEUR, b.FixedEUR)
	}
}

// Missing prices belong to the other part: a missing gas price does not make
// the electricity part incomplete, and the reverse.
func TestMissingPricesPerPart(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.Add(12*time.Hour))
	fx.contract(t, Contract{
		Name: "Dyn", Start: "2026-09-07", Type: TypeDynamic,
		Electricity: Electricity{MarkupCt: 2, TaxCt: 11}, Gas: Gas{MarkupCt: 5, TaxCt: 70},
	})
	q := day.Add(10 * time.Hour)
	fx.measuredUntil(t, day, day.Add(12*time.Hour))
	// electricity prices present, no gas price
	fx.prices(t, prices.Market, q, 15*time.Minute, 100)
	fx.quarters(t, store.Quarter{Start: q, ImportKWh: f(1), GasM3: f(0.2)})
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.Add(24*time.Hour), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	b := res.Buckets[0]
	if b.Complete || b.CompleteGas {
		t.Fatalf("a missing gas price must leave the day and gas incomplete: %+v", b.Missing)
	}
	if !b.CompleteElectricity {
		t.Fatalf("electricity is complete without gas prices: %+v", b.MissingElectricity)
	}
	if b.MissingElectricity.GasPrices != 0 || b.MissingGas.GasPrices != 1 {
		t.Fatalf("missing per part: electricity %+v gas %+v", b.MissingElectricity, b.MissingGas)
	}
}

// measuredUntil stores a complete, empty quarter hour for every quarter of
// [from, to), so that only the quarter hours a test sets are not zero.
func (fx *fixture) measuredUntil(t testing.TB, from, to time.Time) {
	var qs []store.Quarter
	for s := from; s.Before(to); s = s.Add(15 * time.Minute) {
		qs = append(qs, store.Quarter{Start: s, ImportKWh: f(0), ExportKWh: f(0), GasM3: f(0)})
	}
	fx.quarters(t, qs...)
}
