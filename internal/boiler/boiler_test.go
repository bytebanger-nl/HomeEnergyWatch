package boiler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

type fakeStore struct {
	minutes []store.Minute
	demand  map[string][]store.PluginPoint // by device
}

func (f *fakeStore) Minutes(_ context.Context, _ string, from, to time.Time) ([]store.Minute, error) {
	var out []store.Minute
	for _, m := range f.minutes {
		if !m.Minute.Before(from) && m.Minute.Before(to) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeStore) PluginSeries(_ context.Context, id, _ string, from, to time.Time, _ time.Duration) ([]store.PluginPoint, error) {
	var out []store.PluginPoint
	for _, p := range f.demand[id] {
		if !p.T.Before(from) && p.T.Before(to) {
			out = append(out, p)
		}
	}
	return out, nil
}

var day = time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

// meter builds minute samples of a gas counter that steps every 5 minutes
// (at minute 2 of each step, as an SMR 5 meter does) by the litres given
// per step, starting at day.
func meter(litres []float64) []store.Minute {
	c := 1000.0
	start := c
	out := []store.Minute{{Minute: day.Add(-time.Minute), GasM3: &start}}
	for s, l := range litres {
		for m := 0; m < 5; m++ {
			if m == 2 {
				c += l / 1000
			}
			v := c
			out = append(out, store.Minute{Minute: day.Add(time.Duration(s*5+m) * time.Minute), GasM3: &v})
		}
	}
	return out
}

func demandAt(pairs ...float64) []store.PluginPoint {
	var out []store.PluginPoint
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, store.PluginPoint{T: day.Add(time.Duration(pairs[i]) * time.Minute), Avg: pairs[i+1]})
	}
	return out
}

func TestView(t *testing.T) {
	// 12 steps (an hour): hot water in step 1 (no demand yet), demand from
	// minute 15: a full burn of 3 steps (the first an outlier, a late meter
	// step), a pause, a short burn
	litres := []float64{0, 30, 0, 0, 150, 100, 100, 0, 40, 0, 0, 0}
	fs := &fakeStore{minutes: meter(litres), demand: map[string][]store.PluginPoint{
		"z1": demandAt(0, 0, 15, 50, 30, 12, 45, 10),
		"z2": demandAt(0, 0, 15, 0, 30, 0, 45, 0),
	}}
	svc := &Service{Store: fs,
		Zones: func() []Zone {
			return []Zone{{ID: "z1", Name: "Woonkamer", Metric: "heating"}, {ID: "z2", Name: "Washok", Metric: "heating"}}
		},
		Now: func() time.Time { return day.Add(time.Hour) }}
	res, err := svc.View(context.Background(), "p1", day, day.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if res.StepS != 300 || len(res.Points) != 12 || len(res.Zones) != 2 {
		t.Fatalf("step %d, %d points, zones %v", res.StepS, len(res.Points), res.Zones)
	}
	if p := res.Points[1]; p.WaterL == nil || *p.WaterL != 30 || *p.HeatingL != 0 {
		t.Errorf("step 1 should be hot water: %+v", p)
	}
	if p := res.Points[5]; p.HeatingL == nil || *p.HeatingL != 100 || p.DemandPct == nil || *p.DemandPct != 50 {
		t.Errorf("step 4 should be heating at 50%%: %+v", p)
	}
	s := res.Summary
	if s.HeatingL != 390 || s.WaterL != 30 || s.UnknownL != 0 {
		t.Errorf("litres: %+v", s)
	}
	if s.Burns != 2 {
		t.Errorf("burns = %d, want 2", s.Burns)
	}
	// full rate: the third largest heating step, 100 L per 5 min = 1200
	// L/h (not the 150 L outlier); 390 L = 19.5 min at full rate
	if s.FullLPerH == nil || *s.FullLPerH != 1200 {
		t.Errorf("full = %v", s.FullLPerH)
	}
	if s.BurnMin == nil || *s.BurnMin != 9.8 || s.BurnSpanMin == nil || *s.BurnSpanMin != 10 {
		t.Errorf("burn %v span %v", *s.BurnMin, *s.BurnSpanMin)
	}
	// 19.5 min burning of 60 min known
	if s.BurnPct == nil || *s.BurnPct != 32.5 || s.Minutes != 60 {
		t.Errorf("burn pct %v over %d min", s.BurnPct, s.Minutes)
	}
}

func TestViewGapsAndHourly(t *testing.T) {
	litres := make([]float64, 36) // three hours
	for i := range litres {
		litres[i] = 10
	}
	mins := meter(litres)
	// the gateway was away for 20 minutes in the second hour
	var kept []store.Minute
	for _, m := range mins {
		if off := m.Minute.Sub(day); off < 70*time.Minute || off >= 90*time.Minute {
			kept = append(kept, m)
		}
	}
	svc := &Service{Store: &fakeStore{minutes: kept}, Now: func() time.Time { return day.Add(3 * time.Hour) }}
	res, err := svc.View(context.Background(), "p1", day, day.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var unknown int
	for _, p := range res.Points {
		if p.HeatingL == nil {
			unknown++
			continue
		}
		if *p.UnknownL != 10 || p.DemandPct != nil {
			t.Errorf("without zones gas is unknown: %+v", p)
		}
	}
	if unknown == 0 {
		t.Error("the gap should leave steps unknown")
	}
	if res.Summary.FullLPerH != nil || res.Summary.BurnPct != nil || res.Summary.Burns != 0 {
		t.Errorf("no demand, no burns: %+v", res.Summary)
	}

	// longer than two days: per hour, from a whole hour (a tile asks for
	// the last 7 days from a time like 14:37)
	res, err = svc.View(context.Background(), "p1", day.Add(37*time.Minute), day.Add(72*time.Hour+37*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !res.From.Equal(day) || res.StepS != 3600 || len(res.Points) != 3 {
		t.Fatalf("hourly: step %d, %d points", res.StepS, len(res.Points))
	}
	if p := res.Points[0]; p.UnknownL == nil || *p.UnknownL != 120 {
		t.Errorf("first hour: %+v", p)
	}
}

// A meter that reports gas once an hour (DSMR 4) cannot show burns: the
// view says so and leaves the split and the burn figures out.
func TestViewCoarseMeter(t *testing.T) {
	litres := make([]float64, 12*8) // eight hours, a step each hour
	for i := 11; i < len(litres); i += 12 {
		litres[i] = 600
	}
	fs := &fakeStore{minutes: meter(litres), demand: map[string][]store.PluginPoint{"z1": {}}}
	for m := 0; m < 8*60; m += 15 {
		fs.demand["z1"] = append(fs.demand["z1"], store.PluginPoint{T: day.Add(time.Duration(m) * time.Minute), Avg: 30})
	}
	svc := &Service{Store: fs, Zones: func() []Zone { return []Zone{{ID: "z1", Name: "Woonkamer", Metric: "heating"}} },
		Now: func() time.Time { return day.Add(8 * time.Hour) }}
	res, err := svc.View(context.Background(), "p1", day, day.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	s := res.Summary
	if !res.Coarse || s.FullLPerH != nil || s.BurnPct != nil || s.Burns != 0 || s.HeatingL != 0 || s.UnknownL != 4800 {
		t.Fatalf("coarse %v summary %+v", res.Coarse, s)
	}
}

// prices is a fake price port: eur per m³ where ok says so; reads counts
// how often the prices were read.
func prices(eur float64, ok func(time.Time) bool, reads *int) GasPrices {
	return func(_ context.Context, from, to time.Time) (func(time.Time) (float64, bool), error) {
		*reads++
		return func(t time.Time) (float64, bool) {
			if t.Before(from) || !t.Before(to) || !ok(t) {
				return 0, false
			}
			return eur, true
		}, nil
	}
}

func always(time.Time) bool { return true }

// The gas is priced per step from one read of the prices.
func TestViewPrices(t *testing.T) {
	litres := []float64{0, 30, 0, 0, 150, 100, 100, 0, 40, 0, 0, 0}
	fs := &fakeStore{minutes: meter(litres), demand: map[string][]store.PluginPoint{"z1": demandAt(0, 0, 15, 50, 30, 12, 45, 10)}}
	reads := 0
	svc := &Service{Store: fs,
		Zones: func() []Zone { return []Zone{{ID: "z1", Name: "Woonkamer", Metric: "heating"}} },
		Price: prices(1.5, always, &reads),
		Now:   func() time.Time { return day.Add(time.Hour) }}
	res, err := svc.View(context.Background(), "p1", day, day.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	s := res.Summary
	// 390 L heating and 30 L hot water at € 1,50 per m³
	if s.HeatingEUR == nil || *s.HeatingEUR != 0.59 || s.WaterEUR == nil || *s.WaterEUR != 0.05 || s.UnknownEUR == nil || *s.UnknownEUR != 0 {
		t.Errorf("euros: heating %v water %v unknown %v", s.HeatingEUR, s.WaterEUR, s.UnknownEUR)
	}
	if reads != 1 {
		t.Errorf("prices read %d times, want once", reads)
	}
	if p := res.Points[4]; p.EUR == nil || *p.EUR != 0.225 {
		t.Errorf("step 4: %v", p.EUR)
	}
	if p := res.Points[0]; p.EUR == nil || *p.EUR != 0 {
		t.Errorf("step 0 without gas costs nothing: %v", p.EUR)
	}

	// without a contract no part has euros, also not one without gas
	svc.Price = prices(0, func(time.Time) bool { return false }, &reads)
	if res, _ = svc.View(context.Background(), "p1", day, day.Add(24*time.Hour)); res.Summary.HeatingEUR != nil || res.Summary.UnknownEUR != nil {
		t.Errorf("without contract: %+v", res.Summary)
	}

	// a contract from 00:15: the hot water and the steps without gas before
	// it cost nothing, so every part has euros
	svc.Price = prices(1.5, func(t time.Time) bool { return !t.Before(day.Add(15 * time.Minute)) }, &reads)
	res, _ = svc.View(context.Background(), "p1", day.Add(10*time.Minute), day.Add(24*time.Hour))
	if s := res.Summary; s.HeatingEUR == nil || *s.HeatingEUR != 0.59 || s.WaterEUR == nil || *s.WaterEUR != 0 {
		t.Errorf("contract from 00:15: heating %v water %v", s.HeatingEUR, s.WaterEUR)
	}

	// without a price port there are no euros
	svc.Price = nil
	if res, _ = svc.View(context.Background(), "p1", day, day.Add(24*time.Hour)); res.Summary.HeatingEUR != nil || res.Points[4].EUR != nil {
		t.Errorf("without prices: %+v", res.Summary)
	}
}

// Reading the prices fails: the view still shows the litres, without euros.
func TestViewPricesFail(t *testing.T) {
	litres := []float64{0, 30, 0, 0, 150, 100, 100, 0, 40, 0, 0, 0}
	svc := &Service{Store: &fakeStore{minutes: meter(litres)},
		Price: func(context.Context, time.Time, time.Time) (func(time.Time) (float64, bool), error) {
			return nil, errors.New("database locked")
		},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return day.Add(time.Hour) }}
	res, err := svc.View(context.Background(), "p1", day, day.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if s := res.Summary; s.UnknownL != 420 || s.UnknownEUR != nil || s.WaterEUR != nil || res.Points[0].EUR != nil {
		t.Errorf("summary %+v, point 0 %v", s, res.Points[0].EUR)
	}
}

// A day without contract leaves the euros of the period out, and per hour
// only the hours with a price have euros.
func TestViewPricesMissing(t *testing.T) {
	litres := make([]float64, 36) // three hours, no zones: unknown gas
	for i := range litres {
		litres[i] = 10
	}
	reads := 0
	svc := &Service{Store: &fakeStore{minutes: meter(litres)},
		Price: prices(2, func(at time.Time) bool { return at.Before(day.Add(time.Hour)) }, &reads), // a contract for the first hour only
		Now:   func() time.Time { return day.Add(3 * time.Hour) }}
	res, err := svc.View(context.Background(), "p1", day.Add(-time.Hour), day.Add(72*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if s := res.Summary; s.UnknownEUR != nil || s.HeatingEUR == nil || *s.HeatingEUR != 0 {
		t.Errorf("summary: unknown %v heating %v", s.UnknownEUR, s.HeatingEUR)
	}
	if len(res.Points) != 4 {
		t.Fatalf("%d points", len(res.Points))
	}
	if p := res.Points[0]; p.EUR != nil {
		t.Errorf("hour without gas data: %v", p.EUR)
	}
	if p := res.Points[1]; p.EUR == nil || *p.EUR != 0.24 {
		t.Errorf("first hour: 120 L at € 2: %v", p.EUR)
	}
	if p := res.Points[2]; p.EUR != nil {
		t.Errorf("hour without contract: %v", p.EUR)
	}
}
