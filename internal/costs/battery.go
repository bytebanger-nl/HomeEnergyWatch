package costs

import (
	"context"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// BatteryValue is what a home battery's charging cost and its discharging
// was worth over a period, each kWh at the all-in price of electricity
// bought in its quarter hour (rate or market price with markup, energy tax
// and VAT), like UnitPrices. Net metering and fixed costs are left out:
// discharged energy counts as electricity not bought.
type BatteryValue struct {
	ChargedKWh    float64 `json:"charged_kwh"`
	DischargedKWh float64 `json:"discharged_kwh"`
	ChargeEUR     float64 `json:"charge_eur"`    // charged kWh at their price
	DischargeEUR  float64 `json:"discharge_eur"` // discharged kWh at their price
	// Unpriced: kWh (charged plus discharged) of quarter hours without a
	// contract or market price; they are left out of the euros.
	UnpricedKWh float64 `json:"unpriced_kwh"`
}

// ResultEUR is the discharge value minus the charge cost.
func (v BatteryValue) ResultEUR() float64 { return v.DischargeEUR - v.ChargeEUR }

// Battery prices a battery's quarter hours of [from, to) (its import is
// charging, its export discharging) through quarter(). Only for the energy
// timeline.
func (c *Calculator) Battery(ctx context.Context, deviceID string, from, to time.Time) (*BatteryValue, error) {
	out := &BatteryValue{}
	if c.water() {
		return out, nil
	}
	timeline, err := c.Contracts.List(ctx)
	if err != nil {
		return nil, err
	}
	qs, err := c.Store.Quarters(ctx, deviceID, from, to)
	if err != nil {
		return nil, err
	}
	power, err := c.Store.Prices(ctx, prices.Market, from, to)
	if err != nil {
		return nil, err
	}
	loc := c.loc()
	for _, q := range qs {
		in, ex := val(q.ImportKWh), val(q.ExportKWh)
		out.ChargedKWh += in
		out.DischargedKWh += ex
		if in == 0 && ex == 0 {
			continue
		}
		contract := timeline.At(q.Start.In(loc).Format(dateLayout))
		if contract == nil {
			out.UnpricedKWh += in + ex
			continue
		}
		one := 1.0
		var b Bucket
		quarter(&b, store.Quarter{Start: q.Start, ImportKWh: &one}, contract, power, nil, 0, 0, loc, 0)
		if b.Missing.Prices > 0 {
			out.UnpricedKWh += in + ex
			continue
		}
		p := b.ElectricityEUR + b.ElectricityTaxEUR
		out.ChargeEUR += in * p
		out.DischargeEUR += ex * p
	}
	return out, nil
}
