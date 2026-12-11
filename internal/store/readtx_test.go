package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A snapshot holds the store's single connection (SetMaxOpenConns(1)): no
// write can run between its reads, and the connection is free again once it
// is closed. Both are what a calculation relies on.
func TestReadTxHoldsTheConnectionUntilClosed(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	start := time.Date(2026, 9, 7, 10, 0, 0, 0, time.UTC)
	one := 1.0
	if err := st.SaveQuarters(ctx, []Quarter{{DeviceID: "p1", Start: start, ImportKWh: &one, Quality: "complete", Coverage: 1}}); err != nil {
		t.Fatal(err)
	}
	snap, err := st.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	from, to := start.Add(-time.Hour), start.Add(time.Hour)
	inSnap, err := snap.Quarters(ctx, "p1", from, to)
	if err != nil {
		t.Fatal(err)
	}
	if err := snap.Close(); err != nil {
		t.Fatal(err)
	}
	if len(inSnap) != 1 {
		t.Fatalf("snapshot read %d quarter hours, want 1", len(inSnap))
	}
	// after Close the connection is free: a store read and write go through
	if err := st.SaveQuarters(ctx, []Quarter{{DeviceID: "p1", Start: start.Add(15 * time.Minute), ImportKWh: &one, Quality: "complete", Coverage: 1}}); err != nil {
		t.Fatal(err)
	}
	if live, err := st.Quarters(ctx, "p1", from, to); err != nil || len(live) != 2 {
		t.Fatalf("store after the snapshot: %d quarter hours, err %v", len(live), err)
	}
}
