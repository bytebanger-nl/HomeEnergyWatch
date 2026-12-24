package costs

import (
	"context"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
)

// Expected gas days fill only missing future quarters of the dashboard
// tariffs, priced through the contract of that quarter: a published price
// wins, a fixed contract ignores them, a contract change at midnight splits
// the gas day, and the billing inputs stay unchanged.
func TestGasForecastFillsMissingGasDays(t *testing.T) {
	ctx := context.Background()
	d := time.Date(2026, 1, 5, 6, 0, 0, 0, ams) // the start of a gas day
	fx := newFixture(t, d)
	dynamic2026(t, fx)
	fx.contract(t, Contract{Name: "Vast", Start: "2026-01-08", Type: TypeFixed, Gas: Gas{RateCt: 90, TaxCt: 10}})
	fx.prices(t, prices.GasMarket, d, 24*time.Hour, .5)
	day := func(i int) time.Time { return d.AddDate(0, 0, i) }
	gas := []prices.GasDay{
		{Start: day(0), End: day(1), Value: 9}, // published: must not be used
		{Start: day(1), End: day(2), Value: .5},
		{Start: day(2), End: day(3), Value: .5, Estimate: true, Band: &[2]float64{.4, .6}},
	}
	now := day(0).Add(time.Hour)
	_, units, err := fx.c.UnitRange(ctx, d, day(4), nil, gas, now)
	if err != nil {
		t.Fatal(err)
	}
	at := func(u []UnitPrices, i, h int) UnitPrices {
		return u[int(day(i).Add(time.Duration(h)*time.Hour).Sub(d)/SlotStep)]
	}
	known, eex, est := at(units, 0, 2), at(units, 1, 0), at(units, 2, 0)
	if !known.HasGas || known.Gas != nil {
		t.Fatalf("published: %+v", known)
	}
	if !eex.HasGas || eex.Gas == nil || eex.Gas.Estimate || eex.GasBand != nil || !near(eex.GasEUR, known.GasEUR) {
		t.Fatalf("same market price, other tariff: %+v %+v", eex, known)
	}
	if !est.HasGas || !est.Gas.Estimate || est.GasBand == nil || !(est.GasBand[0] < est.GasEUR && est.GasEUR < est.GasBand[1]) {
		t.Fatalf("estimate: %+v", est)
	}
	// from midnight the fixed contract holds, also within the estimated gas day
	if u := at(units, 2, 17); u.Gas == nil {
		t.Fatalf("23:00: %+v", u)
	}
	if u := at(units, 2, 18); !u.HasGas || u.Gas != nil || !near(u.GasEUR, 1) {
		t.Fatalf("fixed: %+v", u)
	}
	// past quarters are never filled
	_, later, err := fx.c.UnitRange(ctx, d, day(4), nil, gas, day(1).Add(time.Hour))
	if err != nil || at(later, 1, 0).HasGas || !at(later, 1, 1).HasGas {
		t.Fatal("past filled", err)
	}
	if u, err := fx.c.UnitPrices(ctx, day(1)); err != nil || u.HasGas {
		t.Fatal("forecast escaped the dashboard", err)
	}
}
