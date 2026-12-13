package ista

import (
	"context"
	"fmt"
	"time"
)

// CostBucket is the heating costs over some days: the units of those days
// at the price per unit of their period, plus the fixed part (floor area ×
// price per dm²) spread evenly over the days of the period the address was
// lived in.
type CostBucket struct {
	Start string   `json:"start"`
	End   string   `json:"end"` // inclusive
	Units *float64 `json:"units"`
	// PricedUnits is the part of Units on days with a price: the units
	// Variable values. Units minus PricedUnits is measured but not yet
	// valued.
	PricedUnits *float64 `json:"priced_units,omitempty"`
	Variable    *float64 `json:"variable"`
	Fixed       *float64 `json:"fixed"`
	Total       *float64 `json:"total"`
	// Rooms is the variable part per room, in the order of Usage.Rooms
	// (the fixed part belongs to the dwelling, not to a radiator).
	Rooms []*float64 `json:"rooms,omitempty"`
	// Rest is the variable part no radiator accounts for: the address's
	// units of a day minus those of its radiators with a reading, at that
	// day's price, so Rooms plus Rest make up Variable. Only for the
	// address.
	Rest *float64 `json:"rest,omitempty"`
	Days int      `json:"days"`
	// Missing counts the days without a reading; Unpriced the days whose
	// period has no prices (no contract and no earlier settlement). The
	// units of an unpriced day still count in Units (for the address as for
	// a room, so a room never has more units than its address); its costs
	// stay unknown.
	Missing   int  `json:"missing"`
	Unpriced  int  `json:"unpriced"`
	Estimated bool `json:"estimated,omitempty"`
}

// CostRange is the heating costs of an address, or of some of its
// radiators, per bucket.
type CostRange struct {
	Cuid string `json:"cuid"`
	Unit string `json:"unit"`
	// Scope is empty for the whole address. For a room it holds the
	// radiators the costs cover: then Units, Variable and Total are theirs,
	// Fixed stays empty (the fixed part belongs to the dwelling and is not
	// divided over rooms), Rooms is left out and Missing counts the days
	// without a reading of every one of them.
	Scope   []Room       `json:"scope,omitempty"`
	Bucket  string       `json:"bucket"`
	Buckets []CostBucket `json:"buckets"`
	Total   CostBucket   `json:"total"`
	// Prices is the price per unit of each settlement period in the range
	// that has prices, oldest first.
	Prices []UnitPrice `json:"prices"`
}

// UnitPrice is the price per unit a period's days are priced at, and where
// it comes from (as Costs.PriceSource).
type UnitPrice struct {
	Y      int     `json:"y"`
	From   string  `json:"from"`
	End    string  `json:"end"`
	Unit   float64 `json:"unit"`
	Source string  `json:"source"`
}

type dayPrice struct {
	unit, fixedPerDay float64
	ok                bool
}

// RoomIndexes returns the positions in a.Rooms of the radiators with the
// given ids, each once, in the order of a.Rooms; an id the address does
// not have is an error, so a room is never silently taken as the address.
func RoomIndexes(a Address, ids []int64) ([]int, error) {
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var idx []int
	for i, r := range a.Rooms {
		if want[r.ID] {
			idx = append(idx, i)
			delete(want, r.ID)
		}
	}
	if len(want) > 0 {
		return nil, ErrInvalid{"kamer niet gevonden bij dit adres"}
	}
	return idx, nil
}

// SumRooms is the sum of units at the positions idx (from RoomIndexes):
// what a room with those radiators counts, each once. It is unknown (nil)
// when any of them has no value.
func SumRooms(units []*float64, idx []int) *float64 {
	sum := 0.0
	for _, i := range idx {
		if i >= len(units) || units[i] == nil {
			return nil
		}
		sum += *units[i]
	}
	return &sum
}

// CostRange returns the costs from from to to (inclusive days), grouped
// by bucket, with the prices Costs uses for each period (the settlement,
// the contract or the last settlement). Only the days ista measured count:
// the days after the last measured one (ista's estimates, and today, which
// is still running) are left out, as are the days after the last reading.
func (s *Service) CostRange(ctx context.Context, cuid string, from, to time.Time, bucket string) (CostRange, error) {
	return s.costRange(ctx, cuid, nil, from, to, bucket)
}

// RoomCostRange is CostRange for a room: the radiators with the given ids
// (a room may have several; each counts once). Only their units count, at
// the same price per unit as the address; the fixed part is left out.
func (s *Service) RoomCostRange(ctx context.Context, cuid string, rooms []int64, from, to time.Time, bucket string) (CostRange, error) {
	if len(rooms) == 0 {
		return CostRange{}, ErrInvalid{"geen kamer gekozen"}
	}
	return s.costRange(ctx, cuid, rooms, from, to, bucket)
}

func (s *Service) costRange(ctx context.Context, cuid string, rooms []int64, from, to time.Time, bucket string) (CostRange, error) {
	a, err := s.pickAddress(ctx, cuid)
	if err != nil {
		return CostRange{}, err
	}
	scoped := len(rooms) > 0
	var idx []int
	if scoped {
		if idx, err = RoomIndexes(a, rooms); err != nil {
			return CostRange{}, err
		}
	}
	if m, err := time.Parse(DayLayout, a.LastMeasured); err != nil {
		to = from.AddDate(0, 0, -1) // nothing measured yet
	} else if m.Before(to) {
		to = m
	}
	u, err := s.Usage(ctx, a.Cuid, from, to, BucketDay)
	if err != nil {
		return CostRange{}, err
	}
	switch bucket {
	case BucketDay, BucketWeek, BucketMonth, BucketPeriod:
	default:
		return CostRange{}, fmt.Errorf("ista: onbekende indeling %q", bucket)
	}
	prices := map[int]dayPrice{}
	var used []UnitPrice
	priceOf := func(day time.Time) (dayPrice, error) {
		p, ok := periodOfDay(a, day)
		if !ok {
			return dayPrice{}, nil
		}
		if dp, ok := prices[p.Y]; ok {
			return dp, nil
		}
		c, err := s.Costs(ctx, a.Cuid, p.Y)
		if err != nil {
			return dayPrice{}, err
		}
		var dp dayPrice
		if c.UnitPrice != nil && c.FixedPeriod != nil {
			pf, _ := time.Parse(DayLayout, p.From)
			pe, _ := time.Parse(DayLayout, p.End)
			lived := pe.Sub(pf).Hours()/24 + 1
			dp = dayPrice{unit: *c.UnitPrice, fixedPerDay: *c.FixedPeriod / lived, ok: true}
			used = append(used, UnitPrice{Y: p.Y, From: p.From, End: p.End, Unit: *c.UnitPrice, Source: c.PriceSource})
		}
		prices[p.Y] = dp
		return dp, nil
	}

	out := CostRange{Cuid: u.Cuid, Unit: u.Unit, Bucket: bucket, Buckets: []CostBucket{}, Prices: []UnitPrice{}}
	for _, i := range idx {
		out.Scope = append(out.Scope, a.Rooms[i])
	}
	if len(u.Buckets) == 0 {
		out.Total = CostBucket{Start: u.Total.Start, End: u.Total.End}
		return out, nil
	}
	// the variable part per room only for the address: a room's costs are
	// its own Variable
	nRooms := len(u.Rooms)
	if scoped {
		nRooms = 0
	}
	newBucket := func(start, end string) CostBucket {
		b := CostBucket{Start: start, End: end}
		if !scoped {
			b.Rooms = make([]*float64, nRooms)
		}
		return b
	}
	// units is what a day counts: the address's total, or the sum of the
	// room's radiators, unknown when any of them has no reading
	units := func(d Bucket) *float64 {
		if !scoped || d.Total == nil {
			return d.Total
		}
		return SumRooms(d.Units, idx)
	}
	out.Total = newBucket(u.Buckets[0].Start, u.Buckets[len(u.Buckets)-1].End)
	var b *CostBucket
	key := ""
	for _, d := range u.Buckets {
		day, _ := time.Parse(DayLayout, d.Start)
		bs := bucketStart(bucket, day, a.Periods)
		if b == nil || key != bs.Format(DayLayout) {
			if b != nil {
				out.Buckets = append(out.Buckets, *b)
			}
			key = bs.Format(DayLayout)
			start, end := bs, bucketEnd(bucket, bs, a.Periods)
			if first, _ := time.Parse(DayLayout, out.Total.Start); start.Before(first) {
				start = first
			}
			if last, _ := time.Parse(DayLayout, out.Total.End); end.After(last) {
				end = last
			}
			nb := newBucket(start.Format(DayLayout), end.Format(DayLayout))
			b = &nb
		}
		dp, err := priceOf(day)
		if err != nil {
			return out, err
		}
		n := units(d)
		for _, x := range []*CostBucket{b, &out.Total} {
			x.Days++
			if d.Estimated {
				x.Estimated = true
			}
			if !dp.ok {
				// no price: the costs are unknown, a room's measured units are not
				x.Unpriced++
				if n == nil {
					x.Missing++
				} else {
					x.Units = addp(x.Units, *n)
				}
				continue
			}
			if !scoped {
				x.Fixed = addp(x.Fixed, dp.fixedPerDay)
			}
			if n == nil {
				x.Missing++
				continue
			}
			x.Units = addp(x.Units, *n)
			x.PricedUnits = addp(x.PricedUnits, *n)
			x.Variable = addp(x.Variable, *n*dp.unit)
			if scoped {
				continue
			}
			rest := *n
			for j, v := range d.Units {
				if v != nil && j < len(x.Rooms) {
					x.Rooms[j] = addp(x.Rooms[j], *v*dp.unit)
					rest -= *v
				}
			}
			x.Rest = addp(x.Rest, rest*dp.unit)
		}
	}
	out.Buckets = append(out.Buckets, *b)
	out.Prices = append(out.Prices, used...)
	for i := range out.Buckets {
		out.Buckets[i].round()
	}
	out.Total.round()
	return out, nil
}

func (b *CostBucket) round() {
	for _, p := range append([]*float64{b.Variable, b.Fixed, b.Rest}, b.Rooms...) {
		if p != nil {
			*p = round2(*p)
		}
	}
	if b.Variable != nil || b.Fixed != nil {
		t := 0.0
		if b.Variable != nil {
			t += *b.Variable
		}
		if b.Fixed != nil {
			t += *b.Fixed
		}
		b.Total = ptr(round2(t))
	}
}

// periodOfDay returns the period whose window (from the move-in) holds day.
func periodOfDay(a Address, day time.Time) (Period, bool) {
	ds := day.Format(DayLayout)
	for _, p := range a.Periods {
		if ds >= p.From && ds <= p.End {
			return p, true
		}
	}
	return Period{}, false
}
