package costs

import (
	"context"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
)

// UnitPrices prices one kWh and one m³ all-in at the moment asked, with the
// gas day price that started at 06:00.
func TestUnitPricesDynamic(t *testing.T) {
	day := date(2026, 6, 10)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	fx.contract(t, Contract{Name: "Dynamisch", Start: "2026-01-01", Type: TypeDynamic,
		Electricity: Electricity{MarkupCt: 2, TaxCt: 10}, Gas: Gas{MarkupCt: 5, TaxCt: 60}})
	at := day.Add(9*time.Hour + 20*time.Minute)
	fx.prices(t, prices.Market, day.Add(9*time.Hour+15*time.Minute), 15*time.Minute, 100)
	fx.prices(t, prices.GasMarket, day.Add(6*time.Hour), 24*time.Hour, 0.5)

	u, err := fx.c.UnitPrices(context.Background(), at)
	if err != nil {
		t.Fatal(err)
	}
	if !u.HasElectricity || !near(u.ElectricityEUR, 0.1*1.21+0.02+0.10) {
		t.Errorf("electricity %+v, want 0.241", u)
	}
	if !u.HasGas || !near(u.GasEUR, 0.5*1.21+0.05+0.60) {
		t.Errorf("gas %+v, want 1.255", u)
	}

	// no electricity price for the next hour
	u, err = fx.c.UnitPrices(context.Background(), at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if u.HasElectricity || !u.HasGas {
		t.Errorf("an hour later %+v, want gas only", u)
	}
}

// Without a contract for the day there is no unit price.
func TestUnitPricesNoContract(t *testing.T) {
	day := date(2026, 6, 10)
	fx := newFixture(t, day.AddDate(0, 0, 1))
	fx.contract(t, Contract{Name: "Vast", Start: "2026-07-01", Type: TypeFixed, Electricity: Electricity{RateCt: 30, TaxCt: 10}})
	u, err := fx.c.UnitPrices(context.Background(), day.Add(12*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if u.HasElectricity || u.HasGas {
		t.Errorf("%+v, want nothing before the contract", u)
	}
}

// GasUnitPrices gives every moment of a period the gas price UnitPrices
// gives it: across gas days, a contract change and a day without contract.
func TestGasUnitPricesRange(t *testing.T) {
	day := date(2026, 6, 10)
	fx := newFixture(t, day.AddDate(0, 0, 5))
	fx.contract(t, Contract{Name: "Dynamisch", Start: "2026-06-09", End: "2026-06-10", Type: TypeDynamic,
		Gas: Gas{MarkupCt: 5, TaxCt: 60}})
	fx.contract(t, Contract{Name: "Vast", Start: "2026-06-12", Type: TypeFixed, Gas: Gas{RateCt: 80, TaxCt: 60}})
	// gas day prices from 06:00 two days before, the last day without one
	fx.prices(t, prices.GasMarket, day.Add(-42*time.Hour), 24*time.Hour, 0.4, 0.5)
	from, to := day.Add(-24*time.Hour), day.Add(72*time.Hour)
	price, err := fx.c.GasUnitPrices(context.Background(), from, to)
	if err != nil {
		t.Fatal(err)
	}
	priced := 0
	for at := from; at.Before(to); at = at.Add(time.Hour) {
		u, err := fx.c.UnitPrices(context.Background(), at)
		if err != nil {
			t.Fatal(err)
		}
		eur, ok := price(at)
		if ok != u.HasGas || !near(eur, u.GasEUR) {
			t.Errorf("%s: range %v %v, unit %+v", at, eur, ok, u)
		}
		if ok {
			priced++
		}
	}
	if priced == 0 || priced == 96 {
		t.Errorf("%d of 96 hours priced, want some", priced)
	}
	if _, ok := price(to); ok {
		t.Error("a moment after the period is not priced")
	}
}
