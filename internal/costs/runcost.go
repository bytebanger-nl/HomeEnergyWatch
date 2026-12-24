package costs

import (
	"context"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// SlotStep is the length of one price slot: a quarter hour, the resolution
// of the measurements and of the dynamic prices.
const SlotStep = 15 * time.Minute

// slot is one quarter hour of a PriceSet: the contract that applies, and
// whether its price comes from the forecast (with the forecast's band).
type slot struct {
	contract *Contract
	forecast bool
	band     *[2]float64
}

// PriceSet is the electricity market prices of [From, To) with the contract
// of each quarter hour, read in one snapshot: what the dashboard tariffs
// price through the same quarter() rules as the cost overview.
type PriceSet struct {
	From, To time.Time
	slots    []slot
	power    []store.MarketPrice
	loc      *time.Location
}

// electricityNet is the electricity part of a bucket's total: supply and tax
// less the credits for export and netting.
func electricityNet(b *Bucket) float64 {
	return b.ElectricityEUR + b.ElectricityTaxEUR - b.ExportEUR - b.NettingEUR
}

// UnitPrices is what one more kWh of electricity and one more m³ of gas cost
// at a moment under the contract of that day, all-in: market price or fixed
// rate, supplier markup, energy tax and VAT. It ignores the net-metering
// position (an extra kWh is priced as bought): the rules compare price
// levels. Fixed costs are left out.
type UnitPrices struct {
	Forecast       bool
	Band           *[2]float64
	ElectricityEUR float64 // per kWh
	GasEUR         float64 // per m³
	// HasElectricity and HasGas are false without a contract for the day or
	// without the market price a dynamic contract needs.
	HasElectricity, HasGas bool
	// Gas is the expected gas day GasEUR comes from (nil: a published price
	// or a fixed rate); GasBand is its band through the contract.
	Gas     *prices.GasDay
	GasBand *[2]float64
}

// UnitPrices prices one kWh and one m³ at t, through the same rules as the
// cost overview. Only for the energy timeline.
func (c *Calculator) UnitPrices(ctx context.Context, t time.Time) (UnitPrices, error) {
	var out UnitPrices
	if c.water() {
		return out, nil
	}
	// a quarter that starts at t, with prices around it (a gas day starts at
	// 06:00 the day before at the latest)
	tar, err := c.tariffsAt(ctx, t.Add(-30*time.Hour), t.Add(time.Hour))
	if err != nil {
		return out, err
	}
	return tar.unit(t, c.loc()), nil
}

func (tar tariffs) unit(t time.Time, loc *time.Location) UnitPrices {
	var out UnitPrices
	contract := tar.timeline.At(t.In(loc).Format(dateLayout))
	if contract == nil {
		return out
	}
	out.ElectricityEUR, out.HasElectricity = importUnit(t, contract, tar.power, loc)
	out.GasEUR, out.HasGas = gasUnit(t, contract, tar.gas, loc)
	return out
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
	// a gas day starts at 06:00 the day before at the latest
	tar, err := c.tariffsAt(ctx, from.Add(-30*time.Hour), to.Add(time.Hour))
	if err != nil {
		return nil, err
	}
	gas := tar.gas
	loc := c.loc()
	return func(t time.Time) (float64, bool) {
		if t.Before(from) || !t.Before(to) {
			return 0, false
		}
		contract := tar.timeline.At(t.In(loc).Format(dateLayout))
		if contract == nil {
			return 0, false
		}
		return gasUnit(t, contract, gas, loc)
	}, nil
}

// gasForecastUnit prices one m³ at t with the expected gas day it falls in,
// through the same rules as a published price.
func gasForecastUnit(u *UnitPrices, t time.Time, contract *Contract, days []prices.GasDay, loc *time.Location) {
	i := sort.Search(len(days), func(i int) bool { return days[i].End.After(t) })
	if i == len(days) || days[i].Start.After(t) {
		return
	}
	d := &days[i]
	price := func(v float64) (float64, bool) {
		return gasUnit(t, contract, []store.MarketPrice{{Start: d.Start, Duration: d.End.Sub(d.Start), Value: v}}, loc)
	}
	if u.GasEUR, u.HasGas = price(d.Value); !u.HasGas {
		return
	}
	u.Gas = d
	if d.Band != nil {
		var band [2]float64
		for i, v := range d.Band {
			band[i], _ = price(v)
		}
		u.GasBand = &band
	}
}

func importUnit(t time.Time, c *Contract, power []store.MarketPrice, loc *time.Location) (float64, bool) {
	one := 1.0
	var b Bucket
	quarter(&b, store.Quarter{Start: t, ImportKWh: &one}, c, power, nil, 0, 0, loc, 0)
	return electricityNet(&b), b.Missing.Prices == 0
}

// WithForecast makes a private forecast snapshot. Never mutate the billing,
// history or automation inputs. Keep each complete projection as one hour.
// For a partially published hour only fill its still missing quarters.
func (s PriceSet) WithForecast(r *prices.Release, now time.Time) PriceSet {
	if !r.Fresh(now) {
		return s
	}
	s.slots = append([]slot(nil), s.slots...)
	// Only copy the forecast horizon, never the earlier market prices.
	first := sort.Search(len(s.power), func(i int) bool { return s.power[i].Start.Add(s.power[i].Duration).After(s.From.Truncate(time.Hour)) })
	original := s.power[first:]
	today, _ := prices.DayBounds(now)
	limit := today.In(prices.Amsterdam).AddDate(0, 0, prices.ForecastDays+1)
	var extra []store.MarketPrice
	for _, h := range r.Hours {
		end := h.Start.Add(time.Hour)
		if end.Before(s.From) || !h.Start.Before(s.To) || !h.Start.Before(limit) {
			continue
		}
		var missing []store.MarketPrice
		for t := h.Start; t.Before(end); t = t.Add(SlotStep) {
			if _, ok := priceAt(original, t); !ok && !t.Before(now) {
				missing = append(missing, store.MarketPrice{Start: t, Duration: SlotStep, Value: h.Value * 1000, Source: "RuneFlow"})
			}
		}
		if len(missing) == 0 {
			continue
		}
		complete := len(missing) == 4
		if complete {
			missing = missing[:1]
			missing[0].Duration = time.Hour
		}
		extra = append(extra, missing...)
		for t := h.Start; t.Before(end); t = t.Add(SlotStep) {
			if t.Before(s.From) || !t.Before(s.To) {
				continue
			}
			sl := &s.slots[int(t.Sub(s.From)/SlotStep)]
			if sl.contract == nil || sl.contract.Type != TypeDynamic {
				continue
			}
			_, actual := priceAt(original, t)
			sl.forecast = !t.Before(now) && (sl.contract.Electricity.Hourly || !actual)
			if complete && h.Band != nil {
				var band [2]float64
				for i, v := range h.Band {
					p := missing[0]
					p.Value = v * 1000
					band[i], _ = importUnit(t, sl.contract, []store.MarketPrice{p}, s.loc)
				}
				sl.band = &band
			}
		}
	}
	if len(extra) > 0 {
		s.power = append(original[:len(original):len(original)], extra...)
		sort.Slice(s.power, func(i, j int) bool { return s.power[i].Start.Before(s.power[j].Start) })
	}
	return s
}

// UnitRange prices the dashboard in one read, also for fixed contracts
// without market data and gas days spanning a contract change. The optional
// forecasts (r for electricity, gas for the gas days, oldest first) only fill
// what is missing from now on, and only in the answer.
func (c *Calculator) UnitRange(ctx context.Context, from, to time.Time, r *prices.Release, gas []prices.GasDay, now time.Time) (Timeline, []UnitPrices, error) {
	tar, err := c.tariffsAt(ctx, from.Truncate(time.Hour), to.Add(time.Hour))
	if err != nil {
		return nil, nil, err
	}
	// Dashboard tariffs need only contracts and market prices, no meter history.
	set := PriceSet{From: from, To: to, loc: c.loc(), power: tar.power}
	if r.Fresh(now) {
		for t := from; t.Before(to); t = t.Add(SlotStep) {
			set.slots = append(set.slots, slot{contract: tar.timeline.At(t.In(set.loc).Format(dateLayout))})
		}
		set = set.WithForecast(r, now)
		tar.power = set.power
	}
	var out []UnitPrices
	for t := from; t.Before(to); t = t.Add(SlotStep) {
		u := tar.unit(t, set.loc)
		if u.HasElectricity && len(set.slots) > 0 {
			sl := set.slots[len(out)]
			u.Forecast, u.Band = sl.forecast, sl.band
		}
		if contract := tar.timeline.At(t.In(set.loc).Format(dateLayout)); contract != nil && !u.HasGas && !t.Before(now) {
			gasForecastUnit(&u, t, contract, gas, set.loc)
		}
		out = append(out, u)
	}
	return tar.timeline, out, nil
}
