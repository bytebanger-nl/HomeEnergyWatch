package costs

import (
	"context"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
)

// The forecast fills only missing future quarter hours of the dashboard
// tariffs: a known market price is never overwritten, a past quarter is never
// filled, hours beyond the release stay unknown, gas is never inferred, the
// band follows a complete forecast hour, an expired release adds nothing,
// and the stored prices (the billing and automation inputs) stay unchanged.
func TestForecastOnlyFillsMissingFuturePrices(t *testing.T) {
	ctx := context.Background()
	d := time.Date(2026, 1, 5, 0, 0, 0, 0, ams)
	fx := newFixture(t, d)
	dynamic2026(t, fx)
	fx.prices(t, prices.Market, d, SlotStep, 100)
	end := d.Add(3 * time.Hour)
	r := &prices.Release{Generated: d.Add(-time.Hour), Hours: []prices.ForecastHour{{Start: d, Value: -.1}, {Start: d.Add(time.Hour), Value: .1, Band: &[2]float64{0, .2}}}}
	_, units, err := fx.c.UnitRange(ctx, d, end, r, nil, d)
	if err != nil {
		t.Fatal(err)
	}
	if len(units) != 12 {
		t.Fatalf("%d quarters", len(units))
	}
	for i, u := range units {
		switch {
		case u.HasGas:
			t.Fatalf("%d: gas inferred %+v", i, u)
		case i == 0 && (!u.HasElectricity || u.Forecast || !near(u.ElectricityEUR, .241)):
			t.Fatalf("known price overwritten: %+v", u)
		case i >= 1 && i < 4 && (!u.HasElectricity || !u.Forecast || !near(u.ElectricityEUR, -.001) || u.Band != nil):
			t.Fatalf("%d: missing quarter not filled: %+v", i, u)
		case i >= 4 && i < 8 && (!u.HasElectricity || !u.Forecast || u.Band == nil || !near(u.Band[0], .12) || !near(u.Band[1], .362)):
			t.Fatalf("%d: forecast hour with band: %+v", i, u)
		case i >= 8 && u.HasElectricity:
			t.Fatalf("%d: beyond the release: %+v", i, u)
		}
	}
	// half an hour later the past quarters are not filled, only the future ones
	_, later, err := fx.c.UnitRange(ctx, d, end, r, nil, d.Add(30*time.Minute))
	if err != nil || later[1].HasElectricity || !later[2].Forecast || !later[0].HasElectricity || later[0].Forecast {
		t.Fatal("past filled", err, later[:3])
	}
	_, expired, err := fx.c.UnitRange(ctx, d, end, r, nil, r.Expires())
	if err != nil || expired[4].HasElectricity || expired[1].HasElectricity {
		t.Fatal("expired", err)
	}
	// the history itself is unchanged: without a release only the market price
	_, plain, err := fx.c.UnitRange(ctx, d, end, nil, nil, d)
	if err != nil || !plain[0].HasElectricity || plain[1].HasElectricity || plain[4].HasElectricity {
		t.Fatal("history changed", err)
	}
	u, err := fx.c.UnitPrices(ctx, d.Add(SlotStep))
	if err != nil || u.HasElectricity {
		t.Fatal("forecast escaped its snapshot")
	}
}

// Contract boundaries in the forecast: an hourly contract averages the known
// and forecast quarters of the hour; fixed contracts (single and dual rate)
// ignore the forecast; once the hour is fully known the market prices win.
func TestForecastContractBoundaries(t *testing.T) {
	ctx := context.Background()
	d := time.Date(2027, 1, 4, 0, 0, 0, 0, ams)
	fx := newFixture(t, d)
	for _, c := range []Contract{
		{Name: "Hour", Start: "2027-01-04", Type: TypeDynamic, Electricity: Electricity{Hourly: true, TaxCt: 10, MarkupCt: 2}},
		{Name: "Dual", Start: "2027-01-05", Type: TypeFixed, Electricity: Electricity{NormalCt: 30, LowCt: 20, TaxCt: 11}},
		{Name: "Fixed", Start: "2027-01-06", Type: TypeFixed, Electricity: Electricity{RateCt: 17, TaxCt: 12}},
	} {
		fx.contract(t, c)
	}
	fx.prices(t, prices.Market, d, SlotStep, 100, 200)
	end := d.AddDate(0, 0, 3)
	r := &prices.Release{Generated: d, Hours: []prices.ForecastHour{{Start: d, Value: .05}, {Start: d.Add(24 * time.Hour), Value: -.55}, {Start: d.Add(48 * time.Hour), Value: .99}}}
	_, before, err := fx.c.UnitRange(ctx, d, end, nil, nil, d)
	if err != nil || before[0].HasElectricity {
		t.Fatal("hour known without the forecast", err, before[0])
	}
	_, hourly, err := fx.c.UnitRange(ctx, d, end, r, nil, d)
	if err != nil || !hourly[0].Forecast || !hourly[0].HasElectricity || !near(hourly[0].ElectricityEUR, .241) {
		t.Fatal("hourly averaging", err, hourly[0])
	}
	fx.prices(t, prices.Market, d.Add(30*time.Minute), SlotStep, 300, 400)
	_, tariffs, err := fx.c.UnitRange(ctx, d, end, r, nil, d)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range map[int]float64{0: .4225, 96: .31, 128: .41, 192: .29} {
		if tariffs[i].Forecast || !tariffs[i].HasElectricity || !near(tariffs[i].ElectricityEUR, want) {
			t.Fatalf("%d: %+v", i, tariffs[i])
		}
	}
}

// The forecast reaches up to and including D+7 (prices.ForecastDays, Dutch
// calendar days after today) and never into D+8, also when D+7 is a day of
// 23 or 25 hours; within D+7 every forecast hour is filled.
func TestForecastLastDay(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		last  time.Time
		hours int
	}{{time.Date(2027, 1, 8, 0, 0, 0, 0, ams), 24}, {time.Date(2027, 3, 28, 0, 0, 0, 0, ams), 23}, {time.Date(2027, 10, 31, 0, 0, 0, 0, ams), 25}} {
		today := tc.last.AddDate(0, 0, -prices.ForecastDays)
		now := today.Add(10 * time.Hour)
		fx := newFixture(t, now)
		dynamic2026(t, fx)
		r := &prices.Release{Generated: now.Add(-time.Hour), Fetched: now}
		end := tc.last.AddDate(0, 0, 2)
		for at := now; at.Before(end); at = at.Add(time.Hour) {
			r.Hours = append(r.Hours, prices.ForecastHour{Start: at, Value: .1})
		}
		_, units, err := fx.c.UnitRange(ctx, now, end, r, nil, now)
		if err != nil {
			t.Fatal(err)
		}
		next := tc.last.AddDate(0, 0, 1)
		inLast := 0
		for i, u := range units {
			at := now.Add(time.Duration(i) * SlotStep)
			switch {
			case !at.Before(next) && (u.HasElectricity || u.Forecast):
				t.Fatalf("%v: beyond D+7 %+v", at, u)
			case at.Before(next) && (!u.HasElectricity || !u.Forecast):
				t.Fatalf("%v: not filled %+v", at, u)
			case !at.Before(tc.last) && at.Before(next):
				inLast++
			}
		}
		if inLast != tc.hours*4 {
			t.Fatalf("%v: D+7 has %d quarters, want %d", tc.last, inLast, tc.hours*4)
		}
	}
}
