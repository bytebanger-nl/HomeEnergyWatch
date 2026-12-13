package thermal

import (
	"math"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
)

// energyInputs: a room at 19 °C, 5 °C outside, an air conditioner with a
// learned energy (1 kWh per hour at full effect, 0,02 kWh after-run).
func energyInputs(asOf time.Time) Inputs {
	m := Model{K: &Range{Med: 0.02, P10: 0.016, P90: 0.024}, Representative: true, SensorClass: SensorRoom,
		Sources: []SourceModel{{Key: "airco:ac", Kind: SourceAirco, Mode: ModeHeat, DeviceID: "ac",
			Rise:    [3]*Range{{Med: 0.8, P10: 0.6, P90: 1.0}, {Med: 1.5, P10: 1.2, P90: 1.8}, {Med: 2.2, P10: 1.8, P90: 2.6}},
			KWhPerH: fptr(1), KWhPerC: fptr(0.5), AfterKWh: fptr(0.02)}}}
	in := Inputs{AsOf: asOf, Until: asOf.Add(4 * time.Hour), Indoor: &Indoor{Value: 19, At: asOf}, States: []SourceState{}, Model: m}
	in.Starts, in.Ends = stepTimes(in.AsOf, in.Until)
	for range in.Starts {
		in.Outdoor, in.OutdoorErr = append(in.Outdoor, 5), append(in.OutdoorErr, 1)
	}
	return in
}

func onFor(in Inputs, sp float64, d time.Duration) []PlanStep {
	return in.PlanOf([]Interval{{Source: "airco:ac", Mode: ModeHeat, Setpoint: fptr(sp), From: in.AsOf, To: in.AsOf.Add(d)}})
}

// Holding a setpoint costs only the loss it makes up (a share of the full
// effect), heating up the full energy; every scenario has its energy.
func TestPredictHoldingEnergy(t *testing.T) {
	in := energyInputs(time.Date(2027, 1, 12, 18, 0, 0, 0, time.UTC))
	full := Predict(in.WithPlan(onFor(in, 30, 4*time.Hour)))
	hold := Predict(in.WithPlan(onFor(in, 19, 4*time.Hour)))
	if full.TotalKWh == nil || hold.TotalKWh == nil || math.Abs(*full.TotalKWh-4) > 1e-6 {
		t.Fatalf("full %v hold %v", full.TotalKWh, hold.TotalKWh)
	}
	// the loss at 19 °C, 5 °C outside: 0,02 x 14 = 0,28 °C per hour, of a
	// net effect of 0,7 + 0,28 °C per hour at full power
	if *hold.TotalKWh <= 0 || *hold.TotalKWh >= 0.5**full.TotalKWh {
		t.Fatalf("holding %v kWh of %v", *hold.TotalKWh, *full.TotalKWh)
	}
	if len(hold.KWhConservative) != len(hold.KWh) || len(hold.KWhFavourable) != len(hold.KWh) {
		t.Fatalf("scenario energy %d %d", len(hold.KWhConservative), len(hold.KWhFavourable))
	}
	if sum(hold.KWhConservative) <= sum(hold.KWhFavourable) {
		t.Fatalf("conservative %v not above favourable %v", sum(hold.KWhConservative), sum(hold.KWhFavourable))
	}
}

// The after-run window carries the learned after-run energy.
func TestPredictAfterrunEnergy(t *testing.T) {
	in := energyInputs(time.Date(2027, 1, 12, 18, 0, 0, 0, time.UTC))
	p := Predict(in.WithPlan(onFor(in, 30, time.Hour)))
	after := sum(p.KWh[4:])
	if math.Abs(after-0.02) > 1e-6 {
		t.Fatalf("after-run energy %v, want 0,02", after)
	}
}

func sum(v []float64) float64 {
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s
}

// The after-run energy is learned per source from the meter after
// switching off; near 0 kWh its confidence follows the absolute spread.
func TestLearnAfterrunEnergy(t *testing.T) {
	now := time.Date(2027, 1, 12, 18, 0, 0, 0, time.UTC)
	src := Source{Kind: SourceAirco, DeviceID: "ac"}
	var eps []Episode
	for i := range 6 {
		start := now.Add(-time.Duration(i+1) * 24 * time.Hour)
		e := Episode{Kind: EpisodeHeat, Source: src.Key(), Start: start, End: start.Add(time.Hour), TStart: 17, TEnd: 18.5, Quality: "complete",
			KWh: fptr(1)}
		e.AfterKWh = fptr(0.02 + float64(i)*0.002)
		eps = append(eps, e)
	}
	p := Learn(LearnInput{Now: now, Episodes: eps, Sources: []Source{src}, Metered: map[string]bool{src.Key(): true},
		Sensor: SensorState{Class: SensorRoom, Representative: true}})
	var sp *SourceProfile
	for i := range p.Sources {
		if p.Sources[i].Mode == ModeHeat {
			sp = &p.Sources[i]
		}
	}
	if sp == nil {
		t.Fatal("no heat profile")
	}
	f, ok := sp.field(FieldAfterKWh)
	if !ok || f.Value == nil || f.Sample != 6 || !f.Confidence.AtLeast(appliance.ConfidenceMedium) {
		t.Fatalf("after-run energy %+v", f)
	}
}
