package costs

import (
	"context"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// UnitPrices is what one more kWh of electricity and one more m³ of gas cost
// at a moment under the contract of that day, all-in: market price or fixed
// rate, supplier markup, energy tax and VAT. Net metering is left out (an
// extra kWh is priced as bought), and so are fixed costs.
type UnitPrices struct {
	ElectricityEUR float64 // per kWh
	GasEUR         float64 // per m³
	// HasElectricity and HasGas are false without a contract for the day or
	// without the market price a dynamic contract needs.
	HasElectricity, HasGas bool
}

// UnitPrices prices one kWh and one m³ at t through quarter(), so it follows
// the cost rules of the cost overview. Only for the energy timeline.
func (c *Calculator) UnitPrices(ctx context.Context, t time.Time) (UnitPrices, error) {
	var out UnitPrices
	if c.water() {
		return out, nil
	}
	timeline, err := c.Contracts.List(ctx)
	if err != nil {
		return out, err
	}
	loc := c.loc()
	contract := timeline.At(t.In(loc).Format(dateLayout))
	if contract == nil {
		return out, nil
	}
	// a quarter that starts at t, with prices around it (a gas day starts at
	// 06:00 the day before at the latest)
	from, to := t.Add(-30*time.Hour), t.Add(time.Hour)
	power, err := c.Store.Prices(ctx, prices.Market, from, to)
	if err != nil {
		return out, err
	}
	gas, err := c.Store.Prices(ctx, prices.GasMarket, from, to)
	if err != nil {
		return out, err
	}
	one := 1.0
	var e Bucket
	quarter(&e, store.Quarter{Start: t, ImportKWh: &one}, contract, power, gas, 0, 0, loc, 0)
	if e.Missing.Prices == 0 {
		out.ElectricityEUR, out.HasElectricity = e.ElectricityEUR+e.ElectricityTaxEUR, true
	}
	out.GasEUR, out.HasGas = gasUnit(t, contract, gas, loc)
	return out, nil
}

// gasUnit prices one m³ of gas used at t through quarter(): what it costs
// all-in and whether it could be priced.
func gasUnit(t time.Time, contract *Contract, gas []store.MarketPrice, loc *time.Location) (float64, bool) {
	one := 1.0
	var g Bucket
	quarter(&g, store.Quarter{Start: t, GasM3: &one}, contract, nil, gas, 0, 0, loc, 0)
	if g.Missing.GasPrices != 0 {
		return 0, false
	}
	return g.GasEUR + g.GasTaxEUR, true
}

// GasUnitPrices returns the all-in price of one m³ of gas at any t in
// [from, to), as UnitPrices gives it, from one read of the contracts and
// the gas prices: for pricing many moments of a period (the boiler view).
// The returned func reports false without a contract or market price, or
// for t outside the period.
func (c *Calculator) GasUnitPrices(ctx context.Context, from, to time.Time) (func(t time.Time) (float64, bool), error) {
	none := func(time.Time) (float64, bool) { return 0, false }
	if c.water() || !to.After(from) {
		return none, nil
	}
	timeline, err := c.Contracts.List(ctx)
	if err != nil {
		return nil, err
	}
	// a gas day starts at 06:00 the day before at the latest
	gas, err := c.Store.Prices(ctx, prices.GasMarket, from.Add(-30*time.Hour), to.Add(time.Hour))
	if err != nil {
		return nil, err
	}
	loc := c.loc()
	return func(t time.Time) (float64, bool) {
		if t.Before(from) || !t.Before(to) {
			return 0, false
		}
		contract := timeline.At(t.In(loc).Format(dateLayout))
		if contract == nil {
			return 0, false
		}
		return gasUnit(t, contract, gas, loc)
	}, nil
}
