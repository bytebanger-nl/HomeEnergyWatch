package costs

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// lag is what history.Recorder.Lag gives with the default MaxGap of 5 minutes.
const lag = 21 * time.Minute

// day16 builds a day whose quarter hours are stored from midnight up to
// until, with gas from midnight up to gasUntil; partial lists quarter hours
// that are estimated.
func day16(t *testing.T, fx *fixture, day, until, gasUntil time.Time, partial ...time.Time) {
	var qs []store.Quarter
	for at := day; at.Before(until); at = at.Add(15 * time.Minute) {
		q := store.Quarter{Start: at, ImportKWh: f(0.1)}
		if at.Before(gasUntil) {
			q.GasM3 = f(0.01)
		}
		for _, p := range partial {
			if p.Equal(at) {
				q.Quality, q.Coverage = history.QualityPartial, 0.5
			}
		}
		qs = append(qs, q)
	}
	fx.quarters(t, qs...)
}

func todayAt(t *testing.T, fx *fixture, day, now time.Time, live LiveVolume) (Bucket, Today) {
	t.Helper()
	fx.c.Now = func() time.Time { return now }
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.AddDate(0, 0, 1), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	return res.Buckets[0], NewToday(&res.Buckets[0], live, now, lag, live.GasM3 != nil)
}

// The case from production (#165): a restart at 13:52 leaves the quarter hours
// of 13:45 and 14:00 estimated. Through stops at 13:45 for the rest of the
// day, but every quarter hour after it is stored and priced: the costs are
// processed up to the last stored quarter hour and are not behind.
func TestProcessedToPassesEstimates(t *testing.T) {
	day := time.Date(2026, 12, 11, 0, 0, 0, 0, ams)
	fx := newFixture(t, day)
	fx.c.Settle = 61 * time.Minute
	fx.historySince(t, day.AddDate(0, 0, -1))
	gap := day.Add(13*time.Hour + 45*time.Minute)
	day16(t, fx, day, day.Add(16*time.Hour+45*time.Minute), day.Add(16*time.Hour+45*time.Minute), gap, gap.Add(15*time.Minute))
	b, today := todayAt(t, fx, day, day.Add(16*time.Hour+47*time.Minute), LiveVolume{ImportKWh: f(6.9), GasM3: f(0.67)})
	if !b.Through.Equal(gap) {
		t.Fatalf("through %v, want the estimate at %v", b.Through, gap)
	}
	if want := day.Add(16*time.Hour + 45*time.Minute); !b.ProcessedTo.Equal(want) || !b.GasProcessedTo.Equal(want) {
		t.Fatalf("processed to %v / gas %v, want %v", b.ProcessedTo, b.GasProcessedTo, want)
	}
	if b.Missing.Partial != 2 {
		t.Fatalf("partial %d, want 2", b.Missing.Partial)
	}
	if today.Behind || today.GasBehind {
		t.Fatalf("a healthy source is not behind: %+v", today)
	}
}

// A source that stops (the meter offline, the network down) leaves the stored
// quarter hours behind the live reading: Behind, with ProcessedTo where they
// end. Once the quarter hours come in (recovery), Invalidate brings the
// costs forward and Behind clears.
func TestProcessedToDelayedSourceAndRecovery(t *testing.T) {
	day := time.Date(2026, 12, 11, 0, 0, 0, 0, ams)
	fx := newFixture(t, day)
	fx.historySince(t, day.AddDate(0, 0, -1))
	stop := day.Add(13*time.Hour + 45*time.Minute)
	day16(t, fx, day, stop, stop)
	now := day.Add(16*time.Hour + 47*time.Minute)
	b, today := todayAt(t, fx, day, now, LiveVolume{ImportKWh: f(7), GasM3: f(0.6)})
	if !b.ProcessedTo.Equal(stop) || !today.Behind || !today.GasBehind {
		t.Fatalf("stopped source: processed to %v, today %+v", b.ProcessedTo, today)
	}
	// just within the lag is not behind: the quarter of 16:15 is stored by 16:36
	day16(t, fx, stop, day.Add(16*time.Hour+30*time.Minute), day.Add(16*time.Hour+30*time.Minute))
	fx.c.Invalidate("p1", stop)
	b, today = todayAt(t, fx, day, now, LiveVolume{ImportKWh: f(7), GasM3: f(0.6)})
	if want := day.Add(16*time.Hour + 30*time.Minute); !b.ProcessedTo.Equal(want) || today.Behind || today.GasBehind {
		t.Fatalf("after recovery: processed to %v, today %+v", b.ProcessedTo, today)
	}
}

// Gas has its own watermark: a gas meter that stops reporting (DSMR4 reports
// once an hour; a gas meter can also drop out) makes gas behind and leaves
// electricity as it is.
func TestGasProcessedToIsOwn(t *testing.T) {
	day := time.Date(2026, 12, 11, 0, 0, 0, 0, ams)
	fx := newFixture(t, day)
	fx.historySince(t, day.AddDate(0, 0, -1))
	gasStop := day.Add(15 * time.Hour)
	day16(t, fx, day, day.Add(16*time.Hour+30*time.Minute), gasStop)
	b, today := todayAt(t, fx, day, day.Add(16*time.Hour+47*time.Minute), LiveVolume{ImportKWh: f(7), GasM3: f(0.6)})
	if !b.GasProcessedTo.Equal(gasStop) || !b.ProcessedTo.Equal(day.Add(16*time.Hour+30*time.Minute)) {
		t.Fatalf("processed to %v, gas %v", b.ProcessedTo, b.GasProcessedTo)
	}
	if today.Behind || !today.GasBehind {
		t.Fatalf("only gas is behind: %+v", today)
	}
}

// A gas meter whose count since midnight is unknown is still gas behind when
// nothing of its gas is stored.
func TestGasMeterUnknownMidnightIsGasBehind(t *testing.T) {
	day := time.Date(2026, 12, 11, 0, 0, 0, 0, ams)
	fx := newFixture(t, day)
	fx.historySince(t, day.AddDate(0, 0, -1))
	fx.c.Now = func() time.Time { return day.Add(2 * time.Hour) }
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.AddDate(0, 0, 1), BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	today := NewToday(&res.Buckets[0], LiveVolume{}, day.Add(2*time.Hour), lag, true)
	if !today.Behind || !today.GasBehind {
		t.Fatalf("%+v", today)
	}
}

// The pages read the watermarks and the flags by these names.
func TestProcessedJSON(t *testing.T) {
	day := time.Date(2026, 12, 11, 0, 0, 0, 0, ams)
	b := Bucket{Start: day, processed: day.Add(time.Hour)}
	b.finish()
	out, err := json.Marshal(struct {
		B Bucket
		T Today
	}{b, NewToday(&b, LiveVolume{}, day.Add(2*time.Hour), lag, false)})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"processed_to":"2026-12-11T01:00:00+01:00"`, `"gas_processed_to":"2026-12-11T00:00:00+01:00"`, `"behind":true`, `"gas_behind":false`} {
		if !strings.Contains(string(out), key) {
			t.Errorf("%s missing in %s", key, out)
		}
	}
}

// A meter without gas is never gas behind.
func TestNoGasMeterIsNotGasBehind(t *testing.T) {
	day := time.Date(2026, 12, 11, 0, 0, 0, 0, ams)
	fx := newFixture(t, day)
	fx.historySince(t, day.AddDate(0, 0, -1))
	day16(t, fx, day, day.Add(10*time.Hour), day)
	_, today := todayAt(t, fx, day, day.Add(10*time.Hour+5*time.Minute), LiveVolume{ImportKWh: f(1)})
	if today.GasBehind || today.Behind {
		t.Fatalf("%+v", today)
	}
}

// Just after midnight the new day has nothing stored yet: processed up to its
// start, not behind within the lag, behind after it.
func TestProcessedToAtDayChange(t *testing.T) {
	day := time.Date(2026, 12, 11, 0, 0, 0, 0, ams)
	fx := newFixture(t, day)
	fx.historySince(t, day.AddDate(0, 0, -1))
	day16(t, fx, day.AddDate(0, 0, -1), day, day)
	b, today := todayAt(t, fx, day, day.Add(10*time.Minute), LiveVolume{ImportKWh: f(0.05), GasM3: f(0)})
	if !b.ProcessedTo.Equal(day) || today.Behind {
		t.Fatalf("00:10: processed to %v, today %+v", b.ProcessedTo, today)
	}
	_, today = todayAt(t, fx, day, day.Add(40*time.Minute), LiveVolume{ImportKWh: f(0.2), GasM3: f(0)})
	if !today.Behind {
		t.Fatalf("00:40 without a stored quarter hour must be behind: %+v", today)
	}
}

// A finished day is processed to its end, also when it comes from the cache,
// and a month takes the latest of its days.
func TestProcessedToCachedAndAggregated(t *testing.T) {
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 1).Add(12*time.Hour))
	fx.historySince(t, day.AddDate(0, 0, -1))
	day16(t, fx, day, day.AddDate(0, 0, 1).Add(11*time.Hour), day.AddDate(0, 0, 1).Add(11*time.Hour))
	for i := 0; i < 2; i++ { // the second time from the cache
		res, err := fx.c.Calculate(context.Background(), "p1", day, day.AddDate(0, 0, 1), BucketDay)
		if err != nil {
			t.Fatal(err)
		}
		if want := day.AddDate(0, 0, 1); !res.Buckets[0].ProcessedTo.Equal(want) {
			t.Fatalf("run %d: processed to %v, want %v", i, res.Buckets[0].ProcessedTo, want)
		}
	}
	if fx.c.cached() == 0 {
		t.Fatal("the finished day should be cached")
	}
	month, err := fx.c.Calculate(context.Background(), "p1", day, day.AddDate(0, 0, 2), BucketMonth)
	if err != nil {
		t.Fatal(err)
	}
	if want := day.AddDate(0, 0, 1).Add(11 * time.Hour); !month.Buckets[0].ProcessedTo.Equal(want) {
		t.Fatalf("month processed to %v, want %v", month.Buckets[0].ProcessedTo, want)
	}
}

// Per hour: an hour without quarter hours is processed to its own start, and
// the day reaches the latest stored quarter hour.
func TestHourBucketsProcessedTo(t *testing.T) {
	day := time.Date(2026, 9, 7, 0, 0, 0, 0, ams)
	fx := newFixture(t, day.AddDate(0, 0, 3))
	fx.historySince(t, day.AddDate(0, 0, -1))
	q := day.Add(10 * time.Hour)
	fx.quarters(t, store.Quarter{Start: q, ImportKWh: f(1)}, store.Quarter{Start: q.Add(30 * time.Minute), ImportKWh: f(1)})
	res, err := fx.c.Calculate(context.Background(), "p1", day, day.Add(12*time.Hour), BucketHour)
	if err != nil {
		t.Fatal(err)
	}
	if want := q.Add(45 * time.Minute); !res.Buckets[10].ProcessedTo.Equal(want) || !res.Total.ProcessedTo.Equal(want) {
		t.Fatalf("hour 10 %v total %v, want %v", res.Buckets[10].ProcessedTo, res.Total.ProcessedTo, want)
	}
	if want := day.Add(11 * time.Hour); !res.Buckets[11].ProcessedTo.Equal(want) {
		t.Fatalf("hour 11 %v, want its start", res.Buckets[11].ProcessedTo)
	}
}
