package appliance

import (
	"fmt"
	"testing"
	"time"
)

var t0 = time.Date(2027, 5, 3, 9, 0, 0, 0, time.UTC)

func kwh(v float64) *float64 { return &v }

func ev(id, origin string, startMin, endMin int, e float64) Event {
	return Event{ID: id, Origin: origin, Start: t0.Add(time.Duration(startMin) * time.Minute),
		End: t0.Add(time.Duration(endMin) * time.Minute), KWh: kwh(e), UserState: StateNone}
}

func ids() func() string {
	n := 0
	return func() string { n++; return fmt.Sprintf("new%d", n) }
}

// R3: a registration within Proximity of a measured cycle is the same
// moment; the measured energy wins; a corrected value wins over both.
func TestMomentsClusterAndPrecedence(t *testing.T) {
	m := ev("m", EventMeasured, 0, 90, 0.8)
	r := ev("r", EventRegistered, 10, 100, 1.5)
	far := ev("f", EventRegistered, 300, 360, 1)
	ms := Moments([]Event{m, r, far})
	if len(ms) != 2 {
		t.Fatalf("moments %d, want 2", len(ms))
	}
	if *ms[0].KWh != 0.8 || ms[0].Kind != EventMeasured || !ms[0].Measured || len(ms[0].IDs) != 2 {
		t.Fatalf("first moment %+v, want the measured 0.8 kWh of both events", ms[0])
	}
	if ms[1].KWhKind != EventRegistered || ms[1].Measured {
		t.Fatalf("registration alone %+v", ms[1])
	}
	c := m
	c.UserState, c.UserKWh = StateCorrected, kwh(0.7)
	ms = Moments([]Event{c, r})
	if len(ms) != 1 || *ms[0].KWh != 0.7 || ms[0].Kind != StateCorrected {
		t.Fatalf("corrected moment %+v", ms)
	}
	// rejected and merged events are no moments
	rej := m
	rej.UserState = StateRejected
	mer := ev("x", EventMeasured, 200, 230, 0.2)
	mer.MergedInto = "m"
	if ms := Moments([]Event{rej, mer}); len(ms) != 0 {
		t.Fatalf("rejected/merged gave %+v", ms)
	}
}

// R3 Reconcile table.
func TestReconcile(t *testing.T) {
	confirmed := func(e Event) Event { e.UserState = StateConfirmed; return e }
	rejected := func(e Event) Event { e.UserState = StateRejected; return e }
	corrected := func(e Event) Event { e.UserState, e.UserKWh = StateCorrected, kwh(0.5); return e }
	for _, c := range []struct {
		name       string
		old, det   []Event
		wantUp     []string // ids upserted
		wantRemove []string
		check      func(t *testing.T, up []Event)
	}{
		{name: "the same detection writes nothing",
			old: []Event{ev("a", EventMeasured, 0, 90, 0.8)}, det: []Event{ev("", EventMeasured, 0, 90, 0.8)}},
		{name: "a different energy updates in place",
			old: []Event{ev("a", EventMeasured, 0, 90, 0.8)}, det: []Event{ev("", EventMeasured, 0, 90, 0.9)},
			wantUp: []string{"a"}},
		// B2: a rejected blip never swallows a long cycle around it
		{name: "a long cycle around a rejected blip is a new event",
			old: []Event{rejected(ev("r", EventMeasured, 30, 45, 0.05))}, det: []Event{ev("", EventMeasured, 0, 150, 1.2)},
			wantUp: []string{"new1", "r"},
			check: func(t *testing.T, up []Event) {
				if up[0].UserState != StateNone || !up[1].Orphan || up[1].UserState != StateRejected {
					t.Fatalf("new %+v, rejected %+v", up[0], up[1])
				}
			}},
		{name: "a long cycle on the start of a rejected blip takes it over",
			old: []Event{rejected(ev("r", EventMeasured, 0, 15, 0.05))}, det: []Event{ev("", EventMeasured, 0, 150, 1.2)},
			wantUp: []string{"r"},
			check: func(t *testing.T, up []Event) {
				if up[0].UserState != StateNone || !up[0].End.Equal(t0.Add(150*time.Minute)) || *up[0].KWh != 1.2 {
					t.Fatalf("taken over %+v", up[0])
				}
			}},
		{name: "a correction covering half the new cycle absorbs it",
			old: []Event{corrected(ev("a", EventMeasured, 0, 60, 0.6))}, det: []Event{ev("", EventMeasured, 0, 100, 0.9)}},
		{name: "a later end updates in place",
			old: []Event{confirmed(ev("a", EventMeasured, 0, 60, 0.6))}, det: []Event{ev("", EventMeasured, 0, 90, 0.8)},
			wantUp: []string{"a"},
			check: func(t *testing.T, up []Event) {
				if up[0].UserState != StateConfirmed || *up[0].KWh != 0.8 || !up[0].End.Equal(t0.Add(90*time.Minute)) {
					t.Fatalf("updated %+v", up[0])
				}
			}},
		{name: "overlap of at least half carries",
			old: []Event{ev("a", EventMeasured, 0, 60, 0.6)}, det: []Event{ev("", EventMeasured, 15, 75, 0.6)},
			wantUp: []string{"a"}},
		{name: "a new cycle gets a new id",
			old: nil, det: []Event{ev("", EventMeasured, 0, 60, 0.6)}, wantUp: []string{"new1"}},
		{name: "an unjudged event no longer found is removed",
			old: []Event{ev("a", EventMeasured, 0, 60, 0.6)}, det: nil, wantRemove: []string{"a"}},
		{name: "a confirmed event no longer found is an orphan",
			old: []Event{confirmed(ev("a", EventMeasured, 0, 60, 0.6))}, det: nil, wantUp: []string{"a"},
			check: func(t *testing.T, up []Event) {
				if !up[0].Orphan {
					t.Fatal("not an orphan")
				}
			}},
		{name: "a rejected cycle stays rejected and absorbs the detection",
			old: []Event{rejected(ev("a", EventMeasured, 0, 60, 0.6))}, det: []Event{ev("", EventMeasured, 0, 75, 0.7)}},
		{name: "a correction keeps its values",
			old: []Event{corrected(ev("a", EventMeasured, 0, 60, 0.6))}, det: []Event{ev("", EventMeasured, 0, 60, 0.9)}},
		// SF3: after a user split at a third, the same cycle is detected
		// again; both parts keep it (the first by its measured span)
		{name: "both parts of a user split keep the re-detected cycle",
			old: func() []Event {
				cut := t0.Add(45 * time.Minute)
				parts, err := splitEvent(ev("a", EventMeasured, 0, 135, 1.35), &cut, ids(), t0)
				if err != nil {
					panic(err)
				}
				return parts
			}(), det: []Event{ev("", EventMeasured, 0, 135, 1.35)}},
		{name: "a split cycle: one part keeps the id, the other is new",
			old: []Event{ev("a", EventMeasured, 0, 120, 1.2)}, det: []Event{ev("", EventMeasured, 0, 45, 0.5), ev("", EventMeasured, 75, 120, 0.6)},
			wantUp: []string{"a", "new1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			up, rm := Reconcile(c.old, c.det, ids())
			var got []string
			for _, e := range up {
				got = append(got, e.ID)
			}
			if fmt.Sprint(got) != fmt.Sprint(c.wantUp) || fmt.Sprint(rm) != fmt.Sprint(c.wantRemove) {
				t.Fatalf("upsert %v remove %v, want %v and %v", got, rm, c.wantUp, c.wantRemove)
			}
			if c.check != nil {
				c.check(t, up)
			}
		})
	}
}

// Reconciling the same detection twice changes nothing the second time.
func TestReconcileIsIdempotent(t *testing.T) {
	det := []Event{ev("", EventMeasured, 0, 90, 0.8), ev("", EventMeasured, 300, 360, 0.5)}
	up, _ := Reconcile(nil, det, ids())
	if len(up) != 2 {
		t.Fatalf("first pass %+v", up)
	}
	up2, rm2 := Reconcile(up, det, ids())
	if len(rm2) != 0 || len(up2) != 0 {
		t.Fatalf("second pass %+v %v, want nothing to write", up2, rm2)
	}
}
