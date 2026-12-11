package costs

import (
	"context"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// The inputs of a calculation are read once: a write after the load is not
// part of that calculation, and a new calculation sees it.
func TestLoadedInputsDoNotFollowLaterWrites(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.historySince(t, day.AddDate(0, 0, -1))
	q := day.Add(10 * time.Hour)
	fromMidnight(t, fx, day, q)
	ctx := context.Background()
	in, err := fx.c.load(ctx, "p1", day, day.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	imported := func(entries []*dayEntry) float64 {
		var sum float64
		for _, e := range entries {
			sum += e.bucket.ImportKWh
		}
		return sum
	}
	before := imported(fx.c.computeWith(in, in.timeline, day, day.AddDate(0, 0, 1), 0, 0, computeOpts{now: fx.c.now()}))

	fx.quarters(t, store.Quarter{Start: q, ImportKWh: f(2)})
	fx.c.Invalidate("p1", day)

	if after := imported(fx.c.computeWith(in, in.timeline, day, day.AddDate(0, 0, 1), 0, 0, computeOpts{now: fx.c.now()})); after != before {
		t.Fatalf("the loaded inputs changed: %v became %v", before, after)
	}
	res, err := fx.c.Calculate(ctx, "p1", day, day.AddDate(0, 0, 1), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	if !near(res.Total.ImportKWh, 2) {
		t.Fatalf("a new calculation must see the write, import %v", res.Total.ImportKWh)
	}
}

// A calculation with inputs read before a write must not take a day from
// the cache that a later calculation stored with the newer data.
func TestOlderInputsDoNotUseNewerCachedDays(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.historySince(t, day.AddDate(0, 0, -1))
	q := day.Add(10 * time.Hour)
	fromMidnight(t, fx, day, q)
	ctx := context.Background()
	next := day.AddDate(0, 0, 1)
	if _, err := fx.c.Calculate(ctx, "p1", day, next, BucketDay); err != nil { // fills the cache
		t.Fatal(err)
	}
	in, err := fx.c.load(ctx, "p1", day, next)
	if err != nil {
		t.Fatal(err)
	}
	fx.quarters(t, store.Quarter{Start: q.Add(15 * time.Minute), ImportKWh: f(2)})
	fx.c.Invalidate("p1", day)
	if _, err := fx.c.Calculate(ctx, "p1", day, next, BucketDay); err != nil { // stores the newer day
		t.Fatal(err)
	}
	old, err := fx.c.calculate(in, day, next, BucketDay, fx.c.now())
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := fx.c.Calculate(ctx, "p1", day, next, BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	if !near(old.Total.ImportKWh, 0) || !near(fresh.Total.ImportKWh, 2) {
		t.Fatalf("older inputs gave %v, a new calculation %v; want 0 and 2 (the write is not in the old inputs)", old.Total.ImportKWh, fresh.Total.ImportKWh)
	}
}

// An invalidation during a calculation keeps its days out of the cache: they
// were calculated from inputs that a write has made stale.
func TestInvalidationDuringCalculationDoesNotRepublish(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.historySince(t, day.AddDate(0, 0, -1))
	fromMidnight(t, fx, day, day.Add(10*time.Hour))
	next := day.AddDate(0, 0, 1)
	in, err := fx.c.load(context.Background(), "p1", day, next)
	if err != nil {
		t.Fatal(err)
	}
	_, d, useCache := fx.c.cachedDays(in, day, next)
	fresh := fx.c.compute(in, d, next, 0, 0, fx.c.now())
	fx.c.Invalidate("p1", day) // a write while the day was being calculated
	fx.c.storeDays(in, useCache, fresh, fx.c.now())
	if n := fx.c.cached(); n != 0 {
		t.Fatalf("%d day(s) republished after an invalidation during the calculation, want 0", n)
	}
}
