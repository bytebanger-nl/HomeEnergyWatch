package homekit

import (
	"context"
	"net"
	"testing"
	"time"
)

// A session whose call never returns keeps its lock. A read with a deadline
// must fail at that deadline, drop the stuck session, and the next read must
// use a new session (regression: the stuck lock was never released, so every
// later read waited forever and the bridge never recovered without a restart).
func TestStuckSessionIsDroppedAndReplaced(t *testing.T) {
	b := &hkBridge{dir: t.TempDir(), name: "Bridge", ip: net.ParseIP("127.0.0.1"), port: 1}
	stuck := &session{}
	b.cur.Store(stuck)
	stuck.mu.Lock() // a call that never returns
	defer stuck.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := b.Accessories(ctx); err == nil {
		t.Fatal("read on a stuck session did not fail at its deadline")
	}
	if b.cur.Load() == stuck {
		t.Fatal("stuck session was not dropped")
	}

	next, err := b.current()
	if err != nil {
		t.Fatalf("opening a new session: %v", err)
	}
	if next == stuck {
		t.Fatal("the next read reuses the stuck session")
	}
}
