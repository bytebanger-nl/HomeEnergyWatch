package plugin

import (
	"context"
	"errors"
	"testing"
	"time"
)

// an air conditioner that can get an external room sensor, and a room
// sensor (like tado)
type acProvider struct{}

func (acProvider) Info() ProviderInfo {
	return ProviderInfo{Type: "testac", Name: "Test airco", CanAddManual: true, CanLinkSensor: true, IntervalSeconds: 30}
}
func (acProvider) Instance(map[string]string, Env) (Instance, error) { return fakeInstance{}, nil }

type roomProvider struct{}

func (roomProvider) Info() ProviderInfo {
	return ProviderInfo{Type: "testroom", Name: "Test kamer", CanAddManual: true, IsRoomSensor: true, IntervalSeconds: 30}
}
func (roomProvider) Instance(map[string]string, Env) (Instance, error) { return fakeInstance{}, nil }

func init() {
	Register(acProvider{})
	Register(roomProvider{})
}

// The room temperature of an air conditioner is its linked sensor's while
// that is online and recent, else its own; the history notes which.
func TestRoomTemperature(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	ai, _ := m.AddInstance(ctx, "testac", "Airco", nil)
	ac, _ := m.AddDevice(ctx, ai.ID, Candidate{Address: "1.2.3.4"}, "Woonkamer airco")
	ri, _ := m.AddInstance(ctx, "testroom", "tado", nil)
	room, _ := m.AddDevice(ctx, ri.ID, Candidate{Address: "zone1"}, "Woonkamer")

	// only a room sensor may be linked, and only to a device that allows one
	if err := m.SetSensor(ctx, ac.ID, ac.ID); !errors.Is(err, ErrNoSensor) {
		t.Fatalf("itself: %v", err)
	}
	if err := m.SetSensor(ctx, room.ID, ac.ID); !errors.Is(err, ErrNoSensor) {
		t.Fatalf("onto a room sensor: %v", err)
	}
	own := Reading{Online: true, Metrics: []Metric{{Key: "indoor", Value: 25.0, Role: RoleRoom}, {Key: "outdoor", Value: 30.0}}}
	roomOfView := func() (float64, string) {
		var v DeviceView
		for _, x := range m.DeviceViews() {
			if x.ID == ac.ID {
				v = x
			}
		}
		m.mu.Lock()
		r := m.withRoom(v, own, time.Now())
		m.mu.Unlock()
		for _, mt := range r.Metrics {
			if mt.Key == RoomMetric {
				f, _ := Number(mt.Value)
				return f, mt.Label
			}
		}
		return 0, ""
	}
	if v, label := roomOfView(); v != 25 || label != roomOwnLabel {
		t.Fatalf("without a sensor: %v %q", v, label)
	}
	if err := m.SetSensor(ctx, ac.ID, room.ID); err != nil {
		t.Fatal(err)
	}
	if views := m.DeviceViews(); !viewHas(views, ac.ID, func(v DeviceView) bool { return v.Sensor == room.ID && v.CanLinkSensor }) ||
		!viewHas(views, room.ID, func(v DeviceView) bool { return v.IsRoomSensor && !v.CanLinkSensor }) {
		t.Fatalf("views %+v", views)
	}
	// the sensor has not reported: still the own sensor
	if v, _ := roomOfView(); v != 25 {
		t.Fatalf("sensor without reading: %v", v)
	}
	seen := time.Now()
	m.mu.Lock()
	m.latest[room.ID] = DeviceView{ID: room.ID, Name: "Woonkamer", LastSeen: &seen,
		Reading: &Reading{Online: true, Metrics: []Metric{{Key: "temp", Value: 19.5, Role: RoleRoom}}}}
	m.mu.Unlock()
	if v, label := roomOfView(); v != 19.5 || label != "Kamer · Woonkamer" {
		t.Fatalf("with the sensor: %v %q", v, label)
	}
	// a sensor that has not reported for long no longer counts
	old := seen.Add(-time.Hour)
	m.mu.Lock()
	s := m.latest[room.ID]
	s.LastSeen = &old
	m.latest[room.ID] = s
	m.mu.Unlock()
	if v, _ := roomOfView(); v != 25 {
		t.Fatalf("stale sensor: %v", v)
	}

	// the history keeps which sensor it was
	now := time.Now().UTC().Truncate(time.Minute)
	m.record(ctx, ac.ID, now.Add(-time.Minute), Reading{Online: true, Metrics: []Metric{{Key: RoomMetric, Label: roomOwnLabel, Value: 25.0}}})
	if pts, _, _ := m.Series(ctx, ac.ID, RoomOwnMetric, now.Add(-time.Hour), now, 60); len(pts) != 1 || pts[0].Avg != 1 {
		t.Fatalf("room_own %+v", pts)
	}
	if err := m.SetSensor(ctx, ac.ID, ""); err != nil {
		t.Fatal(err)
	}
	if !viewHas(m.DeviceViews(), ac.ID, func(v DeviceView) bool { return v.Sensor == "" }) {
		t.Fatal("link not removed")
	}
}

func viewHas(views []DeviceView, id string, ok func(DeviceView) bool) bool {
	for _, v := range views {
		if v.ID == id {
			return ok(v)
		}
	}
	return false
}

// A mode is text and not kept itself; whether it heats or cools is.
func TestModeKeptInHistory(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	ai, _ := m.AddInstance(ctx, "testac", "Airco", nil)
	ac, _ := m.AddDevice(ctx, ai.ID, Candidate{Address: "1.2.3.4"}, "Airco")
	now := time.Now().UTC().Truncate(time.Minute)
	for i, mode := range []string{ModeHeat, ModeCool, ""} {
		m.record(ctx, ac.ID, now.Add(time.Duration(i-3)*time.Minute), Reading{Online: true, Metrics: []Metric{
			{Key: "mode", Kind: MetricText, Value: "x", Role: RoleMode, Mode: mode}}})
	}
	pts, _, err := m.Series(ctx, ac.ID, ModeMetric, now.Add(-time.Hour), now, 60)
	if err != nil || len(pts) != 3 || pts[0].Avg != 1 || pts[1].Avg != -1 || pts[2].Avg != 0 {
		t.Fatalf("%+v %v", pts, err)
	}
	if pts, _, _ := m.Series(ctx, ac.ID, "mode", now.Add(-time.Hour), now, 60); len(pts) != 0 {
		t.Fatalf("text kept %+v", pts)
	}
}
