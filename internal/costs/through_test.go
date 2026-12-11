package costs

import (
	"context"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// fromMidnight stores a zero quarter hour for every quarter hour of the day
// before until, so a run in the test starts at midnight as on a real day.
func fromMidnight(t *testing.T, fx *fixture, day, until time.Time) {
	var qs []store.Quarter
	for q := day; q.Before(until); q = q.Add(15 * time.Minute) {
		qs = append(qs, store.Quarter{Start: q, ImportKWh: f(0)})
	}
	fx.quarters(t, qs...)
}

// Through is the end of the unbroken run of counted quarter hours from the
// start of the bucket: a quarter hour without a value for the energy timeline
// ends it.
func TestBucketThroughIsLastCountedQuarter(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.historySince(t, day.AddDate(0, 0, -1))
	q := day.Add(10 * time.Hour)
	fromMidnight(t, fx, day, q)
	fx.quarters(t,
		store.Quarter{Start: q, ImportKWh: f(1), GasM3: f(0.5)},
		store.Quarter{Start: q.Add(15 * time.Minute), ImportKWh: f(1), GasM3: f(0.5)},
		// a quarter without a value for the energy timeline is not counted
		store.Quarter{Start: q.Add(30 * time.Minute), GasM3: f(0.5)},
	)
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.AddDate(0, 0, 1), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	b := res.Buckets[0]
	if want := q.Add(30 * time.Minute); !b.Through.Equal(want) {
		t.Fatalf("through %v, want %v", b.Through, want)
	}
	if !res.Total.Through.Equal(b.Through) {
		t.Fatalf("total through %v, bucket %v", res.Total.Through, b.Through)
	}
}

// A day without quarter hours is processed up to its start, not up to an
// unknown point: the live difference is then the whole day.
func TestBucketThroughStartsWithoutQuarters(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.historySince(t, day.AddDate(0, 0, -1))
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.AddDate(0, 0, 1), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Buckets[0].Through.Equal(day) {
		t.Fatalf("through %v, want the start of the day", res.Buckets[0].Through)
	}
}

// A missing quarter hour ends the run: the quarter hours after it are counted
// but do not move Through past the gap.
func TestThroughStopsAtGap(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.historySince(t, day.AddDate(0, 0, -1))
	q := day.Add(10 * time.Hour)
	fromMidnight(t, fx, day, q)
	fx.quarters(t,
		store.Quarter{Start: q, ImportKWh: f(1)},
		store.Quarter{Start: q.Add(15 * time.Minute), ImportKWh: f(1)},
		// 10:30 is missing
		store.Quarter{Start: q.Add(45 * time.Minute), ImportKWh: f(1)},
	)
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.AddDate(0, 0, 1), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	if want := q.Add(30 * time.Minute); !res.Buckets[0].Through.Equal(want) {
		t.Fatalf("through %v, want the start of the gap %v", res.Buckets[0].Through, want)
	}
	if res.Buckets[0].Missing.Quarters == 0 {
		t.Fatal("the gap should be missing")
	}
}

// A meter reset (an anomalous quarter hour) is known, not a gap: it is
// processed with no usage counted, so Through moves past it, and Missing shows
// it.
func TestThroughStopsAtAnomalousQuarter(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.historySince(t, day.AddDate(0, 0, -1))
	q := day.Add(10 * time.Hour)
	fromMidnight(t, fx, day, q)
	fx.quarters(t,
		store.Quarter{Start: q, ImportKWh: f(1)},
		store.Quarter{Start: q.Add(15 * time.Minute), Quality: history.QualityAnomalous},
		store.Quarter{Start: q.Add(30 * time.Minute), ImportKWh: f(1)},
	)
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.Add(12*time.Hour), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	// an anomaly (a reset) ends the run: nothing after it counts as measured
	if want := q.Add(15 * time.Minute); !res.Buckets[0].Through.Equal(want) {
		t.Fatalf("through %v, want %v", res.Buckets[0].Through, want)
	}
	if res.Buckets[0].Missing.Anomalous != 1 {
		t.Fatalf("anomalous %d", res.Buckets[0].Missing.Anomalous)
	}
}

// Once a quarter hour is stored later, the cached day only moves forward
// after Invalidate: the new Through comes with the new quarter hours.
func TestThroughFollowsCacheInvalidation(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.historySince(t, day.AddDate(0, 0, -1))
	q := day.Add(10 * time.Hour)
	fromMidnight(t, fx, day, q)
	fx.quarters(t, store.Quarter{Start: q, ImportKWh: f(1)})
	first, err := fx.c.Calculate(context.Background(), "p1", day, day.AddDate(0, 0, 1), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	fx.quarters(t, store.Quarter{Start: q.Add(15 * time.Minute), ImportKWh: f(1)})
	fx.c.Invalidate("p1", day)
	second, err := fx.c.Calculate(context.Background(), "p1", day, day.AddDate(0, 0, 1), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Buckets[0].Through.Equal(q.Add(15*time.Minute)) || !second.Buckets[0].Through.Equal(q.Add(30*time.Minute)) {
		t.Fatalf("through before %v after %v", first.Buckets[0].Through, second.Buckets[0].Through)
	}
}

// per hour, Through is the end of the unbroken run within that hour; an hour
// without quarter hours is processed up to its own start, and the day takes
// the earliest of its hours.
func TestHourBucketsThrough(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.historySince(t, day.AddDate(0, 0, -1))
	q := day.Add(10 * time.Hour)
	fromMidnight(t, fx, day, q)
	fx.quarters(t,
		store.Quarter{Start: q, ImportKWh: f(1), GasM3: f(0.5)},
		store.Quarter{Start: q.Add(45 * time.Minute), ImportKWh: f(1), GasM3: f(0.5)},
	)
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.Add(12*time.Hour), BucketHour)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Buckets) < 12 {
		t.Fatalf("%d hour buckets", len(res.Buckets))
	}
	// 10:00 is counted, 10:15 is missing: the run ends at 10:15
	if want := q.Add(15 * time.Minute); !res.Buckets[10].Through.Equal(want) {
		t.Fatalf("hour 10 through %v, want %v", res.Buckets[10].Through, want)
	}
	if want := day.Add(11 * time.Hour); !res.Buckets[11].Through.Equal(want) {
		t.Fatalf("hour 11 through %v, want its start %v", res.Buckets[11].Through, want)
	}
	// the day is processed up to the first gap, 10:15
	if want := q.Add(15 * time.Minute); !res.Total.Through.Equal(want) {
		t.Fatalf("total through %v, want %v", res.Total.Through, want)
	}
}

// Gas has its own run: a missing gas quarter hour ends the gas coverage but
// not the electricity coverage, and gas is not claimed from electricity.
func TestGasThroughIsOwnRun(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.historySince(t, day.AddDate(0, 0, -1))
	q := day.Add(10 * time.Hour)
	gas := f(0.1)
	// gas is measured from midnight on, so its run reaches the first gap
	var qs []store.Quarter
	for at := day; at.Before(q); at = at.Add(15 * time.Minute) {
		qs = append(qs, store.Quarter{Start: at, ImportKWh: f(0), GasM3: gas})
	}
	qs = append(qs,
		store.Quarter{Start: q, ImportKWh: f(1), GasM3: gas},
		store.Quarter{Start: q.Add(15 * time.Minute), ImportKWh: f(1)}, // no gas measured
		store.Quarter{Start: q.Add(30 * time.Minute), ImportKWh: f(1), GasM3: gas},
	)
	fx.quarters(t, qs...)
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.Add(12*time.Hour), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	b := res.Buckets[0]
	if want := q.Add(45 * time.Minute); !b.Through.Equal(want) {
		t.Fatalf("electricity through %v, want %v (gas does not stop it)", b.Through, want)
	}
	if want := q.Add(15 * time.Minute); !b.GasThrough.Equal(want) {
		t.Fatalf("gas through %v, want %v (the gap ends the gas run)", b.GasThrough, want)
	}
}
