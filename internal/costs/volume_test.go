package costs

import (
	"context"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

func TestLiveOfReadsTodayKeys(t *testing.T) {
	v := LiveOf(map[string]float64{
		history.TodayImportKWh: 3, history.TodayExportKWh: 1, history.TodayGasM3: 0.5, history.TodayWaterM3: 0.02,
	})
	if *v.ImportKWh != 3 || *v.ExportKWh != 1 || *v.GasM3 != 0.5 || *v.WaterM3 != 0.02 {
		t.Fatalf("%+v", v)
	}
	// a counter without a known midnight value is unknown, not zero
	partial := LiveOf(map[string]float64{history.TodayGasM3: 0.5})
	if partial.ImportKWh != nil || partial.WaterM3 != nil || *partial.GasM3 != 0.5 {
		t.Fatalf("%+v", partial)
	}
}

func TestNewTodayDifferenceIsSigned(t *testing.T) {
	day := &Bucket{ImportKWh: 2, GasM3: 0.4, Through: time.Unix(100, 0)}
	now := time.Unix(200, 0)

	// live ahead of the processed quarter hours: positive, not yet in the costs
	got := NewToday(day, LiveVolume{ImportKWh: f(2.5), GasM3: f(0.7)}, now, 0, false)
	// export is not in the live count: its difference is unknown, not zero
	if !near(*got.Difference.ImportKWh, 0.5) || !near(*got.Difference.GasM3, 0.3) || got.Difference.ExportKWh != nil {
		t.Fatalf("difference %+v", got.Difference)
	}
	if !got.Through.Equal(day.Through) || !got.AsOf.Equal(now) || got.Processed.GasM3 != 0.4 {
		t.Fatalf("today %+v", got)
	}

	// processed ahead of the live count: negative, shown, not clamped
	got = NewToday(day, LiveVolume{ImportKWh: f(1.5), GasM3: f(0.1)}, now, 0, false)
	if !near(*got.Difference.ImportKWh, -0.5) || !near(*got.Difference.GasM3, -0.3) {
		t.Fatalf("processed ahead must stay visible: %+v", got.Difference)
	}
	if !near(got.Processed.ImportKWh+*got.Difference.ImportKWh, 1.5) {
		t.Fatal("processed plus difference must give the live count")
	}

	// an unknown live count has no difference: null, not zero
	got = NewToday(day, LiveVolume{}, now, 0, false)
	if got.Difference.ImportKWh != nil || got.Difference.GasM3 != nil || got.Live.GasM3 != nil {
		t.Fatalf("unknown live: %+v", got)
	}
}

// Regression for the dashboard difference on gas: the live counter is ahead of
// the processed quarter hours while the last quarter hours are not settled
// yet. The costs count the processed gas, the difference is explicit, and the
// two add up to the live reading.
func TestTodayAddsUpWhileQuartersLag(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.Add(10*time.Hour+40*time.Minute))
	fx.historySince(t, day.AddDate(0, 0, -1))
	q := day.Add(10 * time.Hour)
	fromMidnight(t, fx, day, q)
	fx.quarters(t,
		store.Quarter{Start: q, GasM3: f(0.2), ImportKWh: f(1)},
		store.Quarter{Start: q.Add(15 * time.Minute), GasM3: f(0.2), ImportKWh: f(1)},
	)
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.Add(12*time.Hour), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	live := LiveVolume{ImportKWh: f(2.4), GasM3: f(0.7)} // the meter has moved on since 10:30
	today := NewToday(&res.Buckets[0], live, fx.c.now(), 0, false)
	if !near(today.Processed.GasM3, 0.4) || !near(*today.Difference.GasM3, 0.3) {
		t.Fatalf("gas processed %v difference %v", today.Processed.GasM3, *today.Difference.GasM3)
	}
	if !near(today.Processed.GasM3+*today.Difference.GasM3, *live.GasM3) {
		t.Fatalf("processed and difference do not add up to the live reading")
	}
	if want := q.Add(30 * time.Minute); !today.Through.Equal(want) {
		t.Fatalf("through %v, want %v", today.Through, want)
	}
}

// A missing gas price changes the costs, not the volume: the gas is counted
// and its price stays missing, so the volume has no difference.
func TestMissingPriceDoesNotChangeVolume(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.Add(11*time.Hour))
	fx.contract(t, Contract{Name: "Dyn", Start: "2026-09-07", Type: TypeDynamic,
		Electricity: Electricity{MarkupCt: 2, TaxCt: 11}, Gas: Gas{MarkupCt: 5, TaxCt: 70}})
	fx.historySince(t, day.AddDate(0, 0, -1))
	q := day.Add(10 * time.Hour)
	fx.quarters(t, store.Quarter{Start: q, GasM3: f(0.3), ImportKWh: f(1)})
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.Add(12*time.Hour), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	today := NewToday(&res.Buckets[0], LiveVolume{GasM3: f(0.3)}, fx.c.now(), 0, false)
	if res.Buckets[0].Missing.GasPrices == 0 {
		t.Fatal("the gas price should be missing")
	}
	if !near(today.Processed.GasM3, 0.3) || !near(*today.Difference.GasM3, 0) {
		t.Fatalf("processed %v difference %v", today.Processed.GasM3, *today.Difference.GasM3)
	}
}
