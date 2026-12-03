// Package boiler sets the gas meter's usage next to the heating demand of
// the central heating zones (tado): per 5 minutes the gas used and whether
// it went to heating (a zone asked for heat) or to hot water (no zone did),
// and from that how often and how long the boiler burned.
//
// An SMR 5 meter reports its gas counter every 5 minutes; the recorder
// keeps the last value of every minute, so the counter at each 5-minute
// boundary gives the gas of that step. A zone's demand is polled less often
// (tado: every 15 minutes), so each sample stands until the next one.
//
// The boiler's full rate is not configured but learned: one of the largest
// heating steps in the week before the end of the period (fullRank). Burn time is
// estimated from it, so a boiler that burned longer at a lower rate looks
// like a shorter burn at full rate; BurnSpanMin gives the upper bound.
//
// The gas of each step is priced with the all-in gas price at that step
// (GasPrice: market price or fixed rate, markup, energy tax and VAT, as the
// cost overview counts it); fixed costs are not split. The split is
// approximate: hot water drawn during a heat demand counts as heating.
package boiler

import (
	"context"
	"log/slog"
	"math"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

const (
	// Step is the resolution of the gas: the meter's reporting interval.
	Step = 5 * time.Minute
	// hourlyAbove: longer periods are returned per hour (the summary is
	// still computed per Step).
	hourlyAbove = 48 * time.Hour
	// MaxSpan is the longest period asked for at once.
	MaxSpan = 8 * 24 * time.Hour
	// demandHold: how long a zone's demand sample stands (tado's poll
	// interval plus slack for a late poll).
	demandHold = 20 * time.Minute
	// counterHold: how old the last counter reading at a step boundary may
	// be; older (the gateway or the meter was away) leaves the step unknown
	// rather than counting a missed meter step as 0.
	counterHold = 3 * time.Minute
	// fullWindow: the period before the end in which the full rate is
	// learned.
	fullWindow = 7 * 24 * time.Hour
	// fullRank: the full rate is the fullRank-th largest heating step of
	// the week, so one outlier (a late meter step counted twice, hot water
	// drawn during a heat demand) does not set it
	fullRank = 3
	// coarseAbove: a meter whose counter changes less often than this
	// (typically: DSMR 4 reports gas once an hour) cannot show burns
	coarseAbove = 15 * time.Minute
	// minBurnL: a heating step with less gas (the counter counts in litres,
	// so 1 L may be the tail of the step before) does not start a burn.
	minBurnL = 2
	// minChanges: the counter changes needed to tell how often it reports
	minChanges = 6
)

// Zone is a central heating zone with a demand metric (a tado room).
type Zone struct {
	ID     string
	Name   string
	Metric string // the metric key of its demand in %
}

// Store is the storage the service reads.
type Store interface {
	Minutes(ctx context.Context, deviceID string, from, to time.Time) ([]store.Minute, error)
	PluginSeries(ctx context.Context, deviceID, metric string, from, to time.Time, step time.Duration) ([]store.PluginPoint, error)
}

// GasPrices reads the gas prices of [from, to) once and returns the
// all-in price of one m³ of gas used at t, incl. VAT; ok is false without a
// contract or a market price for t.
type GasPrices func(ctx context.Context, from, to time.Time) (func(t time.Time) (eur float64, ok bool), error)

// Service computes the boiler view.
type Service struct {
	Store Store
	Zones func() []Zone // the zones with heating demand
	// Price prices the gas (optional: without it there are no euros)
	Price GasPrices
	Log   *slog.Logger // optional
	Now   func() time.Time
}

// Point is one step of the chart. The gas fields are nil when the gas of
// the step is not known; otherwise one of them holds it and the others 0.
type Point struct {
	T time.Time `json:"t"`
	// HeatingL: gas while a zone asked for heat; WaterL: gas while none did
	// (hot water); UnknownL: gas while no zone's demand was known.
	HeatingL  *float64 `json:"heating_l"`
	WaterL    *float64 `json:"water_l"`
	UnknownL  *float64 `json:"unknown_l"`
	DemandPct *float64 `json:"demand_pct"` // the highest demand of the zones
	// EUR: what the point's known gas cost; nil when a step with gas has
	// no price.
	EUR *float64 `json:"eur"`
}

// Summary is computed per Step over the period up to now.
type Summary struct {
	HeatingL  float64  `json:"heating_l"`
	WaterL    float64  `json:"water_l"`
	UnknownL  float64  `json:"unknown_l"`
	DemandPct *float64 `json:"demand_pct"` // mean highest demand
	// HeatingEUR, WaterEUR, UnknownEUR: what the gas of each part cost
	// (variable costs only, incl. VAT); nil when a step of that part with
	// gas has no price (no contract, no market price), or no step with gas
	// of the period has one.
	HeatingEUR *float64 `json:"heating_eur"`
	WaterEUR   *float64 `json:"water_eur"`
	UnknownEUR *float64 `json:"unknown_eur"`
	// FullLPerH: the learned full rate; nil without heating gas in the
	// week before the end.
	FullLPerH *float64 `json:"full_l_per_h"`
	// BurnPct: the share of the time with known gas and demand the boiler
	// burned, counted at full rate.
	BurnPct *float64 `json:"burn_pct"`
	// Burns: runs of consecutive heating steps. BurnMin: their mean length
	// at full rate; BurnSpanMin: the mean length of their steps (the most
	// it can have been).
	Burns       int      `json:"burns"`
	BurnMin     *float64 `json:"burn_min"`
	BurnSpanMin *float64 `json:"burn_span_min"`
	Minutes     int      `json:"minutes"` // with known gas and demand
}

// Result is the boiler view of a period.
type Result struct {
	// Coarse: the meter reports gas less often than every 5 minutes (DSMR
	// 4: hourly), so the split and the burn figures are left out.
	Coarse  bool      `json:"coarse"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	StepS   int       `json:"step_s"`
	Zones   []string  `json:"zones"`
	Points  []Point   `json:"points"`
	Summary Summary   `json:"summary"`
}

// step is one Step with its gas (nil: not known) and demand.
type step struct {
	t      time.Time
	gas    *float64
	demand *float64
	eur    *float64 // the gas priced; nil: no gas or no price
}

func (s step) heating() bool { return s.gas != nil && s.demand != nil && *s.demand > 0 }

// View returns the boiler view of the gas meter over [from, to). Steps
// after now are left out.
func (s *Service) View(ctx context.Context, meter string, from, to time.Time) (*Result, error) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	hourly := to.Sub(from) > hourlyAbove
	from = from.Truncate(Step)
	if hourly {
		from = from.Truncate(time.Hour) // the points are whole hours
	}
	end := to
	if now.Before(end) {
		end = now.Truncate(Step) // the running step is not complete
	}
	var zones []Zone
	if s.Zones != nil {
		zones = s.Zones()
	}
	res := &Result{From: from, To: to, StepS: int(Step.Seconds()), Zones: []string{}, Points: []Point{}}
	for _, z := range zones {
		res.Zones = append(res.Zones, z.Name)
	}
	// the steps of the period and of the week before its end (full rate)
	start := from
	if w := end.Add(-fullWindow).Truncate(Step); w.Before(start) {
		start = w
	}
	steps, coarse, err := s.steps(ctx, meter, zones, start, end)
	if err != nil {
		return nil, err
	}
	var heats []float64
	var period []step
	for _, st := range steps {
		if st.heating() {
			heats = append(heats, *st.gas)
		}
		if !st.t.Before(from) {
			period = append(period, st)
		}
	}
	var full float64
	if len(heats) > 0 {
		sort.Sort(sort.Reverse(sort.Float64Slice(heats)))
		full = heats[min(fullRank, len(heats))-1]
	}
	if coarse {
		res.Coarse = true
		full = 0 // no burns from an hourly counter
		for i := range period {
			period[i].demand = nil // nor a split by demand
		}
	}
	s.price(ctx, period)
	res.Summary = summarize(period, full)
	if coarse {
		res.Summary.Burns = 0
		res.Summary.BurnSpanMin = nil
	}
	if hourly {
		res.StepS = int(time.Hour.Seconds())
	}
	res.Points = points(period, hourly)
	return res, nil
}

// steps returns every Step of [from, to) with its gas and demand, and
// whether the meter's counter changes too seldom to show burns (coarse).
func (s *Service) steps(ctx context.Context, meter string, zones []Zone, from, to time.Time) ([]step, bool, error) {
	if !to.After(from) {
		return nil, false, nil
	}
	mins, err := s.Store.Minutes(ctx, meter, from.Add(-counterHold), to.Add(time.Minute))
	if err != nil {
		return nil, false, err
	}
	var counter []reading
	for _, m := range mins {
		if m.GasM3 != nil {
			counter = append(counter, reading{m.Minute, *m.GasM3})
		}
	}
	// the counter at t: the last reading of a minute up to and including
	// the minute starting at t (a meter step stamped t arrives during it)
	i := 0
	at := func(t time.Time) *float64 {
		for i < len(counter) && !counter[i].t.After(t) {
			i++
		}
		if i == 0 || t.Sub(counter[i-1].t) > counterHold {
			return nil
		}
		v := counter[i-1].v
		return &v
	}
	type sample struct {
		t time.Time
		v float64
	}
	var demand [][]sample
	for _, z := range zones {
		ps, err := s.Store.PluginSeries(ctx, z.ID, z.Metric, from.Add(-demandHold), to, time.Minute)
		if err != nil {
			return nil, false, err
		}
		list := make([]sample, 0, len(ps))
		for _, p := range ps {
			list = append(list, sample{p.T, p.Avg})
		}
		demand = append(demand, list)
	}
	next := make([]int, len(demand))

	var out []step
	prev := at(from)
	for t := from; t.Before(to); t = t.Add(Step) {
		st := step{t: t}
		cur := at(t.Add(Step))
		if prev != nil && cur != nil && *cur >= *prev {
			l := math.Round((*cur-*prev)*1000*10) / 10
			st.gas = &l
		}
		prev = cur
		// per zone the last sample before the step's end, if recent enough
		for z, list := range demand {
			for next[z] < len(list) && list[next[z]].t.Before(t.Add(Step)) {
				next[z]++
			}
			if next[z] == 0 {
				continue
			}
			smp := list[next[z]-1]
			if t.Sub(smp.t) > demandHold {
				continue
			}
			if st.demand == nil || smp.v > *st.demand {
				v := smp.v
				st.demand = &v
			}
		}
		out = append(out, st)
	}
	return out, coarseCounter(counter), nil
}

// price sets each step's euros from one read of the prices. Without
// prices (no port, or reading them failed) the euros stay nil: the litres
// never depend on contracts or prices.
func (s *Service) price(ctx context.Context, steps []step) {
	if s.Price == nil || len(steps) == 0 {
		return
	}
	at, err := s.Price(ctx, steps[0].t, steps[len(steps)-1].t.Add(Step))
	if err != nil {
		if s.Log != nil {
			s.Log.Warn("boiler: gas prices", "err", err)
		}
		return
	}
	for i := range steps {
		st := &steps[i]
		switch {
		case st.gas == nil:
		case *st.gas == 0:
			st.eur = ptr(0) // no gas costs nothing, also without a price
		default:
			if eur, ok := at(st.t); ok {
				st.eur = ptr(*st.gas / 1000 * eur)
			}
		}
	}
}

// coarseCounter reports whether the counter never changed within
// coarseAbove of its previous change: a 5-minute meter does so in every
// burn longer than one step, an hourly one (DSMR 4) never. Without enough
// changes to tell it is not coarse.
func coarseCounter(counter []reading) bool {
	changes := 0
	var last time.Time
	for i := 1; i < len(counter); i++ {
		if counter[i].v == counter[i-1].v {
			continue
		}
		if !last.IsZero() && counter[i].t.Sub(last) <= coarseAbove {
			return false
		}
		last = counter[i].t
		changes++
	}
	return changes >= minChanges
}

// reading is a counter value seen in a minute.
type reading struct {
	t time.Time
	v float64
}

func summarize(steps []step, full float64) Summary {
	var sum Summary
	var demandSum float64
	var demandN int
	runs, runSteps := 0, 0
	inRun := false
	// euros per part, whether a step of the part had no price (missing)
	// and whether any step with gas was priced
	var eur [3]float64
	var missing [3]bool
	anyPriced := false
	for _, st := range steps {
		if st.demand != nil {
			demandSum += *st.demand
			demandN++
		}
		burning := false
		if st.gas != nil {
			part := partOf(st)
			switch part {
			case partUnknown:
				sum.UnknownL += *st.gas
			case partHeating:
				sum.HeatingL += *st.gas
				burning = *st.gas >= minBurnL
			default:
				sum.WaterL += *st.gas
			}
			if st.eur != nil {
				eur[part] += *st.eur
				anyPriced = anyPriced || *st.gas > 0
			} else {
				missing[part] = true
			}
			if st.demand != nil {
				sum.Minutes += int(Step.Minutes())
			}
		}
		if burning {
			if !inRun {
				runs++
			}
			runSteps++
		}
		inRun = burning
	}
	if demandN > 0 {
		sum.DemandPct = ptr(round1(demandSum / float64(demandN)))
	}
	sum.Burns = runs
	if full > 0 {
		perMin := full / Step.Minutes()
		sum.FullLPerH = ptr(round1(perMin * 60))
		if sum.Minutes > 0 {
			sum.BurnPct = ptr(round1(sum.HeatingL / (perMin * float64(sum.Minutes)) * 100))
		}
		if runs > 0 {
			sum.BurnMin = ptr(round1(sum.HeatingL / perMin / float64(runs)))
		}
	}
	if runs > 0 {
		sum.BurnSpanMin = ptr(round1(float64(runSteps) * Step.Minutes() / float64(runs)))
	}
	sum.HeatingL, sum.WaterL, sum.UnknownL = round1(sum.HeatingL), round1(sum.WaterL), round1(sum.UnknownL)
	for part, dst := range []**float64{&sum.HeatingEUR, &sum.WaterEUR, &sum.UnknownEUR} {
		// a part without gas costs 0 only when the period had prices
		if !missing[part] && anyPriced {
			*dst = ptr(round2(eur[part]))
		}
	}
	return sum
}

// the parts the gas of a step is split into
const (
	partHeating = iota
	partWater
	partUnknown
)

func partOf(st step) int {
	switch {
	case st.demand == nil:
		return partUnknown
	case *st.demand > 0:
		return partHeating
	default:
		return partWater
	}
}

// points turns the steps into chart points, per Step or summed per hour.
func points(steps []step, hourly bool) []Point {
	out := []Point{}
	// priced: false once a step with gas of the point has no price
	add := func(p *Point, st step, priced *bool) {
		if st.gas == nil {
			return
		}
		if p.HeatingL == nil {
			p.HeatingL, p.WaterL, p.UnknownL, p.EUR = ptr(0), ptr(0), ptr(0), ptr(0)
		}
		*[]*float64{p.HeatingL, p.WaterL, p.UnknownL}[partOf(st)] += *st.gas
		if st.eur == nil {
			*priced = false
		} else {
			*p.EUR += *st.eur
		}
	}
	// done sets the point's euros once all its steps are added
	done := func(p *Point, priced bool) {
		if !priced {
			p.EUR = nil
		} else if p.EUR != nil {
			*p.EUR = round4(*p.EUR)
		}
	}
	if !hourly {
		for _, st := range steps {
			p := Point{T: st.t, DemandPct: st.demand}
			priced := true
			add(&p, st, &priced)
			done(&p, priced)
			out = append(out, p)
		}
		return out
	}
	var cur *Point
	var dSum float64
	var dN int
	priced := true
	flush := func() {
		if cur == nil {
			return
		}
		done(cur, priced)
		if dN > 0 {
			cur.DemandPct = ptr(round1(dSum / float64(dN)))
		}
		for _, v := range []*float64{cur.HeatingL, cur.WaterL, cur.UnknownL} {
			if v != nil {
				*v = round1(*v)
			}
		}
		out = append(out, *cur)
	}
	for _, st := range steps {
		h := st.t.Truncate(time.Hour)
		if cur == nil || !cur.T.Equal(h) {
			flush()
			cur, dSum, dN, priced = &Point{T: h}, 0, 0, true
		}
		add(cur, st, &priced)
		if st.demand != nil {
			dSum += *st.demand
			dN++
		}
	}
	flush()
	return out
}

func ptr(v float64) *float64 { return &v }

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
