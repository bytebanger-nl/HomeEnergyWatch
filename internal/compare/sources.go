package compare

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
	"github.com/bytebanger-nl/homeenergywatch/internal/ista"
)

// Views that can be compared.
const (
	ViewUsage = "verbruik"
	ViewCosts = "kosten"
)

// Service compares what the app shows: HomeWizard meters with usage from
// the quarter hours (as Verbruik shows it) and costs from the cost
// calculator of the meter's timeline (as Kosten shows it), and ista's
// heating. The PWA (through the server) and the PDF report both use it.
type Service struct {
	Recorder *history.Recorder
	Energy   *costs.Calculator // the P1 meter, sockets and kWh meters
	Water    *costs.Calculator // optional: the water meter
	Ista     *ista.Service     // optional: heating
	Loc      *time.Location
}

// ErrUnavailable: what was asked for is not configured.
var ErrUnavailable = errors.New("compare: niet beschikbaar")

func (m *Service) loc() *time.Location {
	if m.Loc == nil {
		return time.Local
	}
	return m.Loc
}

// Meter compares a meter of the given kind: view ViewUsage or ViewCosts,
// with the period ending before the day of until (today for the app, the
// end of the period for a report). For costs a P1 or water meter is the
// whole connection (contract, fixed costs); a socket or kWh meter is the
// import it took at the contract's price, as Kosten shows it.
func (m *Service) Meter(ctx context.Context, deviceID string, kind homewizard.Kind, view string, until time.Time) (*Result, error) {
	loc := m.loc()
	calc := m.Energy
	if kind == homewizard.KindWater {
		calc = m.Water
	}
	n := until.In(loc)
	end := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
	anchor := time.Date(end.AddDate(0, 0, -1).Year(), 1, 1, 0, 0, 0, 0, loc)
	basis := "year"
	if calc != nil && calc.Contracts != nil {
		tl, err := calc.Contracts.List(ctx)
		if err != nil {
			return nil, err
		}
		if c := tl.At(end.AddDate(0, 0, -1).Format(DayLayout)); c != nil {
			if t, err := time.ParseInLocation(DayLayout, tl.Chain(c)[0].Start, loc); err == nil {
				anchor, basis = t, "contract"
			}
		}
	}
	if m.Recorder == nil {
		return nil, ErrUnavailable
	}
	first, ok, err := m.Recorder.MeasuredFrom(ctx, deviceID)
	if err != nil {
		return nil, err
	}
	if !ok {
		first = end // no data: only the running period, empty
	}
	spec := Spec{Start: Anniversary(anchor, end), End: end, Loc: loc, First: first, Basis: basis}

	var fetch Fetch
	switch view {
	case ViewUsage:
		spec.Series, fetch = m.usage(deviceID, kind)
	case ViewCosts:
		if calc == nil {
			return nil, ErrUnavailable
		}
		spec.Series, fetch = costFetch(calc, deviceID, kind, loc)
	default:
		return nil, fmt.Errorf("onbekende weergave %q (verbruik, kosten)", view)
	}
	return Run(ctx, spec, fetch)
}

func (m *Service) usage(deviceID string, kind homewizard.Kind) ([]Series, Fetch) {
	type pick func(history.EnergyBucket) *float64
	var series []Series
	var picks []pick
	addS := func(key, label, unit string, p pick) {
		series = append(series, Series{key, label, unit})
		picks = append(picks, p)
	}
	switch kind {
	case homewizard.KindWater:
		addS("water_m3", "Water", "m³", func(b history.EnergyBucket) *float64 { return b.WaterM3 })
	default:
		addS("import_kwh", "Stroom afname", "kWh", func(b history.EnergyBucket) *float64 { return b.ImportKWh })
		addS("export_kwh", "Teruglevering", "kWh", func(b history.EnergyBucket) *float64 { return b.ExportKWh })
		if kind == homewizard.KindP1 {
			addS("gas_m3", "Gas", "m³", func(b history.EnergyBucket) *float64 { return b.GasM3 })
		}
	}
	return series, func(ctx context.Context, spans []Span) ([]Values, error) {
		hs := make([]history.Span, len(spans))
		for i, s := range spans {
			hs[i] = history.Span{From: s.From, To: s.To}
		}
		bs, err := m.Recorder.Totals(ctx, deviceID, hs)
		if err != nil {
			return nil, err
		}
		out := make([]Values, len(bs))
		for i, b := range bs {
			v := Values{Values: make([]*float64, len(picks)), Complete: b.Complete}
			for j, p := range picks {
				if x := p(b); x != nil {
					v.Values[j] = round(*x)
				}
			}
			out[i] = v
		}
		return out, nil
	}
}

func costFetch(calc *costs.Calculator, deviceID string, kind homewizard.Kind, loc *time.Location) ([]Series, Fetch) {
	type pick func(*costs.Bucket) float64
	var series []Series
	var picks []pick
	addS := func(key, label string, p pick) {
		series = append(series, Series{key, label, "EUR"})
		picks = append(picks, p)
	}
	whole := kind == homewizard.KindP1 || kind == homewizard.KindWater
	addS("total_eur", "Totaal", func(b *costs.Bucket) float64 { return b.TotalEUR })
	switch kind {
	case homewizard.KindP1:
		addS("electricity_eur", "Stroom", func(b *costs.Bucket) float64 { return b.ElectricityNetEUR })
		addS("gas_eur", "Gas", func(b *costs.Bucket) float64 { return b.GasGrossEUR })
		addS("fixed_eur", "Vaste kosten", func(b *costs.Bucket) float64 { return b.FixedEUR })
	case homewizard.KindWater:
		addS("water_eur", "Water", func(b *costs.Bucket) float64 { return b.WaterGrossEUR })
		addS("fixed_eur", "Vaste kosten", func(b *costs.Bucket) float64 { return b.FixedEUR })
	}
	return series, func(ctx context.Context, spans []Span) ([]Values, error) {
		out := make([]Values, len(spans))
		from, to := spans[0].From, spans[len(spans)-1].To
		if !to.After(from) {
			return out, nil
		}
		var res *costs.Result
		var err error
		if whole {
			res, err = calc.Calculate(ctx, deviceID, from, to, costs.BucketMonth)
		} else {
			res, err = calc.Usage(ctx, deviceID, from, to, costs.BucketMonth)
		}
		if err != nil {
			return nil, err
		}
		byMonth := map[string]*costs.Bucket{}
		for i := range res.Buckets {
			byMonth[res.Buckets[i].Start.In(loc).Format("2006-01")] = &res.Buckets[i]
		}
		for i, sp := range spans {
			b := byMonth[sp.From.In(loc).Format("2006-01")]
			if b == nil || !sp.To.After(sp.From) {
				continue
			}
			days := int(sp.To.Sub(sp.From).Hours()/24 + 0.5)
			if b.Missing.ContractDays >= days {
				continue // no contract at all: no costs, not zero
			}
			v := Values{Values: make([]*float64, len(picks)), Complete: b.Complete}
			for j, p := range picks {
				v.Values[j] = round(p(b))
			}
			out[i] = v
		}
		return out, nil
	}
}

// Heating compares the heating of an ista address (cuid "", the first)
// per room (no ids: all rooms; a room is its radiators, each counted once):
// units of the room or of the dwelling, or the
// costs as Kosten shows them. The period starts at the running settlement
// period and ends before the day of until or after the last day ista
// measured (ista lags a few days), so every year covers the same measured
// days.
func (m *Service) Heating(ctx context.Context, cuid string, rooms []int64, view string, until time.Time) (*Result, error) {
	svc := m.Ista
	if svc == nil {
		return nil, ErrUnavailable
	}
	addrs, err := svc.Addresses(ctx)
	if err != nil {
		return nil, err
	}
	var a *ista.Address
	for i := range addrs {
		if cuid == "" || addrs[i].Cuid == cuid {
			a = &addrs[i]
			break
		}
	}
	if a == nil {
		return nil, ista.ErrNoAddress
	}
	// the room's radiators, as the cost range finds them
	var idx []int
	if len(rooms) > 0 {
		if idx, err = ista.RoomIndexes(*a, rooms); err != nil {
			return nil, err
		}
	}
	scoped := len(idx) > 0
	day := func(s string) (time.Time, bool) {
		t, err := time.Parse(ista.DayLayout, s)
		return t, err == nil
	}
	today := until.In(m.loc())
	end := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	if last, ok := day(a.LastMeasured); ok && last.AddDate(0, 0, 1).Before(end) {
		end = last.AddDate(0, 0, 1)
	} else if !ok {
		end = time.Time{}
	}
	first := end
	for _, p := range a.Periods {
		if t, ok := day(p.Start); ok && t.Before(first) {
			first = t
		}
	}
	if t, ok := day(a.MoveIn); ok && t.After(first) {
		first = t
	}
	// the running settlement period: the last one that starts before end
	start := time.Time{}
	for _, p := range a.Periods {
		if t, ok := day(p.Start); ok && t.Before(end) && t.After(start) {
			start = t
		}
	}
	if start.IsZero() {
		start = Anniversary(time.Date(end.Year(), 1, 1, 0, 0, 0, 0, time.UTC), end)
	} else if start.Before(AddYears(end, -1)) {
		// the running period is not listed yet (ista publishes it late):
		// its start a year after the last one, never more than a year
		start = Anniversary(start, end)
	}
	if end.IsZero() {
		start = end
	}
	spec := Spec{Start: start, End: end, Loc: time.UTC, First: first, Basis: "ista"}

	monthKey := func(s string) string {
		if len(s) >= 7 {
			return s[:7]
		}
		return s
	}
	spanDays := func(sp Span) int { return int(sp.To.Sub(sp.From).Hours()/24 + 0.5) }
	var fetch Fetch
	switch view {
	case ViewUsage:
		unit := a.Unit
		if unit == "" {
			unit = "eenheden" // as the heating view calls them
		}
		spec.Series = []Series{{"units", "Verwarming", unit}}
		fetch = func(ctx context.Context, spans []Span) ([]Values, error) {
			out := make([]Values, len(spans))
			from, to := spans[0].From, spans[len(spans)-1].To
			if !to.After(from) {
				return out, nil
			}
			u, err := svc.Usage(ctx, a.Cuid, from, to.AddDate(0, 0, -1), ista.BucketMonth)
			if err != nil {
				return nil, err
			}
			by := map[string]ista.Bucket{}
			for _, b := range u.Buckets {
				by[monthKey(b.Start)] = b
			}
			for i, sp := range spans {
				b, ok := by[sp.From.Format("2006-01")]
				if !ok || !sp.To.After(sp.From) {
					continue
				}
				v := b.Total
				if scoped {
					v = ista.SumRooms(b.Units, idx)
				}
				if v == nil {
					continue
				}
				out[i] = Values{Values: []*float64{round(*v)}, Complete: b.Missing == 0 && b.Days == spanDays(sp)}
			}
			return out, nil
		}
	case ViewCosts:
		spec.Series = []Series{{"total_eur", "Totaal", "EUR"}, {"variable_eur", "Verbruik", "EUR"}, {"fixed_eur", "Vast deel", "EUR"}}
		if scoped {
			spec.Series = []Series{{"variable_eur", "Verbruik", "EUR"}}
		}
		fetch = func(ctx context.Context, spans []Span) ([]Values, error) {
			out := make([]Values, len(spans))
			from, to := spans[0].From, spans[len(spans)-1].To
			if !to.After(from) {
				return out, nil
			}
			var c ista.CostRange
			var err error
			if scoped {
				c, err = svc.RoomCostRange(ctx, a.Cuid, rooms, from, to.AddDate(0, 0, -1), ista.BucketMonth)
			} else {
				c, err = svc.CostRange(ctx, a.Cuid, from, to.AddDate(0, 0, -1), ista.BucketMonth)
			}
			if err != nil {
				return nil, err
			}
			by := map[string]ista.CostBucket{}
			for _, b := range c.Buckets {
				by[monthKey(b.Start)] = b
			}
			for i, sp := range spans {
				b, ok := by[sp.From.Format("2006-01")]
				if !ok || !sp.To.After(sp.From) {
					continue
				}
				complete := b.Missing == 0 && b.Unpriced == 0 && b.Days == spanDays(sp)
				var vals []*float64
				if scoped {
					vals = []*float64{b.Variable} // the room's own costs (RoomCostRange)
				} else {
					vals = []*float64{b.Total, b.Variable, b.Fixed}
				}
				if vals[0] == nil {
					continue
				}
				for j, x := range vals {
					if x != nil {
						vals[j] = round(*x)
					}
				}
				out[i] = Values{Values: vals, Complete: complete}
			}
			return out, nil
		}
	default:
		return nil, fmt.Errorf("onbekende weergave %q (verbruik, kosten)", view)
	}
	return Run(ctx, spec, fetch)
}
