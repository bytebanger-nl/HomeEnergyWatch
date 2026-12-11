package history

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

func todayRecorder(t *testing.T) (*Recorder, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return NewRecorder(st, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{Location: time.UTC}), st
}

func gasAt(at time.Time, m3 float64) homewizard.Reading {
	return homewizard.Reading{Time: at, Values: map[string]float64{"gas_m3": m3}}
}

// The live count of a counter is its movement since midnight, from the value
// stored at midnight. Without a stored value at midnight (the gateway was not
// running then) the movement is unknown: it is not zero and not the whole
// counter, so the day's figures do not claim a count the meter never showed.
func TestTodayUnknownWithoutMidnightValue(t *testing.T) {
	rec, _ := todayRecorder(t)
	ctx := context.Background()
	day := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	// the gateway starts at 08:00: nothing is stored at midnight
	got := rec.Today(ctx, "p1", gasAt(day.Add(8*time.Hour), 100))
	if _, ok := got["gas_m3"]; ok {
		t.Fatalf("no midnight value: gas must be unknown, got %v", got)
	}
}

// With a stored value at midnight the day's movement is the counter minus it.
func TestTodayFromMidnightValue(t *testing.T) {
	rec, st := todayRecorder(t)
	ctx := context.Background()
	day := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	gas := 100.0
	if err := st.SaveMinute(ctx, store.Minute{DeviceID: "p1", Minute: day, Samples: 1, Last: day, GasM3: &gas}); err != nil {
		t.Fatal(err)
	}
	got := rec.Today(ctx, "p1", gasAt(day.Add(9*time.Hour), 100.4))
	if v := got["gas_m3"]; v < 0.399 || v > 0.401 {
		t.Fatalf("today = %v", got)
	}
}

// After midnight the next day starts unknown again; the old day's baseline
// is not reused for the new day.
func TestTodayResetsAtMidnight(t *testing.T) {
	rec, st := todayRecorder(t)
	ctx := context.Background()
	day1 := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	day2 := day1.AddDate(0, 0, 1)
	gas := 100.0
	if err := st.SaveMinute(ctx, store.Minute{DeviceID: "p1", Minute: day1, Samples: 1, Last: day1, GasM3: &gas}); err != nil {
		t.Fatal(err)
	}
	if v := rec.Today(ctx, "p1", gasAt(day1.Add(5*time.Hour), 101))["gas_m3"]; v < 0.999 || v > 1.001 {
		t.Fatalf("day 1 = %v", v)
	}
	if got := rec.Today(ctx, "p1", gasAt(day2.Add(5*time.Minute), 101.5)); got["gas_m3"] != 0 {
		if _, ok := got["gas_m3"]; ok {
			t.Fatalf("day 2 must not carry day 1's baseline: %v", got)
		}
	}
}
