package thermal

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// roomStore is a store with an air conditioner "ac" whose room temperature
// comes from a linked external sensor or its own (return air) one.
func roomStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	if err := st.SavePlugin(ctx, store.PluginInstance{ID: "p", Type: "mhi", Name: "P", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePluginDevice(ctx, store.PluginDevice{ID: "ac", PluginID: "p", Name: "ac", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	return st
}

func addRoom(t *testing.T, st *store.Store, at time.Time, v, own float64) {
	t.Helper()
	if err := st.AddPluginSamples(context.Background(), "ac", at, []store.PluginSample{{Metric: "room", Value: v}, {Metric: "room_own", Value: own}}); err != nil {
		t.Fatal(err)
	}
}

func acDevice(linked bool) Device {
	d := Device{ID: "ac", Name: "Airco", Kind: SourceAirco, LinkSensor: true, RoomMetric: "room", OwnMetric: "room_own"}
	if linked {
		d.Sensor = "tado"
	}
	return d
}

// Within a block the external sensor's readings win; a block cut off by
// the end of the read ends at its last reading, so the prognosis as of now
// sees it, and nothing after the read's end.
func TestReadTempsPrecedenceAndOpenBlock(t *testing.T) {
	st := roomStore(t)
	b := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	addRoom(t, st, b.Add(10*time.Second), 24, 1) // return air
	addRoom(t, st, b.Add(40*time.Second), 20, 0)
	addRoom(t, st, b.Add(70*time.Second), 20.4, 0)
	addRoom(t, st, b.Add(5*time.Minute+10*time.Second), 25, 1) // only return air
	addRoom(t, st, b.Add(10*time.Minute+10*time.Second), 21, 0)
	addRoom(t, st, b.Add(10*time.Minute+50*time.Second), 21.2, 0)
	addRoom(t, st, b.Add(11*time.Minute+30*time.Second), 30, 0) // after the moment
	rd := reader{st: st, devices: map[string]Device{"ac": acDevice(true)}}
	asOf := b.Add(11 * time.Minute)
	pts, err := rd.readTemps(context.Background(), "ac", b, asOf.Add(time.Millisecond), SensorRoom)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 2 || pts[0].V != 20.2 || pts[0].Class != SensorRoom || !pts[0].End.IsZero() {
		t.Fatalf("blocks %+v", pts)
	}
	if pts[1].V != 21.1 || !pts[1].End.Equal(b.Add(10*time.Minute+50*time.Second)) {
		t.Fatalf("open block %+v", pts[1])
	}
	ind, err := AsOfHistory(newMemHistory(zoneData{temps: pts}), asOf).Indoor(context.Background(), asOf)
	if err != nil || ind == nil || ind.Value != 21.1 || !ind.At.Equal(pts[1].End) || ind.Class != SensorRoom {
		t.Fatalf("indoor %+v %v", ind, err)
	}
	// a zone whose sensor is the return air keeps those blocks, with
	// their class
	pts, err = reader{st: st, devices: map[string]Device{"ac": acDevice(false)}}.readTemps(context.Background(), "ac", b, asOf, SensorReturnAir)
	if err != nil || len(pts) != 3 || pts[1].V != 25 || pts[1].Class != SensorReturnAir {
		t.Fatalf("return air blocks %+v %v", pts, err)
	}
}

// The zone's current room temperature names its origin; the return air of
// an air conditioner is never "external".
func TestIndoorNowOrigin(t *testing.T) {
	st := roomStore(t)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	dev := acDevice(true)
	svc := &Service{Store: st, Now: func() time.Time { return now }, Devices: func() []Device { return []Device{dev} }}
	z := Zone{Config: Config{ID: "z", Sensor: "ac"}}
	devs := func() map[string]Device { return map[string]Device{"ac": dev} }
	if in, err := svc.indoorNow(context.Background(), z, devs()); err != nil || in != nil {
		t.Fatalf("without readings %+v %v", in, err)
	}
	addRoom(t, st, now.Add(-2*time.Minute), 20.5, 0)
	in, err := svc.indoorNow(context.Background(), z, devs())
	if err != nil || in == nil || in.Origin != OriginExternal || in.Device != "tado" || in.Class != SensorRoom || in.Value != 20.5 || !in.Representative {
		t.Fatalf("external %+v %v", in, err)
	}
	addRoom(t, st, now.Add(-time.Minute), 23, 1)
	in, _ = svc.indoorNow(context.Background(), z, devs())
	if in.Origin != OriginOwn || in.Class != SensorReturnAir || in.Device != "ac" || in.Representative || in.Value != 23 {
		t.Fatalf("own %+v", in)
	}
	// without a linked sensor the value is always the device's own
	dev = acDevice(false)
	addRoom(t, st, now.Add(-30*time.Second), 22, 0)
	in, _ = svc.indoorNow(context.Background(), z, devs())
	if in.Origin != OriginOwn || in.Class != SensorReturnAir || in.Representative {
		t.Fatalf("unlinked %+v", in)
	}
	// older than IndoorMaxAge: none
	now = now.Add(IndoorMaxAge + time.Minute)
	if in, _ := svc.indoorNow(context.Background(), z, devs()); in != nil {
		t.Fatalf("stale %+v", in)
	}
}

// The comfort proposal follows the setpoint history: the fixture heats
// 06:30-08:45 at 21 °C every day (and some evenings, not most).
func TestSuggestComfort(t *testing.T) {
	w := newWorld(t, fixOpts{days: 14, kTrue: 0.019, riseFirst: 1.6, evenings: true})
	z := w.create(t)
	w.now = fixStart.Add(14*24*time.Hour + 10*time.Hour)
	got, err := w.svc.SuggestComfort(context.Background(), z.Config.ID)
	if err != nil {
		t.Fatal(err)
	}
	all := []int{1, 2, 3, 4, 5, 6, 7}
	want := []ComfortPeriod{{Days: all, At: "06:30", TargetC: 21}, {Days: all, At: "08:45", TargetC: MinTargetC}}
	if len(got.Schedule) != 2 || got.Source != aircoSrc.Key() || got.Summary != "Airco staat meestal op 21 °C vanaf 06:30." {
		t.Fatalf("suggestion %+v", got)
	}
	for i := range want {
		g := got.Schedule[i]
		if g.At != want[i].At || g.TargetC != want[i].TargetC || len(g.Days) != 7 {
			t.Fatalf("schedule %+v", got.Schedule)
		}
	}
	if !got.Details[1].Off || got.Details[0].Off || got.Details[0].Seen < 10 || got.Details[0].Share < 0.9 {
		t.Fatalf("details %+v", got.Details)
	}
	// it is a proposal: it saves as it is, and nothing was saved
	c := z.Config
	c.Comfort.Schedule = got.Schedule
	if err := c.Comfort.normalize(); err != nil {
		t.Fatal(err)
	}
	if v, _ := w.svc.ZoneView(context.Background(), z.Config.ID); len(v.Config.Comfort.Schedule) != 0 {
		t.Fatal("the proposal was saved")
	}
	// without setpoint history: no proposal, with the reason
	w.now = fixStart.Add(60 * 24 * time.Hour)
	if got, err := w.svc.SuggestComfort(context.Background(), z.Config.ID); err != nil || len(got.Schedule) != 0 || got.Reason == "" {
		t.Fatalf("no history %+v %v", got, err)
	}
}
