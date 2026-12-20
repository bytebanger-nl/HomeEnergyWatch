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
