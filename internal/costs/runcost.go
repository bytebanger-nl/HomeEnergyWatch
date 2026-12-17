package costs

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// SlotStep is the length of one price slot: a quarter hour, the resolution
// of the measurements and of the dynamic prices.
const SlotStep = 15 * time.Minute

// slot is one quarter hour of a PriceSet: the contract that applies, and the
// net-metering position of the year (cumulative import and export) before it,
// from the measured history. unsure: that position is not fully measured
// since 1 January (a missing or partial quarter hour came before it).
type slot struct {
	start      time.Time
	contract   *Contract
	year       int
	cumI, cumE float64
	unsure     bool
	forecast   bool
	band       *[2]float64
}

// PriceSet is the energy prices of [From, To) of one meter, read in one
// snapshot. Every run a caller compares is priced from this set, through the
// same quarter() rules as the cost overview.
type PriceSet struct {
	From, To time.Time
	slots    []slot
	power    []store.MarketPrice
	loc      *time.Location
	// importOnly: the caller states the meter takes power from the grid only
	// (no own generation or storage), also in the quarters that were not
	// measured. Without that statement a run's cost rests on future export
	// that is not known, so it is conditional (see conditional).
	importOnly bool
	gas        func(t time.Time) (float64, bool)
}

// Run is the cost of one run as a whole scenario: the energy per quarter hour
// from its start, priced with the net-metering position that run creates. EUR
// is the electricity cost of the run (supply, tax, VAT, less the feed-in
// credit and netting), without fixed costs.
type Run struct {
	EUR float64
	// Known: every quarter hour that uses energy has a known price.
	Known bool
	// Netted: part of the energy is netted against this year's feed-in.
	Netted bool
	// Conditional: the cost rests on something not known yet: the feed-in and
	// own generation that come after the moment of the run, unless the caller
	// stated the meter is import-only; and, before 2027, a netting position
	// that is not fully measured and could still change the netting (see
	// PriceSet.conditional). Not a final cost.
	Conditional bool
}

// QuarterPrice is what one more kWh imported costs in one quarter hour, given
// the meter's real net-metering position there.
type QuarterPrice struct {
	Forecast   bool
	Band       *[2]float64
	ImportEUR  float64 // all-in contract tariff before individual netting
	Start      time.Time
	Contract   string // the contract that applies (empty without one)
	ContractID int64
	Dynamic    bool    // the contract follows the market price
	EURPerKWh  float64 // for one extra kWh, incl. VAT
	Known      bool    // the price of that quarter hour is known
}

// PriceSet reads the inputs of the meter deviceID once and returns the
// energy prices of [from, to). importOnly states that the meter takes power
// from the grid only (see PriceSet.importOnly). Water has no energy prices: the
// set is empty.
func (c *Calculator) PriceSet(ctx context.Context, deviceID string, from, to time.Time, importOnly bool) (PriceSet, error) {
	set := PriceSet{From: from, To: to, importOnly: importOnly}
	if c.water() || !to.After(from) {
		return set, nil
	}
	in, err := c.load(ctx, deviceID, from, to)
	if err != nil {
		return set, err
	}
	loc := c.loc()
	set.loc, set.power = loc, in.power
	set.slots = netWalk(in, from, to, loc)
	set.gas = func(t time.Time) (float64, bool) {
		contract := in.timeline.At(t.In(loc).Format(dateLayout))
		if contract == nil {
			return 0, false
		}
		return gasUnit(t, contract, in.gas, loc)
	}
	return set, nil
}

// netWalk goes through the quarter hours from 1 January to to, applying each
// measured quarter to the net-metering position, and records the position
// before every quarter hour from from on. Quarters that were not measured
// completely make the position of their year unsure from there on.
func netWalk(in *inputs, from, to time.Time, loc *time.Location) []slot {
	measured := make(map[int64]store.Quarter, len(in.quarters))
	for _, q := range in.quarters {
		measured[q.Start.Unix()] = q
	}
	out := make([]slot, 0, max(0, int(to.Sub(from)/SlotStep)))
	year := -1
	var cumI, cumE float64
	unsure := false
	for t := floor(from, BucketYear, loc); t.Before(to); t = t.Add(SlotStep) {
		if y := t.In(loc).Year(); y != year {
			year, cumI, cumE, unsure = y, 0, 0, false // net metering runs per calendar year
		}
		q, ok := measured[t.Unix()]
		contract := in.timeline.At(t.In(loc).Format(dateLayout))
		if !t.Before(from) {
			out = append(out, slot{start: t, contract: contract, year: year, cumI: cumI, cumE: cumE, unsure: unsure})
		} else if !ok || q.Quality != history.QualityComplete {
			unsure = true // history that is not measured completely
		}
		if ok {
			cumI, cumE = quarter(&Bucket{}, q, contract, in.power, in.gas, cumI, cumE, loc, 0)
		}
	}
	return out
}

// Quarters returns the quarter hours of [From, To), each with the price of one
// extra kWh there.
func (s PriceSet) Quarters() []QuarterPrice {
	out := make([]QuarterPrice, 0, len(s.slots))
	for i := range s.slots {
		sl := &s.slots[i]
		qp := QuarterPrice{Start: sl.start, Forecast: sl.forecast, Band: sl.band}
		if sl.contract != nil {
			qp.Contract, qp.ContractID, qp.Dynamic = sl.contract.Name, sl.contract.ID, sl.contract.Type == TypeDynamic
		}
		r := s.runAt(i, []float64{1})
		qp.EURPerKWh, qp.Known = r.EUR, r.Known
		qp.ImportEUR = r.EUR
		if r.Netted {
			qp.ImportEUR, _ = importUnit(sl.start, sl.contract, s.power, s.loc)
		}
		out = append(out, qp)
	}
	return out
}

// Gas returns the all-in price of one m³ of gas at t (as GasUnitPrices), for
// t in [From, To).
func (s PriceSet) Gas(t time.Time) (float64, bool) {
	if s.gas == nil || t.Before(s.From) || !t.Before(s.To) {
		return 0, false
	}
	return s.gas(t)
}

// Run prices a run that starts at start (a quarter hour of the set) and uses
// kwh[j] in its j-th quarter hour, as one scenario. false when the run does not
// lie inside the set.
func (s PriceSet) Run(start time.Time, kwh []float64) (Run, bool) {
	if start.Before(s.From) || len(kwh) == 0 {
		return Run{}, false
	}
	d := start.Sub(s.From)
	if d%SlotStep != 0 {
		return Run{}, false
	}
	i := int(d / SlotStep)
	if i+len(kwh) > len(s.slots) {
		return Run{}, false
	}
	return s.runAt(i, kwh), true
}

// runAt prices kwh from slot i on. The net-metering position is carried from
// quarter hour to quarter hour, so each quarter's netting sees the energy of
// the quarters before it in the run; at a new calendar year the position is
// the one the set holds for that year.
func (s PriceSet) runAt(i int, kwh []float64) Run {
	r := Run{Known: true}
	var cumI, cumE float64
	year := -1
	for j, x := range kwh {
		sl := &s.slots[i+j]
		if sl.year != year {
			cumI, cumE, year = sl.cumI, sl.cumE, sl.year
		}
		if x == 0 {
			continue
		}
		q := store.Quarter{Start: sl.start}
		imp := x
		q.ImportKWh = &imp
		var b Bucket
		if sl.contract == nil {
			r.Known = false
			continue
		}
		n0 := math.Min(cumI, cumE)
		nI, nE := quarter(&b, q, sl.contract, s.power, nil, cumI, cumE, s.loc, 0)
		if b.Missing.Prices > 0 {
			r.Known = false
		}
		r.EUR += electricityNet(&b)
		if sl.year < NettingEndsYear && math.Min(nI, nE) > n0 {
			r.Netted = true
		}
		if s.conditional(sl, cumI, cumE) {
			r.Conditional = true
		}
		cumI, cumE = nI, nE
	}
	return r
}

// conditional reports whether the cost of energy in slot sl, with the
// netting position cumI/cumE before it, rests on something not known yet.
//   - Without the import-only statement the feed-in after the run is unknown.
//   - With it, the only unknown is an unmeasured netting position, and only
//     while netting applies (before NettingEndsYear). Import-only means the
//     quarters that were not measured had no export either, so the year's
//     export is exactly the measured cumE, and only the import is too low.
//     The netting room min(import, export) is then already exact when
//     cumE <= cumI: more import does not change it. A meter that never
//     exported (cumE 0) is final, however much history is missing.
func (s PriceSet) conditional(sl *slot, cumI, cumE float64) bool {
	if !s.importOnly {
		return true
	}
	return sl.year < NettingEndsYear && sl.unsure && cumE > cumI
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
// levels. Runs are priced by PriceSet.Run instead. Fixed costs are left out.
type UnitPrices struct {
	Forecast       bool
	Band           *[2]float64
	ElectricityEUR float64 // per kWh
	GasEUR         float64 // per m³
	// HasElectricity and HasGas are false without a contract for the day or
	// without the market price a dynamic contract needs.
	HasElectricity, HasGas bool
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

func importUnit(t time.Time, c *Contract, power []store.MarketPrice, loc *time.Location) (float64, bool) {
	one := 1.0
	var b Bucket
	quarter(&b, store.Quarter{Start: t, ImportKWh: &one}, c, power, nil, 0, 0, loc, 0)
	return electricityNet(&b), b.Missing.Prices == 0
}

// WithForecast makes a private advice snapshot. Never mutate the billing,
// history or automation inputs. Keep each complete projection as one hour.
// For a partially published hour only fill its still missing quarters.
func (s PriceSet) WithForecast(r *prices.Release, now time.Time) PriceSet {
	if !r.Fresh(now) {
		return s
	}
	s.slots = append([]slot(nil), s.slots...)
	// netWalk has consumed the preceding months. Only copy the advice horizon.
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
// without market data and gas days spanning a contract change.
func (c *Calculator) UnitRange(ctx context.Context, from, to time.Time, r *prices.Release, now time.Time) (Timeline, []UnitPrices, error) {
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
		out = append(out, u)
	}
	return tar.timeline, out, nil
}
