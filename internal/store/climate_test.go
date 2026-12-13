package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A forecast is skipped only when the latest one of its zone, kind and
// strategy has the same inputs or is less than the gap old: the same
// inputs again after a change in between are recorded.
func TestRecordClimateForecastDedup(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	t0 := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	if err := st.CreateThermalZone(ctx, ThermalZoneRow{ID: "z", Name: "Z", Learning: "on", Config: "{}", LearnFrom: t0, Revision: 1, CreatedAt: t0, UpdatedAt: t0}, 1); err != nil {
		t.Fatal(err)
	}
	rec := func(at time.Duration, hash string) bool {
		t.Helper()
		_, ok, err := st.RecordClimateForecast(ctx, ClimateForecast{ZoneID: "z", IssuedAt: t0.Add(at), Kind: "prognosis", InputHash: hash,
			Plan: "[]", Series: "{}", HorizonEnd: t0.Add(at + 24*time.Hour), CreatedAt: t0.Add(at)}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for i, c := range []struct {
		at   time.Duration
		hash string
		want bool
	}{
		{0, "a", true},
		{30 * time.Minute, "b", false}, // within the hour
		{2 * time.Hour, "a", false},    // nothing changed
		{3 * time.Hour, "b", true},
		{5 * time.Hour, "a", true}, // the same inputs as before, after a change
		{7 * time.Hour, "a", false},
	} {
		if got := rec(c.at, c.hash); got != c.want {
			t.Fatalf("record %d: %v, want %v", i, got, c.want)
		}
	}
	// another strategy is its own series
	if _, ok, err := st.RecordClimateForecast(ctx, ClimateForecast{ZoneID: "z", IssuedAt: t0.Add(7 * time.Hour), Kind: "strategy", Strategy: "earlier",
		InputHash: "a", Plan: "[]", Series: "{}", HorizonEnd: t0.Add(31 * time.Hour), CreatedAt: t0}, time.Hour); err != nil || !ok {
		t.Fatalf("strategy %v %v", ok, err)
	}
}
