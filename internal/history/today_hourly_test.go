package history

import (
	"context"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// A gas meter that reports once an hour (DSMR 4) has a reading stamped at its
// own time, not at midnight. The midnight value is only known when a reading
// falls within the recorder's gap (5 minutes) around midnight: a reading
// stamped 00:07 leaves the day's gas unknown, and a reading at 00:03 gives it.
// The synthetic readings test both, so the unknown case is shown, not hidden.
func TestTodayHourlyGasMidnightWindow(t *testing.T) {
	day := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		midnightS time.Duration // stamp of the hourly reading nearest midnight
		known     bool
	}{
		{"stamp inside the gap", 3 * time.Minute, true},
		{"stamp outside the gap", 7 * time.Minute, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec, st := todayRecorder(t)
			ctx := context.Background()
			// hourly readings: 23:00 yesterday, the reading near midnight, 01:00
			for _, s := range []struct {
				at  time.Time
				gas float64
			}{
				{day.Add(-time.Hour), 99.5},
				{day.Add(c.midnightS), 100.0},
				{day.Add(time.Hour + c.midnightS), 100.2},
			} {
				g := s.gas
				if err := st.SaveMinute(ctx, store.Minute{DeviceID: "p1", Minute: s.at.Truncate(time.Minute), Samples: 1, Last: s.at, GasM3: &g}); err != nil {
					t.Fatal(err)
				}
			}
			got := rec.Today(ctx, "p1", gasAt(day.Add(9*time.Hour), 100.9))
			v, ok := got["gas_m3"]
			if ok != c.known {
				t.Fatalf("known = %v, want %v (got %v)", ok, c.known, got)
			}
			if c.known && (v < 0.899 || v > 0.901) {
				t.Fatalf("today = %v, want 0.9", v)
			}
		})
	}
}

// A gateway that started at 08:00 has readings from 08:00 on but none at
// midnight: the day's gas is unknown, not the movement since 08:00.
func TestTodayUnknownWhenGatewayStartedLater(t *testing.T) {
	day := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	rec, st := todayRecorder(t)
	ctx := context.Background()
	for _, s := range []struct {
		at  time.Time
		gas float64
	}{{day.Add(8 * time.Hour), 100.0}, {day.Add(8*time.Hour + 30*time.Minute), 100.3}} {
		g := s.gas
		if err := st.SaveMinute(ctx, store.Minute{DeviceID: "p1", Minute: s.at, Samples: 1, Last: s.at, GasM3: &g}); err != nil {
			t.Fatal(err)
		}
	}
	got := rec.Today(ctx, "p1", gasAt(day.Add(9*time.Hour), 100.5))
	if _, ok := got["gas_m3"]; ok {
		t.Fatalf("gateway started at 08:00: gas must be unknown, got %v", got)
	}
}
