package costs

import (
	"context"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
)

func TestForecastOnlyFillsMissingFuturePrices(t *testing.T) {
	ctx := context.Background()
	d := time.Date(2026, 1, 5, 0, 0, 0, 0, ams)
	fx := newFixture(t, d)
	dynamic2026(t, fx)
	fx.prices(t, prices.Market, d, SlotStep, 100)
	set, err := fx.c.PriceSet(ctx, "p1", d, d.Add(3*time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	r := &prices.Release{Generated: d.Add(-time.Hour), Hours: []prices.ForecastHour{{Start: d, Value: -.1}, {Start: d.Add(time.Hour), Value: .1, Band: &[2]float64{0, .2}}}}
	f := set.WithForecast(r, d)
	qs := f.Quarters()
	if qs[0].Forecast || !near(qs[0].ImportEUR, .241) || !qs[1].Forecast || !near(qs[1].ImportEUR, -.001) || qs[8].Known || qs[4].Band == nil || !near(qs[4].Band[0], .12) || !near(qs[4].Band[1], .362) {
		t.Fatalf("%+v", qs)
	}
	if set.Quarters()[1].Known || set.WithForecast(r, d.Add(30*time.Minute)).Quarters()[1].Known {
		t.Fatal("history changed")
	}
	if _, ok := f.Gas(d); ok {
		t.Fatal("gas inferred")
	}
	_, units, err := fx.c.UnitRange(ctx, d, set.To, r, d)
	if err != nil {
		t.Fatal(err)
	}
	for i, q := range qs {
		u := units[i]
		if u.HasElectricity != q.Known || u.Forecast != q.Forecast || u.HasElectricity && !near(u.ElectricityEUR, q.ImportEUR) || u.HasGas {
			t.Fatalf("%d: %+v %+v", i, u, q)
		}
	}
	if units[4].Band == nil || *units[4].Band != *qs[4].Band || units[1].Band != nil {
		t.Fatal("band")
	}
	_, expired, err := fx.c.UnitRange(ctx, d, set.To, r, r.Expires())
	if err != nil || expired[4].HasElectricity {
		t.Fatal("expired", err)
	}
	run, ok := f.Run(d, []float64{1, 1})
	if !ok || !run.Known || !near(run.EUR, .24) {
		t.Fatalf("%+v", run)
	}
	u, err := fx.c.UnitPrices(ctx, d.Add(SlotStep))
	if err != nil || u.HasElectricity {
		t.Fatal("forecast escaped advice")
	}
}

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
	set, err := fx.c.PriceSet(ctx, "p1", d, end, true)
	if err != nil {
		t.Fatal(err)
	}
	r := &prices.Release{Generated: d, Hours: []prices.ForecastHour{{Start: d, Value: .05}, {Start: d.Add(24 * time.Hour), Value: -.55}, {Start: d.Add(48 * time.Hour), Value: .99}}}
	qs := set.WithForecast(r, d).Quarters()
	if !qs[0].Forecast || !near(qs[0].ImportEUR, .241) || set.Quarters()[0].Known {
		t.Fatal("hourly averaging", qs[0])
	}
	fx.prices(t, prices.Market, d.Add(30*time.Minute), SlotStep, 300, 400)
	set, err = fx.c.PriceSet(ctx, "p1", d, end, true)
	if err != nil {
		t.Fatal(err)
	}
	qs = set.WithForecast(r, d).Quarters()
	_, tariffs, err := fx.c.UnitRange(ctx, d, end, r, d)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range map[int]float64{0: .4225, 96: .31, 128: .41, 192: .29} {
		if tariffs[i].Forecast || qs[i].Forecast || !qs[i].Known || !near(qs[i].ImportEUR, want) || !near(tariffs[i].ElectricityEUR, want) {
			t.Fatalf("%d: %+v %+v", i, qs[i], tariffs[i])
		}
	}
}
