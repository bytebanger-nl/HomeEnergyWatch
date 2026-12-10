package plugin

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A device whose last good reading is old (the poll cycle did not run) must
// show offline with the reason; a device read recently stays online.
func TestStaleReadingIsOffline(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	inst, err := m.AddInstance(ctx, "test", "Airco", nil)
	if err != nil {
		t.Fatal(err)
	}
	old, err := m.AddDevice(ctx, inst.ID, Candidate{Address: "1.2.3.4"}, "Oud")
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := m.AddDevice(ctx, inst.ID, Candidate{Address: "1.2.3.5"}, "Vers")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	stale := now.Add(-time.Hour)
	m.mu.Lock()
	m.latest[old.ID] = DeviceView{ID: old.ID, PluginID: inst.ID, Name: "Oud", Enabled: true,
		Reading: &Reading{Online: true}, LastSeen: &stale}
	m.latest[fresh.ID] = DeviceView{ID: fresh.ID, PluginID: inst.ID, Name: "Vers", Enabled: true,
		Reading: &Reading{Online: true}, LastSeen: &now}
	m.mu.Unlock()

	m.markStale(ctx, now)

	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.latest[old.ID]
	if o.Reading == nil || o.Reading.Online {
		t.Fatalf("stale device still online: %+v", o.Reading)
	}
	if !strings.Contains(o.Reading.Err, "geen meting sinds") {
		t.Errorf("no reason for the stale device: %q", o.Reading.Err)
	}
	if f := m.latest[fresh.ID]; f.Reading == nil || !f.Reading.Online {
		t.Errorf("recently read device marked offline: %+v", f.Reading)
	}
}
