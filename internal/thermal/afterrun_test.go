package thermal

import (
	"math"
	"testing"
	"time"
)

// The energy after switching off is unknown until it is learned: the
// quarters of the after-run have no energy (never 0), so the plan has no
// amount; with the learned after-run they have.
func TestAfterrunEnergyUnknownNotZero(t *testing.T) {
	k := Range{Med: 0.02, P10: 0.02, P90: 0.02}
	src := SourceModel{Key: "airco:a", Kind: SourceAirco, Mode: ModeHeat, Rise: [3]*Range{nil, {Med: 1.5, P10: 1.5, P90: 1.5}, nil},
		KWhPerH: fptr(1)}
	asOf := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	starts, ends := stepTimes(asOf, asOf.Add(3*time.Hour))
	in := Inputs{AsOf: asOf, Until: asOf.Add(3 * time.Hour), Starts: starts, Ends: ends, Indoor: &Indoor{Value: 18, At: asOf},
		Outdoor: make([]float64, len(starts)), OutdoorErr: make([]float64, len(starts)),
		Model: Model{K: &k, Representative: true, Sources: []SourceModel{src}}}
	plan := in.PlanOf([]Interval{{Source: src.Key, Mode: ModeHeat, From: asOf, To: asOf.Add(time.Hour)}})
	p := Predict(in.WithPlan(plan))
	if p.Gate != GateOK || p.KWh != nil || p.TotalKWh != nil {
		t.Fatalf("after-run energy counted: %+v %v", p.KWh, p.TotalKWh)
	}
	for i, q := range p.Path.KWh {
		inAfterrun := !starts[i].Before(asOf.Add(time.Hour)) && starts[i].Before(asOf.Add(time.Hour+AfterrunWindow))
		if (q == nil) != inAfterrun {
			t.Fatalf("step %d (%v): %v", i, starts[i], q)
		}
	}
	in.Model.Sources[0].AfterKWh = fptr(0.2)
	p = Predict(in.WithPlan(plan))
	if p.KWh == nil || p.TotalKWh == nil || *p.TotalKWh < 1.19 || *p.TotalKWh > 1.21 {
		t.Fatalf("with the after-run learned %+v", p.TotalKWh)
	}
}

// A source without electric energy (the CV, on gas) running or running
// after next to a metered one does not make the metered energy unknown.
func TestEnergyLessSourceKeepsOthers(t *testing.T) {
	k := Range{Med: 0.02, P10: 0.02, P90: 0.02}
	ac := SourceModel{Key: "airco:a", Kind: SourceAirco, Mode: ModeHeat, Rise: [3]*Range{nil, {Med: 1.5, P10: 1.5, P90: 1.5}, nil},
		KWhPerH: fptr(1), AfterKWh: fptr(0.2)}
	cv := SourceModel{Key: "cv:", Kind: SourceCV, Mode: ModeHeat, Rise: [3]*Range{nil, {Med: 1, P10: 1, P90: 1}, nil}}
	asOf := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	starts, ends := stepTimes(asOf, asOf.Add(3*time.Hour))
	in := Inputs{AsOf: asOf, Until: asOf.Add(3 * time.Hour), Starts: starts, Ends: ends, Indoor: &Indoor{Value: 18, At: asOf},
		Outdoor: make([]float64, len(starts)), OutdoorErr: make([]float64, len(starts)),
		Model: Model{K: &k, Representative: true, Sources: []SourceModel{ac, cv}}}
	plan := in.PlanOf([]Interval{{Source: ac.Key, Mode: ModeHeat, From: asOf, To: asOf.Add(time.Hour)},
		{Source: cv.Key, Mode: ModeHeat, From: asOf, To: asOf.Add(time.Hour)}})
	p := Predict(in.WithPlan(plan))
	if p.Gate != GateOK || p.TotalKWh == nil {
		t.Fatalf("the CV wiped the airco's energy: %v %+v", p.GateReason, p.Path.KWh)
	}
	// only the CV on: its gas is counted house-wide, so the energy is
	// unknown, never 0
	cvOnly := in.PlanOf([]Interval{{Source: cv.Key, Mode: ModeHeat, From: asOf, To: asOf.Add(2 * time.Hour)}})
	if p := Predict(in.WithPlan(cvOnly)); p.Gate != GateOK || p.TotalKWh != nil || p.KWh != nil {
		t.Fatalf("CV-only plan priced: %v %+v", p.GateReason, p.TotalKWh)
	}
	// an electric source whose energy is unknown still makes it unknown
	in.Model.Sources[0].KWhPerH, in.Model.Sources[0].AfterKWh = nil, nil
	if p := Predict(in.WithPlan(plan)); p.TotalKWh != nil {
		t.Fatalf("unknown airco energy priced: %v", *p.TotalKWh)
	}
}

// An after-run next to another source on was never observed: the path
// says so (AfterrunOverlap), the after-run energy of an electric source
// still counts, and with the CV on beside it the energy stays unknown
// (gas is counted house-wide), so no amount and no firm advice rest on it.
func TestAfterrunOverlapMarked(t *testing.T) {
	k := Range{Med: 0.02, P10: 0.02, P90: 0.02}
	ac := SourceModel{Key: "airco:a", Kind: SourceAirco, Mode: ModeHeat, Rise: [3]*Range{nil, {Med: 1.5, P10: 1.5, P90: 1.5}, nil},
		KWhPerH: fptr(1), AfterKWh: fptr(0.2)}
	rad := SourceModel{Key: "radiator:r", Kind: SourceRadiator, Mode: ModeHeat, Rise: [3]*Range{nil, {Med: 1, P10: 1, P90: 1}, nil},
		KWhPerH: fptr(0.5), AfterKWh: fptr(0.1)}
	cv := SourceModel{Key: "cv:", Kind: SourceCV, Mode: ModeHeat, Rise: [3]*Range{nil, {Med: 1, P10: 1, P90: 1}, nil}}
	asOf := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	starts, ends := stepTimes(asOf, asOf.Add(3*time.Hour))
	in := Inputs{AsOf: asOf, Until: asOf.Add(3 * time.Hour), Starts: starts, Ends: ends, Indoor: &Indoor{Value: 18, At: asOf},
		Outdoor: make([]float64, len(starts)), OutdoorErr: make([]float64, len(starts)),
		Model: Model{K: &k, Representative: true, Sources: []SourceModel{ac, rad, cv}}}
	acHour := Interval{Source: ac.Key, Mode: ModeHeat, From: asOf, To: asOf.Add(time.Hour)}

	// the airco alone, its after-run with every source off: not marked
	alone := Predict(in.WithPlan(in.PlanOf([]Interval{acHour})))
	if alone.Gate != GateOK || alone.Path.AfterrunOverlap || alone.TotalKWh == nil {
		t.Fatalf("alone: %v overlap %v kWh %v", alone.GateReason, alone.Path.AfterrunOverlap, alone.TotalKWh)
	}

	// the electric radiator takes over: marked, the after-run energy counts
	next := Interval{Source: rad.Key, Mode: ModeHeat, From: asOf.Add(time.Hour), To: asOf.Add(2 * time.Hour)}
	p := Predict(in.WithPlan(in.PlanOf([]Interval{acHour, next})))
	if p.Gate != GateOK || !p.Path.AfterrunOverlap || p.TotalKWh == nil {
		t.Fatalf("radiator: %v overlap %v kWh %v", p.GateReason, p.Path.AfterrunOverlap, p.TotalKWh)
	}
	in2 := in
	in2.Model.Sources = []SourceModel{ac, rad, cv}
	in2.Model.Sources[0].AfterKWh = fptr(0)
	withoutAfter := Predict(in2.WithPlan(in2.PlanOf([]Interval{acHour, next})))
	if d := *p.TotalKWh - *withoutAfter.TotalKWh; d < 0.19 || d > 0.21 {
		t.Fatalf("after-run energy next to the radiator: %.3f kWh, want 0.2", d)
	}

	// the CV takes over: marked, and the energy of those quarters unknown
	cvNext := Interval{Source: cv.Key, Mode: ModeHeat, From: asOf.Add(time.Hour), To: asOf.Add(2 * time.Hour)}
	p = Predict(in.WithPlan(in.PlanOf([]Interval{acHour, cvNext})))
	if p.Gate != GateOK || !p.Path.AfterrunOverlap || p.TotalKWh != nil {
		t.Fatalf("CV: %v overlap %v kWh %v", p.GateReason, p.Path.AfterrunOverlap, p.TotalKWh)
	}
}

// A second source idling above its setpoint keeps what the first one did
// in the step (it neither heats nor undoes the other's rise).
func TestIdleSourceKeepsOthersRise(t *testing.T) {
	k := Range{Med: 0.02, P10: 0.02, P90: 0.02}
	ac := SourceModel{Key: "airco:a", Kind: SourceAirco, Mode: ModeHeat, Rise: [3]*Range{nil, {Med: 1.5, P10: 1.5, P90: 1.5}, nil},
		KWhPerH: fptr(1), AfterKWh: fptr(0.2)}
	rad := SourceModel{Key: "radiator:r", Kind: SourceRadiator, Mode: ModeHeat, Rise: [3]*Range{nil, {Med: 1, P10: 1, P90: 1}, nil},
		KWhPerH: fptr(0.5), AfterKWh: fptr(0.1)}
	asOf := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	starts, ends := stepTimes(asOf, asOf.Add(time.Hour))
	in := Inputs{AsOf: asOf, Until: asOf.Add(time.Hour), Starts: starts, Ends: ends, Indoor: &Indoor{Value: 18, At: asOf},
		Outdoor: make([]float64, len(starts)), OutdoorErr: make([]float64, len(starts)),
		Model: Model{K: &k, Representative: true, Sources: []SourceModel{ac, rad}}}
	acOn := Interval{Source: ac.Key, Mode: ModeHeat, From: asOf, To: asOf.Add(time.Hour)}
	alone := Predict(in.WithPlan(in.PlanOf([]Interval{acOn})))
	both := Predict(in.WithPlan(in.PlanOf([]Interval{acOn, {Source: rad.Key, Mode: ModeHeat, From: asOf, To: asOf.Add(time.Hour), Setpoint: fptr(12)}})))
	for i := range alone.Path.Median {
		if math.Abs(alone.Path.Median[i]-both.Path.Median[i]) > 1e-9 {
			t.Fatalf("step %d: %.3f alone, %.3f with an idle radiator", i, alone.Path.Median[i], both.Path.Median[i])
		}
	}
}
